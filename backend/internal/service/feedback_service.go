package service

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"biliup-clip/backend/internal/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type FeedbackService struct {
	db        *gorm.DB
	consensus *ConsensusService
}

func NewFeedbackService(db *gorm.DB, consensus *ConsensusService) *FeedbackService {
	return &FeedbackService{db: db, consensus: consensus}
}

func (s *FeedbackService) Create(report *model.FeedbackReport) error {
	return s.db.Create(report).Error
}

// Patch updates only the moderated fields. Saving a whole stale report could
// overwrite an agreement count or proposal written by another request.
func (s *FeedbackService) Patch(id uint, status, adminNote *string) (model.FeedbackReport, error) {
	var report model.FeedbackReport
	changes := make(map[string]any)
	if status != nil {
		switch st := strings.TrimSpace(*status); st {
		case "open", "resolved", "ignored":
			changes["status"] = st
			changes["moderator_id"] = ""
			changes["assigned_until"] = nil
			changes["escalation"] = ""
		}
	}
	if adminNote != nil {
		changes["admin_note"] = strings.TrimSpace(*adminNote)
	}
	if len(changes) == 0 {
		err := s.db.First(&report, id).Error
		return report, err
	}
	res := s.db.Model(&report).Clauses(clause.Returning{}).Where("id = ?", id).Updates(changes)
	if res.Error != nil {
		return model.FeedbackReport{}, res.Error
	}
	if res.RowsAffected == 0 {
		return model.FeedbackReport{}, gorm.ErrRecordNotFound
	}
	return report, nil
}

var ErrFeedbackIgnored = errors.New("feedback is ignored")

// Agree adds one agreement per voter key and returns the persisted count.
// The unique voter key constraint and conflict-free insert make concurrent clicks idempotent.
func (s *FeedbackService) Agree(feedbackID uint, voterKey string) (count int, alreadyAgreed bool, err error) {
	err = s.db.Transaction(func(tx *gorm.DB) error {
		agreement := model.FeedbackAgreement{FeedbackID: feedbackID, VoterKey: voterKey}
		res := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "feedback_id"}, {Name: "voter_key"}},
			DoNothing: true,
		}).Create(&agreement)
		if res.Error != nil {
			return res.Error
		}
		alreadyAgreed = res.RowsAffected == 0
		// Insert first so SQLite acquires its write lock before reading. PostgreSQL
		// locks the report here, serializing count updates and moderation.
		var report model.FeedbackReport
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("status", "agree_count").First(&report, feedbackID).Error; err != nil {
			return err
		}
		if report.Status == "ignored" {
			return ErrFeedbackIgnored
		}
		count = report.AgreeCount
		if !alreadyAgreed {
			count++
			updated := tx.Model(&model.FeedbackReport{}).Where("id = ?", feedbackID).
				UpdateColumn("agree_count", count)
			if updated.Error != nil {
				return updated.Error
			}
			if updated.RowsAffected == 0 {
				return ErrFeedbackChanged
			}
		}
		return nil
	})
	if err != nil {
		return 0, false, err
	}
	return count, alreadyAgreed, nil
}

// ApplyFixLink 在提交/修改切片后，联动关联的 FeedbackReport（管理员/原提交者/共识即刻胜出则自动结单，否则挂入待核验态）
func (s *FeedbackService) ApplyFixLink(
	fbID uint,
	seg model.Segment,
	gameName string,
	pubUserID string,
	fixerNick string,
	updatedInPlace bool,
	admin bool,
) (autoResolved bool, status string) {
	if fbID == 0 || seg.SessionID == 0 {
		return false, ""
	}
	var fb model.FeedbackReport
	if err := s.db.First(&fb, fbID).Error; err != nil || fb.Status != "open" || fb.SessionID != seg.SessionID {
		return false, ""
	}
	status, _ = s.linkFix(fb, seg, gameName, pubUserID, fixerNick, updatedInPlace, admin)
	return status == "resolved", status
}

