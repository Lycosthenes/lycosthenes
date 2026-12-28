package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"
	"github.com/gin-gonic/gin"
)

func TestWorkbenchAndCollabKeepLastSuccessUntilReplaced(t *testing.T) {
	s, session, game, _ := setupCollabTestServer(t)
	s.aiSvc = service.NewAIAutoTagService(s.cfg, s.db, nil, nil, s.consensus)
	source := model.AIAnalysisJob{SessionID: session.ID, BVID: "BV1Collab123", Status: "done", DraftsJSON: `[
		{"id":"visible","status":"pending","game_name":"未知游戏","start_time":180,"end_time":400},
		{"id":"covered","status":"pending","game_name":"未知游戏","start_time":0,"end_time":120},
		{"id":"hidden","status":"dismissed","game_name":"未知游戏","start_time":420,"end_time":500},
		{"id":"used","status":"adopted","game_name":"未知游戏","start_time":510,"end_time":590}
	]`}
	latest := model.AIAnalysisJob{SessionID: session.ID, Status: "queued", BVID: "another"}
	for _, row := range []any{&source, &latest,
		&model.Segment{UUID: "part-a", SessionID: session.ID, GameID: game.ID, StartTime: 0, EndTime: 33},
		&model.Segment{UUID: "part-b", SessionID: session.ID, GameID: game.ID, StartTime: 20, EndTime: 60},
		&model.Segment{UUID: "shadow", SessionID: session.ID, GameID: game.ID, StartTime: 180, EndTime: 400, ShadowHidden: true},
	} {
		if err := s.db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	r := gin.New()
	r.GET("/:id", s.handleGetSessionAIDrafts)
	r.GET("/:id/segments", s.handleGetSegments)
	r.POST("/:id/adopt", s.handleAdoptSessionAIDrafts)
	r.POST("/:id/:draftId/dismiss", s.handleDismissSessionAIDraft)
	r.PATCH("/:id/:draftId", s.handleUpdateSessionAIDraft)
	path := fmt.Sprintf("/%d", session.ID)
	request := func(method, suffix, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path+suffix, strings.NewReader(body))
		req.Header.Set("X-Private-User-ID", "workbench-viewer-123")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s = %d: %s", method, suffix, w.Code, w.Body)
		}
		return w
	}
	read := func() *service.WorkbenchAIJob {
		t.Helper()
		var result struct {
			Job *service.WorkbenchAIJob `json:"job"`
		}
		w := request(http.MethodGet, "", "", http.StatusOK)
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.Job == nil {
			t.Fatal(err, w.Body.String())
		}
		return result.Job
	}
	for _, status := range []string{"queued", "running", "canceled", "failed"} {
		if err := s.db.Model(&latest).Update("status", status).Error; err != nil {
			t.Fatal(err)
		}
		job := read()
		if job.ID != latest.ID || job.Status != status || job.DraftJobID != source.ID || len(job.Drafts) != 1 || job.Drafts[0].ID != "visible" {
			t.Fatalf("unexpected job: %+v", job)
		}
	}
	items, counts, _, err := s.buildCollabTaskPool("")
	if err != nil || counts.Identify != 1 || len(items) != 1 || items[0].DraftID != "visible" || items[0].DraftJobID != source.ID {
		t.Fatalf("pool: %+v %v", items, err)
	}
	// 两条互相冲突的人工切片单独均不足 50%，合并刚好 50%。只展示胜出项时也要保留这一判定。
	for _, all := range []bool{false, true} {
		w := request(http.MethodGet, fmt.Sprintf("/segments?bvid=%s&all=%t", source.BVID, all), "", http.StatusOK)
		var playback struct {
			Segments []model.Segment `json:"session_segments"`
		}
		want := 2
		if all {
			want++
		}
		if err := json.Unmarshal(w.Body.Bytes(), &playback); err != nil || len(playback.Segments) != want || playback.Segments[want-1].UUID != "ai-visible" {
			t.Fatal(err, w.Body.String())
		}
	}
	if drafts, err := s.feedbackDrafts([]uint{session.ID}); err != nil || len(drafts) != 4 {
		t.Fatalf("missing feedback reference: %+v %v", drafts, err)
	}
	other := model.AIAnalysisJob{SessionID: session.ID, Status: "done", DraftsJSON: source.DraftsJSON}
	if err := s.db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	stale := fmt.Sprintf(`{"draft_job_id":%d}`, source.ID)
	request(http.MethodPost, "/adopt", stale, http.StatusConflict)
	request(http.MethodPost, "/visible/dismiss", stale, http.StatusConflict)
	request(http.MethodPatch, "/visible", stale, http.StatusConflict)
	current := read()
	if current.ID != other.ID || current.DraftJobID != other.ID || len(current.Drafts) != 1 {
		t.Fatalf("stale write: %+v", current)
	}
	if err := s.db.Create(&model.AIAnalysisJob{SessionID: session.ID, Status: "done"}).Error; err != nil {
		t.Fatal(err)
	}
	if result := read(); result.DraftJobID != result.ID || result.Drafts == nil || len(result.Drafts) > 0 {
		t.Fatalf("empty result: %+v", result)
	}
	if tasks, _, _, err := s.buildCollabTaskPool(""); err != nil || len(tasks) != 0 {
		t.Fatalf("resurrected draft: %+v %v", tasks, err)
	}
	if drafts, err := s.feedbackDrafts([]uint{session.ID}); err != nil || len(drafts) != 0 {
		t.Fatalf("stale feedback reference: %+v %v", drafts, err)
	}
}

func TestCollabReadFailureIsNotCachedAsEmpty(t *testing.T) {
	s, _, _, _ := setupCollabTestServer(t)
	router := s.RouterWithMode(false)
	if err := s.db.Migrator().RenameTable(&model.FeedbackReport{}, "unavailable_reports"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/collab/tasks", "/api/v1/site/info"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusInternalServerError || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") || strings.Contains(w.Body.String(), "feedback_reports") {
			t.Fatalf("%s: %d %v %s", path, w.Code, w.Header(), w.Body)
		}
	}
	if err := s.db.Migrator().RenameTable("unavailable_reports", "feedback_reports"); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/site/info", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("failed to recover: %d %s", w.Code, w.Body)
	}
}
