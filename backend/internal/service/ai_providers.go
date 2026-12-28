package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"biliup-clip/backend/internal/observability"
	"biliup-clip/backend/internal/pkg/bilibili"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// upstreamAIError 携带已分类的错误类型，供外层记录与触发熔断器
type upstreamAIError struct {
	Kind       string
	StatusCode int
	Message    string
}

func (e *upstreamAIError) Error() string {
	return e.Message
}

// ExternalAnalyzePart 描述传递给外部识别引擎的单个分P时间轴与雪碧图目录元数据
type ExternalAnalyzePart struct {
	BVID        string                  `json:"bvid,omitempty"`
	Page        int                     `json:"page"`
	CID         int64                   `json:"cid"`
	Duration    int                     `json:"duration"`
	StartOffset int                     `json:"start_offset"`
	PartTitle   string                  `json:"part_title"`
	Videoshot   *bilibili.VideoshotData `json:"videoshot,omitempty"`
}

// ExternalAnalyzeRequest 通用外部视觉识别引擎协议请求体（POST {base_url}/analyze）
// 跳过拼图与 Prompt，直接传递结构化场次信息、对齐好的分P时间轴与雪碧图目录，支持本地私有引擎或自定义 Python/Go 服务无缝接入。
type ExternalAnalyzeRequest struct {
	SessionID  uint                  `json:"session_id"`
	StreamDate string                `json:"stream_date"`
	Title      string                `json:"title"`
	AllTitles  []string              `json:"all_titles"`
	BVID       string                `json:"bvid"`
	SourceType string                `json:"source_type"`
	Variant    string                `json:"variant"`
	Duration   int                   `json:"duration"`
	OffsetSec  float64               `json:"offset_sec"`
	Parts      []ExternalAnalyzePart `json:"parts"`
}

// ExternalAnalyzeSegment 外部识别引擎返回的单条游戏/环节分段（与 LLM 输出同构，可选直传 game_id）
type ExternalAnalyzeSegment struct {
	StartTime  float64 `json:"start_time"`
	EndTime    float64 `json:"end_time"`
	Kind       string  `json:"kind"` // game | category
	GameID     uint    `json:"game_id,omitempty"`
	GameName   string  `json:"game_name"`
	Platform   string  `json:"platform,omitempty"`
	SubTag     string  `json:"sub_tag,omitempty"`
	Note       string  `json:"note,omitempty"`
	Confidence int     `json:"confidence"`
	Evidence   string  `json:"evidence,omitempty"`
}

// ExternalAnalyzeResponse 外部识别引擎返回的完整结果
type ExternalAnalyzeResponse struct {
	Model          string                   `json:"model,omitempty"`
	Summary        string                   `json:"summary,omitempty"`
	FramesAnalyzed int                      `json:"frames_analyzed,omitempty"`
	Segments       []ExternalAnalyzeSegment `json:"segments"`
}

// AITestResult 返回给管理后台「测试连通性」按钮的诊断结果
type AITestResult struct {
	OK        bool   `json:"ok"`
	Provider  string `json:"provider"`
	Model     string `json:"model"`
	Endpoint  string `json:"endpoint"`
	LatencyMS int64  `json:"latency_ms"`
	Message   string `json:"message"`
	ErrorKind string `json:"error_kind,omitempty"`
}

func (a *AIAutoTagService) callVisionLLMJSON(
	ctx context.Context,
	cfg AIConfig,
	systemPrompt string,
	userPrompt string,
	jpegBase64List []string,
	jsonSchema map[string]any,
) (string, int64, int64, error) {
	switch cfg.Provider {
	case AIProviderOpenAI:
		return a.callOpenAIVisionJSON(ctx, cfg, systemPrompt, userPrompt, jpegBase64List)
	case AIProviderAnthropic:
		return a.callAnthropicVisionJSON(ctx, cfg, systemPrompt, userPrompt, jpegBase64List, jsonSchema)
	default:
		return "", 0, 0, fmt.Errorf("不支持的 LLM Provider: %s", cfg.Provider)
	}
}

