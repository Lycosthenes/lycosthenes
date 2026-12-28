package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/observability"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func openTestDBForAI(t *testing.T) *gorm.DB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.AppSetting{}, &model.AIAnalysisJob{}, &model.SystemAlert{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestClassifyUpstreamAIError(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		body     string
		wantKind string
	}{
		{"openai 429 insufficient_quota", 429, `{"error":{"code":"insufficient_quota","message":"You exceeded your current quota"}}`, AIErrorQuotaExhausted},
		{"anthropic 400 low credit", 400, `{"error":{"message":"Your credit balance is too low to access the Anthropic API"}}`, AIErrorQuotaExhausted},
		{"http 402 payment required", 402, `Payment Required`, AIErrorQuotaExhausted},
		{"relay cn balance empty", 403, `{"error":"当前账号余额不足，请充值"}`, AIErrorQuotaExhausted},
		{"401 invalid key", 401, `{"error":{"code":"invalid_api_key"}}`, AIErrorAuth},
		{"429 normal rpm limit", 429, `{"error":{"code":"rate_limit_exceeded","message":"Rate limit reached"}}`, AIErrorRateLimit},
		{"503 provider down", 503, `Service Unavailable`, AIErrorProviderDown},
	}
	for _, tc := range cases {
		kind, _ := ClassifyUpstreamAIError(tc.status, tc.body, nil)
		if kind != tc.wantKind {
			t.Errorf("%s: got kind=%q, want %q", tc.name, kind, tc.wantKind)
		}
	}
}

func TestAIQuotaGuardAndAlertDedup(t *testing.T) {
	db := openTestDBForAI(t)
	alerts := NewAlertService(db)
	aiSvc := NewAIAutoTagService(&config.Config{}, db, nil, nil, nil)
	aiSvc.SetAlertService(alerts)

	// 保存 OpenAI 配置：日上限 2 场、月预算 $1.00、预警线 80%
	_, err := aiSvc.SaveAIConfig(AIConfig{
		Provider:         AIProviderOpenAI,
		BaseURL:          "https://api.openai.com/v1",
		APIKey:           "sk-test-1234567890",
		Model:            "gpt-4o-mini",
		DailyMaxJobs:     2,
		MonthlyBudget:    1.0,
		InputPricePer1M:  0.15,
		OutputPricePer1M: 0.60,
		WarnThresholdPct: 80,
	}, false)
	if err != nil {
		t.Fatalf("SaveAIConfig: %v", err)
	}

	// 初始应当放行
	if err := aiSvc.CheckQuotaBeforeRun(false, false); err != nil {
		t.Fatalf("expected initial check ok, got %v", err)
	}

	// 写入 1 条耗费 $0.85 的任务（触发 85% >= 80% 软预警，但未达 100%）
	db.Create(&model.AIAnalysisJob{
		SessionID:     1,
		Provider:      AIProviderOpenAI,
		Status:        AIJobStatusDone,
		Model:         "gpt-4o-mini",
		InputTokens:   500000,
		OutputTokens:  20000,
		EstimatedCost: 0.85,
		CreatedAt:     time.Now(),
	})

	snap := aiSvc.GetQuotaSnapshot()
	if snap.Status != "warning" {
		t.Fatalf("expected status=warning, got %s (%s)", snap.Status, snap.StatusReason)
	}
	aiSvc.CheckQuotaAfterJob()
	// 连续调用两次，周期键去重应只产生 1 条月度预警
	aiSvc.CheckQuotaAfterJob()

	list, unacked, err := alerts.ListAlerts(20, false)
	if err != nil || len(list) != 1 || unacked != 1 {
		t.Fatalf("expected 1 deduped warning alert, got len=%d unacked=%d err=%v", len(list), unacked, err)
	}

	// 再写入第 2 条任务（达到 DailyMaxJobs = 2 & MonthlyBudget > 1.0）
	db.Create(&model.AIAnalysisJob{
		SessionID:     2,
		Provider:      AIProviderOpenAI,
		Status:        AIJobStatusDone,
		Model:         "gpt-4o-mini",
		InputTokens:   100000,
		OutputTokens:  10000,
		EstimatedCost: 0.20,
		CreatedAt:     time.Now(),
	})

	err = aiSvc.CheckQuotaBeforeRun(false, false)
	if !errors.Is(err, ErrAIQuotaBlocked) {
		t.Fatalf("expected ErrAIQuotaBlocked, got %v", err)
	}
	// 手动越权 ignoreBudget=true 应当放行
	if err := aiSvc.CheckQuotaBeforeRun(false, true); err != nil {
		t.Fatalf("expected ignoreBudget=true allowed, got %v", err)
	}

	// 模拟上游欠费报错，触发熔断器
	aiSvc.recordJobFailure(AIErrorQuotaExhausted, "insufficient_quota")
	if !aiSvc.LoadAIConfig().CircuitBroken {
		t.Fatalf("expected circuit breaker tripped on quota_exhausted")
	}
	if _, err := aiSvc.ResetCircuitBreaker(); err != nil {
		t.Fatalf("ResetCircuitBreaker: %v", err)
	}
	if aiSvc.LoadAIConfig().CircuitBroken {
		t.Fatalf("expected circuit breaker cleared after reset")
	}
}

