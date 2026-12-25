package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/bilibili"
	"biliup-clip/backend/internal/pkg/steam"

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
	queuePaused    bool
	maxConcurrency int
}

func NewAIAutoTagService(
	cfg *config.Config,
	db *gorm.DB,
	steamClient *steam.Client,
	mediaCache *MediaCacheService,
	consensus *ConsensusService,
) *AIAutoTagService {
	// 启动时把上次异常退出遗留的 running 任务标记为失败，避免前端死等
	now := time.Now()
	db.Model(&model.AIAnalysisJob{}).
		Where("status = ?", AIJobStatusRunning).
		Updates(map[string]any{
			"status":      AIJobStatusFailed,
			"stage":       "服务重启中断，请重新发起分析",
			"error_msg":   "后端服务重启导致分析中断",
			"finished_at": &now,
		})

	return &AIAutoTagService{
		cfg:            cfg,
		db:             db,
		steam:          steamClient,
		mediaCache:     mediaCache,
		consensus:      consensus,
		runningSess:    make(map[uint]uint),
		cancelFuncs:    make(map[uint]context.CancelFunc),
		maxConcurrency: 1,
	}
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
	a.mu.Lock()
	running := len(a.runningSess)
	a.mu.Unlock()

	aiCfg := a.LoadAIConfig()
	snap := a.GetQuotaSnapshot()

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
	}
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
	if err := a.db.Where("session_id = ?", sessionID).Order("id DESC").First(&job).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	a.hydrateJobDrafts(&job)
	return &job, nil
}

func (a *AIAutoTagService) hydrateJobDrafts(job *model.AIAnalysisJob) {
	if job == nil || job.DraftsJSON == "" {
		if job != nil && job.Drafts == nil {
			job.Drafts = []model.AIDraftSegment{}
		}
		return
	}
	var drafts []model.AIDraftSegment
	if err := json.Unmarshal([]byte(job.DraftsJSON), &drafts); err != nil {
		job.Drafts = []model.AIDraftSegment{}
		return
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
		a.db.Preload("Parent").Where("id IN ?", gameIDs).Find(&games)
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
}

// StartAnalysis 启动一场直播的异步 AI 视觉分析（若已在运行则直接返回运行中的任务）
func (a *AIAutoTagService) StartAnalysis(sessionID uint, preferredBVID string) (*model.AIAnalysisJob, error) {
	return a.StartAnalysisWithOptions(sessionID, preferredBVID, AnalysisOptions{})
}

// StartAnalysisWithOptions 支持按自动/手动触发模式执行三维度预算与熔断器校验
func (a *AIAutoTagService) StartAnalysisWithOptions(sessionID uint, preferredBVID string, opts AnalysisOptions) (*model.AIAnalysisJob, error) {
	if a.loadShot == nil {
		return nil, errors.New("雪碧图加载器未初始化")
	}
	if err := a.CheckQuotaBeforeRun(opts.IsAuto, opts.IgnoreBudget); err != nil {
		return nil, err
	}

	var sess model.StreamSession
	if err := a.db.Preload("Videos.Parts").First(&sess, sessionID).Error; err != nil {
		return nil, fmt.Errorf("直播场次 #%d 不存在", sessionID)
	}
	if len(sess.Videos) == 0 {
		return nil, errors.New("该直播场次下没有任何视频源")
	}

	aiCfg := a.LoadAIConfig()

	a.mu.Lock()
	if existingJobID, ok := a.runningSess[sessionID]; ok {
		a.mu.Unlock()
		var existing model.AIAnalysisJob
		if err := a.db.First(&existing, existingJobID).Error; err != nil {
			return nil, err
		}
		a.hydrateJobDrafts(&existing)
		return &existing, nil
	}

	chosenVideo := pickBestAnalysisVideo(sess.Videos, preferredBVID)
	now := time.Now()
	trigger := "manual"
	if opts.IsAuto {
		trigger = "auto"
	}
	job := model.AIAnalysisJob{
		SessionID:    sessionID,
		BVID:         chosenVideo.BVID,
		Provider:     aiCfg.Provider,
		Status:       AIJobStatusRunning,
		Stage:        "正在拉取全分P雪碧图与标题先验线索...",
		Progress:     8,
		Model:        aiCfg.Model,
		Trigger:      trigger,
		Attempt:      a.nextSessionAttempt(sessionID),
		IgnoreBudget: opts.IgnoreBudget,
		StartedAt:    &now,
	}
	if err := a.db.Create(&job).Error; err != nil {
		a.mu.Unlock()
		return nil, err
	}
	a.startAnalysisLocked(job.ID, sess, chosenVideo, aiCfg, opts)
	a.mu.Unlock()

	job.Drafts = []model.AIDraftSegment{}
	return &job, nil
}

// RunAutoTagPendingSessions 供后台定时循环调用：在开启 auto_tag_enabled 且未达预算/熔断时自动分析最新未打标场次
func (a *AIAutoTagService) RunAutoTagPendingSessions(ctx context.Context) int {
	if a == nil || a.db == nil || a.loadShot == nil {
		return 0
	}
	aiCfg := a.LoadAIConfig()
	if !aiCfg.AutoTagEnabled || aiCfg.Provider == AIProviderDisabled || !aiCfg.IsConfigured() || aiCfg.CircuitBroken {
		return 0
	}
	if err := a.CheckQuotaBeforeRun(true, false); err != nil {
		return 0
	}

	// 挑选近期已封口（非 updating）且既无人工分段也无完成 AI 草稿的场次
	var recent []model.StreamSession
	a.db.Preload("Videos.Parts").Order("stream_date DESC, id DESC").Limit(12).Find(&recent)
	if len(recent) == 0 {
		return 0
	}

	var segSIDs []uint
	a.db.Model(&model.Segment{}).Where("score > ? AND shadow_hidden = ?", HideScoreThreshold, false).Distinct("session_id").Pluck("session_id", &segSIDs)
	tagged := make(map[uint]bool, len(segSIDs))
	for _, id := range segSIDs {
		tagged[id] = true
	}
	var jobSIDs []uint
	a.db.Model(&model.AIAnalysisJob{}).Where("status IN ?", []string{AIJobStatusDone, AIJobStatusRunning}).Distinct("session_id").Pluck("session_id", &jobSIDs)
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
		if err := a.CheckQuotaBeforeRun(true, false); err != nil {
			break
		}
		if _, err := a.StartAnalysisWithOptions(sess.ID, "", AnalysisOptions{IsAuto: true}); err != nil {
			log.Printf("⚠️ [AIAutoTag:auto] skip session #%d: %v", sess.ID, err)
			break
		}
		started++
		// 每次同步周期最多排队启动 1 场，避免并发打爆上游速率与内存
		break
	}
	return started
}
