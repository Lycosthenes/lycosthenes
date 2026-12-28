package bilibili

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"biliup-clip/backend/internal/observability"
)

type mockTransport func(*http.Request) (*http.Response, error)

func (rt mockTransport) RoundTrip(r *http.Request) (*http.Response, error) { return rt(r) }

func TestOutboundBilibiliBusinessError(t *testing.T) {
	client := NewClient("SESSDATA=secret-cookie")
	client.httpClient.Transport = mockTransport(func(req *http.Request) (*http.Response, error) {
		if req.Header.Get("Cookie") != "SESSDATA=secret-cookie" || req.URL.Query().Get("bvid") != "secret-id" {
			t.Fatal("request changed")
		}
		body := `{"code":-352,"message":"secret-message"}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	collector := observability.NewCollector(nil)
	if _, err := client.GetVideoView(observability.WithSink(t.Context(), collector), "secret-id"); err == nil {
		t.Fatal("expected business error")
	}
	calls := collector.Calls(nil, 10, nil).Items
	if len(calls) != 1 || calls[0].Operation != "video_view" || *calls[0].StatusCode != 200 ||
		calls[0].Provider != observability.ProviderBilibili || calls[0].ErrorKind != observability.ErrorProvider {
		t.Fatalf("unexpected calls: %+v", calls)
	}
	if raw, err := json.Marshal(calls); err != nil || strings.Contains(string(raw), "secret") {
		t.Fatal("request or upstream error leaked")
	}
}
