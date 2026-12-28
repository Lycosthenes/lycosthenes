package service

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestChangeFeedReportsCommittedJobsAcrossConnections(t *testing.T) {
	a, b, start, release := schedulerFixture(t)
	var statuses, drafts atomic.Int32
	a.SetChangeFeed(NewChangeFeed(a.db, func(kind Change) {
		switch kind {
		case AIStatusChanged:
			statuses.Add(1)
		case DraftsChanged:
			drafts.Add(1)
		}
	}))
	if _, err := a.StartAnalysis(1, ""); err != nil {
		t.Fatal(err)
	}
	waitAnalysis(t, start)
	if statuses.Load() == 0 || drafts.Load() != 0 {
		t.Fatal("expected status changes only while analysis is running")
	}
	release <- struct{}{}
	waitIdle(t, a)
	select {
	case <-a.StopDispatch():
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not stop")
	}
	if drafts.Load() != 1 {
		t.Fatalf("local draft notifications = %d", drafts.Load())
	}
	got := map[Change]int{}
	remote := NewChangeFeed(b.db, func(kind Change) { got[kind]++ })
	for range 2 {
		if err := remote.Poll(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if got[AIStatusChanged] != 1 || got[DraftsChanged] != 1 {
		t.Fatalf("remote events: %v", got)
	}
}

func TestRolledBackSyncDoesNotPublish(t *testing.T) {
	s, db, _, view := syncFixture(t)
	calls := 0
	s.SetChangeFeed(NewChangeFeed(db, func(kind Change) { calls++ }))
	if err := db.Exec("CREATE TRIGGER reject_video BEFORE UPDATE ON videos BEGIN SELECT RAISE(ABORT,'rejected'); END").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertVideoFromView(context.Background(), view, UpsertVideoOpts{}); err == nil || calls != 0 {
		t.Fatalf("published on failure: %d, %v", calls, err)
	}
	if err := db.Exec("DROP TRIGGER reject_video").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertVideoFromView(context.Background(), view, UpsertVideoOpts{}); err != nil || calls != 1 {
		t.Fatalf("committed event: %d, %v", calls, err)
	}
}
