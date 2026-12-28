package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"biliup-clip/backend/internal/bootstrap"
	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/bilibili"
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
	req.OfficialTitleRules = req.OfficialTitleRules.Normalize()
	if err := req.OfficialTitleRules.Validate(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "官方源标题规则错误: " + err.Error()})
		return
	}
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
		src.TitleRules = src.TitleRules.Normalize()
		if err := src.TitleRules.Validate(); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "录播源「" + src.Name + "」标题规则错误: " + err.Error()})
			return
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

type previewTitleRulesRequest struct {
	SourceKind     string                  `json:"source_kind"` // "official" | "backup"
	MID            int64                   `json:"mid"`
	ListType       int                     `json:"list_type"`
	BizID          int64                   `json:"biz_id"`
	VariantMode    string                  `json:"variant_mode"`
	MinDurationSec int                     `json:"min_duration_sec"`
	TitleInclude   string                  `json:"title_include"`
	TitleExclude   []string                `json:"title_exclude"`
	TitleRules     config.TitleRulesConfig `json:"title_rules"`
	SampleMode     string                  `json:"sample_mode"` // "local" | "live" | "custom"
	CustomTitles   []string                `json:"custom_titles"`
	Limit          int                     `json:"limit"`
}

type previewTitleRuleItem struct {
	BVID              string   `json:"bvid,omitempty"`
	Title             string   `json:"title"`
	Duration          int      `json:"duration,omitempty"`
	PubDate           string   `json:"pub_date,omitempty"`
	Included          bool     `json:"included"`
	MatchedRule       string   `json:"matched_rule"`
	Reason            string   `json:"reason"`
	ExtractedDate     string   `json:"extracted_date,omitempty"`
	EffectiveDate     string   `json:"effective_date,omitempty"`
	ExtractedHour     int      `json:"extracted_hour"`
	ExtractedVariant  string   `json:"extracted_variant,omitempty"`
	EffectiveVariant  string   `json:"effective_variant,omitempty"`
	ExtractedGames    []string `json:"extracted_games,omitempty"`
	EffectiveGames    []string `json:"effective_games,omitempty"`
	CleanedTitle      string   `json:"cleaned_title,omitempty"`
}