func TestExternalProviderProtocol(t *testing.T) {
	// 模拟外部识别引擎（如本地私有 vision-tagger serve）
	var gotReq ExternalAnalyzeRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true,"engine":"mock-vision"}`))
			return
		}
		if r.URL.Path == "/analyze" {
			if r.Header.Get("Authorization") != "Bearer ext-secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewDecoder(r.Body).Decode(&gotReq)
			_ = json.NewEncoder(w).Encode(ExternalAnalyzeResponse{
				Model:          "mock-vision-v3",
				Summary:        "mock ok",
				FramesAnalyzed: 300,
				Segments: []ExternalAnalyzeSegment{
					{StartTime: 0, EndTime: 1800, Kind: "game", GameName: "Slay the Spire", Confidence: 95},
				},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	db := openTestDBForAI(t)
	aiSvc := NewAIAutoTagService(&config.Config{}, db, nil, nil, nil)
	_, err := aiSvc.SaveAIConfig(AIConfig{
		Provider: AIProviderExternal,
		BaseURL:  srv.URL,
		APIKey:   "ext-secret",
	}, false)
	if err != nil {
		t.Fatalf("SaveAIConfig: %v", err)
	}

	testRes := aiSvc.TestProviderConnection(context.Background(), nil)
	if !testRes.OK {
		t.Fatalf("expected external health check OK, got %+v", testRes)
	}

	extResp, err := aiSvc.callExternalAnalyze(context.Background(), aiSvc.LoadAIConfig(), ExternalAnalyzeRequest{
		SessionID:  42,
		StreamDate: "2026-12-23",
		BVID:       "BV1xx411c7mD",
	})
	if err != nil {
		t.Fatalf("callExternalAnalyze: %v", err)
	}
	if gotReq.SessionID != 42 || len(extResp.Segments) != 1 || extResp.FramesAnalyzed != 300 {
		t.Fatalf("unexpected external roundtrip: req=%+v resp=%+v", gotReq, extResp)
	}
}

func TestOpenAIStreamingVisionAndFallback(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		calls++
		var reqBody map[string]any
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		if reqBody["stream"] != true {
			t.Errorf("expected stream=true in OpenAI Responses payload, got %v", reqBody["stream"])
		}
		if _, ok := reqBody["input"]; !ok {
			t.Errorf("expected input field in OpenAI Responses payload, got %+v", reqBody)
		}
		// 第 1 次模拟部分中转网关不支持 text.format / max_output_tokens 返回 400
		if _, hasTextFmt := reqBody["text"]; hasTextFmt {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"text.format is not supported"}}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		events := []string{
			"event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_1\",\"status\":\"in_progress\"}}",
			"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"{\\\"summary\\\":\\\"ok\\\",\"}\n",
			"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"\\\"segments\\\":[{\\\"start_time\\\":0,\\\"end_time\\\":600,\\\"game_name\\\":\\\"Balatro\\\"}]}\"}",
			"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"status\":\"completed\",\"usage\":{\"input_tokens\":1234,\"output_tokens\":56}}}",
		}
		for _, e := range events {
			_, _ = w.Write([]byte(e + "\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer srv.Close()

	if got := buildOpenAIResponsesEndpoint("https://example.com/v1/chat/completions"); got != "https://example.com/v1/responses" {
		t.Fatalf("expected /chat/completions to normalize to /responses, got %s", got)
	}

	db := openTestDBForAI(t)
	aiSvc := NewAIAutoTagService(&config.Config{}, db, nil, nil, nil)
	cfg := AIConfig{
		Provider:   AIProviderOpenAI,
		BaseURL:    srv.URL + "/v1",
		APIKey:     "sk-stream-test",
		Model:      "gpt-4o-mini",
		TimeoutSec: 30,
	}

	collector := observability.NewCollector(nil)
	ctx := observability.WithSink(t.Context(), collector)
	text, inTok, outTok, err := aiSvc.callOpenAIVisionJSON(ctx, cfg, "sys", "usr", []string{"ZmFrZQ=="})
	if err != nil {
		t.Fatalf("callOpenAIVisionJSON failed: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected 2 calls (initial + minimal Responses fallback), got %d", calls)
	}
	if inTok != 1234 || outTok != 56 {
		t.Fatalf("unexpected token usage: in=%d out=%d", inTok, outTok)
	}
	want := `{"summary":"ok","segments":[{"start_time":0,"end_time":600,"game_name":"Balatro"}]}`
	if text != want {
		t.Fatalf("unexpected assembled stream text: got %q, want %q", text, want)
	}

	// 验证连通性测试同样走 /v1/responses 流式 SSE
	testRes := aiSvc.TestProviderConnection(ctx, &cfg)
	records := collector.Calls(nil, 10, nil).Items
	if len(records) != 3 || records[0].Operation != "openai_responses" || *records[0].StatusCode != 400 ||
		records[0].OperationID != records[1].OperationID || records[1].Attempt != 2 || *records[1].StatusCode != 200 ||
		records[2].Operation != "openai_test" || records[2].Attempt != 1 {
		t.Fatalf("streaming and fallback records: %+v", records)
	}
	if !testRes.OK || testRes.Endpoint != srv.URL+"/v1/responses" {
		t.Fatalf("TestProviderConnection streaming failed: %+v", testRes)
	}
}
