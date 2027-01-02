package api

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/observability"

	"github.com/google/uuid"
)

const (
	testVisitPath = "/api/v1/telemetry/visits"
	testGameVisit = `{"event_id":"83fe772a-4c50-461e-9d11-bbb3cd42647b","event_kind":"game_open","game_id":9001}`
)

func visitTestServer(t *testing.T) *Server {
	t.Helper()
	s := monitoringServer(t)
	if err := s.db.Create(&model.Game{ID: 9001, Name: "测试游戏", Type: model.GameTypeNonSteam}).Error; err != nil {
		t.Fatal(err)
	}
	sessions := []model.StreamSession{
		{ID: 51, Title: "多版本回放", StreamDate: "2026-12-29", Videos: []model.Video{
			{BVID: "BV1234567801", SourceType: model.SourceOfficial, Variant: model.VariantOfficial},
			{BVID: "BV1234567802", SourceType: model.SourceThirdParty, Variant: model.VariantClean},
			{BVID: "BV1234567803", SourceType: model.SourceThirdParty, Variant: model.VariantDanmaku},
		}},
		// 两条旧录像的来源和版本互相冲突，只有同一条录像上的合法组合才允许上报。
		{ID: 52, Title: "异常版本", StreamDate: "2026-12-28", Videos: []model.Video{
			{BVID: "BV1234567804", SourceType: model.SourceThirdParty, Variant: model.VariantOfficial},
			{BVID: "BV1234567805", SourceType: model.SourceOfficial, Variant: model.VariantClean},
		}},
	}
	if err := s.db.Create(&sessions).Error; err != nil {
		t.Fatal(err)
	}
	return s
}

func visitPayload(fields string) string {
	return `{"event_id":"` + uuid.NewString() + `",` + fields + `}`
}

