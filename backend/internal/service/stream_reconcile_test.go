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

	change, err := svc.syncListedVideo(context.Background(), item, model.SourceThirdParty, "")
	if err != nil || !change.updated || change.reason == "" {
		t.Fatalf("expected diff update when parts changed: %+v, %v", change, err)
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
	change, err = svc.syncListedVideo(context.Background(), item, model.SourceThirdParty, "")
	if err != nil || change.updated || change.imported {
		t.Fatalf("expected no-op on identical settled video: %+v, %v", change, err)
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
	change, err = svc.syncListedVideo(context.Background(), itemMore, model.SourceThirdParty, "")
	if err != nil || change.updated || !change.locked {
		t.Fatalf("expected locked video to be skipped: %+v, %v", change, err)
	}
}

func TestGrowthMarkerOnlyAdvancesOnNewRecordingContent(t *testing.T) {
	svc, db := setupReconcileTestService(t)
	now := time.Now().In(cstLocation)
	// 用最近的分 P 时钟覆盖跨午夜入库。
	pub := now.Add(-15 * time.Minute)
	view := makeTestView("BVgrowth", "录像", pub, []struct {
		CID      int64
		Page     int
		Part     string
		Duration int
	}{
		{9901, 1, pub.Format("060102_150405") + "_000_直播", 600},
	})
	save := func() model.StreamSession {
		t.Helper()
		v, err := svc.UpsertVideoFromView(context.Background(), view, UpsertVideoOpts{SourceType: model.SourceThirdParty})
		if err != nil {
			t.Fatal(err)
		}
		var s model.StreamSession
		if err := db.First(&s, v.SessionID).Error; err != nil {
			t.Fatal(err)
		}
		if s.LastRecordingGrowthAt == nil || v.SyncStatus != model.VideoSyncUpdating {
			t.Fatalf("missing growth: %+v, %s", s, v.SyncStatus)
		}
		return s
	}
	first := save()
	view.Title = "更正标题"
	same := save()
	if !sameRecordingGrowth(&first, &same) {
		t.Fatal("routine refresh triggered reanalysis")
	}
	view.Duration += 31
	view.Pages[0].Duration += 31
	next := save()
	if !next.LastRecordingGrowthAt.After(*same.LastRecordingGrowthAt) {
		t.Fatal("duration growth missed")
	}
	part := view.Pages[0]
	part.Page, part.CID = 2, 9902
	view.Pages = append(view.Pages, part)
	view.Videos++
	parts := save()
	if !parts.LastRecordingGrowthAt.After(*next.LastRecordingGrowthAt) {
		t.Fatal("new part missed")
	}
}
