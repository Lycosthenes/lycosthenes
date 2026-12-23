package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/bilibili"
	"biliup-clip/backend/internal/pkg/steam"

	"github.com/anthropics/anthropic-sdk-go/v2"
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
	Configured    bool   `json:"configured"`
	Provider      string `json:"provider"`
	Model         string `json:"model"`
	UsingProxy    bool   `json:"using_proxy"`
	RunningJobs   int    `json:"running_jobs"`
	QuotaStatus   string `json:"quota_status"`
	CircuitBroken bool   `json:"circuit_broken"`
	CircuitReason string `json:"circuit_reason,omitempty"`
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

	return AIStatusInfo{
		Configured:    aiCfg.IsConfigured(),
		Provider:      aiCfg.Provider,
		Model:         aiCfg.Model,
		UsingProxy:    aiCfg.BaseURL != "" && aiCfg.BaseURL != "https://api.openai.com/v1",
		RunningJobs:   running,
		QuotaStatus:   snap.Status,
		CircuitBroken: aiCfg.CircuitBroken,
		CircuitReason: aiCfg.CircuitReason,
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
		if err := a.db.First(&existing, existingJobID).Error; err == nil {
			a.hydrateJobDrafts(&existing)
			return &existing, nil
		}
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
	a.runningSess[sessionID] = job.ID
	a.mu.Unlock()

	go a.runAnalysisJob(job.ID, sess, chosenVideo, aiCfg, opts)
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

// pickBestAnalysisVideo 选取最适合视觉分析的视频源：
// 优先使用用户当前在工作台查看的源；否则优先选总时长最长的源（覆盖最完整）
// pickBestAnalysisVideo 为视觉分段/AI 打标挑选最优视频源（详见 docs/VISION_DESIGN_NOTES.md ADR-01）：
//   - B 站每个分 P 固定仅返回 ~100 张 videoshot 缩略图：
//     官方源（~118min/P）约 71s/帧；第三方录播（~28.6min/P）约 17s/帧（4.15× 时间分辨率！）
//   - 因此在覆盖率完整（>=90% 最长源时长）且分 P 已入库的前提下，优先选择单 P 更短（帧更密）的源，
//     同等密度下优先 third_party/clean（无弹幕纯净流，不遮挡 HUD）> third_party/danmaku > official。
// PickBestAnalysisVideo 供外部任务导出接口复用的最优视觉分析视频源选择器
func PickBestAnalysisVideo(videos []model.Video, preferredBVID string) model.Video {
	return pickBestAnalysisVideo(videos, preferredBVID)
}

func pickBestAnalysisVideo(videos []model.Video, preferredBVID string) model.Video {
	pref := strings.TrimSpace(preferredBVID)
	if pref != "" {
		for _, v := range videos {
			if strings.EqualFold(v.BVID, pref) {
				return v
			}
		}
	}

	maxDur := 0
	for _, v := range videos {
		if v.Duration > maxDur {
			maxDur = v.Duration
		}
	}

	// 计算每个候选源的有效平均单 P 时长（越小 = 雪碧图时间分辨率越高）
	avgPartSec := func(v model.Video) float64 {
		if len(v.Parts) > 0 && v.Duration > 0 {
			return float64(v.Duration) / float64(len(v.Parts))
		}
		// 若尚未入库分 P，按大值处理，避免在无分 P 元数据时误选空壳源
		return 1e9
	}

	variantRank := func(v model.Video) int {
		if v.SourceType == model.SourceThirdParty {
			if v.Variant == model.VariantClean {
				return 3 // 无弹幕纯净流最佳：高密分 P + HUD 无遮挡
			}
			return 2 // 第三方弹幕版次之：同样 30min/P 高密分 P
		}
		return 1 // 官方源保底
	}

	best := videos[0]
	for _, v := range videos[1:] {
		bestComplete := maxDur == 0 || float64(best.Duration) >= float64(maxDur)*0.90
		candComplete := maxDur == 0 || float64(v.Duration) >= float64(maxDur)*0.90
		if candComplete != bestComplete {
			if candComplete {
				best = v
			}
			continue
		}

		// 在覆盖率都完整（或都残缺）的源之间，优先选择雪碧图时间密度明显更高的源（平均单 P 时长短 25% 以上）
		bAvg := avgPartSec(best)
		cAvg := avgPartSec(v)
		if cAvg < bAvg*0.75 {
			best = v
			continue
		}
		if bAvg < cAvg*0.75 {
			continue
		}

		// 密度接近时，优先无弹幕纯净流 > 弹幕版 > 官方源，再按总时长降序
		if variantRank(v) != variantRank(best) {
			if variantRank(v) > variantRank(best) {
				best = v
			}
			continue
		}
		if v.Duration > best.Duration {
			best = v
		}
	}
	return best
}

// computeCoveredDuration 计算一组视频在场次统一时间轴上合并覆盖的总有效时长（避免重叠区间重复计数）
func computeCoveredDuration(videos []model.Video) float64 {
	type interval struct{ s, e float64 }
	ivs := make([]interval, 0, len(videos))
	for _, v := range videos {
		if v.Duration <= 0 {
			continue
		}
		ivs = append(ivs, interval{s: v.OffsetSec, e: v.OffsetSec + float64(v.Duration)})
	}
	if len(ivs) == 0 {
		return 0
	}
	sort.Slice(ivs, func(i, j int) bool {
		if ivs[i].s != ivs[j].s {
			return ivs[i].s < ivs[j].s
		}
		return ivs[i].e < ivs[j].e
	})
	total := 0.0
	curS, curE := ivs[0].s, ivs[0].e
	for _, iv := range ivs[1:] {
		if iv.s <= curE {
			if iv.e > curE {
				curE = iv.e
			}
		} else {
			total += curE - curS
			curS, curE = iv.s, iv.e
		}
	}
	total += curE - curS
	return total
}

// selectAnalysisVideos 为一场直播挑选完整的视觉分析视频列表：
// - 若本场存在多段按时间串联的官方回放，且当前选中官方源（或第三方单源覆盖率不足多段官方合集总长的 90%），
//   自动返回按时间先后排序的全部官方回放切片，避免漏扫前半场/后半场；
// - 若存在完整覆盖整场的高密度第三方录播，仍优先使用单个第三方高密度源。
func selectAnalysisVideos(videos []model.Video, preferredBVID string) []model.Video {
	if len(videos) == 0 {
		return nil
	}
	primary := pickBestAnalysisVideo(videos, preferredBVID)
	var officials []model.Video
	for _, v := range videos {
		if v.SourceType == model.SourceOfficial {
			officials = append(officials, v)
		}
	}
	if len(officials) > 1 {
		sort.Slice(officials, func(i, j int) bool {
			return CompareOfficialVideosChronological(officials[i], officials[j])
		})
		if primary.SourceType == model.SourceOfficial {
			return officials
		}
		// 未强制指定第三方源时，若第三方源覆盖不足合并后官方总长的 90%，改用完整的多段官方串联源
		if strings.TrimSpace(preferredBVID) == "" {
			officialCovered := computeCoveredDuration(officials)
			if officialCovered > 0 && float64(primary.Duration) < officialCovered*0.90 {
				return officials
			}
		}
	}
	return []model.Video{primary}
}

func analysisVideosBounds(videos []model.Video) (minTS float64, maxTS float64) {
	if len(videos) == 0 {
		return 0, 0
	}
	minTS = videos[0].OffsetSec
	maxTS = videos[0].OffsetSec + float64(videos[0].Duration)
	for _, v := range videos {
		if v.OffsetSec < minTS {
			minTS = v.OffsetSec
		}
		if end := v.OffsetSec + float64(v.Duration); end > maxTS {
			maxTS = end
		}
		for _, p := range v.Parts {
			if pEnd := v.OffsetSec + float64(p.StartOffset) + float64(p.Duration); pEnd > maxTS {
				maxTS = pEnd
			}
		}
	}
	return minTS, maxTS
}

func (a *AIAutoTagService) updateJobProgress(jobID uint, stage string, progress int) {
	_ = a.db.Model(&model.AIAnalysisJob{}).Where("id = ?", jobID).Updates(map[string]any{
		"stage":    stage,
		"progress": progress,
	}).Error
}

func (a *AIAutoTagService) failJob(jobID uint, sessionID uint, errMsg string) {
	a.failJobWithKind(jobID, sessionID, "", errMsg)
}

func (a *AIAutoTagService) failJobWithKind(jobID uint, sessionID uint, errorKind string, errMsg string) {
	if a.isJobCanceled(jobID, nil) {
		return
	}
	kindLabel := errorKind
	if kindLabel == "" {
		kindLabel = "error"
	}
	log.Printf("❌ [AI] 失败任务 #%d | 场次 #%d | 原因(%s): %s", jobID, sessionID, kindLabel, errMsg)
	now := time.Now()
	_ = a.db.Model(&model.AIAnalysisJob{}).Where("id = ?", jobID).Updates(map[string]any{
		"status":      AIJobStatusFailed,
		"stage":       "分析失败",
		"error_kind":  errorKind,
		"error_msg":   errMsg,
		"finished_at": &now,
	}).Error
	if errorKind != "" {
		a.recordJobFailure(errorKind, errMsg)
	}
}

type rawSpriteFrame struct {
	idx       int
	page      int
	localTS   int
	videoTS   float64
	streamTS  float64
	sheetURL  string
	x0, y0    int
	w, h      int
	hash      dhash256
	partTitle string
	roomTitle string
	titleChg  bool
}

type aiRawSegment struct {
	StartTime  float64 `json:"start_time"`
	EndTime    float64 `json:"end_time"`
	Kind       string  `json:"kind"` // game | category
	GameName   string  `json:"game_name"`
	Platform   string  `json:"platform"`
	SubTag     string  `json:"sub_tag"`
	Note       string  `json:"note"`
	Confidence int     `json:"confidence"`
	Evidence   string  `json:"evidence"`
}

type aiCoarseResponse struct {
	Summary  string         `json:"summary"`
	Segments []aiRawSegment `json:"segments"`
}

type aiRefineResponse struct {
	Boundaries []struct {
		TransitionIndex int     `json:"transition_index"`
		RefinedTS       float64 `json:"refined_ts"`
		Reason          string  `json:"reason"`
	} `json:"boundaries"`
}

func (a *AIAutoTagService) runAnalysisJob(jobID uint, sess model.StreamSession, targetVideo model.Video, aiCfg AIConfig, opts AnalysisOptions) {
	jobStart := time.Now()
	timeout := time.Duration(aiCfg.TimeoutSec) * time.Second
	if timeout < 60*time.Second {
		timeout = 6 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)

	a.mu.Lock()
	a.cancelFuncs[jobID] = cancel
	a.mu.Unlock()

	defer func() {
		cancel()
		a.mu.Lock()
		delete(a.cancelFuncs, jobID)
		delete(a.runningSess, sess.ID)
		a.mu.Unlock()
		// 完成后尝试自动拉起下一条排队任务
		go a.dispatchQueue()
	}()

	// 1. 整理全分P时间轴与先验信息（同场存在多段接续官方回放时自动串联全部官方 BV，避免漏扫前半场/后半场）
	analysisVideos := selectAnalysisVideos(sess.Videos, targetVideo.BVID)
	if len(analysisVideos) == 0 {
		analysisVideos = []model.Video{targetVideo}
	}
	for i := range analysisVideos {
		EnrichVideoTimeline(&analysisVideos[i])
		sort.Slice(analysisVideos[i].Parts, func(aIdx, bIdx int) bool {
			return analysisVideos[i].Parts[aIdx].Page < analysisVideos[i].Parts[bIdx].Page
		})
	}
	if len(analysisVideos) > 1 {
		bvs := make([]string, 0, len(analysisVideos))
		for _, v := range analysisVideos {
			bvs = append(bvs, v.BVID)
		}
		log.Printf("🤖 [AI] 开始任务 #%d | %s (串联 %d 段官方回放: %s) | 引擎 %s / %s",
			jobID, sess.StreamDate, len(analysisVideos), strings.Join(bvs, "+"), aiCfg.Provider, aiCfg.Model)
	} else {
		log.Printf("🤖 [AI] 开始任务 #%d | %s (%s) | 引擎 %s / %s", jobID, sess.StreamDate, analysisVideos[0].BVID, aiCfg.Provider, aiCfg.Model)
	}

	// 若配置为通用外部识别引擎 (external)，跳过拼图与 Prompt，直接透传结构化场次与雪碧图目录
	if aiCfg.Provider == AIProviderExternal {
		a.runExternalAnalysisJob(ctx, jobID, &sess, analysisVideos, aiCfg)
		return
	}

	titleHintsSet := make(map[string]bool)
	var titleHints []string
	var siblingTitles []string
	for i := range sess.Videos {
		v := &sess.Videos[i]
		siblingTitles = append(siblingTitles, fmt.Sprintf("[%s/%s] %s", v.SourceType, v.OwnerName, v.Title))
		for _, g := range ExtractTitleGameHints(v.Title) {
			if !titleHintsSet[g] {
				titleHintsSet[g] = true
				titleHints = append(titleHints, g)
			}
		}
	}

	// 2. 拉取雪碧图并计算每帧 256-bit dHash
	a.updateJobProgress(jobID, "Stage 1/4：解码雪碧图并执行本地视觉突变点检测...", 18)
	allFrames, err := a.extractAllRawFramesMulti(ctx, analysisVideos)
	if err != nil || len(allFrames) < 3 {
		errText := "无法提取足够的雪碧图缩略帧"
		if err != nil {
			errText = err.Error()
		}
		a.failJob(jobID, sess.ID, errText)
		return
	}

	minStreamTS := allFrames[0].streamTS
	maxStreamTS := allFrames[len(allFrames)-1].streamTS
	if vMin, vMax := analysisVideosBounds(analysisVideos); vMax > maxStreamTS {
		maxStreamTS = vMax
		if vMin < minStreamTS {
			minStreamTS = vMin
		}
	}

	// 本地视觉突变检测 + 智能粗采样（最多 100 帧 = 4 张 5x5 拼图）
	changeIndices := detectVisualChangePoints(allFrames, 18)
	sampled := sampleCoarseFrames(allFrames, changeIndices, 100)

	a.updateJobProgress(jobID, fmt.Sprintf("Stage 2/4：生成 %d 帧带时间戳网格拼图，准备发送给视觉大模型...", len(sampled)), 34)
	coarseSheets, err := a.renderContactSheets(ctx, sampled, 5, 5)
	if err != nil || len(coarseSheets) == 0 {
		a.failJob(jobID, sess.ID, fmt.Sprintf("生成缩略图拼图失败: %v", err))
		return
	}

	// 3. 构建本地已知游戏库上下文（动态注入目标主播名与后台自定义 Prompt 补充）
	localGames := a.loadLocalGamesCatalog()
	upName := ""
	if a.cfg != nil {
		upName = strings.TrimSpace(a.cfg.TargetUPName)
	}
	systemPrompt := buildAutoTagSystemPrompt(upName, aiCfg.CustomPrompt, localGames)
	userPrompt := buildCoarseUserPrompt(&sess, analysisVideos, siblingTitles, titleHints, sampled, changeIndices, allFrames, minStreamTS, maxStreamTS)

	a.updateJobProgress(jobID, fmt.Sprintf("Stage 3/4：%s (%s) 正在视觉识别 %d 张拼图（%d 帧）...", aiCfg.Model, aiCfg.Provider, len(coarseSheets), len(sampled)), 50)

	coarseJSON, inTok1, outTok1, err := a.callVisionLLMJSON(ctx, aiCfg, systemPrompt, userPrompt, coarseSheets, coarseOutputSchema())
	if err != nil {
		var uErr *upstreamAIError
		if errors.As(err, &uErr) {
			a.failJobWithKind(jobID, sess.ID, uErr.Kind, uErr.Message)
		} else {
			a.failJob(jobID, sess.ID, err.Error())
		}
		return
	}

	var coarseResp aiCoarseResponse
	if err := unmarshalLooseJSON(coarseJSON, &coarseResp); err != nil {
		a.failJob(jobID, sess.ID, fmt.Sprintf("解析 AI 返回的结构化片段失败: %v", err))
		return
	}
	if len(coarseResp.Segments) == 0 {
		a.failJob(jobID, sess.ID, "AI 未能从缩略图中识别出有效分段，请稍后重试")
		return
	}

	// 规整化粗筛分段
	segments := normalizeRawSegments(coarseResp.Segments, minStreamTS, maxStreamTS)

	totalIn := inTok1
	totalOut := outTok1
	totalSheets := len(coarseSheets)

	// 4. Stage 3b：对游戏切换边界做高密度逐帧精修（若 Stage 1 已耗尽剩余预算则自动跳过精修保留粗结果）
	if len(segments) >= 2 && a.canAffordRefine(aiCfg, totalIn, totalOut, opts.IgnoreBudget) {
		a.updateJobProgress(jobID, fmt.Sprintf("Stage 3.5/4：对 %d 个切换边界生成高密度逐帧图进行精准卡点...", len(segments)-1), 72)
		refined, inTok2, outTok2, extraSheets := a.refineSegmentBoundaries(ctx, aiCfg, systemPrompt, segments, allFrames)
		totalIn += inTok2
		totalOut += outTok2
		totalSheets += extraSheets
		if len(refined) > 0 {
			segments = normalizeRawSegments(refined, minStreamTS, maxStreamTS)
		}
	}

	// 5. Stage 4：四库联动自动实体匹配（本地库 → Steam → Bangumi 多平台 → Modrinth）
	a.updateJobProgress(jobID, fmt.Sprintf("Stage 4/4：正在为 %d 个草稿匹配 Steam / 主机 / 整合包游戏库...", len(segments)), 88)
	drafts := make([]model.AIDraftSegment, 0, len(segments))
	for _, seg := range segments {
		d := a.matchDraftToLibraries(ctx, seg, localGames)
		drafts = append(drafts, d)
	}

	estCost := aiCfg.EstimateCost(totalIn, totalOut)
	draftsBytes, _ := json.Marshal(drafts)
	summary := strings.TrimSpace(coarseResp.Summary)
	if summary == "" {
		summary = fmt.Sprintf("已完成全场 %s 视觉分析，共识别出 %d 个建议片段。", formatSecHMS(maxStreamTS-minStreamTS), len(drafts))
	}

	if a.isJobCanceled(jobID, ctx) {
		return
	}
	finishedAt := time.Now()
	_ = a.db.Model(&model.AIAnalysisJob{}).Where("id = ?", jobID).Updates(map[string]any{
		"provider":        aiCfg.Provider,
		"status":          AIJobStatusDone,
		"stage":           fmt.Sprintf("分析完成：共生成 %d 个草稿片段（请预览并一键采纳）", len(drafts)),
		"progress":        100,
		"summary":         summary,
		"drafts_json":     string(draftsBytes),
		"frames_analyzed": len(sampled),
		"sheets_count":    totalSheets,
		"input_tokens":    totalIn,
		"output_tokens":   totalOut,
		"estimated_cost":  estCost,
		"error_kind":      "",
		"error_msg":       "",
		"finished_at":     &finishedAt,
	}).Error

	a.recordJobSuccess()
	a.CheckQuotaAfterJob()
	log.Printf("✅ [AI] 完成任务 #%d | %s | 草稿 %d 段 | Tokens %d+%d | 耗时 %s",
		jobID, sess.StreamDate, len(drafts), totalIn, totalOut, time.Since(jobStart).Round(time.Millisecond))
}

func (a *AIAutoTagService) canAffordRefine(aiCfg AIConfig, curIn, curOut int64, ignoreBudget bool) bool {
	if ignoreBudget || aiCfg.Provider == AIProviderExternal {
		return true
	}
	snap := a.GetQuotaSnapshot()
	curTok := curIn + curOut
	curCost := aiCfg.EstimateCost(curIn, curOut)
	if aiCfg.DailyMaxTokens > 0 && snap.Today.TotalTokens+curTok >= aiCfg.DailyMaxTokens {
		return false
	}
	if aiCfg.MonthlyMaxTokens > 0 && snap.Month.TotalTokens+curTok >= aiCfg.MonthlyMaxTokens {
		return false
	}
	if aiCfg.DailyBudget > 0 && snap.Today.Cost+curCost >= aiCfg.DailyBudget {
		return false
	}
	if aiCfg.MonthlyBudget > 0 && snap.Month.Cost+curCost >= aiCfg.MonthlyBudget {
		return false
	}
	return true
}

// runExternalAnalysisJob 外部识别引擎通道（如本地私有 vision-tagger serve 或自定义 Python/Go 服务）
func (a *AIAutoTagService) runExternalAnalysisJob(
	ctx context.Context,
	jobID uint,
	sess *model.StreamSession,
	analysisVideos []model.Video,
	aiCfg AIConfig,
) {
	a.updateJobProgress(jobID, "Stage 1/3：准备全分P雪碧图目录并构建外部识别请求...", 20)

	allTitles := make([]string, 0, len(sess.Videos)+1)
	seenTitle := map[string]bool{}
	for _, v := range sess.Videos {
		t := strings.TrimSpace(v.Title)
		if t != "" && !seenTitle[t] {
			seenTitle[t] = true
			allTitles = append(allTitles, t)
		}
	}
	if t := strings.TrimSpace(sess.Title); t != "" && !seenTitle[t] {
		allTitles = append(allTitles, t)
	}

	primary := analysisVideos[0]
	minOffset, maxEnd := analysisVideosBounds(analysisVideos)
	totalParts := 0
	for i := range analysisVideos {
		totalParts += len(analysisVideos[i].Parts)
	}
	parts := make([]ExternalAnalyzePart, 0, totalParts)
	seqPage := 1
	for i := range analysisVideos {
		v := &analysisVideos[i]
		shiftSec := int(math.Round(v.OffsetSec - minOffset))
		for j := range v.Parts {
			p := &v.Parts[j]
			shot, _ := a.loadShot(ctx, p)
			pageNum := p.Page
			if len(analysisVideos) > 1 {
				pageNum = seqPage
				seqPage++
			}
			parts = append(parts, ExternalAnalyzePart{
				Page:        pageNum,
				CID:         p.CID,
				Duration:    p.Duration,
				StartOffset: shiftSec + p.StartOffset,
				PartTitle:   p.PartTitle,
				Videoshot:   shot,
			})
		}
	}

	reqDuration := primary.Duration
	if span := int(math.Round(maxEnd - minOffset)); len(analysisVideos) > 1 && span > reqDuration {
		reqDuration = span
	}
	reqBody := ExternalAnalyzeRequest{
		SessionID:  sess.ID,
		StreamDate: sess.StreamDate,
		Title:      sess.Title,
		AllTitles:  allTitles,
		BVID:       primary.BVID,
		SourceType: primary.SourceType,
		Variant:    primary.Variant,
		Duration:   reqDuration,
		OffsetSec:  minOffset,
		Parts:      parts,
	}

	a.updateJobProgress(jobID, fmt.Sprintf("Stage 2/3：正在调用外部识别引擎 (%s) 分析 %d 个分P...", aiCfg.BaseURL, len(parts)), 48)
	extResp, err := a.callExternalAnalyze(ctx, aiCfg, reqBody)
	if err != nil {
		var uErr *upstreamAIError
		if errors.As(err, &uErr) {
			a.failJobWithKind(jobID, sess.ID, uErr.Kind, uErr.Message)
		} else {
			a.failJobWithKind(jobID, sess.ID, AIErrorProviderDown, err.Error())
		}
		return
	}
	if len(extResp.Segments) == 0 {
		a.failJob(jobID, sess.ID, "外部识别引擎未返回任何有效分段")
		return
	}

	a.updateJobProgress(jobID, fmt.Sprintf("Stage 3/3：正在将 %d 个识别结果对齐到本地与游戏字典...", len(extResp.Segments)), 82)
	localGames := a.loadLocalGamesCatalog()
	gameByID := make(map[uint]model.Game, len(localGames))
	for _, g := range localGames {
		gameByID[g.ID] = g
	}

	drafts := make([]model.AIDraftSegment, 0, len(extResp.Segments))
	for _, seg := range extResp.Segments {
		if seg.EndTime <= seg.StartTime+5 {
			continue
		}
		if seg.GameID > 0 {
			if g, ok := gameByID[seg.GameID]; ok {
				gid := g.ID
				kind := seg.Kind
				if kind == "" {
					if g.Type == model.GameTypeCategory {
						kind = "category"
					} else {
						kind = "game"
					}
				}
				conf := seg.Confidence
				if conf <= 0 {
					conf = 85
				}
				drafts = append(drafts, model.AIDraftSegment{
					ID:            uuid.NewString(),
					StartTime:     math.Round(seg.StartTime),
					EndTime:       math.Round(seg.EndTime),
					Kind:          kind,
					GameName:      g.Name,
					Platform:      seg.Platform,
					SubTag:        strings.TrimSpace(seg.SubTag),
					Note:          strings.TrimSpace(seg.Note),
					Confidence:    conf,
					Evidence:      strings.TrimSpace(seg.Evidence),
					MatchSource:   "local",
					MatchedGameID: &gid,
					SuggestedName: g.Name,
					Status:        AIDraftStatusPending,
				})
				continue
			}
		}
		rawSeg := aiRawSegment{
			StartTime:  math.Round(seg.StartTime),
			EndTime:    math.Round(seg.EndTime),
			Kind:       seg.Kind,
			GameName:   seg.GameName,
			Platform:   seg.Platform,
			SubTag:     seg.SubTag,
			Note:       seg.Note,
			Confidence: seg.Confidence,
			Evidence:   seg.Evidence,
		}
		drafts = append(drafts, a.matchDraftToLibraries(ctx, rawSeg, localGames))
	}

	if len(drafts) == 0 {
		a.failJob(jobID, sess.ID, "外部识别引擎分段过滤后为空")
		return
	}

	modelName := strings.TrimSpace(extResp.Model)
	if modelName == "" {
		modelName = aiCfg.Model
	}
	summary := strings.TrimSpace(extResp.Summary)
	if summary == "" {
		summary = fmt.Sprintf("外部识别引擎完成分析，共生成 %d 个建议分段。", len(drafts))
	}
	draftsBytes, _ := json.Marshal(drafts)

	if a.isJobCanceled(jobID, ctx) {
		return
	}
	extFinishedAt := time.Now()
	_ = a.db.Model(&model.AIAnalysisJob{}).Where("id = ?", jobID).Updates(map[string]any{
		"provider":        AIProviderExternal,
		"model":           modelName,
		"status":          AIJobStatusDone,
		"stage":           fmt.Sprintf("分析完成：共生成 %d 个草稿片段（请预览并一键采纳）", len(drafts)),
		"progress":        100,
		"summary":         summary,
		"finished_at":     &extFinishedAt,
		"drafts_json":     string(draftsBytes),
		"frames_analyzed": extResp.FramesAnalyzed,
		"sheets_count":    0,
		"input_tokens":    0,
		"output_tokens":   0,
		"estimated_cost":  0,
		"error_kind":      "",
		"error_msg":       "",
	}).Error

	a.recordJobSuccess()
	a.CheckQuotaAfterJob()
	log.Printf("✅ [AIAutoTag:external] session=%d (%s) job=%d done: %d drafts, frames=%d",
		sess.ID, sess.StreamDate, jobID, len(drafts), extResp.FramesAnalyzed)
}

func (a *AIAutoTagService) extractAllRawFramesMulti(ctx context.Context, videos []model.Video) ([]rawSpriteFrame, error) {
	var out []rawSpriteFrame
	for i := range videos {
		frames, err := a.extractAllRawFrames(ctx, &videos[i])
		if err != nil {
			continue
		}
		out = append(out, frames...)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].streamTS < out[j].streamTS
	})
	// 多段合并时对极近时间戳去重（<=0.5s），保持时间严格递增
	dedup := make([]rawSpriteFrame, 0, len(out))
	for _, f := range out {
		if len(dedup) > 0 && math.Abs(f.streamTS-dedup[len(dedup)-1].streamTS) < 0.5 {
			continue
		}
		f.idx = len(dedup)
		dedup = append(dedup, f)
	}
	return dedup, nil
}

