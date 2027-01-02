package api

import (
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"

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

type cacheInvalidationScope int

const (
	cacheScopeNone cacheInvalidationScope = iota
	cacheScopeSiteInfo
	cacheScopeIdentity
	cacheScopeFeedback
	cacheScopeCollabRequest
	cacheScopeGameCatalog
	cacheScopeSessions
	cacheScopeDrafts
	cacheScopeAIStatus
	cacheScopeGames
	cacheScopeAll
)

func (s *Server) invalidateSiteSettingsCaches() {
	s.respCache.InvalidatePrefixes("site_info:")
}

// InvalidateAIStatus 只更新场次状态。排队、取消和失败均不替换上一份成功的草稿。
func (s *Server) InvalidateAIStatus() {
	s.sessionsCache.Invalidate()
	s.respCache.InvalidatePrefixes("sessions:")
}

// InvalidateSessions 使录像来源、分 P、时长和场次摘要的所有投影失效。
func (s *Server) InvalidateSessions() {
	s.galleryDrafts.Invalidate()
	s.sessionsCache.Invalidate()
	s.randomPool.Invalidate()
	s.respCache.InvalidatePrefixes("sessions:", "tagged_index", "site_info:", "unconfirmed:",
		"game_detail:", "gallery:", "annual_report:", "random-deck:")
}

// InvalidateDrafts 草稿会参与场次筛选、游戏时长统计和随机切片抽取。
func (s *Server) InvalidateDrafts() {
	s.InvalidateSessions()
}

// InvalidateGames 更新已有游戏时，场次标签和随机池中的游戏卡片也需要刷新。
func (s *Server) InvalidateGames() {
	s.InvalidateSessions()
	s.respCache.InvalidatePrefixes("games_search:")
}

// invalidateScope 仅失效本机缓存，其他进程的写入通知也可调用。
func (s *Server) invalidateScope(scope cacheInvalidationScope) {
	if s.consensus != nil && (scope == cacheScopeAll || scope == cacheScopeSessions || scope == cacheScopeGames) {
		s.consensus.InvalidateAll()
	}
	switch scope {
	case cacheScopeNone:
		return
	case cacheScopeSiteInfo:
		s.invalidateSiteSettingsCaches()
	case cacheScopeIdentity:
		s.respCache.InvalidatePrefixes("contrib_leaderboard:")
	case cacheScopeFeedback:
		s.respCache.InvalidatePrefixes("site_info:", "game_detail:", "contrib_leaderboard:")
	case cacheScopeCollabRequest:
		s.respCache.InvalidatePrefixes("site_info:", "unconfirmed:")
	case cacheScopeGameCatalog:
		// 新建条目可能按别名或第三方平台 ID 补全之前未匹配的草稿。
		s.galleryDrafts.Invalidate()
		s.randomPool.Invalidate()
		s.respCache.InvalidatePrefixes("site_info:", "gallery:", "games_search:", "game_detail:", "annual_report:", "random-deck:")
	case cacheScopeSessions:
		s.InvalidateSessions()
	case cacheScopeDrafts:
		s.InvalidateDrafts()
	case cacheScopeGames:
		s.InvalidateGames()
	case cacheScopeAIStatus:
		s.InvalidateAIStatus()
	default:
		s.respCache.InvalidateAll()
	}
}

func (s *Server) applyCacheInvalidation(scope cacheInvalidationScope) {
	if scope != cacheScopeNone {
		s.invalidateScope(scope)
		s.recordHTTPChange(scope)
	}
}

const cacheCommittedKey = "api.cache.committed"

// invalidateCommitted 用于已确认写入成功的业务操作，避免中间件再按路径重复通知。
func (s *Server) invalidateCommitted(c *gin.Context, scope cacheInvalidationScope) {
	s.applyCacheInvalidation(scope)
	c.Set(cacheCommittedKey, true)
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
		"/api/v1/moderation/session", "/api/v1/moderation/exit",
		"/api/v1/telemetry/ui-preference", "/api/v1/telemetry/visits",
		"/api/v1/guestbook",
		"/api/v1/bili/auth/cookie",
		"/api/v1/bili/auth/logout",
		"/api/v1/admin/ai/config",
		"/api/v1/admin/ai/test",
		"/api/v1/admin/ai/reset-breaker",
		"/api/v1/admin/alerts/ack-all",
		"/api/v1/admin/alerts/channels",
		"/api/v1/admin/alerts/test",
		"/api/v1/admin/sources/preview-rules",
		"/api/v1/videos/sync-up",
		"/api/v1/videos/import",
		"/api/v1/admin/sync/trigger",
		"/api/v1/admin/sessions/auto-merge",
		"/api/v1/admin/system/cleanup-thumbs",
		"/api/v1/admin/games/merge/preview", "/api/v1/admin/contributors/merge/preview",
		"/api/v1/admin/games/enrich/preview":
		return cacheScopeNone
	}
	if strings.HasPrefix(path, "/api/v1/videos/") && (strings.HasSuffix(path, "/videoshot-cache") || strings.HasSuffix(path, "/auto-align")) {
		return cacheScopeNone
	}
	if strings.HasPrefix(path, "/api/v1/admin/alerts/") {
		return cacheScopeNone
	}
	if strings.HasPrefix(path, "/api/v1/admin/guestbook/") && path != "/api/v1/admin/guestbook/settings" {
		return cacheScopeNone
	}

	// 2. 仅影响 site_info 配置与统计的接口
	switch path {
	case "/api/v1/admin/site-settings",
		"/api/v1/admin/guestbook/settings":
		return cacheScopeSiteInfo
	}

	// 3. 个人身份绑定/恢复（仅可能更新贡献榜昵称）
	if path == "/api/v1/identity/bind" || path == "/api/v1/identity/recover" {
		return cacheScopeIdentity
	}

	// 4. 纠错反馈（不含会写入 segment 的 /propose-fix）
	if strings.HasPrefix(path, "/api/v1/moderation/feedback/") || path == "/api/v1/feedback" ||
		(strings.HasPrefix(path, "/api/v1/feedback/") && (strings.HasSuffix(path, "/agree") || strings.HasSuffix(path, "/confirm-resolved"))) ||
		strings.HasPrefix(path, "/api/v1/admin/feedback/") {
		return cacheScopeFeedback
	}

	// 5. 社区帮认请求发布/驳回（不改动已入库场次或切片）
	if path == "/api/v1/unconfirmed-requests" ||
		(strings.HasPrefix(path, "/api/v1/admin/unconfirmed-requests/") && strings.HasSuffix(path, "/dismiss")) {
		return cacheScopeCollabRequest
	}

	// 6. 新建游戏条目
	if path == "/api/v1/games/steam" || path == "/api/v1/games/custom" || path == "/api/v1/admin/games" {
		return cacheScopeGameCatalog
	}

	// 7. AI 调度与录播同步由服务层在每次写入后通知，跳过 HTTP 重复通知。
	// 采纳会同时写入切片、积分和投票，保留全量失效。
	switch {
	case strings.HasPrefix(path, "/api/v1/admin/tasks/ai/"):
		return cacheScopeNone
	case strings.HasSuffix(path, "/refresh") && (strings.HasPrefix(path, "/api/v1/admin/videos/") || strings.HasPrefix(path, "/api/v1/admin/sessions/")):
		return cacheScopeNone
	case strings.HasPrefix(path, "/api/v1/admin/ai-jobs/"):
		return cacheScopeDrafts
	case strings.HasPrefix(path, "/api/v1/sessions/"):
		switch {
		case strings.HasSuffix(path, "/ai-analyze"), strings.HasSuffix(path, "/ai-prepare"):
			return cacheScopeNone
		case strings.Contains(path, "/ai-drafts/") && !strings.HasSuffix(path, "/adopt"):
			return cacheScopeDrafts
		}
	case strings.HasPrefix(path, "/api/v1/admin/games/"):
		return cacheScopeGames
	case path == "/api/v1/admin/sources/config", path == "/api/v1/admin/sync/policy",
		strings.HasPrefix(path, "/api/v1/videos/"), strings.HasPrefix(path, "/api/v1/admin/videos/"):
		return cacheScopeSessions
	}

	return cacheScopeAll
}

func (s *Server) cacheInvalidationMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		if c.Writer.Status() >= 400 || c.GetBool(cacheCommittedKey) {
			return
		}
		scope := classifyCacheInvalidation(c.Request.Method, c.Request.URL.Path)
		s.applyCacheInvalidation(scope)
	}
}
