package api

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// ==================== Gzip 压缩中间件（纯标准库，零额外依赖） ====================

var gzipWriterPool = sync.Pool{
	New: func() any {
		w, _ := gzip.NewWriterLevel(io.Discard, gzip.DefaultCompression)
		return w
	},
}

type gzipResponseWriter struct {
	gin.ResponseWriter
	gz      *gzip.Writer
	decided bool
	useGzip bool
}

func (g *gzipResponseWriter) decide() {
	if g.decided {
		return
	}
	g.decided = true
	if g.Header().Get("Content-Encoding") != "" {
		return
	}
	ct := strings.ToLower(g.Header().Get("Content-Type"))
	if strings.HasPrefix(ct, "image/") || strings.HasPrefix(ct, "video/") || strings.HasPrefix(ct, "audio/") || strings.Contains(ct, "octet-stream") {
		return
	}
	g.useGzip = true
	g.Header().Set("Content-Encoding", "gzip")
	g.Header().Add("Vary", "Accept-Encoding")
	g.Header().Del("Content-Length")
	w := gzipWriterPool.Get().(*gzip.Writer)
	w.Reset(g.ResponseWriter)
	g.gz = w
}

func (g *gzipResponseWriter) WriteHeader(code int) {
	if code == http.StatusNoContent || code == http.StatusNotModified {
		g.decided = true
		g.ResponseWriter.WriteHeader(code)
		return
	}
	g.decide()
	if g.useGzip {
		g.Header().Del("Content-Length")
	}
	g.ResponseWriter.WriteHeader(code)
}

func (g *gzipResponseWriter) WriteHeaderNow() {
	g.decide()
	if g.useGzip {
		g.Header().Del("Content-Length")
	}
	g.ResponseWriter.WriteHeaderNow()
}

func (g *gzipResponseWriter) Write(b []byte) (int, error) {
	g.decide()
	if g.useGzip && g.gz != nil {
		// Gin v1.12 render.Data 会在 WriteHeader 之后、Write 之前写入未压缩的 Content-Length，必须在此再次清除
		g.Header().Del("Content-Length")
		return g.gz.Write(b)
	}
	return g.ResponseWriter.Write(b)
}

func (g *gzipResponseWriter) WriteString(s string) (int, error) {
	g.decide()
	if g.useGzip && g.gz != nil {
		g.Header().Del("Content-Length")
		return g.gz.Write([]byte(s))
	}
	return g.ResponseWriter.WriteString(s)
}

func (g *gzipResponseWriter) close() {
	if g.gz != nil {
		g.Header().Del("Content-Length")
		_ = g.gz.Close()
		g.gz.Reset(io.Discard)
		gzipWriterPool.Put(g.gz)
		g.gz = nil
	}
}

func gzipMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !strings.Contains(c.GetHeader("Accept-Encoding"), "gzip") || c.GetHeader("Upgrade") != "" {
			c.Next()
			return
		}
		// 图片代理 / 缩略图二进制流本身已压缩，跳过 gzip
		p := c.Request.URL.Path
		if strings.HasPrefix(p, "/api/v1/proxy/") || strings.HasPrefix(p, "/api/v1/unconfirmed-thumbs/") ||
			strings.HasSuffix(p, ".png") || strings.HasSuffix(p, ".jpg") || strings.HasSuffix(p, ".jpeg") ||
			strings.HasSuffix(p, ".webp") || strings.HasSuffix(p, ".ico") {
			c.Next()
			return
		}
		gw := &gzipResponseWriter{ResponseWriter: c.Writer}
		c.Writer = gw
		defer gw.close()
		c.Next()
	}
}

// ==================== 轻量内存 TTL 缓存（含大响应预压缩 + 写操作自动失效） ====================

const respCachePreGzipMinBytes = 2048

type cacheEntry struct {
	payload   []byte
	gzipped   []byte
	expiresAt time.Time
}

type responseCache struct {
	mu      sync.RWMutex
	entries map[string]cacheEntry
	hooks   []func()
}

func newResponseCache() *responseCache {
	return &responseCache{
		entries: make(map[string]cacheEntry),
	}
}

func (rc *responseCache) OnInvalidate(fn func()) {
	if fn == nil {
		return
	}
	rc.mu.Lock()
	rc.hooks = append(rc.hooks, fn)
	rc.mu.Unlock()
}

func precompressGzip(raw []byte) []byte {
	if len(raw) < respCachePreGzipMinBytes {
		return nil
	}
	var buf bytes.Buffer
	buf.Grow(len(raw) / 4)
	w := gzipWriterPool.Get().(*gzip.Writer)
	w.Reset(&buf)
	_, err := w.Write(raw)
	closeErr := w.Close()
	w.Reset(io.Discard)
	gzipWriterPool.Put(w)
	if err != nil || closeErr != nil {
		return nil
	}
	out := make([]byte, buf.Len())
	copy(out, buf.Bytes())
	return out
}