func (a *AIAutoTagService) extractAllRawFrames(ctx context.Context, video *model.Video) ([]rawSpriteFrame, error) {
	var out []rawSpriteFrame
	for i := range video.Parts {
		part := &video.Parts[i]
		shot, err := a.loadShot(ctx, part)
		if err != nil || shot == nil || len(shot.Images) == 0 || shot.ImgXSize <= 0 || shot.ImgYSize <= 0 {
			continue
		}
		perSheet := shot.ImgXLen * shot.ImgYLen
		if perSheet <= 0 {
			perSheet = 100
		}
		// 逐张流式解码雪碧图：同时只在内存中驻留当前 1 张大图，算完 dHash 立刻丢弃，避免长直播 OOM
		curSheetIdx := -1
		var curImg image.Image
		pStart := float64(part.StartOffset)

		for idx, localTS := range shot.Index {
			if idx > 0 && localTS == shot.Index[idx-1] {
				continue
			}
			sheetIdx := idx / perSheet
			if sheetIdx >= len(shot.Images) {
				break
			}
			if sheetIdx != curSheetIdx {
				rawBytes, _, fErr := a.mediaCache.GetOrFetchImage(ctx, shot.Images[sheetIdx])
				if fErr != nil {
					break
				}
				decoded, _, dErr := image.Decode(bytes.NewReader(rawBytes))
				if dErr != nil {
					break
				}
				curImg = decoded
				curSheetIdx = sheetIdx
			}

			inSheet := idx % perSheet
			col := inSheet % shot.ImgXLen
			row := inSheet / shot.ImgXLen
			x0 := col * shot.ImgXSize
			y0 := row * shot.ImgYSize

			vTS := pStart + float64(localTS)
			h := computeBottomDHash256(curImg, x0, y0, shot.ImgXSize, shot.ImgYSize)

			out = append(out, rawSpriteFrame{
				idx:       len(out),
				page:      part.Page,
				localTS:   localTS,
				videoTS:   vTS,
				streamTS:  vTS + video.OffsetSec,
				sheetURL:  shot.Images[sheetIdx],
				x0:        x0,
				y0:        y0,
				w:         shot.ImgXSize,
				h:         shot.ImgYSize,
				hash:      h,
				partTitle: part.PartTitle,
				roomTitle: part.RoomTitle,
				titleChg:  part.RoomTitleChange && idx == 0,
			})
		}
		curImg = nil
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].streamTS < out[j].streamTS
	})
	for i := range out {
		out[i].idx = i
	}
	return out, nil
}

