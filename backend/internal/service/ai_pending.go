package service

import (
	"context"
	"errors"
	"net/url"
	"time"

	"biliup-clip/backend/internal/model"
	"gorm.io/gorm"
)

func sourcesSettled(sess *model.StreamSession) bool {
	videos := DailyRecordings(sess.Videos, sess.StreamDate)
	if len(videos) == 0 {
		return false
	}
	for _, v := range videos {
		if v.SyncStatus != model.VideoSyncSettled && v.SyncStatus != model.VideoSyncLocked {
			return false
		}
	}
	return true
}

// ReadyForAnalysis 判断自动任务能否开始。除了分 P 停止增长，还需等待缺源宽限期。时长异常交给对账或管理员确认。
// 完整度覆写不能让自动任务抢在尚未封口的源之前执行。
func ReadyForAnalysis(sess *model.StreamSession, now time.Time, policy SyncPolicy) bool {
	if !sourcesSettled(sess) {
		return false
	}
	// 与列表、详情一致，按有效分 P 的时间轴检查时长差，保留原始分 P 供识别。
	summary := *sess
	summary.Videos = append([]model.Video(nil), sess.Videos...)
	for i := range summary.Videos {
		EnrichVideoTimeline(&summary.Videos[i])
	}
	status, _ := ComputeSessionCompleteness(&summary, now, policy)
	switch status {
	case model.SessionCompletenessLiveUpdating, model.SessionCompletenessWaitingOfficial, model.SessionCompletenessDurationMismatch:
		return false
	default:
		return true
	}
}

// PendingAnalysisSessions 用于实时巡检、每日补漏和离线待办导出。
// 实时巡检检查最近 12 场，也处理旧场次补传。先查任务状态，只加载候选场次的分 P。
func PendingAnalysisSessions(db *gorm.DB, now time.Time, policy SyncPolicy, daily bool, limit int) ([]model.StreamSession, error) {
	q := db.Model(&model.StreamSession{}).
		Where("NOT EXISTS (?)", activeManualSegments(db).Select("1").Where("segments.session_id = stream_sessions.id")).
		Where("NOT EXISTS (?)", db.Model(&model.AIAnalysisJob{}).Select("1").
			Where("session_id = stream_sessions.id AND status IN ?", []string{AIJobStatusQueued, AIJobStatusRunning}))
	if !daily {
		recent := db.Model(&model.StreamSession{}).Select("id").Order("stream_date DESC, id DESC").Limit(12)
		// 历史批量导入只由每日限量补漏处理，补传过的旧草稿可以立即更新。
		analyzed := db.Model(&model.AIAnalysisJob{}).Select("1").Where("session_id = stream_sessions.id AND status = ?", AIJobStatusDone)
		q = q.Where("id IN (?) OR (last_recording_growth_at IS NOT NULL AND EXISTS (?))", recent, analyzed)
	}
	var candidates []model.StreamSession
	if err := q.Select("id", "last_recording_growth_at").Order("stream_date DESC, id DESC").Find(&candidates).Error; err != nil || len(candidates) == 0 {
		return nil, err
	}
	ids := make([]uint, 0, len(candidates))
	for _, sess := range candidates {
		ids = append(ids, sess.ID)
	}
	var jobs []model.AIAnalysisJob
	if err := db.Select("session_id", "status", "started_at", "created_at", "error_kind").
		Where("id IN (?)", db.Model(&model.AIAnalysisJob{}).Select("MAX(id)").Where(attemptFilter).
			Where("session_id IN ?", ids).Group("session_id")).Find(&jobs).Error; err != nil {
		return nil, err
	}
	latest := make(map[uint]model.AIAnalysisJob, len(jobs))
	for _, job := range jobs {
		latest[job.SessionID] = job
	}
	ids = ids[:0]
	for _, sess := range candidates {
		job, found := latest[sess.ID]
		if found {
			if (job.Status != AIJobStatusDone && job.Status != AIJobStatusFailed) || job.ErrorKind == "interrupted" {
				continue
			}
			// 分析开始后才补传的内容需要重新生成草稿，不能用完成时间或人工编辑时间比较。
			start := job.CreatedAt
			if job.StartedAt != nil {
				start = *job.StartedAt
			}
			grew := sess.LastRecordingGrowthAt != nil && sess.LastRecordingGrowthAt.After(start)
			if !grew && !(daily && job.Status == AIJobStatusFailed) {
				continue
			}
		}
		ids = append(ids, sess.ID)
	}
	var out []model.StreamSession
	for len(ids) > 0 && len(out) < limit {
		n := min(len(ids), 32)
		var sessions []model.StreamSession
		if err := db.Where("id IN ?", ids[:n]).Preload("Videos.Parts", PreloadTimelineParts).
			Order("stream_date DESC, id DESC").Find(&sessions).Error; err != nil {
			return nil, err
		}
		for i := range sessions {
			if ReadyForAnalysis(&sessions[i], now, policy) {
				out = append(out, sessions[i])
				if len(out) == limit {
					break
				}
			}
		}
		ids = ids[n:]
	}
	return out, nil
}

func (a *AIAutoTagService) enqueuePending(ctx context.Context, cfg AIConfig, daily bool, limit int) (int, error) {
	db := a.db.WithContext(ctx)
	sessions, err := PendingAnalysisSessions(db, time.Now(), LoadSyncPolicy(db, 30), daily, limit)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, sess := range sessions {
		if ctx.Err() != nil {
			return n, ctx.Err()
		}
		_, created, err := a.enqueueAnalysis(sess, "", "auto", false, 0, cfg)
		if err != nil {
			return n, err
		}
		if created {
			n++
		}
	}
	return n, nil
}

// EnqueueDailyVision 仅将本机视觉补漏任务持久化，由 Web 服务统一消费。
func (a *AIAutoTagService) EnqueueDailyVision(ctx context.Context, limit int) (int, error) {
	cfg, err := a.readAIConfig()
	if err != nil || !cfg.AutoTagEnabled || limit <= 0 {
		return 0, err
	}
	u, err := url.Parse(cfg.BaseURL)
	if err != nil || cfg.Provider != AIProviderExternal || cfg.HasAssistLLM() ||
		(u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1" && u.Hostname() != "::1") {
		return 0, errors.New("每日补漏仅支持未启用辅助模型的本地视觉引擎")
	}
	if err := a.checkQuota(cfg, true, false); err != nil {
		return 0, err
	}
	return a.enqueuePending(ctx, cfg, true, limit)
}

func canStartAutoAnalysis(db *gorm.DB, sess *model.StreamSession) (bool, error) {
	if !ReadyForAnalysis(sess, time.Now(), LoadSyncPolicy(db, 30)) {
		return false, nil
	}
	var manual int64
	err := activeManualSegments(db).Where("session_id = ?", sess.ID).Count(&manual).Error
	return manual == 0, err
}

func deferredAnalysis() map[string]any {
	return map[string]any{
		"status": AIJobStatusCanceled, "error_kind": AIErrorDeferred,
		"stage": "录像或自动打标条件已变化，等待重新检查", "finished_at": time.Now(),
	}
}

func sameRecordingGrowth(a, b *model.StreamSession) bool {
	if a.LastRecordingGrowthAt == nil || b.LastRecordingGrowthAt == nil {
		return a.LastRecordingGrowthAt == b.LastRecordingGrowthAt
	}
	return a.LastRecordingGrowthAt.Equal(*b.LastRecordingGrowthAt)
}
