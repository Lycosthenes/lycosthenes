package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	AIJobStatusQueued   = "queued"
	AIJobStatusCanceled = "canceled"
	AIErrorDuplicate    = "duplicate"
	AIErrorDeferred     = "auto_deferred"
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
	SessionIDs       []uint `json:"session_ids,omitempty"`
	RecentUntagged   int    `json:"recent_untagged,omitempty"` // 若未指定 SessionIDs，则自动选取最新未打标场次（最大 50）
	OnlySettled      bool   `json:"only_settled"`              // 是否跳过仍在连载更新中的场次
	SkipWithAIDrafts bool   `json:"skip_with_ai_drafts"`       // 是否跳过已有 done AI 草稿的场次
	IgnoreBudget     bool   `json:"ignore_budget"`
	Trigger          string `json:"trigger,omitempty"`
	retryBVIDs       map[uint]string
	RetryOfMap       map[uint]uint `json:"-"` // 内部使用：记录 session_id -> 被重试的旧 job_id
}

// BatchEnqueueResult 批量入队结果
type BatchEnqueueResult struct {
	Enqueued   int    `json:"enqueued"`
	Skipped    int    `json:"skipped"`
	JobIDs     []uint `json:"job_ids"`
	SkipReason string `json:"skip_reason,omitempty"`
}

const queuePauseKey = "ai_queue_paused"

// 合并的重复项和因录像变化而暂缓的自动任务只保留审计记录，不遮挡上一次结果。
const attemptFilter = "COALESCE(error_kind, '') NOT IN ('" + AIErrorDuplicate + "', '" + AIErrorDeferred + "')"
const latestAttemptIDs = "SELECT MAX(id) FROM ai_analysis_jobs WHERE " + attemptFilter + " GROUP BY session_id"

// LatestAIAttempts 按场次筛选最新的有效尝试，保留被合并记录供查询历史。
func LatestAIAttempts(db *gorm.DB) *gorm.DB {
	return db.Where("id IN (" + latestAttemptIDs + ")")
}

// 跨进程取消后，旧执行者在下次心跳时才会收到取消。保留其并发名额直到退出或租约过期。
const aiWorkerCondition = "(status = 'running' OR (status = 'canceled' AND lease_until > ?))"

func occupiedAIWorkers(db *gorm.DB) *gorm.DB {
	return db.Model(&model.AIAnalysisJob{}).Where(aiWorkerCondition, time.Now().UTC())
}

var ErrAISessionBusy = errors.New("场次仍有排队或执行中的 AI 任务，请等待任务结束或取消后再操作")

