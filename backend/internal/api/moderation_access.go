package api

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	capReview        = "feedback.review"
	capAssign        = "feedback.assign"
	capResolve       = "feedback.resolve"
	capEscalate      = "feedback.escalate"
	capInspect       = "segment.inspect"
	capHistory       = "moderation.history"
	moderationHeader = "X-Moderation-Session"
)

func moderationCapabilities(u model.Contributor) []string {
	if u.Shadowbanned || (u.TrustLevel != model.TrustModerator && u.TrustLevel != model.TrustAdmin) {
		return []string{}
	}
	return []string{capReview, capAssign, capResolve, capEscalate, capInspect, capHistory}
}

// A short-lived explicit web session is scoped to the host and identity. It never
// grants admin privileges. A new session replaces the previous one on this host.
type moderationSession struct {
	token string
	until time.Time
}
type moderationKey struct{ uid, host string }

func (s *Server) revokeModeration(uid string) {
	s.moderationSessions.Range(func(k, v any) bool {
		if k.(moderationKey).uid == uid || !v.(moderationSession).until.After(time.Now()) {
			s.moderationSessions.CompareAndDelete(k, v)
		}
		return true
	})
}

func (s *Server) registerModeration(v1 *gin.RouterGroup) {
	g := v1.Group("/moderation", func(c *gin.Context) {
		setPrivateNoStore(c)
		// Keep cross-site userscript traffic out of this web-only flow. Neither
		// Origin nor the UI flags are used as proof of identity.
		site := c.GetHeader("Sec-Fetch-Site")
		if site != "" && site != "same-origin" {
			c.AbortWithStatusJSON(403, gin.H{"error": "请从本站管理页面操作"})
			return
		}
		if raw := c.GetHeader("Origin"); raw != "" || c.Request.Method != http.MethodGet {
			origin, err := url.Parse(raw)
			if err != nil || (origin.Scheme != "https" && origin.Scheme != "http") || origin.User != nil || !strings.EqualFold(origin.Host, c.Request.Host) {
				c.AbortWithStatusJSON(403, gin.H{"error": "请从本站管理页面操作"})
				return
			}
		}
		// Mutations affecting a role take the exclusive lock in contributorWriteGuard.
		s.contributorWrites.RLock()
		defer s.contributorWrites.RUnlock()
		c.Next()
	})
	g.POST("/session", s.writeLimitMiddleware(), s.moderator(capReview, false), s.startModeration)
	g.POST("/exit", s.moderator(capReview, true), func(c *gin.Context) {
		key := s.moderationKey(c)
		if v, ok := s.moderationSessions.Load(key); ok && v.(moderationSession).token == c.GetHeader(moderationHeader) {
			s.moderationSessions.CompareAndDelete(key, v)
		}
		c.JSON(200, gin.H{"ok": true})
	})
	g.GET("/tasks", s.moderator(capReview, true), s.moderationTasks)
	g.GET("/conflicts", s.moderator(capInspect, true), s.moderationConflicts)
	g.GET("/history", s.moderator(capHistory, true), s.moderationHistory)
	for _, op := range []string{"assign", "release", "resolve", "escalate"} {
		capability := capAssign
		if op == "resolve" {
			capability = capResolve
		}
		if op == "escalate" {
			capability = capEscalate
		}
		g.POST("/feedback/:id/"+op, s.writeLimitMiddleware(), s.moderator(capability, true), s.moderateFeedback(op))
	}
}

func (s *Server) moderationKey(c *gin.Context) moderationKey {
	return moderationKey{s.extractPublicUserID(c), strings.ToLower(c.Request.Host)}
}

func (s *Server) moderator(capability string, requireSession bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		key := s.moderationKey(c)
		deny := func(code int, msg string) { c.AbortWithStatusJSON(code, gin.H{"error": msg}) }
		if key.uid == "" {
			deny(401, "需要个人身份")
			return
		}
		var u model.Contributor
		err := s.db.WithContext(c.Request.Context()).Select("user_id, trust_level, shadowbanned").Where("user_id = ?", key.uid).First(&u).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			deny(503, "暂时无法核验管理权限")
			return
		}
		if !slices.Contains(moderationCapabilities(u), capability) {
			deny(403, "没有协作管理权限")
			return
		}
		retired, err := s.retiredContributor(key.uid)
		if err != nil {
			deny(503, "无法核验身份")
			return
		}
		if retired {
			deny(403, "该身份已停用")
			return
		}
		if requireSession {
			v, _ := s.moderationSessions.Load(key)
			current, ok := v.(moderationSession)
			if !ok || current.token != c.GetHeader(moderationHeader) || !current.until.After(time.Now()) {
				deny(401, "管理会话已结束，请重新开启")
				return
			}
		}
		if c.Request.Method == http.MethodGet && !s.limiter.allow("moderation-read:"+key.uid) {
			deny(429, "查看过于频繁，请稍后刷新")
			return
		}
		if c.Request.Method == http.MethodPost && strings.Contains(c.FullPath(), "/feedback/") {
			if !s.limiter.allow("moderator:" + key.uid) {
				deny(429, "操作过于频繁，请稍后再试")
				return
			}
			// 管理者始终高于现有最低提交门槛（0 至 2）。读取只读开关失败时拒绝写入。
			var setting model.AppSetting
			err := s.db.WithContext(c.Request.Context()).Where("key = ?", SettingKeySiteReadonlyMode).First(&setting).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				deny(503, "暂时无法确认站点维护状态")
				return
			}
			if strings.EqualFold(strings.TrimSpace(setting.Value), "true") {
				deny(503, "站点正在只读维护，暂时不能处理任务")
				return
			}
		}
		c.Next()
	}
}

func strictModerationJSON(c *gin.Context, dst any) bool {
	d := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 4096))
	d.DisallowUnknownFields()
	if c.ContentType() != "application/json" || d.Decode(dst) != nil || d.Decode(new(any)) != io.EOF {
		c.JSON(400, gin.H{"error": "请求格式或字段无效"})
		return false
	}
	return true
}

func (s *Server) startModeration(c *gin.Context) {
	var req struct {
		Confirm bool `json:"confirm"`
	}
	if !strictModerationJSON(c, &req) {
		return
	}
	if !req.Confirm {
		c.JSON(400, gin.H{"error": "请确认开启管理会话"})
		return
	}
	key := s.moderationKey(c)
	session := moderationSession{token: rand.Text(), until: time.Now().Add(30 * time.Minute)}
	s.revokeModeration("")
	s.moderationSessions.Store(key, session)
	c.JSON(200, gin.H{"session": session.token, "expires_at": session.until})
}
