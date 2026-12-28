package service

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

var (
	ErrDraftMissing = errors.New("未找到对应待确认片段")
	ErrDraftChanged = errors.New("草稿状态已变更")
)

func IsUnconfirmedAIDraft(d model.AIDraftSegment) bool {
	if d.Status == "dismissed" || d.Status == "adopted" || d.AdoptedSegmentUUID != "" {
		return false
	}
	if d.MatchedGameID != nil && *d.MatchedGameID > 0 {
		return false
	}
	label := strings.TrimSpace(d.SuggestedName)
	if label == "" {
		label = strings.TrimSpace(d.GameName)
	}
	if !strings.HasPrefix(label, "未知游戏") {
		return false
	}
	return d.EndTime-d.StartTime >= 30
}

// UpdateDrafts compares the entire original snapshot because all drafts from
// the job share one column. A stale copy must never undo another claim.
func (s *CollaborationService) UpdateDrafts(job model.AIAnalysisJob, drafts []model.AIDraftSegment) error {
	if job.Status != AIJobStatusDone {
		return ErrDraftChanged
	}
	job.Drafts = drafts
	return SaveJobDrafts(s.db, &job)
}

// SaveJobDrafts 只替换读到的草稿快照。成功后保留新原文，供批量采纳中的下一次条件更新使用。
func SaveJobDrafts(db *gorm.DB, job *model.AIAnalysisJob) error {
	raw, err := json.Marshal(job.Drafts)
	if err != nil {
		return err
	}
	res := db.Model(&model.AIAnalysisJob{}).
		Where("id = ? AND status = ? AND drafts_json = ?", job.ID, job.Status, job.DraftsJSON).
		Update("drafts_json", string(raw))
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return ErrDraftChanged
	}
	job.DraftsJSON = string(raw)
	return nil
}

func (s *CollaborationService) ClaimAIDraft(in DraftClaim) (bool, error) {
	var job model.AIAnalysisJob
	if err := s.db.Where("session_id = ? AND status = ?", in.SessionID, "done").Order("id DESC").First(&job).Error; err != nil {
		return false, err
	}
	var drafts []model.AIDraftSegment
	if err := json.Unmarshal([]byte(job.DraftsJSON), &drafts); err != nil {
		return false, errors.New("草稿数据解析失败")
	}
	var d *model.AIDraftSegment
	for i := range drafts {
		if drafts[i].ID == in.DraftID {
			d = &drafts[i]
			break
		}
	}
	if d == nil {
		return false, ErrDraftMissing
	}
	if !IsUnconfirmedAIDraft(*d) {
		return false, ErrDraftChanged
	}
	prev := strings.TrimSpace(d.SuggestedName)
	if prev == "" {
		prev = strings.TrimSpace(d.GameName)
	}
	who := strings.TrimSpace(in.Contributor.Nickname)
	if who == "" {
		who = "热心观众"
	}
	d.MatchedGameID, d.MatchSource = &in.Game.ID, "local"
	d.GameName, d.SuggestedName, d.SuggestedNameEN = in.Game.Name, in.Game.Name, in.Game.NameEN
	d.SuggestedHeaderImg = in.Game.HeaderImage
	d.SuggestedSteamAppID, d.SuggestedBangumiID = in.Game.SteamAppID, in.Game.BangumiID
	d.Kind = "game"
	if in.Game.Type == model.GameTypeCategory {
		d.Kind = "category"
	}
	if in.SubTag != "" && len([]rune(in.SubTag)) <= 40 {
		d.SubTag = in.SubTag
	}
	d.Confidence = 92
	d.Evidence = "众包视觉认领确认 (by " + who + " · " + time.Now().Format("01-02") + ")"

	// Gallery sessions with manual segments no longer display pending drafts.
	var manual int64
	if err := s.db.Model(&model.Segment{}).
		Where("session_id = ? AND shadow_hidden = ? AND score > ?", in.SessionID, false, HideScoreThreshold).
		Count(&manual).Error; err != nil {
		return false, err
	}
	if manual > 0 {
		d.Status, d.AdoptedSegmentUUID = "adopted", uuid.NewString()
	}
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := NewCollaborationService(tx).UpdateDrafts(job, drafts); err != nil {
			return err
		}
		if manual > 0 {
			seg := model.Segment{
				UUID: d.AdoptedSegmentUUID, SessionID: in.SessionID, BVID: job.BVID,
				StartTime: d.StartTime, EndTime: d.EndTime, GameID: in.Game.ID,
				SubTag: d.SubTag, Note: "众包帮认同步入库", SubmitterID: in.Contributor.UserID, Locked: in.Admin,
			}
			if err := createVotedSegment(tx, &seg, in.Contributor.TrustLevel, in.IPHash); err != nil {
				return err
			}
		}
		if err := tx.Create(&model.UnconfirmedClaimLog{
			SessionID: in.SessionID, DraftID: in.DraftID, PrevLabel: prev,
			StartTime: d.StartTime, EndTime: d.EndTime, GameID: in.Game.ID,
			GameName: in.Game.Name, SubTag: d.SubTag, AdoptedSegmentUUID: d.AdoptedSegmentUUID,
			SubmitterID: in.Contributor.UserID, Nickname: in.Contributor.Nickname,
			IPHash: in.IPHash, Status: "active",
		}).Error; err != nil {
			return err
		}
		return creditSegment(tx, in.Contributor.UserID, 2)
	})
	return err == nil && manual > 0, err
}
