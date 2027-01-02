package service

import (
	"errors"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type CollaborationService struct {
	db *gorm.DB
}

func NewCollaborationService(db *gorm.DB) *CollaborationService {
	return &CollaborationService{db: db}
}

var (
	ErrRequestClosed  = errors.New("community request is no longer open")
	ErrSegmentChanged = errors.New("segment changed before it could be returned")
)

func (s *CollaborationService) CreateRequest(request *model.UnconfirmedRequest) error {
	return s.db.Create(request).Error
}

type DraftClaim struct {
	DraftJobID  uint
	SessionID   uint
	DraftID     string
	Game        model.Game
	SubTag      string
	Contributor model.Contributor
	IPHash      string
	Admin       bool
}

// ClaimRequest reserves the request before inserting anything that grants credit.
func (s *CollaborationService) ClaimRequest(in DraftClaim) (string, error) {
	var request model.UnconfirmedRequest
	if err := s.db.Where("session_id = ? AND draft_id = ?", in.SessionID, in.DraftID).First(&request).Error; err != nil {
		return "", err
	}
	if request.Status != "open" {
		return "", ErrRequestClosed
	}

	segmentID := uuid.NewString()
	userID := in.Contributor.UserID
	err := s.db.Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&request).Where("status = ?", "open").Updates(map[string]any{
			"status":               "claimed",
			"claimed_game_id":      in.Game.ID,
			"claimed_game_name":    in.Game.Name,
			"claimed_segment_uuid": segmentID,
			"claimed_by":           userID,
			"claimed_at":           time.Now(),
		})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrRequestClosed
		}
		seg := model.Segment{
			UUID: segmentID, SessionID: request.SessionID, BVID: request.BVID,
			StartTime: request.StartTime, EndTime: request.EndTime,
			GameID: in.Game.ID, SubTag: in.SubTag, Note: "协作广场帮认确认",
			SubmitterID: userID, Locked: in.Admin,
		}
		if err := createVotedSegment(tx, &seg, in.Contributor.TrustLevel, in.IPHash); err != nil {
			return err
		}
		nickname := strings.TrimSpace(in.Contributor.Nickname)
		if nickname == "" {
			nickname = "热心观众"
		}
		log := model.UnconfirmedClaimLog{
			SessionID: request.SessionID, DraftID: request.DraftID,
			PrevLabel: "社区求助: " + request.ClueNote,
			StartTime: seg.StartTime, EndTime: seg.EndTime,
			GameID: in.Game.ID, GameName: in.Game.Name, SubTag: in.SubTag,
			AdoptedSegmentUUID: segmentID, SubmitterID: userID,
			Nickname: nickname, IPHash: in.IPHash, Status: "active",
		}
		if err := tx.Create(&log).Error; err != nil {
			return err
		}
		if err := creditSegment(tx, userID, 2); err != nil {
			return err
		}
		if err := NewCollaborationService(tx).SyncManualCoveredDrafts(request.SessionID); err != nil {
			return err
		}
		if request.SubmitterID != "" && request.SubmitterID != userID {
			return tx.Model(&model.Contributor{}).Where("user_id = ?", request.SubmitterID).
				UpdateColumn("reputation", gorm.Expr("reputation + 1")).Error
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return segmentID, nil
}

func createVotedSegment(tx *gorm.DB, seg *model.Segment, trustLevel int, ipHash string) error {
	if seg.BVID == "" {
		var v model.Video
		err := tx.Where("session_id = ?", seg.SessionID).
			Order("CASE WHEN source_type = 'official' THEN 0 ELSE 1 END, id ASC").First(&v).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		seg.BVID = v.BVID
	}
	seg.Upvotes = 1
	seg.Score = VoteWeight(trustLevel, seg.Locked)
	if err := tx.Create(seg).Error; err != nil {
		return err
	}
	return tx.Create(&model.SegmentVote{
		SegmentUUID: seg.UUID, UserID: seg.SubmitterID, Direction: 1,
		Weight: seg.Score, IPHash: ipHash,
	}).Error
}

func creditSegment(tx *gorm.DB, userID string, reputation int) error {
	return tx.Model(&model.Contributor{}).Where("user_id = ?", userID).Updates(map[string]any{
		"total_segments": gorm.Expr("total_segments + 1"),
		"reputation":     gorm.Expr("reputation + ?", reputation),
	}).Error
}

// ReturnSegment rechecks ownership and lock status at deletion time. Only the
// caller that removed the segment can create a replacement request.
func (s *CollaborationService) ReturnSegment(request *model.UnconfirmedRequest, admin bool) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		q := tx.Where("uuid = ? AND session_id = ?", request.OriginSegmentUUID, request.SessionID)
		if !admin {
			q = q.Where("submitter_id = ? AND locked = ?", request.SubmitterID, false)
		}
		res := q.Delete(&model.Segment{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrSegmentChanged
		}
		return tx.Create(request).Error
	})
}

func (s *CollaborationService) DismissRequest(id uint) (model.UnconfirmedRequest, error) {
	var request model.UnconfirmedRequest
	if err := s.db.First(&request, id).Error; err != nil {
		return request, err
	}
	res := s.db.Model(&request).Where("status = ?", "open").Update("status", "dismissed")
	if res.Error == nil && res.RowsAffected == 0 {
		return request, ErrRequestClosed
	}
	return request, res.Error
}

func (s *CollaborationService) CoverRequest(id uint, gameID uint, segmentUUID string) (bool, error) {
	res := s.db.Model(&model.UnconfirmedRequest{}).Where("id = ? AND status = ?", id, "open").Updates(map[string]any{
		"status":               "covered",
		"claimed_game_id":      gameID,
		"claimed_segment_uuid": segmentUUID,
	})
	return res.RowsAffected > 0, res.Error
}

// VoteWeight 按信任等级计算单票权重（Lv.0 新手极低权重，废除小号恶意踩票）
func VoteWeight(trustLevel int, isAdmin bool) int {
	if isAdmin || trustLevel == model.TrustAdmin {
		return 10
	}
	switch trustLevel {
	case model.TrustTrusted, model.TrustModerator:
		return 6
	case model.TrustRegular:
		return 2
	default:
		// Lv.0 新手：赞/踩均仅计 1 权重（无法单人把正常 2 权重切片踩到 HideScoreThreshold=-4 以下）
		return 1
	}
}