func postVisit(t *testing.T, router http.Handler, body string, headers map[string]string, want int) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, testVisitPath, strings.NewReader(body))
	req.Header.Set("X-Lyco-Client", "web")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("X-Private-User-ID", "private-secret-example")
	req.Header.Set("Cookie", "key=cookie-secret-example")
	req.Header.Set("User-Agent", "ua-secret-example")
	req.Header.Set("Referer", "https://example.invalid/search?q=referer-secret-example")
	for k, v := range headers {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != want || want == 204 && w.Body.Len() != 0 || strings.Contains(w.Body.String(), "secret-example") {
		t.Fatalf("POST visits: expected %d, got %d %s", want, w.Code, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "private, no-store" || w.Header().Get("CDN-Cache-Control") != "no-store" {
		t.Fatalf("cacheable visit response: %v", w.Header())
	}
}

func TestVisitReportAndAdminOverview(t *testing.T) {
	s := visitTestServer(t)
	public, admin := s.RouterWithMode(false), s.RouterWithMode(true)
	getSessions := func(page string) {
		t.Helper()
		if w := monitorHTTP(public, "GET", "/api/v1/sessions?page="+page, "", false); w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	getSessions("1")
	started := time.Now().UnixMilli()
	postVisit(t, public, testGameVisit, map[string]string{"Sec-Fetch-Site": ""}, 204)
	postVisit(t, public, testGameVisit, nil, 204)
	postVisit(t, public, visitPayload(`"event_kind":"replay_open","session_id":51,"variant":"official"`), nil, 204)
	postVisit(t, public, visitPayload(`"event_kind":"version_select","session_id":51,"variant":"danmaku"`), nil, 204)
	postVisit(t, public, visitPayload(`"event_kind":"version_select","session_id":51,"variant":"clean"`), nil, 204)
	getSessions("1")
	getSessions("2")

	var events []observability.VisitEvent
	if err := s.db.Find(&events).Error; err != nil || len(events) != 4 {
		t.Fatalf("deduplicated events: %d, %v", len(events), err)
	}
	for _, e := range events {
		if e.Client != observability.ClientWeb || e.OccurredMS < started || e.OccurredMS > time.Now().UnixMilli() {
			t.Fatalf("unexpected client or time: %+v", e)
		}
	}
	want := observability.VisitCounts{GameOpens: 1, ReplayOpens: 3, VersionSelects: 2, Official: 1, Clean: 1, Danmaku: 1}
	o := monitorRead[observability.VisitOverview](t, admin, "visits")
	if o.Summary != want || len(o.Trend) != 24 || o.PeriodSec != 3600 ||
		!slices.Equal(o.Games, []observability.VisitGame{{GameID: 9001, Name: "测试游戏", Count: 1}}) ||
		!slices.Equal(o.Sessions, []observability.VisitSession{{SessionID: 51, Title: "多版本回放", StreamDate: "2026-12-29", Count: 3, Official: 1, Clean: 1, Danmaku: 1}}) {
		t.Fatalf("default visit overview: %+v", o)
	}
	for interval, points := range map[string]int{"5m": 5, "1h": 60, "24h": 24, "7d": 168} {
		got := monitorRead[observability.VisitOverview](t, admin, "visits?range="+interval)
		if got.Summary != want || len(got.Trend) != points {
			t.Fatalf("range %s: %+v", interval, got)
		}
	}

	// 轮询不产生新记录，上报流量与真实页面请求分开，也不使响应缓存或场次快照失效。
	viewer := monitorRead[observability.Page[observability.RequestRecord]](t, admin, "requests")
	if len(viewer.Items) != 3 || viewer.NextCursor.Sequence != 8 || viewer.Items[0].ResponseCache != observability.CacheMiss ||
		viewer.Items[1].ResponseCache != observability.CacheHit || viewer.Items[2].SnapshotCache != observability.CacheHit {
		t.Fatalf("viewer cache or traffic: %+v", viewer)
	}
	posts := monitorRead[observability.Page[observability.RequestRecord]](t, admin, "requests?traffic=telemetry")
	if len(posts.Items) != 5 {
		t.Fatalf("want five HTTP requests, including a retry: %+v", posts)
	}
	for _, r := range posts.Items {
		if r.Traffic != observability.TrafficTelemetry || r.Route != testVisitPath || r.ClientTag != "" || r.Target != nil || r.StatusCode == nil || *r.StatusCode != 204 {
			t.Fatalf("unexpected telemetry details: %+v", r)
		}
	}
	for _, path := range []string{"visits", "requests?traffic=telemetry"} {
		raw := monitorHTTP(admin, "GET", monitorPath+path, "", true).Body.String()
		for _, e := range events {
			if strings.Contains(raw, e.EventID) {
				t.Fatalf("%s exposed a deduplication ID", path)
			}
		}
	}
	if err := s.monitor.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	traffic := monitorRead[observability.Overview](t, admin, "overview?range=5m&traffic=telemetry")
	if traffic.Summary.Count != 5 || traffic.Summary.Status2xx != 5 || len(traffic.Routes) != 1 || traffic.Routes[0].Operation != testVisitPath {
		t.Fatalf("telemetry aggregate: %+v", traffic)
	}
}

func TestManagementTrafficExcludedFromAudience(t *testing.T) {
	for _, tc := range []struct {
		name, host, peer string
		listener         observability.Listener
		viewer           bool
	}{
		{"dedicated", "admin.example.test", "127.0.0.1:5000", observability.ListenerAdmin, false},
		{"direct IPv4", "127.0.0.1:8080", "127.0.0.1:5000", observability.ListenerPublic, false},
		{"direct IPv6", "[::1]:8080", "[::1]:5000", observability.ListenerPublic, false},
		{"local name", "Localhost.", "[::1]:5000", observability.ListenerShared, false},
		{"tunnel", "viewer.example.test", "127.0.0.1:5000", observability.ListenerPublic, true},
		{"shared tunnel", "viewer.example.test", "[::1]:5000", observability.ListenerShared, true},
		{"remote local host header", "127.0.0.1", "192.0.2.1:5000", observability.ListenerPublic, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := visitTestServer(t)
			if tc.listener == observability.ListenerShared {
				s.cfg.AdminPort = ""
			}
			router := s.RouterWithMode(tc.listener != observability.ListenerPublic)
			admin := s.RouterWithMode(true)
			send := func(method, path, body string, status int) {
				t.Helper()
				req := httptest.NewRequest(method, path, strings.NewReader(body))
				req.Host, req.RemoteAddr = tc.host, tc.peer
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("X-Lyco-Client", "web")
				req.Header.Set("X-Private-User-ID", "private-secret-example")
				req.Header.Set("X-Forwarded-For", "127.0.0.1")
				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)
				if w.Code != status || (status == 204 && (w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "private, no-store")) {
					t.Fatalf("%s: %d %v", path, w.Code, w.Header())
				}
			}
			want, prefStatus := 0, 204
			if tc.viewer {
				want, prefStatus = 1, 200
			}
			send("GET", "/api/v1/sessions", "", 200)
			send("POST", testVisitPath, testGameVisit, 204)
			send("POST", "/api/v1/telemetry/ui-preference", `{"client_id":"unique-client","choice":"rail","device":"desktop"}`, prefStatus)
			for _, table := range []any{&observability.VisitEvent{}, &observability.VisitDaily{}, &model.UIPreferenceStat{}} {
				var n int64
				if err := s.db.Model(table).Count(&n).Error; err != nil || n != int64(want) {
					t.Fatalf("%T: got %d, want %d, err %v", table, n, want, err)
				}
			}
			for path, count := range map[string]int{"requests": want, "requests?traffic=telemetry": 2 * want, "requests?traffic=admin": 3 * (1 - want)} {
				page := monitorRead[observability.Page[observability.RequestRecord]](t, admin, path)
				if len(page.Items) != count {
					t.Fatalf("%s: got %d, want %d", path, len(page.Items), count)
				}
				for _, record := range page.Items {
					if record.Listener != tc.listener || (!tc.viewer && record.ClientTag != "") {
						t.Fatalf("unexpected record: %+v", record)
					}
				}
			}
		})
	}
}

func TestVisitMonitorIsolation(t *testing.T) {
	s := monitoringServer(t)
	public, admin := s.RouterWithMode(false), s.RouterWithMode(true)
	if w := monitorHTTP(public, "GET", monitorPath+"visits", "", true); w.Code != 404 {
		t.Fatalf("public monitor: %d", w.Code)
	}
	if w := monitorHTTP(admin, "GET", monitorPath+"visits", "", false); w.Code != 401 || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("unauthenticated monitor: %d, %v", w.Code, w.Header())
	}
	if w := monitorHTTP(admin, "GET", monitorPath+"visits?range=30d", "", true); w.Code != 400 {
		t.Fatalf("unsupported range: %d", w.Code)
	}
}

