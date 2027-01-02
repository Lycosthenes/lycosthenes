package database

import (
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func migrationDB(t *testing.T, path string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return db
}

func TestSchemaMigrationLegacyAndIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "existing.db")
	db := migrationDB(t, path)
	if err := db.AutoMigrate(&model.Game{}); err != nil {
		t.Fatal(err)
	}
	appID := int64(10)
	old := model.Game{Name: "Existing", Type: model.GameTypeSteam, SteamAppID: &appID}
	if err := db.Create(&old).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&old, old.ID).Error; err != nil || old.Platforms != "Steam" {
		t.Fatalf("legacy game not repaired: %v %v", old.Platforms, err)
	}
	if err := db.Model(&old).Update("platforms", "").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Where("name = ?", "Minecraft").Delete(&model.Game{}).Error; err != nil {
		t.Fatal(err)
	}
	// 已执行的预置和回填不应在应用重启后覆盖管理员编辑。
	another, err := Init(&config.Config{SQLitePath: path})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := another.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var games []model.Game
	if err := another.Where("name = ? OR (name = ? AND platforms = ?)", "Minecraft", "Existing", "Steam").Find(&games).Error; err != nil || len(games) > 0 {
		t.Fatalf("replayed seed or backfill: %v %v", games, err)
	}
	version, err := schemaVersion(another)
	if err != nil || version != len(migrations) {
		t.Fatal(version, err)
	}
	if err := db.Create(&schemaMigration{Version: version + 1, Name: "future"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrate(another); err == nil {
		t.Fatal("accepted newer schema")
	}
}

func TestSchemaMigrationFailureRollsBackAndRetries(t *testing.T) {
	db := migrationDB(t, filepath.Join(t.TempDir(), "legacy.db"))
	if err := db.AutoMigrate(&model.Game{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TRIGGER fail_seed BEFORE INSERT ON games WHEN NEW.name='Minecraft' BEGIN SELECT RAISE(ABORT,'injected failure'); END").Error; err != nil {
		t.Fatal(err)
	}
	if err := migrate(db); err == nil {
		t.Fatal("ignored seed failure")
	}
	var count int64
	if err := db.Model(&model.Game{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("seed not rolled back: %d %v", count, err)
	}
	if db.Migrator().HasTable(&schemaMigration{}) {
		t.Fatal("failed migration left ledger")
	}
	if err := db.Exec("DROP TRIGGER fail_seed").Error; err != nil {
		t.Fatal(err)
	}
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.Game{}).Where("name = ?", "Minecraft").Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("retry failed: %d %v", count, err)
	}
}

func TestMigrationsAcrossConnections(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared.db")
	connections := []*gorm.DB{migrationDB(t, path), migrationDB(t, path)}
	start := make(chan struct{})
	errs := make(chan error, len(connections))
	var calls atomic.Int32
	for _, db := range connections {
		go func() {
			<-start
			if err := migrate(db); err != nil {
				errs <- err
				return
			}
			errs <- RunDataMigration(db, "test_v1", func(tx *gorm.DB) error {
				calls.Add(1)
				return tx.Create(&model.AppSetting{Key: "test_1"}).Error
			})
		}()
	}
	close(start)
	for range connections {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("executions: %d", calls.Load())
	}
	var count int64
	if err := connections[0].Model(&model.Game{}).Where("name = ?", "Minecraft").Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("seed count: %d %v", count, err)
	}
	failed := errors.New("fixture")
	if err := RunDataMigration(connections[0], "test_v2", func(tx *gorm.DB) error {
		if err := SetSetting(tx, "test_2", "bad"); err != nil {
			return err
		}
		return failed
	}); !errors.Is(err, failed) {
		t.Fatal(err)
	}
	if GetSetting(connections[1], "test_2") != "" {
		t.Fatal("failed migration retained data")
	}
	if err := RunDataMigration(connections[1], "test_v2", func(tx *gorm.DB) error { return SetSetting(tx, "test_2", "ok") }); err != nil {
		t.Fatal(err)
	}
	if GetSetting(connections[0], "test_2") != "ok" {
		t.Fatal("failed migration left marker")
	}
}

