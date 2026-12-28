package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/observability"
	"biliup-clip/backend/internal/pkg/bilibili"
	"biliup-clip/backend/internal/pkg/steam"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	AIJobStatusRunning = "running"
	AIJobStatusDone    = "done"
	AIJobStatusFailed  = "failed"

	AIDraftStatusPending   = "pending"
	AIDraftStatusAdopted   = "adopted"
	AIDraftStatusDismissed = "dismissed"
)

type LoadPartVideoshotFunc func(ctx context.Context, part *model.VideoPart) (*bilibili.VideoshotData, error)

type AIAutoTagService struct {
	changes    *ChangeFeed
	cfg        *config.Config
	db         *gorm.DB
	steam      *steam.Client
	mediaCache *MediaCacheService
	consensus  *ConsensusService
	alerts     *AlertService
	loadShot   LoadPartVideoshotFunc

	cfgMu          sync.Mutex
	mu             sync.Mutex
	runningSess    map[uint]uint               // sessionID -> jobID
	cancelFuncs    map[uint]context.CancelFunc // jobID -> cancelFunc
	maxConcurrency int
	workerID       string
	stopping       atomic.Bool
	workers        sync.WaitGroup
	workerCtx      context.Context
	cancelWorkers  context.CancelCauseFunc
}

func (s *AIAutoTagService) SetChangeFeed(feed *ChangeFeed) { s.changes = feed }

func NewAIAutoTagService(
	cfg *config.Config,
	db *gorm.DB,
	steamClient *steam.Client,
	mediaCache *MediaCacheService,
	consensus *ConsensusService,
) *AIAutoTagService {
	ctx, cancel := context.WithCancelCause(context.Background())
	return &AIAutoTagService{
		cfg:            cfg,
		db:             db,
		steam:          steamClient,
		mediaCache:     mediaCache,
		consensus:      consensus,
		runningSess:    make(map[uint]uint),
		cancelFuncs:    make(map[uint]context.CancelFunc),
		maxConcurrency: 1,
		workerID:       uuid.NewString(),
		workerCtx:      ctx,
		cancelWorkers:  cancel,
	}
}

// SetCallSink 在调度器启动前绑定后台任务的外呼采集器。
func (a *AIAutoTagService) SetCallSink(sink observability.CallSink) {
	a.workerCtx = observability.WithSink(a.workerCtx, sink)
}

func (a *AIAutoTagService) SetLoadShotFunc(fn LoadPartVideoshotFunc) {
	a.loadShot = fn
}

func (a *AIAutoTagService) SetAlertService(alerts *AlertService) {
	a.alerts = alerts
}

type AIStatusInfo struct {
	Configured     bool   `json:"configured"`
	Provider       string `json:"provider"`
	Model          string `json:"model"`
	AssistProvider string `json:"assist_provider,omitempty"`
	AssistModel    string `json:"assist_model,omitempty"`
	UsingProxy     bool   `json:"using_proxy"`
	RunningJobs    int    `json:"running_jobs"`
	QuotaStatus    string `json:"quota_status"`
	CircuitBroken  bool   `json:"circuit_broken"`
	CircuitReason  string `json:"circuit_reason,omitempty"`
}

// AnalysisOptions 控制单次 AI 分析触发的额度校验与来源标记
type AnalysisOptions struct {
	IgnoreBudget bool
	IsAuto       bool
}

// isUnconfirmedPlaceholderName 判断草稿名是否为待人工确认的未知占位名（禁止触发 Steam/Bangumi 模糊建档）
func isUnconfirmedPlaceholderName(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return true
	}
	return strings.Contains(low, "待确认") ||
		strings.HasPrefix(low, "未知游戏") ||
		strings.HasPrefix(low, "未知片段") ||
		strings.HasPrefix(low, "unknown")
}

func (a *AIAutoTagService) GetStatus() AIStatusInfo {
	status, _ := a.StatusAndQuota(a.runningCount())
	return status
}

