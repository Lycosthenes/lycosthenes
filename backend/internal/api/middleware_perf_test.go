package api

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestIPRateLimiterExpirationAndCap(t *testing.T) {
	now := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	limiter := newIPRateLimiter(2, time.Minute)
	limiter.maxEntries = 3
	limiter.lastCleanup = now
	limiter.nowFn = func() time.Time { return now }

	// 正常限流：同一 IP 窗口内允许 2 次，第 3 次拒绝
	if !limiter.allow("10.0.0.1") || !limiter.allow("10.0.0.1") {
		t.Fatalf("expected first 2 requests to be allowed")
	}
	if limiter.allow("10.0.0.1") {
		t.Fatalf("expected 3rd request within window to be rate limited")
	}

	// 填满 maxEntries=3 后再插入新 IP，应回收最早到期条目而不是无限增长
	now = now.Add(5 * time.Second)
	if !limiter.allow("10.0.0.2") {
		t.Fatalf("expected 10.0.0.2 allowed")
	}
	now = now.Add(5 * time.Second)
	if !limiter.allow("10.0.0.3") {
		t.Fatalf("expected 10.0.0.3 allowed")
	}
	now = now.Add(5 * time.Second)
	if !limiter.allow("10.0.0.4") {
		t.Fatalf("expected 10.0.0.4 allowed after evicting oldest")
	}
	if len(limiter.buckets) > 3 {
		t.Fatalf("expected buckets len <= maxEntries(3), got %d", len(limiter.buckets))
	}
	if _, exists := limiter.buckets["10.0.0.1"]; exists {
		t.Fatalf("expected oldest bucket 10.0.0.1 to be evicted")
	}

	// 超过一个窗口后触发自动过期清理
	now = now.Add(2 * time.Minute)
	if !limiter.allow("10.0.0.5") {
		t.Fatalf("expected 10.0.0.5 allowed after window reset")
	}
	if len(limiter.buckets) != 1 {
		t.Fatalf("expected expired buckets to be cleaned up, got %d remaining", len(limiter.buckets))
	}
}

func TestResponseCacheInvalidatePrefixesVsAll(t *testing.T) {
	rc := newResponseCache()
	var hookCalls atomic.Int32
	rc.OnInvalidate(func() {
		hookCalls.Add(1)
	})

	rc.Set("site_info:pub", []byte(`{"ok":1}`), time.Minute)
	rc.Set("game_detail:42", []byte(`{"id":42}`), time.Minute)
	rc.Set("sessions:page=1", []byte(`{"items":[]}`), time.Minute)
	rc.Set("gallery:all", []byte(`{"games":[]}`), time.Minute)

	rc.InvalidatePrefixes("site_info:", "game_detail:")

	if _, ok := rc.Get("site_info:pub"); ok {
		t.Fatalf("expected site_info:pub invalidated")
	}
	if _, ok := rc.Get("game_detail:42"); ok {
		t.Fatalf("expected game_detail:42 invalidated")
	}
	if _, ok := rc.Get("sessions:page=1"); !ok {
		t.Fatalf("expected sessions:page=1 preserved")
	}
	if _, ok := rc.Get("gallery:all"); !ok {
		t.Fatalf("expected gallery:all preserved")
	}
	if hookCalls.Load() != 0 {
		t.Fatalf("expected OnInvalidate hooks not triggered by InvalidatePrefixes, got %d", hookCalls.Load())
	}

	rc.InvalidateAll()
	if _, ok := rc.Get("sessions:page=1"); ok {
		t.Fatalf("expected sessions:page=1 cleared on InvalidateAll")
	}
	if hookCalls.Load() != 1 {
		t.Fatalf("expected OnInvalidate hook called once on InvalidateAll, got %d", hookCalls.Load())
	}
}

