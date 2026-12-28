package bootstrap

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/database"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.AppSetting{}); err != nil {
		t.Fatalf("migrate app_settings: %v", err)
	}
	return db
}

func TestLoadPersistedSourcesConfig(t *testing.T) {
	db := openTestDB(t)
	cfg := &config.Config{
		TargetUPMID:  100,
		TargetUPName: "EnvUP",
	}

	raw := `{"target_up_mid": 99999, "target_up_name": "DBUP", "backup_sources": [{"mid": 777, "name": "BackupA", "short_name": "BA", "enabled": true}]}`
	if err := database.SetSetting(db, SettingKeySourcesConfig, raw); err != nil {
		t.Fatalf("set setting: %v", err)
	}

	LoadPersistedSourcesConfig(db, cfg)
	snap := cfg.SnapshotRuntimeSources()
	if snap.TargetUPMID != 99999 || snap.TargetUPName != "DBUP" {
		t.Fatalf("expected persisted target UP, got %+v", snap)
	}
	if len(snap.BackupSources) != 1 || snap.BackupSources[0].MID != 777 {
		t.Fatalf("expected persisted backup source, got %+v", snap.BackupSources)
	}
}

func TestResolveBiliCookiePrefersDB(t *testing.T) {
	db := openTestDB(t)
	cfg := &config.Config{BiliCookie: "ENV_COOKIE"}

	cookie, fromDB := ResolveBiliCookie(db, cfg)
	if cookie != "ENV_COOKIE" || fromDB {
		t.Fatalf("expected env fallback, got %q fromDB=%v", cookie, fromDB)
	}

	if err := database.SetSetting(db, SettingKeyBiliCookie, "DB_COOKIE"); err != nil {
		t.Fatalf("set cookie: %v", err)
	}
	cookie, fromDB = ResolveBiliCookie(db, cfg)
	if cookie != "DB_COOKIE" || !fromDB {
		t.Fatalf("expected db cookie, got %q fromDB=%v", cookie, fromDB)
	}
}

func TestLoadDotEnvDoesNotOverrideExistingEnv(t *testing.T) {
	dir := t.TempDir()
	envFile := filepath.Join(dir, ".env")
	content := "# comment\nBOOTSTRAP_TEST_A=\"from_file\"\nBOOTSTRAP_TEST_B='keep_env'\n"
	if err := os.WriteFile(envFile, []byte(content), 0644); err != nil {
		t.Fatalf("write env: %v", err)
	}

	t.Setenv("BOOTSTRAP_TEST_A", "")
	t.Setenv("BOOTSTRAP_TEST_B", "already_set")
	os.Unsetenv("BOOTSTRAP_TEST_A")

	LoadDotEnv(envFile)
	t.Cleanup(func() { os.Unsetenv("BOOTSTRAP_TEST_A") })

	if got := os.Getenv("BOOTSTRAP_TEST_A"); got != "from_file" {
		t.Fatalf("expected BOOTSTRAP_TEST_A=from_file, got %q", got)
	}
	if got := os.Getenv("BOOTSTRAP_TEST_B"); got != "already_set" {
		t.Fatalf("expected BOOTSTRAP_TEST_B=already_set, got %q", got)
	}
}

func TestInitRuntimeRepairsAfterLoadingSources(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("TARGET_UP_MID", "111")
	t.Setenv("SQLITE_PATH", filepath.Join(t.TempDir(), "startup.db"))
	db, err := database.Init(config.Load())
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	sess := model.StreamSession{StreamDate: "2026-12-17", Title: "live"}
	if err := db.Create(&sess).Error; err != nil {
		t.Fatal(err)
	}
	videos := []model.Video{
		{BVID: "official", SessionID: sess.ID, OwnerMID: 222, SourceType: model.SourceThirdParty, Variant: model.VariantClean},
		{BVID: "backup", SessionID: sess.ID, OwnerMID: 111, SourceType: model.SourceOfficial, Variant: model.VariantOfficial, Title: "raw replay"},
		{BVID: "locked", SessionID: sess.ID, OwnerMID: 111, SourceType: model.SourceOfficial, Variant: model.VariantOfficial, SyncStatus: model.VideoSyncLocked},
	}
	if err := db.Create(&videos).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.SetSetting(db, SettingKeySourcesConfig, `{"target_up_mid":222,"backup_sources":[{"mid":111,"title_rules":{"variant_clean_regex":"^raw"}}]}`); err != nil {
		t.Fatal(err)
	}
	rt, err := InitRuntime(Options{})
	if err != nil {
		t.Fatal(err)
	}
	rtConn, err := rt.DB.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer rtConn.Close()
	for i, want := range []string{model.VariantOfficial, model.VariantClean, model.VariantOfficial} {
		var v model.Video
		if err := rt.DB.First(&v, videos[i].ID).Error; err != nil {
			t.Fatal(err)
		}
		if v.Variant != want || (v.SourceType == model.SourceOfficial) != (want == model.VariantOfficial) {
			t.Errorf("%s: got %s/%s, want %s", v.BVID, v.SourceType, v.Variant, want)
		}
	}
}

