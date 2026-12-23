package api

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// PublicFeedbackDTO 脱敏后的公开纠错反馈，用于游戏详情页所有观众共同查看避坑与互动
type PublicFeedbackDTO struct {
	ID          uint      `json:"id"`
	SessionID   uint      `json:"session_id"`
	BVID        string    `json:"bvid,omitempty"`
	SegmentUUID string    `json:"segment_uuid,omitempty"`
	Category    string    `json:"category"`
	Message     string    `json:"message"`
	Nickname    string    `json:"nickname"`
	AgreeCount  int       `json:"agree_count"`
	Status      string    `json:"status"` // open | resolved
	AdminNote   string    `json:"admin_note,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func defaultFeedbackMessageForCategory(cat string) string {
	switch cat {
	case "too_early":
		return "标记偏早，空降过去还没开始玩这款游戏"
	case "too_late":
		return "标记偏晚，开头漏了一段游玩过程"
	case "wrong_end":
		return "结束时间不准确"
	case "wrong_game":
		return "游戏名称认错了"
	case "source_issue":
		return "跳转时间/片源偏移有误"
	case "wrong_time":
		return "起止时间不准确"
	case "split_session":
		return "同场断播或场次需要合并"
	default:
		return ""
	}
}

func toPublicFeedbackDTO(r model.FeedbackReport) PublicFeedbackDTO {
	nick := strings.TrimSpace(r.Nickname)
	if nick == "" {
		nick = "热心观众"
	}
	return PublicFeedbackDTO{
		ID:          r.ID,
		SessionID:   r.SessionID,
		BVID:        r.BVID,
		SegmentUUID: r.SegmentUUID,
		Category:    r.Category,
		Message:     r.Message,
		Nickname:    nick,
		AgreeCount:  r.AgreeCount,
		Status:      r.Status,
		AdminNote:   strings.TrimSpace(r.AdminNote),
		CreatedAt:   r.CreatedAt,
		UpdatedAt:   r.UpdatedAt,
	}
}

// loadPublicFeedbacksBySegments 批量读取多条切片对应的公开反馈（自动排除 ignored 与已被 Shadowban 用户的记录）
func (s *Server) loadPublicFeedbacksBySegments(segUUIDs []string) map[string][]PublicFeedbackDTO {
	res := make(map[string][]PublicFeedbackDTO)
	if len(segUUIDs) == 0 {
		return res
	}
	uniq := make([]string, 0, len(segUUIDs))
	seen := make(map[string]bool, len(segUUIDs))
	for _, u := range segUUIDs {
		u = strings.TrimSpace(u)
		if u != "" && !seen[u] {
			seen[u] = true
			uniq = append(uniq, u)
		}
	}
	if len(uniq) == 0 {
		return res
	}

	var rows []model.FeedbackReport
	s.db.Where("segment_uuid IN ? AND status IN ?", uniq, []string{"open", "resolved"}).
		Order("CASE WHEN status = 'open' THEN 0 ELSE 1 END, agree_count DESC, id DESC").
		Find(&rows)
	if len(rows) == 0 {
		return res
	}

	// 批量排查被 Shadowban 的提交者，被影封用户的反馈立即从公网隐身
	subIDs := make([]string, 0, len(rows))
	subSeen := make(map[string]bool)
	for _, r := range rows {
		if r.SubmitterID != "" && !subSeen[r.SubmitterID] {
			subSeen[r.SubmitterID] = true
			subIDs = append(subIDs, r.SubmitterID)
		}
	}
	bannedSet := make(map[string]bool)
	if len(subIDs) > 0 {
		var banned []string
		s.db.Model(&model.Contributor{}).
			Where("user_id IN ? AND shadowbanned = ?", subIDs, true).
			Pluck("user_id", &banned)
		for _, uid := range banned {
			bannedSet[uid] = true
		}
	}

	const maxPerSegment = 20
	for _, r := range rows {
		if r.SubmitterID != "" && bannedSet[r.SubmitterID] {
			continue
		}
		list := res[r.SegmentUUID]
		if len(list) >= maxPerSegment {
			continue
		}
		res[r.SegmentUUID] = append(list, toPublicFeedbackDTO(r))
	}
	return res
}

// POST /api/v1/feedback — 普通观众或贡献者提交公开纠错/异常反馈（仅追加写入，不含任何删除权限）
func (s *Server) handleCreateFeedback(c *gin.Context) {
	if !s.checkPublicWriteGate(c, 0, s.isAdmin(c)) {
		return
	}
	var req struct {
		SessionID   uint   `json:"session_id"`
		BVID        string `json:"bvid"`
		SegmentUUID string `json:"segment_uuid"`
		Category    string `json:"category"`
		Message     string `json:"message"`
		Nickname    string `json:"nickname"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数格式有误"})
		return
	}

	cat := strings.TrimSpace(req.Category)
	switch cat {
	case "too_early", "too_late", "wrong_end", "wrong_game", "source_issue", "wrong_time", "split_session", "other":
	default:
		cat = "other"
	}

	msg := strings.TrimSpace(req.Message)
	if msg == "" {
		msg = defaultFeedbackMessageForCategory(cat)
	}
	if len([]rune(msg)) < 2 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请填写至少 2 个字的反馈说明"})
		return
	}
	if len([]rune(msg)) > 600 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "反馈内容不能超过 600 字"})
		return
	}

	pubUserID := s.extractPublicUserID(c)
	ipHash := s.hashClientIP(c)

	// 防刷频控：非管理员同一 IP 15 秒内限 1 条、1 小时内限 15 条
	if !s.isAdmin(c) && ipHash != "" {
		now := time.Now()
		var recentCnt int64
		s.db.Model(&model.FeedbackReport{}).
			Where("ip_hash = ? AND created_at > ?", ipHash, now.Add(-15*time.Second)).
			Count(&recentCnt)
		if recentCnt > 0 {
			c.JSON(http.StatusTooManyRequests, gin.H{"error": "提交太频繁啦，请稍等 15 秒后再试"})
			return
		}
		var hourCnt int64
		s.db.Model(&model.FeedbackReport{}).
			Where("ip_hash = ? AND created_at > ?", ipHash, now.Add(-1*time.Hour)).
			Count(&hourCnt)
		if hourCnt >= 15 {
			c.JSON(http.StatusTooManyRequests, gin.H{"error": "每小时最多提交 15 条纠错反馈，请稍后再试"})
			return
		}
	}

	bvid := strings.TrimSpace(req.BVID)
	segUUID := strings.TrimSpace(req.SegmentUUID)
	sessID := req.SessionID

	if sessID == 0 && bvid != "" {
		var v model.Video
		if err := s.db.Select("session_id").Where("bvid = ?", bvid).First(&v).Error; err == nil {
			sessID = v.SessionID
		}
	}
	if sessID == 0 && segUUID != "" && !strings.HasPrefix(segUUID, "ai-draft-") {
		var seg model.Segment
		if err := s.db.Select("session_id, bvid").Where("uuid = ?", segUUID).First(&seg).Error; err == nil {
			sessID = seg.SessionID
			if bvid == "" {
				bvid = seg.BVID
			}
		}
	}

	nick := strings.TrimSpace(req.Nickname)
	if len([]rune(nick)) > 24 {
		nick = string([]rune(nick)[:24])
	}

	report := model.FeedbackReport{
		SessionID:   sessID,
		BVID:        bvid,
		SegmentUUID: segUUID,
		Category:    cat,
		Message:     msg,
		SubmitterID: pubUserID,
		Nickname:    nick,
		IPHash:      ipHash,
		AgreeCount:  0,
		Status:      "open",
	}
	if err := s.db.Create(&report).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存反馈失败: " + err.Error()})
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"ok":              true,
		"feedback":        report,
		"public_feedback": toPublicFeedbackDTO(report),
	})
}