// buildOpenAIResponsesEndpoint 规范化 OpenAI 兼容 /responses 端点 URL
func buildOpenAIResponsesEndpoint(baseURL string) string {
	endpoint := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(endpoint, "/chat/completions") {
		endpoint = strings.TrimSuffix(endpoint, "/chat/completions")
	}
	if !strings.HasSuffix(endpoint, "/responses") {
		endpoint += "/responses"
	}
	return endpoint
}

// callOpenAIVisionJSON 使用 OpenAI Responses API (/v1/responses) 多模态流式 SSE 协议
func (a *AIAutoTagService) callOpenAIVisionJSON(
	ctx context.Context,
	cfg AIConfig,
	systemPrompt string,
	userPrompt string,
	jpegBase64List []string,
) (string, int64, int64, error) {
	ctx = observability.WithOperation(ctx, observability.ProviderAI, "openai_responses")
	endpoint := buildOpenAIResponsesEndpoint(cfg.BaseURL)

	userContent := make([]map[string]any, 0, len(jpegBase64List)+1)
	for _, b64 := range jpegBase64List {
		userContent = append(userContent, map[string]any{
			"type":      "input_image",
			"image_url": "data:image/jpeg;base64," + b64,
			"detail":    "high",
		})
	}
	userContent = append(userContent, map[string]any{
		"type": "input_text",
		"text": userPrompt,
	})

	callTimeout := time.Duration(cfg.TimeoutSec) * time.Second
	if callTimeout < 60*time.Second {
		callTimeout = 360 * time.Second
	}

	doCall := func(withOptionalParams bool) (string, int64, int64, int, string, error) {
		reqCtx, cancel := context.WithTimeout(ctx, callTimeout)
		defer cancel()

		payload := map[string]any{
			"model": cfg.Model,
			"input": []map[string]any{
				{
					"role":    "user",
					"content": userContent,
				},
			},
			"stream": true,
		}
		if strings.TrimSpace(systemPrompt) != "" {
			payload["instructions"] = systemPrompt
		}
		if withOptionalParams {
			payload["max_output_tokens"] = 4096
			payload["text"] = map[string]any{
				"format": map[string]any{
					"type": "json_object",
				},
			}
		}
		bodyBytes, err := json.Marshal(payload)
		if err != nil {
			return "", 0, 0, 0, "", err
		}
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return "", 0, 0, 0, "", err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		if cfg.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
		}

		// 流式长连接由 reqCtx 统一控制超时，不设固定 http.Client.Timeout 以免大拼图推理中途被硬掐断
		resp, err := observability.Do(&http.Client{}, req, observability.ProviderAI, "openai_responses")
		if err != nil {
			return "", 0, 0, 0, "", err
		}
		defer resp.Body.Close()

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			rawErr, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
			return "", 0, 0, resp.StatusCode, string(rawErr), fmt.Errorf("HTTP %d", resp.StatusCode)
		}

		text, inTok, outTok, rawErrBody, err := readOpenAIResponsesStreamOrJSON(resp)
		if err != nil {
			return "", inTok, outTok, resp.StatusCode, rawErrBody, err
		}
		return strings.TrimSpace(text), inTok, outTok, resp.StatusCode, "", nil
	}

	text, inTok, outTok, status, rawErrBody, err := doCall(true)
	if err != nil && (status == 400 || status == 422) {
		// 部分中转网关/推理模型不支持 text.format=json_object 或 max_output_tokens，自动降级为最简 Responses 流式重试
		log.Printf("⚠️ [AIAutoTag] OpenAI Responses stream returned %d with optional params, retrying minimal stream", status)
		text, inTok, outTok, status, rawErrBody, err = doCall(false)
	}
	if err != nil {
		kind, friendly := ClassifyUpstreamAIError(status, rawErrBody, err)
		return "", inTok, outTok, &upstreamAIError{Kind: kind, StatusCode: status, Message: friendly}
	}
	return text, inTok, outTok, nil
}

