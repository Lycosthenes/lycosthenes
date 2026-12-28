package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"time"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"

	"gorm.io/gorm/clause"
)

const SettingKeyAIConfig = "ai_config_json"

const (
	AIProviderDisabled  = "disabled"
	AIProviderOpenAI    = "openai"
	AIProviderAnthropic = "anthropic"
	AIProviderExternal  = "external"

	AIErrorQuotaExhausted = "quota_exhausted"
	AIErrorAuth           = "auth_error"
	AIErrorRateLimit      = "rate_limit"
	AIErrorProviderDown   = "provider_down"
	AIErrorBudgetBlocked  = "budget_blocked"
)

// ErrAIQuotaBlocked 表示任务因预算上限或熔断器拦截而被拒绝（前端可提示管理员选择「忽略本次预算强行运行」）
var ErrAIQuotaBlocked = errors.New("ai quota blocked")

type QuotaBlockedError struct {
	Reason        string
	CircuitBroken bool
}

func (e *QuotaBlockedError) Error() string {
	return e.Reason
}

func (e *QuotaBlockedError) Unwrap() error {
	return ErrAIQuotaBlocked
}

// AIConfig 描述可在管理后台热配置的 AI / 外部识别引擎设置、三维度预算及熔断状态
type AIConfig struct {
	Provider     string `json:"provider"`      // disabled | openai | anthropic | external
	BaseURL      string `json:"base_url"`      // OpenAI 兼容地址 / Anthropic 代理地址 / External 识别服务根地址
	APIKey       string `json:"api_key"`       // API Key 或 Bearer Token（GET 接口脱敏展示）
	Model        string `json:"model"`         // 模型名（external 可留空）
	CustomPrompt string `json:"custom_prompt"` // 可选：补充主播常用游戏黑话/识别规则（仅 LLM 生效）
	TimeoutSec   int    `json:"timeout_sec"`   // 单次分析超时秒数（默认 360s）

	// 引擎 + LLM 级联协同配置（当主引擎为 external 时生效，可选挂接辅助视觉 LLM）
	AssistProvider      string `json:"assist_provider,omitempty"`       // "" | disabled | openai | anthropic
	AssistBaseURL       string `json:"assist_base_url,omitempty"`       // 辅助视觉 LLM Base URL
	AssistAPIKey        string `json:"assist_api_key,omitempty"`        // 辅助视觉 LLM API Key（GET 接口脱敏展示）
	AssistModel         string `json:"assist_model,omitempty"`          // 辅助视觉 LLM 模型名
	AssistMinConfidence int    `json:"assist_min_confidence,omitempty"` // 低于此置信度或未知段触发 LLM 定向补盲（默认 65）
	AssistOnLowRes      bool   `json:"assist_on_low_res"`               // 检测到 160x90 低清雪碧图时直接路由给辅助 LLM

	// 自动触发策略
	AutoTagEnabled   bool `json:"auto_tag_enabled"`     // 后台同步新场次后是否自动发起 AI 分析
	AutoTagMaxPerDay int  `json:"auto_tag_max_per_day"` // 自动触发每日独立场次上限（0 表示跟随 daily_max_jobs）

	// 三维度日/月额度与单价（0 表示不限）
	DailyMaxJobs       int     `json:"daily_max_jobs"`
	MonthlyMaxJobs     int     `json:"monthly_max_jobs"`
	DailyMaxTokens     int64   `json:"daily_max_tokens"`
	MonthlyMaxTokens   int64   `json:"monthly_max_tokens"`
	DailyBudget        float64 `json:"daily_budget"`
	MonthlyBudget      float64 `json:"monthly_budget"`
	Currency           string  `json:"currency"`               // "$" | "¥"
	InputPricePer1M    float64 `json:"input_price_per_1m"`     // 每 100 万 Input Tokens 估算单价
	OutputPricePer1M   float64 `json:"output_price_per_1m"`    // 每 100 万 Output Tokens 估算单价
	WarnThresholdPct   int     `json:"warn_threshold_percent"` // 软预警比例（默认 80）
	ConsecutiveFailMax int     `json:"consecutive_fail_max"`   // 连续失败多少次触发故障告警与熔断（默认 3）

	// 熔断状态（自动维护，支持后台一键解除）
	CircuitBroken       bool       `json:"circuit_broken"`
	CircuitReason       string     `json:"circuit_reason,omitempty"`
	CircuitBrokenAt     *time.Time `json:"circuit_broken_at,omitempty"`
	ConsecutiveFailures int        `json:"consecutive_failures"`
}

// AIConfigView 为管理后台前端展示用的脱敏配置视图
type AIConfigView struct {
	AIConfig
	HasAPIKey          bool   `json:"has_api_key"`
	APIKeyMasked       string `json:"api_key_masked,omitempty"`
	HasAssistAPIKey    bool   `json:"has_assist_api_key"`
	AssistAPIKeyMasked string `json:"assist_api_key_masked,omitempty"`
}