func (a *AIAutoTagService) StatusAndQuota(running int) (AIStatusInfo, AIQuotaSnapshot) {
	aiCfg, err := a.readAIConfig()
	snap := AIQuotaSnapshot{Status: "blocked", StatusReason: "无法读取识别配置"}
	if err == nil {
		snap, _ = a.quotaSnapshot(aiCfg)
	}

	assistProvider := ""
	assistModel := ""
	if assistCfg, ok := aiCfg.AssistLLMConfig(); ok {
		assistProvider = assistCfg.Provider
		assistModel = assistCfg.Model
	}
	return AIStatusInfo{
		Configured:     aiCfg.IsConfigured(),
		Provider:       aiCfg.Provider,
		Model:          aiCfg.Model,
		AssistProvider: assistProvider,
		AssistModel:    assistModel,
		UsingProxy:     aiCfg.BaseURL != "" && aiCfg.BaseURL != "https://api.openai.com/v1",
		RunningJobs:    running,
		QuotaStatus:    snap.Status,
		CircuitBroken:  aiCfg.CircuitBroken,
		CircuitReason:  aiCfg.CircuitReason,
	}, snap
}

func (a *AIAutoTagService) activeModel() string {
	aiCfg := a.LoadAIConfig()
	if aiCfg.Model != "" {
		return aiCfg.Model
	}
	return "gpt-4o-mini"
}

// GetLatestJob 获取某场直播最新的 AI 分析任务及丰富后的草稿列表
func (a *AIAutoTagService) GetLatestJob(sessionID uint) (*model.AIAnalysisJob, error) {
	var job model.AIAnalysisJob
	if err := a.db.Where("session_id = ? AND "+attemptFilter, sessionID).Order("id DESC").First(&job).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if err := a.hydrateJobDrafts(&job); err != nil {
		return nil, err
	}
	return &job, nil
}

func (a *AIAutoTagService) hydrateJobDrafts(job *model.AIAnalysisJob) error {
	if job == nil || job.DraftsJSON == "" {
		if job != nil && job.Drafts == nil {
			job.Drafts = []model.AIDraftSegment{}
		}
		return nil
	}
	var drafts []model.AIDraftSegment
	if err := json.Unmarshal([]byte(job.DraftsJSON), &drafts); err != nil {
		job.Drafts = []model.AIDraftSegment{}
		return fmt.Errorf("解析任务 #%d 草稿失败: %w", job.ID, err)
	}
	// 批量预加载匹配到的本地游戏详情
	var gameIDs []uint
	for _, d := range drafts {
		if d.MatchedGameID != nil && *d.MatchedGameID > 0 {
			gameIDs = append(gameIDs, *d.MatchedGameID)
		}
	}
	gameMap := make(map[uint]model.Game)
	if len(gameIDs) > 0 {
		var games []model.Game
		if err := a.db.Preload("Parent").Where("id IN ?", gameIDs).Find(&games).Error; err != nil {
			return err
		}
		for _, g := range games {
			gameMap[g.ID] = g
		}
	}
	for i := range drafts {
		if drafts[i].MatchedGameID != nil {
			if g, ok := gameMap[*drafts[i].MatchedGameID]; ok {
				gCopy := g
				drafts[i].MatchedGame = &gCopy
			}
		}
	}
	job.Drafts = drafts
	return nil
}

// StartAnalysis 手动提交单场任务，重复请求返回现有排队或运行中的任务。
func (a *AIAutoTagService) StartAnalysis(sessionID uint, preferredBVID string) (*model.AIAnalysisJob, error) {
	return a.StartAnalysisWithOptions(sessionID, preferredBVID, AnalysisOptions{})
}

func (a *AIAutoTagService) StartAnalysisWithOptions(sessionID uint, preferredBVID string, opts AnalysisOptions) (*model.AIAnalysisJob, error) {
	trigger := "manual"
	if opts.IsAuto {
		trigger = "auto"
	}
	job, _, err := a.submitAnalysis(sessionID, preferredBVID, trigger, opts.IgnoreBudget, 0)
	return job, err
}

