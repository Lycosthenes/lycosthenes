package observability

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	maxPendingBuckets        = 8_192
	maxPendingExceptions     = 1_024
	maxClientErrorsPerMinute = 20
	writeBatch               = 25 // 每个桶 31 列，兼容 999 个绑定参数的 SQLite。
	cleanupBatch             = 512
	bucketColumns            = "period_sec, start_unix, boot_id, stream, traffic, method, operation, client, provider"
)

type pendingBucket struct {
	row       HTTPBucket
	dirty     bool
	needsBase bool
}

// Store 的 AddRequest、AddCall、Flush 只由一个消费协程调用。查询只读已提交数据，
// 与写协程解耦，正常情况下最多滞后一个刷新周期。启动 ID 不能跨进程重用。
type Store struct {
	db                *gorm.DB
	bootID            string
	buckets           map[bucketKey]*pendingBucket
	exceptions        []HTTPException
	retiredBefore     int64
	nextCleanup       time.Time
	clientErrorMinute int64
	clientErrors      int
	dropped           atomic.Uint64
}

func NewStore(db *gorm.DB, bootID string) *Store {
	return &Store{db: db, bootID: bootID, buckets: make(map[bucketKey]*pendingBucket)}
}

// Dropped 包括聚合容量不足、异常留档容量不足及 4xx 限流，每个事件最多记一次。
func (s *Store) Dropped() uint64 { return s.dropped.Load() }

func (s *Store) add(e HTTPException, result Result) {
	if result.FinishedAt.IsZero() || result.DurationUS < 0 || e.EventID == "" {
		s.dropped.Add(1)
		return
	}
	e.FinishedMS = result.FinishedAt.UnixMilli()
	e.DurationUS = result.DurationUS
	e.StatusCode = result.StatusCode
	e.ResponseBytes = result.ResponseBytes
	e.ErrorKind = result.ErrorKind
	e.Slow = e.DurationUS >= slowUS
	code := statusNumber(e.StatusCode)
	if code == 0 {
		e.StatusCode = nil
	}
	if e.ResponseBytes != nil && *e.ResponseBytes < 0 {
		e.ResponseBytes = nil
	}

	key := bucketKey{stream: e.Stream, traffic: e.Traffic, method: e.Method, operation: e.Operation, client: e.Client, provider: e.Provider}
	key.period, key.start = minuteSeconds, result.FinishedAt.Truncate(time.Minute).Unix()
	hour := key
	hour.period, hour.start = hourSeconds, result.FinishedAt.Truncate(time.Hour).Unix()
	// 两个粒度同时接收或同时丢弃，防止过载时同一批请求的总数不一致。
	available := maxPendingBuckets - len(s.buckets)
	for _, k := range [...]bucketKey{key, hour} {
		if s.buckets[k] == nil {
			available--
		}
	}
	if available < 0 {
		s.dropped.Add(1)
		return
	}
	for _, k := range [...]bucketKey{key, hour} {
		b := s.buckets[k]
		if b == nil {
			b = &pendingBucket{row: k.bucket(s.bootID), needsBase: k.start+k.period <= s.retiredBefore}
			s.buckets[k] = b
		}
		b.row.observe(&e)
		b.dirty = true
	}
	failed := code == 0 || code >= 400 || e.ErrorKind != ""
	if !e.Slow && !failed {
		return
	}
	if len(s.exceptions) >= maxPendingExceptions {
		s.dropped.Add(1)
		return
	}
	if code >= 400 && code < 500 {
		if key.start > s.clientErrorMinute {
			s.clientErrorMinute = key.start
			s.clientErrors = 0
		}
		if s.clientErrors >= maxClientErrorsPerMinute {
			s.dropped.Add(1)
			return
		}
		s.clientErrors++
	}
	retention := slowRetention
	if failed {
		retention = errorRetention
	}
	e.ExpiresMS = result.FinishedAt.Add(retention).UnixMilli()
	// 仅留档时复制可选字段，确保等待重试的快照不受采集端对象复用影响。
	e.StatusCode = copyOptional(e.StatusCode)
	e.ResponseBytes = copyOptional(e.ResponseBytes)
	e.SerializeUS = copyOptional(e.SerializeUS)
	e.QueryCount = copyOptional(e.QueryCount)
	e.QueryTotalUS = copyOptional(e.QueryTotalUS)
	s.exceptions = append(s.exceptions, e)
}

