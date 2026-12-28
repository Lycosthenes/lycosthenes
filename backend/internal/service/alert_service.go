package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/observability"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const SettingKeyAlertChannels = "alert_channels_json"

const (
	AlertCatAIQuota   = "ai_quota"
	AlertCatAIError   = "ai_error"
	AlertCatBiliRisk  = "bili_risk"
	AlertCatSyncError = "sync_error"

	AlertSevInfo     = "info"
	AlertSevWarning  = "warning"
	AlertSevCritical = "critical"
)

// AlertChannelConfig 描述单个站外推送渠道的配置
type AlertChannelConfig struct {
	ID      string `json:"id"`      // 唯一标识，例如 "bark_1"
	Type    string `json:"type"`    // webhook | feishu | dingtalk | wecom | discord | telegram | bark
	Name    string `json:"name"`    // 展示名称
	Enabled bool   `json:"enabled"` // 是否启用
	URL     string `json:"url"`     // Webhook URL 或 Bark 推送地址（如 https://api.day.app/<key>）
	Secret  string `json:"secret"`  // 可选：Telegram Bot Token / Webhook Bearer Token / 飞书或钉钉备注
	ChatID  string `json:"chat_id"` // Telegram Chat ID
	MinSev  string `json:"min_sev"` // info | warning | critical（默认 warning）
}

// AlertChannelsStore 持久化在 app_settings 中的推送配置
type AlertChannelsStore struct {
	Enabled  bool                 `json:"enabled"`
	Channels []AlertChannelConfig `json:"channels"`
}

// AlertInput 触发一条系统告警的输入参数
type AlertInput struct {
	DedupKey string        // 去重键（例如 "ai_month_budget_80:2026-12"）
	Cooldown time.Duration // 去重冷却窗（<=0 表示相同 DedupKey 永久仅触发一次，如月度80%预警）
	Category string        // ai_quota | ai_error | bili_risk | sync_error
	Severity string        // info | warning | critical
	Title    string
	Message  string
}

type ChannelTestResult struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Latency int64  `json:"latency_ms"`
}

type AlertService struct {
	db     *gorm.DB
	client *http.Client
	sink   observability.CallSink
	mu     sync.Mutex
}

func NewAlertService(db *gorm.DB) *AlertService {
	return &AlertService{
		db: db,
		client: &http.Client{
			Timeout: 12 * time.Second,
		},
	}
}

// SetCallSink 在启动时配置无上游请求的后台告警。
func (s *AlertService) SetCallSink(sink observability.CallSink) { s.sink = sink }

func severityRank(sev string) int {
	switch strings.ToLower(strings.TrimSpace(sev)) {
	case AlertSevCritical:
		return 3
	case AlertSevWarning:
		return 2
	default:
		return 1
	}
}

func (s *AlertService) LoadChannels() AlertChannelsStore {
	if s == nil || s.db == nil {
		return AlertChannelsStore{Channels: []AlertChannelConfig{}}
	}
	var row model.AppSetting
	if err := s.db.Where("key = ?", SettingKeyAlertChannels).First(&row).Error; err != nil || strings.TrimSpace(row.Value) == "" {
		return AlertChannelsStore{Enabled: false, Channels: []AlertChannelConfig{}}
	}
	var store AlertChannelsStore
	if err := json.Unmarshal([]byte(row.Value), &store); err != nil {
		return AlertChannelsStore{Enabled: false, Channels: []AlertChannelConfig{}}
	}
	if store.Channels == nil {
		store.Channels = []AlertChannelConfig{}
	}
	return store
}

// LoadChannelsMasked 返回脱敏后的渠道配置供管理后台前端展示（不回传明文 Secret/URL 末尾密钥）
func (s *AlertService) LoadChannelsMasked() AlertChannelsStore {
	store := s.LoadChannels()
	out := AlertChannelsStore{
		Enabled:  store.Enabled,
		Channels: make([]AlertChannelConfig, 0, len(store.Channels)),
	}
	for _, ch := range store.Channels {
		cp := ch
		if cp.Secret != "" {
			cp.Secret = maskSecretKeepEnds(cp.Secret)
		}
		out.Channels = append(out.Channels, cp)
	}
	return out
}

