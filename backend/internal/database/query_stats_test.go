package database

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"biliup-clip/backend/internal/config"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type fixtureSQLiteError int

func (e fixtureSQLiteError) Code() int     { return int(e) }
func (e fixtureSQLiteError) Error() string { return "fixture-sensitive-value" }

func TestQueryStatsRedactsAndClassifies(t *testing.T) {
	var output bytes.Buffer
	l := newQueryLogger(logger.New(log.New(&output, "", 0), logger.Config{
		SlowThreshold: slowQueryThreshold, LogLevel: logger.Warn, IgnoreRecordNotFoundError: true,
	}), true)
	db := &gorm.DB{Config: &gorm.Config{Logger: l}}
	ctx := context.Background()
	danger := func() (string, int64) { t.Fatal("rendered SQL or bindings"); return "", 0 }
	l.Trace(ctx, time.Now().Add(-2*time.Second), danger, nil)
	l.Trace(ctx, time.Now().Add(-3*time.Second), danger, fmt.Errorf("fixture-sensitive-value: %w", fixtureSQLiteError(517)))
	l.LogMode(logger.Info).Trace(ctx, time.Now(), danger, fixtureSQLiteError(262))
	l.Trace(ctx, time.Now(), danger, errors.New("fixture-sensitive-value: SQLITE_BUSY"))
	l.Trace(ctx, time.Now(), danger, logger.ErrRecordNotFound)
	s := QueryStats(db)
	if !s.Enabled || s.SlowThresholdMS != 1000 || s.SlowCount != 2 || s.SlowTotalMS < 5000 || s.SQLiteBusyCount != 1 || s.SQLiteLockedCount != 1 || s.SQLiteContentionTotalMS < 3000 {
		t.Fatalf("stats: %+v", s)
	}
	if !strings.Contains(output.String(), "[SQL omitted]") || strings.Contains(output.String(), "fixture-sensitive-value") {
		t.Fatal("logging did not redact statements and error details")
	}
	if QueryStats(nil).Enabled || QueryStats(&gorm.DB{Config: &gorm.Config{Logger: logger.Discard}}).Enabled {
		t.Fatal("missing instrumentation reported as enabled")
	}
}

func TestQueryStatsTracksSQLiteWriteConflictAcrossPools(t *testing.T) {
	cfg := &config.Config{SQLitePath: filepath.Join(t.TempDir(), "busy.db")}
	open := func() *gorm.DB {
		db, err := Init(cfg)
		if err != nil {
			t.Fatal(err)
		}
		conn, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		conn.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = conn.Close() })
		return db
	}
	holder, other := open(), open()
	if err := other.Exec("PRAGMA busy_timeout=10").Error; err != nil {
		t.Fatal(err)
	}
	tx := holder.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	if err := SetSetting(tx, "held", "value"); err != nil {
		t.Fatal(err)
	}
	before := QueryStats(other)
	if err := other.Exec("UPDATE app_settings SET value = ? WHERE key = ?", "replacement", "held").Error; err == nil {
		t.Fatal("expected write contention")
	}
	s := QueryStats(other)
	if !s.Enabled || s.SQLiteBusyCount != before.SQLiteBusyCount+1 || s.SQLiteContentionTotalMS <= before.SQLiteContentionTotalMS || QueryStats(holder).SQLiteBusyCount != 0 {
		t.Fatalf("busy event missing or counted on wrong pool: %+v", s)
	}
}

func TestQueryStatsConcurrentSessions(t *testing.T) {
	l := newQueryLogger(logger.Discard, false)
	db := &gorm.DB{Config: &gorm.Config{Logger: l}}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			l.LogMode(logger.Silent).Trace(context.Background(), time.Now().Add(-2*time.Second), nil, fixtureSQLiteError(5))
			_ = QueryStats(db)
		})
	}
	wg.Wait()
	if s := QueryStats(db); s.SQLiteBusyCount != 0 || s.SlowCount != 20 {
		t.Fatalf("unexpected counts: %+v", s)
	}
}
