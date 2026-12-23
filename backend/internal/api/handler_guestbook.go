package api

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"biliup-clip/backend/internal/model"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm/clause"
)

const SettingKeyGuestbookMode = "guestbook_mode"

var externalURLRe = regexp.MustCompile(`(?i)(https?://|www\.[a-z0-9-]+\.[a-z]{2,})`)
var multiNewlineRe = regexp.MustCompile(`\n{3,}`)

func (s *Server) getGuestbookMode() string {
	var st model.AppSetting
	if err := s.db.Where("key = ?", SettingKeyGuestbookMode).First(&st).Error; err == nil {
		switch strings.TrimSpace(st.Value) {
		case "open", "readonly", "hidden":
			return strings.TrimSpace(st.Value)
		}
	}
	return "open"
}

type guestbookMessageView struct {
	model.GuestbookMessage
	TrustLevel int  `json:"trust_level"`
	IsMine     bool `json:"is_mine,omitempty"`
}

func (s *Server) enrichGuestbookViews(rows []model.GuestbookMessage, pubUserID string, includeAdminFields bool) []guestbookMessageView {
	userIDs := make([]string, 0, len(rows))
	seen := make(map[string]bool, len(rows))
	for _, r := range rows {
		if r.SubmitterID != "" && !seen[r.SubmitterID] {
			seen[r.SubmitterID] = true
			userIDs = append(userIDs, r.SubmitterID)
		}
	}
	trustMap := make(map[string]int, len(userIDs))
	if len(userIDs) > 0 {
		var contribs []model.Contributor
		s.db.Select("user_id, trust_level").Where("user_id IN ?", userIDs).Find(&contribs)
		for _, ct := range contribs {
			trustMap[ct.UserID] = ct.TrustLevel
		}
	}

	out := make([]guestbookMessageView, 0, len(rows))
	for _, r := range rows {
		item := r
		if !includeAdminFields {
			item.Hidden = false
			item.ShadowHidden = false
		}
		out = append(out, guestbookMessageView{
			GuestbookMessage: item,
			TrustLevel:       trustMap[r.SubmitterID],
			IsMine:           pubUserID != "" && r.SubmitterID == pubUserID,
		})
	}
	return out
}