// AIQuotaPeriodUsage 单个时间窗口（今日 / 本月）的汇总用量
type AIQuotaPeriodUsage struct {
	Jobs         int     `json:"jobs"`
	AutoJobs     int     `json:"auto_jobs"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	TotalTokens  int64   `json:"total_tokens"`
	Cost         float64 `json:"cost"`
}

// AIQuotaSnapshot 返回给管理后台仪表盘的完整额度快照
type AIQuotaSnapshot struct {
	Provider            string             `json:"provider"`
	Model               string             `json:"model"`
	Configured          bool               `json:"configured"`
	Currency            string             `json:"currency"`
	Status              string             `json:"status"` // ok | warning | blocked | disabled
	StatusReason        string             `json:"status_reason,omitempty"`
	CircuitBroken       bool               `json:"circuit_broken"`
	CircuitReason       string             `json:"circuit_reason,omitempty"`
	CircuitBrokenAt     *time.Time         `json:"circuit_broken_at,omitempty"`
	ConsecutiveFailures int                `json:"consecutive_failures"`
	WarnThresholdPct    int                `json:"warn_threshold_percent"`
	Today               AIQuotaPeriodUsage `json:"today"`
	Month               AIQuotaPeriodUsage `json:"month"`
	Limits              struct {
		DailyMaxJobs     int     `json:"daily_max_jobs"`
		MonthlyMaxJobs   int     `json:"monthly_max_jobs"`
		DailyMaxTokens   int64   `json:"daily_max_tokens"`
		MonthlyMaxTokens int64   `json:"monthly_max_tokens"`
		DailyBudget      float64 `json:"daily_budget"`
		MonthlyBudget    float64 `json:"monthly_budget"`
		AutoTagEnabled   bool    `json:"auto_tag_enabled"`
		AutoTagMaxPerDay int     `json:"auto_tag_max_per_day"`
	} `json:"limits"`
	Percents struct {
		DailyJobs     float64 `json:"daily_jobs"`
		MonthlyJobs   float64 `json:"monthly_jobs"`
		DailyTokens   float64 `json:"daily_tokens"`
		MonthlyTokens float64 `json:"monthly_tokens"`
		DailyBudget   float64 `json:"daily_budget"`
		MonthlyBudget float64 `json:"monthly_budget"`
		MaxPercent    float64 `json:"max_percent"`
	} `json:"percents"`
	ServerDate string `json:"server_date"`
}

func defaultAIConfigFromEnv(cfg *config.Config) AIConfig {
	out := AIConfig{
		Provider:           AIProviderDisabled,
		Currency:           "$",
		WarnThresholdPct:   80,
		TimeoutSec:         360,
		ConsecutiveFailMax: 3,
	}
	if cfg != nil {
		if cfg.AIProvider != "" {
			out.Provider = cfg.AIProvider
		}
		out.BaseURL = strings.TrimSpace(cfg.AIBaseURL)
		out.APIKey = strings.TrimSpace(cfg.AIAPIKey)
		out.Model = strings.TrimSpace(cfg.AIModel)
		out.AutoTagEnabled = cfg.AIAutoTag
		if cfg.AIDailyMaxJobs > 0 {
			out.DailyMaxJobs = cfg.AIDailyMaxJobs
		}
	}
	if out.Provider == AIProviderDisabled && (os.Getenv("ANTHROPIC_API_KEY") != "" || os.Getenv("ANTHROPIC_AUTH_TOKEN") != "") {
		out.Provider = AIProviderAnthropic
		out.APIKey = strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY"))
		if out.APIKey == "" {
			out.APIKey = strings.TrimSpace(os.Getenv("ANTHROPIC_AUTH_TOKEN"))
		}
		if out.BaseURL == "" {
			out.BaseURL = strings.TrimSpace(os.Getenv("ANTHROPIC_BASE_URL"))
		}
	}
	return normalizeAIConfig(out)
}

func normalizeAIConfig(c AIConfig) AIConfig {
	c.Provider = strings.ToLower(strings.TrimSpace(c.Provider))
	switch c.Provider {
	case AIProviderOpenAI, AIProviderAnthropic, AIProviderExternal, AIProviderDisabled:
	default:
		c.Provider = AIProviderDisabled
	}
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	c.APIKey = strings.TrimSpace(c.APIKey)
	c.Model = strings.TrimSpace(c.Model)
	c.CustomPrompt = strings.TrimSpace(c.CustomPrompt)

	c.AssistProvider = strings.ToLower(strings.TrimSpace(c.AssistProvider))
	switch c.AssistProvider {
	case AIProviderOpenAI, AIProviderAnthropic:
	default:
		c.AssistProvider = ""
	}
	c.AssistBaseURL = strings.TrimRight(strings.TrimSpace(c.AssistBaseURL), "/")
	c.AssistAPIKey = strings.TrimSpace(c.AssistAPIKey)
	c.AssistModel = strings.TrimSpace(c.AssistModel)
	if c.AssistProvider != "" {
		if c.AssistModel == "" {
			switch c.AssistProvider {
			case AIProviderOpenAI:
				c.AssistModel = "gpt-4o-mini"
			case AIProviderAnthropic:
				c.AssistModel = "claude-sonnet-5-5"
			}
		}
		if c.AssistProvider == AIProviderOpenAI && c.AssistBaseURL == "" {
			c.AssistBaseURL = "https://api.openai.com/v1"
		}
	}
	if c.AssistMinConfidence < 30 || c.AssistMinConfidence > 95 {
		c.AssistMinConfidence = 65
	}

	if c.Model == "" {
		switch c.Provider {
		case AIProviderOpenAI:
			c.Model = "gpt-4o-mini"
		case AIProviderAnthropic:
			c.Model = "claude-opus-5-5"
		case AIProviderExternal:
			c.Model = "external-vision"
		}
	}
	if c.Provider == AIProviderOpenAI && c.BaseURL == "" {
		c.BaseURL = "https://api.openai.com/v1"
	}
	if c.TimeoutSec < 30 {
		c.TimeoutSec = 360
	}
	if c.TimeoutSec > 1800 {
		c.TimeoutSec = 1800
	}
	if c.WarnThresholdPct < 10 || c.WarnThresholdPct > 99 {
		c.WarnThresholdPct = 80
	}
	if c.ConsecutiveFailMax < 1 || c.ConsecutiveFailMax > 20 {
		c.ConsecutiveFailMax = 3
	}
	if c.Currency != "¥" && c.Currency != "$" && c.Currency != "€" {
		c.Currency = "$"
	}
	if c.DailyMaxJobs < 0 {
		c.DailyMaxJobs = 0
	}
	if c.MonthlyMaxJobs < 0 {
		c.MonthlyMaxJobs = 0
	}
	if c.AutoTagMaxPerDay < 0 {
		c.AutoTagMaxPerDay = 0
	}
	if c.DailyMaxTokens < 0 {
		c.DailyMaxTokens = 0
	}
	if c.MonthlyMaxTokens < 0 {
		c.MonthlyMaxTokens = 0
	}
	if c.DailyBudget < 0 {
		c.DailyBudget = 0
	}
	if c.MonthlyBudget < 0 {
		c.MonthlyBudget = 0
	}
	if c.InputPricePer1M < 0 {
		c.InputPricePer1M = 0
	}
	if c.OutputPricePer1M < 0 {
		c.OutputPricePer1M = 0
	}
	return c
}

func (c AIConfig) IsConfigured() bool {
	switch c.Provider {
	case AIProviderOpenAI:
		return c.BaseURL != "" && (c.APIKey != "" || isLocalLoopbackURL(c.BaseURL))
	case AIProviderAnthropic:
		if c.APIKey != "" {
			return true
		}
		if os.Getenv("ANTHROPIC_API_KEY") != "" || os.Getenv("ANTHROPIC_AUTH_TOKEN") != "" {
			return true
		}
		if home, err := os.UserHomeDir(); err == nil {
			if _, err := os.Stat(home + "/.config/anthropic"); err == nil {
				return true
			}
		}
		return false
	case AIProviderExternal:
		return c.BaseURL != ""
	default:
		return false
	}
}

func isLocalLoopbackURL(raw string) bool {
	low := strings.ToLower(strings.TrimSpace(raw))
	return strings.Contains(low, "://127.0.0.1") ||
		strings.Contains(low, "://localhost") ||
		strings.Contains(low, "://host.docker.internal")
}

// AssistLLMConfig 当主引擎为 external 且已配置辅助视觉 LLM 时，构造可直接供 callVisionLLMJSON 使用的完整配置
func (c AIConfig) AssistLLMConfig() (AIConfig, bool) {
	if c.Provider != AIProviderExternal {
		return AIConfig{}, false
	}
	ap := strings.ToLower(strings.TrimSpace(c.AssistProvider))
	if ap != AIProviderOpenAI && ap != AIProviderAnthropic {
		return AIConfig{}, false
	}
	sub := c
	sub.Provider = ap
	sub.BaseURL = c.AssistBaseURL
	sub.APIKey = c.AssistAPIKey
	sub.Model = c.AssistModel
	sub = normalizeAIConfig(sub)
	if !sub.IsConfigured() {
		return AIConfig{}, false
	}
	return sub, true
}

func (c AIConfig) HasAssistLLM() bool {
	_, ok := c.AssistLLMConfig()
	return ok
}

func (c AIConfig) EstimateCost(inTok, outTok int64) float64 {
	if c.Provider == AIProviderExternal && !c.HasAssistLLM() {
		return 0
	}
	cost := (float64(inTok)/1_000_000.0)*c.InputPricePer1M + (float64(outTok)/1_000_000.0)*c.OutputPricePer1M
	return math.Round(cost*1000000) / 1000000
}

func (a *AIAutoTagService) LoadAIConfig() AIConfig {
	cfg, _ := a.readAIConfig()
	return cfg
}

// 展示配置可回退到环境默认值，调度时必须确认已读取持久化预算和熔断状态。
func (a *AIAutoTagService) readAIConfig() (AIConfig, error) {
	base := defaultAIConfigFromEnv(a.cfg)
	if a.db == nil {
		return base, nil
	}
	var row model.AppSetting
	if err := a.db.Where("key = ?", SettingKeyAIConfig).Find(&row).Error; err != nil {
		return base, fmt.Errorf("读取 AI 配置失败: %w", err)
	}
	if strings.TrimSpace(row.Value) == "" {
		return base, nil
	}
	var stored AIConfig
	if err := json.Unmarshal([]byte(row.Value), &stored); err != nil {
		return base, fmt.Errorf("解析 AI 配置失败: %w", err)
	}
	// 如果 DB 中留空 key 且 env 提供了同 provider 的 key，允许回退 env
	if stored.APIKey == "" && stored.Provider == base.Provider && base.APIKey != "" {
		stored.APIKey = base.APIKey
	}
	return normalizeAIConfig(stored), nil
}

func (a *AIAutoTagService) LoadAIConfigView() AIConfigView {
	c := a.LoadAIConfig()
	view := AIConfigView{
		AIConfig:           c,
		HasAPIKey:          c.APIKey != "",
		APIKeyMasked:       maskSecretKeepEnds(c.APIKey),
		HasAssistAPIKey:    c.AssistAPIKey != "",
		AssistAPIKeyMasked: maskSecretKeepEnds(c.AssistAPIKey),
	}
	view.APIKey = ""       // 绝不向前端回传明文 Key
	view.AssistAPIKey = "" // 绝不向前端回传辅助 LLM 明文 Key
	return view
}

func (a *AIAutoTagService) persistAIConfig(c AIConfig) error {
	if a.db == nil {
		return errors.New("database not initialized")
	}
	raw, err := json.Marshal(normalizeAIConfig(c))
	if err != nil {
		return err
	}
	return a.db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"}),
	}).Create(&model.AppSetting{Key: SettingKeyAIConfig, Value: string(raw)}).Error
}

// SaveAIConfig 保存管理员提交的 AI 配置；若 api_key 留空且未显式要求清空，则保留已有 Key
func (a *AIAutoTagService) SaveAIConfig(incoming AIConfig, clearAPIKey bool) (AIConfigView, error) {
	return a.SaveAIConfigWithOptions(incoming, clearAPIKey, false)
}

// SaveAIConfigWithOptions 支持独立清空主引擎 Key 或辅助视觉 LLM Key
func (a *AIAutoTagService) SaveAIConfigWithOptions(incoming AIConfig, clearAPIKey bool, clearAssistAPIKey bool) (AIConfigView, error) {
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()

	cur := a.LoadAIConfig()
	merged := incoming
	if clearAPIKey {
		merged.APIKey = ""
	} else if strings.TrimSpace(merged.APIKey) == "" || strings.TrimSpace(merged.APIKey) == maskSecretKeepEnds(cur.APIKey) {
		merged.APIKey = cur.APIKey
	}
	if clearAssistAPIKey {
		merged.AssistAPIKey = ""
	} else if strings.TrimSpace(merged.AssistAPIKey) == "" || strings.TrimSpace(merged.AssistAPIKey) == maskSecretKeepEnds(cur.AssistAPIKey) {
		merged.AssistAPIKey = cur.AssistAPIKey
	}
	// 保留当前熔断器运行时状态（除非显式通过 reset-breaker 解除或更换了 provider/key）
	providerChanged := strings.ToLower(strings.TrimSpace(merged.Provider)) != cur.Provider
	keyChanged := merged.APIKey != cur.APIKey && merged.APIKey != ""
	if !providerChanged && !keyChanged {
		merged.CircuitBroken = cur.CircuitBroken
		merged.CircuitReason = cur.CircuitReason
		merged.CircuitBrokenAt = cur.CircuitBrokenAt
		merged.ConsecutiveFailures = cur.ConsecutiveFailures
	} else {
		merged.CircuitBroken = false
		merged.CircuitReason = ""
		merged.CircuitBrokenAt = nil
		merged.ConsecutiveFailures = 0
	}

	merged = normalizeAIConfig(merged)
	if err := a.persistAIConfig(merged); err != nil {
		return a.LoadAIConfigView(), err
	}
	return a.LoadAIConfigView(), nil
}

// ResetCircuitBreaker 手动解除 AI 熔断状态并清零连续失败计数
func (a *AIAutoTagService) ResetCircuitBreaker() (AIConfigView, error) {
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()

	cur := a.LoadAIConfig()
	cur.CircuitBroken = false
	cur.CircuitReason = ""
	cur.CircuitBrokenAt = nil
	cur.ConsecutiveFailures = 0
	if err := a.persistAIConfig(cur); err != nil {
		return a.LoadAIConfigView(), err
	}
	return a.LoadAIConfigView(), nil
}

func (a *AIAutoTagService) tripCircuitBreaker(ctx context.Context, reason string, dedupKey string, category string) {
	a.cfgMu.Lock()
	cur := a.LoadAIConfig()
	alreadyBroken := cur.CircuitBroken
	now := time.Now()
	cur.CircuitBroken = true
	cur.CircuitReason = reason
	cur.CircuitBrokenAt = &now
	_ = a.persistAIConfig(cur)
	a.cfgMu.Unlock()

	if !alreadyBroken && a.alerts != nil {
		if dedupKey == "" {
			dedupKey = fmt.Sprintf("ai_breaker:%s:%s", category, now.Format("2006-01-02"))
		}
		a.alerts.EmitAlert(ctx, AlertInput{
			DedupKey: dedupKey,
			Cooldown: 6 * time.Hour,
			Category: category,
			Severity: AlertSevCritical,
			Title:    "AI 自动识别已触发熔断保护",
			Message:  reason + "。已自动暂停后续自动识别任务，请检查额度或服务状态后在管理后台一键解除熔断。",
		})
	}
}

func (a *AIAutoTagService) recordJobSuccess() {
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	cur := a.LoadAIConfig()
	if cur.ConsecutiveFailures != 0 {
		cur.ConsecutiveFailures = 0
		_ = a.persistAIConfig(cur)
	}
}

func (a *AIAutoTagService) recordJobFailure(errorKind, detail string) {
	a.recordJobFailureContext(a.workerCtx, errorKind, detail)
}

func (a *AIAutoTagService) recordJobFailureContext(ctx context.Context, errorKind, detail string) {
	a.cfgMu.Lock()
	cur := a.LoadAIConfig()
	cur.ConsecutiveFailures++
	fails := cur.ConsecutiveFailures
	maxFails := cur.ConsecutiveFailMax
	if maxFails <= 0 {
		maxFails = 3
	}
	_ = a.persistAIConfig(cur)
	a.cfgMu.Unlock()

	switch errorKind {
	case AIErrorQuotaExhausted:
		a.tripCircuitBreaker(ctx, "上游 API 额度/余额不足: "+detail, "ai_quota_exhausted:"+time.Now().Format("2006-01-02"), AlertCatAIQuota)
	case AIErrorAuth:
		a.tripCircuitBreaker(ctx, "上游 API 鉴权失败（Key 无效或权限不足）: "+detail, "ai_auth_err:"+time.Now().Format("2006-01-02"), AlertCatAIError)
	case AIErrorRateLimit, AIErrorProviderDown:
		if fails >= maxFails {
			a.tripCircuitBreaker(ctx,
				fmt.Sprintf("识别服务连续失败 %d 次 (%s): %s", fails, errorKind, detail),
				fmt.Sprintf("ai_consec_fail:%s:%s", errorKind, time.Now().Format("2006-01-02")),
				AlertCatAIError,
			)
		}
	}
}

// GetQuotaSnapshot 汇总今日与本月的 AI 用量、比例及状态（供管理后台仪表盘及事前校验共用）
func (a *AIAutoTagService) GetQuotaSnapshot() AIQuotaSnapshot {
	cfg, err := a.readAIConfig()
	if err != nil {
		return AIQuotaSnapshot{Status: "blocked", StatusReason: "无法读取识别配置"}
	}
	snap, _ := a.quotaSnapshot(cfg)
	return snap
}

func (a *AIAutoTagService) quotaSnapshot(cfg AIConfig) (AIQuotaSnapshot, error) {
	now := time.Now().In(cstLocation)
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, cstLocation)
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, cstLocation)

	snap := AIQuotaSnapshot{
		Provider:            cfg.Provider,
		Model:               cfg.Model,
		Configured:          cfg.IsConfigured(),
		Currency:            cfg.Currency,
		Status:              "ok",
		CircuitBroken:       cfg.CircuitBroken,
		CircuitReason:       cfg.CircuitReason,
		CircuitBrokenAt:     cfg.CircuitBrokenAt,
		ConsecutiveFailures: cfg.ConsecutiveFailures,
		WarnThresholdPct:    cfg.WarnThresholdPct,
		ServerDate:          now.Format("2006-01-02"),
	}
	snap.Limits.DailyMaxJobs = cfg.DailyMaxJobs
	snap.Limits.MonthlyMaxJobs = cfg.MonthlyMaxJobs
	snap.Limits.DailyMaxTokens = cfg.DailyMaxTokens
	snap.Limits.MonthlyMaxTokens = cfg.MonthlyMaxTokens
	snap.Limits.DailyBudget = cfg.DailyBudget
	snap.Limits.MonthlyBudget = cfg.MonthlyBudget
	snap.Limits.AutoTagEnabled = cfg.AutoTagEnabled
	snap.Limits.AutoTagMaxPerDay = cfg.AutoTagMaxPerDay

	if a.db != nil {
		var monthJobs []model.AIAnalysisJob
		// 旧记录可能含本地时区，SQLite 按文本比较时间。先留出时区偏移，再按北京时间精确筛选。
		if err := a.db.Select("started_at", "created_at", "trigger", "provider", "model", "input_tokens", "output_tokens", "estimated_cost").
			Where("COALESCE(started_at,created_at) >= ? AND status IN ?", monthStart.Add(-24*time.Hour), []string{AIJobStatusDone, AIJobStatusRunning}).
			Find(&monthJobs).Error; err != nil {
			snap.Status, snap.StatusReason = "blocked", "无法核实识别用量"
			return snap, fmt.Errorf("无法核实识别用量: %w", err)
		}

		for _, j := range monthJobs {
			executed := j.CreatedAt
			if j.StartedAt != nil {
				executed = *j.StartedAt
			}
			if executed.Before(monthStart) {
				continue
			}
			// 外部离线导入草稿（非 API 消耗）仅当有 provider 或 tokens 才计入统计；手工 import 且 tokens=0 不占额度
			if j.Provider == "" && j.InputTokens == 0 && j.OutputTokens == 0 && strings.Contains(j.Model, "import") {
				continue
			}
			inTok := j.InputTokens
			outTok := j.OutputTokens
			cost := j.EstimatedCost
			if cost == 0 && (inTok > 0 || outTok > 0) {
				cost = cfg.EstimateCost(inTok, outTok)
			}

			snap.Month.Jobs++
			if j.Trigger == "auto" {
				snap.Month.AutoJobs++
			}
			snap.Month.InputTokens += inTok
			snap.Month.OutputTokens += outTok
			snap.Month.TotalTokens += inTok + outTok
			snap.Month.Cost += cost

			if !executed.Before(dayStart) {
				snap.Today.Jobs++
				if j.Trigger == "auto" {
					snap.Today.AutoJobs++
				}
				snap.Today.InputTokens += inTok
				snap.Today.OutputTokens += outTok
				snap.Today.TotalTokens += inTok + outTok
				snap.Today.Cost += cost
			}
		}
	}
	snap.Today.Cost = math.Round(snap.Today.Cost*10000) / 10000
	snap.Month.Cost = math.Round(snap.Month.Cost*10000) / 10000

	pct := func(used, limit float64) float64 {
		if limit <= 0 {
			return 0
		}
		return math.Round((used/limit)*1000) / 10
	}
	snap.Percents.DailyJobs = pct(float64(snap.Today.Jobs), float64(cfg.DailyMaxJobs))
	snap.Percents.MonthlyJobs = pct(float64(snap.Month.Jobs), float64(cfg.MonthlyMaxJobs))
	if cfg.Provider != AIProviderExternal || cfg.HasAssistLLM() {
		snap.Percents.DailyTokens = pct(float64(snap.Today.TotalTokens), float64(cfg.DailyMaxTokens))
		snap.Percents.MonthlyTokens = pct(float64(snap.Month.TotalTokens), float64(cfg.MonthlyMaxTokens))
		snap.Percents.DailyBudget = pct(snap.Today.Cost, cfg.DailyBudget)
		snap.Percents.MonthlyBudget = pct(snap.Month.Cost, cfg.MonthlyBudget)
	}

	maxP := 0.0
	for _, p := range []float64{
		snap.Percents.DailyJobs, snap.Percents.MonthlyJobs,
		snap.Percents.DailyTokens, snap.Percents.MonthlyTokens,
		snap.Percents.DailyBudget, snap.Percents.MonthlyBudget,
	} {
		if p > maxP {
			maxP = p
		}
	}
	snap.Percents.MaxPercent = maxP

	if cfg.Provider == AIProviderDisabled {
		snap.Status = "disabled"
		snap.StatusReason = "识别引擎当前已禁用"
		return snap, nil
	}
	if cfg.CircuitBroken {
		snap.Status = "blocked"
		snap.StatusReason = cfg.CircuitReason
		return snap, nil
	}
	if reason := firstExceededLimitReason(cfg, snap); reason != "" {
		snap.Status = "blocked"
		snap.StatusReason = reason
		return snap, nil
	}
	if maxP >= float64(cfg.WarnThresholdPct) {
		snap.Status = "warning"
		snap.StatusReason = fmt.Sprintf("AI 用量已达到设定预算的 %.1f%%", maxP)
	}
	return snap, nil
}

func firstExceededLimitReason(cfg AIConfig, snap AIQuotaSnapshot) string {
	if cfg.DailyMaxJobs > 0 && snap.Today.Jobs >= cfg.DailyMaxJobs {
		return fmt.Sprintf("已达今日场次上限 (%d/%d 场)", snap.Today.Jobs, cfg.DailyMaxJobs)
	}
	if cfg.MonthlyMaxJobs > 0 && snap.Month.Jobs >= cfg.MonthlyMaxJobs {
		return fmt.Sprintf("已达本月场次上限 (%d/%d 场)", snap.Month.Jobs, cfg.MonthlyMaxJobs)
	}
	// 当主引擎为 external（$0 本地引擎）时，Token/费用预算超限仅自动停用辅助 LLM，不阻断主引擎运行
	if cfg.Provider != AIProviderExternal {
		if cfg.DailyMaxTokens > 0 && snap.Today.TotalTokens >= cfg.DailyMaxTokens {
			return fmt.Sprintf("已达今日 Token 上限 (%d/%d)", snap.Today.TotalTokens, cfg.DailyMaxTokens)
		}
		if cfg.MonthlyMaxTokens > 0 && snap.Month.TotalTokens >= cfg.MonthlyMaxTokens {
			return fmt.Sprintf("已达本月 Token 上限 (%d/%d)", snap.Month.TotalTokens, cfg.MonthlyMaxTokens)
		}
		if cfg.DailyBudget > 0 && snap.Today.Cost >= cfg.DailyBudget {
			return fmt.Sprintf("已达今日费用预算 (%s%.4f / %s%.2f)", cfg.Currency, snap.Today.Cost, cfg.Currency, cfg.DailyBudget)
		}
		if cfg.MonthlyBudget > 0 && snap.Month.Cost >= cfg.MonthlyBudget {
			return fmt.Sprintf("已达本月费用预算 (%s%.4f / %s%.2f)", cfg.Currency, snap.Month.Cost, cfg.Currency, cfg.MonthlyBudget)
		}
	}
	return ""
}

// CheckQuotaBeforeRun 在任务发起前进行三维度限额与熔断器校验
func (a *AIAutoTagService) CheckQuotaBeforeRun(isAuto bool, ignoreBudget bool) error {
	cfg, err := a.readAIConfig()
	if err != nil {
		return err
	}
	return a.checkQuota(cfg, isAuto, ignoreBudget)
}

func (a *AIAutoTagService) checkQuota(cfg AIConfig, isAuto, ignoreBudget bool) error {
	if cfg.Provider == AIProviderDisabled {
		return errors.New("AI 自动识别当前未启用，请先在管理后台「AI 与告警」中配置识别引擎")
	}
	if !cfg.IsConfigured() {
		return fmt.Errorf("识别引擎 (%s) 缺少必要配置（API Key 或服务地址），请先在管理后台完善", cfg.Provider)
	}
	if cfg.CircuitBroken && !ignoreBudget {
		return &QuotaBlockedError{
			Reason:        "AI 熔断器已触发：" + cfg.CircuitReason,
			CircuitBroken: true,
		}
	}
	if ignoreBudget {
		return nil
	}
	snap, err := a.quotaSnapshot(cfg)
	if err != nil {
		return err
	}
	if isAuto && cfg.AutoTagMaxPerDay > 0 && snap.Today.AutoJobs >= cfg.AutoTagMaxPerDay {
		return &QuotaBlockedError{
			Reason: fmt.Sprintf("已达每日自动分析上限 (%d/%d 场)", snap.Today.AutoJobs, cfg.AutoTagMaxPerDay),
		}
	}
	if reason := firstExceededLimitReason(cfg, snap); reason != "" {
		return &QuotaBlockedError{Reason: reason}
	}
	return nil
}

// CheckQuotaAfterJob 在任务完成后检查是否越过软预警线（默认80%）或硬熔断线（100%），按周期去重发送告警
func (a *AIAutoTagService) CheckQuotaAfterJob() {
	a.checkQuotaAfterJob(a.workerCtx)
}

func (a *AIAutoTagService) checkQuotaAfterJob(ctx context.Context) {
	if a.alerts == nil {
		return
	}
	cfg := a.LoadAIConfig()
	if cfg.Provider == AIProviderDisabled {
		return
	}
	snap := a.GetQuotaSnapshot()
	now := time.Now().In(cstLocation)
	dayKey := now.Format("2006-01-02")
	monthKey := now.Format("2006-01")
	warnPct := float64(cfg.WarnThresholdPct)

	type checkItem struct {
		name      string
		periodKey string
		pct       float64
		detail    string
	}
	items := []checkItem{
		{"今日分析场次", "day_jobs:" + dayKey, snap.Percents.DailyJobs, fmt.Sprintf("%d / %d 场", snap.Today.Jobs, cfg.DailyMaxJobs)},
		{"本月分析场次", "month_jobs:" + monthKey, snap.Percents.MonthlyJobs, fmt.Sprintf("%d / %d 场", snap.Month.Jobs, cfg.MonthlyMaxJobs)},
	}
	if cfg.Provider != AIProviderExternal || cfg.HasAssistLLM() {
		items = append(items,
			checkItem{"今日 Token 用量", "day_tokens:" + dayKey, snap.Percents.DailyTokens, fmt.Sprintf("%d / %d", snap.Today.TotalTokens, cfg.DailyMaxTokens)},
			checkItem{"本月 Token 用量", "month_tokens:" + monthKey, snap.Percents.MonthlyTokens, fmt.Sprintf("%d / %d", snap.Month.TotalTokens, cfg.MonthlyMaxTokens)},
			checkItem{"今日费用预算", "day_budget:" + dayKey, snap.Percents.DailyBudget, fmt.Sprintf("%s%.4f / %s%.2f", cfg.Currency, snap.Today.Cost, cfg.Currency, cfg.DailyBudget)},
			checkItem{"本月费用预算", "month_budget:" + monthKey, snap.Percents.MonthlyBudget, fmt.Sprintf("%s%.4f / %s%.2f", cfg.Currency, snap.Month.Cost, cfg.Currency, cfg.MonthlyBudget)},
		)
	}

	for _, it := range items {
		if it.pct <= 0 {
			continue
		}
		if it.pct >= 100 {
			a.alerts.EmitAlert(ctx, AlertInput{
				DedupKey: fmt.Sprintf("ai_quota_100:%s", it.periodKey),
				Cooldown: 0, // 同周期仅推一次
				Category: AlertCatAIQuota,
				Severity: AlertSevCritical,
				Title:    fmt.Sprintf("AI %s已达上限 (%.1f%%)", it.name, it.pct),
				Message:  fmt.Sprintf("%s 已消耗 %s，自动分析已暂停（手动触发可选择越权放行）。", it.name, it.detail),
			})
		} else if it.pct >= warnPct {
			a.alerts.EmitAlert(ctx, AlertInput{
				DedupKey: fmt.Sprintf("ai_quota_warn:%s", it.periodKey),
				Cooldown: 0,
				Category: AlertCatAIQuota,
				Severity: AlertSevWarning,
				Title:    fmt.Sprintf("AI %s预警 (%.1f%%)", it.name, it.pct),
				Message:  fmt.Sprintf("%s 已使用 %s，已超过 %d%% 预警线，请注意控制额度。", it.name, it.detail, cfg.WarnThresholdPct),
			})
		}
	}
}

// ClassifyUpstreamAIError 根据 HTTP 状态码与错误内容精准区分欠费、鉴权、限流与服务故障
func ClassifyUpstreamAIError(statusCode int, body string, rawErr error) (string, string) {
	msg := strings.TrimSpace(body)
	if msg == "" && rawErr != nil {
		msg = rawErr.Error()
	}
	low := strings.ToLower(msg)

	// 1. 欠费 / 余额不足（注意 OpenAI 余额耗尽也会返回 HTTP 429 + insufficient_quota）
	if statusCode == 402 ||
		strings.Contains(low, "insufficient_quota") ||
		strings.Contains(low, "billing_hard_limit") ||
		strings.Contains(low, "credit balance is too low") ||
		strings.Contains(low, "quota exceeded") ||
		strings.Contains(low, "exceeded your current quota") ||
		strings.Contains(low, "insufficient_balance") ||
		strings.Contains(low, "余额不足") ||
		strings.Contains(low, "额度不足") ||
		strings.Contains(low, "欠费") {
		return AIErrorQuotaExhausted, fmt.Sprintf("API 账户余额或配额不足 (HTTP %d): %s", statusCode, truncateMsg(msg, 240))
	}

	// 2. 鉴权失败
	if statusCode == 401 || statusCode == 403 ||
		strings.Contains(low, "invalid_api_key") ||
		strings.Contains(low, "authentication_error") ||
		strings.Contains(low, "incorrect api key") {
		return AIErrorAuth, fmt.Sprintf("API Key 无效或无权访问该模型 (HTTP %d): %s", statusCode, truncateMsg(msg, 240))
	}

	// 3. 普通频率限流
	if statusCode == 429 || strings.Contains(low, "rate_limit") || strings.Contains(low, "too many requests") {
		return AIErrorRateLimit, fmt.Sprintf("触发上游频率限制 (HTTP 429)，请稍后重试: %s", truncateMsg(msg, 200))
	}

	// 4. 服务端故障 / 连接超时 / 外部引擎离线
	if statusCode >= 500 || statusCode == 0 ||
		strings.Contains(low, "connection refused") ||
		strings.Contains(low, "context deadline exceeded") ||
		strings.Contains(low, "timeout") ||
		strings.Contains(low, "no such host") ||
		strings.Contains(low, "eof") {
		return AIErrorProviderDown, fmt.Sprintf("识别服务不可用或超时 (HTTP %d): %s", statusCode, truncateMsg(msg, 240))
	}

	return "", fmt.Sprintf("识别接口返回错误 (HTTP %d): %s", statusCode, truncateMsg(msg, 240))
}

func truncateMsg(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
