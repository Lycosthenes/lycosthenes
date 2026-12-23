package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"
)

const (
	AIJobStatusQueued   = "queued"
	AIJobStatusCanceled = "canceled"
)

// AIQueueState 返回 AI 任务队列的实时调度状态
type AIQueueState struct {
	Paused           bool  `json:"paused"`
	MaxConcurrency   int   `json:"max_concurrency"`
	RunningCount     int   `json:"running_count"`
	QueuedCount      int64 `json:"queued_count"`
	Done24h          int64 `json:"done_24h"`
	Failed24h        int64 `json:"failed_24h"`
	UnresolvedFailed int64 `json:"unresolved_failed"`
}

// BatchEnqueueRequest 批量入队 AI 识别任务请求
type BatchEnqueueRequest struct {
	SessionIDs       []uint        `json:"session_ids,omitempty"`
	RecentUntagged   int           `json:"recent_untagged,omitempty"` // 若未指定 SessionIDs，则自动选取最新未打标场次（最大 50）
	OnlySettled      bool          `json:"only_settled"`              // 是否跳过仍在连载更新中的场次
	SkipWithAIDrafts bool          `json:"skip_with_ai_drafts"`       // 是否跳过已有 done AI 草稿的场次
	IgnoreBudget     bool          `json:"ignore_budget"`
	Trigger          string        `json:"trigger,omitempty"`
	RetryOfMap       map[uint]uint `json:"-"` // 内部使用：记录 session_id -> 被重试的旧 job_id
}

// BatchEnqueueResult 批量入队结果
type BatchEnqueueResult struct {
	Enqueued   int    `json:"enqueued"`
	Skipped    int    `json:"skipped"`
	JobIDs     []uint `json:"job_ids"`
	SkipReason string `json:"skip_reason,omitempty"`
}

// nextSessionAttempt 计算某场次下一次 AI 识别任务的尝试序号（1-based，兼容历史 attempt=0 记录）
func (a *AIAutoTagService) nextSessionAttempt(sessionID uint) int {
	if a == nil || a.db == nil || sessionID == 0 {
		return 1
	}
	var cnt int64
	a.db.Model(&model.AIAnalysisJob{}).Where("session_id = ?", sessionID).Count(&cnt)
	var maxAttempt int
	a.db.Model(&model.AIAnalysisJob{}).
		Select("COALESCE(MAX(attempt), 0)").
		Where("session_id = ?", sessionID).
		Scan(&maxAttempt)
	base := int(cnt)
	if maxAttempt > base {
		base = maxAttempt
	}
	return base + 1
}

// GetQueueState 返回当前 AI 识别队列的调度状态与近 24 小时统计
func (a *AIAutoTagService) GetQueueState() AIQueueState {
	a.mu.Lock()
	paused := a.queuePaused
	maxConc := a.maxConcurrency
	if maxConc <= 0 {
		maxConc = 1
	}
	running := len(a.runningSess)
	a.mu.Unlock()

	var queued, done24h, failed24h, unresolvedFailed int64
	since24h := time.Now().Add(-24 * time.Hour)
	a.db.Model(&model.AIAnalysisJob{}).Where("status = ?", AIJobStatusQueued).Count(&queued)
	a.db.Model(&model.AIAnalysisJob{}).Where("status = ? AND updated_at >= ?", AIJobStatusDone, since24h).Count(&done24h)
	a.db.Model(&model.AIAnalysisJob{}).Where("status = ? AND updated_at >= ?", AIJobStatusFailed, since24h).Count(&failed24h)
	a.db.Model(&model.AIAnalysisJob{}).
		Where("id IN (SELECT MAX(id) FROM ai_analysis_jobs GROUP BY session_id) AND status = ?", AIJobStatusFailed).
		Count(&unresolvedFailed)

	return AIQueueState{
		Paused:           paused,
		MaxConcurrency:   maxConc,
		RunningCount:     running,
		QueuedCount:      queued,
		Done24h:          done24h,
		Failed24h:        failed24h,
		UnresolvedFailed: unresolvedFailed,
	}
}

// SetQueuePaused 暂停或恢复 AI 队列消费（暂停时已在跑的任务不受影响，排队中任务停止继续出队）
func (a *AIAutoTagService) SetQueuePaused(paused bool) AIQueueState {
	a.mu.Lock()
	a.queuePaused = paused
	a.mu.Unlock()

	if !paused {
		a.dispatchQueue()
	}
	return a.GetQueueState()
}

