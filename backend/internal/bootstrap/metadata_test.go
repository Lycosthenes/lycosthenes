package bootstrap

import (
	"path/filepath"
	"testing"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/database"
	"biliup-clip/backend/internal/model"
)

func metadataRuntime(t *testing.T, force bool) *Runtime {
	t.Helper()
	rt, err := InitRuntime(Options{ForceVideoRepair: force})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := rt.DB.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return rt
}

func TestMetadataRepairOnChangeAndExplicitRetry(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("SQLITE_PATH", filepath.Join(t.TempDir(), "shared.db"))
	t.Setenv("TARGET_UP_MID", "111")
	t.Setenv("BACKUP_SOURCES_JSON", "[]")
	rt := metadataRuntime(t, false)
	sc := config.SourcesConfig{TargetUPMID: 111, BackupSources: []config.BackupSourceConfig{{MID: 222}}}
	if err := SaveSourcesConfig(rt.DB, rt.Config, sc); err != nil {
		t.Fatal(err)
	}
	videos := []model.Video{
		{BVID: "BVcustom", OwnerMID: 222, SourceType: model.SourceThirdParty, Variant: model.VariantDanmaku, Title: "raw capture"},
		{BVID: "BVlocked", OwnerMID: 222, SourceType: model.SourceThirdParty, Variant: model.VariantDanmaku, Title: "raw capture", SyncStatus: model.VideoSyncLocked},
		{BVID: "BVofficial", OwnerMID: 111, SourceType: model.SourceThirdParty, Variant: model.VariantDanmaku},
	}
	if err := rt.DB.Create(&videos).Error; err != nil {
		t.Fatal(err)
	}
	check := func(index int, variant string, linked bool) {
		t.Helper()
		var got model.Video
		if err := rt.DB.First(&got, videos[index].ID).Error; err != nil {
			t.Fatal(err)
		}
		if got.Variant != variant || (got.SessionID > 0) != linked {
			t.Fatalf("%s: variant=%s session=%d", got.BVID, got.Variant, got.SessionID)
		}
	}

	// 名称、展示排序及无关正则不应触发录像归属扫描。
	sc.TargetUPName = "demo"
	sc.BackupSources[0].Priority = 20
	sc.BackupSources[0].TitleRules.GameExtractRegex = "(game)"
	if err := SaveSourcesConfig(rt.DB, rt.Config, sc); err != nil {
		t.Fatal(err)
	}
	metadataRuntime(t, false)
	check(2, model.VariantDanmaku, false)

	sc.BackupSources[0].TitleRules.VariantCleanRegex = "^raw"
	if err := SaveSourcesConfig(rt.DB, rt.Config, sc); err != nil {
		t.Fatal(err)
	}
	check(0, model.VariantClean, false)
	check(1, model.VariantDanmaku, false)
	check(2, model.VariantDanmaku, false)

	// 已更新来源与其修复标记必须和录像更新一起回滚，内存继续使用上次成功保存的规则。
	before := database.GetSetting(rt.DB, SettingKeySourcesConfig)
	if err := rt.DB.Exec("CREATE TRIGGER reject_variant BEFORE UPDATE OF variant ON videos BEGIN SELECT RAISE(ABORT,'injected failure'); END").Error; err != nil {
		t.Fatal(err)
	}
	sc.BackupSources[0].TitleRules.VariantCleanRegex = ""
	if err := SaveSourcesConfig(rt.DB, rt.Config, sc); err == nil {
		t.Fatal("configuration accepted after failed repair")
	}
	if database.GetSetting(rt.DB, SettingKeySourcesConfig) != before || rt.Config.SnapshotSourcesConfig().BackupSources[0].TitleRules.VariantCleanRegex != "^raw" {
		t.Fatal("config updated despite rollback")
	}
	if err := rt.DB.Exec("DROP TRIGGER reject_variant").Error; err != nil {
		t.Fatal(err)
	}
	if err := SaveSourcesConfig(rt.DB, rt.Config, sc); err != nil {
		t.Fatal(err)
	}
	check(0, model.VariantDanmaku, false)

	metadataRuntime(t, true)
	check(0, model.VariantDanmaku, true)
	check(1, model.VariantDanmaku, false)
	check(2, model.VariantOfficial, true)
	sc.TargetUPMID = 222
	if err := SaveSourcesConfig(rt.DB, rt.Config, sc); err != nil {
		t.Fatal(err)
	}
	check(0, model.VariantOfficial, true)
	check(1, model.VariantDanmaku, false)
	check(2, model.VariantDanmaku, true)
}
