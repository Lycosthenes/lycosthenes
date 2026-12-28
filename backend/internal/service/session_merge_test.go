package service

import (
	"fmt"
	"strings"
	"testing"

	"biliup-clip/backend/internal/model"

	"gorm.io/gorm"
)

// 三段凌晨回放需要修正直播日和两个非零偏移。split 控制是否拆成多个场次。
func repairFixture(t *testing.T, split bool) (*StreamSyncService, *gorm.DB, *int) {
	t.Helper()
	s, db := setupReconcileTestService(t)
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { conn.Close() })
	if err := db.AutoMigrate(&model.AIAnalysisJob{}); err != nil {
		t.Fatal(err)
	}
	var session model.StreamSession
	for i := 1; i <= 3; i++ {
		if i == 1 || split {
			session = model.StreamSession{StreamDate: "2026-12-17", Title: "original"}
			if err := db.Create(&session).Error; err != nil {
				t.Fatal(err)
			}
		}
		v := model.Video{
			SessionID: session.ID, BVID: fmt.Sprintf("BV%d", i), StreamDate: session.StreamDate,
			SourceType: model.SourceOfficial, Title: fmt.Sprintf("2026年12月17日%02d点场", i), Duration: 3600,
		}
		if err := db.Create(&v).Error; err != nil {
			t.Fatal(err)
		}
	}
	published := 0
	s.SetChangeFeed(NewChangeFeed(db, func(kind Change) {
		if kind != SessionsChanged {
			t.Errorf("unexpected change %q", kind)
		}
		published++
	}))
	return s, db, &published
}

func TestSessionRepairRollback(t *testing.T) {
	for _, tc := range []struct {
		name  string
		split bool
		fault string
	}{
		{"session date", false, "BEFORE UPDATE OF stream_date ON stream_sessions"},
		{"video date", false, "BEFORE UPDATE OF stream_date ON videos"},
		{"second offset", false, "BEFORE UPDATE OF offset_sec ON videos WHEN EXISTS (SELECT 1 FROM videos WHERE offset_sec != 0)"},
		{"merge second offset", true, "BEFORE UPDATE OF offset_sec ON videos WHEN EXISTS (SELECT 1 FROM videos WHERE offset_sec != 0)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db, published := repairFixture(t, tc.split)
			if err := db.Exec("CREATE TRIGGER fail_repair " + tc.fault + " BEGIN SELECT RAISE(ABORT, 'repair fault'); END").Error; err != nil {
				t.Fatal(err)
			}
			merged, offsets, details, err := s.AutoRepairSplitSessions()
			if err == nil || !strings.Contains(err.Error(), "repair fault") || merged != 0 || offsets != 0 || len(details) != 0 || *published != 0 {
				t.Fatalf("repair returned %d %d %v %v, notifications=%d", merged, offsets, details, err, *published)
			}
			var sessions []model.StreamSession
			if err := db.Preload("Videos").Find(&sessions).Error; err != nil {
				t.Fatal(err)
			}
			wantSessions := 1
			if tc.split {
				wantSessions = 3
			}
			if len(sessions) != wantSessions {
				t.Fatalf("got %d sessions", len(sessions))
			}
			for _, sess := range sessions {
				if sess.StreamDate != "2026-12-17" || len(sess.Videos) != 3/wantSessions || sess.Title != "original" {
					t.Fatalf("partial session repair: %+v", sess)
				}
				for _, v := range sess.Videos {
					if v.StreamDate != sess.StreamDate || v.OffsetSec != 0 {
						t.Fatalf("partial video repair: %+v", v)
					}
				}
			}
		})
	}
}

func TestSessionRepairIsIdempotent(t *testing.T) {
	for _, split := range []bool{true, false} {
		s, db, published := repairFixture(t, split)
		wantMerges := 0
		if split {
			wantMerges = 2
		}
		merged, offsets, _, err := s.AutoRepairSplitSessions()
		if err != nil || merged != wantMerges || offsets != 2 || *published != 1 {
			t.Fatalf("repair returned %d %d %v, notifications=%d", merged, offsets, err, *published)
		}
		var videos []model.Video
		if err := db.Order("id").Find(&videos).Error; err != nil || len(videos) != 3 {
			t.Fatalf("%v %v", videos, err)
		}
		for i, v := range videos {
			if v.StreamDate != "2026-12-16" || v.SessionID != videos[0].SessionID || v.OffsetSec != float64(3600*i) {
				t.Fatalf("incorrect timeline: %+v", v)
			}
		}
		merged, offsets, _, err = s.AutoRepairSplitSessions()
		if err != nil || merged != 0 || offsets != 0 || *published != 1 {
			t.Fatalf("second repair returned %d %d %v, notifications=%d", merged, offsets, err, *published)
		}
	}
}

func TestSessionRepairRequiresCounts(t *testing.T) {
	for _, table := range []string{"segments", "ai_analysis_jobs"} {
		t.Run(table, func(t *testing.T) {
			s, db, published := repairFixture(t, true)
			if err := db.Migrator().DropTable(table); err != nil {
				t.Fatal(err)
			}
			merged, offsets, _, err := s.AutoRepairSplitSessions()
			if err == nil || !strings.Contains(err.Error(), table) || merged != 0 || offsets != 0 || *published != 0 {
				t.Fatalf("repair returned %d %d %v, notifications=%d", merged, offsets, err, *published)
			}
		})
	}
}

func TestAutoMergeProtectsLockedVideosAndAIHistory(t *testing.T) {
	for _, scenario := range []string{"locked", "multiple results", "preserve history"} {
		t.Run(scenario, func(t *testing.T) {
			s, db, events := repairFixture(t, true)
			if scenario == "locked" {
				if err := db.Model(&model.Video{}).Where("id = ?", 2).Update("sync_status", model.VideoSyncLocked).Error; err != nil {
					t.Fatal(err)
				}
			}
			otherStatus := "failed"
			if scenario == "multiple results" {
				otherStatus = "done"
			}
			jobs := []model.AIAnalysisJob{{SessionID: 1, Status: "done", DraftsJSON: "[]"}, {SessionID: 2, Status: otherStatus}}
			if err := db.Create(&jobs).Error; err != nil {
				t.Fatal(err)
			}
			n, _, details, err := s.AutoRepairSplitSessions()
			if err != nil || len(details) == 0 {
				t.Fatal(err, details)
			}
			var got []model.AIAnalysisJob
			if err := db.Order("id").Find(&got).Error; err != nil || len(got) != 2 || got[1].Status != otherStatus || !got[1].UpdatedAt.Equal(jobs[1].UpdatedAt) {
				t.Fatalf("history changed: %+v %v", got, err)
			}
			if scenario == "preserve history" {
				if n != 2 || *events != 1 || got[1].SessionID != got[0].SessionID {
					t.Fatal(n, *events, got)
				}
			} else if n != 0 || *events != 0 || got[1].SessionID != 2 {
				t.Fatal(n, *events, got)
			}
		})
	}
}
