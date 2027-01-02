package api

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"biliup-clip/backend/internal/service"
	"github.com/gin-gonic/gin"
)

func TestResponseCacheBudgets(t *testing.T) {
	rc := newResponseCache()
	rc.maxEntries = 2
	rc.maxBytes = 100
	s := Server{respCache: rc}
	rc.Set("a", []byte("a"), time.Minute)
	rc.Set("b", []byte("b"), time.Minute)
	if _, ok := rc.Get("a"); !ok {
		t.Fatal("first entry missing")
	}
	rc.Set("c", []byte("c"), time.Minute)
	if _, ok := rc.Get("b"); ok {
		t.Fatal("least recently used entry survived")
	}
	if st := s.CacheStats(); st.Hits != 1 || st.Misses != 1 || st.Evictions != 1 || st.Entries != 2 {
		t.Fatalf("invalid counters: %+v", st)
	}
	// 按实际占用容量计费，不能用极短切片引用过大底层数组。
	rc.Set("large", make([]byte, 4, 100), time.Minute)
	if _, ok := rc.Get("large"); ok {
		t.Fatal("oversize backing array retained")
	}
	rc.Set("c", make([]byte, 98), time.Minute)
	if st := s.CacheStats(); st.Bytes != 99 || st.Entries != 1 || st.Evictions != 2 {
		t.Fatalf("replacement budget: %+v", st)
	}
	rc.InvalidatePrefixes("c")
	if st := s.CacheStats(); st.Bytes != 0 || st.Entries != 0 || rc.order.Len() != 0 {
		t.Fatalf("leaked bytes on prefix invalidation: %+v", st)
	}
	rc.Set("expired", []byte("x"), -time.Minute)
	if _, ok := rc.Get("expired"); ok {
		t.Fatal("cached an expired response")
	}
	rc.Set("a", []byte("a"), time.Minute)
	rc.InvalidateAll()
	if st := s.CacheStats(); st.Bytes != 0 || st.Entries != 0 || rc.order.Len() != 0 {
		t.Fatalf("leaked bytes on invalidation: %+v", st)
	}
}

func TestResponseCachePrecompressedBudget(t *testing.T) {
	rc := newResponseCache()
	raw := bytes.Repeat([]byte("x"), 4096)
	rc.maxBytes = len("large") + cap(raw)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/", nil)
	c.Request.Header.Set("Accept-Encoding", "gzip")
	if rc.ServeJSON(c, "large") {
		t.Fatal("unexpected hit")
	}
	rc.SetAndServeJSON(c, "large", raw, time.Minute)
	if _, ok := rc.Get("large"); ok {
		t.Fatal("gzip bytes not included in response budget")
	}
	reader, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if got, err := io.ReadAll(reader); err != nil || !bytes.Equal(got, raw) {
		t.Fatal("large response not served", err)
	}
}

func TestResponseCacheInvalidationDuringBuild(t *testing.T) {
	for _, mode := range []string{"prefix", "all"} {
		t.Run(mode, func(t *testing.T) {
			const key = "sessions:query"
			rc := newResponseCache()
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest("GET", "/", nil)
			setPublicEdgeCache(c, 30)
			if rc.ServeJSON(c, key) {
				t.Fatal("unexpected hit")
			}
			if mode == "prefix" {
				rc.InvalidatePrefixes("sessions:")
			} else {
				rc.InvalidateAll()
			}
			rc.Set(key, []byte("fresh"), time.Minute)
			rc.SetAndServeJSON(c, key, []byte("old"), time.Minute)
			if data, ok := rc.Get(key); !ok || string(data) != "fresh" {
				t.Fatalf("invalidated response replaced fresh entry: %s", data)
			}
			if w.Header().Get("CDN-Cache-Control") != "no-store" {
				t.Fatal("invalidated response still cacheable by CDN")
			}
		})
	}
}