func TestInvalidPersistedSourcesBlockRepair(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("TARGET_UP_MID", "111")
	t.Setenv("SQLITE_PATH", filepath.Join(t.TempDir(), "invalid.db"))
	db, err := database.Init(config.Load())
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	v := model.Video{BVID: "BVOriginal", OwnerMID: 222, SourceType: model.SourceOfficial, Variant: model.VariantOfficial}
	if err := db.Create(&v).Error; err != nil {
		t.Fatal(err)
	}
	if err := database.SetSetting(db, SettingKeySourcesConfig, `{"target_up_mid":`); err != nil {
		t.Fatal(err)
	}
	if _, err := InitRuntime(Options{}); err == nil {
		t.Fatal("expected invalid source config error")
	}
	var got model.Video
	if err := db.First(&got, v.ID).Error; err != nil || got.SessionID != 0 || got.SourceType != model.SourceOfficial {
		t.Fatalf("startup modified video: %+v, %v", got, err)
	}
}

func TestCLIInitializationLeavesLiveWorkersAlone(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("SQLITE_PATH", filepath.Join(t.TempDir(), "shared.db"))
	t.Setenv("TARGET_UP_MID", "222")
	open := func(direct bool) *Runtime {
		rt, err := InitRuntime(Options{ForceDirectBili: direct})
		if err != nil {
			t.Fatal(err)
		}
		conn, err := rt.DB.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		_ = service.NewAIAutoTagService(rt.Config, rt.DB, nil, nil, rt.ConsensusSvc)
		return rt
	}
	srv := open(false)
	now := time.Now().UTC()
	until := now.Add(time.Minute)
	ai := model.AIAnalysisJob{SessionID: 1, Status: "running", WorkerID: "server", HeartbeatAt: &now, LeaseUntil: &until}
	run := model.SyncTaskRun{Kind: "latest", Status: "running", StartedAt: now, WorkerID: "server", HeartbeatAt: &now, LeaseUntil: &until}
	locked := model.Video{BVID: "BVlocked", OwnerMID: 222, SessionID: 1, SourceType: model.SourceThirdParty, Variant: model.VariantClean, SyncStatus: model.VideoSyncLocked}
	for _, row := range []any{&ai, &run, &locked} {
		if err := srv.DB.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	cli := open(true)
	var j model.AIAnalysisJob
	var r model.SyncTaskRun
	var v model.Video
	if err := cli.DB.First(&j, ai.ID).Error; err != nil || j.Status != "running" || j.WorkerID != "server" || j.LeaseUntil == nil || !j.LeaseUntil.Equal(until) {
		t.Errorf("AI changed at CLI startup: %+v %v", j, err)
	}
	if err := cli.DB.First(&r, run.ID).Error; err != nil || r.Status != "running" || r.WorkerID != "server" || r.LeaseUntil == nil || !r.LeaseUntil.Equal(until) {
		t.Errorf("sync changed at CLI startup: %+v %v", r, err)
	}
	if err := cli.DB.First(&v, locked.ID).Error; err != nil || v.SourceType != model.SourceThirdParty || v.Variant != model.VariantClean || v.SyncStatus != model.VideoSyncLocked {
		t.Errorf("locked video changed: %+v %v", v, err)
	}
}
