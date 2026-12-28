package observability

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/google/uuid"
)

func TestOutboundStreamingAndPrivacy(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Set-Cookie", "secret-cookie")
		_, _ = w.Write([]byte("secret-content"))
	}))
	defer server.Close()

	collector := NewCollector(nil)
	parent := uuid.NewString()
	ctx, _ := WithRequest(WithSink(t.Context(), collector), parent, TrafficAdmin)
	ctx = WithOperation(WithSyncRun(ctx, 15), ProviderBilibili, "video_view")
	for i, op := range []string{"video_view", "videoshot", "video_view", "secret-operation"} {
		req, err := http.NewRequestWithContext(ctx, "secret-method", server.URL+"/secret-path?k=secret-query", strings.NewReader("secret-body"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer secret-key")
		resp, err := Do(server.Client(), req, ProviderBilibili, op)
		if err != nil {
			t.Fatal(err)
		}
		switch i {
		case 0:
			data, err := io.ReadAll(resp.Body)
			if err != nil || string(data) != "secret-content" {
				t.Fatal(string(data), err)
			}
			MarkProviderError(resp)
		case 1:
			if _, err := io.ReadFull(resp.Body, make([]byte, 3)); err != nil {
				t.Fatal(err)
			}
		}
		_ = resp.Body.Close()
		_ = resp.Body.Close()
	}
	calls := collector.Calls(nil, 10, nil).Items
	if len(calls) != 3 {
		t.Fatalf("unexpected calls: %+v", calls)
	}
	if raw, err := json.Marshal(calls); err != nil || strings.Contains(string(raw), "secret") || strings.Contains(string(raw), server.URL) {
		t.Fatal("request or response contents entered metadata")
	}
	for i, c := range calls {
		if uuid.Validate(c.CallID) != nil || uuid.Validate(c.OperationID) != nil || c.Method != "OTHER" ||
			c.ParentRequestID != parent || c.Traffic != TrafficAdmin || c.SyncRunID != 15 || c.AIJobID != 0 ||
			c.StatusCode == nil || *c.StatusCode != 200 || c.ResponseBytes == nil || *c.ResponseBytes != []int64{14, 3, 0}[i] ||
			c.StartedAt.Location() != time.UTC || c.FinishedAt.Location() != time.UTC || c.DurationUS < 0 {
			t.Fatalf("metadata: %+v", c)
		}
	}
	a, b, retry := calls[0], calls[1], calls[2]
	if a.ErrorKind != ErrorProvider || retry.ErrorKind != "" || a.OperationID != retry.OperationID ||
		a.CallID == retry.CallID || a.Attempt != 1 || retry.Attempt != 2 || b.Attempt != 1 || a.OperationID == b.OperationID {
		t.Fatalf("unexpected retry grouping: %+v", calls)
	}
}

func TestOutboundErrors(t *testing.T) {
	collector := NewCollector(nil)
	ctx := WithAIJob(WithSink(t.Context(), collector), 41)
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/private", nil)
	wrap := Middleware(ProviderAI, "external_analyze")
	for _, tc := range []struct {
		err  error
		want ErrorKind
	}{
		{context.Canceled, ErrorCanceled},
		{context.DeadlineExceeded, ErrorTimeout},
		{errors.New("secret-error"), ErrorTransport},
	} {
		_, err := wrap(req, func(*http.Request) (*http.Response, error) { return nil, tc.err })
		if err != tc.err {
			t.Fatalf("unexpected error %v", err)
		}
		c := collector.Calls(nil, 1, nil).Items[0]
		if c.AIJobID != 41 || c.Traffic != TrafficBackground || c.ParentRequestID != "" || c.ErrorKind != tc.want ||
			c.StatusCode != nil || c.ResponseBytes != nil {
			t.Fatalf("unexpected failure metadata: %+v", c)
		}
	}

	resp, err := wrap(req, func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(io.MultiReader(strings.NewReader("abc"), iotest.ErrReader(io.ErrUnexpectedEOF)))}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.ReadAll(resp.Body)
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	MarkProviderError(resp)
	_ = resp.Body.Close()
	c := collector.Calls(nil, 1, nil).Items[0]
	if c.ErrorKind != ErrorTransport || *c.StatusCode != 200 || *c.ResponseBytes != 3 {
		t.Fatalf("unexpected read failure: %+v", c)
	}
}