// readOpenAIResponsesStreamOrJSON 解析 OpenAI Responses API 的 text/event-stream SSE 响应；
// 若上游忽略了 stream:true 返回普通 application/json Responses 对象，也自动无缝兼容解析。
func readOpenAIResponsesStreamOrJSON(resp *http.Response) (string, int64, int64, string, error) {
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	rawAll, err := readOpenAIResponsesChunks(resp.Body, strings.Contains(ct, "application/json") && !strings.Contains(ct, "event-stream"))
	if err != nil {
		observability.MarkProviderError(resp)
		return "", rawAll.inputTokens, rawAll.outputTokens, rawAll.rawErr, err
	}
	return rawAll.text, rawAll.inputTokens, rawAll.outputTokens, "", nil
}

type openAIStreamAcc struct {
	text         string
	inputTokens  int64
	outputTokens int64
	rawErr       string
}

type openAIResponsesUsage struct {
	InputTokens      int64 `json:"input_tokens"`
	OutputTokens     int64 `json:"output_tokens"`
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
}

func (u *openAIResponsesUsage) applyTo(inTok, outTok *int64) {
	if u == nil {
		return
	}
	if u.InputTokens > 0 {
		*inTok = u.InputTokens
	} else if u.PromptTokens > 0 {
		*inTok = u.PromptTokens
	}
	if u.OutputTokens > 0 {
		*outTok = u.OutputTokens
	} else if u.CompletionTokens > 0 {
		*outTok = u.CompletionTokens
	}
}

type openAIResponsesError struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	Code    any    `json:"code"`
}

type openAIResponseObject struct {
	Status     string                `json:"status"`
	OutputText string                `json:"output_text"`
	Output     []openAIResponseItem  `json:"output"`
	Usage      *openAIResponsesUsage `json:"usage,omitempty"`
	Error      *openAIResponsesError `json:"error,omitempty"`
}

type openAIResponseItem struct {
	Type    string                   `json:"type"`
	Role    string                   `json:"role"`
	Content []openAIResponsePartItem `json:"content"`
}

type openAIResponsePartItem struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func extractResponseObjectText(obj *openAIResponseObject) string {
	if obj == nil {
		return ""
	}
	if strings.TrimSpace(obj.OutputText) != "" {
		return obj.OutputText
	}
	var sb strings.Builder
	for _, item := range obj.Output {
		for _, part := range item.Content {
			if part.Text != "" {
				sb.WriteString(part.Text)
			}
		}
	}
	return sb.String()
}