// SaveChannels 保存推送渠道配置；若传入的 Secret 与脱敏占位符一致或留空且原渠道已有 Secret，则保留原 Secret
func (s *AlertService) SaveChannels(incoming AlertChannelsStore) (AlertChannelsStore, error) {
	if s == nil || s.db == nil {
		return incoming, fmt.Errorf("alert service not initialized")
	}
	existing := s.LoadChannels()
	oldByID := make(map[string]AlertChannelConfig, len(existing.Channels))
	for _, ch := range existing.Channels {
		oldByID[ch.ID] = ch
	}

	cleaned := AlertChannelsStore{
		Enabled:  incoming.Enabled,
		Channels: make([]AlertChannelConfig, 0, len(incoming.Channels)),
	}
	for i, ch := range incoming.Channels {
		ch.Type = strings.ToLower(strings.TrimSpace(ch.Type))
		switch ch.Type {
		case "webhook", "feishu", "dingtalk", "wecom", "discord", "telegram", "bark":
		default:
			continue
		}
		ch.ID = strings.TrimSpace(ch.ID)
		if ch.ID == "" {
			ch.ID = fmt.Sprintf("%s_%d", ch.Type, i+1)
		}
		ch.Name = strings.TrimSpace(ch.Name)
		if ch.Name == "" {
			ch.Name = strings.ToUpper(ch.Type)
		}
		ch.URL = strings.TrimSpace(ch.URL)
		ch.ChatID = strings.TrimSpace(ch.ChatID)
		ch.Secret = strings.TrimSpace(ch.Secret)
		if old, ok := oldByID[ch.ID]; ok {
			if ch.Secret == "" || ch.Secret == maskSecretKeepEnds(old.Secret) {
				ch.Secret = old.Secret
			}
		}
		ch.MinSev = strings.ToLower(strings.TrimSpace(ch.MinSev))
		if ch.MinSev != AlertSevInfo && ch.MinSev != AlertSevWarning && ch.MinSev != AlertSevCritical {
			ch.MinSev = AlertSevWarning
		}
		cleaned.Channels = append(cleaned.Channels, ch)
	}

	raw, err := json.Marshal(cleaned)
	if err != nil {
		return cleaned, err
	}
	err = s.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"}),
	}).Create(&model.AppSetting{Key: SettingKeyAlertChannels, Value: string(raw)}).Error
	if err != nil {
		return cleaned, err
	}
	return s.LoadChannelsMasked(), nil
}

// EmitAlert 写入一条带去重与冷却保护的系统告警，并异步推送到已启用的站外渠道
func (s *AlertService) EmitAlert(ctx context.Context, in AlertInput) (*model.SystemAlert, bool) {
	if s == nil || s.db == nil {
		return nil, false
	}
	in.Title = strings.TrimSpace(in.Title)
	in.Message = strings.TrimSpace(in.Message)
	if in.Title == "" {
		return nil, false
	}
	if in.Severity == "" {
		in.Severity = AlertSevWarning
	}
	if in.Category == "" {
		in.Category = AlertCatAIError
	}

	s.mu.Lock()
	if in.DedupKey != "" {
		var latest model.SystemAlert
		err := s.db.Where("dedup_key = ?", in.DedupKey).Order("id DESC").First(&latest).Error
		if err == nil {
			if in.Cooldown <= 0 {
				// 永久周期键去重（如 ai_month_budget_80:2026-12）
				s.mu.Unlock()
				return &latest, false
			}
			if time.Since(latest.CreatedAt) < in.Cooldown {
				s.mu.Unlock()
				return &latest, false
			}
		}
	}

	alert := model.SystemAlert{
		DedupKey: in.DedupKey,
		Category: in.Category,
		Severity: in.Severity,
		Title:    in.Title,
		Message:  in.Message,
	}
	if err := s.db.Create(&alert).Error; err != nil {
		s.mu.Unlock()
		log.Printf("⚠️ [AlertService] persist alert failed: %v", err)
		return nil, false
	}
	s.mu.Unlock()

	log.Printf("🔔 [Alert:%s/%s] %s — %s", alert.Category, alert.Severity, alert.Title, alert.Message)

	go s.dispatchExternal(context.WithoutCancel(ctx), &alert)
	return &alert, true
}

func (s *AlertService) dispatchExternal(parent context.Context, alert *model.SystemAlert) {
	store := s.LoadChannels()
	if !store.Enabled || len(store.Channels) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()

	sentAny := false
	for _, ch := range store.Channels {
		if !ch.Enabled {
			continue
		}
		if severityRank(alert.Severity) < severityRank(ch.MinSev) {
			continue
		}
		if err := s.sendToChannel(ctx, ch, alert.Severity, alert.Category, alert.Title, alert.Message); err != nil {
			log.Printf("⚠️ [AlertService] push to %s(%s) failed: %v", ch.Name, ch.Type, err)
			continue
		}
		sentAny = true
	}
	if sentAny && s.db != nil && alert.ID > 0 {
		now := time.Now()
		_ = s.db.Model(&model.SystemAlert{}).Where("id = ?", alert.ID).Update("notified_at", &now).Error
	}
}

func (s *AlertService) SendTestNotification(ctx context.Context) []ChannelTestResult {
	store := s.LoadChannels()
	results := make([]ChannelTestResult, 0, len(store.Channels))
	for _, ch := range store.Channels {
		if !ch.Enabled {
			continue
		}
		start := time.Now()
		err := s.sendToChannel(
			ctx,
			ch,
			AlertSevInfo,
			"test",
			"BiliUPVideoClip 告警通道测试成功",
			fmt.Sprintf("渠道「%s」(%s) 已连通，当前服务器时间 %s。", ch.Name, ch.Type, time.Now().Format("2006-01-02 15:04:05")),
		)
		res := ChannelTestResult{
			ID:      ch.ID,
			Name:    ch.Name,
			Type:    ch.Type,
			OK:      err == nil,
			Latency: time.Since(start).Milliseconds(),
		}
		if err != nil {
			res.Error = err.Error()
		}
		results = append(results, res)
	}
	return results
}