// EnqueueBatch 将指定场次或最新未打标场次批量加入 AI 识别队列（默认串行/低并发有序消费，受三维度预算护栏约束）
func (a *AIAutoTagService) EnqueueBatch(req BatchEnqueueRequest) (*BatchEnqueueResult, error) {
	if a.loadShot == nil {
		return nil, errors.New("雪碧图加载器未初始化")
	}
	aiCfg := a.LoadAIConfig()
	if aiCfg.Provider == AIProviderDisabled || !aiCfg.IsConfigured() {
		return nil, errors.New("AI 识别引擎尚未配置，请先在「概览与配置 → AI 引擎与预算」中配置并启用")
	}

	trigger := strings.TrimSpace(req.Trigger)
	if trigger == "" {
		trigger = "batch"
	}

	var targetSessions []model.StreamSession
	if len(req.SessionIDs) > 0 {
		ids := req.SessionIDs
		if len(ids) > 50 {
			ids = ids[:50]
		}
		a.db.Preload("Videos.Parts").Where("id IN ?", ids).Order("stream_date DESC, id DESC").Find(&targetSessions)
	} else {
		want := req.RecentUntagged
		if want <= 0 {
			want = 10
		}
		if want > 50 {
			want = 50
		}

		// 查找有视频且无人工有效切片的近期场次
		var taggedSIDs []uint
		a.db.Model(&model.Segment{}).
			Where("score > ? AND shadow_hidden = ?", HideScoreThreshold, false).
			Distinct("session_id").
			Pluck("session_id", &taggedSIDs)
		taggedSet := make(map[uint]bool, len(taggedSIDs))
		for _, id := range taggedSIDs {
			taggedSet[id] = true
		}

		var doneJobSIDs []uint
		if req.SkipWithAIDrafts {
			a.db.Model(&model.AIAnalysisJob{}).
				Where("status = ?", AIJobStatusDone).
				Distinct("session_id").
				Pluck("session_id", &doneJobSIDs)
			for _, id := range doneJobSIDs {
				taggedSet[id] = true
			}
		}

		var candidates []model.StreamSession
		a.db.Preload("Videos.Parts").Order("stream_date DESC, id DESC").Limit(400).Find(&candidates)
		for _, ss := range candidates {
			if len(targetSessions) >= want {
				break
			}
			if len(ss.Videos) == 0 || taggedSet[ss.ID] {
				continue
			}
			if req.OnlySettled {
				updating := false
				for _, v := range ss.Videos {
					if v.SyncStatus == model.VideoSyncUpdating {
						updating = true
						break
					}
				}
				if updating {
					continue
				}
			}
			targetSessions = append(targetSessions, ss)
		}
	}

	// 过滤掉当前已在运行或已在排队中的场次
	var activeSIDs []uint
	a.db.Model(&model.AIAnalysisJob{}).
		Where("status IN ?", []string{AIJobStatusRunning, AIJobStatusQueued}).
		Distinct("session_id").
		Pluck("session_id", &activeSIDs)
	activeSet := make(map[uint]bool, len(activeSIDs))
	for _, id := range activeSIDs {
		activeSet[id] = true
	}

	res := &BatchEnqueueResult{JobIDs: make([]uint, 0)}
	for _, ss := range targetSessions {
		if len(ss.Videos) == 0 || activeSet[ss.ID] {
			res.Skipped++
			continue
		}
		chosen := pickBestAnalysisVideo(ss.Videos, "")
		var retryOf uint
		if req.RetryOfMap != nil {
			retryOf = req.RetryOfMap[ss.ID]
		}
		attempt := a.nextSessionAttempt(ss.ID)
		stageText := "已加入识别队列，等待调度执行..."
		if retryOf > 0 {
			stageText = fmt.Sprintf("第 %d 次尝试（重试自 #%d），等待调度执行...", attempt, retryOf)
		}
		job := model.AIAnalysisJob{
			SessionID:    ss.ID,
			BVID:         chosen.BVID,
			Provider:     aiCfg.Provider,
			Status:       AIJobStatusQueued,
			Stage:        stageText,
			Progress:     0,
			Model:        aiCfg.Model,
			Trigger:      trigger,
			RetryOfJobID: retryOf,
			Attempt:      attempt,
			IgnoreBudget: req.IgnoreBudget,
		}
		if err := a.db.Create(&job).Error; err != nil {
			res.Skipped++
			continue
		}
		activeSet[ss.ID] = true
		res.Enqueued++
		res.JobIDs = append(res.JobIDs, job.ID)
	}

	if res.Enqueued == 0 && len(targetSessions) == 0 {
		res.SkipReason = "没有符合条件的未打标场次可入队"
	}

	if res.Enqueued > 0 {
		a.dispatchQueue()
	}
	return res, nil
}

