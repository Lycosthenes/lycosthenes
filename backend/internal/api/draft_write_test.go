package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
)

func TestDraftWriteConflictAndInvalidSelection(t *testing.T) {
	s, sess, game, _ := setupCollabTestServer(t)
	s.aiSvc = service.NewAIAutoTagService(s.cfg, s.db, nil, nil, s.consensus)
	job := model.AIAnalysisJob{
		SessionID: sess.ID, Status: service.AIJobStatusDone, BVID: "BVSample",
		DraftsJSON: fmt.Sprintf(`[{"id":"one","status":"pending","start_time":10,"end_time":90,"matched_game_id":%d}]`, game.ID),
	}
	if err := s.db.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.POST("/:id/adopt", s.handleAdoptSessionAIDrafts)
	router.POST("/:id/dismiss/:draftId", s.handleDismissSessionAIDraft)
	for _, tc := range []struct {
		action, body string
		status       int
	}{
		{"adopt", `{"draft_ids":5}`, http.StatusBadRequest},
		{"adopt", `{"draft_ids":["one"]}`, http.StatusOK},
		{"dismiss/one", "", http.StatusConflict},
	} {
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/%d/%s", sess.ID, tc.action), strings.NewReader(tc.body))
		req.Header.Set("X-Private-User-ID", "test-adopter")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Fatalf("%s expected %d got %d: %s", tc.action, tc.status, w.Code, w.Body)
		}
	}
	var count int64
	if err := s.db.Model(&model.Segment{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatal(count, err)
	}
}
