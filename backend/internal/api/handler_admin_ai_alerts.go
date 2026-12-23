package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const SettingKeySourcesConfig = "sources_config_json"

// LoadPersistedSourcesConfig 启动时从 app_settings 恢复后台热配置的主播与第三方录播源（若已保存则覆盖环境变量默认值）
func LoadPersistedSourcesConfig(db *gorm.DB, cfg *config.Config) {
	if db == nil || cfg == nil {
		return
	}
	var row model.AppSetting
	if err := db.Where("key = ?", SettingKeySourcesConfig).First(&row).Error; err != nil || strings.TrimSpace(row.Value) == "" {
		return
	}
	var sc config.SourcesConfig
	if err := json.Unmarshal([]byte(row.Value), &sc); err != nil {
		return
	}
	if sc.TargetUPMID > 0 || sc.TargetUPName != "" || len(sc.BackupSources) > 0 {
		cfg.ApplySourcesConfig(sc)
	}
}

// ==================== AI 引擎配置、连通性测试、三维度预算与熔断管理 ====================

func (s *Server) handleAdminGetAIConfig(c *gin.Context) {
	if s.aiSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "AI 服务未初始化"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"config": s.aiSvc.LoadAIConfigView(),
		"usage":  s.aiSvc.GetQuotaSnapshot(),
	})
}

