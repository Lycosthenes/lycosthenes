package database

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"biliup-clip/backend/internal/observability"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const slowQueryThreshold = time.Second

// QuerySnapshot 是当前数据库连接池自初始化以来的累计统计。耗时为整条语句的执行时间，
// 包括驱动等待和请求处理。只有最终返回 BUSY/LOCKED 的语句计入 SQLite 竞争失败。
type QuerySnapshot struct {
	Enabled                 bool    `json:"enabled"`
	SlowThresholdMS         int64   `json:"slow_threshold_ms"`
	SlowCount               uint64  `json:"slow_count"`
	SlowTotalMS             float64 `json:"slow_total_ms"`
	SQLiteBusyCount         uint64  `json:"sqlite_busy_count"`
	SQLiteLockedCount       uint64  `json:"sqlite_locked_count"`
	SQLiteContentionTotalMS float64 `json:"sqlite_contention_total_ms"`
}

type queryCounters struct {
	mu       sync.Mutex
	snapshot QuerySnapshot
}

type queryLogger struct {
	logger.Interface
	sqlite bool
	counts *queryCounters
}

func newQueryLogger(base logger.Interface, sqlite bool) *queryLogger {
	return &queryLogger{Interface: base, sqlite: sqlite, counts: &queryCounters{snapshot: QuerySnapshot{Enabled: true, SlowThresholdMS: slowQueryThreshold.Milliseconds()}}}
}

// LogMode 为 GORM 的 Debug 和 Session 副本保留同一套计数器。
func (l queryLogger) LogMode(level logger.LogLevel) logger.Interface {
	l.Interface = l.Interface.LogMode(level)
	return &l
}

func (l *queryLogger) Trace(ctx context.Context, begin time.Time, _ func() (string, int64), err error) {
	elapsed := time.Since(begin)
	observability.RecordQuery(ctx, elapsed)
	const sqliteBusy, sqliteLocked = 5, 6
	code := 0
	if err != nil {
		var driverErr interface{ Code() int }
		switch {
		case errors.Is(err, logger.ErrRecordNotFound):
			err = logger.ErrRecordNotFound
		case l.sqlite && errors.As(err, &driverErr):
			// SQLite 扩展错误码的低八位是主错误码，例如 BUSY_SNAPSHOT 的主码为 BUSY。
			code = driverErr.Code() & 0xff
			err = fmt.Errorf("SQLite error %d", driverErr.Code())
		default:
			err = fmt.Errorf("database query failed (%T)", err)
		}
	}
	if elapsed > slowQueryThreshold || code == sqliteBusy || code == sqliteLocked {
		ms := float64(elapsed) / float64(time.Millisecond)
		l.counts.mu.Lock()
		s := &l.counts.snapshot
		if elapsed > slowQueryThreshold {
			s.SlowCount++
			s.SlowTotalMS += ms
		}
		if code == sqliteBusy || code == sqliteLocked {
			if code == sqliteBusy {
				s.SQLiteBusyCount++
			} else {
				s.SQLiteLockedCount++
			}
			s.SQLiteContentionTotalMS += ms
		}
		l.counts.mu.Unlock()
	}
	// SQL、绑定值及驱动错误消息都可能含私密数据，保留 GORM 的日志级别与耗时即可。
	l.Interface.Trace(ctx, begin, func() (string, int64) { return "[SQL omitted]", -1 }, err)
}

// QueryStats 读取内存快照，不查询数据库。未使用 Init 创建的连接可能没有统计。
func QueryStats(db *gorm.DB) QuerySnapshot {
	if db == nil || db.Config == nil {
		return QuerySnapshot{}
	}
	l, ok := db.Logger.(*queryLogger)
	if !ok {
		return QuerySnapshot{}
	}
	l.counts.mu.Lock()
	defer l.counts.mu.Unlock()
	return l.counts.snapshot
}
