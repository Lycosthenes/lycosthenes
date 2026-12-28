package bootstrap

import (
	"path/filepath"
	"testing"

	"biliup-clip/backend/internal/database"
	"biliup-clip/backend/internal/model"
)

func TestSettingsDoNotOverwriteConcurrentStartup(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("SQLITE_PATH", filepath.Join(t.TempDir(), "shared.db"))
	a, b := metadataRuntime(t, false), metadataRuntime(t, false)
	type result struct {
		value   string
		created bool
		err     error
	}
	out := make(chan result, 2)
	for _, rt := range []*Runtime{a, b} {
		go func() {
			v, created, err := loadOrGenerateSetting(rt.DB, "test_setting", "", "prefix-")
			out <- result{v, created, err}
		}()
	}
	first, second := <-out, <-out
	if first.err != nil || second.err != nil || first.created == second.created || first.value == "" || first.value != second.value {
		t.Fatal("startup settings inconsistent", first.err, second.err)
	}
	if v, created, err := loadOrGenerateSetting(a.DB, "test_setting", " override ", ""); err != nil || created || v != "override" || database.GetSetting(a.DB, "test_setting") != first.value {
		t.Fatal("override changed persistent value", err)
	}
	if err := a.DB.Exec("CREATE TRIGGER no_settings BEFORE INSERT ON app_settings BEGIN SELECT RAISE(ABORT,'failed'); END").Error; err != nil {
		t.Fatal(err)
	}
	if v, created, err := loadOrGenerateSetting(a.DB, "other", "", ""); err == nil || created || v != "" {
		t.Fatal("returned a nonpersistent value")
	}
}

func TestApplicationBackfillIsVersioned(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("SQLITE_PATH", filepath.Join(t.TempDir(), "app.db"))
	t.Setenv("CACHE_DIR", t.TempDir())
	t.Setenv("ADMIN_TOKEN", "test-token")
	rt := metadataRuntime(t, false)
	if database.GetSetting(rt.DB, "ip_hash_salt") != "" {
		t.Fatal("CLI initialized web settings")
	}
	app, err := NewApplication(rt)
	if err != nil {
		t.Fatal(err)
	}
	db := rt.DB
	if err := db.Migrator().DropTable(&model.Segment{}); err != nil {
		t.Fatal(err)
	}
	next, err := NewApplication(rt)
	if err != nil || next.AdminToken != "test-token" || app.IPHashSalt == "" || app.IPHashSalt != next.IPHashSalt {
		t.Fatal("startup repeated the backfill or changed settings", err)
	}
}
