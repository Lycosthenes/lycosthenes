package observability

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestLocalProxyAddress(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"", ""},
		{"http://proxy.example:8080", ""},
		{"http://192.0.2.1:80", ""},
		{"http://127.0.0.1.example:80", ""},
		{"http://name:password@127.0.0.1:7900", "127.0.0.1:7900"},
		{"http://localhost", "localhost:80"},
		{"socks5://[::1]:1234", "[::1]:1234"},
	} {
		got := localProxyAddress(func(req *http.Request) (*url.URL, error) {
			if tc.raw == "" || req.URL.Host == "api.bilibili.com" {
				return nil, nil // 部分主机可能走 NO_PROXY
			}
			return url.Parse(tc.raw)
		})
		if got != tc.want {
			t.Errorf("address = %q, want %q", got, tc.want)
		}
	}
}

func TestProxyTransitions(t *testing.T) {
	now := time.Now().UTC()
	var h ProxyHealth
	h = h.checked(now, false)
	if h.State != "suspect" || h.ConsecutiveFailures != 1 || !h.FailedSince.Equal(now) {
		t.Fatalf("first failure: %+v", h)
	}
	if ok := h.checked(now.Add(time.Second), true); ok.State != "up" || !ok.RecoveredAt.IsZero() || !ok.FailedSince.IsZero() {
		t.Fatalf("false recovery after transient failure: %+v", ok)
	}
	h = h.checked(now.Add(5*time.Second), false).checked(now.Add(35*time.Second), false)
	if h.State != "down" || h.ConsecutiveFailures != 3 || !h.FailedSince.Equal(now) {
		t.Fatalf("ongoing failure: %+v", h)
	}
	recovered := now.Add(time.Minute)
	h = h.checked(recovered, true).checked(recovered.Add(time.Minute), true)
	if h.State != "up" || !h.RecoveredAt.Equal(recovered) || h.ConsecutiveFailures != 0 || !h.FailedSince.IsZero() {
		t.Fatalf("recovery: %+v", h)
	}
}

func TestProxyMonitorLivePages(t *testing.T) {
	c := NewCollector(nil)
	if c.Requests(nil, 1, nil).ProxyHealth != nil || c.Calls(nil, 1, nil).ProxyHealth != nil {
		t.Fatal("unconfigured probe should be absent")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.watchProxy(ctx, ln.Addr().String(), 10*time.Millisecond, 5*time.Millisecond)
	}()
	wait := func(state string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if h := c.Calls(nil, 1, nil).ProxyHealth; h != nil && h.State == state {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("missing proxy state %s", state)
	}
	wait("up")
	first := c.Requests(nil, 1, nil)
	raw, err := json.Marshal(first)
	if err != nil || !strings.Contains(string(raw), `"proxy_health":{"state":"up"`) || strings.Contains(string(raw), "127.0.0.1") || strings.Contains(string(raw), "failed_since") {
		t.Fatalf("unexpected snapshot: %s %v", raw, err)
	}
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	wait("down")
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("probe did not stop")
	}
	if first.ProxyHealth.State != "up" || c.Requests(nil, 1, nil).ProxyHealth.State != "down" || len(c.Calls(nil, 1, nil).Items) != 0 {
		t.Fatal("probe mutated a prior snapshot or generated traffic records")
	}
}
