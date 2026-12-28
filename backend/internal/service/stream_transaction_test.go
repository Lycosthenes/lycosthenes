package service

import (
	"context"
	"testing"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/bilibili"

	"gorm.io/gorm"
)

func syncFixture(t *testing.T) (*StreamSyncService, *gorm.DB, model.Video, *bilibili.VideoViewData) {
	t.Helper()
	s, db := setupReconcileTestService(t)
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { conn.Close() })
	s.consensus = NewConsensusService(db)
	sess := model.StreamSession{StreamDate: "2026-12-17", Title: "original"}
	if err := db.Create(&sess).Error; err != nil {
		t.Fatal(err)
	}
	v := model.Video{SessionID: sess.ID, BVID: "BVSample", Title: "old", Duration: 180, SourceType: model.SourceThirdParty, StreamDate: sess.StreamDate,
		Parts: []model.VideoPart{{BVID: "BVSample", CID: 1001, Page: 1, PartTitle: "old P1", Duration: 180, VideoshotJSON: "cached"}},
	}
	if err := db.Create(&v).Error; err != nil {
		t.Fatal(err)
	}
	s.consensus.cache.Store(sess.ID, cachedSegments{})
	view := makeTestView(v.BVID, "new 261217", time.Date(2026, 12, 17, 21, 0, 0, 0, cstLocation), []struct {
		CID      int64
		Page     int
		Part     string
		Duration int
	}{{1002, 1, "P1", 300}, {1003, 2, "P2", 120}})
	return s, db, v, view
}

func TestVideoSyncRollback(t *testing.T) {
	for _, tc := range []struct{ name, fault, action string }{
		{"insert", "BEFORE INSERT ON video_parts WHEN NEW.cid=1003", "ABORT,'sync failure'"},
		{"delete", "BEFORE DELETE ON video_parts WHEN OLD.cid=1001", "ABORT,'sync failure'"},
		{"video", "BEFORE UPDATE ON videos", "ABORT,'sync failure'"},
		{"no video updated", "BEFORE UPDATE ON videos", "IGNORE"},
		{"old CID retained", "BEFORE DELETE ON video_parts", "IGNORE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db, v, view := syncFixture(t)
			if err := db.Exec("CREATE TRIGGER fail_sync " + tc.fault + " BEGIN SELECT RAISE(" + tc.action + "); END").Error; err != nil {
				t.Fatal(err)
			}
			_, err := s.UpsertVideoFromView(context.Background(), view, UpsertVideoOpts{ForceNewStream: true})
			if err == nil {
				t.Error("expected write failure")
			}
			var got model.Video
			if err := db.Preload("Parts").First(&got, v.ID).Error; err != nil {
				t.Fatal(err)
			}
			if got.SessionID != v.SessionID || got.Title != v.Title || got.Duration != v.Duration || len(got.Parts) != 1 || got.Parts[0].CID != 1001 || got.Parts[0].VideoshotJSON != "cached" {
				t.Errorf("partial update persisted: %+v", got)
			}
			var count int64
			if err := db.Model(&model.StreamSession{}).Count(&count).Error; err != nil || count != 1 {
				t.Errorf("session not rolled back: %d, %v", count, err)
			}
			if _, ok := s.consensus.cache.Load(v.SessionID); !ok {
				t.Error("rollback invalidated old session")
			}
		})
	}
}

func TestVideoSyncRejectsIncompleteParts(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*bilibili.VideoViewData)
	}{
		{"truncated", func(v *bilibili.VideoViewData) { v.Pages = v.Pages[:1] }},
		{"missing CID", func(v *bilibili.VideoViewData) { v.Pages[1].CID = 0 }},
		{"duplicate", func(v *bilibili.VideoViewData) { v.Pages[1].CID = v.Pages[0].CID }},
		{"gap", func(v *bilibili.VideoViewData) { v.Pages[1].Page = 3 }},
		{"short list", func(v *bilibili.VideoViewData) { v.Pages = v.Pages[:1]; v.Videos = 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db, v, view := syncFixture(t)
			tc.change(view)
			if _, err := s.UpsertVideoFromView(context.Background(), view, UpsertVideoOpts{}); err == nil {
				t.Fatal("accepted incomplete part list")
			}
			var got model.Video
			if err := db.Preload("Parts").First(&got, v.ID).Error; err != nil || got.Duration != v.Duration || len(got.Parts) != 1 || got.Parts[0].CID != 1001 {
				t.Fatalf("video changed: %+v, %v", got, err)
			}
		})
	}
}

func TestVideoSyncMoveAndRepeat(t *testing.T) {
	s, db, v, view := syncFixture(t)
	dest := model.StreamSession{StreamDate: "2026-12-18", Title: "destination"}
	if err := db.Create(&dest).Error; err != nil {
		t.Fatal(err)
	}
	view.Pages[0].CID = 1001
	s.consensus.cache.Store(dest.ID, cachedSegments{})
	for range 2 {
		got, err := s.UpsertVideoFromView(context.Background(), view, UpsertVideoOpts{SessionID: dest.ID})
		if err != nil {
			t.Fatal(err)
		}
		if got.SessionID != dest.ID || len(got.Parts) != 2 || got.Parts[0].VideoshotJSON != "cached" || got.Parts[0].PartTitle != "P1" || got.Parts[1].StartOffset != 300 {
			t.Fatalf("incorrect upsert: %+v", got)
		}
	}
	for _, id := range []uint{v.SessionID, dest.ID} {
		if _, ok := s.consensus.cache.Load(id); ok {
			t.Errorf("stale cache for %d", id)
		}
	}
}

func TestVideoSyncForeignCID(t *testing.T) {
	s, db, v, view := syncFixture(t)
	view.BVID = "BVnew"
	view.Pages[1].CID = 1001
	if _, err := s.UpsertVideoFromView(context.Background(), view, UpsertVideoOpts{}); err == nil {
		t.Fatal("foreign CID was accepted")
	}
	var parts []model.VideoPart
	if err := db.Find(&parts).Error; err != nil || len(parts) != 1 || parts[0].VideoID != v.ID || parts[0].VideoshotJSON != "cached" {
		t.Fatalf("foreign CID modified: %+v, %v", parts, err)
	}
}

func TestVideoSyncOffsetFailure(t *testing.T) {
	s, db, v, view := syncFixture(t)
	if err := db.Model(&v).Update("variant", model.VariantDanmaku).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TRIGGER fail_offset BEFORE UPDATE OF offset_sec ON videos BEGIN SELECT RAISE(ABORT,'offset failure'); END").Error; err != nil {
		t.Fatal(err)
	}
	view.BVID = "BVnext"
	if err := db.Model(&v).Update("owner_mid", view.Owner.MID).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertVideoFromView(context.Background(), view, UpsertVideoOpts{SessionID: v.SessionID}); err == nil {
		t.Fatal("missing offset error")
	}
	var count int64
	if err := db.Model(&model.Video{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatal("video not rolled back", count, err)
	}
}

func TestListedVideoReportsWriteFailure(t *testing.T) {
	s, db, _, view := syncFixture(t)
	if err := db.Exec("CREATE TRIGGER fail_list_sync BEFORE INSERT ON video_parts BEGIN SELECT RAISE(ABORT,'sync failure'); END").Error; err != nil {
		t.Fatal(err)
	}
	for _, bv := range []string{"BVSample", "BVNew"} {
		view.BVID = bv
		change, err := s.syncListedVideo(context.Background(), view, model.SourceThirdParty, "")
		if err == nil || change.imported || change.updated {
			t.Fatalf("%s: %+v, %v", bv, change, err)
		}
	}
}
