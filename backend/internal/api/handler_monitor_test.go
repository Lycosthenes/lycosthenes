package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/database"
	"biliup-clip/backend/internal/observability"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const (
	testMonitorToken = "admin-secret-example"
	monitorPath      = "/api/v1/admin/monitor/"
)

func monitoringServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{SQLitePath: filepath.Join(t.TempDir(), "only-for-test.db"), AdminPort: "1234", AdminToken: testMonitorToken, PureDataMode: true}
	db, err := database.Init(cfg)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	s := newTestServer(cfg, db, nil, nil)
	s.monitor = observability.NewCollector(db)
	s.monitor.Start()
	t.Cleanup(s.monitor.Stop)
	return s
}

func monitorHTTP(router http.Handler, method, path, body string, authenticated bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("X-Private-User-ID", "private-secret-example")
	r.Header.Set("Authorization", "Bearer auth-secret-example")
	r.Header.Set("Cookie", "key=cookie-secret-example")
	r.Header.Set("User-Agent", "ua-secret-example")
	r.Header.Set("X-Lyco-Client", "userscript")
	r.Header.Set("Sec-CH-UA-Mobile", "?1")
	if authenticated {
		r.Header.Set("X-Admin-Token", testMonitorToken)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	return w
}

func monitorRead[T any](t *testing.T, router http.Handler, path string) T {
	t.Helper()
	w := monitorHTTP(router, http.MethodGet, monitorPath+path, "", true)
	if w.Code != 200 || w.Header().Get("Cache-Control") != "private, no-store" || w.Header().Get("CDN-Cache-Control") != "no-store" {
		t.Fatalf("monitor %s: %d %s", path, w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "secret-example") || strings.Contains(w.Body.String(), "192.0.2.1") {
		t.Fatalf("leak at %s: %s", path, w.Body.String())
	}
	var got T
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestMonitorIsolationAndValidation(t *testing.T) {
	s := monitoringServer(t)
	admin, public := s.RouterWithMode(true), s.RouterWithMode(false)
	endpoints := []string{"overview", "active", "calls", "requests", "exceptions", "trace"}
	for _, name := range endpoints {
		w := monitorHTTP(admin, "GET", monitorPath+name, "", false)
		if w.Code != 401 || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal(name, w.Code, w.Header())
		}
		w = monitorHTTP(public, "GET", monitorPath+name, "", true)
		if w.Code != 404 {
			t.Fatal(name, w.Code)
		}
	}
	id := uuid.NewString()
	for _, path := range []string{"requests?sequence=4", "requests?boot_id=b", "requests?sequence=-1&boot_id=b", "calls?method=NO",
		"calls?status=6xx", "requests?limit=0", "requests?limit=201", "requests?q=" + strings.Repeat("a", 129),
		"trace", "trace?request_id=bad", "trace?operation_id=", "trace?request_id=" + id + "&operation_id=" + id,
		"trace?operation_id=" + id + "&operation_id=" + id, "trace?request_id=" + id + "&q=test",
		"exceptions?before_ms=123", "exceptions?before_id=" + id, "exceptions?before_ms=0&before_id=" + id,
		"exceptions?before_ms=1&before_id=invalid", "exceptions?method=NO", "exceptions?status=600",
		"exceptions?q=%00", "exceptions?operation=%00", "exceptions?stream=inbound&provider=cdn&operation=cover",
		"exceptions?kind=write", "overview?stream=all", "overview?range=30d", "active?traffic=invalid"} {
		if w := monitorHTTP(admin, "GET", monitorPath+path, "", true); w.Code != 400 {
			t.Fatal(path, w.Code)
		}
	}
	w := monitorHTTP(admin, "OPTIONS", monitorPath+"requests", "", false)
	if w.Code != 204 || !strings.Contains(w.Header().Get("Access-Control-Allow-Headers"), "X-Lyco-Client") {
		t.Fatal(w.Code, w.Header())
	}
	for range 2 {
		empty := monitorRead[observability.Page[observability.RequestRecord]](t, admin, "requests")
		if empty.Items == nil || len(empty.Items) != 0 || empty.NextCursor.Sequence != uint64(len(endpoints)) {
			t.Fatal(empty)
		}
	}
	// 公网的同名路径只记录为未匹配。管理页面轮询、参数错误和鉴权失败不影响观测。
	all := monitorRead[observability.Page[observability.RequestRecord]](t, admin, "requests?traffic=all")
	if len(all.Items) != len(endpoints) || all.Items[0].Route != "unmatched" || all.Items[0].Traffic != observability.TrafficUnmatched {
		t.Fatal(all)
	}
}

func TestMonitorRealRequestsAndCache(t *testing.T) {
	s := monitoringServer(t)
	admin, public := s.RouterWithMode(true), s.RouterWithMode(false)
	for _, path := range []string{"/api/v1/sessions?page=1&page_size=10&q=search-secret-example", "/api/v1/sessions?page=2", "/api/v1/sessions?page=2", "/api/v1/health"} {
		if w := monitorHTTP(public, "GET", path, "", false); w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	w := monitorHTTP(public, "POST", "/api/v1/sessions/lookup", `{"bvids":["body-secret-example","BV1234567890","BV1234567890"]}`, false)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	p := monitorRead[observability.Page[observability.RequestRecord]](t, admin, "requests")
	if len(p.Items) != 4 || p.NextCursor.Sequence != 5 {
		t.Fatal(p)
	}
	first, second, hit, batch := p.Items[0], p.Items[1], p.Items[2], p.Items[3]
	if first.Client != observability.ClientUserscript || first.Device != observability.DeviceMobile || first.Listener != observability.ListenerPublic ||
		first.ClientTag == "" || first.ClientTag != second.ClientTag || first.Target == nil || first.Target.PageSize != 10 ||
		first.ResponseCache != "miss" || first.SnapshotCache != "miss" || first.SerializeUS == nil || first.Database == nil || first.Database.Count < 3 {
		t.Fatalf("cold: %+v", first)
	}
	if second.ResponseCache != "miss" || second.SnapshotCache != "hit" || second.Database == nil || second.Database.Count != 0 {
		t.Fatalf("warm: %+v", second)
	}
	if hit.ResponseCache != "hit" || hit.SnapshotCache != "bypass" || hit.SerializeUS != nil || hit.Database == nil || hit.Database.Count != 0 {
		t.Fatalf("cached: %+v", hit)
	}
	if batch.Target == nil || batch.Target.BatchSize == nil || *batch.Target.BatchSize != 2 || batch.ResponseBytes == nil || *batch.ResponseBytes != int64(w.Body.Len()) {
		t.Fatalf("batch: %+v", batch)
	}
	monitorHTTP(public, "GET", "/api/v1/videos/BV1234567890", "", false)
	monitorHTTP(public, "GET", "/api/v1/videos/path-secret-example", "", false)
	next := monitorRead[observability.Page[observability.RequestRecord]](t, admin, "requests?boot_id="+p.NextCursor.BootID+"&sequence=5&status=4xx&kind=error&q=bv1234567890")
	if len(next.Items) != 1 || next.Items[0].Route != "/api/v1/videos/:bvid" || next.NextCursor.Sequence != 7 {
		t.Fatal(next)
	}
	exact := monitorRead[observability.Page[observability.RequestRecord]](t, admin, "requests?operation=/api/v1/sessions")
	if len(exact.Items) != 3 {
		t.Fatal(exact)
	}
	wrongStream := monitorRead[observability.Page[observability.RequestRecord]](t, admin, "requests?boot_id="+p.NextCursor.BootID+"&stream=outbound&sequence=3")
	if !wrongStream.Reset || len(wrongStream.Items) != 6 {
		t.Fatal(wrongStream)
	}
	if err := s.monitor.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	history := monitorRead[struct{ Items []observability.HTTPException }](t, admin, "exceptions?range=5m&kind=error")
	if len(history.Items) != 2 || history.Items[0].BVID+history.Items[1].BVID != "BV1234567890" {
		t.Fatal(history)
	}
	o := monitorRead[observability.Overview](t, admin, "overview?range=5m")
	if o.Summary.Count != 6 || o.Summary.Status4xx != 2 || o.Summary.Failures != 0 || len(o.Trend) != 5 || len(o.Routes) != 3 {
		t.Fatal(o)
	}
}

func TestMonitorLifecycleAndCallLink(t *testing.T) {
	s := monitoringServer(t)
	admin := s.RouterWithMode(true)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "provider-secret-example", 503)
	}))
	defer upstream.Close()
	admin.GET("/api/v1/test-call/:key", func(c *gin.Context) {
		active := monitorRead[struct {
			Items []observability.InFlight
			Total int
		}](t, admin, "active?traffic=admin")
		if len(active.Items) != 1 || active.Total != 1 || active.Items[0].Listener != "admin" {
			t.Fatal(active)
		}
		trace := monitorRead[observability.TraceSnapshot](t, admin, "trace?request_id="+active.Items[0].RequestID)
		if trace.Active == nil || trace.Active.ClientTag != "" || trace.Calls == nil || trace.Archive == nil {
			t.Fatal(trace)
		}
		req, err := http.NewRequestWithContext(c.Request.Context(), "GET", upstream.URL+"/upstream-secret-example", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := observability.Do(upstream.Client(), req, observability.ProviderCDN, "cover")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		c.Status(429)
	})
	admin.GET("/api/v1/test-panic", func(c *gin.Context) { panic("panic-secret-example") })
	admin.GET("/api/v1/test-storage", func(c *gin.Context) { queryFailed(c, errors.New("storage-secret-example")) })
	for path, want := range map[string]int{"test-call/path-secret-example": 429, "test-panic": 500, "test-storage": 500} {
		if w := monitorHTTP(admin, "GET", "/api/v1/"+path, "", true); w.Code != want {
			t.Fatal(path, w.Code)
		}
	}
	p := monitorRead[observability.Page[observability.RequestRecord]](t, admin, "requests?kind=error&traffic=admin")
	if len(p.Items) != 3 {
		t.Fatal(p)
	}
	byError := map[observability.ErrorKind]string{}
	for _, item := range p.Items {
		byError[item.ErrorKind] = item.RequestID
	}
	if byError["internal"] == "" || byError["storage"] == "" || byError["rate_limit"] == "" {
		t.Fatal(byError)
	}
	calls := monitorRead[observability.Page[observability.OutboundCall]](t, admin, "calls?traffic=admin&q="+byError["rate_limit"]+"&status=503")
	if len(calls.Items) != 1 || calls.Items[0].Operation != "cover" || calls.Items[0].ParentRequestID != byError["rate_limit"] || calls.Items[0].Traffic != observability.TrafficAdmin {
		t.Fatal(calls)
	}
	if active, n := s.monitor.Active("", 100); n != 0 || len(active) != 0 {
		t.Fatal(active, n)
	}
	if err := s.monitor.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	target := "trace?request_id=" + strings.ToUpper(byError["rate_limit"])
	trace := monitorRead[observability.TraceSnapshot](t, admin, target)
	if trace.Request == nil || trace.Request.ClientTag != "" || len(trace.Calls) != 1 ||
		trace.Calls[0].CallID != calls.Items[0].CallID || len(trace.Archive) != 0 {
		t.Fatal(trace)
	}
	// 模拟重启，使用相同的历史库和新的空缓冲区。
	s.monitor = observability.NewCollector(s.db)
	trace = monitorRead[observability.TraceSnapshot](t, admin, target)
	if trace.Request != nil || len(trace.Calls) != 0 || len(trace.Archive) != 2 ||
		trace.Archive[0].RequestID != byError["rate_limit"] || trace.Archive[1].EventID != calls.Items[0].CallID {
		t.Fatal(trace)
	}
	op := monitorRead[observability.TraceSnapshot](t, admin, "trace?operation_id="+calls.Items[0].OperationID)
	if len(op.Archive) != 1 || op.Archive[0].EventID != calls.Items[0].CallID {
		t.Fatal(op)
	}
}