func TestVisitPrivacyAndRequestLimits(t *testing.T) {
	s := visitTestServer(t)
	public := s.RouterWithMode(false)
	for _, tc := range []struct {
		key, value string
		status     int
	}{
		{"DNT", "1", 204}, {"Sec-GPC", "1", 204},
		{"X-Lyco-Client", "", 403}, {"X-Lyco-Client", "admin", 403}, {"X-Lyco-Client", "userscript", 403},
		{"Sec-Fetch-Site", "same-site", 403}, {"Sec-Fetch-Site", "cross-site", 403},
		{"Content-Type", "", 415}, {"Content-Type", "text/plain", 415},
	} {
		t.Run(tc.key+"="+tc.value, func(t *testing.T) {
			postVisit(t, public, testGameVisit, map[string]string{tc.key: tc.value}, tc.status)
		})
	}
	limit := testGameVisit + strings.Repeat(" ", 1024-len(testGameVisit))
	postVisit(t, public, limit+" ", nil, 413)
	var n int64
	if err := s.db.Model(&observability.VisitEvent{}).Count(&n).Error; err != nil || n != 0 {
		t.Fatalf("ignored/rejected events persisted: %d, %v", n, err)
	}
	postVisit(t, public, limit, map[string]string{"DNT": "0", "Content-Type": "application/json; charset=utf-8"}, 204)
	if err := s.db.Model(&observability.VisitEvent{}).Count(&n).Error; err != nil || n != 1 {
		t.Fatalf("valid boundary event missing: %d, %v", n, err)
	}
}