func (s *Server) handleAdminPatchAIConfig(c *gin.Context) {
	if s.aiSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "AI 服务未初始化"})
		return
	}
	var req struct {
		service.AIConfig
		ClearAPIKey bool `json:"clear_api_key"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}
	view, err := s.aiSvc.SaveAIConfig(req.AIConfig, req.ClearAPIKey)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存 AI 配置失败: " + err.Error()})
		return
	}
	s.writeAuditLog(c, "update_ai_config", "system", view.Provider, "provider="+view.Provider+", model="+view.Model)
	c.JSON(http.StatusOK, gin.H{
		"config": view,
		"usage":  s.aiSvc.GetQuotaSnapshot(),
	})
}

func (s *Server) handleAdminTestAI(c *gin.Context) {
	if s.aiSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "AI 服务未初始化"})
		return
	}
	var req struct {
		Override *service.AIConfig `json:"override,omitempty"`
	}
	_ = c.ShouldBindJSON(&req)
	res := s.aiSvc.TestProviderConnection(c.Request.Context(), req.Override)
	c.JSON(http.StatusOK, res)
}

func (s *Server) handleAdminGetAIUsage(c *gin.Context) {
	if s.aiSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "AI 服务未初始化"})
		return
	}
	c.JSON(http.StatusOK, s.aiSvc.GetQuotaSnapshot())
}

func (s *Server) handleAdminResetAIBreaker(c *gin.Context) {
	if s.aiSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "AI 服务未初始化"})
		return
	}
	view, err := s.aiSvc.ResetCircuitBreaker()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.writeAuditLog(c, "reset_ai_breaker", "system", view.Provider, "manual circuit breaker reset")
	c.JSON(http.StatusOK, gin.H{
		"config": view,
		"usage":  s.aiSvc.GetQuotaSnapshot(),
	})
}

// ==================== 系统告警中心 & 站外通知渠道 ====================

func (s *Server) handleAdminListAlerts(c *gin.Context) {
	if s.alertSvc == nil {
		c.JSON(http.StatusOK, gin.H{"alerts": []model.SystemAlert{}, "unacked_count": 0})
		return
	}
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	unackedOnly := c.Query("unacked_only") == "true"
	list, unacked, err := s.alertSvc.ListAlerts(limit, unackedOnly)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"alerts":        list,
		"unacked_count": unacked,
	})
}

func (s *Server) handleAdminAckAlert(c *gin.Context) {
	if s.alertSvc == nil {
		c.JSON(http.StatusOK, gin.H{"ok": true})
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的告警 ID"})
		return
	}
	if err := s.alertSvc.AckAlert(uint(id)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "unacked_count": s.alertSvc.CountUnacked()})
}

func (s *Server) handleAdminAckAllAlerts(c *gin.Context) {
	if s.alertSvc == nil {
		c.JSON(http.StatusOK, gin.H{"ok": true, "acked": 0})
		return
	}
	n, err := s.alertSvc.AckAllAlerts()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "acked": n, "unacked_count": 0})
}

func (s *Server) handleAdminGetAlertChannels(c *gin.Context) {
	if s.alertSvc == nil {
		c.JSON(http.StatusOK, service.AlertChannelsStore{Channels: []service.AlertChannelConfig{}})
		return
	}
	c.JSON(http.StatusOK, s.alertSvc.LoadChannelsMasked())
}

func (s *Server) handleAdminPatchAlertChannels(c *gin.Context) {
	if s.alertSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "告警服务未初始化"})
		return
	}
	var req service.AlertChannelsStore
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}
	saved, err := s.alertSvc.SaveChannels(req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.writeAuditLog(c, "update_alert_channels", "system", "alerts", "channels="+strconv.Itoa(len(saved.Channels)))
	c.JSON(http.StatusOK, saved)
}

func (s *Server) handleAdminTestAlertChannels(c *gin.Context) {
	if s.alertSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "告警服务未初始化"})
		return
	}
	results := s.alertSvc.SendTestNotification(c.Request.Context())
	c.JSON(http.StatusOK, gin.H{
		"results": results,
	})
}

// ==================== 目标主播与第三方录播数据源热配置 ====================

func (s *Server) handleAdminGetSourcesConfig(c *gin.Context) {
	c.JSON(http.StatusOK, s.cfg.SnapshotSourcesConfig())
}

func (s *Server) handleAdminPatchSourcesConfig(c *gin.Context) {
	var req config.SourcesConfig
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}
	req.TargetUPName = strings.TrimSpace(req.TargetUPName)
	cleaned := make([]config.BackupSourceConfig, 0, len(req.BackupSources))
	for i, src := range req.BackupSources {
		if src.MID <= 0 {
			continue
		}
		src.ID = strings.TrimSpace(src.ID)
		if src.ID == "" {
			src.ID = "backup_" + strconv.FormatInt(src.MID, 10)
		}
		src.Name = strings.TrimSpace(src.Name)
		if src.Name == "" {
			src.Name = "录播源 " + strconv.FormatInt(src.MID, 10)
		}
		src.ShortName = strings.TrimSpace(src.ShortName)
		if src.ShortName == "" {
			src.ShortName = src.Name
		}
		if src.ListType <= 0 {
			src.ListType = 1
		}
		if src.BizID <= 0 {
			src.BizID = src.MID
		}
		if src.VariantMode == "" {
			src.VariantMode = "default_danmaku"
		}
		if src.Priority <= 0 {
			src.Priority = (i + 1) * 10
		}
		if src.MinDurationSec <= 0 {
			src.MinDurationSec = 60
		}
		cleaned = append(cleaned, src)
	}
	req.BackupSources = cleaned

	raw, err := json.Marshal(req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if err := s.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"}),
	}).Create(&model.AppSetting{Key: SettingKeySourcesConfig, Value: string(raw)}).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	s.cfg.ApplySourcesConfig(req)
	if s.respCache != nil {
		s.respCache.InvalidateAll()
	}
	s.writeAuditLog(c, "update_sources_config", "system", strconv.FormatInt(req.TargetUPMID, 10), "up="+req.TargetUPName+", backups="+strconv.Itoa(len(req.BackupSources)))
	c.JSON(http.StatusOK, s.cfg.SnapshotSourcesConfig())
}

// ==================== 动态油猴脚本域名注入（自托管零手动改脚本即用） ====================

func (s *Server) handleServeUserscript(c *gin.Context) {
	candidates := []string{}
	if distDir := strings.TrimSpace(s.cfg.StaticDistDir); distDir != "" {
		candidates = append(candidates, filepath.Join(distDir, "userscript", "biliup-clip-helper.user.js"))
	}
	candidates = append(candidates,
		filepath.Join("..", "frontend", "public", "userscript", "biliup-clip-helper.user.js"),
		filepath.Join("frontend", "public", "userscript", "biliup-clip-helper.user.js"),
	)

	var content []byte
	for _, p := range candidates {
		if b, err := os.ReadFile(p); err == nil && len(b) > 0 {
			content = b
			break
		}
	}
	if len(content) == 0 {
		c.String(http.StatusNotFound, "userscript not found")
		return
	}

	origin := strings.TrimRight(strings.TrimSpace(s.cfg.PublicBaseURL), "/")
	if origin == "" {
		scheme := "http"
		if proto := strings.TrimSpace(c.GetHeader("X-Forwarded-Proto")); proto != "" {
			scheme = strings.Split(proto, ",")[0]
		} else if c.Request.TLS != nil {
			scheme = "https"
		}
		if host := strings.TrimSpace(c.Request.Host); host != "" {
			origin = scheme + "://" + host
		}
	}

	text := string(content)
	if origin != "" {
		hostOnly := origin
		hostOnly = strings.TrimPrefix(hostOnly, "https://")
		hostOnly = strings.TrimPrefix(hostOnly, "http://")
		if idx := strings.Index(hostOnly, "/"); idx > 0 {
			hostOnly = hostOnly[:idx]
		}
		hostNoPort := hostOnly
		if idx := strings.Index(hostNoPort, ":"); idx > 0 {
			hostNoPort = hostNoPort[:idx]
		}

		// 动态替换脚本模板内的默认 API_BASE、更新地址、@match 与 @connect
		text = strings.ReplaceAll(text, "__BILIUP_ORIGIN__", origin)
		if hostNoPort != "" && hostNoPort != "localhost" && hostNoPort != "127.0.0.1" {
			text = strings.Replace(text, "// @connect      localhost", "// @connect      "+hostNoPort+"\n// @connect      localhost", 1)
		}
	} else {
		text = strings.ReplaceAll(text, "__BILIUP_ORIGIN__", "http://localhost:8080")
	}

	// 动态注入当前站点已配置的目标主播与第三方录播 UID 集合（供脚本可选「仅关注录播 UP」开关过滤）
	mids := make([]string, 0, 4)
	seenMID := map[int64]bool{}
	if s.cfg.TargetUPMID > 0 {
		seenMID[s.cfg.TargetUPMID] = true
		mids = append(mids, strconv.FormatInt(s.cfg.TargetUPMID, 10))
	}
	for _, bs := range s.cfg.BackupSources {
		if bs.MID > 0 && !seenMID[bs.MID] {
			seenMID[bs.MID] = true
			mids = append(mids, strconv.FormatInt(bs.MID, 10))
		}
	}
	text = strings.Replace(text, "__BILIUP_WATCHED_MIDS__", strings.Join(mids, ", "), 1)

	c.Header("Content-Type", "application/javascript; charset=utf-8")
	c.Header("Cache-Control", "no-cache")
	c.String(http.StatusOK, text)
}
