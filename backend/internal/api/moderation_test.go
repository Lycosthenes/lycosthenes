package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"
)

func TestModerationLifecycle(t *testing.T) {
	s, ss, g1, g2 := setupCollabTestServer(t)
	public, admin := s.RouterWithMode(false), s.RouterWithMode(true)
	db := s.db
	create := func(o any) {
		t.Helper()
		if err := db.Create(o).Error; err != nil {
			t.Fatal(err)
		}
	}
	uid := service.HashPrivateUserID
	const key = "viewer-moderator"
	for name, lv := range map[string]int{key: 3, "second-moderator": 3, "viewer-owner": 4, "member-key": 2, "suspended": 3} {
		create(&model.Contributor{UserID: uid(name), TrustLevel: lv, Shadowbanned: name == "suspended"})
	}
	create(&model.Segment{UUID: "current", BVID: "BV1Collab123", SessionID: ss.ID, GameID: g1.ID, SubmitterID: "old-owner", StartTime: 10, EndTime: 200, Note: "private-note"})
	create(&model.Segment{UUID: "new", BVID: "BV1Collab123", SessionID: ss.ID, GameID: g2.ID, SubmitterID: "proposer", StartTime: 11, EndTime: 204})
	create(&model.FeedbackReport{ID: 1, SessionID: ss.ID, SegmentUUID: "current", Category: "wrong_game", Message: "游戏名称不对", SubmitterID: "reporter", IPHash: "sensitive", ProposedBy: "proposer", ProposedSegmentUUID: "new", AdminNote: "internal-comment"})
	create(&model.FeedbackReport{ID: 2, SessionID: ss.ID, Category: "other", Message: "other feedback"})
	create(&model.FeedbackReport{ID: 3, SessionID: ss.ID, Category: "other", Message: "hidden content", SubmitterID: uid("suspended")})
	const base = "/api/v1/moderation/"
	call := func(handler http.Handler, method, path, user, token string, body any, want int) []byte {
		t.Helper()
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(method, "/api/v1/"+path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://example.com")
		req.Header.Set("X-Private-User-ID", user)
		req.Header.Set(moderationHeader, token)
		req.Header.Set("X-Admin-Token", s.adminToken)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: want %d, got %d %s", method, path, want, w.Code, w.Body.String())
		}
		if strings.HasPrefix(path, "moderation/") && want != 404 && !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("cache %v", w.Header())
		}
		return w.Body.Bytes()
	}
	start := func(user string, want int) string {
		t.Helper()
		var result struct{ Session string }
		raw := call(public, "POST", "moderation/session", user, "", map[string]bool{"confirm": true}, want)
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		return result.Session
	}
	for _, user := range []string{"member-key", "suspended", "unknown-user"} {
		start(user, 403)
	}
	start("", 401)
	token := start(key, 200)
	owner := start("viewer-owner", 200)
	other := start("second-moderator", 200)
	if token == "" || other == token || owner == token {
		t.Fatal("wrong session binding")
	}
	call(public, "GET", "moderation/tasks", key, "", nil, 401)
	call(public, "GET", "moderation/tasks", key, other, nil, 401)
	call(public, "GET", "admin/overview", key, token, nil, 404)
	call(public, "GET", "admin/overview", "viewer-owner", owner, nil, 404)
	call(public, "DELETE", "moderation/feedback/1", key, token, nil, 404)
	call(public, "POST", "moderation/feedback/1/delete", key, token, nil, 404)
	call(public, "GET", "moderation/tasks", "viewer-owner", owner, nil, 200)
	me := call(public, "GET", "identity/me", key, "", nil, 200)
	if !bytes.Contains(me, []byte(capReview)) || !bytes.Contains(me, []byte(`"is_admin":false`)) {
		t.Fatal("identity mapping")
	}
	x := httptest.NewRequest("POST", base+"session", nil)
	x.Header.Set("Origin", "https://other.invalid")
	w := httptest.NewRecorder()
	public.ServeHTTP(w, x)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	read := func(user, tok string, id uint) reviewTask {
		t.Helper()
		raw := call(public, "GET", "moderation/tasks", user, tok, nil, 200)
		var page struct{ Items []reviewTask }
		if err := json.Unmarshal(raw, &page); err != nil {
			t.Fatal(err)
		}
		for _, v := range []string{"internal-comment", "sensitive", "old-owner", "reporter", "proposer", "hidden content", "pass to owner", uid(key)} {
			if bytes.Contains(raw, []byte(v)) {
				t.Fatalf("unexpected field %s", v)
			}
		}
		for _, it := range page.Items {
			if it.ID == id {
				return it
			}
		}
		t.Fatalf("missing %d: %s", id, raw)
		return reviewTask{}
	}
	conflicts := call(public, "GET", "moderation/conflicts", key, token, nil, 200)
	if !bytes.Contains(conflicts, []byte("current")) || bytes.Contains(conflicts, []byte("submitter")) || bytes.Contains(conflicts, []byte("private-note")) {
		t.Fatal(string(conflicts))
	}
	// 已过期的占用允许其他管理者重新接手。
	past := time.Now().Add(-time.Hour)
	if err := db.Model(&model.FeedbackReport{}).Where("id = ?", 1).Updates(map[string]any{"moderator_id": uid("second-moderator"), "assigned_until": past}).Error; err != nil {
		t.Fatal(err)
	}
	t1 := read(key, token, 1)
	if t1.State != "open" {
		t.Fatal("stale assignment")
	}
	path := "moderation/feedback/1/"
	body := func(task reviewTask) map[string]string { return map[string]string{"revision": task.Revision} }
	call(public, "POST", path+"assign", key, token, map[string]string{"revision": t1.Revision, "status": "resolved"}, 400)
	call(public, "POST", path+"resolve", key, token, body(t1), 409)
	call(public, "POST", path+"assign", key, token, body(t1), 200)
	call(public, "POST", path+"assign", "second-moderator", other, body(t1), 409)
	if read("second-moderator", other, 1).State != "busy" {
		t.Fatal("assignment not exclusive")
	}
	t1 = read(key, token, 1)
	if t1.State != "mine" || !t1.CanResolve {
		t.Fatalf("%+v", t1)
	}
	call(public, "POST", path+"release", key, token, body(t1), 200)
	call(public, "POST", path+"assign", key, token, body(read(key, token, 1)), 200)
	t1 = read(key, token, 1)
	mustExec := func(q string, args ...any) {
		t.Helper()
		if err := db.Exec(q, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	mustExec("UPDATE segments SET locked=true WHERE uuid='current'")
	call(public, "POST", path+"resolve", key, token, body(t1), 409)
	if read(key, token, 1).CanResolve {
		t.Fatal("locked segment")
	}
	mustExec("UPDATE segments SET locked=false WHERE uuid='current'")
	mustExec("UPDATE feedback_reports SET proposed_by=? WHERE id=1", uid(key))
	mustExec("UPDATE segments SET submitter_id=? WHERE uuid='new'", uid(key))
	self := read(key, token, 1)
	if self.CanResolve {
		t.Fatal("self review")
	}
	call(public, "POST", path+"resolve", key, token, body(self), 409)
	mustExec("UPDATE feedback_reports SET proposed_by='proposer' WHERE id=1")
	mustExec("UPDATE segments SET submitter_id='proposer' WHERE uuid='new'")
	mustExec("CREATE TRIGGER audit_error BEFORE INSERT ON audit_logs BEGIN SELECT RAISE(ABORT,'rollback'); END")
	t1 = read(key, token, 1)
	call(public, "POST", path+"resolve", key, token, body(t1), 500)
	if read(key, token, 1).Revision != t1.Revision {
		t.Fatal("audit failure did not roll back")
	}
	mustExec("DROP TRIGGER audit_error")
	create(&model.AppSetting{Key: SettingKeySiteReadonlyMode, Value: "true"})
	call(public, "POST", path+"resolve", key, token, body(t1), 503)
	mustExec("DELETE FROM app_settings WHERE key=?", SettingKeySiteReadonlyMode)
	call(public, "POST", path+"resolve", key, token, body(t1), 200)
	call(public, "POST", path+"resolve", key, token, body(t1), 409)
	var f model.FeedbackReport
	if err := db.First(&f, 1).Error; err != nil || f.ResolvedBy != "proposer" || f.Status != "resolved" {
		t.Fatal("not resolved")
	}
	history := call(public, "GET", "moderation/history", key, token, nil, 200)
	if !bytes.Contains(history, []byte("moderation_resolve")) || bytes.Contains(history, []byte("actor_id")) {
		t.Fatal(string(history))
	}
	if bytes.Contains(call(public, "GET", "moderation/history", "second-moderator", other, nil, 200), []byte("moderation_resolve")) {
		t.Fatal("history not private")
	}
	path = "moderation/feedback/2/"
	call(public, "POST", path+"assign", key, token, body(read(key, token, 2)), 200)
	edit := func(lv, code int) {
		t.Helper()
		call(admin, "PATCH", "admin/contributors/"+uid(key), "viewer-owner", "", map[string]int{"trust_level": lv}, code)
	}
	edit(5, 400)
	mustExec("CREATE TRIGGER fail_role BEFORE INSERT ON audit_logs BEGIN SELECT RAISE(ABORT,'rollback'); END")
	edit(2, 500)
	if read(key, token, 2).State != "mine" {
		t.Fatal("role change leaked after rollback")
	}
	mustExec("DROP TRIGGER fail_role")
	edit(2, 200)
	call(public, "GET", "moderation/tasks", key, token, nil, 403)
	edit(3, 200)
	call(public, "GET", "moderation/tasks", key, token, nil, 401)
	t2 := read("second-moderator", other, 2)
	if t2.State != "open" {
		t.Fatal("not released on demotion")
	}
	b := body(t2)
	b["reason"] = "pass to owner"
	call(public, "POST", path+"escalate", "second-moderator", other, b, 200)
	if read("second-moderator", other, 2).State != "escalated" {
		t.Fatal("not escalated")
	}
	if !bytes.Contains(call(admin, "GET", "admin/feedback", "viewer-owner", "", nil, 200), []byte("pass to owner")) {
		t.Fatal("missing escalations")
	}
	call(public, "POST", "moderation/exit", "second-moderator", other, nil, 200)
	call(public, "GET", "moderation/tasks", "second-moderator", other, nil, 401)
	s.moderationSessions.Store(moderationKey{uid("viewer-owner"), "example.com"}, moderationSession{owner, time.Now().Add(-time.Second)})
	call(public, "GET", "moderation/tasks", "viewer-owner", owner, nil, 401)
}

func TestModeratorVoteWeights(t *testing.T) {
	for level, weight := range []int{1, 2, 6, 6, 10} {
		if service.VoteWeight(level, false) != weight {
			t.Fatal(level)
		}
	}
	s, ss, game, _ := setupCollabTestServer(t)
	seg := model.Segment{UUID: "s", SessionID: ss.ID, GameID: game.ID, SubmitterID: "u"}
	if err := s.db.Create(&seg).Error; err != nil {
		t.Fatal(err)
	}
	for _, who := range []string{"first", "second"} {
		if err := s.db.Create(&model.SegmentVote{SegmentUUID: seg.UUID, UserID: who, Direction: -1, Weight: 6}).Error; err != nil {
			t.Fatal(err)
		}
		if err := recalcSegmentVotes(s.db, &seg); err != nil {
			t.Fatal(err)
		}
		if (seg.Score <= service.HideScoreThreshold) != (who == "second") {
			t.Fatal(who, seg.Score)
		}
	}
}
