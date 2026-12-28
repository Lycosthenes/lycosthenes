package service

import (
	"errors"
	"testing"

	"biliup-clip/backend/internal/model"
)

func TestConfirmFeedbackAtomicAndIdempotent(t *testing.T) {
	svc, db, session := newFeedbackServiceTest(t)
	fb := model.FeedbackReport{SessionID: session.ID, SubmitterID: "reporter", ProposedBy: "fixer", ProposedSegmentUUID: "proposal"}
	if err := svc.Create(&fb); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Contributor{UserID: "fixer"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TRIGGER fail_credit BEFORE UPDATE OF reputation ON contributors BEGIN SELECT RAISE(ABORT, 'credit failed'); END").Error; err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.ConfirmResolved(fb.ID, "reporter", false); err == nil {
		t.Fatal("confirmation succeeded despite a failed credit")
	}
	if err := db.First(&fb, fb.ID).Error; err != nil || fb.Status != "open" || fb.ResolvedBy != "" {
		t.Fatalf("failed confirmation changed feedback: %+v err=%v", fb, err)
	}
	if err := db.Exec("DROP TRIGGER fail_credit").Error; err != nil {
		t.Fatal(err)
	}
	type result struct {
		status, note string
		err          error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			status, note, err := svc.ConfirmResolved(fb.ID, "reporter", false)
			results <- result{status, note, err}
		}()
	}
	a, b := <-results, <-results
	if a.err != nil || b.err != nil || a.status != "resolved" || b.status != "resolved" || (a.note == "") == (b.note == "") {
		t.Fatalf("expected one transition and one no-op: %+v %+v", a, b)
	}
	var fixer model.Contributor
	if err := db.First(&fixer, "user_id = ?", "fixer").Error; err != nil || fixer.Reputation != 2 {
		t.Fatalf("unexpected reward: %+v err=%v", fixer, err)
	}
}

func TestProposeFeedbackFixAtomic(t *testing.T) {
	svc, db, session := newFeedbackServiceTest(t)
	if err := db.AutoMigrate(&model.SegmentVote{}, &model.UnconfirmedRequest{}); err != nil {
		t.Fatal(err)
	}
	target := model.Segment{UUID: "target", SessionID: session.ID, StartTime: 10, EndTime: 200, GameID: 1, Score: 6, SubmitterID: "owner"}
	fb := model.FeedbackReport{SessionID: session.ID, SegmentUUID: target.UUID, BVID: "BV1", SubmitterID: "reporter"}
	actor := model.Contributor{UserID: "fixer"}
	for _, row := range []any{&target, &fb, &actor} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	fix := FeedbackFix{Contributor: actor, Game: model.Game{ID: 2, Name: "Game"}}
	if err := db.Exec("CREATE TRIGGER fail_link BEFORE UPDATE ON feedback_reports BEGIN SELECT RAISE(ABORT, 'link failed'); END").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ProposeFix(fb.ID, fix); err == nil {
		t.Fatal("proposal should fail when its feedback link cannot be saved")
	}
	if err := db.Exec("DROP TRIGGER fail_link").Error; err != nil {
		t.Fatal(err)
	}
	start, end := 300.0, 500.0
	fix.StartTime, fix.EndTime = &start, &end
	if _, err := svc.ProposeFix(fb.ID, fix); !errors.Is(err, ErrFeedbackRange) {
		t.Fatalf("unrelated proposal returned %v", err)
	}
	var count int64
	if err := db.Model(&model.Segment{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("orphan segment: count=%d err=%v", count, err)
	}
	if err := db.Model(&model.SegmentVote{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("orphan vote: count=%d err=%v", count, err)
	}
	if err := db.First(&actor).Error; err != nil || actor.TotalSegments != 0 || actor.Reputation != 0 {
		t.Fatalf("unexpected credit: %+v err=%v", actor, err)
	}

	fix.StartTime, fix.EndTime = nil, nil
	fix.Contributor.UserID = "owner"
	got, err := svc.ProposeFix(fb.ID, fix)
	if err != nil || got.SegmentUUID != target.UUID || got.Status != "resolved" {
		t.Fatalf("owner fix: %+v err=%v", got, err)
	}
	if err := db.First(&target).Error; err != nil || target.GameID != 2 || target.Score != 6 {
		t.Fatalf("unexpected in-place edit: %+v err=%v", target, err)
	}
	if _, err := svc.ProposeFix(fb.ID, fix); !errors.Is(err, ErrFeedbackChanged) {
		t.Fatalf("repeated edit: %v", err)
	}
}
