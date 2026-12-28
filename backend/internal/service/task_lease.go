package service

import (
	"context"
	"errors"
	"log"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/observability"
	"gorm.io/gorm"
)

const (
	heartbeatInterval = 15 * time.Second
	taskLease         = 90 * time.Second
	legacyTaskGrace   = time.Hour // 旧版本没有心跳，给最长 30 分钟的分析与对账留出余量。
)

var ErrServiceStopping = errors.New("服务正在停止，暂不接收新任务")

// 续约、进度和完成操作都必须由当前执行者写入。心跳不改变任务的业务更新时间。
func ownedTask(db *gorm.DB, table any, id uint, owner string) *gorm.DB {
	return db.Model(table).Where("id = ? AND status = ? AND worker_id = ?", id, "running", owner)
}

func renewTask(db *gorm.DB, table any, id uint, owner string, now time.Time) (bool, error) {
	result := ownedTask(db, table, id, owner).Where("lease_until > ?", now).
		UpdateColumns(map[string]any{"heartbeat_at": now, "lease_until": now.Add(taskLease)})
	return result.RowsAffected == 1, result.Error
}

// stop 返回前等待心跳退出，避免在关闭数据库后写入。
func withTaskHeartbeat(parent context.Context, db *gorm.DB, table any, id uint, owner string) (context.Context, func()) {
	switch table.(type) {
	case *model.AIAnalysisJob:
		parent = observability.WithAIJob(parent, id)
	case *model.SyncTaskRun:
		parent = observability.WithSyncRun(parent, id)
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(heartbeatInterval)
		defer ticker.Stop()
		last := time.Now()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				now := time.Now()
				owned, err := renewTask(db.WithContext(ctx), table, id, owner, now.UTC())
				if err != nil && ctx.Err() == nil {
					log.Printf("[Tasks] 任务 #%d 心跳失败: %v", id, err)
					if time.Since(last) < taskLease-heartbeatInterval {
						continue
					}
				}
				if !owned {
					cancel()
					return
				}
				last = now
			}
		}
	}()
	return ctx, func() { cancel(); <-done }
}

func interruptAI(q *gorm.DB, now time.Time, reason string, feed *ChangeFeed) error {
	result := q.Updates(map[string]any{
		"status": AIJobStatusFailed, "stage": reason, "error_kind": "interrupted",
		"error_msg": "任务中断，确认上游计费情况后可手动重试", "finished_at": now,
	})
	if result.Error == nil && result.RowsAffected > 0 {
		feed.Publish(AIStatusChanged)
	}
	return result.Error
}

func interruptSync(q *gorm.DB, now time.Time, reason string) error {
	return q.Updates(map[string]any{
		"status": "failed", "summary": "同步中断", "error_msg": reason, "finished_at": now,
	}).Error
}

// RecoverExpiredTasks 仅由服务端调度器调用，CLI 初始化不干预其他进程。
// 过期任务可能已产生费用，仅记录中断，等待人工重试。
func RecoverExpiredTasks(db *gorm.DB, now time.Time) error { return recoverExpiredTasks(db, now, nil) }

func recoverExpiredTasks(db *gorm.DB, now time.Time, feed *ChangeFeed) error {
	expired := func(table any, legacyColumn string) *gorm.DB {
		legacyExpired := legacyColumn + " < ?"
		if db.Dialector.Name() == "sqlite" {
			// 旧时间戳可能记录了不同的本地时区，不能直接比较字符串。
			legacyExpired = "julianday(" + legacyColumn + ") < julianday(?)"
		}
		return db.Model(table).Where("status = ?", "running").
			Where("lease_until <= ? OR (lease_until IS NULL AND "+legacyExpired+")", now.UTC(), now.Add(-legacyTaskGrace))
	}
	return errors.Join(
		interruptAI(expired(&model.AIAnalysisJob{}, "updated_at"), now, "执行者心跳超时", feed),
		interruptSync(expired(&model.SyncTaskRun{}, "started_at"), now, "执行者心跳超时"),
	)
}

// InterruptUnfinishedTasks 仅在停机取消后仍有任务未退出时调用，绝不能影响其他进程。
func InterruptUnfinishedTasks(ctx context.Context, ai *AIAutoTagService, syncSvc *StreamSyncService) error {
	now := time.Now()
	return errors.Join(
		interruptAI(ai.db.WithContext(ctx).Model(&model.AIAnalysisJob{}).Where("status = ? AND worker_id = ?", AIJobStatusRunning, ai.workerID), now, "服务停止超时", nil),
		interruptSync(syncSvc.db.WithContext(ctx).Model(&model.SyncTaskRun{}).Where("status = ? AND worker_id = ?", "running", syncSvc.workerID), now, "服务停止超时"),
	)
}
