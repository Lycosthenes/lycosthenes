package api

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"biliup-clip/backend/internal/bootstrap"
	"biliup-clip/backend/internal/database"
	"biliup-clip/backend/internal/pkg/bilibili"

	"github.com/gin-gonic/gin"
)

const SettingKeyBiliCookie = bootstrap.SettingKeyBiliCookie

func proxyNavFace(info *bilibili.NavUserInfo) *bilibili.NavUserInfo {
	if info == nil {
		return nil
	}
	cp := *info
	if cp.Face != "" && strings.Contains(cp.Face, "hdslb.com") {
		cp.Face = fmt.Sprintf("/api/v1/proxy/image?url=%s", url.QueryEscape(cp.Face))
	}
	return &cp
}

// handleBiliAuthStatus 查询后端当前 B站登录态（绝不返回原始 SESSDATA/Cookie）
// 纯数据模式（PURE_DATA_MODE=true）或公网端口（!adminEnabled）下绝不向 B站发起任何外网请求
func (s *Server) handleBiliAuthStatus(c *gin.Context) {
	setPrivateNoStore(c)
	if s.cfg.PureDataMode || !c.GetBool(ctxKeyAdminEnabled) {
		c.JSON(http.StatusOK, gin.H{
			"is_login":       false,
			"has_cookie":     false,
			"has_sessdata":   false,
			"pure_data_mode": s.cfg.PureDataMode,
		})
		return
	}
	info, err := s.bili.GetNavUserInfo(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"is_login":     false,
			"has_cookie":   s.bili.HasCookie(),
			"has_sessdata": info != nil && info.HasSESSDATA,
			"error":        err.Error(),
		})
		return
	}
	c.JSON(http.StatusOK, proxyNavFace(info))
}

// handleBiliAuthQRCode 生成本机渲染的 B站扫码登录二维码
func (s *Server) handleBiliAuthQRCode(c *gin.Context) {
	sess, err := s.bili.GenerateLoginQRCode(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, sess)
}

// handleBiliAuthQRPoll 轮询扫码结果；确认登录后立即持久化保存 Cookie 到本地数据库
func (s *Server) handleBiliAuthQRPoll(c *gin.Context) {
	key := strings.TrimSpace(c.Query("qrcode_key"))
	if key == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少 qrcode_key 参数"})
		return
	}

	res, err := s.bili.PollLoginQRCode(c.Request.Context(), key)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}

	var user *bilibili.NavUserInfo
	if res.Status == "confirmed" && res.Cookie != "" {
		s.bili.SetCookie(res.Cookie)
		_ = database.SetSetting(s.db, SettingKeyBiliCookie, res.Cookie)
		if info, navErr := s.bili.GetNavUserInfo(c.Request.Context()); navErr == nil {
			user = proxyNavFace(info)
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"status":  res.Status,
		"code":    res.Code,
		"message": res.Message,
		"user":    user,
	})
}

// handleBiliAuthSetCookie 手动粘贴 B站 Cookie，实时校验 nav 接口有效性后再持久化
func (s *Server) handleBiliAuthSetCookie(c *gin.Context) {
	var req struct {
		Cookie string `json:"cookie" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请粘贴 B站 Cookie 内容"})
		return
	}

	cleaned := bilibili.NormalizeCookieHeader(req.Cookie)
	if cleaned == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "未识别到有效的 key=value 格式 Cookie"})
		return
	}

	// 先在临时/补全 buvid 后校验是否能登录 B站 nav
	enriched := s.bili.EnsureBuvidCookie(c.Request.Context(), cleaned)
	prevCookie := s.bili.GetCookie()
	s.bili.SetCookie(enriched)

	info, err := s.bili.GetNavUserInfo(c.Request.Context())
	if err != nil || info == nil || !info.IsLogin {
		// 校验失败自动回滚到原来的 Cookie
		s.bili.SetCookie(prevCookie)
		msg := "Cookie 无效或已过期（请确认包含有效的 SESSDATA 字段）"
		if err != nil {
			msg = "校验 B站 Cookie 失败: " + err.Error()
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": msg})
		return
	}

	if saveErr := database.SetSetting(s.db, SettingKeyBiliCookie, enriched); saveErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存 Cookie 失败: " + saveErr.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"saved": true,
		"user":  proxyNavFace(info),
	})
}

// handleBiliAuthLogout 退出登录并清除已保存的 B站 Cookie
func (s *Server) handleBiliAuthLogout(c *gin.Context) {
	s.bili.SetCookie("")
	_ = database.DeleteSetting(s.db, SettingKeyBiliCookie)
	c.JSON(http.StatusOK, gin.H{
		"logged_out": true,
		"is_login":   false,
	})
}
