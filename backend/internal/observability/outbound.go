package observability

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

const (
	ProviderBangumi    Provider = "bangumi"
	ProviderModrinth   Provider = "modrinth"
	ProviderCheapShark Provider = "cheapshark"
	ProviderSteamCMD   Provider = "steamcmd"
)

// 只允许业务代码指定的固定操作名，避免从 URL、主机名或错误消息推断。
var operations = map[Provider][]string{
	ProviderBilibili:   {"video_view", "videoshot", "medialist", "nav", "space_search", "series_list", "series_archives", "buvid", "qrcode_generate", "qrcode_poll"},
	ProviderCDN:        {"image", "cover"},
	ProviderSteam:      {"store_search", "search_html", "app_details"},
	ProviderBangumi:    {"titles", "search", "subject", "legacy_search"},
	ProviderCheapShark: {"search"},
	ProviderSteamCMD:   {"app_details"},
	ProviderModrinth:   {"search"},
	ProviderAI:         {"openai_responses", "anthropic_messages", "external_analyze", "external_health", "openai_test", "anthropic_test"},
	ProviderNotify:     {"push"},
}

func ValidOperation(provider Provider, name string) bool {
	return slices.Contains(operations[provider], name)
}

type aiJobKey struct{}
type syncRunKey struct{}
type operationKey struct{}

func WithAIJob(ctx context.Context, id uint) context.Context {
	return context.WithValue(ctx, aiJobKey{}, id)
}

func WithSyncRun(ctx context.Context, id uint) context.Context {
	return context.WithValue(ctx, syncRunKey{}, id)
}

type operation struct {
	provider Provider
	name     string
	id       string
	attempt  atomic.Int64
}

// WithOperation 只包裹一次逻辑操作的重试循环。内层的其他操作不会共用重试计数。
func WithOperation(ctx context.Context, provider Provider, name string) context.Context {
	if SinkFromContext(ctx) == nil || !ValidOperation(provider, name) {
		return ctx
	}
	return context.WithValue(ctx, operationKey{}, &operation{provider: provider, name: name, id: uuid.NewString()})
}

// Do 沿用原有客户端的超时、重定向和连接池。调用方照常关闭响应体。
func Do(client *http.Client, req *http.Request, provider Provider, name string) (*http.Response, error) {
	return observe(req, client.Do, provider, name)
}

// Middleware 供有内置重试机制的 SDK 在每次尝试处接入。
func Middleware(provider Provider, name string) func(*http.Request, func(*http.Request) (*http.Response, error)) (*http.Response, error) {
	return func(req *http.Request, next func(*http.Request) (*http.Response, error)) (*http.Response, error) {
		return observe(req, next, provider, name)
	}
}

func observe(req *http.Request, next func(*http.Request) (*http.Response, error), provider Provider, name string) (*http.Response, error) {
	ctx := req.Context()
	sink := SinkFromContext(ctx)
	if sink == nil || !ValidOperation(provider, name) {
		return next(req)
	}
	call := OutboundCall{CallID: uuid.NewString(), Method: HTTPMethod(req.Method), Provider: provider, Operation: name}
	call.ParentRequestID, call.Traffic = RequestFromContext(ctx)
	call.AIJobID, _ = ctx.Value(aiJobKey{}).(uint)
	call.SyncRunID, _ = ctx.Value(syncRunKey{}).(uint)
	if op, _ := ctx.Value(operationKey{}).(*operation); op != nil && op.provider == provider && op.name == name {
		call.OperationID, call.Attempt = op.id, int(op.attempt.Add(1))
	} else {
		call.OperationID, call.Attempt = uuid.NewString(), 1
	}
	started := time.Now()
	call.StartedAt = started.UTC()
	resp, err := next(req)
	if resp != nil {
		status := resp.StatusCode
		call.StatusCode = &status
		switch {
		case status == http.StatusTooManyRequests:
			call.ErrorKind = ErrorRateLimit
		case status >= 500:
			call.ErrorKind = ErrorProvider
		}
	}
	if err != nil {
		call.ErrorKind = transportError(err)
		call.finish(sink, started, time.Now())
		return resp, err
	}
	resp.Body = &observedBody{ReadCloser: resp.Body, started: started, call: call, sink: sink}
	return resp, nil
}

func transportError(err error) ErrorKind {
	var ne net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return ErrorCanceled
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return ErrorTimeout
	default:
		return ErrorTransport
	}
}

func (c OutboundCall) finish(sink CallSink, start, end time.Time) {
	c.FinishedAt = end.UTC()
	c.DurationUS = end.Sub(start).Microseconds()
	sink.RecordCall(c)
}

// 透传流式响应，不读入或保留内容。EOF 时停止计时，Close 时提交以允许调用方标记业务失败。
type observedBody struct {
	io.ReadCloser
	sink     CallSink
	started  time.Time
	once     sync.Once
	closeErr error

	mu    sync.Mutex
	call  OutboundCall
	read  int64
	ended time.Time
}

func (b *observedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.read += int64(n)
	if err != nil && b.ended.IsZero() {
		b.ended = time.Now()
		if err != io.EOF {
			b.call.ErrorKind = transportError(err)
		}
	}
	return n, err
}

// MarkProviderError 仅在 2xx 响应解析失败或上游明确报告业务失败时调用。
func MarkProviderError(resp *http.Response) {
	if resp == nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return
	}
	if b, ok := resp.Body.(*observedBody); ok {
		b.mu.Lock()
		if b.call.ErrorKind == "" {
			b.call.ErrorKind = ErrorProvider
		}
		b.mu.Unlock()
	}
}

func (b *observedBody) Close() error {
	b.once.Do(func() {
		b.closeErr = b.ReadCloser.Close()
		b.mu.Lock()
		call, size, end := b.call, b.read, b.ended
		b.mu.Unlock()
		if end.IsZero() {
			end = time.Now()
			if b.closeErr != nil {
				call.ErrorKind = transportError(b.closeErr)
			}
		}
		call.ResponseBytes = &size
		call.finish(b.sink, b.started, end)
	})
	return b.closeErr
}
