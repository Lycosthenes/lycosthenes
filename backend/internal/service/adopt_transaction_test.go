package service

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func adoptionFixture(t *testing.T) (*AIAutoTagService, uint) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "adopt.db") + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(6)
	t.Cleanup(func() { conn.Close() })
	if err := db.AutoMigrate(&model.AIAnalysisJob{}, &model.StreamSession{}, &model.Game{}, &model.Segment{}, &model.SegmentVote{}, &model.Contributor{}); err != nil {
		t.Fatal(err)
	}
	sess := model.StreamSession{Title: "live", StreamDate: "2026-12-27"}
	if err := db.Create(&sess).Error; err != nil {
		t.Fatal(err)
	}
	game := model.Game{Name: "test", Type: model.GameTypeNonSteam}
	if err := db.Create(&game).Error; err != nil {
		t.Fatal(err)
	}
	ds := []model.AIDraftSegment{
		{ID: "first", Status: AIDraftStatusPending, StartTime: 1, EndTime: 60, MatchedGameID: &game.ID, GameName: game.Name},
		{ID: "second", Status: AIDraftStatusPending, StartTime: 65, EndTime: 120, GameName: "New game"},
	}
	raw, err := json.Marshal(ds)
	if err != nil {
		t.Fatal(err)
	}
	job := model.AIAnalysisJob{Status: AIJobStatusDone, BVID: "BVSample", SessionID: sess.ID, DraftsJSON: string(raw)}
	if err := db.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	return NewAIAutoTagService(&config.Config{}, db, nil, nil, NewConsensusService(db)), sess.ID
}

func checkAdoption(t *testing.T, a *AIAutoTagService, sid uint, want int) {
	t.Helper()
	job, err := a.GetLatestJob(sid)
	if err != nil || job == nil {
		t.Fatal("missing job", err)
	}
	var segments []model.Segment
	var votes []model.SegmentVote
	var people []model.Contributor
	for _, dest := range []any{&segments, &votes, &people} {
		if err := a.db.Find(dest).Error; err != nil {
			t.Fatal(err)
		}
	}
	if len(segments) != want || len(votes) != want || len(people) != min(1, want) {
		t.Fatalf("wanted %d adoptions, got %d segments, %d votes, %d contributors", want, len(segments), len(votes), len(people))
	}
	if want > 0 && (people[0].Reputation != want || people[0].TotalSegments != want) {
		t.Fatalf("incorrect credit: %+v", people[0])
	}
	ids := make(map[string]bool)
	for _, seg := range segments {
		ids[seg.UUID] = true
	}
	for _, v := range votes {
		if !ids[v.SegmentUUID] {
			t.Fatal("orphan vote")
		}
	}
	for _, d := range job.Drafts {
		if d.Status == AIDraftStatusAdopted && ids[d.AdoptedSegmentUUID] {
			delete(ids, d.AdoptedSegmentUUID)
		} else if d.Status != AIDraftStatusPending || d.AdoptedSegmentUUID != "" {
			t.Fatalf("invalid draft state: %+v", d)
		}
	}
	if len(ids) != 0 {
		t.Fatal("segment without adopted draft")
	}
}

func TestAdoptDraftRollbackAndRetry(t *testing.T) {
	for _, tc := range []struct{ name, fault string }{
		{"draft", "UPDATE OF drafts_json ON ai_analysis_jobs"},
		{"segment", "INSERT ON segments"},
		{"vote", "INSERT ON segment_votes"},
		{"credit", "INSERT ON contributors"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, sid := adoptionFixture(t)
			a.consensus.cache.Store(sid, cachedSegments{})
			if err := a.db.Exec("CREATE TRIGGER fail_adopt BEFORE " + tc.fault + " BEGIN SELECT RAISE(ABORT,'adopt failure'); END").Error; err != nil {
				t.Fatal(err)
			}
			run := func() (*AdoptDraftsResult, error) {
				return a.AdoptDrafts(context.Background(), sid, []string{"second"}, 0, "person", "name", false)
			}
			if _, err := run(); err == nil {
				t.Error("expected write failure")
			}
			checkAdoption(t, a, sid, 0)
			var games int64
			if err := a.db.Model(&model.Game{}).Count(&games).Error; err != nil || games != 1 {
				t.Fatal("game creation not rolled back", games, err)
			}
			if _, ok := a.consensus.cache.Load(sid); !ok {
				t.Error("rollback invalidated cache")
			}
			if err := a.db.Exec("DROP TRIGGER fail_adopt").Error; err != nil {
				t.Fatal(err)
			}
			for _, want := range []int{1, 0} {
				res, err := run()
				if err != nil || res.AdoptedCount != want {
					t.Fatalf("want %d, got %+v, %v", want, res, err)
				}
				checkAdoption(t, a, sid, 1)
			}
			if _, ok := a.consensus.cache.Load(sid); ok {
				t.Error("commit left stale cache")
			}
		})
	}
}

