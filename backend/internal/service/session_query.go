package service

import (
	"encoding/json"
	"fmt"
	"slices"

	"biliup-clip/backend/internal/model"
	"gorm.io/gorm"
)

// SessionTags 供场次列表、BV 查询和已打标索引共用。游戏按人工切片、未被覆盖的草稿顺序排列。
type SessionTags struct {
	Segments    int64
	Pending     int
	GameIDs     []uint
	ManualGames int
}

func (t *SessionTags) addGame(id uint) {
	if id != 0 && !slices.Contains(t.GameIDs, id) {
		t.GameIDs = append(t.GameIDs, id)
	}
}

// LoadSessionTags 仅在 ids 为 nil 时查询全部场次。只加载每场最近成功的草稿，
// 最新一次尝试的执行状态由 LoadSessionAIStatus 独立读取。
func LoadSessionTags(db *gorm.DB, ids []uint) (map[uint]SessionTags, error) {
	out := make(map[uint]SessionTags, len(ids))
	if ids != nil && len(ids) == 0 {
		return out, nil
	}
	restrict := func(q *gorm.DB) *gorm.DB {
		if ids == nil {
			return q
		}
		return q.Where("session_id IN ?", ids)
	}

	var segments []struct {
		SessionID, GameID  uint
		StartTime, EndTime float64
	}
	if err := restrict(db.Model(&model.Segment{})).
		Select("session_id, game_id, start_time, end_time").
		Where("score > ? AND shadow_hidden = ?", HideScoreThreshold, false).
		Order("start_time, uuid").Scan(&segments).Error; err != nil {
		return nil, fmt.Errorf("加载场次人工切片: %w", err)
	}
	intervals := make(map[uint][]ManualInterval)
	for _, seg := range segments {
		sid := seg.SessionID
		t := out[sid]
		t.Segments++
		t.addGame(seg.GameID)
		t.ManualGames = len(t.GameIDs)
		out[sid] = t
		intervals[sid] = append(intervals[sid], ManualInterval{Start: seg.StartTime, End: seg.EndTime})
	}

	rows, err := restrict(db.Model(&model.AIAnalysisJob{})).Scopes(LatestSuccessfulAIJobs).
		Select("session_id, drafts_json").Rows()
	if err != nil {
		return nil, fmt.Errorf("加载成功的识别任务: %w", err)
	}
	defer rows.Close()
	// 列表不需要证据、图片或游戏详情。逐行解码，避免保留整批草稿正文。
	type draftTag struct {
		Start   float64 `json:"start_time"`
		End     float64 `json:"end_time"`
		Kind    string  `json:"kind"`
		Status  string  `json:"status"`
		Adopted string  `json:"adopted_segment_uuid"`
		GameID  uint    `json:"matched_game_id"`
	}
	var drafts []draftTag
	for rows.Next() {
		var sid uint
		var raw []byte
		if err := rows.Scan(&sid, &raw); err != nil {
			return nil, err
		}
		if len(raw) == 0 {
			continue
		}
		// 复用切片时，上一行的可选字段不能保留到下一行。
		clear(drafts)
		if err := json.Unmarshal(raw, &drafts); err != nil {
			return nil, fmt.Errorf("场次 #%d 草稿格式错误: %w", sid, err)
		}
		t := out[sid]
		for _, d := range drafts {
			if !VisiblePendingDraft(model.AIDraftSegment{Status: d.Status, StartTime: d.Start, EndTime: d.End, AdoptedSegmentUUID: d.Adopted}, intervals[sid]) {
				continue
			}
			t.Pending++
			if d.Kind != model.GameTypeCategory {
				t.addGame(d.GameID)
			}
		}
		out[sid] = t
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func LoadSessionAIStatus(db *gorm.DB) (map[uint]string, error) {
	var states []struct {
		SessionID uint
		Status    string
	}
	if err := db.Model(&model.AIAnalysisJob{}).Scopes(LatestAIAttempts).
		Select("session_id, status").Scan(&states).Error; err != nil {
		return nil, fmt.Errorf("加载场次识别状态: %w", err)
	}
	out := make(map[uint]string, len(states))
	for _, row := range states {
		out[row.SessionID] = row.Status
	}
	return out, nil
}
