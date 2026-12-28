package database

import (
	"testing"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestStartupPreservesRecordingVariants(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Video{}); err != nil {
		t.Fatal(err)
	}
	videos := []model.Video{
		{BVID: "BVcustom", OwnerMID: 2, SourceType: model.SourceThirdParty, Title: "custom", Variant: model.VariantClean},
		{BVID: "BVparts", OwnerMID: 3, SourceType: model.SourceThirdParty, Title: "no label", Variant: model.VariantDanmaku},
		{BVID: "BVlocked", OwnerMID: 1, SourceType: model.SourceThirdParty, Variant: model.VariantClean, SyncStatus: model.VideoSyncLocked},
		{BVID: "BVlegacy", OwnerMID: 2, SourceType: model.SourceOfficial, Title: "无弹幕纯净流", Variant: model.VariantOfficial},
	}
	if err := db.Create(&videos).Error; err != nil {
		t.Fatal(err)
	}
	fixVideoSourceOwnership(db, &config.Config{
		TargetUPMID:   1,
		BackupSources: []config.BackupSourceConfig{{MID: 3, VariantMode: "default_clean"}},
	})
	for i, want := range []string{model.VariantClean, model.VariantDanmaku, model.VariantClean, model.VariantClean} {
		var got model.Video
		if err := db.First(&got, videos[i].ID).Error; err != nil {
			t.Fatal(err)
		}
		if got.Variant != want || got.SourceType != model.SourceThirdParty {
			t.Errorf("%s: got %s/%s, want third_party/%s", got.BVID, got.SourceType, got.Variant, want)
		}
	}
}
