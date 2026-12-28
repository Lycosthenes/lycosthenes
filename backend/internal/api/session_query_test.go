package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"
	"github.com/gin-gonic/gin"
)

func TestSessionTagConsumersAgree(t *testing.T) {
	s, sess, game, _ := setupCollabTestServer(t)
	job := model.AIAnalysisJob{SessionID: sess.ID, Status: "done", DraftsJSON: `[
		{"status":"pending","start_time":0,"end_time":180},
		{"status":"pending","start_time":200,"end_time":300},
		{"status":"pending","start_time":300,"end_time":480,"adopted_segment_uuid":"ref"},
		{"status":"dismissed","start_time":480,"end_time":580}
	]`}
	retry := model.AIAnalysisJob{SessionID: sess.ID, Status: "failed", DraftsJSON: "invalid"}
	for _, row := range []any{
		&model.Segment{UUID: "manual", SessionID: sess.ID, GameID: game.ID, StartTime: 0, EndTime: 90},
		&model.Segment{UUID: "hidden", SessionID: sess.ID, GameID: game.ID, StartTime: 200, EndTime: 300, ShadowHidden: true},
		&job, &retry,
	} {
		if err := s.db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	r := gin.New()
	r.POST("/lookup", s.handleLookupSessionsByBVIDs)
	r.GET("/index", s.handleTaggedSessionsIndex)
	r.GET("/sessions", s.handleListSessions)
	request := func(path string, dest any) {
		t.Helper()
		method := "GET"
		if path == "/lookup" {
			method = "POST"
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(`{"bvids":["BV1Collab123"]}`)))
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), dest) != nil {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	for _, status := range []string{"failed", "queued", "done"} {
		want := 1
		if status == "done" {
			want = 0
			retry.DraftsJSON = "[]"
		}
		if err := s.db.Model(&retry).Updates(map[string]any{"status": status, "drafts_json": retry.DraftsJSON}).Error; err != nil {
			t.Fatal(err)
		}
		s.onChange(service.DraftsChanged)
		for _, path := range []string{"/index", "/lookup"} {
			var res struct {
				ByBVID map[string]struct {
					Pending int `json:"ai_draft_count"`
					Manual  int `json:"segment_count"`
				} `json:"by_bvid"`
			}
			request(path, &res)
			if v := res.ByBVID["BV1Collab123"]; v.Pending != want || v.Manual != 1 {
				t.Fatalf("%s %s: %+v", status, path, v)
			}
		}
		var result struct {
			Total int
			Items []model.StreamSession
			More  bool `json:"has_more"`
		}
		request("/sessions?tag_status=ai_draft&page_size=1", &result)
		if result.Total != want || len(result.Items) != want || result.More || (want > 0 && (result.Items[0].AIJobStatus != status || result.Items[0].AIDraftCount != 1)) {
			t.Fatalf("%s: %+v", status, result)
		}
		request("/sessions?page=9223372036854775807&page_size=100", &result)
		if result.Total != 1 || len(result.Items) != 0 || result.More {
			t.Fatal(result)
		}
	}
}

func TestSessionReadErrorIsNotCached(t *testing.T) {
	s, sess, _, _ := setupCollabTestServer(t)
	job := model.AIAnalysisJob{SessionID: sess.ID, Status: "done", DraftsJSON: "broken"}
	if err := s.db.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	r.GET("/index", s.handleTaggedSessionsIndex)
	r.GET("/sessions", s.handleListSessions)
	for _, code := range []int{500, 200} {
		for _, path := range []string{"/index", "/sessions"} {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
			if w.Code != code || (code == 500 && (!strings.Contains(w.Header().Get("Cache-Control"), "no-store") || strings.Contains(w.Body.String(), "invalid character"))) {
				t.Fatalf("%s: %d %s %v", path, w.Code, w.Body, w.Header())
			}
		}
		if err := s.db.Model(&job).Update("drafts_json", "[]").Error; err != nil {
			t.Fatal(err)
		}
	}
}
