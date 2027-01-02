package api

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const assignmentLifetime = 30 * time.Minute

func releaseModeratorTasks(tx *gorm.DB, uid string) error {
	return tx.Model(&model.FeedbackReport{}).Where("status = 'open' AND moderator_id = ? AND assigned_until IS NOT NULL", uid).
		Updates(map[string]any{"moderator_id": "", "assigned_until": nil}).Error
}

// No raw models in web management responses. In particular, no submitter IDs,
// administrative notes, access information or escalation reasons.
type reviewSegment struct {
	UUID   string  `json:"uuid"`
	Game   string  `json:"game"`
	SubTag string  `json:"sub_tag,omitempty"`
	Start  float64 `json:"start"`
	End    float64 `json:"end"`
	Locked bool    `json:"locked"`
}
type reviewTask struct {
	ID         uint           `json:"id"`
	SessionID  uint           `json:"session_id"`
	BVID       string         `json:"bvid,omitempty"`
	Date       string         `json:"date,omitempty"`
	Category   string         `json:"category"`
	Message    string         `json:"message"`
	Agreements int            `json:"agreements"`
	State      string         `json:"state"`
	Until      *time.Time     `json:"until,omitempty"`
	Current    *reviewSegment `json:"current,omitempty"`
	Proposal   *reviewSegment `json:"proposal,omitempty"`
	CanResolve bool           `json:"can_resolve"`
	Revision   string         `json:"revision"`
}

func reviewReports(tx *gorm.DB) *gorm.DB {
	return tx.Model(&model.FeedbackReport{}).Where("status = ?", "open").
		Where("NOT EXISTS (SELECT 1 FROM contributors c WHERE c.user_id = feedback_reports.submitter_id AND c.shadowbanned = ?)", true)
}

func taskState(f model.FeedbackReport, uid string, now time.Time) string {
	if f.Escalation != "" {
		return "escalated"
	}
	if f.AssignedUntil == nil || !now.Before(*f.AssignedUntil) {
		return "open"
	}
	if f.ModeratorID == uid {
		return "mine"
	}
	return "busy"
}