func readOpenAIResponsesChunks(body io.Reader, forceNonStreamJSON bool) (openAIStreamAcc, error) {
	parseSingleJSON := func(raw []byte) (openAIStreamAcc, error) {
		var parsed struct {
			openAIResponseObject
			// 兜底兼容：若某些网关忽略 /responses 仍返回 chat/completions 格式 JSON
			Choices []struct {
				Message struct {
					Content any `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return openAIStreamAcc{rawErr: string(raw)}, fmt.Errorf("解析 OpenAI Responses 响应失败: %w", err)
		}
		var inTok, outTok int64
		parsed.Usage.applyTo(&inTok, &outTok)
		if parsed.Error != nil && parsed.Error.Message != "" {
			return openAIStreamAcc{inputTokens: inTok, outputTokens: outTok, rawErr: string(raw)}, errors.New(parsed.Error.Message)
		}
		if parsed.Status == "failed" {
			return openAIStreamAcc{inputTokens: inTok, outputTokens: outTok, rawErr: string(raw)}, errors.New("上游 Responses 任务返回 failed 状态")
		}
		txt := extractResponseObjectText(&parsed.openAIResponseObject)
		if strings.TrimSpace(txt) == "" && len(parsed.Choices) > 0 {
			txt = extractOpenAIContentText(parsed.Choices[0].Message.Content)
		}
		if strings.TrimSpace(txt) == "" {
			return openAIStreamAcc{inputTokens: inTok, outputTokens: outTok, rawErr: string(raw)}, errors.New("Responses API 返回空输出内容")
		}
		return openAIStreamAcc{
			text:         txt,
			inputTokens:  inTok,
			outputTokens: outTok,
		}, nil
	}

	if forceNonStreamJSON {
		raw, err := io.ReadAll(io.LimitReader(body, 8<<20))
		if err != nil {
			return openAIStreamAcc{}, err
		}
		return parseSingleJSON(raw)
	}

	scanner := bufio.NewScanner(io.LimitReader(body, 16<<20))
	scanner.Buffer(make([]byte, 0, 64*1024), 4<<20)

	var sb strings.Builder
	var doneText string
	var completedText string
	var nonSSEBuf strings.Builder
	var inTok, outTok int64
	currentEvent := ""
	sawSSEData := false

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			currentEvent = ""
			continue
		}
		if strings.HasPrefix(line, ":") || strings.HasPrefix(line, "id:") || strings.HasPrefix(line, "retry:") {
			continue
		}
		if strings.HasPrefix(line, "event:") {
			currentEvent = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			continue
		}
		if !strings.HasPrefix(line, "data:") {
			if !sawSSEData && nonSSEBuf.Len() < (2<<20) {
				nonSSEBuf.WriteString(line)
			}
			continue
		}
		sawSSEData = true
		dataStr := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if dataStr == "" {
			continue
		}
		if dataStr == "[DONE]" {
			break
		}

		var ev struct {
			Type     string                  `json:"type"`
			Delta    any                     `json:"delta"`
			Text     string                  `json:"text"`
			Part     *openAIResponsePartItem `json:"part,omitempty"`
			Response *openAIResponseObject   `json:"response,omitempty"`
			Usage    *openAIResponsesUsage   `json:"usage,omitempty"`
			Error    *openAIResponsesError   `json:"error,omitempty"`
			Message  string                  `json:"message,omitempty"`
		}
		if err := json.Unmarshal([]byte(dataStr), &ev); err != nil {
			continue
		}
		evType := ev.Type
		if evType == "" {
			evType = currentEvent
		}

		if ev.Error != nil && ev.Error.Message != "" {
			return openAIStreamAcc{
				text:         sb.String(),
				inputTokens:  inTok,
				outputTokens: outTok,
				rawErr:       dataStr,
			}, errors.New(ev.Error.Message)
		}
		if evType == "error" {
			msg := strings.TrimSpace(ev.Message)
			if msg == "" {
				msg = "Responses 流式事件返回错误"
			}
			return openAIStreamAcc{
				text:         sb.String(),
				inputTokens:  inTok,
				outputTokens: outTok,
				rawErr:       dataStr,
			}, errors.New(msg)
		}
		if evType == "response.failed" || (ev.Response != nil && ev.Response.Status == "failed") {
			msg := "上游 Responses 任务执行失败"
			if ev.Response != nil && ev.Response.Error != nil && ev.Response.Error.Message != "" {
				msg = ev.Response.Error.Message
			}
			return openAIStreamAcc{
				text:         sb.String(),
				inputTokens:  inTok,
				outputTokens: outTok,
				rawErr:       dataStr,
			}, errors.New(msg)
		}

		ev.Usage.applyTo(&inTok, &outTok)
		if ev.Response != nil {
			ev.Response.Usage.applyTo(&inTok, &outTok)
			if t := extractResponseObjectText(ev.Response); strings.TrimSpace(t) != "" {
				completedText = t
			}
		}

		switch evType {
		case "response.output_text.delta":
			if s, ok := ev.Delta.(string); ok && s != "" {
				sb.WriteString(s)
			}
		case "response.output_text.done":
			if ev.Text != "" {
				doneText = ev.Text
			}
		case "response.content_part.done":
			if ev.Part != nil && ev.Part.Text != "" && doneText == "" {
				doneText = ev.Part.Text
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return openAIStreamAcc{
			text:         sb.String(),
			inputTokens:  inTok,
			outputTokens: outTok,
		}, err
	}

	if !sawSSEData && nonSSEBuf.Len() > 0 {
		return parseSingleJSON([]byte(nonSSEBuf.String()))
	}
	outText := sb.String()
	if strings.TrimSpace(outText) == "" {
		outText = doneText
	}
	if strings.TrimSpace(outText) == "" {
		outText = completedText
	}
	if strings.TrimSpace(outText) == "" {
		return openAIStreamAcc{
			inputTokens:  inTok,
			outputTokens: outTok,
		}, errors.New("流式响应结束但未收到有效文本内容")
	}
	return openAIStreamAcc{
		text:         outText,
		inputTokens:  inTok,
		outputTokens: outTok,
	}, nil
}

func extractOpenAIContentText(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		var sb strings.Builder
		for _, item := range v {
			if m, ok := item.(map[string]any); ok {
				if t, ok := m["text"].(string); ok {
					sb.WriteString(t)
				}
			}
		}
		return sb.String()
	default:
		return ""
	}
}

func (a *AIAutoTagService) buildAnthropicClient(cfg AIConfig, operation string) (anthropic.Client, bool) {
	opts := []option.RequestOption{option.WithMiddleware(observability.Middleware(observability.ProviderAI, operation))}
	if cfg.APIKey != "" {
		opts = append(opts, option.WithAPIKey(cfg.APIKey))
	}
	usingCustomBase := false
	if cfg.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(cfg.BaseURL))
		usingCustomBase = true
	} else if strings.TrimSpace(os.Getenv("ANTHROPIC_BASE_URL")) != "" {
		usingCustomBase = true
	}
	return anthropic.NewClient(opts...), usingCustomBase
}

func (a *AIAutoTagService) callAnthropicVisionJSON(
	ctx context.Context,
	cfg AIConfig,
	systemPrompt string,
	userPrompt string,
	jpegBase64List []string,
	jsonSchema map[string]any,
) (string, int64, int64, error) {
	ctx = observability.WithOperation(ctx, observability.ProviderAI, "anthropic_messages")
	client, usingCustomBase := a.buildAnthropicClient(cfg, "anthropic_messages")
	modelID := anthropic.Model(cfg.Model)

	wrapErr := func(err error) error {
		statusCode := 0
		body := err.Error()
		var apiErr *anthropic.Error
		if errors.As(err, &apiErr) {
			statusCode = apiErr.StatusCode
			if apiErr.RawJSON() != "" {
				body = apiErr.RawJSON()
			}
		}
		kind, friendly := ClassifyUpstreamAIError(statusCode, body, err)
		return &upstreamAIError{Kind: kind, StatusCode: statusCode, Message: friendly}
	}

	if !usingCustomBase {
		text, inTok, outTok, err := a.streamBetaVision(ctx, &client, modelID, systemPrompt, userPrompt, jpegBase64List, jsonSchema)
		if err == nil {
			return text, inTok, outTok, nil
		}
		var apiErr *anthropic.Error
		if !errors.As(err, &apiErr) || apiErr.StatusCode != 400 {
			return "", inTok, outTok, wrapErr(err)
		}
		log.Printf("⚠️ [AIAutoTag] Beta structured request returned 400, falling back to standard streaming: %v", err)
	}

	text, inTok, outTok, err := a.streamStandardVision(ctx, &client, modelID, systemPrompt, userPrompt, jpegBase64List, jsonSchema, true)
	if err == nil {
		return text, inTok, outTok, nil
	}
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) && apiErr.StatusCode == 400 {
		log.Printf("⚠️ [AIAutoTag] Proxy returned 400 on structured/thinking config, retrying plain streaming JSON")
		text2, in2, out2, err2 := a.streamStandardVision(ctx, &client, modelID, systemPrompt, userPrompt, jpegBase64List, nil, false)
		if err2 != nil {
			return "", in2, out2, wrapErr(err2)
		}
		return text2, in2, out2, nil
	}
	return "", inTok, outTok, wrapErr(err)
}

// callExternalAnalyze 调用外部识别引擎协议（POST {base_url}/analyze）
func (a *AIAutoTagService) callExternalAnalyze(
	ctx context.Context,
	cfg AIConfig,
	reqBody ExternalAnalyzeRequest,
) (*ExternalAnalyzeResponse, error) {
	endpoint := strings.TrimRight(cfg.BaseURL, "/")
	if !strings.HasSuffix(endpoint, "/analyze") {
		endpoint += "/analyze"
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	}

	client := &http.Client{Timeout: time.Duration(cfg.TimeoutSec) * time.Second}
	resp, err := observability.Do(client, req, observability.ProviderAI, "external_analyze")
	if err != nil {
		kind, friendly := ClassifyUpstreamAIError(0, "", err)
		return nil, &upstreamAIError{Kind: kind, StatusCode: 0, Message: friendly}
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, &upstreamAIError{Kind: AIErrorProviderDown, StatusCode: resp.StatusCode, Message: err.Error()}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		kind, friendly := ClassifyUpstreamAIError(resp.StatusCode, string(raw), fmt.Errorf("HTTP %d", resp.StatusCode))
		return nil, &upstreamAIError{Kind: kind, StatusCode: resp.StatusCode, Message: friendly}
	}

	var parsed ExternalAnalyzeResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		observability.MarkProviderError(resp)
		return nil, fmt.Errorf("外部识别引擎返回 JSON 解析失败: %w", err)
	}
	return &parsed, nil
}

// TestAssistConnection 测试 external 模式下挂接的辅助视觉 LLM 连通性
func (a *AIAutoTagService) TestAssistConnection(ctx context.Context, override *AIConfig) AITestResult {
	saved := a.LoadAIConfig()
	cfg := saved
	if override != nil {
		merged := *override
		if strings.TrimSpace(merged.AssistAPIKey) == "" || strings.TrimSpace(merged.AssistAPIKey) == maskSecretKeepEnds(saved.AssistAPIKey) {
			merged.AssistAPIKey = saved.AssistAPIKey
		}
		cfg = normalizeAIConfig(merged)
	}
	ap := strings.ToLower(strings.TrimSpace(cfg.AssistProvider))
	if ap != AIProviderOpenAI && ap != AIProviderAnthropic {
		return AITestResult{
			Provider: ap,
			Model:    cfg.AssistModel,
			Endpoint: cfg.AssistBaseURL,
			Message:  "尚未选择辅助视觉 LLM（请选择 OpenAI 兼容或 Anthropic Claude）",
		}
	}
	sub := cfg
	sub.Provider = ap
	sub.BaseURL = cfg.AssistBaseURL
	sub.APIKey = cfg.AssistAPIKey
	sub.Model = cfg.AssistModel
	sub = normalizeAIConfig(sub)
	return a.TestProviderConnection(ctx, &sub)
}

// TestProviderConnection 测试当前已保存（或临时传入）的识别引擎连通性
func (a *AIAutoTagService) TestProviderConnection(ctx context.Context, override *AIConfig) AITestResult {
	cfg := a.LoadAIConfig()
	if override != nil {
		merged := *override
		if strings.TrimSpace(merged.APIKey) == "" || strings.TrimSpace(merged.APIKey) == maskSecretKeepEnds(cfg.APIKey) {
			merged.APIKey = cfg.APIKey
		}
		cfg = normalizeAIConfig(merged)
	}
	start := time.Now()
	res := AITestResult{
		Provider: cfg.Provider,
		Model:    cfg.Model,
		Endpoint: cfg.BaseURL,
	}
	if cfg.Provider == AIProviderDisabled {
		res.Message = "当前已选择禁用识别引擎"
		return res
	}
	if !cfg.IsConfigured() {
		res.Message = "配置不完整，请先填写 API Key 或服务地址"
		return res
	}

	testCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	switch cfg.Provider {
	case AIProviderExternal:
		healthURL := strings.TrimRight(cfg.BaseURL, "/")
		healthURL = strings.TrimSuffix(healthURL, "/analyze") + "/health"
		res.Endpoint = healthURL
		req, err := http.NewRequestWithContext(testCtx, http.MethodGet, healthURL, nil)
		if err != nil {
			res.Message = err.Error()
			return res
		}
		if cfg.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
		}
		resp, err := observability.Do(&http.Client{Timeout: 15 * time.Second}, req, observability.ProviderAI, "external_health")
		res.LatencyMS = time.Since(start).Milliseconds()
		if err != nil {
			kind, msg := ClassifyUpstreamAIError(0, "", err)
			res.ErrorKind = kind
			res.Message = msg
			return res
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			res.OK = true
			res.Message = "外部识别服务在线: " + truncateMsg(string(body), 160)
		} else {
			kind, msg := ClassifyUpstreamAIError(resp.StatusCode, string(body), nil)
			res.ErrorKind = kind
			res.Message = msg
		}
		return res

	case AIProviderOpenAI:
		endpoint := buildOpenAIResponsesEndpoint(cfg.BaseURL)
		res.Endpoint = endpoint
		testCtx = observability.WithOperation(testCtx, observability.ProviderAI, "openai_test")
		doTestCall := func(withMaxTokens bool) (string, int64, int64, int, string, error) {
			payload := map[string]any{
				"model":        cfg.Model,
				"instructions": "You are a concise assistant.",
				"input": []map[string]any{
					{
						"role": "user",
						"content": []map[string]any{
							{"type": "input_text", "text": "Reply with OK"},
						},
					},
				},
				"stream": true,
			}
			if withMaxTokens {
				payload["max_output_tokens"] = 64
			}
			b, _ := json.Marshal(payload)
			req, err := http.NewRequestWithContext(testCtx, http.MethodPost, endpoint, bytes.NewReader(b))
			if err != nil {
				return "", 0, 0, 0, "", err
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "text/event-stream")
			if cfg.APIKey != "" {
				req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
			}
			resp, err := observability.Do(&http.Client{}, req, observability.ProviderAI, "openai_test")
			if err != nil {
				return "", 0, 0, 0, "", err
			}
			defer resp.Body.Close()
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
				return "", 0, 0, resp.StatusCode, string(body), fmt.Errorf("HTTP %d", resp.StatusCode)
			}
			text, inTok, outTok, rawErr, sErr := readOpenAIResponsesStreamOrJSON(resp)
			return text, inTok, outTok, resp.StatusCode, rawErr, sErr
		}

		text, inTok, outTok, status, rawErr, sErr := doTestCall(true)
		if sErr != nil && (status == 400 || status == 422) {
			text, inTok, outTok, status, rawErr, sErr = doTestCall(false)
		}
		res.LatencyMS = time.Since(start).Milliseconds()
		if sErr != nil {
			kind, msg := ClassifyUpstreamAIError(status, rawErr, sErr)
			res.ErrorKind = kind
			res.Message = msg
			return res
		}
		preview := truncateMsg(strings.TrimSpace(text), 40)
		if inTok > 0 || outTok > 0 {
			res.Message = fmt.Sprintf("Responses 流式连通成功（模型 %s，响应 %q，耗费 %d+%d tokens）", cfg.Model, preview, inTok, outTok)
		} else {
			res.Message = fmt.Sprintf("Responses 流式连通成功（模型 %s，响应 %q）", cfg.Model, preview)
		}
		res.OK = true
		return res

	case AIProviderAnthropic:
		testCtx = observability.WithOperation(testCtx, observability.ProviderAI, "anthropic_test")
		client, _ := a.buildAnthropicClient(cfg, "anthropic_test")
		msg, err := client.Messages.New(testCtx, anthropic.MessageNewParams{
			Model:     anthropic.Model(cfg.Model),
			MaxTokens: 16,
			Messages: []anthropic.MessageParam{
				anthropic.NewUserMessage(anthropic.NewTextBlock("Reply with OK")),
			},
		})
		res.LatencyMS = time.Since(start).Milliseconds()
		if err != nil {
			status := 0
			raw := err.Error()
			var apiErr *anthropic.Error
			if errors.As(err, &apiErr) {
				status = apiErr.StatusCode
				if apiErr.RawJSON() != "" {
					raw = apiErr.RawJSON()
				}
			}
			kind, friendly := ClassifyUpstreamAIError(status, raw, err)
			res.ErrorKind = kind
			res.Message = friendly
			return res
		}
		res.OK = true
		res.Message = fmt.Sprintf("Claude 连通成功（模型 %s，耗费 %d+%d tokens）", cfg.Model, msg.Usage.InputTokens, msg.Usage.OutputTokens)
		return res
	}
	return res
}