func (s *FeedbackService) linkFix(fb model.FeedbackReport, seg model.Segment, gameName, pubUserID, fixerNick string, updatedInPlace, admin bool) (string, error) {
	if fb.SegmentUUID == "" {
		return "", ErrFeedbackRange
	}
	if fb.SegmentUUID != seg.UUID {
		if updatedInPlace {
			return "", ErrFeedbackRange
		}
		target, err := feedbackTarget(s.db, fb)
		if err != nil {
			return "", err
		}
		start, end := target.StartTime, target.EndTime
		// Require a substantial overlap in both directions to exclude incidental
		// overlaps and proposals covering an unrelated portion of the session.
		overlap := math.Min(end, seg.EndTime) - math.Max(start, seg.StartTime)
		if end <= start || seg.EndTime <= seg.StartTime ||
			overlap < 0.55*math.Max(end-start, seg.EndTime-seg.StartTime) {
			return "", ErrFeedbackRange
		}
	}

	// 判断该新切片是否已在共识中直接胜出（adopted）
	adoptedNow := false
	if !admin && !updatedInPlace {
		adoptedSegs, err := s.consensus.GetSegmentsForSession(seg.SessionID, true)
		if err != nil {
			return "", err
		}
		for _, as := range adoptedSegs {
			if as.UUID == seg.UUID {
				adoptedNow = true
				break
			}
		}
	}

	who := strings.TrimSpace(fixerNick)
	if who == "" {
		if admin {
			who = "站长"
		} else {
			who = "社区协作者"
		}
	}

	if admin || updatedInPlace || adoptedNow {
		note := fmt.Sprintf("已由%s修正为《%s》", who, gameName)
		if fb.Category == "too_early" || fb.Category == "too_late" || fb.Category == "wrong_end" || fb.Category == "wrong_time" {
			note = fmt.Sprintf("已由%s修正时间段为 %s~%s", who, formatFeedbackSecHMS(seg.StartTime), formatFeedbackSecHMS(seg.EndTime))
		}
		changes := map[string]any{
			"status":                "resolved",
			"proposed_segment_uuid": seg.UUID,
			"proposed_game_name":    gameName,
			"proposed_by":           pubUserID,
			"resolved_by":           pubUserID,
			"admin_note":            note,
		}
		if err := s.db.Transaction(func(tx *gorm.DB) error {
			// 仅目标反馈仍开放时才一并关闭同类反馈，并发结单只奖励一次。
			res := tx.Model(&model.FeedbackReport{}).
				Where("id = ? AND status = ?", fb.ID, "open").Updates(changes)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				return ErrFeedbackChanged
			}
			if err := tx.Model(&model.FeedbackReport{}).
				Where("session_id = ? AND segment_uuid = ? AND status = ? AND category = ?", fb.SessionID, fb.SegmentUUID, "open", fb.Category).
				Updates(changes).Error; err != nil {
				return err
			}
			return rewardFeedbackResolution(tx, pubUserID, fb.SubmitterID, admin)
		}); err != nil {
			return "", err
		}
		return "resolved", nil
	}

	// 普通用户提交竞争修正版：暂不强行覆盖或关闭反馈，标记为「已有热心人提交修正（待核验）」
	res := s.db.Model(&model.FeedbackReport{}).Where("id = ? AND status = ?", fb.ID, "open").Updates(map[string]any{
		"proposed_segment_uuid": seg.UUID,
		"proposed_game_name":    gameName,
		"proposed_by":           pubUserID,
	})
	if res.Error != nil {
		return "", res.Error
	}
	if res.RowsAffected == 0 {
		return "", ErrFeedbackChanged
	}
	return "proposed", nil
}

func formatFeedbackSecHMS(sec float64) string {
	t := int(sec)
	if t < 0 {
		t = 0
	}
	h := t / 3600
	m := (t % 3600) / 60
	s := t % 60
	if h > 0 {
		return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

func rewardFeedbackResolution(tx *gorm.DB, fixer, reporter string, admin bool) error {
	if !admin && fixer != "" {
		if err := tx.Model(&model.Contributor{}).Where("user_id = ?", fixer).
			UpdateColumn("reputation", gorm.Expr("reputation + 2")).Error; err != nil {
			return err
		}
	}
	if reporter != "" && reporter != fixer {
		return tx.Model(&model.Contributor{}).Where("user_id = ?", reporter).
			UpdateColumn("reputation", gorm.Expr("reputation + 1")).Error
	}
	return nil
}

// AutoResolveConsensusFeedbacks 每次投票/共识变化后检查：若有反馈关联的候选修正切片胜出为 adopted，自动结单！
func (s *FeedbackService) AutoResolveConsensusFeedbacks(sessionID uint) int {
	if sessionID == 0 {
		return 0
	}
	var openFbs []model.FeedbackReport
	if err := s.db.Where("session_id = ? AND status = ? AND proposed_segment_uuid <> ?", sessionID, "open", "").Find(&openFbs).Error; err != nil || len(openFbs) == 0 {
		return 0
	}
	adoptedSegs, err := s.consensus.GetSegmentsForSession(sessionID, true)
	if err != nil || len(adoptedSegs) == 0 {
		return 0
	}
	adoptedSet := make(map[string]model.Segment, len(adoptedSegs))
	for _, as := range adoptedSegs {
		adoptedSet[as.UUID] = as
	}

	resolved := 0
	for _, fb := range openFbs {
		winSeg, ok := adoptedSet[fb.ProposedSegmentUUID]
		if !ok {
			continue
		}
		note := "社区共识已采纳修正方案"
		if fb.ProposedGameName != "" {
			note = fmt.Sprintf("社区共识已采纳修正为《%s》", fb.ProposedGameName)
		} else if winSeg.Game != nil && winSeg.Game.Name != "" {
			note = fmt.Sprintf("社区共识已采纳修正为《%s》", winSeg.Game.Name)
		}
		committed := false
		if err := s.db.Transaction(func(tx *gorm.DB) error {
			res := tx.Model(&model.FeedbackReport{}).
				Where("id = ? AND status = ?", fb.ID, "open").
				Where("proposed_segment_uuid = ? AND COALESCE(proposed_by, '') = ?", fb.ProposedSegmentUUID, fb.ProposedBy).
				Updates(map[string]any{
					"status":      "resolved",
					"resolved_by": fb.ProposedBy,
					"admin_note":  note,
				})
			if res.Error != nil || res.RowsAffected == 0 {
				return res.Error
			}
			committed = true
			return rewardFeedbackResolution(tx, fb.ProposedBy, fb.SubmitterID, false)
		}); err != nil {
			continue
		}
		if committed {
			resolved++
		}
	}
	return resolved
}
