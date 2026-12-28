package service

import (
	"context"
	"strings"
	"testing"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
)

func TestSyncCursorsAdvanceAfterPersistence(t *testing.T) {
	s, db, _, _ := syncFixture(t)
	src := s.effectiveBackupSources()[0]
	if err := db.Exec("CREATE TRIGGER fail_cursor BEFORE INSERT ON app_settings BEGIN SELECT RAISE(ABORT,'cursor fault'); END").Error; err != nil {
		t.Fatal(err)
	}
	if err := s.advanceOfficialCursor("older", 100, false); err == nil {
		t.Fatal("official cursor error ignored")
	}
	if err := s.advanceBackupCursor("older", src, src.MID, 200, false); err == nil {
		t.Fatal("backup cursor error ignored")
	}
	if s.officialCursorOID != 0 || s.backupCursorOID != 0 || s.backupCursors[src.MID] != 0 || !s.officialHasMore || !s.backupHasMoreMap[src.MID] {
		t.Fatal("in-memory progress advanced on failure")
	}
	if err := db.Exec("DROP TRIGGER fail_cursor").Error; err != nil {
		t.Fatal(err)
	}
	if err := s.advanceOfficialCursor("older", 100, false); err != nil {
		t.Fatal(err)
	}
	if err := s.advanceBackupCursor("older", src, src.MID, 200, false); err != nil {
		t.Fatal(err)
	}
	other := NewStreamSyncService(s.cfg, db, nil, nil)
	if other.officialCursorOID != 100 || other.backupCursors[src.MID] != 200 || s.backupCursorOID != 200 {
		t.Fatal("persisted cursors differ after restart")
	}
}

func TestFullReconcileProgressIsAtomic(t *testing.T) {
	for _, fault := range []string{
		"BEFORE INSERT ON app_settings WHEN NEW.key = 'sync_last_full_reconcile_at'",
		"BEFORE UPDATE ON sync_task_runs WHEN NEW.status = 'done'",
	} {
		t.Run(fault, func(t *testing.T) {
			s, db, _, _ := syncFixture(t)
			s.cfg = &config.Config{} // No network sources.
			if err := db.AutoMigrate(&model.SyncTaskRun{}); err != nil {
				t.Fatal(err)
			}
			if err := db.Exec("CREATE TRIGGER fail_progress " + fault + " BEGIN SELECT RAISE(ABORT,'progress fault'); END").Error; err != nil {
				t.Fatal(err)
			}
			res, err := s.ReconcileStreams(context.Background(), ReconcileOpts{Scope: "full"})
			if err == nil || !strings.Contains(err.Error(), "progress fault") || len(res.Errors) == 0 {
				t.Fatalf("expected progress fault: %+v, %v", res, err)
			}
			if runs, err := s.ListSyncTaskRuns(1); err != nil || len(runs) != 1 || runs[0].Status != "failed" || !strings.Contains(runs[0].ErrorMsg, "progress fault") {
				t.Fatalf("unexpected task log after failure: %+v", runs)
			}
			if s.lastFullReconcileAt != nil || NewStreamSyncService(s.cfg, db, nil, nil).lastFullReconcileAt != nil || s.running {
				t.Fatal("failed full reconcile advanced schedule")
			}
			if err := db.Exec("DROP TRIGGER fail_progress").Error; err != nil {
				t.Fatal(err)
			}
			if _, err := s.ReconcileStreams(context.Background(), ReconcileOpts{Scope: "full"}); err != nil {
				t.Fatal(err)
			}
			if s.lastFullReconcileAt == nil || NewStreamSyncService(s.cfg, db, nil, nil).lastFullReconcileAt == nil {
				t.Fatal("successful full reconcile did not advance schedule")
			}
		})
	}
}

func TestRefreshRejectsUnavailablePartCount(t *testing.T) {
	s, db, v, _ := syncFixture(t)
	s.bili = nil
	if err := db.Migrator().DropTable(&model.VideoPart{}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.RefreshVideoByBVID(context.Background(), v.BVID); err == nil || !strings.Contains(err.Error(), "video_parts") {
		t.Fatalf("missing count failure: %v", err)
	}
}

func TestSyncStatusCountsDistinctSessionsAndDates(t *testing.T) {
	s, db, first, _ := syncFixture(t)
	videos := []model.Video{
		{SessionID: 2, SourceType: model.SourceOfficial, BVID: "BVsameDate", StreamDate: first.StreamDate},
		{SessionID: 3, SourceType: model.SourceOfficial, BVID: "BV3", StreamDate: "2026-12-01", SyncStatus: model.VideoSyncUpdating},
		{SessionID: 3, SourceType: model.SourceOfficial, BVID: "BV3b", StreamDate: "2026-12-01"},
		{SessionID: 4, SourceType: model.SourceOfficial, BVID: "BV4", StreamDate: "2026-12-01"},
		{SessionID: 0, SourceType: model.SourceOfficial, BVID: "BVdetached", StreamDate: "2026-12-02"},
	}
	if err := db.Create(&videos).Error; err != nil {
		t.Fatal(err)
	}
	segments := []model.Segment{
		{UUID: "visible", SessionID: 3}, {UUID: "visible2", SessionID: 3},
		{UUID: "missing", SessionID: 5}, {UUID: "hidden", SessionID: 2, ShadowHidden: true},
		{UUID: "deleted", SessionID: 4},
	}
	if err := db.Create(&segments).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&segments[4]).Error; err != nil {
		t.Fatal(err)
	}
	st := s.GetStatus()
	if st.TotalVideos != 6 || st.UpdatingVideos != 1 || st.TotalSessions != 4 || st.TaggedSessions != 1 || st.UntaggedSessions != 3 || st.MissingBackupSessions != 1 {
		t.Fatalf("incorrect status: %+v", st)
	}
	if err := db.Migrator().DropTable(&model.Segment{}); err != nil {
		t.Fatal(err)
	}
	if got := s.GetStatus(); got.LastError == "" {
		t.Fatalf("ignored status query failure: %+v", got)
	}
}
