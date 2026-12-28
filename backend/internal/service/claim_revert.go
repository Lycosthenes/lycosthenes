package service

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// RevertClaim 先抢占仍生效的认领记录。只有成功变更状态的事务可以恢复草稿、
// 删除切片和调整账号，失败时连同状态一起回滚。
func (s *CollaborationService) RevertClaim(id uint, shadowban bool) (claim model.UnconfirmedClaimLog, alreadyReverted bool, err error) {
	err = s.db.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&model.UnconfirmedClaimLog{}).
			Where("id = ? AND status = ?", id, "active").
			Updates(map[string]any{"status": "reverted", "reverted_at": time.Now()})
		if result.Error != nil {
			return result.Error
		}
		if err := tx.First(&claim, id).Error; err != nil {
			return err
		}
		if result.RowsAffected == 0 {
			if claim.Status != "reverted" {
				return errors.New("认领记录未能撤回")
			}
			alreadyReverted = true
			return nil
		}

		if strings.HasPrefix(claim.DraftID, "u-") {
			// 后续认领的同一求助不能被旧流水重新开放。
			if err := tx.Model(&model.UnconfirmedRequest{}).
				Where("session_id = ? AND draft_id = ? AND status = ? AND claimed_segment_uuid = ?", claim.SessionID, claim.DraftID, "claimed", claim.AdoptedSegmentUUID).
				Updates(map[string]any{
					"status":               "open",
					"claimed_game_id":      0,
					"claimed_game_name":    "",
					"claimed_segment_uuid": "",
					"claimed_by":           "",
					"claimed_at":           nil,
				}).Error; err != nil {
				return err
			}
		} else if err := restoreClaimedAIDraft(tx, claim); err != nil {
			return err
		}

		if claim.AdoptedSegmentUUID != "" {
			if err := tx.Where("uuid = ?", claim.AdoptedSegmentUUID).Delete(&model.Segment{}).Error; err != nil {
				return err
			}
		}
		if shadowban && claim.SubmitterID != "" {
			return tx.Model(&model.Contributor{}).Where("user_id = ?", claim.SubmitterID).Updates(map[string]any{
				"shadowbanned": true,
				"trust_level":  model.TrustNewbie,
			}).Error
		}
		return nil
	})
	if err != nil {
		return model.UnconfirmedClaimLog{}, false, err
	}
	return claim, alreadyReverted, nil
}

func restoreClaimedAIDraft(tx *gorm.DB, claim model.UnconfirmedClaimLog) error {
	var job model.AIAnalysisJob
	q := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("session_id = ? AND status = ?", claim.SessionID, AIJobStatusDone)
	if claim.DraftJobID != 0 {
		q = q.Where("id = ?", claim.DraftJobID)
	}
	err := q.Order("id DESC").First(&job).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil // AI 任务可能已清除，仍需撤回原切片。
	}
	if err != nil {
		return err
	}
	var drafts []model.AIDraftSegment
	if err := json.Unmarshal([]byte(job.DraftsJSON), &drafts); err != nil {
		return err
	}
	for i := range drafts {
		d := &drafts[i]
		if d.ID != claim.DraftID || d.AdoptedSegmentUUID != claim.AdoptedSegmentUUID {
			continue
		}
		label := strings.TrimSpace(claim.PrevLabel)
		if !strings.HasPrefix(label, "未知游戏") {
			label = "未知游戏（待确认）"
		}
		d.MatchedGameID = nil
		d.MatchedGame = nil
		d.MatchSource = ""
		d.GameName = label
		d.SuggestedName = label
		d.SuggestedNameEN = ""
		d.SuggestedHeaderImg = ""
		d.SuggestedSteamAppID = nil
		d.SuggestedBangumiID = nil
		d.Status = "pending"
		d.AdoptedSegmentUUID = ""
		d.Evidence = "管理员已撤回错误众包认领，等待重新识别"
		job.Drafts = drafts
		return SaveJobDrafts(tx, &job)
	}
	return nil
}