func TestVisitRejectsInvalidEvents(t *testing.T) {
	s := visitTestServer(t)
	public := s.RouterWithMode(false)
	for name, body := range map[string]string{
		"empty":                       "",
		"missing ID":                  `{"event_kind":"game_open","game_id":9001}`,
		"wrong UUID version":          strings.Replace(testGameVisit, "-461e-", "-161e-", 1),
		"wrong UUID variant":          strings.Replace(testGameVisit, "-9d11-", "-1d11-", 1),
		"trailing JSON":               testGameVisit + "{}",
		"duplicate key":               visitPayload(`"event_kind":"game_open","game_id":9001,"game_id":9001`),
		"zero ID":                     visitPayload(`"event_kind":"game_open","game_id":0`),
		"identity":                    visitPayload(`"event_kind":"game_open","game_id":9001,"client_id":"client-secret-example"`),
		"client time":                 visitPayload(`"event_kind":"game_open","game_id":9001,"occurred_ms":1`),
		"unknown action":              visitPayload(`"event_kind":"other","game_id":9001`),
		"missing game":                visitPayload(`"event_kind":"game_open","game_id":99999`),
		"wrong type":                  visitPayload(`"event_kind":"game_open","game_id":"9001"`),
		"mixed IDs":                   visitPayload(`"event_kind":"game_open","game_id":9001,"session_id":51`),
		"game with variant":           visitPayload(`"event_kind":"game_open","game_id":9001,"variant":"clean"`),
		"missing session":             visitPayload(`"event_kind":"replay_open","session_id":99,"variant":"official"`),
		"mixed targets":               visitPayload(`"event_kind":"replay_open","session_id":51,"game_id":9001,"variant":"clean"`),
		"missing variant":             visitPayload(`"event_kind":"version_select","session_id":51`),
		"invalid variant":             visitPayload(`"event_kind":"version_select","session_id":51,"variant":"other"`),
		"unavailable variant":         visitPayload(`"event_kind":"version_select","session_id":52,"variant":"danmaku"`),
		"third party marked official": visitPayload(`"event_kind":"replay_open","session_id":52,"variant":"official"`),
		"official marked clean":       visitPayload(`"event_kind":"version_select","session_id":52,"variant":"clean"`),
	} {
		t.Run(name, func(t *testing.T) { postVisit(t, public, body, nil, 400) })
	}
	var n int64
	if err := s.db.Model(&observability.VisitEvent{}).Count(&n).Error; err != nil || n != 0 {
		t.Fatalf("invalid events persisted: %d, %v", n, err)
	}
}

func TestVisitRateLimitIsIndependent(t *testing.T) {
	s := visitTestServer(t)
	s.monitor = nil // 过滤不依赖监控采集器。
	s.visitLimiter = newIPRateLimiter(1, time.Minute)
	s.limiter = newIPRateLimiter(1, time.Minute)
	public, admin := s.RouterWithMode(false), s.RouterWithMode(true)
	// 与下方观众请求使用相同的对端地址，管理端上报不占用任一配额。
	postVisit(t, admin, testGameVisit, nil, 204)
	if w := monitorHTTP(admin, "POST", "/api/v1/telemetry/ui-preference", "", false); w.Code != 204 {
		t.Fatalf("management preference: %d", w.Code)
	}
	postVisit(t, public, testGameVisit, map[string]string{"DNT": "1"}, 204)
	postVisit(t, public, testGameVisit, map[string]string{"Sec-GPC": "1"}, 204)
	postVisit(t, public, testGameVisit, nil, 204)
	postVisit(t, public, visitPayload(`"event_kind":"game_open","game_id":9001`), nil, 429)
	if w := monitorHTTP(public, "POST", "/api/v1/telemetry/ui-preference", `{"client_id":"unique-client","choice":"rail","device":"desktop"}`, false); w.Code != 200 {
		t.Fatalf("ordinary write quota consumed: %d %s", w.Code, w.Body.String())
	}
	var n int64
	if err := s.db.Model(&observability.VisitEvent{}).Count(&n).Error; err != nil || n != 1 {
		t.Fatalf("rate limit violated: %d, %v", n, err)
	}
}