func copyOptional[T any](src *T) *T {
	if src == nil {
		return nil
	}
	v := *src
	return &v
}

// 清理后的旧时间桶可能收到迟到事件，例如退出时集中排空队列。
// 将基数只合并一次，提交结果不明时重放的仍是同一版本的完整快照。
func (b *pendingBucket) restore(db *gorm.DB) error {
	row := &b.row
	var base HTTPBucket
	err := db.Where("("+bucketColumns+") = (?, ?, ?, ?, ?, ?, ?, ?, ?)",
		row.PeriodSec, row.StartUnix, row.BootID, row.Stream, row.Traffic, row.Method, row.Operation, row.Client, row.Provider).
		Take(&base).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	row.Merge(base)
	row.Revision += base.Revision
	b.needsBase = false
	return nil
}

func (s *Store) Flush(ctx context.Context, now time.Time) error {
	if s == nil || s.db == nil {
		return errors.New("监控数据库未初始化")
	}
	db := s.db.WithContext(ctx)
	var rows []HTTPBucket
	for _, b := range s.buckets {
		if !b.dirty {
			continue
		}
		if b.needsBase {
			if err := b.restore(db); err != nil {
				return fmt.Errorf("读取历史监控快照: %w", err)
			}
		}
		rows = append(rows, b.row)
	}
	if len(rows) > 0 || len(s.exceptions) > 0 {
		err := db.Transaction(func(tx *gorm.DB) error {
			if len(rows) > 0 {
				upsert := clause.OnConflict{
					UpdateAll: true,
					Where:     clause.Where{Exprs: []clause.Expression{gorm.Expr("excluded.revision > http_buckets.revision")}},
				}
				if err := tx.Clauses(upsert).CreateInBatches(&rows, writeBatch).Error; err != nil {
					return err
				}
			}
			if len(s.exceptions) > 0 {
				return tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(&s.exceptions, writeBatch).Error
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("写入请求监控数据: %w", err)
		}
		clear(s.exceptions)
		s.exceptions = s.exceptions[:0]
	}
	// 保留刚结束的桶一小段时间，吸收队列延迟。仅在成功提交后回收旧快照。
	s.retiredBefore = max(s.retiredBefore, now.Add(-time.Minute).Unix())
	for k, b := range s.buckets {
		b.dirty = false
		if k.start+k.period <= s.retiredBefore {
			delete(s.buckets, k)
		}
	}
	if now.Before(s.nextCleanup) {
		return nil
	}
	return s.cleanup(db, now)
}

// 用子查询限制每条 DELETE 的删除数量，避免依赖 SQLite 特定编译选项或 PostgreSQL 的物理行号。
func (s *Store) cleanup(db *gorm.DB, now time.Time) error {
	next := now.Add(time.Minute)
	deleteExpired := func(tx *gorm.DB) error {
		if tx.Error != nil {
			return fmt.Errorf("清理过期请求监控数据: %w", tx.Error)
		}
		if tx.RowsAffected == cleanupBatch {
			next = now
		}
		return nil
	}
	expired := db.Model(&HTTPException{}).Select("event_id").Where("expires_ms <= ?", now.UnixMilli()).Order("expires_ms").Limit(cleanupBatch)
	if err := deleteExpired(db.Where("event_id IN (?)", expired).Delete(&HTTPException{})); err != nil {
		return err
	}
	for _, r := range []struct {
		period    int64
		retention time.Duration
	}{{minuteSeconds, minuteRetention}, {hourSeconds, hourRetention}} {
		keys := db.Model(&HTTPBucket{}).Select(bucketColumns).
			Where("period_sec = ? AND start_unix <= ?", r.period, now.Add(-r.retention).Unix()-r.period).
			Order("start_unix").Limit(cleanupBatch)
		if err := deleteExpired(db.Where("("+bucketColumns+") IN (?)", keys).Delete(&HTTPBucket{})); err != nil {
			return err
		}
	}
	more, err := CleanupVisits(db.Statement.Context, db, now)
	if err != nil {
		return fmt.Errorf("清理过期访问事件: %w", err)
	}
	if more {
		next = now
	}
	s.nextCleanup = next
	return nil
}