func TestUpgradeQueuePredatingCancellationMetadata(t *testing.T) {
	db := migrationDB(t, filepath.Join(t.TempDir(), "old_queue.db"))
	if err := db.Exec("CREATE TABLE ai_analysis_jobs (id INTEGER PRIMARY KEY, session_id INTEGER NOT NULL, status TEXT NOT NULL)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO ai_analysis_jobs(session_id,status) VALUES(1,'queued'),(1,'queued')").Error; err != nil {
		t.Fatal(err)
	}
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	var jobs []model.AIAnalysisJob
	if err := db.Order("id").Find(&jobs).Error; err != nil || len(jobs) != 2 || jobs[0].Status != "queued" || jobs[1].ErrorKind != "duplicate" || jobs[1].FinishedAt == nil {
		t.Fatalf("bad queue migration: %+v %v", jobs, err)
	}
	if !db.Migrator().HasColumn(&model.AIAnalysisJob{}, "WorkerID") || !db.Migrator().HasIndex(&model.AIAnalysisJob{}, "idx_ai_active_session") {
		t.Fatal("missing queue schema")
	}
}

func TestUpgradeClaimsMissingDraftJobID(t *testing.T) {
	db := migrationDB(t, filepath.Join(t.TempDir(), "before_claim_source.db"))
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	claim := model.UnconfirmedClaimLog{SessionID: 1, DraftID: "draft", GameID: 2}
	if err := db.Create(&claim).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("ALTER TABLE unconfirmed_claim_logs DROP COLUMN draft_job_id").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Where("version >= ?", 3).Delete(&schemaMigration{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	if !db.Migrator().HasColumn(&model.UnconfirmedClaimLog{}, "DraftJobID") {
		t.Fatal("missing draft_job_id")
	}
	var legacy model.UnconfirmedClaimLog
	if err := db.First(&legacy, claim.ID).Error; err != nil || legacy.DraftID != "draft" || legacy.DraftJobID != 0 {
		t.Fatalf("legacy claim changed: %+v, %v", legacy, err)
	}
	now := model.UnconfirmedClaimLog{SessionID: 1, DraftID: "new", GameID: 2, DraftJobID: 39}
	if err := db.Create(&now).Error; err != nil {
		t.Fatal(err)
	}
	var got model.UnconfirmedClaimLog
	if err := db.First(&got, now.ID).Error; err != nil || got.DraftJobID != 39 {
		t.Fatal(got, err)
	}
}

func TestMigrateTaskFinishIndexes(t *testing.T) {
	db := migrationDB(t, filepath.Join(t.TempDir(), "tasks.db"))
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	tasks := []any{&model.AIAnalysisJob{}, &model.SyncTaskRun{}}
	for _, task := range tasks {
		if err := db.Migrator().DropIndex(task, "FinishedAt"); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Where("version >= ?", 4).Delete(&schemaMigration{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	for _, task := range tasks {
		if !db.Migrator().HasIndex(task, "FinishedAt") {
			t.Fatalf("missing index on %T", task)
		}
	}
}

func TestModerationRolesUpgradeOnce(t *testing.T) {
	db := migrationDB(t, filepath.Join(t.TempDir(), "moderation.db"))
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("DELETE FROM schema_migrations WHERE version>=13").Error; err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"moderator_id", "assigned_until", "escalation"} {
		if err := db.Exec("ALTER TABLE feedback_reports DROP COLUMN " + field).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&[]model.Contributor{{UserID: "old", TrustLevel: 3, Reputation: 373}, {UserID: "member", TrustLevel: 2}}).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Contributor{UserID: "new", TrustLevel: model.TrustModerator}).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	var users []model.Contributor
	if err := db.Order("user_id").Find(&users).Error; err != nil || len(users) != 3 || users[0].TrustLevel != 2 || users[1].TrustLevel != 3 || users[2].TrustLevel != 4 || users[2].Reputation != 373 {
		t.Fatalf("roles %+v %v", users, err)
	}
	for _, field := range []string{"ModeratorID", "AssignedUntil", "Escalation"} {
		if !db.Migrator().HasColumn(&model.FeedbackReport{}, field) {
			t.Fatal("missing", field)
		}
	}
}

func TestRecordingGrowthUpgradeDoesNotRetagExistingSessions(t *testing.T) {
	db := migrationDB(t, filepath.Join(t.TempDir(), "growth.db"))
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	sess := model.StreamSession{StreamDate: "2020-01-01", Title: "history"}
	if err := db.Create(&sess).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Migrator().DropIndex(&sess, "LastRecordingGrowthAt"); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("ALTER TABLE stream_sessions DROP COLUMN last_recording_growth_at").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("DELETE FROM schema_migrations WHERE version >= 14").Error; err != nil {
		t.Fatal(err)
	}
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := db.First(&sess, sess.ID).Error; err != nil || sess.LastRecordingGrowthAt != nil || !db.Migrator().HasIndex(&sess, "LastRecordingGrowthAt") {
		t.Fatalf("unexpected growth after upgrade: %+v %v", sess, err)
	}
}