// The read and write paths use exactly the same list of eligible proposals.
func buildReviewTasks(tx *gorm.DB, rows []model.FeedbackReport, uid string, lock bool) ([]reviewTask, error) {
	tasks := make([]reviewTask, 0, len(rows))
	if len(rows) == 0 {
		return tasks, nil
	}
	var ids []string
	var sessions []uint
	for _, r := range rows {
		sessions = append(sessions, r.SessionID)
		if r.SegmentUUID != "" {
			ids = append(ids, r.SegmentUUID)
		}
		if r.ProposedSegmentUUID != "" {
			ids = append(ids, r.ProposedSegmentUUID)
		}
	}
	var ss []model.StreamSession
	if err := tx.Select("id,stream_date").Where("id IN ?", sessions).Find(&ss).Error; err != nil {
		return nil, err
	}
	dates := map[uint]string{}
	for _, s := range ss {
		dates[s.ID] = s.StreamDate
	}
	var segs []model.Segment
	if len(ids) > 0 {
		q := tx.Preload("Game").Where("uuid IN ? AND shadow_hidden = ? AND score > ?", ids, false, service.HideScoreThreshold).
			Where("NOT EXISTS (SELECT 1 FROM contributors c WHERE c.user_id = segments.submitter_id AND c.shadowbanned = ?)", true).Order("uuid")
		if lock {
			q = q.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if err := q.Find(&segs).Error; err != nil {
			return nil, err
		}
	}
	byID := map[string]model.Segment{}
	for _, s := range segs {
		byID[s.UUID] = s
	}
	now := time.Now()
	for _, f := range rows {
		task := reviewTask{ID: f.ID, SessionID: f.SessionID, Date: dates[f.SessionID], BVID: f.BVID, Category: f.Category, Message: f.Message, Agreements: f.AgreeCount, State: taskState(f, uid, now)}
		if task.State == "mine" || task.State == "busy" {
			task.Until = f.AssignedUntil
		}
		view := func(seg model.Segment) *reviewSegment {
			if seg.UUID == "" || seg.SessionID != f.SessionID || seg.Game == nil {
				return nil
			}
			return &reviewSegment{seg.UUID, seg.Game.Name, seg.SubTag, seg.StartTime, seg.EndTime, seg.Locked}
		}
		current, proposal := byID[f.SegmentUUID], byID[f.ProposedSegmentUUID]
		task.Current, task.Proposal = view(current), view(proposal)
		if task.Current != nil && current.BVID != "" {
			task.BVID = current.BVID
		}
		if task.State == "mine" && task.Current != nil && task.Proposal != nil && dates[f.SessionID] != "" &&
			!current.Locked && !proposal.Locked && current.UUID != proposal.UUID && f.ProposedBy != "" &&
			f.ProposedBy == proposal.SubmitterID && f.ProposedBy != uid && f.SubmitterID != uid && current.SubmitterID != uid &&
			proposal.StartTime >= 0 && proposal.EndTime-proposal.StartTime >= 10 {
			overlap := math.Min(current.EndTime, proposal.EndTime) - math.Max(current.StartTime, proposal.StartTime)
			task.CanResolve = overlap >= 0.55*math.Max(current.EndTime-current.StartTime, proposal.EndTime-proposal.StartTime)
		}
		// Bind the action to what was actually shown, including both candidate versions.
		data, err := json.Marshal([]any{task, f.UpdatedAt, f.ModeratorID, f.ProposedBy, current.UpdatedAt, proposal.UpdatedAt})
		if err != nil {
			return nil, err
		}
		task.Revision = fmt.Sprintf("%x", sha256.Sum256(data))
		tasks = append(tasks, task)
	}
	return tasks, nil
}

func (s *Server) moderationTasks(c *gin.Context) {
	page, err := strconv.Atoi(c.DefaultQuery("page", "1"))
	if err != nil || page < 1 || page > 100000 {
		c.JSON(400, gin.H{"error": "页码无效"})
		return
	}
	const limit = 50
	db := s.db.WithContext(c.Request.Context())
	var rows []model.FeedbackReport
	q := reviewReports(db).Order("CASE WHEN COALESCE(escalation, '') = '' THEN 0 ELSE 1 END, agree_count DESC, id DESC").Offset((page - 1) * limit).Limit(limit + 1)
	if queryFailed(c, q.Find(&rows).Error) {
		return
	}
	more := len(rows) > limit
	if more {
		rows = rows[:limit]
	}
	items, err := buildReviewTasks(db, rows, s.extractPublicUserID(c), false)
	if queryFailed(c, err) {
		return
	}
	c.JSON(200, gin.H{"items": items, "more": more})
}

func (s *Server) moderationConflicts(c *gin.Context) {
	groups, err := s.detectOverlapConflicts()
	if queryFailed(c, err) {
		return
	}
	out := make([]gin.H, 0, len(groups))
	for _, g := range groups {
		parts := make([]reviewSegment, 0, len(g.Segments))
		for _, p := range g.Segments {
			parts = append(parts, reviewSegment{p.UUID, p.GameName, p.SubTag, p.StartTime, p.EndTime, p.Locked})
		}
		out = append(out, gin.H{"session_id": g.SessionID, "date": g.StreamDate, "bvid": g.PrimaryBVID, "overlap": g.OverlapSec, "reason": g.Reason, "segments": parts})
	}
	c.JSON(200, gin.H{"items": out})
}

func (s *Server) moderationHistory(c *gin.Context) {
	var rows []struct {
		Action    string    `json:"action"`
		TargetID  string    `json:"target_id"`
		CreatedAt time.Time `json:"created_at"`
	}
	err := s.db.WithContext(c.Request.Context()).Model(&model.AuditLog{}).Select("action,target_id,created_at").
		Where("actor_id = ? AND target_type = ? AND action IN ?", s.extractPublicUserID(c), "feedback", []string{"moderation_assign", "moderation_release", "moderation_resolve", "moderation_escalate"}).
		Order("id DESC").Limit(100).Find(&rows).Error
	if queryFailed(c, err) {
		return
	}
	c.JSON(200, gin.H{"items": rows})
}

var errReviewChanged = errors.New("review changed")

func (s *Server) moderateFeedback(op string) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.ParseUint(c.Param("id"), 10, 63)
		if err != nil || id == 0 {
			c.JSON(400, gin.H{"error": "反馈编号无效"})
			return
		}
		var req struct {
			Revision string `json:"revision"`
			Reason   string `json:"reason"`
		}
		if !strictModerationJSON(c, &req) {
			return
		}
		req.Reason = strings.TrimSpace(req.Reason)
		n := utf8.RuneCountInString(req.Reason)
		if len(req.Revision) != 64 || (op == "escalate" && (n < 2 || n > 300 || strings.IndexFunc(req.Reason, unicode.IsControl) >= 0)) || (op != "escalate" && n != 0) {
			c.JSON(400, gin.H{"error": "版本号无效或转交原因不符合要求，请填写 2 至 300 字单行说明"})
			return
		}
		uid := s.extractPublicUserID(c)
		err = s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
			var f model.FeedbackReport
			if err := reviewReports(tx).Clauses(clause.Locking{Strength: "UPDATE"}).First(&f, id).Error; err != nil {
				return err
			}
			tasks, err := buildReviewTasks(tx, []model.FeedbackReport{f}, uid, true)
			if err != nil {
				return err
			}
			task := tasks[0]
			if task.Revision != req.Revision {
				return errReviewChanged
			}
			changes := map[string]any{"moderator_id": "", "assigned_until": nil}
			next := "open"
			switch op {
			case "assign":
				if task.State != "open" {
					return errReviewChanged
				}
				changes["moderator_id"] = uid
				changes["assigned_until"] = time.Now().Add(assignmentLifetime)
				next = "assigned"
			case "release":
				if task.State != "mine" {
					return errReviewChanged
				}
			case "escalate":
				if task.State != "mine" && task.State != "open" {
					return errReviewChanged
				}
				changes["escalation"] = req.Reason
				changes["moderator_id"] = uid
				next = "escalated"
			case "resolve":
				if !task.CanResolve {
					return errReviewChanged
				}
				changes["status"] = "resolved"
				changes["resolved_by"] = f.ProposedBy
				changes["admin_note"] = "协作管理者已核验社区修正提议"
				next = "resolved"
			default:
				return errReviewChanged
			}
			result := tx.Model(&f).Where("status = 'open'").Updates(changes)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return errReviewChanged
			}
			detail, err := json.Marshal(gin.H{"before": task.State, "after": next, "revision": req.Revision, "reason": req.Reason, "proposal": f.ProposedSegmentUUID})
			if err != nil {
				return err
			}
			return tx.Create(&model.AuditLog{ActorID: uid, Action: "moderation_" + op, TargetType: "feedback", TargetID: strconv.FormatUint(id, 10), Detail: string(detail)}).Error
		})
		switch {
		case errors.Is(err, errReviewChanged), errors.Is(err, gorm.ErrRecordNotFound):
			c.JSON(409, gin.H{"error": "任务已变更或不满足操作条件，请刷新后核对"})
		case err != nil:
			c.JSON(500, gin.H{"error": "操作未保存，请稍后重试"})
		default:
			c.JSON(200, gin.H{"ok": true})
		}
	}
}
