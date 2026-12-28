package service

import (
	"errors"

	"biliup-clip/backend/internal/model"
	"gorm.io/gorm"
)

type VideoAlignment struct {
	OffsetSec       *float64 `json:"offset_sec"`
	SourceType      string   `json:"source_type"`
	TargetSessionID uint     `json:"target_session_id"`
	SplitNewSession bool     `json:"split_new_session"`
}

var (
	ErrAlignmentChanged     = errors.New("录像已变化，请刷新后重试")
	ErrTargetSessionMissing = errors.New("目标直播场次不存在")
)

// ApplyVideoAlignment 在调用方事务中完成拆分或移动。长时间视觉分析结束后也必须校验原录像版本。
func ApplyVideoAlignment(tx *gorm.DB, video *model.Video, req VideoAlignment) error {
	from := video.SessionID
	target := from
	date := video.StreamDate
	if req.SplitNewSession {
		newSession := model.StreamSession{StreamDate: date, Title: video.Title}
		if err := tx.Create(&newSession).Error; err != nil {
			return err
		}
		target = newSession.ID
	} else if req.TargetSessionID > 0 && req.TargetSessionID != from {
		target = req.TargetSessionID
	}
	if target != from {
		ids := []uint{target}
		if from != 0 {
			ids = append(ids, from)
		}
		if err := RequireIdleAISessions(tx, ids...); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTargetSessionMissing
			}
			return err
		}
		var session model.StreamSession
		if err := tx.First(&session, target).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTargetSessionMissing
			}
			return err
		}
		date = session.StreamDate
	}
	fields := map[string]any{}
	if target != from {
		fields["session_id"] = target
		fields["stream_date"] = date
	}
	if req.OffsetSec != nil {
		fields["offset_sec"] = *req.OffsetSec
	}
	if req.SourceType == model.SourceOfficial || req.SourceType == model.SourceThirdParty {
		fields["source_type"] = req.SourceType
	}
	if len(fields) == 0 {
		return nil
	}
	q := tx.Model(&model.Video{}).Where("id = ? AND session_id = ?", video.ID, from)
	if !video.UpdatedAt.IsZero() {
		q = q.Where("updated_at = ?", video.UpdatedAt)
	}
	write := q.Updates(fields)
	if write.Error != nil {
		return write.Error
	}
	if write.RowsAffected != 1 {
		return ErrAlignmentChanged
	}
	return tx.First(video, video.ID).Error
}
