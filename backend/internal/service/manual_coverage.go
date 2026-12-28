package service

import (
	"encoding/json"
	"fmt"
	"slices"

	"biliup-clip/backend/internal/model"
	"gorm.io/gorm"
)

// BackfillManualCoveredDrafts 在同一事务中回填历史草稿和社区求助。
// 启动迁移传入已有事务时，回填和版本标记随外层事务一起提交。
func (s *CollaborationService) BackfillManualCoveredDrafts() (int, error) {
	var total int
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var ids []uint
		if err := activeManualSegments(tx).Distinct("session_id").Order("session_id").Pluck("session_id", &ids).Error; err != nil {
			return fmt.Errorf("读取待回填场次: %w", err)
		}
		for batch := range slices.Chunk(ids, 128) {
			n, err := NewCollaborationService(tx).syncManualCoveredDrafts(batch)
			if err != nil {
				return err
			}
			total += n
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}

// SyncManualCoveredDrafts 由人工切片写入方在原事务内调用。传入空列表时不做任何更改。
func (s *CollaborationService) SyncManualCoveredDrafts(sessionIDs ...uint) error {
	if len(sessionIDs) == 0 {
		return nil
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		_, err := NewCollaborationService(tx).syncManualCoveredDrafts(sessionIDs)
		return err
	})
}

func activeManualSegments(db *gorm.DB) *gorm.DB {
	return db.Model(&model.Segment{}).
		Where("session_id > 0 AND shadow_hidden = ? AND score > ? AND end_time > start_time", false, HideScoreThreshold)
}

// syncManualCoveredDrafts 的所有读写必须使用同一事务，防止草稿写入冲突时留下已关闭的社区求助。
func (s *CollaborationService) syncManualCoveredDrafts(ids []uint) (int, error) {
	var segments []model.Segment
	if err := activeManualSegments(s.db).Select("session_id", "uuid", "start_time", "end_time", "game_id").
		Where("session_id IN ?", ids).Order("session_id, start_time, uuid").
		Preload("Game", func(db *gorm.DB) *gorm.DB {
			return db.Select("id", "name", "name_en", "header_image")
		}).Find(&segments).Error; err != nil {
		return 0, fmt.Errorf("读取人工切片: %w", err)
	}
	if len(segments) == 0 {
		return 0, nil
	}
	intervals := make(map[uint][]ManualInterval, len(ids))
	games := make(map[uint]*model.Game)
	for _, seg := range segments {
		intervals[seg.SessionID] = append(intervals[seg.SessionID], ManualInterval{
			Start: seg.StartTime, End: seg.EndTime, UUID: seg.UUID, GameID: seg.GameID,
		})
		games[seg.GameID] = seg.Game
	}

	var requests []model.UnconfirmedRequest
	if err := s.db.Select("id", "session_id", "start_time", "end_time").
		Where("session_id IN ? AND status = ?", ids, "open").Order("id").Find(&requests).Error; err != nil {
		return 0, fmt.Errorf("读取待覆盖社区求助: %w", err)
	}
	total := 0
	for _, r := range requests {
		_, _, covered, best := DraftCoveredByManual(r.StartTime, r.EndTime, intervals[r.SessionID])
		if !covered || best == nil {
			continue
		}
		changed, err := s.CoverRequest(r.ID, best.GameID, best.UUID)
		if err != nil {
			return 0, fmt.Errorf("覆盖社区求助 #%d: %w", r.ID, err)
		}
		if !changed {
			return 0, ErrRequestClosed
		}
		total++
	}

	var jobs []model.AIAnalysisJob
	q := s.db.Select("id", "session_id", "status", "drafts_json")
	if len(ids) == 1 {
		q = q.Where("session_id = ? AND status = ?", ids[0], AIJobStatusDone).Order("id DESC").Limit(1)
	} else {
		q = q.Where("session_id IN ?", ids).Scopes(LatestSuccessfulAIJobs)
	}
	if err := q.Find(&jobs).Error; err != nil {
		return 0, fmt.Errorf("读取待覆盖 AI 草稿: %w", err)
	}
	for _, job := range jobs {
		if len(intervals[job.SessionID]) == 0 || job.DraftsJSON == "" {
			continue
		}
		n, err := s.coverJobDrafts(job, intervals[job.SessionID], games)
		if err != nil {
			return 0, fmt.Errorf("覆盖 AI 任务 #%d: %w", job.ID, err)
		}
		total += n
	}
	return total, nil
}

func (s *CollaborationService) coverJobDrafts(job model.AIAnalysisJob, intervals []ManualInterval, games map[uint]*model.Game) (int, error) {
	var drafts []model.AIDraftSegment
	if err := json.Unmarshal([]byte(job.DraftsJSON), &drafts); err != nil {
		return 0, err
	}
	n := 0
	for i := range drafts {
		d := &drafts[i]
		if !IsUnconfirmedAIDraft(*d) {
			continue
		}
		_, _, covered, best := DraftCoveredByManual(d.StartTime, d.EndTime, intervals)
		if !covered || best == nil {
			continue
		}
		d.Status, d.AdoptedSegmentUUID = AIDraftStatusAdopted, best.UUID
		d.MatchedGameID, d.MatchSource = &best.GameID, "local"
		if game := games[best.GameID]; game != nil {
			d.GameName, d.SuggestedName = game.Name, game.Name
			d.SuggestedNameEN, d.SuggestedHeaderImg = game.NameEN, game.HeaderImage
		}
		d.Evidence = "已由人工切片覆盖确认"
		n++
	}
	if n > 0 {
		if err := s.UpdateDrafts(job, drafts); err != nil {
			return 0, err
		}
	}
	return n, nil
}
