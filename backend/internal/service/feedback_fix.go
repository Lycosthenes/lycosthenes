package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"biliup-clip/backend/internal/model"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrFeedbackChanged = errors.New("feedback no longer open or proposal changed")
	ErrFeedbackLocked  = errors.New("reported segment is locked")
	ErrFeedbackRange   = errors.New("invalid feedback target or time range")
	ErrNotReporter     = errors.New("only the reporter can confirm this fix")
	ErrNoProposal      = errors.New("feedback has no proposed fix")
	ErrOwnProposal     = errors.New("cannot confirm own proposal")
)

// An AI draft supplies a time range but has no editable segment UUID.
func feedbackTarget(db *gorm.DB, fb model.FeedbackReport) (model.Segment, error) {
	var target model.Segment
	if fb.SegmentUUID == "" {
		return target, ErrFeedbackRange
	}
	if draftID, ok := strings.CutPrefix(fb.SegmentUUID, "ai-draft-"); ok {
		var job model.AIAnalysisJob
		if err := db.Where("session_id = ? AND status = ?", fb.SessionID, "done").Order("id DESC").First(&job).Error; err != nil {
			return target, err
		}
		var drafts []model.AIDraftSegment
		if err := json.Unmarshal([]byte(job.DraftsJSON), &drafts); err != nil {
			return target, err
		}
		for _, draft := range drafts {
			if draft.ID == draftID {
				return model.Segment{StartTime: draft.StartTime, EndTime: draft.EndTime}, nil
			}
		}
		return target, ErrFeedbackRange
	}
	err := db.Where("uuid = ? AND session_id = ? AND shadow_hidden = ?", fb.SegmentUUID, fb.SessionID, false).First(&target).Error
	return target, err
}

type FeedbackFix struct {
	Game               model.Game
	Contributor        model.Contributor
	Admin              bool
	IPHash             string
	StartTime, EndTime *float64
	SubTag, Note       string
}

type FeedbackFixResult struct {
	SegmentUUID string
	SessionID   uint
	Status      string
}

// ProposeFix keeps a proposal, its vote, feedback link and rewards atomic.
func (s *FeedbackService) ProposeFix(id uint, fix FeedbackFix) (FeedbackFixResult, error) {
	var result FeedbackFixResult
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var fb model.FeedbackReport
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&fb, id).Error; err != nil {
			return err
		}
		if fb.Status != "open" {
			return ErrFeedbackChanged
		}
		target, err := feedbackTarget(tx.Clauses(clause.Locking{Strength: "UPDATE"}), fb)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrFeedbackRange
		}
		if err != nil {
			return err
		}
		if target.Locked && !fix.Admin {
			return ErrFeedbackLocked
		}
		start, end := target.StartTime, target.EndTime
		if fix.StartTime != nil {
			start = *fix.StartTime
		}
		if fix.EndTime != nil {
			end = *fix.EndTime
		}
		if start < 0 || end-start < 10 {
			return ErrFeedbackRange
		}
		subTag := strings.TrimSpace(fix.SubTag)
		if len([]rune(subTag)) > 40 {
			subTag = string([]rune(subTag)[:40])
		}
		actor := fix.Contributor
		inPlace := target.UUID != "" && (fix.Admin || target.SubmitterID == actor.UserID)
		seg := target
		if inPlace {
			seg.GameID, seg.StartTime, seg.EndTime = fix.Game.ID, start, end
			if subTag != "" {
				seg.SubTag = subTag
			}
			seg.Locked = fix.Admin
			res := tx.Model(&seg).Select("game_id", "start_time", "end_time", "sub_tag", "locked").Updates(&seg)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				return ErrFeedbackChanged
			}
		} else {
			note := strings.TrimSpace(fix.Note)
			if note == "" {
				note = "协作广场纠错修正"
			}
			seg = model.Segment{
				UUID: uuid.NewString(), SessionID: fb.SessionID, BVID: fb.BVID,
				StartTime: start, EndTime: end, GameID: fix.Game.ID,
				SubTag: subTag, Note: note, SubmitterID: actor.UserID, Locked: fix.Admin,
			}
			if err := createVotedSegment(tx, &seg, actor.TrustLevel, fix.IPHash); err != nil {
				return err
			}
			if err := creditSegment(tx, actor.UserID, 1); err != nil {
				return err
			}
		}

		// Read the uncommitted segment through this transaction only. Never
		// publish a tentative consensus in the shared session cache.
		local := NewFeedbackService(tx, NewConsensusService(tx))
		status, err := local.linkFix(fb, seg, fix.Game.Name, actor.UserID, actor.Nickname, inPlace, fix.Admin)
		if err != nil {
			return err
		}
		if err := NewCollaborationService(tx).SyncManualCoveredDrafts(fb.SessionID); err != nil {
			return err
		}
		result = FeedbackFixResult{SegmentUUID: seg.UUID, SessionID: fb.SessionID, Status: status}
		return nil
	})
	if err != nil {
		return FeedbackFixResult{}, err
	}
	return result, nil
}

// ConfirmResolved only rewards the proposal that the reporter reviewed.
func (s *FeedbackService) ConfirmResolved(id uint, userID string, admin bool) (status, note string, err error) {
	var fb model.FeedbackReport
	if err := s.db.First(&fb, id).Error; err != nil {
		return "", "", err
	}
	if fb.Status != "open" {
		return fb.Status, "", nil
	}
	if !admin {
		switch {
		case fb.SubmitterID == "" || fb.SubmitterID != userID:
			return "", "", ErrNotReporter
		case fb.ProposedSegmentUUID == "":
			return "", "", ErrNoProposal
		case fb.ProposedBy == userID:
			return "", "", ErrOwnProposal
		}
	}
	resolvedBy := fb.ProposedBy
	if resolvedBy == "" {
		resolvedBy = userID
	}
	note = "原报错观众已核验确认修正生效"
	if fb.ProposedGameName != "" {
		note = fmt.Sprintf("原报错观众已确认修正为《%s》", fb.ProposedGameName)
	}
	err = s.db.Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&model.FeedbackReport{}).
			Where("id = ? AND status = ?", id, "open").
			Where("COALESCE(proposed_segment_uuid, '') = ? AND COALESCE(proposed_by, '') = ?", fb.ProposedSegmentUUID, fb.ProposedBy).
			Updates(map[string]any{"status": "resolved", "resolved_by": resolvedBy, "admin_note": note})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrFeedbackChanged
		}
		if fb.ProposedBy != "" && fb.ProposedBy != userID {
			return tx.Model(&model.Contributor{}).Where("user_id = ?", fb.ProposedBy).
				UpdateColumn("reputation", gorm.Expr("reputation + 2")).Error
		}
		return nil
	})
	if errors.Is(err, ErrFeedbackChanged) {
		var current model.FeedbackReport
		if readErr := s.db.Select("status").First(&current, id).Error; readErr != nil {
			return "", "", readErr
		}
		if current.Status != "open" {
			return current.Status, "", nil
		}
	}
	if err != nil {
		return "", "", err
	}
	return "resolved", note, nil
}