func (a *AIAutoTagService) submitAnalysis(sessionID uint, preferredBVID, trigger string, ignoreBudget bool, retryOf uint) (*model.AIAnalysisJob, bool, error) {
	if a.loadShot == nil {
		return nil, false, errors.New("雪碧图加载器未初始化")
	}
	if job, err := a.activeJob(sessionID); err != nil || job != nil {
		return job, false, err
	}
	// 保留单场请求的即时预算反馈；实际执行前，调度器仍按当时的用量复核。
	cfg, err := a.readAIConfig()
	if err != nil {
		return nil, false, err
	}
	// 重试允许先排队，仍要求有可用引擎。
	if err := a.checkQuota(cfg, trigger == "auto", ignoreBudget || trigger == "retry"); err != nil {
		return nil, false, err
	}
	var sess model.StreamSession
	if err := a.db.Preload("Videos.Parts").First(&sess, sessionID).Error; err != nil {
		return nil, false, fmt.Errorf("加载直播场次 #%d: %w", sessionID, err)
	}
	if len(sess.Videos) == 0 {
		return nil, false, errors.New("该直播场次下没有任何视频源")
	}
	job, created, err := a.enqueueAnalysis(sess, preferredBVID, trigger, ignoreBudget, retryOf, cfg)
	if err != nil || !created {
		return job, created, err
	}
	a.dispatchQueue()
	if err := a.db.First(job, job.ID).Error; err != nil {
		return nil, true, err
	}
	a.hydrateJobDrafts(job)
	return job, true, nil
}

// RunAutoTagPendingSessions 供后台定时循环调用：在开启 auto_tag_enabled 且未达预算/熔断时自动分析最新未打标场次
func (a *AIAutoTagService) RunAutoTagPendingSessions(ctx context.Context) int {
	if a == nil || a.db == nil || a.loadShot == nil {
		return 0
	}
	aiCfg, err := a.readAIConfig()
	if err != nil || !aiCfg.AutoTagEnabled || aiCfg.Provider == AIProviderDisabled || !aiCfg.IsConfigured() || aiCfg.CircuitBroken {
		return 0
	}
	if err := a.checkQuota(aiCfg, true, false); err != nil {
		return 0
	}

	// 挑选近期已封口（非 updating）且既无人工分段也无完成 AI 草稿的场次
	var recent []model.StreamSession
	db := a.db.WithContext(ctx)
	if err := db.Preload("Videos.Parts").Order("stream_date DESC, id DESC").Limit(12).Find(&recent).Error; err != nil || len(recent) == 0 {
		return 0
	}

	var segSIDs []uint
	if err := db.Model(&model.Segment{}).Where("score > ? AND shadow_hidden = ?", HideScoreThreshold, false).Distinct("session_id").Pluck("session_id", &segSIDs).Error; err != nil {
		return 0
	}
	tagged := make(map[uint]bool, len(segSIDs))
	for _, id := range segSIDs {
		tagged[id] = true
	}
	var jobSIDs []uint
	if err := db.Model(&model.AIAnalysisJob{}).
		Where("status IN ? OR (id IN ("+latestAttemptIDs+") AND (error_kind = ? OR status = ?))",
			[]string{AIJobStatusDone, AIJobStatusQueued, AIJobStatusRunning}, "interrupted", AIJobStatusCanceled).
		Distinct("session_id").Pluck("session_id", &jobSIDs).Error; err != nil {
		return 0
	}
	for _, id := range jobSIDs {
		tagged[id] = true
	}

	started := 0
	for _, sess := range recent {
		if ctx.Err() != nil {
			break
		}
		if tagged[sess.ID] || len(sess.Videos) == 0 {
			continue
		}
		// 仍在连载更新中的直播跳过，等封口后再消耗 AI 额度
		stillUpdating := false
		for _, v := range sess.Videos {
			if v.SyncStatus == model.VideoSyncUpdating {
				stillUpdating = true
				break
			}
		}
		if stillUpdating {
			continue
		}
		_, created, err := a.enqueueAnalysis(sess, "", "auto", false, 0, aiCfg)
		if err != nil {
			log.Printf("⚠️ [AIAutoTag:auto] skip session #%d: %v", sess.ID, err)
			break
		}
		if !created {
			continue
		}
		a.dispatchQueue()
		started++
		// 每次同步周期最多排队启动 1 场，避免并发打爆上游速率与内存
		break
	}
	return started
}