func TestClassifyCacheInvalidation(t *testing.T) {
	cases := []struct {
		method string
		path   string
		want   cacheInvalidationScope
	}{
		{http.MethodGet, "/api/v1/sessions", cacheScopeNone},
		{http.MethodPost, "/api/v1/sessions/lookup", cacheScopeNone},
		{http.MethodPost, "/api/v1/telemetry/ui-preference", cacheScopeNone},
		{http.MethodPost, "/api/v1/telemetry/visits", cacheScopeNone},
		{http.MethodPost, "/api/v1/guestbook", cacheScopeNone},
		{http.MethodPost, "/api/v1/videos/BV1xx411c7mD/videoshot-cache", cacheScopeNone},
		{http.MethodPost, "/api/v1/admin/ai/test", cacheScopeNone},
		{http.MethodPost, "/api/v1/admin/alerts/12/ack", cacheScopeNone},
		{http.MethodPost, "/api/v1/admin/tasks/ai/pause", cacheScopeNone},
		{http.MethodPatch, "/api/v1/admin/guestbook/5", cacheScopeNone},
		{http.MethodPatch, "/api/v1/admin/guestbook/settings", cacheScopeSiteInfo},
		{http.MethodPatch, "/api/v1/admin/site-settings", cacheScopeSiteInfo},
		{http.MethodPatch, "/api/v1/admin/sources/config", cacheScopeSessions},
		{http.MethodPost, "/api/v1/admin/sources/preview-rules", cacheScopeNone},
		{http.MethodPatch, "/api/v1/admin/sync/policy", cacheScopeSessions},
		{http.MethodPost, "/api/v1/admin/sync/trigger", cacheScopeNone},
		{http.MethodPost, "/api/v1/admin/sessions/1/refresh", cacheScopeNone},
		{http.MethodPost, "/api/v1/admin/videos/BV1xx/refresh", cacheScopeNone},
		{http.MethodPost, "/api/v1/videos/import", cacheScopeNone},
		{http.MethodPost, "/api/v1/videos/BV1xx/align", cacheScopeSessions},
		{http.MethodPost, "/api/v1/admin/tasks/ai/32/retry", cacheScopeNone},
		{http.MethodPost, "/api/v1/sessions/8/ai-analyze", cacheScopeNone},
		{http.MethodPost, "/api/v1/sessions/8/ai-drafts/adopt", cacheScopeAll},
		{http.MethodPost, "/api/v1/sessions/8/ai-drafts/import", cacheScopeDrafts},
		{http.MethodPatch, "/api/v1/sessions/8/ai-drafts/draft-1", cacheScopeDrafts},
		{http.MethodPatch, "/api/v1/admin/games/8", cacheScopeGames},
		{http.MethodPost, "/api/v1/identity/bind", cacheScopeIdentity},
		{http.MethodPost, "/api/v1/identity/recover", cacheScopeIdentity},
		{http.MethodPost, "/api/v1/feedback", cacheScopeFeedback},
		{http.MethodPost, "/api/v1/feedback/9/agree", cacheScopeFeedback},
		{http.MethodPost, "/api/v1/feedback/9/confirm-resolved", cacheScopeFeedback},
		{http.MethodPatch, "/api/v1/admin/feedback/9", cacheScopeFeedback},
		{http.MethodPost, "/api/v1/feedback/9/propose-fix", cacheScopeAll},
		{http.MethodPost, "/api/v1/unconfirmed-requests", cacheScopeCollabRequest},
		{http.MethodPost, "/api/v1/admin/unconfirmed-requests/3/dismiss", cacheScopeCollabRequest},
		{http.MethodPost, "/api/v1/games/custom", cacheScopeGameCatalog},
		{http.MethodPost, "/api/v1/games/steam", cacheScopeGameCatalog},
		{http.MethodPost, "/api/v1/segments", cacheScopeAll},
		{http.MethodDelete, "/api/v1/admin/segments/abc", cacheScopeAll},
		{http.MethodPost, "/api/v1/some-future-mutation", cacheScopeAll},
	}

	for _, tc := range cases {
		got := classifyCacheInvalidation(tc.method, tc.path)
		if got != tc.want {
			t.Errorf("classifyCacheInvalidation(%s, %s) = %v, want %v", tc.method, tc.path, got, tc.want)
		}
	}
}

func TestCacheInvalidationMiddlewareGranularity(t *testing.T) {
	gin.SetMode(gin.TestMode)
	rc := newResponseCache()
	var fullHookCount atomic.Int32
	rc.OnInvalidate(func() {
		fullHookCount.Add(1)
	})

	srv := &Server{respCache: rc}
	r := gin.New()
	r.Use(srv.cacheInvalidationMiddleware())
	r.POST("/api/v1/sessions/lookup", func(c *gin.Context) { c.Status(http.StatusOK) })
	r.POST("/api/v1/feedback", func(c *gin.Context) { c.Status(http.StatusCreated) })
	r.POST("/api/v1/segments", func(c *gin.Context) { c.Status(http.StatusCreated) })

	seed := func() {
		rc.Set("site_info:pub", []byte(`{}`), time.Minute)
		rc.Set("game_detail:1", []byte(`{}`), time.Minute)
		rc.Set("sessions:p=1", []byte(`{}`), time.Minute)
		rc.Set("gallery:all", []byte(`{}`), time.Minute)
	}

	// 1. 只读 POST /sessions/lookup 不应清空任何缓存
	seed()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/sessions/lookup", nil))
	if _, ok := rc.Get("sessions:p=1"); !ok {
		t.Fatalf("expected /sessions/lookup to keep sessions cache")
	}
	if fullHookCount.Load() != 0 {
		t.Fatalf("expected /sessions/lookup not to fire full invalidate hooks")
	}

	// 2. POST /feedback 仅清 site_info/game_detail，保留 sessions 和 gallery
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/feedback", nil))
	if _, ok := rc.Get("site_info:pub"); ok {
		t.Fatalf("expected /feedback to invalidate site_info")
	}
	if _, ok := rc.Get("game_detail:1"); ok {
		t.Fatalf("expected /feedback to invalidate game_detail")
	}
	if _, ok := rc.Get("sessions:p=1"); !ok {
		t.Fatalf("expected /feedback to preserve sessions cache")
	}
	if _, ok := rc.Get("gallery:all"); !ok {
		t.Fatalf("expected /feedback to preserve gallery cache")
	}
	if fullHookCount.Load() != 0 {
		t.Fatalf("expected /feedback not to fire full invalidate hooks")
	}

	// 3. POST /segments 触发全量清空和 hooks
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/segments", nil))
	if _, ok := rc.Get("sessions:p=1"); ok {
		t.Fatalf("expected /segments to invalidate sessions cache")
	}
	if fullHookCount.Load() != 1 {
		t.Fatalf("expected /segments to fire full invalidate hook once, got %d", fullHookCount.Load())
	}
}