// POST /api/v1/feedback/:id/agree — 观众对某条公开纠错反馈点击「同感 +1」（同用户/IP 去重，防重复刷票）
func (s *Server) handleAgreeFeedback(c *gin.Context) {
	if !s.checkPublicWriteGate(c, 0, s.isAdmin(c)) {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的反馈 ID"})
		return
	}

	var report model.FeedbackReport
	if err := s.db.First(&report, uint(id)).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "反馈记录不存在"})
		return
	}
	if report.Status == "ignored" {
		c.JSON(http.StatusNotFound, gin.H{"error": "该反馈不可操作"})
		return
	}

	voterKey := strings.TrimSpace(s.extractPublicUserID(c))
	if voterKey != "" {
		voterKey = "u:" + voterKey
	} else {
		voterKey = "ip:" + s.hashClientIP(c)
	}

	var existing model.FeedbackAgreement
	if err := s.db.Where("feedback_id = ? AND voter_key = ?", report.ID, voterKey).First(&existing).Error; err == nil {
		c.JSON(http.StatusOK, gin.H{
			"ok":             true,
			"id":             report.ID,
			"agree_count":    report.AgreeCount,
			"already_agreed": true,
		})
		return
	}

	err = s.db.Transaction(func(tx *gorm.DB) error {
		ag := model.FeedbackAgreement{
			FeedbackID: report.ID,
			VoterKey:   voterKey,
		}
		if err := tx.Create(&ag).Error; err != nil {
			return err
		}
		return tx.Model(&model.FeedbackReport{}).
			Where("id = ?", report.ID).
			UpdateColumn("agree_count", gorm.Expr("agree_count + 1")).Error
	})
	if err != nil {
		// 并发重复点击时安全回读
		_ = s.db.First(&report, report.ID).Error
		c.JSON(http.StatusOK, gin.H{
			"ok":             true,
			"id":             report.ID,
			"agree_count":    report.AgreeCount,
			"already_agreed": true,
		})
		return
	}

	_ = s.db.First(&report, report.ID).Error
	c.JSON(http.StatusOK, gin.H{
		"ok":             true,
		"id":             report.ID,
		"agree_count":    report.AgreeCount,
		"already_agreed": false,
	})
}

