package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"biliup-clip/backend/internal/bootstrap"
	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const SettingKeySourcesConfig = bootstrap.SettingKeySourcesConfig

// LoadPersistedSourcesConfig delegates to bootstrap.LoadPersistedSourcesConfig for backwards compatibility.
func LoadPersistedSourcesConfig(db *gorm.DB, cfg *config.Config) {
	bootstrap.LoadPersistedSourcesConfig(db, cfg)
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
		ClearAPIKey       bool `json:"clear_api_key"`
		ClearAssistAPIKey bool `json:"clear_assist_api_key"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}
	view, err := s.aiSvc.SaveAIConfigWithOptions(req.AIConfig, req.ClearAPIKey, req.ClearAssistAPIKey)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存 AI 配置失败: " + err.Error()})
		return
	}
	detail := "provider=" + view.Provider + ", model=" + view.Model
	if view.AssistProvider != "" {
		detail += ", assist=" + view.AssistProvider + "/" + view.AssistModel
	}
	s.writeAuditLog(c, "update_ai_config", "system", view.Provider, detail)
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
		Target   string            `json:"target,omitempty"` // "" | "primary" | "assist"
		Override *service.AIConfig `json:"override,omitempty"`
	}
	_ = c.ShouldBindJSON(&req)
	var res service.AITestResult
	if strings.EqualFold(strings.TrimSpace(req.Target), "assist") {
		res = s.aiSvc.TestAssistConnection(c.Request.Context(), req.Override)
	} else {
		res = s.aiSvc.TestProviderConnection(c.Request.Context(), req.Override)
	}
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
	s.invalidateSiteSettingsCaches()
	s.writeAuditLog(c, "update_sources_config", "system", strconv.FormatInt(req.TargetUPMID, 10), "up="+req.TargetUPName+", backups="+strconv.Itoa(len(req.BackupSources)))
	c.JSON(http.StatusOK, s.cfg.SnapshotSourcesConfig())
}
