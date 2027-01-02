package api

import (
	"context"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"biliup-clip/backend/internal/observability"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const monitorRecordKey = "api.monitor.record"

func monitorRecord(c *gin.Context) *observability.RequestRecord {
	v, _ := c.Get(monitorRecordKey)
	r, _ := v.(*observability.RequestRecord)
	return r
}

func isWriteMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

func requestRoute(c *gin.Context) string {
	if route := c.FullPath(); route != "" {
		return route
	}
	return "unmatched"
}

func requestTraffic(c *gin.Context, route string, spa bool) observability.Traffic {
	switch {
	case c.Request.Method == http.MethodOptions:
		return observability.TrafficPreflight
	case route == "unmatched":
		if spa && !strings.HasPrefix(c.Request.URL.Path, "/api/") {
			return observability.TrafficAsset
		}
		return observability.TrafficUnmatched
	case strings.HasPrefix(route, "/api/v1/telemetry/"):
		return observability.TrafficTelemetry
	case route == "/api/v1/health":
		return observability.TrafficHealth
	case strings.HasPrefix(route, "/api/v1/admin/"),
		strings.HasPrefix(route, "/api/v1/bili/auth/") && route != "/api/v1/bili/auth/status",
		strings.HasPrefix(route, "/api/v1/sessions/:id/ai-") && isWriteMethod(c.Request.Method),
		route == "/api/v1/videos/import", route == "/api/v1/videos/sync-up",
		route == "/api/v1/videos/:bvid/align", route == "/api/v1/videos/:bvid/auto-align":
		return observability.TrafficAdmin
	case !strings.HasPrefix(route, "/api/"), route == "/api/v1/proxy/image", route == "/api/v1/unconfirmed-thumbs/:filename":
		return observability.TrafficAsset
	default:
		return observability.TrafficViewer
	}
}

func requestClient(c *gin.Context) observability.Client {
	switch c.GetHeader("X-Lyco-Client") {
	case "web":
		return observability.ClientWeb
	case "admin":
		return observability.ClientAdmin
	case "userscript":
		return observability.ClientUserscript
	}
	return observability.ClientUnknown
}

func requestPurpose(c *gin.Context) string {
	if c.Request.Method == http.MethodGet {
		switch c.GetHeader("X-Lyco-Purpose") {
		case "init":
			return "init"
		case "prefetch":
			return "prefetch"
		case "poll":
			return "poll"
		}
	}
	return ""
}

func requestDevice(c *gin.Context) observability.Device {
	switch c.GetHeader("Sec-CH-UA-Mobile") {
	case "?1":
		return observability.DeviceMobile
	case "?0":
		return observability.DeviceDesktop
	}
	return ""
}

var monitorBVID = regexp.MustCompile(`^BV[A-Za-z0-9]{10}$`)

func monitorID(raw string) uint {
	id, err := strconv.ParseUint(raw, 10, 32)
	if err != nil {
		return 0
	}
	return uint(id)
}

// 只在对应的业务路由提取白名单字段，不遍历请求参数或重新读取请求体。
func requestTarget(c *gin.Context, route string) *observability.RequestTarget {
	t := observability.RequestTarget{}
	path := strings.TrimPrefix(route, "/api/v1/")
	path = strings.TrimPrefix(path, "admin/")
	var bv string
	switch {
	case strings.HasPrefix(path, "sessions/:id"):
		t.SessionID = monitorID(c.Param("id"))
	case strings.HasPrefix(path, "games/:id"):
		t.GameID = monitorID(c.Param("id"))
	case strings.HasPrefix(path, "videos/:bvid"):
		bv = c.Param("bvid")
	case path == "sessions" && c.Request.Method == http.MethodGet:
		t.Page = int(monitorID(c.Query("page")))
		t.PageSize = min(100, int(monitorID(c.Query("page_size"))))
	case path == "segments" && c.Request.Method == http.MethodGet:
		t.SessionID = monitorID(c.Query("session_id"))
		t.Page = int(monitorID(c.Query("page")))
		bv = c.Query("bvid")
	}
	if monitorBVID.MatchString(bv) {
		t.BVID = strings.Clone(bv)
	}
	if t == (observability.RequestTarget{}) {
		return nil
	}
	return &t
}

func resultError(ctx context.Context, status int, kind observability.ErrorKind) observability.ErrorKind {
	switch ctx.Err() {
	case context.Canceled:
		return observability.ErrorCanceled
	case context.DeadlineExceeded:
		return observability.ErrorTimeout
	}
	if kind != "" {
		return kind
	}
	switch status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return observability.ErrorInvalid
	case http.StatusConflict:
		return observability.ErrorConflict
	case http.StatusTooManyRequests:
		return observability.ErrorRateLimit
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		return observability.ErrorTimeout
	}
	if status >= 500 {
		return observability.ErrorInternal
	}
	return ""
}

