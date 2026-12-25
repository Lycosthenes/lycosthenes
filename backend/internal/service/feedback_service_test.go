package service

import (
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"biliup-clip/backend/internal/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func newFeedbackServiceTest(t *testing.T) (*FeedbackService, *gorm.DB, model.StreamSession) {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "feedback.db") + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	if err := db.AutoMigrate(
		&model.StreamSession{}, &model.Game{}, &model.Segment{}, &model.Contributor{},
		&model.FeedbackReport{}, &model.FeedbackAgreement{}, &model.AIAnalysisJob{},
	); err != nil {
		t.Fatal(err)
	}
	session := model.StreamSession{StreamDate: "2026-12-26", Title: "test"}
	if err := db.Create(&session).Error; err != nil {
		t.Fatal(err)
	}
	return NewFeedbackService(db, NewConsensusService(db)), db, session
}

func TestFeedbackServiceApplyFixLinkAndResolveOnce(t *testing.T) {
	svc, db, session := newFeedbackServiceTest(t)
	for _, id := range []string{"fixer", "reporter"} {
		if err := db.Create(&model.Contributor{UserID: id}).Error; err != nil {
			t.Fatal(err)
		}
	}
	feedback := model.FeedbackReport{
		SessionID: session.ID, SegmentUUID: "reported", SubmitterID: "reporter",
		Status: "open", Category: "wrong_game",
	}
	if err := db.Create(&feedback).Error; err != nil {
		t.Fatal(err)
	}
	segment := model.Segment{
		UUID: "reported", SessionID: session.ID, StartTime: 100, EndTime: 300,
		SubmitterID: "fixer", Locked: true,
	}
	if err := db.Create(&segment).Error; err != nil {
		t.Fatal(err)
	}

	resolved, status := svc.ApplyFixLink(feedback.ID, segment, "Game", "fixer", "", true, false)
	if !resolved || status != "resolved" {
		t.Fatalf("got resolved=%v status=%q", resolved, status)
	}
	resolved, status = svc.ApplyFixLink(feedback.ID, segment, "Game", "fixer", "", true, false)
	if resolved || status != "" {
		t.Fatalf("second resolution must be a no-op, got resolved=%v status=%q", resolved, status)
	}
	var fixer, reporter model.Contributor
	if err := db.Where("user_id = ?", "fixer").First(&fixer).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Where("user_id = ?", "reporter").First(&reporter).Error; err != nil {
		t.Fatal(err)
	}
	if fixer.Reputation != 2 || reporter.Reputation != 1 {
		t.Fatalf("unexpected rewards after repeated resolution: fixer=%d reporter=%d", fixer.Reputation, reporter.Reputation)
	}
}

func TestFeedbackServiceAgreeIsIdempotent(t *testing.T) {
	svc, db, session := newFeedbackServiceTest(t)
	feedback := model.FeedbackReport{SessionID: session.ID, Status: "open"}
	if err := db.Create(&feedback).Error; err != nil {
		t.Fatal(err)
	}
	for i, wantAlready := range []bool{false, true} {
		count, already, err := svc.Agree(feedback.ID, "u:visitor")
		if err != nil {
			t.Fatal(err)
		}
		if already != wantAlready || count != 1 {
			t.Fatalf("call %d got count=%d already=%v", i+1, count, already)
		}
	}
}

func TestFeedbackServicePatchPreservesUnrelatedFields(t *testing.T) {
	svc, _, session := newFeedbackServiceTest(t)
	feedback := model.FeedbackReport{SessionID: session.ID, Status: "resolved", ProposedSegmentUUID: "fix"}
	if err := svc.Create(&feedback); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Agree(feedback.ID, "u:visitor"); err != nil {
		t.Fatal(err)
	}
	note := "  checked  "
	got, err := svc.Patch(feedback.ID, nil, &note)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != feedback.ID || got.Status != "resolved" || got.AdminNote != "checked" ||
		got.AgreeCount != 1 || got.ProposedSegmentUUID != "fix" {
		t.Fatalf("unexpected patch result: %+v", got)
	}
	if _, err := svc.Patch(feedback.ID+1, nil, &note); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("missing feedback: %v", err)
	}
}

func TestFeedbackServiceAgreeConcurrent(t *testing.T) {
	svc, _, session := newFeedbackServiceTest(t)
	feedback := model.FeedbackReport{SessionID: session.ID}
	if err := svc.Create(&feedback); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var added atomic.Int32
	start := make(chan struct{})
	for range 8 {
		wg.Go(func() {
			<-start
			count, already, err := svc.Agree(feedback.ID, "u:visitor")
			if err != nil || count != 1 {
				t.Errorf("count=%d, err=%v", count, err)
			}
			if !already {
				added.Add(1)
			}
		})
	}
	close(start)
	wg.Wait()
	if n := added.Load(); n != 1 {
		t.Fatalf("inserted %d agreements, want 1", n)
	}
}

