package api

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"
)

func TestMergeContributors(t *testing.T) {
	s, sess, game, _ := setupCollabTestServer(t)
	db := s.db
	if err := db.AutoMigrate(&model.GuestbookMessage{}); err != nil {
		t.Fatal(err)
	}
	admin, pub := s.RouterWithMode(true), s.RouterWithMode(false)
	a, b := service.HashPrivateUserID("source-key"), service.HashPrivateUserID("target-key")
	create := func(m any) {
		if err := db.Create(m).Error; err != nil {
			t.Fatal(err)
		}
	}
	create(&model.Contributor{UserID: a, Nickname: "one", Reputation: 2, TotalSegments: 1, TrustLevel: 2})
	create(&model.Contributor{UserID: b, Nickname: "two", Reputation: 4, TotalVotes: 1, TrustLevel: 1, AccountHandleHash: "bound", EncryptedVault: "retained"})
	create(&model.Segment{UUID: "test", SubmitterID: a, SessionID: sess.ID, GameID: game.ID})
	for _, uid := range []string{a, b} {
		create(&model.SegmentVote{SegmentUUID: "test", UserID: uid, Direction: 1, Weight: 2})
		create(&model.FeedbackAgreement{FeedbackID: 1, VoterKey: "u:" + uid})
	}
	create(&model.FeedbackReport{ID: 1, SubmitterID: a, ResolvedBy: a, ProposedBy: a, AgreeCount: 2})
	create(&model.UnconfirmedRequest{SubmitterID: a, ClaimedBy: a, DraftID: "d"})
	create(&model.UnconfirmedClaimLog{SubmitterID: a, DraftID: "d"})
	create(&model.GuestbookMessage{SubmitterID: a, Nickname: "one"})
	post := func(path string, body any, auth bool, public bool, want int) []byte {
		t.Helper()
		buf, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", "/api/v1/"+path, bytes.NewReader(buf))
		r.Header.Set("Content-Type", "application/json")
		if auth {
			r.Header.Set("X-Admin-Token", s.adminToken)
		}
		r.Header.Set("X-Private-User-ID", "source-key")
		w := httptest.NewRecorder()
		if public {
			pub.ServeHTTP(w, r)
		} else {
			admin.ServeHTTP(w, r)
		}
		if w.Code != want {
			t.Fatalf("%s: want %d got %d %s", path, want, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	const merge = "admin/contributors/merge"
	const preview = merge + "/preview"
	req := map[string]any{"source_id": a, "target_id": b}
	post(preview, req, true, true, 404)
	post(preview, req, false, false, 401)
	post(merge, req, true, false, 400)
	post(preview, map[string]string{"source_id": b, "target_id": a}, true, false, 409)
	post(preview, map[string]string{"source_id": a, "target_id": a}, true, false, 400)
	var plan mergePlan
	prepare := func() {
		if err := json.Unmarshal(post(preview, req, true, false, 200), &plan); err != nil {
			t.Fatal(err)
		}
		if plan.Counts["重复投票"] != 1 || plan.Counts["重复同感"] != 1 || plan.Revision == "" {
			t.Fatal(plan)
		}
		req["revision"] = plan.Revision
		req["confirm"] = true
	}
	prepare()
	create(&model.GuestbookMessage{SubmitterID: a, Nickname: "one"})
	post(merge, req, true, false, 409)
	prepare()
	if err := db.Exec("CREATE TRIGGER fail_audit BEFORE INSERT ON audit_logs BEGIN SELECT RAISE(ABORT,'test rollback'); END").Error; err != nil {
		t.Fatal(err)
	}
	post(merge, req, true, false, 500)
	if err := db.Exec("DROP TRIGGER fail_audit").Error; err != nil {
		t.Fatal(err)
	}
	post(merge, req, true, false, 200)
	post(merge, req, true, false, 404)
	post("guestbook", map[string]string{"content": "no return"}, false, true, 409)
	post("identity/bind", map[string]string{}, false, true, 409)
	var users []model.Contributor
	db.Find(&users)
	if len(users) != 1 || users[0].UserID != b || users[0].Nickname != "two" || users[0].Reputation != 5 || users[0].TrustLevel != 1 || users[0].EncryptedVault != "retained" {
		t.Fatal(users)
	}
	for _, ref := range contributorReferences {
		var n int64
		if err := db.Table(ref.table).Where(ref.column+" = ?", refKey(ref.column, b)).Count(&n).Error; err != nil || n == 0 {
			t.Fatalf("%v: %d, %v", ref, n, err)
		}
		if err := db.Table(ref.table).Where(ref.column+" = ?", refKey(ref.column, a)).Count(&n).Error; err != nil || n != 0 {
			t.Fatalf("old ref %v", ref)
		}
	}
	var seg model.Segment
	var fb model.FeedbackReport
	var logs []model.AuditLog
	db.First(&seg)
	db.First(&fb)
	db.Find(&logs)
	if seg.Score != 2 || seg.Upvotes != 1 || fb.AgreeCount != 1 || len(logs) != 1 || logs[0].Action != "merge_contributors" {
		t.Fatalf("segment %v feedback %v log %v", seg, fb, logs)
	}
}