func (rc *responseCache) Get(key string) ([]byte, bool) {
	rc.mu.RLock()
	e, ok := rc.entries[key]
	rc.mu.RUnlock()
	if !ok || time.Now().After(e.expiresAt) {
		return nil, false
	}
	return e.payload, true
}

func (rc *responseCache) getEntry(key string) (cacheEntry, bool) {
	rc.mu.RLock()
	e, ok := rc.entries[key]
	rc.mu.RUnlock()
	if !ok || time.Now().After(e.expiresAt) {
		return cacheEntry{}, false
	}
	return e, true
}

func (rc *responseCache) Set(key string, payload []byte, ttl time.Duration) {
	rc.setAndReturn(key, payload, ttl)
}

func (rc *responseCache) setAndReturn(key string, payload []byte, ttl time.Duration) cacheEntry {
	entry := cacheEntry{
		payload:   payload,
		gzipped:   precompressGzip(payload),
		expiresAt: time.Now().Add(ttl),
	}
	rc.mu.Lock()
	if len(rc.entries) > 256 {
		now := time.Now()
		for k, v := range rc.entries {
			if now.After(v.expiresAt) {
				delete(rc.entries, k)
			}
		}
	}
	rc.entries[key] = entry
	rc.mu.Unlock()
	return entry
}

func writeEntryJSON(c *gin.Context, entry cacheEntry) {
	if len(entry.gzipped) > 0 && strings.Contains(c.GetHeader("Accept-Encoding"), "gzip") {
		c.Header("Content-Encoding", "gzip")
		c.Header("Vary", "Accept-Encoding")
		c.Data(http.StatusOK, "application/json; charset=utf-8", entry.gzipped)
		return
	}
	c.Data(http.StatusOK, "application/json; charset=utf-8", entry.payload)
}

// ServeJSON 若缓存命中则直接输出（大响应直接输出预压缩 gzip 字节，零重复压缩 CPU 开销）
func (rc *responseCache) ServeJSON(c *gin.Context, key string) bool {
	if rc == nil {
		return false
	}
	entry, ok := rc.getEntry(key)
	if !ok {
		return false
	}
	writeEntryJSON(c, entry)
	return true
}

// SetAndServeJSON 写入缓存并直接输出（复用当次预压缩结果）
func (rc *responseCache) SetAndServeJSON(c *gin.Context, key string, payload []byte, ttl time.Duration) {
	if rc == nil {
		c.Data(http.StatusOK, "application/json; charset=utf-8", payload)
		return
	}
	entry := rc.setAndReturn(key, payload, ttl)
	writeEntryJSON(c, entry)
}

// setPublicEdgeCache 为公开只读响应设置 CDN 边缘短缓存头（浏览器始终重新校验 max-age=0，Cloudflare 边缘可按 s-maxage 缓存并后台刷新）
func setPublicEdgeCache(c *gin.Context, edgeTTLSeconds int) {
	if c.GetBool(ctxKeyAdminEnabled) || edgeTTLSeconds <= 0 {
		c.Header("Cache-Control", "no-cache")
		return
	}
	swr := edgeTTLSeconds * 2
	c.Header("Cache-Control", fmt.Sprintf("public, max-age=0, s-maxage=%d, stale-while-revalidate=%d", edgeTTLSeconds, swr))
	c.Header("CDN-Cache-Control", fmt.Sprintf("public, max-age=%d, stale-while-revalidate=%d", edgeTTLSeconds, swr))
}

// setPrivateNoStore 明确禁止任何共享代理/CDN 缓存含用户身份或敏感数据的接口
func setPrivateNoStore(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	c.Header("CDN-Cache-Control", "no-store")
}

// InvalidatePrefixes 仅清除 key 匹配指定前缀的缓存条目，不触发全量 snapshots/pools 重建
func (rc *responseCache) InvalidatePrefixes(prefixes ...string) {
	if rc == nil || len(prefixes) == 0 {
		return
	}
	rc.mu.Lock()
	for k := range rc.entries {
		for _, p := range prefixes {
			if p != "" && strings.HasPrefix(k, p) {
				delete(rc.entries, k)
				break
			}
		}
	}
	rc.mu.Unlock()
}

func (rc *responseCache) InvalidateAll() {
	if rc == nil {
		return
	}
	rc.mu.Lock()
	rc.entries = make(map[string]cacheEntry)
	hooks := append([]func(){}, rc.hooks...)
	rc.mu.Unlock()
	for _, fn := range hooks {
		fn()
	}
}

type cacheInvalidationScope int

const (
	cacheScopeNone cacheInvalidationScope = iota
	cacheScopeSiteInfo
	cacheScopeIdentity
	cacheScopeFeedback
	cacheScopeCollabRequest
	cacheScopeGameCatalog
	cacheScopeAll
)

func (s *Server) invalidateSiteSettingsCaches() {
	if s.respCache != nil {
		s.respCache.InvalidatePrefixes("site_info:")
	}
}

func (s *Server) invalidateIdentityCaches() {
	if s.respCache != nil {
		s.respCache.InvalidatePrefixes("contrib_leaderboard:")
	}
}

