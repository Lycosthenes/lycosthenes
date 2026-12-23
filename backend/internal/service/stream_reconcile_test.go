package service

import (
	"context"
	"testing"
	"time"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/bilibili"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupReconcileTestService(t *testing.T) (*StreamSyncService, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open memory sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&model.StreamSession{},
		&model.Video{},
		&model.VideoPart{},
		&model.Segment{},
		&model.AppSetting{},
	); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	cfg := &config.Config{
		TargetUPMID:  13046,
		BackupUPMID:  1957464,
		BackupUPName: "Cyan_Rose_Sea",
	}
	svc := NewStreamSyncService(cfg, db, bilibili.NewClient(""), nil)
	return svc, db
}

func makeTestView(bvid, title string, pub time.Time, pages []struct {
	CID      int64
	Page     int
	Part     string
	Duration int
}) *bilibili.VideoViewData {
	v := &bilibili.VideoViewData{
		BVID:    bvid,
		AID:     10001,
		Title:   title,
		PubDate: pub.Unix(),
		Videos:  len(pages),
	}
	v.Owner.MID = 1957464
	v.Owner.Name = "Cyan_Rose_Sea"
	for _, p := range pages {
		v.Duration += p.Duration
		v.Pages = append(v.Pages, struct {
			CID      int64  `json:"cid"`
			Page     int    `json:"page"`
			Part     string `json:"part"`
			Duration int    `json:"duration"`
		}{
			CID:      p.CID,
			Page:     p.Page,
			Part:     p.Part,
			Duration: p.Duration,
		})
	}
	return v
}

func TestDiffAndSyncExistingVideoPreservesSessionAndVideoshot(t *testing.T) {
	svc, db := setupReconcileTestService(t)

	// 人工归并好的目标场次（特意设为与标题日期不同，验证 PreserveSession 不会挪场次）
	sess := model.StreamSession{ID: 88, StreamDate: "2026-12-18", Title: "人工合并场次"}
	db.Create(&sess)

	vid := model.Video{
		SessionID:  sess.ID,
		BVID:       "BV1TESTPART01",
		Title:      "【直播录像】【少年Pi】261218",
		SourceType: model.SourceThirdParty,
		Variant:    model.VariantClean,
		Duration:   1804,
		OffsetSec:  120,
		StreamDate: "2026-12-18",
		SyncStatus: model.VideoSyncSettled,
	}
	db.Create(&vid)
	db.Create(&model.VideoPart{
		VideoID:       vid.ID,
		BVID:          vid.BVID,
		CID:           1001,
		Page:          1,
		PartTitle:     "261218_173611_024_P1",
		Duration:      1804,
		VideoshotJSON: `{"image":["https://cached.example/p1.jpg"]}`,
	})
	// 塞入一个已被 B站删除的孤立旧分P
	db.Create(&model.VideoPart{
		VideoID:   vid.ID,
		BVID:      vid.BVID,
		CID:       9999,
		Page:      2,
		PartTitle: "stale-part",
		Duration:  500,
	})

	// 1. 构造 medialist 返回的新分P列表（含 P1 保留 + P2 新 CID + P3 新增）
	item := makeTestView(vid.BVID, vid.Title, time.Date(2026, 12, 18, 22, 0, 0, 0, cstLocation), []struct {
		CID      int64
		Page     int
		Part     string
		Duration int
	}{
		{CID: 1001, Page: 1, Part: "261218_173611_024_P1", Duration: 1804},
		{CID: 1002, Page: 2, Part: "261218_180610_388_P2", Duration: 1804},
		{CID: 1003, Page: 3, Part: "261218_183613_458_P3", Duration: 1804},
	})

	updated, reason := svc.diffAndSyncExistingVideoFromItem(context.Background(), &vid, item, model.SourceThirdParty, "")
	if !updated || reason == "" {
		t.Fatalf("expected diff update when parts changed, got updated=%v reason=%q", updated, reason)
	}

	var refreshed model.Video
	db.Preload("Parts").First(&refreshed, vid.ID)
	if refreshed.SessionID != 88 {
		t.Fatalf("PreserveSession violated: expected session_id=88, got %d", refreshed.SessionID)
	}
	if refreshed.OffsetSec != 120 {
		t.Fatalf("OffsetSec violated: expected 120, got %.1f", refreshed.OffsetSec)
	}
	if len(refreshed.Parts) != 3 || refreshed.Duration != 5412 {
		t.Fatalf("expected 3 parts & 5412s, got %d parts & %ds", len(refreshed.Parts), refreshed.Duration)
	}
	// 校验 P1 的 videoshot_json 完整保留，且孤立旧 CID 9999 已被清除
	for _, p := range refreshed.Parts {
		if p.CID == 9999 {
			t.Fatalf("stale CID 9999 should have been pruned")
		}
		if p.CID == 1001 && p.VideoshotJSON == "" {
			t.Fatalf("existing videoshot_json on CID 1001 was lost")
		}
	}

	// 2. 再次以完全相同数据运行 Diff（将其置为 settled）：应当零写库返回 updated=false
	db.Model(&model.Video{}).Where("id = ?", vid.ID).Update("sync_status", model.VideoSyncSettled)
	db.First(&refreshed, vid.ID)
	updated2, _ := svc.diffAndSyncExistingVideoFromItem(context.Background(), &refreshed, item, model.SourceThirdParty, "")
	if updated2 {
		t.Fatalf("expected no-op on identical settled video")
	}

	// 3. 人工 locked 视频即使外部返回新分P也必须严格跳过
	db.Model(&model.Video{}).Where("id = ?", vid.ID).Update("sync_status", model.VideoSyncLocked)
	db.First(&refreshed, vid.ID)
	itemMore := makeTestView(vid.BVID, "Modified Title", time.Now(), []struct {
		CID      int64
		Page     int
		Part     string
		Duration int
	}{
		{CID: 1001, Page: 1, Part: "P1", Duration: 1804},
		{CID: 1002, Page: 2, Part: "P2", Duration: 1804},
		{CID: 1003, Page: 3, Part: "P3", Duration: 1804},
		{CID: 1004, Page: 4, Part: "P4", Duration: 1804},
	})
	updatedLocked, whyLocked := svc.diffAndSyncExistingVideoFromItem(context.Background(), &refreshed, itemMore, model.SourceThirdParty, "")
	if updatedLocked || whyLocked != "locked" {
		t.Fatalf("expected locked video to be skipped, got updated=%v reason=%q", updatedLocked, whyLocked)
	}
}