// detectVisualChangePoints 使用 256-bit 下半区 dHash 窗口差分寻找画面风格发生显著跳变的帧下标
func detectVisualChangePoints(frames []rawSpriteFrame, maxPoints int) []int {
	if len(frames) < 6 {
		return nil
	}
	type spike struct {
		idx   int
		score float64
		ts    float64
	}
	var spikes []spike
	for i := 2; i < len(frames)-2; i++ {
		// 对比前2帧均值窗口 vs 后2帧，抵抗单帧黑屏闪烁
		d1 := float64(frames[i-1].hash.hamming(frames[i].hash))
		d2 := float64(frames[i-2].hash.hamming(frames[i+1].hash))
		d3 := float64(frames[i-1].hash.hamming(frames[i+2].hash))
		// 自身内部一致性：前后各自稳定但跨过 i 时剧变，说明大概率是换游戏/切界面！
		preStable := float64(frames[i-2].hash.hamming(frames[i-1].hash))
		postStable := float64(frames[i+1].hash.hamming(frames[i+2].hash))
		score := (d1 + d2 + d3) / 3.0
		if preStable < 65 && postStable < 65 {
			score += 18
		}
		if frames[i].titleChg {
			score += 60
		}
		if score >= 82 {
			spikes = append(spikes, spike{idx: i, score: score, ts: frames[i].streamTS})
		}
	}

	sort.Slice(spikes, func(i, j int) bool {
		return spikes[i].score > spikes[j].score
	})

	var selected []int
	var selectedTS []float64
	for _, sp := range spikes {
		if len(selected) >= maxPoints {
			break
		}
		tooClose := false
		for _, prev := range selectedTS {
			if math.Abs(sp.ts-prev) < 90 {
				tooClose = true
				break
			}
		}
		if !tooClose {
			selected = append(selected, sp.idx)
			selectedTS = append(selectedTS, sp.ts)
		}
	}
	sort.Ints(selected)
	return selected
}