// GET /api/v1/guestbook — 公开读取临时反馈留言区（禁用 CDN 边缘缓存，发完立即可见）
func (s *Server) handleListGuestbook(c *gin.Context) {
	c.Header("Cache-Control", "no-cache")
	c.Header("CDN-Cache-Control", "no-store")

	mode := s.getGuestbookMode()
	admin := s.isAdmin(c)
	if mode == "hidden" && !admin {
		c.JSON(http.StatusOK, gin.H{
			"mode":  "hidden",
			"items": []guestbookMessageView{},
			"total": 0,
		})
		return
	}

	category := strings.TrimSpace(c.Query("category"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	pubUserID := s.extractPublicUserID(c)

	q := s.db.Model(&model.GuestbookMessage{}).Where("hidden = ?", false)
	if pubUserID != "" {
		// 被影封的用户仅自己可见自己的留言，对其他观众完全不可见
		q = q.Where("shadow_hidden = ? OR submitter_id = ?", false, pubUserID)
	} else {
		q = q.Where("shadow_hidden = ?", false)
	}
	if category == "bug" || category == "suggestion" || category == "other" {
		q = q.Where("category = ?", category)
	}

	var rows []model.GuestbookMessage
	if err := q.Order("pinned DESC, created_at DESC").Limit(limit).Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	views := s.enrichGuestbookViews(rows, pubUserID, false)
	c.JSON(http.StatusOK, gin.H{
		"mode":  mode,
		"items": views,
		"total": len(views),
	})
}

// POST /api/v1/guestbook — 公网发布临时反馈留言（含冷却、频控、去重、Lv.0 外链拦截与暗影封禁）
func (s *Server) handleCreateGuestbookMessage(c *gin.Context) {
	pubUserID := s.extractPublicUserID(c)
	if pubUserID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "缺少客户端匿名身份密钥 X-Private-User-ID"})
		return
	}
	admin := s.isAdmin(c)
	if !admin && s.loadSiteRuntimeSettings().ReadonlyMode {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "站点当前处于只读维护模式，暂时暂停发布新留言"})
		return
	}
	mode := s.getGuestbookMode()
	if mode != "open" && !admin {
		c.JSON(http.StatusForbidden, gin.H{"error": "当前临时反馈留言区已停止收集新留言"})
		return
	}

	var req struct {
		Category   string `json:"category"`
		Content    string `json:"content"`
		Nickname   string `json:"nickname"`
		DeviceType string `json:"device_type"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数格式错误"})
		return
	}

	content := strings.TrimSpace(strings.ReplaceAll(req.Content, "\r\n", "\n"))
	content = multiNewlineRe.ReplaceAllString(content, "\n\n")
	runeCount := utf8.RuneCountInString(content)
	if runeCount < 2 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "留言内容至少需要 2 个字"})
		return
	}
	if runeCount > 400 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "留言内容请控制在 400 字以内"})
		return
	}

	category := strings.TrimSpace(req.Category)
	switch category {
	case "bug", "suggestion", "other":
	default:
		category = "suggestion"
	}

	deviceType := strings.TrimSpace(req.DeviceType)
	if deviceType != "mobile" && deviceType != "desktop" {
		deviceType = "desktop"
	}

	ipHash := s.hashClientIP(c)
	contrib, err := s.getOrInitContributor(s.db, pubUserID, req.Nickname, ipHash)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// 新访客 Lv.0 禁止贴外部 URL，防止广告机器人刷外链
	if !admin && contrib.TrustLevel == model.TrustNewbie && externalURLRe.MatchString(content) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "为防广告外链，新访客留言暂不支持包含外部网址链接（可直接写 BV 号或文字描述）"})
		return
	}

	// 冷却与频控（30 秒内最多 1 条、1 小时内最多 10 条、10 分钟内禁复读）
	if !admin {
		now := time.Now()
		var recentCnt int64
		s.db.Model(&model.GuestbookMessage{}).
			Where("(submitter_id = ? OR ip_hash = ?) AND created_at > ?", pubUserID, ipHash, now.Add(-30*time.Second)).
			Count(&recentCnt)
		if recentCnt > 0 {
			c.JSON(http.StatusTooManyRequests, gin.H{"error": "发言太快啦，请间隔 30 秒后再提交"})
			return
		}

		var hourCnt int64
		s.db.Model(&model.GuestbookMessage{}).
			Where("(submitter_id = ? OR ip_hash = ?) AND created_at > ?", pubUserID, ipHash, now.Add(-time.Hour)).
			Count(&hourCnt)
		if hourCnt >= 10 {
			c.JSON(http.StatusTooManyRequests, gin.H{"error": "本小时内留言已达上限（10 条），请稍后再试"})
			return
		}

		var dupCnt int64
		s.db.Model(&model.GuestbookMessage{}).
			Where("(submitter_id = ? OR ip_hash = ?) AND content = ? AND created_at > ?", pubUserID, ipHash, content, now.Add(-10*time.Minute)).
			Count(&dupCnt)
		if dupCnt > 0 {
			c.JSON(http.StatusConflict, gin.H{"error": "刚刚已经发过相同的留言啦"})
			return
		}
	}

	nick := strings.TrimSpace(req.Nickname)
	if nick == "" {
		nick = strings.TrimSpace(contrib.Nickname)
	}
	if len([]rune(nick)) > 24 {
		nick = string([]rune(nick)[:24])
	}

	shadowHidden := contrib.Shadowbanned && !admin
	msg := model.GuestbookMessage{
		Category:     category,
		Content:      content,
		SubmitterID:  pubUserID,
		Nickname:     nick,
		DeviceType:   deviceType,
		ShadowHidden: shadowHidden,
		IPHash:       ipHash,
	}
	if err := s.db.Create(&msg).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// 不向被影封用户暴露 shadow_hidden 状态
	msg.ShadowHidden = false
	c.JSON(http.StatusCreated, gin.H{
		"ok": true,
		"item": guestbookMessageView{
			GuestbookMessage: msg,
			TrustLevel:       contrib.TrustLevel,
			IsMine:           true,
		},
	})
}

// GET /api/v1/admin/guestbook — 本机管理端口查看全部留言（含隐藏/影封）及当前开关状态
func (s *Server) handleAdminListGuestbook(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "150"))
	if limit <= 0 || limit > 500 {
		limit = 150
	}
	var rows []model.GuestbookMessage
	if err := s.db.Order("pinned DESC, created_at DESC").Limit(limit).Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	var unrepliedCount int64
	s.db.Model(&model.GuestbookMessage{}).
		Where("hidden = ? AND shadow_hidden = ? AND (admin_reply = '' OR admin_reply IS NULL)", false, false).
		Count(&unrepliedCount)

	views := s.enrichGuestbookViews(rows, "", true)
	c.JSON(http.StatusOK, gin.H{
		"mode":            s.getGuestbookMode(),
		"items":           views,
		"unreplied_count": unrepliedCount,
	})
}

// PATCH /api/v1/admin/guestbook/settings — 本机管理端口一键切换临时留言区状态（open | readonly | hidden）
func (s *Server) handleAdminUpdateGuestbookSettings(c *gin.Context) {
	var req struct {
		Mode string `json:"mode"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid payload"})
		return
	}
	mode := strings.TrimSpace(req.Mode)
	if mode != "open" && mode != "readonly" && mode != "hidden" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "mode 必须为 open、readonly 或 hidden"})
		return
	}
	st := model.AppSetting{Key: SettingKeyGuestbookMode, Value: mode}
	if err := s.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"}),
	}).Create(&st).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.writeAuditLog(c, "update_guestbook_mode", "setting", SettingKeyGuestbookMode, fmt.Sprintf("mode=%s", mode))
	c.JSON(http.StatusOK, gin.H{"ok": true, "mode": mode})
}