func TestAdoptDraftConcurrent(t *testing.T) {
	a, sid := adoptionFixture(t)
	before, err := a.GetLatestJob(sid)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := a.AdoptDrafts(context.Background(), sid, []string{"first"}, 0, "person", "", true)
			if err != nil && !errors.Is(err, ErrDraftChanged) {
				t.Error(err)
			}
		}()
	}
	close(start)
	wg.Wait()
	checkAdoption(t, a, sid, 1)
	if err := NewCollaborationService(a.db).UpdateDrafts(*before, before.Drafts); !errors.Is(err, ErrDraftChanged) {
		t.Fatalf("stale claim returned %v", err)
	}
	if _, err := a.DismissDraft(sid, "first"); !errors.Is(err, ErrDraftChanged) {
		t.Fatalf("dismiss adopted draft: %v", err)
	}
	if _, err := a.UpdateDraft(sid, "first", nil, nil, nil, nil, nil); !errors.Is(err, ErrDraftChanged) {
		t.Fatalf("update adopted draft: %v", err)
	}
	checkAdoption(t, a, sid, 1)
}

func TestAdoptDraftBatchPartialRetry(t *testing.T) {
	a, sid := adoptionFixture(t)
	if err := a.db.Exec("CREATE TRIGGER fail_second BEFORE UPDATE ON contributors BEGIN SELECT RAISE(ABORT,'credit failure'); END").Error; err != nil {
		t.Fatal(err)
	}
	adopt := func() *AdoptDraftsResult {
		t.Helper()
		result, err := a.AdoptDrafts(context.Background(), sid, nil, 0, "person", "tester", false)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	res := adopt()
	if res.AdoptedCount != 1 || len(res.FailedDraftIDs) != 1 || res.FailedDraftIDs[0] != "second" || res.Job.Drafts[1].Status != AIDraftStatusPending {
		t.Fatalf("wrong partial result: %+v", res)
	}
	checkAdoption(t, a, sid, 1)
	if err := a.db.Exec("DROP TRIGGER fail_second").Error; err != nil {
		t.Fatal(err)
	}
	if res = adopt(); res.AdoptedCount != 1 || len(res.FailedDraftIDs) != 0 {
		t.Fatalf("failed retry: %+v", res)
	}
	checkAdoption(t, a, sid, 2)
}

func TestAdoptDraftBatchAdvancesSnapshot(t *testing.T) {
	a, sid := adoptionFixture(t)
	res, err := a.AdoptDrafts(context.Background(), sid, nil, 0, "person", "tester", false)
	if err != nil || res.AdoptedCount != 2 || len(res.FailedDraftIDs) != 0 {
		t.Fatalf("batch result: %+v, %v", res, err)
	}
	checkAdoption(t, a, sid, 2)
}

func TestDraftStaleEditCannotUndoAnotherEdit(t *testing.T) {
	a, sid := adoptionFixture(t)
	stale, err := a.GetLatestJob(sid)
	if err != nil {
		t.Fatal(err)
	}
	note := "reviewed"
	if _, err := a.UpdateDraft(sid, "first", nil, nil, nil, nil, &note); err != nil {
		t.Fatal(err)
	}
	stale.Drafts[1].Status = AIDraftStatusDismissed
	if err := SaveJobDrafts(a.db, stale); !errors.Is(err, ErrDraftChanged) {
		t.Fatalf("stale edit returned %v", err)
	}
	if _, err := a.adoptDraft(context.Background(), stale, 0, "person", "", false); !errors.Is(err, ErrDraftChanged) {
		t.Fatalf("stale adoption returned %v", err)
	}
	latest, err := a.GetLatestJob(sid)
	if err != nil || latest.Drafts[0].Note != note {
		t.Fatal("first edit lost", err)
	}
	checkAdoption(t, a, sid, 0)
}
