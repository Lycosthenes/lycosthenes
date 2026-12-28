package database

import (
	"testing"

	"biliup-clip/backend/internal/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func legacyQueue(t *testing.T, jobs []model.AIAnalysisJob) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.AutoMigrate(&model.AIAnalysisJob{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrator().DropIndex(&model.AIAnalysisJob{}, "idx_ai_active_session"); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&jobs).Error; err != nil {
		t.Fatal(err)
	}
	return db
}

func TestMigrateQueuePreservesHistoryAndRunningOwner(t *testing.T) {
	db := legacyQueue(t, []model.AIAnalysisJob{
		{SessionID: 1, Status: "queued"}, {SessionID: 1, Status: "running", WorkerID: "original"},
		{SessionID: 1, Status: "queued"}, {SessionID: 2, Status: "queued"}, {SessionID: 2, Status: "queued"},
		{SessionID: 2, Status: "done"}, {SessionID: 2, Status: "done"},
	})
	for range 2 {
		if err := prepareActiveJobIndex(db); err != nil {
			t.Fatal(err)
		}
	}
	var jobs []model.AIAnalysisJob
	if err := db.Order("id").Find(&jobs).Error; err != nil || len(jobs) != 7 {
		t.Fatalf("migration lost history: %d, %v", len(jobs), err)
	}
	for i, want := range []string{"canceled", "running", "canceled", "queued", "canceled", "done", "done"} {
		if jobs[i].Status != want || (want == "canceled" && (jobs[i].FinishedAt == nil || jobs[i].ErrorKind != "duplicate")) {
			t.Errorf("job %d: %+v", i, jobs[i])
		}
	}
	if jobs[1].WorkerID != "original" {
		t.Fatal("running job reassigned")
	}
	for _, status := range []string{"running", "queued", "done", "failed", "canceled"} {
		err := db.Create(&model.AIAnalysisJob{SessionID: 1, Status: status}).Error
		if (err != nil) != (status == "running" || status == "queued") {
			t.Errorf("insert %s: %v", status, err)
		}
	}
}

func TestMigrateQueueRefusesToCancelRunningJobs(t *testing.T) {
	db := legacyQueue(t, []model.AIAnalysisJob{
		{SessionID: 1, Status: "queued"}, {SessionID: 1, Status: "queued"},
		{SessionID: 2, Status: "running"}, {SessionID: 2, Status: "running"},
	})
	if err := prepareActiveJobIndex(db); err == nil {
		t.Fatal("two running tasks require inspection")
	}
	var active int64
	if err := db.Model(&model.AIAnalysisJob{}).Where("status IN ?", []string{"queued", "running"}).Count(&active).Error; err != nil || active != 4 {
		t.Fatalf("unexpected changes on conflict: %d, %v", active, err)
	}
}