func TestFeedbackServiceAgreeRollsBack(t *testing.T) {
	svc, db, session := newFeedbackServiceTest(t)
	feedback := model.FeedbackReport{SessionID: session.ID, Status: "ignored"}
	if err := svc.Create(&feedback); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Agree(feedback.ID, "u:visitor"); !errors.Is(err, ErrFeedbackIgnored) {
		t.Fatalf("ignored feedback: %v", err)
	}
	if _, _, err := svc.Agree(feedback.ID+1, "u:visitor"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("missing feedback: %v", err)
	}
	var n int64
	if err := db.Model(&model.FeedbackAgreement{}).Count(&n).Error; err != nil || n != 0 {
		t.Fatalf("found %d orphaned agreements, err=%v", n, err)
	}
}

func TestFeedbackServiceResolutionRollsBackGroupAndRewards(t *testing.T) {
	svc, db, session := newFeedbackServiceTest(t)
	for _, id := range []string{"fixer", "reporter"} {
		if err := db.Create(&model.Contributor{UserID: id}).Error; err != nil {
			t.Fatal(err)
		}
	}
	segment := model.Segment{SessionID: session.ID, UUID: "reported", StartTime: 10, EndTime: 70}
	reports := []model.FeedbackReport{
		{SessionID: session.ID, SegmentUUID: segment.UUID, SubmitterID: "reporter", Category: "wrong_game"},
		{SessionID: session.ID, SegmentUUID: segment.UUID, SubmitterID: "other", Category: "wrong_game"},
	}
	if err := db.Create(&reports).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`CREATE TRIGGER fail_reward BEFORE UPDATE ON contributors
		WHEN NEW.user_id = 'reporter' BEGIN SELECT RAISE(ABORT, 'failed reward'); END`).Error; err != nil {
		t.Fatal(err)
	}
	if ok, status := svc.ApplyFixLink(reports[0].ID, segment, "Game", "fixer", "", true, false); ok || status != "" {
		t.Fatalf("failed resolution reported success: %v, %q", ok, status)
	}
	var open int64
	if err := db.Model(&model.FeedbackReport{}).Where("status = ?", "open").Count(&open).Error; err != nil || open != 2 {
		t.Fatalf("open reports=%d, err=%v", open, err)
	}
	var fixer model.Contributor
	if err := db.Where("user_id = ?", "fixer").First(&fixer).Error; err != nil || fixer.Reputation != 0 {
		t.Fatalf("fixer reputation=%d, err=%v", fixer.Reputation, err)
	}
}

func TestFeedbackServiceAutoResolveConsensusRewardsOnce(t *testing.T) {
	svc, db, session := newFeedbackServiceTest(t)
	for _, id := range []string{"fixer", "reporter"} {
		if err := db.Create(&model.Contributor{UserID: id}).Error; err != nil {
			t.Fatal(err)
		}
	}
	game := model.Game{Name: "Game", Type: "steam"}
	if err := db.Create(&game).Error; err != nil {
		t.Fatal(err)
	}
	segment := model.Segment{
		UUID: "winner", SessionID: session.ID, StartTime: 100, EndTime: 300,
		GameID: game.ID, Locked: true,
	}
	if err := db.Create(&segment).Error; err != nil {
		t.Fatal(err)
	}
	feedback := model.FeedbackReport{
		SessionID: session.ID, Status: "open", ProposedSegmentUUID: segment.UUID,
		ProposedGameName: game.Name, ProposedBy: "fixer", SubmitterID: "reporter",
	}
	if err := db.Create(&feedback).Error; err != nil {
		t.Fatal(err)
	}

	if got := svc.AutoResolveConsensusFeedbacks(session.ID); got != 1 {
		t.Fatalf("first pass resolved %d feedbacks, want 1", got)
	}
	if got := svc.AutoResolveConsensusFeedbacks(session.ID); got != 0 {
		t.Fatalf("second pass resolved %d feedbacks, want 0", got)
	}
	var fixer, reporter model.Contributor
	if err := db.Where("user_id = ?", "fixer").First(&fixer).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Where("user_id = ?", "reporter").First(&reporter).Error; err != nil {
		t.Fatal(err)
	}
	if fixer.Reputation != 2 || reporter.Reputation != 1 {
		t.Fatalf("unexpected rewards after repeated auto-resolution: fixer=%d reporter=%d", fixer.Reputation, reporter.Reputation)
	}
}