// POST /api/v1/admin/sources/preview-rules — 纯只读 Dry-Run 沙盒预览标题正则筛选与结构化信息提取结果
func (s *Server) handleAdminPreviewTitleRules(c *gin.Context) {
	var req previewTitleRulesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}

	rules := req.TitleRules.Normalize()
	if err := rules.Validate(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	sourceKind := strings.ToLower(strings.TrimSpace(req.SourceKind))
	if sourceKind != "official" {
		sourceKind = "backup"
	}
	sampleMode := strings.ToLower(strings.TrimSpace(req.SampleMode))
	if sampleMode == "" {
		sampleMode = "local"
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	minDur := req.MinDurationSec
	if minDur <= 0 {
		minDur = 60
	}

	type rawSample struct {
		BVID       string
		Title      string
		Duration   int
		PubTime    time.Time
		PartTitles []string
	}
	samples := make([]rawSample, 0, limit)

	switch sampleMode {
	case "custom":
		now := time.Now()
		for _, t := range req.CustomTitles {
			t = strings.TrimSpace(t)
			if t == "" {
				continue
			}
			samples = append(samples, rawSample{Title: t, PubTime: now})
			if len(samples) >= limit {
				break
			}
		}
	case "live":
		srcSnap := s.cfg.SnapshotRuntimeSources()
		listType := req.ListType
		bizID := req.BizID
		if sourceKind == "official" {
			listType = bilibili.MedialistTypeSeries
			if bizID <= 0 {
				bizID = srcSnap.OfficialSeriesID
			}
		} else {
			if listType <= 0 {
				listType = bilibili.MedialistTypeSpace
			}
			if bizID <= 0 {
				bizID = req.MID
			}
		}
		if bizID <= 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "缺少有效的 UID 或 Series ID，无法拉取 B 站实时样本"})
			return
		}
		page, err := s.bili.ListMedialistResources(c.Request.Context(), listType, bizID, 0, 20)
		if err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": "拉取 B 站最新列表失败: " + err.Error()})
			return
		}
		for _, item := range page.Items {
			parts := make([]string, 0, len(item.Pages))
			for _, p := range item.Pages {
				parts = append(parts, p.Part)
			}
			samples = append(samples, rawSample{
				BVID:       item.BVID,
				Title:      item.Title,
				Duration:   item.Duration,
				PubTime:    time.Unix(item.PubDate, 0),
				PartTitles: parts,
			})
			if len(samples) >= limit {
				break
			}
		}
	default: // "local"
		var videos []model.Video
		q := s.db.Order("pub_date DESC, id DESC").Limit(limit)
		if sourceKind == "official" {
			q = q.Where("source_type = ?", model.SourceOfficial)
		} else if req.MID > 0 {
			q = q.Where("owner_mid = ?", req.MID)
		} else {
			q = q.Where("source_type = ?", model.SourceThirdParty)
		}
		if sourceKind == "backup" && strings.TrimSpace(req.VariantMode) == "default_clean" {
			// 只取版本判断需要的字段，避免预览时载入雪碧图 JSON。
			q = q.Preload("Parts", func(db *gorm.DB) *gorm.DB {
				return db.Select("video_id", "part_title")
			})
		}
		if err := q.Find(&videos).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "读取本地样本失败: " + err.Error()})
			return
		}
		for _, v := range videos {
			parts := make([]string, 0, len(v.Parts))
			for _, p := range v.Parts {
				parts = append(parts, p.PartTitle)
			}
			samples = append(samples, rawSample{
				BVID:       v.BVID,
				Title:      v.Title,
				Duration:   v.Duration,
				PubTime:    v.PubDate,
				PartTitles: parts,
			})
		}
	}

	kwInclude := req.TitleInclude
	kwExclude := req.TitleExclude
	sourceType := model.SourceThirdParty
	if sourceKind == "official" {
		kwInclude = ""
		kwExclude = nil
		sourceType = model.SourceOfficial
	}

	items := make([]previewTitleRuleItem, 0, len(samples))
	includedCnt := 0
	excludedCnt := 0
	dateExtractedCnt := 0
	gamesExtractedCnt := 0

	for _, sm := range samples {
		ev := rules.EvaluateTitle(sm.Title, kwInclude, kwExclude, sm.PubTime)
		if ev.Included && sm.Duration > 0 && sm.Duration < minDur {
			ev.Included = false
			ev.MatchedRule = "min_duration"
			ev.Reason = "时长不足 " + strconv.Itoa(minDur) + "s（实际 " + strconv.Itoa(sm.Duration) + "s）"
		}
		if ev.Included {
			includedCnt++
		} else {
			excludedCnt++
		}
		if ev.ExtractedDate != "" {
			dateExtractedCnt++
		}
		if len(ev.ExtractedGames) > 0 {
			gamesExtractedCnt++
		}

		effectiveDate := ev.ExtractedDate
		if effectiveDate == "" {
			effectiveDate = service.InferStreamDateFromTitle(sm.Title, sm.PubTime)
		}
		effectiveVariant := service.ResolveVideoVariant(sourceType, sm.Title, req.VariantMode, ev.ExtractedVariant, sm.PartTitles)
		effectiveGames := service.ExtractTitleGameHintsWithRules(sm.Title, rules)

		pubStr := ""
		if !sm.PubTime.IsZero() && sampleMode != "custom" {
			pubStr = sm.PubTime.Format("2006-01-02")
		}
		items = append(items, previewTitleRuleItem{
			BVID:             sm.BVID,
			Title:            sm.Title,
			Duration:         sm.Duration,
			PubDate:          pubStr,
			Included:         ev.Included,
			MatchedRule:      ev.MatchedRule,
			Reason:           ev.Reason,
			ExtractedDate:    ev.ExtractedDate,
			EffectiveDate:    effectiveDate,
			ExtractedHour:    ev.ExtractedHour,
			ExtractedVariant: ev.ExtractedVariant,
			EffectiveVariant: effectiveVariant,
			ExtractedGames:   ev.ExtractedGames,
			EffectiveGames:   effectiveGames,
			CleanedTitle:     ev.CleanedTitle,
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"sample_mode": sampleMode,
		"summary": gin.H{
			"total":           len(items),
			"included":        includedCnt,
			"excluded":        excludedCnt,
			"date_extracted":  dateExtractedCnt,
			"games_extracted": gamesExtractedCnt,
		},
		"items": items,
	})
}
