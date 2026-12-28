package api

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"biliup-clip/backend/internal/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func BenchmarkSessionSnapshot(b *testing.B) {
	db, e := gorm.Open(sqlite.Open(filepath.Join(b.TempDir(), "sample.db")+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_pragma=cache_size(-32000)&_pragma=temp_store(MEMORY)&_pragma=mmap_size(67108864)"), &gorm.Config{Logger: logger.Default.LogMode(logger.Error)})
	if e != nil {
		b.Fatal(e)
	}
	sqlDB, err := db.DB()
	if err != nil {
		b.Fatal(err)
	}
	defer sqlDB.Close()
	if e := db.AutoMigrate(&model.StreamSession{}, &model.Video{}, &model.VideoPart{}, &model.Game{}, &model.Segment{}, &model.AIAnalysisJob{}); e != nil {
		b.Fatal(e)
	}
	// 保持场次数量不变，只增加每场历史任务数。
	const n = 1000
	ss := make([]model.StreamSession, n)
	vs := make([]model.Video, n)
	for i := range n {
		sid := uint(i + 1)
		ss[i] = model.StreamSession{ID: sid, Title: "Sample", StreamDate: time.Date(2026, 12, 1-i, 0, 0, 0, 0, time.UTC).Format("2006-01-02")}
		vs[i] = model.Video{ID: sid, SessionID: sid, BVID: fmt.Sprintf("BVSample%d", i), Duration: 7200, SourceType: model.SourceOfficial, StreamDate: ss[i].StreamDate}
	}
	if e := db.CreateInBatches(&ss, 100).Error; e != nil {
		b.Fatal(e)
	}
	if e := db.CreateInBatches(&vs, 100).Error; e != nil {
		b.Fatal(e)
	}
	ds := make([]model.AIDraftSegment, 8)
	for i := range ds {
		ds[i] = model.AIDraftSegment{ID: fmt.Sprint(i), Status: "pending", GameName: "test", Evidence: strings.Repeat("x", 300), StartTime: float64(i * 900), EndTime: float64((i + 1) * 900)}
	}
	raw, err := json.Marshal(ds)
	if err != nil {
		b.Fatal(err)
	}

	srv := Server{db: db}
	for r := 1; r <= 5; r++ {
		jobs := make([]model.AIAnalysisJob, n)
		for i := range n {
			jobs[i] = model.AIAnalysisJob{SessionID: uint(i + 1), BVID: vs[i].BVID, Status: "done", DraftsJSON: string(raw), Attempt: r}
		}
		if e := db.CreateInBatches(&jobs, 100).Error; e != nil {
			b.Fatal(e)
		}
		if r != 1 && r != 5 {
			continue
		}
		one, e := srv.buildSessionsSnapshot(db)
		if e != nil {
			b.Fatal(e)
		}
		if len(one.items) != n || one.items[0].sess.AIDraftCount != 8 {
			b.Fatal("invalid snapshot")
		}
		b.Run(fmt.Sprintf("per_session_%d", r), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if snap, err := srv.buildSessionsSnapshot(db); err != nil || len(snap.items) != n || snap.items[0].sess.AIDraftCount != 8 {
					b.Fatal("invalid snapshot")
				}
			}
		})
	}
}
