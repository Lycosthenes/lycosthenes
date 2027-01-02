package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/observability"
)

// 两条识别路径只返回草稿和计费信息，任务状态、熔断与额度由调度层统一处理。
type analysisResult struct {
	Provider, Model, Summary    string
	Drafts                      []model.AIDraftSegment
	FramesAnalyzed, SheetsCount int
	InputTokens, OutputTokens   int64
	EstimatedCost               float64
}

type analysisProgress func(stage string, progress int)

// 调用者持有 a.mu，确保任务对取消操作可见时已经注册了取消函数。
func (a *AIAutoTagService) startAnalysisLocked(jobID uint, sess model.StreamSession, targetVideo model.Video, aiCfg AIConfig, opts AnalysisOptions) {
	timeout := time.Duration(aiCfg.TimeoutSec) * time.Second
	if timeout < 60*time.Second {
		timeout = 6 * time.Minute
	}
	ctx, cancel := context.WithTimeout(a.workerCtx, timeout)

	a.runningSess[sess.ID] = jobID
	a.cancelFuncs[jobID] = cancel
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		defer cancel()
		leased, stop := withTaskHeartbeat(ctx, a.db, &model.AIAnalysisJob{}, jobID, a.workerID)
		a.runAnalysisJob(leased, jobID, sess, targetVideo, aiCfg, opts)
		stop()
		// 仅释放本执行者的取消占位，保留取消时刻及原因。
		if err := a.db.Model(&model.AIAnalysisJob{}).
			Where("id = ? AND worker_id = ? AND status = ?", jobID, a.workerID, AIJobStatusCanceled).
			UpdateColumn("lease_until", nil).Error; err != nil {
			log.Printf("[AI] 释放已取消任务 #%d 的租约失败: %v", jobID, err)
		}
		a.mu.Lock()
		delete(a.cancelFuncs, jobID)
		delete(a.runningSess, sess.ID)
		a.mu.Unlock()
		// 完成后尝试自动拉起下一条排队任务
		a.dispatchQueue()
	}()
}

func (a *AIAutoTagService) runAnalysisJob(ctx context.Context, jobID uint, sess model.StreamSession, targetVideo model.Video, aiCfg AIConfig, opts AnalysisOptions) {
	jobStart := time.Now()

	// 1. 整理全分P时间轴与先验信息（同场存在多段接续官方回放或顺延串联第三方拆稿时自动串联全部 BV）
	analysisVideos := selectAnalysisVideos(sess.Videos, targetVideo.BVID)
	if len(analysisVideos) == 0 {
		analysisVideos = []model.Video{targetVideo}
	}
	for i := range analysisVideos {
		EnrichVideoTimeline(&analysisVideos[i])
	}
	if len(analysisVideos) > 1 {
		bvs := make([]string, 0, len(analysisVideos))
		for _, v := range analysisVideos {
			bvs = append(bvs, v.BVID)
		}
		log.Printf("🤖 [AI] 开始任务 #%d | %s (串联 %d 段回放: %s) | 引擎 %s / %s",
			jobID, sess.StreamDate, len(analysisVideos), strings.Join(bvs, "+"), aiCfg.Provider, aiCfg.Model)
	} else {
		log.Printf("🤖 [AI] 开始任务 #%d | %s (%s) | 引擎 %s / %s", jobID, sess.StreamDate, analysisVideos[0].BVID, aiCfg.Provider, aiCfg.Model)
	}

	report := func(stage string, progress int) {
		a.updateRunningJob(jobID, map[string]any{"stage": stage, "progress": progress})
	}
	var result analysisResult
	var err error
	if aiCfg.Provider == AIProviderExternal {
		result, err = a.recognizeExternal(ctx, &sess, analysisVideos, aiCfg, opts, report)
	} else {
		result, err = a.recognizeLLM(ctx, &sess, analysisVideos, aiCfg, opts, "", report)
	}
	if err != nil && ctx.Err() != nil {
		// 管理员取消已由 CancelJob 完成状态转换。停机和超时不能计作上游故障。
		reason := "执行超时，请核对上游计费情况后手动重试"
		if errors.Is(context.Cause(ctx), ErrServiceStopping) {
			reason = "服务停止，任务中断，请核对上游计费情况后手动重试"
		}
		a.updateRunningJob(jobID, map[string]any{
			"status": AIJobStatusFailed, "stage": "任务中断", "error_kind": "interrupted", "error_msg": reason, "finished_at": time.Now(),
		})
		return
	}
	if opts.IsAuto && err == nil {
		// 若分析过程中又补传了分 P，不让不完整的结果替换已有草稿。
		var current model.StreamSession
		db := a.db.WithContext(ctx)
		err = db.Preload("Videos.Parts", PreloadTimelineParts).First(&current, sess.ID).Error
		if err == nil {
			var ready bool
			ready, err = canStartAutoAnalysis(db, &current)
			if err == nil && (!ready || !sameRecordingGrowth(&sess, &current)) {
				a.updateRunningJob(jobID, deferredAnalysis())
				return
			}
		}
	}
	a.finishAnalysisJob(jobID, &sess, result, err, jobStart)
}

