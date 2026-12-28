package service

import (
	"fmt"
	"time"

	"biliup-clip/backend/internal/model"
	"gorm.io/gorm"
)

// 失败率按实际结束的尝试计算。中断属于失败，主动取消单独统计。
type TaskMetrics struct {
	Done        int      `json:"done"`
	Failed      int      `json:"failed"`
	Interrupted int      `json:"interrupted"`
	Canceled    int      `json:"canceled"`
	FailureRate *float64 `json:"failure_rate"`
	MeanRunMS   *float64 `json:"mean_run_ms"`
	MeanQueueMS *float64 `json:"mean_queue_ms"`
}

type RecentTasks struct {
	AsOf time.Time   `json:"as_of"`
	AI   TaskMetrics `json:"ai"`
	Sync TaskMetrics `json:"sync"`
}

type taskSample struct {
	Status     string
	ErrorKind  string
	StartedAt  *time.Time
	FinishedAt time.Time
	CreatedAt  time.Time
	DurationMS int64 `gorm:"column:duration_ms"`
}

func ratio(n float64, d int) *float64 {
	if d == 0 {
		return nil
	}
	v := n / float64(d)
	return &v
}

func summarizeTasks(rows []taskSample, now time.Time) TaskMetrics {
	var stats TaskMetrics
	var runTotal, waitTotal time.Duration
	runs, waits := 0, 0
	start := now.Add(-24 * time.Hour)
	for _, r := range rows {
		if r.FinishedAt.Before(start) || r.FinishedAt.After(now) {
			continue
		}
		switch r.Status {
		case "done":
			stats.Done++
		case "failed":
			stats.Failed++
			if r.ErrorKind == "interrupted" {
				stats.Interrupted++
			}
		case "canceled":
			stats.Canceled++
			continue
		default:
			continue
		}
		if r.StartedAt == nil || r.StartedAt.IsZero() || r.FinishedAt.Before(*r.StartedAt) {
			continue
		}
		duration := r.FinishedAt.Sub(*r.StartedAt)
		if r.DurationMS > 0 {
			duration = time.Duration(r.DurationMS) * time.Millisecond
		}
		runTotal += duration
		runs++
		if !r.CreatedAt.IsZero() && !r.StartedAt.Before(r.CreatedAt) {
			waitTotal += r.StartedAt.Sub(r.CreatedAt)
			waits++
		}
	}
	stats.FailureRate = ratio(float64(stats.Failed), stats.Done+stats.Failed)
	stats.MeanRunMS = ratio(float64(runTotal)/float64(time.Millisecond), runs)
	stats.MeanQueueMS = ratio(float64(waitTotal)/float64(time.Millisecond), waits)
	return stats
}

// LoadRecentTasks 只读结束状态和计时列，不读取 AI 草稿、摘要或错误正文。
func LoadRecentTasks(db *gorm.DB, now time.Time) (*RecentTasks, error) {
	since := now.Add(-24 * time.Hour)
	if db.Dialector.Name() == "sqlite" {
		// SQLite 时间文本可能来自不同时区的 CLI。先用索引缩小范围，再按绝对时间过滤。
		since = since.UTC().Add(-14 * time.Hour)
	}
	var ai, syncRuns []taskSample
	if err := db.Model(&model.AIAnalysisJob{}).Select("status, error_kind, started_at, finished_at, created_at").Where("finished_at >= ?", since).Scan(&ai).Error; err != nil {
		return nil, fmt.Errorf("读取识别任务耗时: %w", err)
	}
	if err := db.Model(&model.SyncTaskRun{}).Select("status, started_at, finished_at, duration_ms, CASE WHEN summary = ? THEN ? ELSE '' END AS error_kind", "同步中断", "interrupted").Where("finished_at >= ?", since).Scan(&syncRuns).Error; err != nil {
		return nil, fmt.Errorf("读取同步任务耗时: %w", err)
	}
	return &RecentTasks{AsOf: now, AI: summarizeTasks(ai, now), Sync: summarizeTasks(syncRuns, now)}, nil
}