func sampleCoarseFrames(all []rawSpriteFrame, changeIndices []int, maxFrames int) []rawSpriteFrame {
	if len(all) <= maxFrames {
		return all
	}
	picked := make(map[int]bool)
	picked[0] = true
	picked[len(all)-1] = true

	// 1. 优先加入所有改直播间标题帧和视觉突变点前后帧
	for i, f := range all {
		if f.titleChg {
			picked[i] = true
			if i > 0 {
				picked[i-1] = true
			}
		}
	}
	for _, ci := range changeIndices {
		if len(picked) >= maxFrames-35 {
			break
		}
		picked[ci] = true
		if ci > 0 {
			picked[ci-1] = true
		}
	}

	// 2. 剩余配额均匀铺满整场时间轴
	remain := maxFrames - len(picked)
	if remain > 0 {
		step := float64(len(all)-1) / float64(remain+1)
		for k := 1; k <= remain; k++ {
			idx := int(math.Round(float64(k) * step))
			if idx < 0 {
				idx = 0
			}
			if idx >= len(all) {
				idx = len(all) - 1
			}
			picked[idx] = true
		}
	}

	indices := make([]int, 0, len(picked))
	for idx := range picked {
		indices = append(indices, idx)
	}
	sort.Ints(indices)
	if len(indices) > maxFrames {
		// 均匀裁剪至上限
		trimmed := make([]int, 0, maxFrames)
		step := float64(len(indices)-1) / float64(maxFrames-1)
		for k := 0; k < maxFrames; k++ {
			trimmed = append(trimmed, indices[int(math.Round(float64(k)*step))])
		}
		indices = trimmed
	}

	out := make([]rawSpriteFrame, 0, len(indices))
	for _, idx := range indices {
		out = append(out, all[idx])
	}
	return out
}

// renderContactSheets 将帧列表拼成带独立顶部时间戳标签条的 JPEG 拼图（不遮挡游戏画面 HUD！）
// 按需从本地磁盘缓存解码当前帧所属雪碧图，同一时刻内存中仅保留 1 张原图，大幅降低低配容器峰值内存。
func (a *AIAutoTagService) renderContactSheets(ctx context.Context, frames []rawSpriteFrame, cols, rows int) ([]string, error) {
	if len(frames) == 0 {
		return nil, errors.New("no frames to render")
	}
	perSheet := cols * rows
	cellW := 160
	labelH := 18
	imgH := 90
	cellH := labelH + imgH
	pad := 2

	var b64Sheets []string
	var lastURL string
	var lastImg image.Image

	for start := 0; start < len(frames); start += perSheet {
		end := start + perSheet
		if end > len(frames) {
			end = len(frames)
		}
		batch := frames[start:end]
		actualRows := (len(batch) + cols - 1) / cols
		canvasW := cols*cellW + (cols+1)*pad
		canvasH := actualRows*cellH + (actualRows+1)*pad

		canvas := image.NewRGBA(image.Rect(0, 0, canvasW, canvasH))
		draw.Draw(canvas, canvas.Bounds(), &image.Uniform{color.RGBA{15, 23, 42, 255}}, image.Point{}, draw.Src)

		for i, f := range batch {
			r := i / cols
			c := i % cols
			dx := pad + c*(cellW+pad)
			dy := pad + r*(cellH+pad)

			// 顶部 18px 深色时间标签条
			headerRect := image.Rect(dx, dy, dx+cellW, dy+labelH)
			draw.Draw(canvas, headerRect, &image.Uniform{color.RGBA{17, 24, 39, 255}}, image.Point{}, draw.Src)

			label := fmt.Sprintf("#%02d %s P%d", start+i+1, formatSecHMS(f.streamTS), f.page)
			drawPixelText(canvas, dx+4, dy+4, label, color.RGBA{250, 204, 21, 255})

			if f.sheetURL != "" && f.sheetURL != lastURL {
				rawBytes, _, fErr := a.mediaCache.GetOrFetchImage(ctx, f.sheetURL)
				if fErr == nil {
					if decoded, _, dErr := image.Decode(bytes.NewReader(rawBytes)); dErr == nil {
						lastURL = f.sheetURL
						lastImg = decoded
					}
				}
			}
			if lastImg != nil {
				// 下方 160x90 原始雪碧图画面
				dstRect := image.Rect(dx, dy+labelH, dx+cellW, dy+labelH+imgH)
				copyResizedNearest(canvas, dstRect, lastImg, image.Rect(f.x0, f.y0, f.x0+f.w, f.y0+f.h))
			}
		}

		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, canvas, &jpeg.Options{Quality: 84}); err != nil {
			return nil, err
		}
		b64Sheets = append(b64Sheets, base64.StdEncoding.EncodeToString(buf.Bytes()))
	}
	return b64Sheets, nil
}