// PostgreSQL 在入队及清理时按相同顺序锁住相关场次。SQLite 的写事务由数据库串行化。
func lockAISessions(tx *gorm.DB, ids []uint) error {
	if tx.Dialector.Name() != "postgres" {
		return nil
	}
	var sessions []model.StreamSession
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").Where("id IN ?", ids).Order("id").Find(&sessions).Error; err != nil {
		return err
	}
	if len(sessions) != len(ids) {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// RequireIdleAISessions 必须在合并场次或清理任务的同一事务内调用。
func RequireIdleAISessions(tx *gorm.DB, ids ...uint) error {
	if err := lockAISessions(tx, ids); err != nil {
		return err
	}
	var busy int64
	if err := tx.Model(&model.AIAnalysisJob{}).Where("session_id IN ?", ids).
		Where("(status = 'queued' OR "+aiWorkerCondition+")", time.Now().UTC()).Count(&busy).Error; err != nil {
		return err
	}
	if busy > 0 {
		return ErrAISessionBusy
	}
	return nil
}

func (a *AIAutoTagService) activeJob(sessionID uint) (*model.AIAnalysisJob, error) {
	var job model.AIAnalysisJob
	err := a.db.Where("session_id = ? AND status IN ?", sessionID, []string{AIJobStatusQueued, AIJobStatusRunning}).First(&job).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a.hydrateJobDrafts(&job)
	return &job, nil
}

// enqueueAnalysis 是手动、自动、批量和重试唯一的任务创建入口。
// 同一进程用互斥锁协调停机，跨进程由数据库部分唯一索引裁决。
func (a *AIAutoTagService) enqueueAnalysis(sess model.StreamSession, preferred, trigger string, ignore bool, retryOf uint, cfg AIConfig) (*model.AIAnalysisJob, bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopping.Load() {
		return nil, false, ErrServiceStopping
	}
	if job, err := a.activeJob(sess.ID); err != nil || job != nil {
		return job, false, err
	}
	if len(sess.Videos) == 0 {
		return nil, false, errors.New("缺少视频源")
	}
	var history struct{ Total, Last int }
	if err := a.db.Model(&model.AIAnalysisJob{}).Select("COUNT(*) AS total, COALESCE(MAX(attempt),0) AS last").Where("session_id = ?", sess.ID).Scan(&history).Error; err != nil {
		return nil, false, err
	}
	job := model.AIAnalysisJob{
		SessionID: sess.ID, BVID: pickBestAnalysisVideo(sess.Videos, preferred).BVID,
		Provider: cfg.Provider, Model: cfg.Model, Status: AIJobStatusQueued, Stage: "已加入识别队列，等待调度执行...",
		Trigger: trigger, RetryOfJobID: retryOf, Attempt: max(history.Total, history.Last) + 1, IgnoreBudget: ignore,
	}
	if retryOf > 0 {
		job.Stage = fmt.Sprintf("第 %d 次尝试（重试自 #%d），等待调度执行...", job.Attempt, retryOf)
	}
	if a.stopping.Load() {
		return nil, false, ErrServiceStopping
	}
	created := false
	err := a.db.Transaction(func(tx *gorm.DB) error {
		if err := lockAISessions(tx, []uint{sess.ID}); err != nil {
			return err
		}
		res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&job)
		created = res.RowsAffected == 1
		return res.Error
	})
	if err != nil {
		return nil, false, err
	}
	if !created {
		existing, err := a.activeJob(sess.ID)
		if err == nil && existing == nil {
			err = errors.New("任务状态已变更，请刷新任务列表")
		}
		return existing, false, err
	}
	a.changes.Publish(AIStatusChanged)
	return &job, true, nil
}

func (a *AIAutoTagService) runningCount() int {
	a.mu.Lock()
	local := len(a.runningSess)
	a.mu.Unlock()
	var running int64
	occupiedAIWorkers(a.db).Count(&running)
	return max(local, int(running))
}

func (a *AIAutoTagService) isQueuePaused() bool {
	var row model.AppSetting
	err := a.db.Where("key = ?", queuePauseKey).Find(&row).Error
	if err != nil {
		log.Printf("[AIQueue] 查询暂停状态失败: %v", err)
		return true
	}
	return row.Value == "true"
}

func (a *AIAutoTagService) saveQueuePause(paused bool) error {
	return a.db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "key"}}, DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"})}).
		Create(&model.AppSetting{Key: queuePauseKey, Value: fmt.Sprint(paused)}).Error
}