// PATCH /api/v1/admin/guestbook/:id — 本机管理端口站长回复、置顶或隐藏/恢复留言
func (s *Server) handleAdminPatchGuestbookMessage(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	var msg model.GuestbookMessage
	if err := s.db.First(&msg, uint(id)).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "留言不存在"})
		return
	}

	var req struct {
		AdminReply *string `json:"admin_reply"`
		Pinned     *bool   `json:"pinned"`
		Hidden     *bool   `json:"hidden"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid payload"})
		return
	}

	if req.AdminReply != nil {
		reply := strings.TrimSpace(*req.AdminReply)
		msg.AdminReply = reply
		if reply != "" {
			now := time.Now()
			msg.AdminReplyAt = &now
		} else {
			msg.AdminReplyAt = nil
		}
	}
	if req.Pinned != nil {
		msg.Pinned = *req.Pinned
	}
	if req.Hidden != nil {
		msg.Hidden = *req.Hidden
	}
	if err := s.db.Save(&msg).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.writeAuditLog(c, "patch_guestbook_message", "guestbook", strconv.FormatUint(id, 10), fmt.Sprintf("pinned=%v hidden=%v has_reply=%v", msg.Pinned, msg.Hidden, msg.AdminReply != ""))
	c.JSON(http.StatusOK, msg)
}

// DELETE /api/v1/admin/guestbook/:id — 本机管理端口永久删除留言（公网端口不存在此路由）
func (s *Server) handleAdminDeleteGuestbookMessage(c *gin.Context) {
	if !s.isAdmin(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "仅本机管理员可执行删除操作"})
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}
	var msg model.GuestbookMessage
	if err := s.db.First(&msg, uint(id)).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "留言不存在"})
		return
	}
	if err := s.db.Delete(&msg).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	preview := []rune(msg.Content)
	if len(preview) > 30 {
		preview = preview[:30]
	}
	s.writeAuditLog(c, "delete_guestbook_message", "guestbook", strconv.FormatUint(id, 10), string(preview))
	c.JSON(http.StatusOK, gin.H{"ok": true, "deleted_id": id})
}