func (s *AlertService) sendToChannel(ctx context.Context, ch AlertChannelConfig, severity, category, title, message string) error {
	prefix := "ℹ️"
	switch severity {
	case AlertSevCritical:
		prefix = "🚨"
	case AlertSevWarning:
		prefix = "⚠️"
	}
	fullText := fmt.Sprintf("%s [%s] %s\n%s", prefix, strings.ToUpper(severity), title, message)

	switch ch.Type {
	case "bark":
		if ch.URL == "" {
			return fmt.Errorf("Bark URL 为空")
		}
		endpoint := strings.TrimRight(ch.URL, "/")
		payload := map[string]any{
			"title": fmt.Sprintf("%s %s", prefix, title),
			"body":  message,
			"group": "BiliUPVideoClip",
		}
		if severity == AlertSevCritical {
			payload["level"] = "timeSensitive"
		}
		return s.postJSON(ctx, endpoint, payload, "")

	case "feishu":
		if ch.URL == "" {
			return fmt.Errorf("飞书 Webhook URL 为空")
		}
		payload := map[string]any{
			"msg_type": "text",
			"content":  map[string]string{"text": fullText},
		}
		return s.postJSON(ctx, ch.URL, payload, "")

	case "dingtalk":
		if ch.URL == "" {
			return fmt.Errorf("钉钉 Webhook URL 为空")
		}
		payload := map[string]any{
			"msgtype": "text",
			"text":    map[string]string{"content": fullText},
		}
		return s.postJSON(ctx, ch.URL, payload, "")

	case "wecom":
		if ch.URL == "" {
			return fmt.Errorf("企业微信 Webhook URL 为空")
		}
		payload := map[string]any{
			"msgtype": "text",
			"text":    map[string]string{"content": fullText},
		}
		return s.postJSON(ctx, ch.URL, payload, "")

	case "discord":
		if ch.URL == "" {
			return fmt.Errorf("Discord Webhook URL 为空")
		}
		payload := map[string]any{
			"content": fullText,
		}
		return s.postJSON(ctx, ch.URL, payload, "")

	case "telegram":
		if ch.Secret == "" || ch.ChatID == "" {
			return fmt.Errorf("Telegram 需要配置 Bot Token (secret) 和 chat_id")
		}
		base := strings.TrimRight(strings.TrimSpace(ch.URL), "/")
		if base == "" {
			base = "https://api.telegram.org"
		}
		endpoint := fmt.Sprintf("%s/bot%s/sendMessage", base, url.PathEscape(ch.Secret))
		payload := map[string]any{
			"chat_id": ch.ChatID,
			"text":    fullText,
		}
		return s.postJSON(ctx, endpoint, payload, "")

	case "webhook":
		if ch.URL == "" {
			return fmt.Errorf("Webhook URL 为空")
		}
		payload := map[string]any{
			"source":    "biliup-video-clip",
			"category":  category,
			"severity":  severity,
			"title":     title,
			"message":   message,
			"timestamp": time.Now().Format(time.RFC3339),
		}
		return s.postJSON(ctx, ch.URL, payload, ch.Secret)

	default:
		return fmt.Errorf("不支持的渠道类型: %s", ch.Type)
	}
}

func (s *AlertService) postJSON(ctx context.Context, endpoint string, payload any, bearer string) error {
	if observability.SinkFromContext(ctx) == nil {
		ctx = observability.WithSink(ctx, s.sink)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if strings.TrimSpace(bearer) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(bearer))
	}
	resp, err := observability.Do(s.client, req, observability.ProviderNotify, "push")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}
	return nil
}

func (s *AlertService) ListAlerts(limit int, unackedOnly bool) ([]model.SystemAlert, int64, error) {
	if s == nil || s.db == nil {
		return []model.SystemAlert{}, 0, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var unacked int64
	s.db.Model(&model.SystemAlert{}).Where("acknowledged = ?", false).Count(&unacked)

	var list []model.SystemAlert
	q := s.db.Order("id DESC").Limit(limit)
	if unackedOnly {
		q = q.Where("acknowledged = ?", false)
	}
	err := q.Find(&list).Error
	return list, unacked, err
}

func (s *AlertService) AckAlert(id uint) error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Model(&model.SystemAlert{}).Where("id = ?", id).Update("acknowledged", true).Error
}

func (s *AlertService) AckAllAlerts() (int64, error) {
	if s == nil || s.db == nil {
		return 0, nil
	}
	res := s.db.Model(&model.SystemAlert{}).Where("acknowledged = ?", false).Update("acknowledged", true)
	return res.RowsAffected, res.Error
}

func (s *AlertService) CountUnacked() int64 {
	if s == nil || s.db == nil {
		return 0
	}
	var n int64
	s.db.Model(&model.SystemAlert{}).Where("acknowledged = ?", false).Count(&n)
	return n
}

func maskSecretKeepEnds(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if len(raw) <= 8 {
		return "********"
	}
	return raw[:4] + "****" + raw[len(raw)-4:]
}