// GET /api/v1/admin/feedback?status=open|resolved|ignored|all — 管理员后台查看用户纠错反馈收件箱
func (s *Server) handleAdminListFeedback(c *gin.Context) {
	status := strings.TrimSpace(c.DefaultQuery("status", "open"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	if limit <= 0 || limit > 300 {
		limit = 100
	}

	tx := s.db.Model(&model.FeedbackReport{})
	if status != "" && status != "all" {
		tx = tx.Where("status = ?", status)
	}

	var items []model.FeedbackReport
	tx.Order("CASE WHEN status = 'open' THEN 0 ELSE 1 END, agree_count DESC, id DESC").Limit(limit).Find(&items)

	// 附带关联场次日期/标题，便于管理员一键跳转排查
	sessIDs := make([]uint, 0, len(items))
	seen := make(map[uint]bool)
	for _, it := range items {
		if it.SessionID > 0 && !seen[it.SessionID] {
			seen[it.SessionID] = true
			sessIDs = append(sessIDs, it.SessionID)
		}
	}
	sessMap := make(map[uint]model.StreamSession)
	if len(sessIDs) > 0 {
		var sessions []model.StreamSession
		s.db.Select("id, stream_date, title").Where("id IN ?", sessIDs).Find(&sessions)
		for _, sess := range sessions {
			sessMap[sess.ID] = sess
		}
	}

	type feedbackDTO struct {
		model.FeedbackReport
		SessionDate  string `json:"session_date,omitempty"`
		SessionTitle string `json:"session_title,omitempty"`
	}
	out := make([]feedbackDTO, 0, len(items))
	for _, it := range items {
		row := feedbackDTO{FeedbackReport: it}
		if sess, ok := sessMap[it.SessionID]; ok {
			row.SessionDate = sess.StreamDate
			row.SessionTitle = sess.Title
		}
		out = append(out, row)
	}

	var openCount int64
	s.db.Model(&model.FeedbackReport{}).Where("status = ?", "open").Count(&openCount)

	c.JSON(http.StatusOK, gin.H{
		"items":      out,
		"open_count": openCount,
	})
}

// PATCH /api/v1/admin/feedback/:id — 管理员标记反馈为已处理/忽略并记录公开处理说明
func (s *Server) handleAdminPatchFeedback(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的反馈 ID"})
		return
	}
	var report model.FeedbackReport
	if err := s.db.First(&report, uint(id)).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "反馈记录不存在"})
		return
	}
	var req struct {
		Status    *string `json:"status"`
		AdminNote *string `json:"admin_note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.Status != nil {
		st := strings.TrimSpace(*req.Status)
		if st == "open" || st == "resolved" || st == "ignored" {
			report.Status = st
		}
	}
	if req.AdminNote != nil {
		report.AdminNote = strings.TrimSpace(*req.AdminNote)
	}
	if err := s.db.Save(&report).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.writeAuditLog(c, "patch_feedback", "feedback", fmt.Sprintf("%d", report.ID), fmt.Sprintf("status=%s note=%s", report.Status, report.AdminNote))
	c.JSON(http.StatusOK, report)
}