func TestMonitorExceptionArchiveFiltersAndCursor(t *testing.T) {
	s := monitoringServer(t)
	admin := s.RouterWithMode(true)
	status := 503
	now := time.Now()
	for i := range 3 {
		provider := observability.ProviderCDN
		if i == 2 {
			provider = observability.ProviderSteam
		}
		if err := s.db.Create(&observability.HTTPException{
			EventID: uuid.NewString(), Stream: observability.Outbound, Traffic: observability.TrafficBackground,
			Provider: provider, Method: "GET", Operation: "cover", StatusCode: &status,
			FinishedMS: now.Add(-10 * 24 * time.Hour).UnixMilli(), ExpiresMS: now.Add(20 * 24 * time.Hour).UnixMilli(),
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	base := "exceptions?stream=outbound&traffic=background&operation=cover&provider=cdn&method=get&status=5xx&kind=error&q=COV&limit=1"
	if short := monitorRead[observability.ExceptionPage](t, admin, base+"&range=7d"); len(short.Items) != 0 {
		t.Fatal(short)
	}
	base += "&range=30d"
	first := monitorRead[observability.ExceptionPage](t, admin, base)
	if !first.HasMore || len(first.Items) != 1 {
		t.Fatal(first)
	}
	cursor := fmt.Sprintf("&before_ms=%d&before_id=%s", first.Items[0].FinishedMS, first.Items[0].EventID)
	second := monitorRead[observability.ExceptionPage](t, admin, base+cursor)
	if second.HasMore || len(second.Items) != 1 || first.Items[0].EventID <= second.Items[0].EventID {
		t.Fatal(second)
	}
}

func TestMonitorSharedRouteClassification(t *testing.T) {
	s := monitoringServer(t)
	admin, public := s.RouterWithMode(true), s.RouterWithMode(false)
	s.cfg.AdminPort = ""
	shared := s.Router()
	for _, tc := range []struct {
		router        *gin.Engine
		client, token string
		want          observability.Traffic
	}{
		{admin, "admin", testMonitorToken, observability.TrafficAdmin},
		{admin, "web", testMonitorToken, observability.TrafficAdmin},
		{admin, "admin", "", observability.TrafficAdmin},
		{shared, "admin", testMonitorToken, observability.TrafficAdmin},
		{shared, "admin", "", observability.TrafficViewer},
		{shared, "web", "", observability.TrafficViewer},
		{public, "admin", testMonitorToken, observability.TrafficViewer},
		{public, "fake-secret-example", "", observability.TrafficViewer},
	} {
		req := httptest.NewRequest("GET", "/api/v1/sessions", nil)
		req.Header.Set("X-Lyco-Client", tc.client)
		req.Header.Set("X-Admin-Token", tc.token)
		req.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		tc.router.ServeHTTP(w, req)
		p := monitorRead[observability.Page[observability.RequestRecord]](t, admin, "requests?traffic=all&limit=1")
		if len(p.Items) != 1 || p.Items[0].Traffic != tc.want || w.Code != 200 || p.Items[0].ResponseBytes == nil || *p.Items[0].ResponseBytes != int64(w.Body.Len()) {
			t.Fatalf("%s: %+v, %d bytes", tc.client, p, w.Body.Len())
		}
	}
}