// GetQueueState 返回当前 AI 识别队列的调度状态与近 24 小时统计
func (a *AIAutoTagService) GetQueueState() AIQueueState {
	a.mu.Lock()
	paused := a.stopping.Load()
	maxConc := a.maxConcurrency
	if maxConc <= 0 {
		maxConc = 1
	}
	a.mu.Unlock()
	paused = paused || a.isQueuePaused()
	running := a.runningCount()

	var queued, done24h, failed24h, unresolvedFailed int64
	since24h := time.Now().Add(-24 * time.Hour)
	a.db.Model(&model.AIAnalysisJob{}).Where("status = ?", AIJobStatusQueued).Count(&queued)
	a.db.Model(&model.AIAnalysisJob{}).Where("status = ? AND updated_at >= ?", AIJobStatusDone, since24h).Count(&done24h)
	a.db.Model(&model.AIAnalysisJob{}).Where("status = ? AND updated_at >= ?", AIJobStatusFailed, since24h).Count(&failed24h)
	a.db.Model(&model.AIAnalysisJob{}).
		Scopes(LatestAIAttempts).Where("status = ?", AIJobStatusFailed).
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
func (a *AIAutoTagService) SetQueuePaused(paused bool) (AIQueueState, error) {
	a.mu.Lock()
	err := a.saveQueuePause(paused)
	a.mu.Unlock()
	if err != nil {
		return AIQueueState{}, fmt.Errorf("保存暂停状态失败: %w", err)
	}

	if !paused {
		a.dispatchQueue()
	}
	return a.GetQueueState(), nil
}

// EnqueueBatch 将指定场次或最新未打标场次批量加入 AI 识别队列（默认串行/低并发有序消费，受三维度预算护栏约束）
func (a *AIAutoTagService) EnqueueBatch(req BatchEnqueueRequest) (*BatchEnqueueResult, error) {
	if a.loadShot == nil {
		return nil, errors.New("雪碧图加载器未初始化")
	}
	aiCfg, err := a.readAIConfig()
	if err != nil {
		return nil, err
	}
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
		if err := a.db.Preload("Videos.Parts").Where("id IN ?", ids).Order("stream_date DESC, id DESC").Find(&targetSessions).Error; err != nil {
			return nil, err
		}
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
		if err := a.db.Model(&model.Segment{}).
			Where("score > ? AND shadow_hidden = ?", HideScoreThreshold, false).
			Distinct("session_id").
			Pluck("session_id", &taggedSIDs).Error; err != nil {
			return nil, err
		}
		taggedSet := make(map[uint]bool, len(taggedSIDs))
		for _, id := range taggedSIDs {
			taggedSet[id] = true
		}

		var doneJobSIDs []uint
		if req.SkipWithAIDrafts {
			if err := a.db.Model(&model.AIAnalysisJob{}).
				Where("status = ?", AIJobStatusDone).
				Distinct("session_id").
				Pluck("session_id", &doneJobSIDs).Error; err != nil {
				return nil, err
			}
			for _, id := range doneJobSIDs {
				taggedSet[id] = true
			}
		}

		var candidates []model.StreamSession
		if err := a.db.Preload("Videos.Parts").Order("stream_date DESC, id DESC").Limit(400).Find(&candidates).Error; err != nil {
			return nil, err
		}
		for _, ss := range candidates {
			if len(targetSessions) >= want {
				break
			}
			if len(ss.Videos) == 0 || taggedSet[ss.ID] {
				continue
			}
			if req.OnlySettled && !sourcesSettled(&ss) {
				continue
			}
			targetSessions = append(targetSessions, ss)
		}
	}

	res := &BatchEnqueueResult{JobIDs: make([]uint, 0)}
	for _, ss := range targetSessions {
		if len(ss.Videos) == 0 || (req.OnlySettled && !sourcesSettled(&ss)) {
			res.Skipped++
			continue
		}
		job, created, err := a.enqueueAnalysis(ss, req.retryBVIDs[ss.ID], trigger, req.IgnoreBudget, req.RetryOfMap[ss.ID], aiCfg)
		if err != nil {
			return res, err
		}
		if !created {
			res.Skipped++
			continue
		}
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

	// 排队任务可能在查询后开始运行，此时按运行中任务重试一次。
	for {
		var stage, reason string
		switch job.Status {
		case AIJobStatusQueued:
			stage, reason = "已由管理员从队列取消", "管理员手动取消排队任务"
		case AIJobStatusRunning:
			stage, reason = "已由管理员中止", "管理员手动中止运行中的任务"
		default:
			return nil, fmt.Errorf("任务 #%d 当前状态为 %s，无法取消", jobID, job.Status)
		}

		tx := a.db.Model(&model.AIAnalysisJob{}).Where("id = ? AND status = ?", job.ID, job.Status).Updates(map[string]any{
			"status": AIJobStatusCanceled, "stage": stage, "error_kind": "canceled",
			"error_msg": reason, "finished_at": time.Now(),
		})
		if tx.Error != nil {
			return nil, tx.Error
		}
		if tx.RowsAffected == 1 && job.Status == AIJobStatusRunning {
			a.mu.Lock()
			cancelFn := a.cancelFuncs[job.ID]
			a.mu.Unlock()
			if cancelFn != nil {
				cancelFn()
			}
		}
		if tx.RowsAffected == 1 {
			a.changes.Publish(AIStatusChanged)
		}
		prev := job.Status
		if err := a.db.First(&job, jobID).Error; err != nil {
			return nil, err
		}
		if tx.RowsAffected == 1 {
			return &job, nil
		}
		if prev != AIJobStatusQueued || job.Status != AIJobStatusRunning {
			return nil, fmt.Errorf("任务 #%d 当前状态为 %s，无法取消", jobID, job.Status)
		}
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

	job, _, err := a.submitAnalysis(old.SessionID, old.BVID, "retry", ignoreBudget, old.ID)
	return job, err
}

// RetryFailedJobs 一键将“最新尝试仍为失败”的场次重新入队，并精准关联 retry_of_job_id
func (a *AIAutoTagService) RetryFailedJobs(limit int, ignoreBudget bool) (*BatchEnqueueResult, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	var latestFailed []model.AIAnalysisJob
	if err := a.db.Scopes(LatestAIAttempts).Where("status = ?", AIJobStatusFailed).
		Order("id DESC").
		Limit(limit).
		Find(&latestFailed).Error; err != nil {
		return nil, err
	}

	if len(latestFailed) == 0 {
		return &BatchEnqueueResult{JobIDs: []uint{}, SkipReason: "当前没有待处理的失败任务"}, nil
	}

	sids := make([]uint, 0, len(latestFailed))
	retryOfMap := make(map[uint]uint, len(latestFailed))
	retryBVIDs := make(map[uint]string, len(latestFailed))
	for _, j := range latestFailed {
		sids = append(sids, j.SessionID)
		retryOfMap[j.SessionID] = j.ID
		retryBVIDs[j.SessionID] = j.BVID
	}
	return a.EnqueueBatch(BatchEnqueueRequest{
		SessionIDs:   sids,
		IgnoreBudget: ignoreBudget,
		Trigger:      "retry",
		RetryOfMap:   retryOfMap,
		retryBVIDs:   retryBVIDs,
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
	if tx.Error == nil && tx.RowsAffected > 0 {
		a.changes.Publish(AIStatusChanged)
	}
	return tx.RowsAffected, tx.Error
}

// dispatchQueue 在并发额度与预算允许范围内，从数据库取出队首 queued 任务启动执行
func (a *AIAutoTagService) dispatchQueue() {
	if a == nil || a.db == nil || a.loadShot == nil {
		return
	}

	for a.dispatchNext() {
	}
}

// dispatchNext 在锁内处理一个队首任务。成功出队或被并发取消后继续检查下一条。
func (a *AIAutoTagService) dispatchNext() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	maxConc := a.maxConcurrency
	if maxConc <= 0 {
		maxConc = 1
	}
	if a.stopping.Load() || len(a.runningSess) >= maxConc || a.isQueuePaused() {
		return false
	}

	var next model.AIAnalysisJob
	if err := a.db.Where("status = ?", AIJobStatusQueued).Order("id ASC").First(&next).Error; err != nil {
		return false
	}

	// 取出队首之后仍可能发生单条取消或清空队列。
	queued := a.db.Model(&model.AIAnalysisJob{}).Where("id = ? AND status = ?", next.ID, AIJobStatusQueued)
	if oldID, busy := a.runningSess[next.SessionID]; busy {
		// 已取消的执行者尚未退出，保留新重试。
		if a.cancelFuncs[oldID] != nil {
			return false
		}
		result := queued.Updates(map[string]any{
			"status":      AIJobStatusCanceled,
			"stage":       "场次已有运行中任务，跳过重复排队",
			"error_kind":  "canceled",
			"finished_at": time.Now(),
		})
		if result.Error == nil && result.RowsAffected > 0 {
			a.changes.Publish(AIStatusChanged)
		}
		return result.Error == nil
	}

	var running int64
	if err := occupiedAIWorkers(a.db).Count(&running).Error; err != nil || running >= int64(maxConc) {
		return false
	}

	// 触发预算上限或熔断时暂停消费，保留剩余任务。
	isAuto := next.Trigger == "auto"
	aiCfg, err := a.readAIConfig()
	if err != nil {
		log.Printf("[AIQueue] 读取识别配置失败: %v", err)
		return false
	}
	if err := a.checkQuota(aiCfg, isAuto, next.IgnoreBudget); err != nil {
		tx := queued.Update("stage", "队列已暂停（触发预算上限或熔断）："+err.Error())
		if tx.Error != nil {
			return false
		}
		if tx.RowsAffected == 0 {
			return true
		}
		if err := a.saveQueuePause(true); err != nil {
			log.Printf("[AIQueue] 保存暂停状态失败: %v", err)
		}
		log.Printf("⏸️ [AIQueue] paused before job #%d (session #%d): %v", next.ID, next.SessionID, err)
		return false
	}

	var sess model.StreamSession
	err = a.db.Preload("Videos.Parts").First(&sess, next.SessionID).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		log.Printf("[AIQueue] 读取场次失败: %v", err)
		return false
	}
	if len(sess.Videos) == 0 {
		result := queued.Updates(map[string]any{
			"status":      AIJobStatusFailed,
			"stage":       "场次不存在或缺少视频源",
			"error_msg":   "场次不存在或该场次下无可用视频源",
			"finished_at": time.Now(),
		})
		if result.Error == nil && result.RowsAffected > 0 {
			a.changes.Publish(AIStatusChanged)
		}
		return result.Error == nil
	}

	if isAuto {
		// 排队期间可能出现补传或人工打标，出队时复核。
		ready, err := canStartAutoAnalysis(a.db, &sess)
		if err != nil {
			log.Printf("[AIQueue] 复核自动任务失败: %v", err)
			return false
		}
		if !ready || !aiCfg.AutoTagEnabled || next.Provider != aiCfg.Provider {
			result := queued.Updates(deferredAnalysis())
			if result.Error == nil && result.RowsAffected > 0 {
				a.changes.Publish(AIStatusChanged)
			}
			return result.Error == nil
		}
		next.BVID = "" // 补传后最完整的源可能已经变化。
	}
	chosenVideo := pickBestAnalysisVideo(sess.Videos, next.BVID)
	now := time.Now().UTC()
	// 在同一次条件更新内复核全局并发和暂停状态，多个服务实例同时唤醒时也只能领走一次。
	if a.stopping.Load() {
		return false
	}
	tx := queued.Where("(SELECT COUNT(*) FROM ai_analysis_jobs WHERE "+aiWorkerCondition+") < ?", now, maxConc).
		Where("NOT EXISTS (SELECT 1 FROM app_settings WHERE key = ? AND value = ?)", queuePauseKey, "true").
		Updates(map[string]any{
			"worker_id": a.workerID, "heartbeat_at": now, "lease_until": now.Add(taskLease),
			"status":     AIJobStatusRunning,
			"provider":   aiCfg.Provider,
			"model":      aiCfg.Model,
			"bvid":       chosenVideo.BVID,
			"stage":      "正在拉取全分P雪碧图与标题先验线索...",
			"progress":   8,
			"started_at": now,
		})
	if tx.Error != nil {
		log.Printf("[AIQueue] 启动任务 #%d 失败: %v", next.ID, tx.Error)
		return false
	}
	if tx.RowsAffected == 1 {
		a.startAnalysisLocked(next.ID, sess, chosenVideo, aiCfg, AnalysisOptions{
			IgnoreBudget: next.IgnoreBudget,
			IsAuto:       isAuto,
		})
		a.changes.Publish(AIStatusChanged)
	}
	return true
}

// StartScheduler 仅在 HTTP 服务完成初始化后启动。定时巡检确保异常退出或跨进程入队不会丢失唤醒。
func (a *AIAutoTagService) StartScheduler(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(heartbeatInterval)
		defer tick.Stop()
		for ctx.Err() == nil {
			if err := recoverExpiredTasks(a.db.WithContext(ctx), time.Now(), a.changes); err != nil {
				if ctx.Err() == nil {
					log.Printf("[Tasks] 恢复中断任务失败: %v", err)
				}
			} else if ctx.Err() == nil {
				a.dispatchQueue()
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	return done
}

// StopDispatch 立即停止接收和调度。锁内可能仍有数据库请求，等待也必须计入停机时限。
func (a *AIAutoTagService) StopDispatch() <-chan struct{} {
	a.stopping.Store(true)
	done := make(chan struct{})
	go func() {
		// 与最后一次出队同步，确保 Wait 之前已完成全部 Add。
		a.mu.Lock()
		a.mu.Unlock()
		a.workers.Wait()
		close(done)
	}()
	return done
}

func (a *AIAutoTagService) CancelWorkers() {
	a.cancelWorkers(ErrServiceStopping)
}
