package observability

import (
	"context"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ProxyHealth 仅报告本机代理端口是否可连接。快照不包含代理地址、凭据或原始错误。
type ProxyHealth struct {
	State               string    `json:"state"`
	CheckedAt           time.Time `json:"checked_at"`
	FailedSince         time.Time `json:"failed_since,omitzero"`
	RecoveredAt         time.Time `json:"recovered_at,omitzero"`
	ConsecutiveFailures int       `json:"consecutive_failures"`
}

// 使用和默认 HTTP 客户端相同的代理选择规则，包括 NO_PROXY。这里只计算路由，不向上游发请求。
func localProxyAddress(proxyFor func(*http.Request) (*url.URL, error)) string {
	for _, host := range []string{"api.bilibili.com", "store.steampowered.com", "api.bgm.tv", "api.modrinth.com"} {
		proxy, err := proxyFor(&http.Request{URL: &url.URL{Scheme: "https", Host: host}})
		if err != nil || proxy == nil {
			continue
		}
		host := proxy.Hostname()
		if !strings.EqualFold(host, "localhost") && !net.ParseIP(host).IsLoopback() {
			continue
		}
		port := proxy.Port()
		if port == "" {
			switch proxy.Scheme {
			case "http":
				port = "80"
			case "https":
				port = "443"
			case "socks5", "socks5h":
				port = "1080"
			default:
				continue
			}
		}
		return net.JoinHostPort(host, port)
	}
	return ""
}

func (h ProxyHealth) checked(now time.Time, ok bool) ProxyHealth {
	h.CheckedAt = now
	if ok {
		if h.State == "down" {
			h.RecoveredAt = now
		}
		h.State, h.ConsecutiveFailures, h.FailedSince = "up", 0, time.Time{}
	} else {
		h.ConsecutiveFailures++
		if h.ConsecutiveFailures == 1 {
			h.State, h.FailedSince = "suspect", now
		} else {
			h.State = "down"
		}
	}
	return h
}

// WatchLocalProxy 仅随 Web 服务启动。独立于请求路径，不切换代理，也不向代理发送业务数据。
func (c *Collector) WatchLocalProxy(ctx context.Context) <-chan struct{} {
	addr := localProxyAddress(http.ProxyFromEnvironment)
	if addr == "" {
		return nil
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.watchProxy(ctx, addr, 30*time.Second, 5*time.Second)
	}()
	return done
}

func (c *Collector) watchProxy(ctx context.Context, addr string, interval, recheck time.Duration) {
	dialer := net.Dialer{Timeout: 2 * time.Second}
	var prev ProxyHealth
	for {
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err == nil {
			_ = conn.Close()
		}
		if ctx.Err() != nil {
			return
		}
		next := prev.checked(time.Now().UTC(), err == nil)
		c.proxyHealth.Store(&next)
		switch {
		case next.State == "down" && prev.State != "down":
			log.Print("[monitor] 本机出站代理端口连续两次连接失败，请检查代理服务")
		case next.State == "up" && prev.State == "down":
			log.Printf("[monitor] 本机出站代理端口恢复连接，距首次失败 %s", next.CheckedAt.Sub(prev.FailedSince).Round(time.Second))
		case next.State == "up" && prev.State == "":
			log.Print("[monitor] 本机出站代理端口连接正常")
		}
		prev = next
		delay := interval
		if next.State == "suspect" {
			delay = recheck
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}