func TestCacheScopesPreserveUnrelatedEntries(t *testing.T) {
	s := &Server{respCache: newResponseCache(), sessionsCache: newSessionsSnapshotCache(), randomPool: newRandomClipPoolCache()}
	s.respCache.OnInvalidate(s.sessionsCache.Invalidate)
	s.respCache.OnInvalidate(s.randomPool.Invalidate)
	keys := []string{"sessions:1", "tagged_index", "site_info:pub", "unconfirmed:1", "game_detail:1", "annual_report:v1", "random-deck:all:0", "gallery:q", "games_search:user:q", "contrib_leaderboard:v1"}
	for _, key := range keys {
		s.respCache.Set(key, []byte("payload"), time.Minute)
	}
	s.sessionsCache.snap = &sessionsSnapshot{builtAt: time.Now()}
	s.randomPool.snap = &randomClipPoolSnapshot{builtAt: time.Now(), draftsExpire: time.Now().Add(galleryDraftTTL)}
	request := func(path string, handler gin.HandlerFunc, body string) {
		router := gin.New()
		router.Use(s.cacheInvalidationMiddleware())
		router.POST(path, handler)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	request("/api/v1/admin/sources/preview-rules", s.handleAdminPreviewTitleRules, `{"sample_mode":"custom","custom_titles":["无弹幕纯净流"]}`)
	if st := s.CacheStats(); st.Entries != len(keys) || s.sessionsCache.snap == nil || s.randomPool.snap == nil {
		t.Fatalf("preview cleared caches: %+v", st)
	}
	request("/api/v1/future", func(c *gin.Context) { s.invalidateCommitted(c, cacheScopeAIStatus); c.Status(http.StatusOK) }, "")
	if st := s.CacheStats(); st.Entries != len(keys)-1 || s.sessionsCache.snap != nil || s.randomPool.snap == nil {
		t.Fatalf("status cleared unrelated caches: %+v", st)
	}
	s.InvalidateDrafts()
	for _, key := range keys {
		_, ok := s.respCache.Get(key)
		if ok != (strings.HasPrefix(key, "games_search:") || strings.HasPrefix(key, "contrib_leaderboard:")) {
			t.Errorf("draft invalidation: key %s present=%v", key, ok)
		}
	}
	if s.randomPool.snap != nil {
		t.Fatal("draft change retained stale random pool")
	}
	s.InvalidateGames()
	if st := s.CacheStats(); st.Entries != 1 {
		t.Fatalf("unexpected game invalidation: %+v", st)
	}
}

func TestSnapshotCacheRejectsInvalidatedBuild(t *testing.T) {
	c := newSessionsSnapshotCache()
	old, fresh := &sessionsSnapshot{builtAt: time.Now()}, &sessionsSnapshot{builtAt: time.Now()}
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		_, _ = c.get(func() (*sessionsSnapshot, error) { close(started); <-release; return old, nil })
	}()
	<-started
	c.Invalidate()
	close(release)
	<-done
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			got, err := c.get(func() (*sessionsSnapshot, error) { return fresh, nil })
			if err != nil || got != fresh {
				t.Errorf("unexpected snapshot after concurrent invalidation: %p %v", got, err)
			}
		})
	}
	wg.Wait()
	if builds := c.builds.Load(); builds != 2 {
		t.Fatalf("built %d snapshots, want 2", builds)
	}
}

func TestSessionListCacheRefreshAndFailure(t *testing.T) {
	s, sess, _, _ := setupCollabTestServer(t)
	r := gin.New()
	r.GET("/sessions", s.handleListSessions)
	list := func(want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/sessions", nil))
		if w.Code != want {
			t.Fatalf("list status %d: %s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if !strings.Contains(list(http.StatusOK), sess.Title) || !strings.Contains(list(http.StatusOK), sess.Title) {
		t.Fatal("missing session on cache fill or hit")
	}
	if st := s.CacheStats(); st.Hits != 1 || st.Misses != 1 || st.SessionBuilds != 1 {
		t.Fatalf("initial stats: %+v", st)
	}
	if err := s.db.Model(&sess).Update("title", "updated").Error; err != nil {
		t.Fatal(err)
	}
	// CLI 与服务端使用各自的变更订阅，写入后由下一次巡检失效。
	cli := service.NewChangeFeed(s.db, nil)
	cli.Publish(service.SessionsChanged)
	if err := s.changes.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(list(http.StatusOK), "updated") {
		t.Fatal("session change retained stale response or snapshot")
	}
	if err := s.changes.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	if st := s.CacheStats(); st.Entries != 1 {
		t.Fatalf("replayed an unchanged revision: %+v", st)
	}
	s.changes.Publish(service.DraftsChanged)
	if err := s.db.Exec("ALTER TABLE ai_analysis_jobs RENAME TO unavailable_jobs").Error; err != nil {
		t.Fatal(err)
	}
	list(http.StatusInternalServerError)
	r.GET("/random-deck", s.handleRandomGameDeck)
	deck := httptest.NewRecorder()
	r.ServeHTTP(deck, httptest.NewRequest(http.MethodGet, "/random-deck", nil))
	if deck.Code != http.StatusInternalServerError || deck.Header().Get("CDN-Cache-Control") != "no-store" {
		t.Fatalf("random pool error cached: %d %+v", deck.Code, deck.Header())
	}
	if st := s.CacheStats(); st.Entries != 0 || st.SessionBuildFailures != 1 || st.RandomPoolBuildFailures != 1 {
		t.Fatalf("failed build cached: %+v", st)
	}
	if err := s.db.Exec("ALTER TABLE unavailable_jobs RENAME TO ai_analysis_jobs").Error; err != nil {
		t.Fatal(err)
	}
	list(http.StatusOK)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/random-deck", nil)
	if _, err := s.getRandomClipPool(c); err != nil {
		t.Fatal(err)
	}
	if st := s.CacheStats(); st.SessionBuilds != 4 || st.RandomPoolBuilds != 2 {
		t.Fatalf("snapshot not rebuilt after failure: %+v", st)
	}
}
