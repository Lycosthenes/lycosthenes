package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
)

func newRunningAnalysis(t *testing.T) (*AIAutoTagService, model.StreamSession, uint) {
	t.Helper()
	db := openTestDBForAI(t)
	svc := NewAIAutoTagService(&config.Config{}, db, nil, nil, nil)
	sess := model.StreamSession{ID: 42, Videos: []model.Video{{BVID: "BV1TEST00001", Duration: 100}}}
	job := model.AIAnalysisJob{SessionID: sess.ID, Status: AIJobStatusRunning, WorkerID: svc.workerID}
	if err := db.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	return svc, sess, job.ID
}

func TestAIExternalAnalysisJob(t *testing.T) {
	svc, sess, id := newRunningAnalysis(t)
	if err := svc.db.AutoMigrate(&model.Game{}); err != nil {
		t.Fatal(err)
	}
	game := model.Game{Name: "Local Game"}
	if err := svc.db.Create(&game).Error; err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/analyze" {
			t.Errorf("unexpected endpoint %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(ExternalAnalyzeResponse{
			Model: "local-model", Summary: "summary", FramesAnalyzed: 30,
			Segments: []ExternalAnalyzeSegment{{GameID: game.ID, EndTime: 100}},
		})
	}))
	defer server.Close()
	cfg := AIConfig{Provider: AIProviderExternal, BaseURL: server.URL}
	svc.runAnalysisJob(context.Background(), id, sess, sess.Videos[0], cfg, AnalysisOptions{})
	job, err := svc.GetLatestJob(sess.ID)
	if err != nil || job == nil {
		t.Fatalf("load job: %v", err)
	}
	if job.Status != AIJobStatusDone || job.Provider != AIProviderExternal || job.Model != "local-model" ||
		job.Summary != "summary" || job.FramesAnalyzed != 30 || job.Progress != 100 || job.FinishedAt == nil ||
		len(job.Drafts) != 1 || job.Drafts[0].GameName != game.Name {
		t.Fatalf("unexpected result: %+v", job)
	}
}

func TestAILLMAnalysisJobNoFrames(t *testing.T) {
	svc, sess, id := newRunningAnalysis(t)
	svc.runAnalysisJob(context.Background(), id, sess, sess.Videos[0], AIConfig{Provider: AIProviderOpenAI}, AnalysisOptions{})
	job, err := svc.GetLatestJob(sess.ID)
	if err != nil || job == nil || job.Status != AIJobStatusFailed || job.Progress != 18 ||
		job.ErrorMsg != "无法提取足够的雪碧图缩略帧" || job.ErrorKind != "" || job.FinishedAt == nil {
		t.Fatalf("unexpected result: %+v, %v", job, err)
	}
	if cfg := svc.LoadAIConfig(); cfg.ConsecutiveFailures != 0 {
		t.Fatal("a local error should not count against the provider")
	}
}

func TestAIAnalysisJobFinalizedOnce(t *testing.T) {
	svc, sess, id := newRunningAnalysis(t)
	failure := &upstreamAIError{Kind: AIErrorProviderDown, Message: "offline"}
	svc.finishAnalysisJob(id, &sess, analysisResult{}, failure, time.Now())
	svc.finishAnalysisJob(id, &sess, analysisResult{}, failure, time.Now())
	svc.finishAnalysisJob(id, &sess, analysisResult{}, nil, time.Now())
	job, err := svc.GetLatestJob(sess.ID)
	if err != nil || job == nil || job.Status != AIJobStatusFailed || job.ErrorKind != failure.Kind || job.ErrorMsg != failure.Message {
		t.Fatalf("unexpected result: %+v, %v", job, err)
	}
	if got := svc.LoadAIConfig().ConsecutiveFailures; got != 1 {
		t.Fatalf("got %d provider failures, want 1", got)
	}
}

func TestAICanceledJobIgnoresLateUpdates(t *testing.T) {
	svc, sess, id := newRunningAnalysis(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc.cancelFuncs[id] = cancel
	canceled, err := svc.CancelJob(id)
	if err != nil || ctx.Err() != context.Canceled {
		t.Fatalf("cancel: %v, ctx: %v", err, ctx.Err())
	}
	svc.updateRunningJob(id, map[string]any{"stage": "late", "progress": 95})
	svc.finishAnalysisJob(id, &sess, analysisResult{InputTokens: 111}, nil, time.Now())
	svc.finishAnalysisJob(id, &sess, analysisResult{}, &upstreamAIError{Kind: AIErrorProviderDown}, time.Now())
	job, err := svc.GetLatestJob(sess.ID)
	if err != nil || job == nil || job.Status != AIJobStatusCanceled || job.Stage != canceled.Stage ||
		job.Progress != canceled.Progress || job.InputTokens != 0 || job.ErrorKind != "canceled" {
		t.Fatalf("unexpected result: %+v, %v", job, err)
	}
	if got := svc.LoadAIConfig().ConsecutiveFailures; got != 0 {
		t.Fatalf("late provider failure counted for canceled job: %d", got)
	}
}