func copyResizedNearest(dst *image.RGBA, dstRect image.Rectangle, src image.Image, srcRect image.Rectangle) {
	sw := srcRect.Dx()
	sh := srcRect.Dy()
	dw := dstRect.Dx()
	dh := dstRect.Dy()
	if sw <= 0 || sh <= 0 || dw <= 0 || dh <= 0 {
		return
	}
	sb := src.Bounds()
	for y := 0; y < dh; y++ {
		sy := srcRect.Min.Y + (y*sh)/dh
		if sy < sb.Min.Y || sy >= sb.Max.Y {
			continue
		}
		for x := 0; x < dw; x++ {
			sx := srcRect.Min.X + (x*sw)/dw
			if sx < sb.Min.X || sx >= sb.Max.X {
				continue
			}
			dst.Set(dstRect.Min.X+x, dstRect.Min.Y+y, src.At(sx, sy))
		}
	}
}

// 轻量 5x7 像素点阵字体（零外部依赖，绘制高对比度时间戳水印）
var pixelFont5x7 = map[rune][7]uint8{
	'0': {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E},
	'1': {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2': {0x0E, 0x11, 0x01, 0x06, 0x08, 0x10, 0x1F},
	'3': {0x1E, 0x01, 0x01, 0x0E, 0x01, 0x01, 0x1E},
	'4': {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02},
	'5': {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E},
	'6': {0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E},
	'7': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8': {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E},
	'9': {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C},
	':': {0x00, 0x04, 0x04, 0x00, 0x04, 0x04, 0x00},
	'#': {0x0A, 0x1F, 0x0A, 0x0A, 0x1F, 0x0A, 0x00},
	'P': {0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10},
	'T': {0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'-': {0x00, 0x00, 0x00, 0x1F, 0x00, 0x00, 0x00},
	' ': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
}

func drawPixelText(img *image.RGBA, x, y int, text string, col color.RGBA) {
	cx := x
	for _, ch := range text {
		glyph, ok := pixelFont5x7[ch]
		if !ok {
			cx += 6
			continue
		}
		for row := 0; row < 7; row++ {
			bits := glyph[row]
			for colIdx := 0; colIdx < 5; colIdx++ {
				if (bits>>(4-colIdx))&1 == 1 {
					// 1x1 清晰像素 + 稍微加粗 1px 高度提升可读性
					px := cx + colIdx
					py := y + row
					if image.Pt(px, py).In(img.Bounds()) {
						img.SetRGBA(px, py, col)
					}
					if image.Pt(px, py+1).In(img.Bounds()) {
						img.SetRGBA(px, py+1, col)
					}
				}
			}
		}
		cx += 7
	}
}

func (a *AIAutoTagService) loadLocalGamesCatalog() []model.Game {
	var games []model.Game
	a.db.Preload("Parent").Order("type ASC, id ASC").Find(&games)
	return games
}

func buildAutoTagSystemPrompt(upName string, customPrompt string, localGames []model.Game) string {
	var sb strings.Builder
	header := "你是 B站游戏直播回放的专业视觉分段打标专家"
	if strings.TrimSpace(upName) != "" {
		header += fmt.Sprintf("（目标主播：%s）", strings.TrimSpace(upName))
	}
	sb.WriteString(header + `。
你的任务是观察按时间顺序排列的直播缩略图拼图（每格顶部有黄色时间戳水印，格式 #序号 HH:MM:SS P分P号，单位是场次统一基准时间轴），结合标题线索和直播间改名信号，将整场直播切分为连续、准确的游戏/环节时间段。

严格规则：
1. 必须优先结合【同场录播标题中已列出的游戏名】与画面 UI/色调/玩法特征一一对应，尽量使用标准中文游戏名。
2. 直播开头的黑屏/片头/等开播/挂机休息，标为 kind="category", game_name="待机 / 中场休息"。
3. 浏览网页、聊天读弹幕、看 B站/桌面闲聊、看游戏预告片等非实机游玩阶段，标为 kind="category", game_name="杂谈 / 读评论" 或 "看视频 / 鉴赏"。
4. 若同一游戏内游玩不同玩法模式（例如英雄联盟的 极地大乱斗 / 斗魂竞技场 / 峡谷排位 / 训练赛，或 Minecraft 的具体整合包），在 sub_tag 或具体子游戏名中标明。
5. 所属平台 platform 请从以下规范值中选择最主要的一个：Steam、Switch、PSV、Xbox、PS5、PS4、PSP、3DS、NDS、GBA、PC、手游（category 常规环节填 ""）。
6. 严禁瞎编游戏名！如果 160x90 画面确实无法辨认具体冷门游戏且标题里也没有线索，将 confidence 设为 35~55，并在 game_name 写简短画面特征（如 "未知像素肉鸽游戏"），在 evidence 中如实说明。
7. 合并同一游戏的短暂加载/菜单过场，不要切成零碎的几十秒小段；每段起止时间 start_time / end_time 单位为秒（整数），必须按时间先后递增，覆盖整场有效直播。
8. 只输出合法 JSON，不要输出任何 Markdown 代码块包裹或多余解释文字。
`)
	if cp := strings.TrimSpace(customPrompt); cp != "" {
		sb.WriteString("\n管理员补充识别规则 / 主播常用黑话：\n" + cp + "\n")
	}
	sb.WriteString("\n本地已收录的游戏与标准环节字典（命名与别名优先对齐此表）：\n")
	for _, g := range localGames {
		line := fmt.Sprintf("- [%s] %s", g.Type, g.Name)
		if g.Parent != nil {
			line += fmt.Sprintf(" (隶属 %s)", g.Parent.Name)
		}
		if g.Platforms != "" {
			line += fmt.Sprintf(" | 平台:%s", g.Platforms)
		}
		if g.QuickTags != "" {
			line += fmt.Sprintf(" | 快捷模式:%s", g.QuickTags)
		}
		if g.Aliases != "" {
			line += fmt.Sprintf(" | 别名:%s", g.Aliases)
		}
		sb.WriteString(line + "\n")
	}
	return sb.String()
}

func buildCoarseUserPrompt(
	sess *model.StreamSession,
	analysisVideos []model.Video,
	siblingTitles []string,
	titleHints []string,
	sampled []rawSpriteFrame,
	changeIndices []int,
	allFrames []rawSpriteFrame,
	minTS, maxTS float64,
) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("请分析以下直播场次并输出完整分段 JSON：\n"))
	sb.WriteString(fmt.Sprintf("- 直播日期：%s\n", sess.StreamDate))
	if len(analysisVideos) > 1 {
		sb.WriteString(fmt.Sprintf("- 当前分析源：串联 %d 段官方回放（总跨度 %s，时间轴范围 %.0fs ~ %.0fs）：\n",
			len(analysisVideos), formatSecHMS(maxTS-minTS), minTS, maxTS))
		for idx, v := range analysisVideos {
			sb.WriteString(fmt.Sprintf("  %d) %s（%s，场次轴 %s ~ %s）\n",
				idx+1, v.BVID, v.Title, formatSecHMS(v.OffsetSec), formatSecHMS(v.OffsetSec+float64(v.Duration))))
		}
	} else if len(analysisVideos) == 1 {
		video := &analysisVideos[0]
		sb.WriteString(fmt.Sprintf("- 当前分析源：%s（%s，总长 %s，时间轴范围 %.0fs ~ %.0fs）\n",
			video.BVID, video.Title, formatSecHMS(maxTS-minTS), minTS, maxTS))
	}

	if len(siblingTitles) > 0 {
		sb.WriteString("- 同场次所有关联视频源标题：\n")
		for _, t := range siblingTitles {
			sb.WriteString("  * " + t + "\n")
		}
	}

	if len(titleHints) > 0 {
		sb.WriteString(fmt.Sprintf("- ★ 强烈先验线索（从第三方录播标题提取的本场游戏清单）：%s\n", strings.Join(titleHints, "、")))
	}

	// 列出分P与直播间标题变更信号（跨多段官方回放汇总）
	var partNotes []string
	for _, v := range analysisVideos {
		for _, p := range v.Parts {
			if p.RoomTitleChange || p.RoomTitle != "" {
				flag := ""
				if p.RoomTitleChange {
					flag = " [★直播间改标题!]"
				}
				prefix := ""
				if len(analysisVideos) > 1 {
					prefix = v.BVID + " "
				}
				partNotes = append(partNotes, fmt.Sprintf("  * %sP%d (%s, 场次轴 %s): 房名=%q%s",
					prefix, p.Page, p.RecordedClock, formatSecHMS(float64(p.StartOffset)+v.OffsetSec), p.RoomTitle, flag))
			}
		}
	}
	if len(partNotes) > 0 {
		sb.WriteString("- 分P与直播间标题记录：\n")
		for _, pn := range partNotes {
			sb.WriteString(pn + "\n")
		}
	}

	// 本地视觉突变点提示
	if len(changeIndices) > 0 {
		var chList []string
		for _, ci := range changeIndices {
			if ci >= 0 && ci < len(allFrames) {
				chList = append(chList, fmt.Sprintf("%s (%.0fs)", formatSecHMS(allFrames[ci].streamTS), allFrames[ci].streamTS))
			}
		}
		sb.WriteString("- 本地感知哈希检测到的候选画面突变时刻：" + strings.Join(chList, ", ") + "\n")
	}

	// 附上每帧索引与精确秒数对照表，消除 OCR 误读秒数的可能！
	sb.WriteString("\n拼图每格精确秒数对照表（#编号 -> 场次秒数 / HH:MM:SS）：\n")
	for i, f := range sampled {
		sb.WriteString(fmt.Sprintf("#%02d=%.0fs(%s) ", i+1, f.streamTS, formatSecHMS(f.streamTS)))
		if (i+1)%6 == 0 {
			sb.WriteString("\n")
		}
	}
	sb.WriteString("\n\n请严格返回以下 JSON 结构：\n")
	sb.WriteString(`{"summary":"一句话总结本场直播玩了哪些游戏与大致节奏","segments":[{"start_time":0,"end_time":1200,"kind":"category","game_name":"杂谈 / 读评论","platform":"","sub_tag":"","note":"","confidence":90,"evidence":"开播前20分钟为浏览器界面与弹幕聊天"}]}`)
	return sb.String()
}

func coarseOutputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"summary", "segments"},
		"properties": map[string]any{
			"summary": map[string]any{"type": "string"},
			"segments": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"required":             []string{"start_time", "end_time", "kind", "game_name", "platform", "sub_tag", "note", "confidence", "evidence"},
					"properties": map[string]any{
						"start_time": map[string]any{"type": "number"},
						"end_time":   map[string]any{"type": "number"},
						"kind":       map[string]any{"type": "string", "enum": []string{"game", "category"}},
						"game_name":  map[string]any{"type": "string"},
						"platform":   map[string]any{"type": "string"},
						"sub_tag":    map[string]any{"type": "string"},
						"note":       map[string]any{"type": "string"},
						"confidence": map[string]any{"type": "integer"},
						"evidence":   map[string]any{"type": "string"},
					},
				},
			},
		},
	}
}

func refineOutputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"boundaries"},
		"properties": map[string]any{
			"boundaries": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"required":             []string{"transition_index", "refined_ts", "reason"},
					"properties": map[string]any{
						"transition_index": map[string]any{"type": "integer"},
						"refined_ts":       map[string]any{"type": "number"},
						"reason":           map[string]any{"type": "string"},
					},
				},
			},
		},
	}
}

func (a *AIAutoTagService) refineSegmentBoundaries(
	ctx context.Context,
	aiCfg AIConfig,
	systemPrompt string,
	segments []aiRawSegment,
	allFrames []rawSpriteFrame,
) ([]aiRawSegment, int64, int64, int) {
	maxTransitions := len(segments) - 1
	if maxTransitions <= 0 {
		return segments, 0, 0, 0
	}
	if maxTransitions > 6 {
		maxTransitions = 6
	}

	var refineFrames []rawSpriteFrame
	var descLines []string
	for tIdx := 0; tIdx < maxTransitions; tIdx++ {
		boundaryTS := segments[tIdx].EndTime
		// 在 [boundaryTS-130s, boundaryTS+130s] 内抽取最多 8 帧连续原始画面
		var local []rawSpriteFrame
		for _, f := range allFrames {
			if f.streamTS >= boundaryTS-130 && f.streamTS <= boundaryTS+130 {
				local = append(local, f)
			}
		}
		if len(local) == 0 {
			continue
		}
		picked := sampleUniformSubset(local, 8)
		startNum := len(refineFrames) + 1
		refineFrames = append(refineFrames, picked...)
		endNum := len(refineFrames)

		var pairs []string
		for k, pf := range picked {
			pairs = append(pairs, fmt.Sprintf("#%02d=%.0fs(%s)", startNum+k, pf.streamTS, formatSecHMS(pf.streamTS)))
		}
		descLines = append(descLines, fmt.Sprintf(
			"切换点 T%d：从「%s」切到「%s」（粗估时刻 %.0fs / %s），对应拼图 #%02d~#%02d：%s",
			tIdx, segments[tIdx].GameName, segments[tIdx+1].GameName,
			boundaryTS, formatSecHMS(boundaryTS), startNum, endNum, strings.Join(pairs, ", "),
		))
	}

	if len(refineFrames) == 0 {
		return segments, 0, 0, 0
	}

	sheets, err := a.renderContactSheets(ctx, refineFrames, 5, 5)
	if err != nil || len(sheets) == 0 {
		return segments, 0, 0, 0
	}

	userPrompt := "下面是每个游戏切换边界前后 ±2 分钟的连续高密度逐帧截图，请为每个切换点选出【新游戏/新环节正式开始的第一帧】精确秒数（refined_ts）：\n" +
		strings.Join(descLines, "\n") +
		"\n\n请只返回 JSON：{\"boundaries\":[{\"transition_index\":0,\"refined_ts\":1230,\"reason\":\"#05 开始出现新游戏主界面\"}]}"

	rawJSON, inTok, outTok, err := a.callVisionLLMJSON(ctx, aiCfg, systemPrompt, userPrompt, sheets, refineOutputSchema())
	if err != nil {
		log.Printf("⚠️ [AIAutoTag] boundary refine skipped: %v", err)
		return segments, inTok, outTok, len(sheets)
	}

	var refResp aiRefineResponse
	if err := unmarshalLooseJSON(rawJSON, &refResp); err != nil {
		return segments, inTok, outTok, len(sheets)
	}

	out := make([]aiRawSegment, len(segments))
	copy(out, segments)
	for _, b := range refResp.Boundaries {
		ti := b.TransitionIndex
		if ti < 0 || ti >= len(out)-1 {
			continue
		}
		// 仅接受落在合理窗口内（±180s 且不倒挂相邻段）的精修值
		orig := segments[ti].EndTime
		if math.Abs(b.RefinedTS-orig) <= 180 &&
			b.RefinedTS > out[ti].StartTime+20 &&
			b.RefinedTS < out[ti+1].EndTime-20 {
			out[ti].EndTime = b.RefinedTS
			out[ti+1].StartTime = b.RefinedTS
		}
	}
	return out, inTok, outTok, len(sheets)
}

func sampleUniformSubset(in []rawSpriteFrame, maxN int) []rawSpriteFrame {
	if len(in) <= maxN {
		return in
	}
	out := make([]rawSpriteFrame, 0, maxN)
	step := float64(len(in)-1) / float64(maxN-1)
	for k := 0; k < maxN; k++ {
		out = append(out, in[int(math.Round(float64(k)*step))])
	}
	return out
}

// callClaudeVisionJSON 使用官方 Anthropic Go SDK v2 流式调用视觉模型（支持 Adaptive Thinking + Structured Outputs + Prompt Caching）
func (a *AIAutoTagService) callClaudeVisionJSON(
	ctx context.Context,
	systemPrompt string,
	userPrompt string,
	jpegBase64List []string,
	jsonSchema map[string]any,
) (string, int64, int64, error) {
	client := anthropic.NewClient()
	modelID := anthropic.Model(a.activeModel())
	usingCustomBase := strings.TrimSpace(os.Getenv("ANTHROPIC_BASE_URL")) != ""

	// 1. 直连官方 Claude API 时使用 Beta Messages + Server-side Refusal Fallback + Structured Output + Adaptive Thinking
	if !usingCustomBase {
		text, inTok, outTok, err := a.streamBetaVision(ctx, &client, modelID, systemPrompt, userPrompt, jpegBase64List, jsonSchema)
		if err == nil {
			return text, inTok, outTok, nil
		}
		var apiErr *anthropic.Error
		if !errors.As(err, &apiErr) || apiErr.StatusCode != 400 {
			return "", inTok, outTok, formatAnthropicErr(err)
		}
		log.Printf("⚠️ [AIAutoTag] Beta structured request returned 400, falling back to standard streaming: %v", err)
	}

	// 2. 标准 Messages 流式调用（兼容官方 API 及自定义中转代理）
	text, inTok, outTok, err := a.streamStandardVision(ctx, &client, modelID, systemPrompt, userPrompt, jpegBase64List, jsonSchema, true)
	if err == nil {
		return text, inTok, outTok, nil
	}
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) && apiErr.StatusCode == 400 {
		// 某些代理暂不支持 output_config.format 或 adaptive thinking，自动降级为纯文本 JSON 流式调用
		log.Printf("⚠️ [AIAutoTag] Proxy returned 400 on structured/thinking config, retrying plain streaming JSON")
		text2, in2, out2, err2 := a.streamStandardVision(ctx, &client, modelID, systemPrompt, userPrompt, jpegBase64List, nil, false)
		if err2 != nil {
			return "", in2, out2, formatAnthropicErr(err2)
		}
		return text2, in2, out2, nil
	}
	return "", inTok, outTok, formatAnthropicErr(err)
}

