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

func TestActiveAIJobsPreventDeletionAndSessionMerge(t *testing.T) {
	s, src, _, _ := setupCollabTestServer(t)
	dst := model.StreamSession{StreamDate: src.StreamDate, Title: "destination", Videos: []model.Video{{BVID: "BVtarget", Duration: 8000, SourceType: model.SourceOfficial}}}
	if err := s.db.Create(&dst).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&model.AIAnalysisJob{SessionID: dst.ID, Status: "done"}).Error; err != nil {
		t.Fatal(err)
	}
	job := model.AIAnalysisJob{SessionID: src.ID, Status: "queued"}
	if err := s.db.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.DELETE("/ai-jobs/:sessionId", s.handleAdminDeleteSessionAIJobs)
	router.POST("/merge", s.handleAdminMergeSessions)
	check := func(method, path, body string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		if w.Code != want {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	path := fmt.Sprintf("/ai-jobs/%d", src.ID)
	check(http.MethodDelete, path, "", http.StatusConflict)
	if err := s.db.Model(&job).Update("status", "running").Error; err != nil {
		t.Fatal(err)
	}
	check(http.MethodPost, "/merge", fmt.Sprintf(`{"source_session_id":%d,"target_session_id":%d}`, src.ID, dst.ID), http.StatusConflict)
	syncSvc := service.NewStreamSyncService(s.cfg, s.db, nil, s.consensus)
	if merged, _, details, err := syncSvc.AutoRepairSplitSessions(); err != nil || merged != 0 || len(details) == 0 {
		t.Fatalf("auto merge: %d %v %v", merged, details, err)
	}
	var saved model.AIAnalysisJob
	if err := s.db.First(&saved, job.ID).Error; err != nil || saved.SessionID != src.ID || saved.Status != "running" {
		t.Fatalf("active task changed: %+v %v", saved, err)
	}
	if err := s.db.Model(&job).Update("status", "done").Error; err != nil {
		t.Fatal(err)
	}
	check(http.MethodDelete, path, "", http.StatusOK)
}