// CancelJob 取消单个排队中或运行中的 AI 任务
func (a *AIAutoTagService) CancelJob(jobID uint) (*model.AIAnalysisJob, error) {
	var job model.AIAnalysisJob
	if err := a.db.First(&job, jobID).Error; err != nil {
		return nil, fmt.Errorf("任务 #%d 不存在", jobID)
	}

	now := time.Now()
	switch job.Status {
	case AIJobStatusQueued:
		if err := a.db.Model(&model.AIAnalysisJob{}).Where("id = ? AND status = ?", job.ID, AIJobStatusQueued).Updates(map[string]any{
			"status":      AIJobStatusCanceled,
			"stage":       "已由管理员从队列取消",
			"error_kind":  "canceled",
			"error_msg":   "管理员手动取消排队任务",
			"finished_at": &now,
		}).Error; err != nil {
			return nil, err
		}
		_ = a.db.First(&job, jobID).Error
		return &job, nil

	case AIJobStatusRunning:
		a.mu.Lock()
		cancelFn := a.cancelFuncs[job.ID]
		a.mu.Unlock()
		if cancelFn != nil {
			cancelFn()
		}
		_ = a.db.Model(&model.AIAnalysisJob{}).Where("id = ?", job.ID).Updates(map[string]any{
			"status":      AIJobStatusCanceled,
			"stage":       "已由管理员中止",
			"error_kind":  "canceled",
			"error_msg":   "管理员手动中止运行中的任务",
			"finished_at": &now,
		}).Error
		_ = a.db.First(&job, jobID).Error
		return &job, nil

	default:
		return nil, fmt.Errorf("任务 #%d 当前状态为 %s，无法取消", jobID, job.Status)
	}
}

// RetryJob 重新将失败或已取消的 AI 任务入队执行（保留原执行账单并记录 retry_of_job_id 与递进 attempt）
func (a *AIAutoTagService) RetryJob(jobID uint, ignoreBudget bool) (*model.AIAnalysisJob, error) {
	var old model.AIAnalysisJob
	if err := a.db.First(&old, jobID).Error; err != nil {
		return nil, fmt.Errorf("任务 #%d 不存在", jobID)
	}
	if old.Status != AIJobStatusFailed && old.Status != AIJobStatusCanceled {
		return nil, fmt.Errorf("仅支持重试失败或已取消的任务（当前为 %s）", old.Status)
	}

	res, err := a.EnqueueBatch(BatchEnqueueRequest{
		SessionIDs:   []uint{old.SessionID},
		IgnoreBudget: ignoreBudget,
		Trigger:      "retry",
		RetryOfMap:   map[uint]uint{old.SessionID: old.ID},
	})
	if err != nil {
		return nil, err
	}
	if len(res.JobIDs) == 0 {
		return nil, fmt.Errorf("场次 #%d 已在运行或排队中，无需重复提交", old.SessionID)
	}
	var created model.AIAnalysisJob
	_ = a.db.First(&created, res.JobIDs[0]).Error
	return &created, nil
}

// RetryFailedJobs 一键将“最新尝试仍为失败”的场次重新入队，并精准关联 retry_of_job_id
func (a *AIAutoTagService) RetryFailedJobs(limit int, ignoreBudget bool) (*BatchEnqueueResult, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	var latestFailed []model.AIAnalysisJob
	a.db.Where("id IN (SELECT MAX(id) FROM ai_analysis_jobs GROUP BY session_id) AND status = ?", AIJobStatusFailed).
		Order("id DESC").
		Limit(limit).
		Find(&latestFailed)

	if len(latestFailed) == 0 {
		return &BatchEnqueueResult{JobIDs: []uint{}, SkipReason: "当前没有待处理的失败任务"}, nil
	}

	sids := make([]uint, 0, len(latestFailed))
	retryOfMap := make(map[uint]uint, len(latestFailed))
	for _, j := range latestFailed {
		sids = append(sids, j.SessionID)
		retryOfMap[j.SessionID] = j.ID
	}
	return a.EnqueueBatch(BatchEnqueueRequest{
		SessionIDs:   sids,
		IgnoreBudget: ignoreBudget,
		Trigger:      "retry",
		RetryOfMap:   retryOfMap,
	})
}

// ClearQueuedJobs 清空所有尚未开始执行的排队任务
func (a *AIAutoTagService) ClearQueuedJobs() (int64, error) {
	now := time.Now()
	tx := a.db.Model(&model.AIAnalysisJob{}).
		Where("status = ?", AIJobStatusQueued).
		Updates(map[string]any{
			"status":      AIJobStatusCanceled,
			"stage":       "已由管理员批量清空队列",
			"error_kind":  "canceled",
			"error_msg":   "管理员清空待执行队列",
			"finished_at": &now,
		})
	return tx.RowsAffected, tx.Error
}