// 取消和正常结束竞争同一次状态转换，只有完成转换的一方才能产生后续副作用。
func (a *AIAutoTagService) updateRunningJob(jobID uint, updates map[string]any) bool {
	tx := ownedTask(a.db, &model.AIAnalysisJob{}, jobID, a.workerID).Updates(updates)
	if tx.Error != nil {
		log.Printf("[AI] 更新任务 #%d 失败: %v", jobID, tx.Error)
		return false
	}
	if tx.RowsAffected != 1 {
		return false
	}
	if status, ok := updates["status"].(string); ok {
		if status == AIJobStatusDone {
			a.changes.Publish(DraftsChanged)
		} else {
			a.changes.Publish(AIStatusChanged)
		}
	}
	return true
}

func (a *AIAutoTagService) finishAnalysisJob(jobID uint, sess *model.StreamSession, result analysisResult, err error, started time.Time) {
	var drafts []byte
	if err == nil {
		clipped := clipDraftsToRecordings(result.Drafts, sess.Videos)
		if len(result.Drafts) > 0 && len(clipped) == 0 {
			err = errors.New("草稿与已收录的录像没有交集")
		} else {
			result.Drafts = clipped
			drafts, err = json.Marshal(clipped)
		}
	}
	if err != nil {
		kind, msg := "", err.Error()
		var upstream *upstreamAIError
		if errors.As(err, &upstream) {
			kind, msg = upstream.Kind, upstream.Message
		}
		if !a.updateRunningJob(jobID, map[string]any{
			"status": AIJobStatusFailed, "stage": "分析失败",
			"error_kind": kind, "error_msg": msg, "finished_at": time.Now(),
		}) {
			return
		}
		log.Printf("❌ [AI] 失败任务 #%d | 场次 #%d | 原因(%s): %s", jobID, sess.ID, kind, msg)
		if kind != "" {
			a.recordJobFailureContext(observability.WithAIJob(a.workerCtx, jobID), kind, msg)
		}
		return
	}
	if !a.updateRunningJob(jobID, map[string]any{
		"provider":        result.Provider,
		"model":           result.Model,
		"status":          AIJobStatusDone,
		"stage":           fmt.Sprintf("分析完成：共生成 %d 个草稿片段（请预览并一键采纳）", len(result.Drafts)),
		"progress":        100,
		"summary":         result.Summary,
		"drafts_json":     string(drafts),
		"frames_analyzed": result.FramesAnalyzed,
		"sheets_count":    result.SheetsCount,
		"input_tokens":    result.InputTokens,
		"output_tokens":   result.OutputTokens,
		"estimated_cost":  result.EstimatedCost,
		"error_kind":      "",
		"error_msg":       "",
		"finished_at":     time.Now(),
	}) {
		return
	}
	a.recordJobSuccess()
	a.checkQuotaAfterJob(observability.WithAIJob(a.workerCtx, jobID))
	log.Printf("✅ [AI] 完成任务 #%d | %s | %s/%s | 草稿 %d 段 | Tokens %d+%d | 耗时 %s",
		jobID, sess.StreamDate, result.Provider, result.Model, len(result.Drafts), result.InputTokens, result.OutputTokens, time.Since(started).Round(time.Millisecond))
}
