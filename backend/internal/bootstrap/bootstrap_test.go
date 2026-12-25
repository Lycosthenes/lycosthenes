package bootstrap

import (
	"os"
	"path/filepath"
	"testing"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/database"
	"biliup-clip/backend/internal/model"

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