// ResumePendingQueue 在服务启动完成后唤醒数据库中尚未消费的 queued 任务（确保重启后不断链）
func (a *AIAutoTagService) ResumePendingQueue() {
	if a == nil || a.db == nil || a.loadShot == nil {
		return
	}
	var queued int64
	a.db.Model(&model.AIAnalysisJob{}).Where("status = ?", AIJobStatusQueued).Count(&queued)
	if queued > 0 {
		log.Printf("▶️  [AIQueue] 检测到重启前遗留 %d 条排队任务，自动恢复队列消费", queued)
		go a.dispatchQueue()
	}
}

// dispatchQueue 在并发额度与预算允许范围内，从数据库取出队首 queued 任务启动执行
func (a *AIAutoTagService) dispatchQueue() {
	if a == nil || a.db == nil || a.loadShot == nil {
		return
	}

	for {
		a.mu.Lock()
		if a.queuePaused {
			a.mu.Unlock()
			return
		}
		maxConc := a.maxConcurrency
		if maxConc <= 0 {
			maxConc = 1
		}
		if len(a.runningSess) >= maxConc {
			a.mu.Unlock()
			return
		}

		var next model.AIAnalysisJob
		if err := a.db.Where("status = ?", AIJobStatusQueued).Order("id ASC").First(&next).Error; err != nil {
			a.mu.Unlock()
			return
		}

		// 检查场次是否已在跑
		if _, busy := a.runningSess[next.SessionID]; busy {
			now := time.Now()
			_ = a.db.Model(&model.AIAnalysisJob{}).Where("id = ?", next.ID).Updates(map[string]any{
				"status":      AIJobStatusCanceled,
				"stage":       "场次已有运行中任务，跳过重复排队",
				"error_kind":  "canceled",
				"finished_at": &now,
			}).Error
			a.mu.Unlock()
			continue
		}

		// 出队前校验预算与熔断器（若触发熔断/预算上限则暂留队列并自动暂停，避免一口气把整条队列全打成失败）
		isAuto := next.Trigger == "auto"
		if err := a.CheckQuotaBeforeRun(isAuto, next.IgnoreBudget); err != nil {
			a.queuePaused = true
			_ = a.db.Model(&model.AIAnalysisJob{}).Where("id = ?", next.ID).Updates(map[string]any{
				"stage": "队列已暂停（触发预算上限或熔断）：" + err.Error(),
			}).Error
			log.Printf("⏸️ [AIQueue] paused before job #%d (session #%d): %v", next.ID, next.SessionID, err)
			a.mu.Unlock()
			return
		}

		var sess model.StreamSession
		if err := a.db.Preload("Videos.Parts").First(&sess, next.SessionID).Error; err != nil || len(sess.Videos) == 0 {
			now := time.Now()
			_ = a.db.Model(&model.AIAnalysisJob{}).Where("id = ?", next.ID).Updates(map[string]any{
				"status":      AIJobStatusFailed,
				"stage":       "场次不存在或缺少视频源",
				"error_msg":   "场次不存在或该场次下无可用视频源",
				"finished_at": &now,
			}).Error
			a.mu.Unlock()
			continue
		}

		aiCfg := a.LoadAIConfig()
		chosenVideo := pickBestAnalysisVideo(sess.Videos, next.BVID)
		now := time.Now()
		_ = a.db.Model(&model.AIAnalysisJob{}).Where("id = ?", next.ID).Updates(map[string]any{
			"status":     AIJobStatusRunning,
			"provider":   aiCfg.Provider,
			"model":      aiCfg.Model,
			"bvid":       chosenVideo.BVID,
			"stage":      "正在拉取全分P雪碧图与标题先验线索...",
			"progress":   8,
			"started_at": &now,
		}).Error

		a.runningSess[next.SessionID] = next.ID
		a.mu.Unlock()

		opts := AnalysisOptions{
			IgnoreBudget: next.IgnoreBudget,
			IsAuto:       isAuto,
		}
		go a.runAnalysisJob(next.ID, sess, chosenVideo, aiCfg, opts)
	}
}

func (a *AIAutoTagService) isJobCanceled(jobID uint, ctx context.Context) bool {
	if ctx != nil && errors.Is(ctx.Err(), context.Canceled) {
		return true
	}
	var st string
	if err := a.db.Model(&model.AIAnalysisJob{}).Select("status").Where("id = ?", jobID).Scan(&st).Error; err == nil {
		return st == AIJobStatusCanceled
	}
	return false
}
