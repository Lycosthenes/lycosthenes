package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"biliup-clip/backend/internal/model"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type AdoptDraftsResult struct {
	AdoptedCount   int                  `json:"adopted_count"`
	Segments       []model.Segment      `json:"segments"`
	Job            *model.AIAnalysisJob `json:"job"`
	FailedDraftIDs []string             `json:"failed_draft_ids,omitempty"`
}

// AdoptDrafts 每条草稿独立提交。失败的草稿保留原状，重试不会重复采纳已经入库的条目。
func (a *AIAutoTagService) AdoptDrafts(
	ctx context.Context, sessionID uint, draftIDs []string, minConfidence int,
	pubUserID, nickname string, isAdmin bool, draftJobID ...uint,
) (*AdoptDraftsResult, error) {
	job, err := a.draftSource(sessionID, draftJobID)
	if err != nil {
		return nil, err
	}
	if job == nil || job.Status != AIJobStatusDone || len(job.Drafts) == 0 {
		return nil, errors.New("当前直播场次尚无 AI 分析草稿")
	}

	intervals, err := loadManualIntervals(a.db.WithContext(ctx), sessionID)
	if err != nil {
		return nil, err
	}
	want := make(map[string]bool)
	for _, id := range draftIDs {
		if id = strings.TrimSpace(id); id != "" {
			want[id] = true
		}
	}

	result := &AdoptDraftsResult{Job: job}
	var firstErr error
	var stale bool
	for i, d := range job.Drafts {
		if !VisiblePendingDraft(d, intervals) || d.EndTime <= d.StartTime+3 {
			continue
		}
		if len(want) > 0 && !want[d.ID] || len(want) == 0 && minConfidence > 0 && d.Confidence < minConfidence {
			continue
		}
		if d.MatchedGameID == nil && isUnconfirmedPlaceholderName(d.GameName) {
			continue
		}
		// 快照过期后不继续提交其余条目，避免采纳未经本次审核的新内容。
		if stale || ctx.Err() != nil {
			result.FailedDraftIDs = append(result.FailedDraftIDs, d.ID)
			if firstErr == nil {
				firstErr = ctx.Err()
			}
			continue
		}
		seg, err := a.adoptDraft(ctx, job, i, pubUserID, strings.TrimSpace(nickname), isAdmin)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			result.FailedDraftIDs = append(result.FailedDraftIDs, d.ID)
			stale = errors.Is(err, ErrDraftChanged)
			continue
		}
		result.Segments = append(result.Segments, seg)
		intervals = append(intervals, ManualInterval{Start: seg.StartTime, End: seg.EndTime})
		if a.consensus != nil {
			a.consensus.InvalidateSession(sessionID)
		}
	}
	result.AdoptedCount = len(result.Segments)
	if stale {
		latest, err := a.draftSource(sessionID, nil)
		if err == nil && latest != nil {
			result.Job = latest
		}
	}
	if result.AdoptedCount == 0 && firstErr != nil {
		return nil, firstErr
	}
	return result, nil
}

func (a *AIAutoTagService) adoptDraft(ctx context.Context, job *model.AIAnalysisJob, index int, userID, nickname string, admin bool) (model.Segment, error) {
	// 草稿共享同一列。事务只修改副本，提交成功后才推进批量操作的快照。
	next := *job
	next.Drafts = slices.Clone(job.Drafts)
	d := &next.Drafts[index]
	game, err := a.prepareDraftGame(ctx, d)
	if err != nil {
		return model.Segment{}, err
	}

	seg := model.Segment{
		UUID: uuid.NewString(), SessionID: job.SessionID, BVID: job.BVID,
		StartTime: d.StartTime, EndTime: d.EndTime, SubTag: strings.TrimSpace(d.SubTag),
		Note: strings.TrimSpace(d.Note), SubmitterID: userID, Upvotes: 1, Score: 1, Locked: admin,
	}
	if seg.Note == "" {
		seg.Note = "AI 识别 · 人工确认"
	}
	err = a.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if game.ID == 0 {
			if err := requireDraftWrite(tx.Create(game), "创建游戏"); err != nil {
				return err
			}
		}
		seg.GameID = game.ID
		d.MatchedGameID, d.MatchedGame = &game.ID, game
		d.Status, d.AdoptedSegmentUUID = AIDraftStatusAdopted, seg.UUID
		if err := saveCurrentDrafts(tx, &next); err != nil {
			return err
		}
		if err := requireDraftWrite(tx.Create(&seg), "创建切片"); err != nil {
			return err
		}
		vote := model.SegmentVote{SegmentUUID: seg.UUID, UserID: userID, Direction: 1}
		if err := requireDraftWrite(tx.Create(&vote), "创建投票"); err != nil {
			return err
		}

		contributor := model.Contributor{UserID: userID, Nickname: nickname, Reputation: 1, TotalSegments: 1}
		updates := map[string]any{
			"reputation":     gorm.Expr("contributors.reputation + 1"),
			"total_segments": gorm.Expr("contributors.total_segments + 1"),
		}
		if nickname != "" {
			updates["nickname"] = nickname
		}
		return requireDraftWrite(tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}},
			DoUpdates: clause.Assignments(updates),
		}).Create(&contributor), "更新贡献积分")
	})
	if err != nil {
		return model.Segment{}, err
	}
	*job = next
	seg.Game = game
	seg.Adopted = true
	return seg, nil
}

func requireDraftWrite(res *gorm.DB, action string) error {
	if res.Error != nil {
		return fmt.Errorf("%s: %w", action, res.Error)
	}
	if res.RowsAffected != 1 {
		return fmt.Errorf("%s失败，写入了 %d 条记录", action, res.RowsAffected)
	}
	return nil
}