func (a *AIAutoTagService) streamBetaVision(
	ctx context.Context,
	client *anthropic.Client,
	modelID anthropic.Model,
	systemPrompt string,
	userPrompt string,
	jpegBase64List []string,
	jsonSchema map[string]any,
) (string, int64, int64, error) {
	blocks := make([]anthropic.BetaContentBlockParamUnion, 0, len(jpegBase64List)+1)
	for _, b64 := range jpegBase64List {
		blocks = append(blocks, anthropic.NewBetaImageBlock(anthropic.BetaBase64ImageSourceParam{
			Data:      b64,
			MediaType: anthropic.BetaBase64ImageSourceMediaTypeImageJPEG,
		}))
	}
	blocks = append(blocks, anthropic.NewBetaTextBlock(userPrompt))

	adaptive := anthropic.BetaThinkingConfigAdaptiveParam{
		Display: anthropic.BetaThinkingConfigAdaptiveDisplayOmitted,
	}
	params := anthropic.BetaMessageNewParams{
		Model:     modelID,
		MaxTokens: 16000,
		Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
		Fallbacks: anthropic.BetaFallbacksParamOfDefault(),
		Thinking:  anthropic.BetaThinkingConfigParamUnion{OfAdaptive: &adaptive},
		OutputConfig: anthropic.BetaOutputConfigParam{
			Effort: anthropic.BetaOutputConfigEffortHigh,
			Format: anthropic.BetaJSONOutputFormatParam{
				Schema: jsonSchema,
			},
		},
		System: []anthropic.BetaTextBlockParam{{
			Text:         systemPrompt,
			CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
		}},
		Messages: []anthropic.BetaMessageParam{
			anthropic.NewBetaUserMessage(blocks...),
		},
	}

	stream := client.Beta.Messages.NewStreaming(ctx, params)
	msg := anthropic.BetaMessage{}
	for stream.Next() {
		if err := msg.Accumulate(stream.Current()); err != nil {
			return "", 0, 0, err
		}
	}
	if err := stream.Err(); err != nil {
		return "", 0, 0, err
	}
	if msg.StopReason == anthropic.BetaStopReasonRefusal {
		return "", msg.Usage.InputTokens, msg.Usage.OutputTokens, fmt.Errorf("模型拒绝了该视觉请求 (%s)", msg.StopDetails.Category)
	}
	var out strings.Builder
	for _, blk := range msg.Content {
		if tb, ok := blk.AsAny().(anthropic.BetaTextBlock); ok {
			out.WriteString(tb.Text)
		}
	}
	return strings.TrimSpace(out.String()), msg.Usage.InputTokens, msg.Usage.OutputTokens, nil
}

func (a *AIAutoTagService) streamStandardVision(
	ctx context.Context,
	client *anthropic.Client,
	modelID anthropic.Model,
	systemPrompt string,
	userPrompt string,
	jpegBase64List []string,
	jsonSchema map[string]any,
	withAdaptiveAndSchema bool,
) (string, int64, int64, error) {
	blocks := make([]anthropic.ContentBlockParamUnion, 0, len(jpegBase64List)+1)
	for _, b64 := range jpegBase64List {
		blocks = append(blocks, anthropic.NewImageBlockBase64("image/jpeg", b64))
	}
	blocks = append(blocks, anthropic.NewTextBlock(userPrompt))

	params := anthropic.MessageNewParams{
		Model:     modelID,
		MaxTokens: 16000,
		System: []anthropic.TextBlockParam{{
			Text:         systemPrompt,
			CacheControl: anthropic.NewCacheControlEphemeralParam(),
		}},
		Messages: []anthropic.MessageParam{
			anthropic.NewUserMessage(blocks...),
		},
	}

	if withAdaptiveAndSchema {
		adaptive := anthropic.ThinkingConfigAdaptiveParam{
			Display: anthropic.ThinkingConfigAdaptiveDisplayOmitted,
		}
		params.Thinking = anthropic.ThinkingConfigParamUnion{OfAdaptive: &adaptive}
		params.OutputConfig = anthropic.OutputConfigParam{
			Effort: anthropic.OutputConfigEffortHigh,
		}
		if jsonSchema != nil {
			params.OutputConfig.Format = anthropic.JSONOutputFormatParam{
				Schema: jsonSchema,
			}
		}
	}

	stream := client.Messages.NewStreaming(ctx, params)
	msg := anthropic.Message{}
	for stream.Next() {
		if err := msg.Accumulate(stream.Current()); err != nil {
			return "", 0, 0, err
		}
	}
	if err := stream.Err(); err != nil {
		return "", 0, 0, err
	}
	if msg.StopReason == anthropic.StopReasonRefusal {
		return "", msg.Usage.InputTokens, msg.Usage.OutputTokens, fmt.Errorf("模型拒绝了该视觉请求 (%s)", msg.StopDetails.Category)
	}
	var out strings.Builder
	for _, blk := range msg.Content {
		if tb, ok := blk.AsAny().(anthropic.TextBlock); ok {
			out.WriteString(tb.Text)
		}
	}
	return strings.TrimSpace(out.String()), msg.Usage.InputTokens, msg.Usage.OutputTokens, nil
}

func formatAnthropicErr(err error) error {
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		switch apiErr.StatusCode {
		case 401:
			return fmt.Errorf("Claude API 认证失败 (401)：请运行 ant auth login 或检查 ANTHROPIC_API_KEY / ANTHROPIC_AUTH_TOKEN")
		case 403:
			if strings.Contains(apiErr.Error(), "client_not_allowed") {
				return fmt.Errorf("当前中转代理限制仅允许 Claude Code 客户端直接调用 (403 client_not_allowed)；请配置直连 ANTHROPIC_API_KEY（或运行 ant auth login），或直接由 Claude Code 视觉助手生成并导入草稿")
			}
			return fmt.Errorf("Claude API 权限不足 (403)：%s", apiErr.Error())
		case 404:
			return fmt.Errorf("Claude 模型或接口不存在 (404)：请检查 AI_MODEL 配置")
		case 429:
			return fmt.Errorf("Claude API 触发速率限制 (429)，请稍后再试")
		default:
			return fmt.Errorf("Claude API 请求失败 (%d): %s", apiErr.StatusCode, apiErr.Error())
		}
	}
	return fmt.Errorf("调用 AI 服务网络失败: %v", err)
}

func unmarshalLooseJSON(raw string, dst any) error {
	s := strings.TrimSpace(raw)
	// 去除可能的 ```json ... ``` 围栏
	if strings.HasPrefix(s, "```") {
		if idx := strings.Index(s, "\n"); idx != -1 {
			s = s[idx+1:]
		}
		if end := strings.LastIndex(s, "```"); end != -1 {
			s = s[:end]
		}
		s = strings.TrimSpace(s)
	}
	// 提取最外层 {...}
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start >= 0 && end > start {
		s = s[start : end+1]
	}
	return json.Unmarshal([]byte(s), dst)
}

func normalizeRawSegments(in []aiRawSegment, minTS, maxTS float64) []aiRawSegment {
	var cleaned []aiRawSegment
	for _, s := range in {
		if strings.TrimSpace(s.GameName) == "" {
			continue
		}
		st := math.Max(minTS, math.Round(s.StartTime))
		et := math.Min(maxTS, math.Round(s.EndTime))
		if et <= st+10 {
			continue
		}
		conf := s.Confidence
		if conf < 0 {
			conf = 0
		}
		if conf > 100 {
			conf = 100
		}
		kind := strings.TrimSpace(strings.ToLower(s.Kind))
		if kind != "category" {
			kind = "game"
		}
		cleaned = append(cleaned, aiRawSegment{
			StartTime:  st,
			EndTime:    et,
			Kind:       kind,
			GameName:   strings.TrimSpace(s.GameName),
			Platform:   strings.TrimSpace(s.Platform),
			SubTag:     strings.TrimSpace(s.SubTag),
			Note:       strings.TrimSpace(s.Note),
			Confidence: conf,
			Evidence:   strings.TrimSpace(s.Evidence),
		})
	}
	sort.Slice(cleaned, func(i, j int) bool {
		return cleaned[i].StartTime < cleaned[j].StartTime
	})
	// 消除相邻重叠
	for i := 1; i < len(cleaned); i++ {
		if cleaned[i].StartTime < cleaned[i-1].EndTime {
			cleaned[i].StartTime = cleaned[i-1].EndTime
		}
	}
	var final []aiRawSegment
	for _, s := range cleaned {
		if s.EndTime > s.StartTime+10 {
			final = append(final, s)
		}
	}
	return final
}

type PreparedFrameInfo struct {
	Index       int     `json:"index"`
	Page        int     `json:"page"`
	LocalTS     float64 `json:"local_ts"`
	StreamTS    float64 `json:"stream_ts"`
	HMS         string  `json:"hms"`
	RoomTitle   string  `json:"room_title,omitempty"`
	TitleChange bool    `json:"title_change,omitempty"`
}

type PreparedContactSheets struct {
	SessionID      uint                `json:"session_id"`
	StreamDate     string              `json:"stream_date"`
	Title          string              `json:"title"`
	BVID           string              `json:"bvid"`
	Duration       int                 `json:"duration"`
	MinStreamTS    float64             `json:"min_stream_ts"`
	MaxStreamTS    float64             `json:"max_stream_ts"`
	TotalRawFrames int                 `json:"total_raw_frames"`
	SampledFrames  int                 `json:"sampled_frames"`
	SiblingTitles  []string            `json:"sibling_titles"`
	TitleHints     []string            `json:"title_hints"`
	ChangePoints   []string            `json:"change_points"`
	SheetPaths     []string            `json:"sheet_paths"`
	Frames         []PreparedFrameInfo `json:"frames"`
}

