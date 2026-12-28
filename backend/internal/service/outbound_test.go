package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/observability"
)

func TestOutboundAIWorker(t *testing.T) {
	a, _, start, release := schedulerFixture(t)
	collector := observability.NewCollector(nil)
	a.SetCallSink(collector)
	job, err := a.StartAnalysis(1, "")
	if err != nil {
		t.Fatal(err)
	}
	waitAnalysis(t, start)
	release <- struct{}{}
	waitIdle(t, a)

	calls := collector.Calls(nil, 10, nil).Items
	if len(calls) != 1 || calls[0].AIJobID != job.ID || calls[0].Traffic != observability.TrafficBackground ||
		calls[0].Operation != "external_analyze" || calls[0].Provider != observability.ProviderAI || calls[0].ErrorKind != "" {
		t.Fatalf("worker calls: %+v", calls)
	}
}

func TestOutboundSyncNotification(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	collector := observability.NewCollector(nil)
	alerts := NewAlertService(openTestDBForAI(t))
	alerts.SetCallSink(collector)
	ctx, stop := withTaskHeartbeat(t.Context(), alerts.db, &model.SyncTaskRun{}, 77, "test")
	defer stop()
	if err := alerts.postJSON(ctx, srv.URL+"/secret-path", "secret-message", "secret-token"); err != nil {
		t.Fatal(err)
	}
	calls := collector.Calls(nil, 10, nil).Items
	if len(calls) != 1 || calls[0].SyncRunID != 77 || calls[0].Provider != observability.ProviderNotify ||
		calls[0].Operation != "push" || *calls[0].StatusCode != 204 || *calls[0].ResponseBytes != 0 {
		t.Fatalf("notification calls: %+v", calls)
	}
	if raw, err := json.Marshal(calls); err != nil || strings.Contains(string(raw), "secret") {
		t.Fatal("notification contents entered metadata")
	}
}

func TestOutboundAnthropicSDKRetries(t *testing.T) {
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if requests.Add(1) == 1 {
			w.Header().Set("Retry-After-Ms", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`{"id":"msg-test","type":"message","role":"assistant","content":[{"type":"text","text":"ok"}]}`))
	}))
	defer srv.Close()
	a := NewAIAutoTagService(&config.Config{}, openTestDBForAI(t), nil, nil, nil)
	collector := observability.NewCollector(nil)
	ctx := observability.WithSink(t.Context(), collector)
	cfg := AIConfig{Provider: AIProviderAnthropic, BaseURL: srv.URL, APIKey: "test-key", Model: "test-model"}
	if res := a.TestProviderConnection(ctx, &cfg); !res.OK {
		t.Fatalf("local SDK response: %+v", res)
	}
	calls := collector.Calls(nil, 10, nil).Items
	if len(calls) != 2 || calls[0].Operation != "anthropic_test" || calls[0].ErrorKind != observability.ErrorRateLimit ||
		calls[0].OperationID != calls[1].OperationID || calls[1].Attempt != 2 || calls[1].ErrorKind != "" || *calls[1].ResponseBytes == 0 {
		t.Fatalf("SDK retries: %+v", calls)
	}
}

func TestOutboundAnthropicStreamError(t *testing.T) {
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"busy\"}}\n\n"))
	}))
	defer srv.Close()
	a := NewAIAutoTagService(&config.Config{}, nil, nil, nil, nil)
	collector := observability.NewCollector(nil)
	ctx := observability.WithSink(t.Context(), collector)
	cfg := AIConfig{Provider: AIProviderAnthropic, BaseURL: srv.URL, APIKey: "test-key", Model: "test-model"}
	if _, _, _, err := a.callAnthropicVisionJSON(ctx, cfg, "", "hello", nil, nil); err == nil {
		t.Fatal("expected stream error")
	}
	calls := collector.Calls(nil, 10, nil).Items
	if len(calls) != 1 || calls[0].Operation != "anthropic_messages" || calls[0].ErrorKind != observability.ErrorProvider ||
		*calls[0].StatusCode != 200 || *calls[0].ResponseBytes == 0 {
		t.Fatalf("SDK stream failure: %+v", calls)
	}
}