// 仅用于统计分类，不能作为管理权限判断。隧道也从本机连接，须同时核对请求的 Host。
func (s *Server) isManagementTraffic(c *gin.Context, listener observability.Listener) bool {
	if listener == observability.ListenerAdmin || (requestClient(c) == observability.ClientAdmin && s.isAdmin(c)) {
		return true
	}
	peer, _, err := net.SplitHostPort(c.Request.RemoteAddr)
	if err != nil || !net.ParseIP(peer).IsLoopback() {
		return false
	}
	host, _, err := net.SplitHostPort(c.Request.Host)
	if err != nil {
		host = strings.Trim(c.Request.Host, "[]")
	}
	host = strings.TrimSuffix(host, ".")
	return strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
}

func (s *Server) monitorMiddleware(listener observability.Listener, spa bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		route := requestRoute(c)
		if strings.HasPrefix(route, "/api/v1/admin/monitor/") ||
			(c.Request.Method == http.MethodOptions && strings.HasPrefix(c.Request.URL.Path, "/api/v1/admin/monitor/")) {
			c.Next()
			return
		}
		start := time.Now()
		r := observability.RequestRecord{
			InFlight: observability.InFlight{
				RequestID: uuid.NewString(), StartedAt: start.UTC(), Listener: listener, Method: observability.HTTPMethod(c.Request.Method),
				Traffic: requestTraffic(c, route, spa), Route: route, Client: requestClient(c), Device: requestDevice(c), Purpose: requestPurpose(c),
			},
			ResponseCache: observability.CacheBypass, SnapshotCache: observability.CacheBypass,
		}
		if (r.Traffic == observability.TrafficViewer || r.Traffic == observability.TrafficTelemetry) && s.isManagementTraffic(c, listener) {
			r.Traffic = observability.TrafficAdmin
		}
		if r.Traffic == observability.TrafficViewer && !strings.HasPrefix(route, "/api/v1/identity/") {
			r.ClientTag = s.monitor.ClientTag(strings.TrimSpace(c.GetHeader("X-Private-User-ID")), start)
		}
		ctx, trace := observability.WithRequest(observability.WithSink(c.Request.Context(), s.monitor), r.RequestID, r.Traffic)
		c.Request = c.Request.WithContext(ctx)
		c.Set(monitorRecordKey, &r)
		s.monitor.Begin(r.InFlight)
		c.Next()
		end := time.Now()
		r.DurationUS = end.Sub(start).Microseconds()
		r.FinishedAt = end.UTC()
		status := c.Writer.Status()
		r.StatusCode = &status
		r.ErrorKind = resultError(ctx, status, r.ErrorKind)
		if size := int64(c.Writer.Size()); size >= 0 {
			r.ResponseBytes = &size
		} else if status == http.StatusNoContent || status == http.StatusNotModified || r.Method == http.MethodHead {
			r.ResponseBytes = new(int64)
		}
		if r.Target == nil {
			r.Target = requestTarget(c, route)
		}
		if cost := trace.Queries(); cost.Count > 0 || r.ResponseCache == observability.CacheHit || (route == "/api/v1/sessions" && r.SnapshotCache == observability.CacheHit) {
			r.Database = cost
		}
		s.monitor.Finish(r)
	}
}

// 禁止恢复日志转储请求头、原始路径和 panic 内容。
func recoverRequest(c *gin.Context, _ any) {
	id, _ := observability.RequestFromContext(c.Request.Context())
	log.Printf("[recovery] %s %s request_id=%s", observability.HTTPMethod(c.Request.Method), requestRoute(c), id)
	if r := monitorRecord(c); r != nil {
		r.ErrorKind = observability.ErrorInternal
	}
	c.AbortWithStatus(http.StatusInternalServerError)
}

func marshalMonitored(c *gin.Context, v any) ([]byte, error) {
	r := monitorRecord(c)
	if r == nil {
		return json.Marshal(v)
	}
	start := time.Now()
	data, err := json.Marshal(v)
	elapsed := time.Since(start).Microseconds()
	r.SerializeUS = &elapsed
	return data, err
}