// PrepareContactSheets 仅执行纯 Go 的 Stage 1+2（雪碧图解码 + dHash 视觉突变检测 + 5x5 带时间戳拼图落盘），
// 支持全片粗采（rangeEnd<=0）或指定时间区间 [rangeStart, rangeEnd] 的高密度精修切片，便于外部视觉客户端或 Claude Code 协作打标。
func (a *AIAutoTagService) PrepareContactSheets(
	ctx context.Context,
	sessionID uint,
	preferredBVID string,
	rangeStart float64,
	rangeEnd float64,
	maxFrames int,
) (*PreparedContactSheets, error) {
	if a.loadShot == nil {
		return nil, errors.New("雪碧图加载器未初始化")
	}
	var sess model.StreamSession
	if err := a.db.Preload("Videos.Parts").First(&sess, sessionID).Error; err != nil {
		return nil, fmt.Errorf("直播场次 #%d 不存在", sessionID)
	}
	if len(sess.Videos) == 0 {
		return nil, errors.New("该直播场次下没有任何视频源")
	}

	analysisVideos := selectAnalysisVideos(sess.Videos, preferredBVID)
	if len(analysisVideos) == 0 {
		return nil, errors.New("该直播场次下没有任何可用视频源")
	}
	for i := range analysisVideos {
		EnrichVideoTimeline(&analysisVideos[i])
		sort.Slice(analysisVideos[i].Parts, func(aIdx, bIdx int) bool {
			return analysisVideos[i].Parts[aIdx].Page < analysisVideos[i].Parts[bIdx].Page
		})
	}
	targetVideo := analysisVideos[0]

	titleHintsSet := make(map[string]bool)
	var titleHints []string
	var siblingTitles []string
	for i := range sess.Videos {
		v := &sess.Videos[i]
		siblingTitles = append(siblingTitles, fmt.Sprintf("[%s/%s] %s", v.SourceType, v.OwnerName, v.Title))
		for _, g := range ExtractTitleGameHints(v.Title) {
			if !titleHintsSet[g] {
				titleHintsSet[g] = true
				titleHints = append(titleHints, g)
			}
		}
	}

	allFrames, err := a.extractAllRawFramesMulti(ctx, analysisVideos)
	if err != nil || len(allFrames) < 3 {
		if err != nil {
			return nil, err
		}
		return nil, errors.New("无法提取足够的雪碧图缩略帧")
	}

	minStreamTS := allFrames[0].streamTS
	maxStreamTS := allFrames[len(allFrames)-1].streamTS
	if vMin, vMax := analysisVideosBounds(analysisVideos); vMax > maxStreamTS {
		maxStreamTS = vMax
		if vMin < minStreamTS {
			minStreamTS = vMin
		}
	}

	if maxFrames <= 0 || maxFrames > 150 {
		maxFrames = 100
	}

	var sampled []rawSpriteFrame
	var changePoints []string
	subDir := fmt.Sprintf("session_%d", sessionID)
	if rangeEnd > rangeStart && rangeEnd > 0 {
		var window []rawSpriteFrame
		for _, f := range allFrames {
			if f.streamTS >= rangeStart && f.streamTS <= rangeEnd {
				window = append(window, f)
			}
		}
		if len(window) == 0 {
			return nil, fmt.Errorf("区间 [%.0f, %.0f] 内没有可用缩略帧", rangeStart, rangeEnd)
		}
		sampled = sampleUniformSubset(window, maxFrames)
		subDir = fmt.Sprintf("session_%d_win_%d_%d", sessionID, int(rangeStart), int(rangeEnd))
	} else {
		changeIndices := detectVisualChangePoints(allFrames, 18)
		for _, ci := range changeIndices {
			if ci >= 0 && ci < len(allFrames) {
				changePoints = append(changePoints, fmt.Sprintf("%s (%.0fs, P%d)", formatSecHMS(allFrames[ci].streamTS), allFrames[ci].streamTS, allFrames[ci].page))
			}
		}
		sampled = sampleCoarseFrames(allFrames, changeIndices, maxFrames)
	}

	sheetsB64, err := a.renderContactSheets(ctx, sampled, 5, 5)
	if err != nil || len(sheetsB64) == 0 {
		return nil, fmt.Errorf("生成缩略图拼图失败: %v", err)
	}

	outDir := filepath.Join(a.cfg.CacheDir, "ai_sheets", subDir)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, err
	}
	absDir, err := filepath.Abs(outDir)
	if err != nil {
		absDir = outDir
	}

	sheetPaths := make([]string, 0, len(sheetsB64))
	for i, b64 := range sheetsB64 {
		rawBytes, decErr := base64.StdEncoding.DecodeString(b64)
		if decErr != nil {
			continue
		}
		p := filepath.Join(absDir, fmt.Sprintf("sheet_%02d.jpg", i+1))
		if err := os.WriteFile(p, rawBytes, 0o644); err != nil {
			return nil, err
		}
		sheetPaths = append(sheetPaths, p)
	}

	frameInfos := make([]PreparedFrameInfo, 0, len(sampled))
	for i, f := range sampled {
		frameInfos = append(frameInfos, PreparedFrameInfo{
			Index:       i + 1,
			Page:        f.page,
			LocalTS:     float64(f.localTS),
			StreamTS:    f.streamTS,
			HMS:         formatSecHMS(f.streamTS),
			RoomTitle:   f.roomTitle,
			TitleChange: f.titleChg,
		})
	}

	return &PreparedContactSheets{
		SessionID:      sess.ID,
		StreamDate:     sess.StreamDate,
		Title:          sess.Title,
		BVID:           targetVideo.BVID,
		Duration:       targetVideo.Duration,
		MinStreamTS:    minStreamTS,
		MaxStreamTS:    maxStreamTS,
		TotalRawFrames: len(allFrames),
		SampledFrames:  len(sampled),
		SiblingTitles:  siblingTitles,
		TitleHints:     titleHints,
		ChangePoints:   changePoints,
		SheetPaths:     sheetPaths,
		Frames:         frameInfos,
	}, nil
}

type ImportDraftInput struct {
	BVID           string         `json:"bvid"`
	Model          string         `json:"model"`
	Summary        string         `json:"summary"`
	FramesAnalyzed int            `json:"frames_analyzed"`
	SheetsCount    int            `json:"sheets_count"`
	Segments       []aiRawSegment `json:"segments"`
}

// ImportAnalysisDrafts 将外部视觉分析（例如 Claude Code 直接读图）产出的结构化分段结果
// 经过 4 库匹配（本地库 -> Steam -> Bangumi 多平台 -> 自定义预览）落库为待审核 AI 草稿，供工作台预览与一键采纳。
func (a *AIAutoTagService) ImportAnalysisDrafts(ctx context.Context, sessionID uint, in ImportDraftInput) (*model.AIAnalysisJob, error) {
	var sess model.StreamSession
	if err := a.db.Preload("Videos.Parts").First(&sess, sessionID).Error; err != nil {
		return nil, fmt.Errorf("直播场次 #%d 不存在", sessionID)
	}
	if len(in.Segments) == 0 {
		return nil, errors.New("至少需要 1 个有效草稿片段")
	}

	analysisVideos := selectAnalysisVideos(sess.Videos, in.BVID)
	for i := range analysisVideos {
		EnrichVideoTimeline(&analysisVideos[i])
	}
	targetVideo := pickBestAnalysisVideo(sess.Videos, in.BVID)
	minTS, maxTS := analysisVideosBounds(analysisVideos)
	if maxTS <= 0 {
		maxTS = 86400
	}
	cleaned := normalizeRawSegments(in.Segments, minTS, maxTS)
	if len(cleaned) == 0 {
		return nil, errors.New("分段时间戳无效或区间过短（需 > 10s）")
	}

	var localGames []model.Game
	a.db.Order("parent_id ASC, id ASC").Find(&localGames)

	drafts := make([]model.AIDraftSegment, 0, len(cleaned))
	for _, seg := range cleaned {
		if isUnconfirmedPlaceholderName(seg.GameName) {
			// 未确认的未知片段严禁触发 Steam/Bangumi 模糊匹配或自动建档，保留 MatchedGameID=nil 等待人工在工作台点「指定游戏」
			drafts = append(drafts, model.AIDraftSegment{
				ID:            uuid.NewString(),
				StartTime:     seg.StartTime,
				EndTime:       seg.EndTime,
				Kind:          seg.Kind,
				GameName:      seg.GameName,
				SuggestedName: seg.GameName,
				Platform:      seg.Platform,
				SubTag:        seg.SubTag,
				Note:          seg.Note,
				Confidence:    seg.Confidence,
				Evidence:      seg.Evidence,
				MatchSource:   "unconfirmed",
				Status:        AIDraftStatusPending,
			})
			continue
		}
		d := a.matchDraftToLibraries(ctx, seg, localGames)
		// 立即确保该草稿对应的游戏实体已入库（含 Steam / Bangumi 精准封面），使 AI 草稿可直接展示在主页游戏陈列馆
		if d.MatchedGameID == nil {
			if g, gErr := a.ensureDraftGame(ctx, &d); gErr == nil && g != nil {
				gid := g.ID
				d.MatchedGameID = &gid
				d.MatchedGame = g
				localGames = append(localGames, *g)
			}
		}
		drafts = append(drafts, d)
	}

	draftsBytes, err := json.Marshal(drafts)
	if err != nil {
		return nil, err
	}

	modelName := strings.TrimSpace(in.Model)
	if modelName == "" {
		modelName = a.activeModel()
	}

	job := model.AIAnalysisJob{
		SessionID:      sessionID,
		BVID:           targetVideo.BVID,
		Status:         AIJobStatusDone,
		Stage:          fmt.Sprintf("分析完成：生成 %d 个草稿片段，待人工预览采纳", len(drafts)),
		Progress:       100,
		Model:          modelName,
		Summary:        strings.TrimSpace(in.Summary),
		DraftsJSON:     string(draftsBytes),
		FramesAnalyzed: in.FramesAnalyzed,
		SheetsCount:    in.SheetsCount,
	}
	if err := a.db.Create(&job).Error; err != nil {
		return nil, err
	}
	a.hydrateJobDrafts(&job)
	return &job, nil
}

func formatSecHMS(sec float64) string {
	s := int(math.Round(sec))
	if s < 0 {
		s = 0
	}
	h := s / 3600
	m := (s % 3600) / 60
	rem := s % 60
	return fmt.Sprintf("%02d:%02d:%02d", h, m, rem)
}