func (s *Server) invalidateFeedbackCaches() {
	if s.respCache != nil {
		s.respCache.InvalidatePrefixes("site_info:", "game_detail:", "contrib_leaderboard:")
	}
}

func (s *Server) invalidateCollabRequestCaches() {
	if s.respCache != nil {
		s.respCache.InvalidatePrefixes("site_info:", "unconfirmed:")
	}
}

func (s *Server) invalidateGameCatalogCaches() {
	if s.respCache != nil {
		s.respCache.InvalidatePrefixes("site_info:", "gallery:", "games_search:", "game_detail:", "annual_report:")
	}
}

func (s *Server) applyCacheInvalidation(scope cacheInvalidationScope) {
	switch scope {
	case cacheScopeNone:
		return
	case cacheScopeSiteInfo:
		s.invalidateSiteSettingsCaches()
	case cacheScopeIdentity:
		s.invalidateIdentityCaches()
	case cacheScopeFeedback:
		s.invalidateFeedbackCaches()
	case cacheScopeCollabRequest:
		s.invalidateCollabRequestCaches()
	case cacheScopeGameCatalog:
		s.invalidateGameCatalogCaches()
	default:
		if s.respCache != nil {
			s.respCache.InvalidateAll()
		}
	}
}

// classifyCacheInvalidation 按写接口语义收敛缓存失效范围，避免只读 POST、埋点或局部互动清空全站重型快照。
// 未显式匹配的新写接口默认保守落入 cacheScopeAll，防止数据陈旧。
func classifyCacheInvalidation(method, path string) cacheInvalidationScope {
	if method != http.MethodPost && method != http.MethodPut && method != http.MethodPatch && method != http.MethodDelete {
		return cacheScopeNone
	}

	// 1. 不影响公开响应缓存的查询类 POST / 遥测 / 留言 / 预热 / 后台运维控制
	switch path {
	case "/api/v1/sessions/lookup",
		"/api/v1/telemetry/ui-preference",
		"/api/v1/guestbook",
		"/api/v1/bili/auth/cookie",
		"/api/v1/bili/auth/logout",
		"/api/v1/admin/ai/config",
		"/api/v1/admin/ai/test",
		"/api/v1/admin/ai/reset-breaker",
		"/api/v1/admin/alerts/ack-all",
		"/api/v1/admin/alerts/channels",
		"/api/v1/admin/alerts/test",
		"/api/v1/admin/sync/policy",
		"/api/v1/admin/system/cleanup-thumbs",
		"/api/v1/admin/games/merge/preview",
		"/api/v1/admin/games/enrich/preview":
		return cacheScopeNone
	}
	if strings.HasPrefix(path, "/api/v1/videos/") && strings.HasSuffix(path, "/videoshot-cache") {
		return cacheScopeNone
	}
	if strings.HasPrefix(path, "/api/v1/admin/alerts/") || strings.HasPrefix(path, "/api/v1/admin/tasks/ai/") {
		return cacheScopeNone
	}
	if strings.HasPrefix(path, "/api/v1/admin/guestbook/") && path != "/api/v1/admin/guestbook/settings" {
		return cacheScopeNone
	}

	// 2. 仅影响 site_info 配置与统计的接口
	switch path {
	case "/api/v1/admin/site-settings",
		"/api/v1/admin/guestbook/settings",
		"/api/v1/admin/sources/config":
		return cacheScopeSiteInfo
	}

	// 3. 个人身份绑定/恢复（仅可能更新贡献榜昵称）
	if path == "/api/v1/identity/bind" || path == "/api/v1/identity/recover" {
		return cacheScopeIdentity
	}

	// 4. 纠错反馈（不含会写入 segment 的 /propose-fix）
	if path == "/api/v1/feedback" ||
		(strings.HasPrefix(path, "/api/v1/feedback/") && (strings.HasSuffix(path, "/agree") || strings.HasSuffix(path, "/confirm-resolved"))) ||
		strings.HasPrefix(path, "/api/v1/admin/feedback/") {
		return cacheScopeFeedback
	}

	// 5. 社区帮认请求发布/驳回（不改动已入库场次或切片）
	if path == "/api/v1/unconfirmed-requests" ||
		(strings.HasPrefix(path, "/api/v1/admin/unconfirmed-requests/") && strings.HasSuffix(path, "/dismiss")) {
		return cacheScopeCollabRequest
	}

	// 6. 新建游戏条目（不触发场次聚合和随机切片池重建）
	if path == "/api/v1/games/steam" || path == "/api/v1/games/custom" || path == "/api/v1/admin/games" {
		return cacheScopeGameCatalog
	}

	return cacheScopeAll
}

func (s *Server) cacheInvalidationMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		if c.Writer.Status() >= 400 {
			return
		}
		scope := classifyCacheInvalidation(c.Request.Method, c.Request.URL.Path)
		s.applyCacheInvalidation(scope)
	}
}
