package service

import (
	"errors"
	"testing"

	"biliup-clip/backend/internal/model"
)

func TestCommunityClaimConcurrent(t *testing.T) {
	db := newRevertClaimDB(t)
	if err := db.AutoMigrate(&model.UnconfirmedRequest{}, &model.Segment{}, &model.SegmentVote{}); err != nil {
		t.Fatal(err)
	}
	svc := NewCollaborationService(db)
	request := model.UnconfirmedRequest{SessionID: 1, DraftID: "u-1", BVID: "BV1", SubmitterID: "reporter", StartTime: 10, EndTime: 100}
	if err := svc.CreateRequest(&request); err != nil {
		t.Fatal(err)
	}
	actor := model.Contributor{UserID: "fixer", TrustLevel: model.TrustTrusted}
	if err := db.Create(&[]model.Contributor{actor, {UserID: "reporter"}}).Error; err != nil {
		t.Fatal(err)
	}
	in := DraftClaim{SessionID: 1, DraftID: request.DraftID, Contributor: actor, Game: model.Game{ID: 3}}
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := svc.ClaimRequest(in)
			results <- err
		}()
	}
	a, b := <-results, <-results
	if a == nil {
		a, b = b, a
	}
	if !errors.Is(a, ErrRequestClosed) || b != nil {
		t.Fatalf("expected one claim and one conflict, got %v, %v", a, b)
	}
	if changed, err := svc.CoverRequest(request.ID, 4, "other"); err != nil || changed {
		t.Fatalf("coverage overwrote claim: %v, %v", changed, err)
	}
	for _, row := range []any{&model.Segment{}, &model.SegmentVote{}, &model.UnconfirmedClaimLog{}} {
		var count int64
		if err := db.Model(row).Count(&count).Error; err != nil || count != 1 {
			t.Fatalf("%T count=%d err=%v", row, count, err)
		}
	}
	var vote model.SegmentVote
	if err := db.First(&vote).Error; err != nil || vote.Weight != 6 {
		t.Fatalf("unexpected vote %+v err=%v", vote, err)
	}
	for id, want := range map[string]int{"fixer": 2, "reporter": 1} {
		var user model.Contributor
		if err := db.First(&user, "user_id = ?", id).Error; err != nil || user.Reputation != want {
			t.Fatalf("unexpected credit for %s: %+v err=%v", id, user, err)
		}
	}
}

func TestReturnSegmentChecksCurrentLockAndOwnership(t *testing.T) {
	db := newRevertClaimDB(t)
	if err := db.AutoMigrate(&model.UnconfirmedRequest{}, &model.Segment{}); err != nil {
		t.Fatal(err)
	}
	svc := NewCollaborationService(db)
	seg := model.Segment{UUID: "seg", SessionID: 1, SubmitterID: "owner", Locked: true}
	if err := db.Create(&seg).Error; err != nil {
		t.Fatal(err)
	}
	req := model.UnconfirmedRequest{SessionID: 1, DraftID: "u-1", OriginSegmentUUID: seg.UUID, SubmitterID: seg.SubmitterID}
	if err := svc.ReturnSegment(&req, false); !errors.Is(err, ErrSegmentChanged) {
		t.Fatalf("locked segment: %v", err)
	}
	if err := db.Model(&seg).Update("locked", false).Error; err != nil {
		t.Fatal(err)
	}
	req.SubmitterID = "other"
	if err := svc.ReturnSegment(&req, false); !errors.Is(err, ErrSegmentChanged) {
		t.Fatalf("unrelated user: %v", err)
	}
	if err := svc.ReturnSegment(&req, true); err != nil {
		t.Fatal(err)
	}
	if err := svc.ReturnSegment(&req, true); !errors.Is(err, ErrSegmentChanged) {
		t.Fatalf("duplicate return: %v", err)
	}
}

func TestClaimAIDraftConflictAndRevert(t *testing.T) {
	db := newRevertClaimDB(t)
	if err := db.AutoMigrate(&model.Segment{}, &model.SegmentVote{}); err != nil {
		t.Fatal(err)
	}
	svc := NewCollaborationService(db)
	job := model.AIAnalysisJob{SessionID: 1, Status: "done", BVID: "BV1",
		DraftsJSON: `[{"id":"draft","game_name":"未知游戏","start_time":10,"end_time":100,"status":"pending"}]`}
	actor := model.Contributor{UserID: "fixer"}
	manual := model.Segment{SessionID: 1, UUID: "existing", StartTime: 200, EndTime: 300}
	for _, row := range []any{&job, &actor, &manual} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	in := DraftClaim{SessionID: 1, DraftID: "draft", Game: model.Game{ID: 3, Name: "game"}, Contributor: actor}
	if err := db.Exec("CREATE TRIGGER fail_log BEFORE INSERT ON unconfirmed_claim_logs BEGIN SELECT RAISE(ABORT, 'log failed'); END").Error; err != nil {
		t.Fatal(err)
	}
	if created, err := svc.ClaimAIDraft(in); err == nil || created {
		t.Fatalf("log failure: created=%t err=%v", created, err)
	}
	if err := db.Exec("DROP TRIGGER fail_log").Error; err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := svc.ClaimAIDraft(in)
			results <- err
		}()
	}
	a, b := <-results, <-results
	if a == nil {
		a, b = b, a
	}
	if !errors.Is(a, ErrDraftChanged) || b != nil {
		t.Fatalf("expected one claim and one conflict: %v, %v", a, b)
	}
	if err := svc.UpdateDrafts(job, nil); !errors.Is(err, ErrDraftChanged) {
		t.Fatalf("stale manual coverage should fail: %v", err)
	}
	if err := db.First(&actor).Error; err != nil || actor.TotalSegments != 1 || actor.Reputation != 2 {
		t.Fatalf("unexpected credit: %+v err=%v", actor, err)
	}
	var claim model.UnconfirmedClaimLog
	if err := db.First(&claim).Error; err != nil || claim.AdoptedSegmentUUID == "" {
		t.Fatalf("missing claim: %+v, err=%v", claim, err)
	}
	if _, _, err := svc.RevertClaim(claim.ID, false); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := db.Model(&model.Segment{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("revert left %d segments: %v", count, err)
	}
	if created, err := svc.ClaimAIDraft(in); err != nil || !created {
		t.Fatalf("claim after revert: created=%t err=%v", created, err)
	}
}
