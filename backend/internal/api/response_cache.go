package api

import (
	"bytes"
	"compress/gzip"
	"container/list"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"biliup-clip/backend/internal/observability"

	"github.com/gin-gonic/gin"
)

const (
	respCachePreGzipMinBytes = 2048
	responseCacheRevisionKey = "api.responseCache.revision"
)

type cacheEntry struct {
	payload   []byte
	gzipped   []byte
	expiresAt time.Time
	order     *list.Element
}

// 计入键和两种响应的切片容量。map 与 LRU 元数据由条目上限约束。
func (e cacheEntry) size(key string) int {
	return len(key) + cap(e.payload) + cap(e.gzipped)
}

type responseCache struct {
	mu                          sync.Mutex
	entries                     map[string]cacheEntry
	order                       list.List
	hooks                       []func()
	revision                    uint64
	hits, misses, evictions     uint64
	bytes, maxBytes, maxEntries int
}

func newResponseCache() *responseCache {
	return &responseCache{
		entries:    make(map[string]cacheEntry),
		maxEntries: 256,
		maxBytes:   16 << 20,
	}
}

type CacheStats struct {
	HitRate                 *float64 `json:"hit_rate"`
	Hits                    uint64   `json:"hits"`
	Misses                  uint64   `json:"misses"`
	Evictions               uint64   `json:"evictions"`
	Entries                 int      `json:"entries"`
	Bytes                   int      `json:"bytes"`
	MaxEntries              int      `json:"max_entries"`
	MaxBytes                int      `json:"max_bytes"`
	SessionBuilds           uint64   `json:"session_builds"`
	SessionBuildFailures    uint64   `json:"session_build_failures"`
	RandomPoolBuilds        uint64   `json:"random_pool_builds"`
	RandomPoolBuildFailures uint64   `json:"random_pool_build_failures"`
	DraftBuilds             uint64   `json:"draft_builds"`
	DraftBuildFailures      uint64   `json:"draft_build_failures"`
	DraftWaitCount          uint64   `json:"draft_wait_count"`
	DraftWaitMS             int64    `json:"draft_wait_ms"`
}

func (s *Server) CacheStats() CacheStats {
	var stats CacheStats
	if rc := s.respCache; rc != nil {
		rc.mu.Lock()
		stats.Hits, stats.Misses, stats.Evictions = rc.hits, rc.misses, rc.evictions
		if total := stats.Hits + stats.Misses; total > 0 {
			rate := float64(stats.Hits) / float64(total)
			stats.HitRate = &rate
		}
		stats.Entries, stats.Bytes = len(rc.entries), rc.bytes
		stats.MaxEntries, stats.MaxBytes = rc.maxEntries, rc.maxBytes
		rc.mu.Unlock()
	}
	if c := s.sessionsCache; c != nil {
		stats.SessionBuilds, stats.SessionBuildFailures = c.builds.Load(), c.failures.Load()
	}
	if c := s.randomPool; c != nil {
		stats.RandomPoolBuilds, stats.RandomPoolBuildFailures = c.builds.Load(), c.failures.Load()
	}
	if c := s.galleryDrafts; c != nil {
		stats.DraftBuilds, stats.DraftBuildFailures = c.builds.Load(), c.failures.Load()
		stats.DraftWaitCount, stats.DraftWaitMS = c.waits.Load(), time.Duration(c.waitNS.Load()).Milliseconds()
	}
	return stats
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

func (rc *responseCache) removeLocked(key string) {
	if entry, ok := rc.entries[key]; ok {
		rc.order.Remove(entry.order)
		rc.bytes -= entry.size(key)
		delete(rc.entries, key)
	}
}

func (rc *responseCache) getEntry(key string) (cacheEntry, uint64, bool) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	entry, ok := rc.entries[key]
	if !ok || !time.Now().Before(entry.expiresAt) {
		rc.removeLocked(key)
		rc.misses++
		return cacheEntry{}, rc.revision, false
	}
	rc.hits++
	rc.order.MoveToFront(entry.order)
	return entry, rc.revision, true
}

func (rc *responseCache) Get(key string) ([]byte, bool) {
	entry, _, ok := rc.getEntry(key)
	return entry.payload, ok
}

func (rc *responseCache) Set(key string, payload []byte, ttl time.Duration) {
	rc.store(key, payload, ttl, nil)
}

// 先在锁外压缩。写回时核对查询开始前记录的版本，避免并发操作清空缓存后旧响应再次写入。
// 返回值中的 bool 表示本次构建期间数据版本是否仍有效。
func (rc *responseCache) store(key string, payload []byte, ttl time.Duration, revision *uint64) (cacheEntry, bool) {
	entry := cacheEntry{payload: payload, expiresAt: time.Now().Add(ttl)}
	if entry.size(key) <= rc.maxBytes {
		entry.gzipped = precompressGzip(payload)
	}
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if revision != nil && rc.revision != *revision {
		return entry, false
	}
	rc.removeLocked(key)
	size := entry.size(key)
	if size > rc.maxBytes || rc.maxEntries <= 0 || ttl <= 0 {
		return entry, true
	}
	if len(rc.entries) >= rc.maxEntries || rc.bytes+size > rc.maxBytes {
		now := time.Now()
		for k, e := range rc.entries {
			if !now.Before(e.expiresAt) {
				rc.removeLocked(k)
			}
		}
		for len(rc.entries) >= rc.maxEntries || rc.bytes+size > rc.maxBytes {
			rc.removeLocked(rc.order.Back().Value.(string))
			rc.evictions++
		}
	}
	entry.order = rc.order.PushFront(key)
	rc.entries[key] = entry
	rc.bytes += size
	return entry, true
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
	entry, revision, ok := rc.getEntry(key)
	if r := monitorRecord(c); r != nil {
		r.ResponseCache = observability.CacheMiss
		if ok {
			r.ResponseCache = observability.CacheHit
		}
	}
	if !ok {
		c.Set(responseCacheRevisionKey, revision)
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
	revision := c.GetUint64(responseCacheRevisionKey)
	entry, current := rc.store(key, payload, ttl, &revision)
	if !current {
		setPrivateNoStore(c)
	}
	writeEntryJSON(c, entry)
}

// InvalidatePrefixes 仅清除 key 匹配指定前缀的缓存条目，不触发全量 snapshots/pools 重建
func (rc *responseCache) InvalidatePrefixes(prefixes ...string) {
	if rc == nil || len(prefixes) == 0 {
		return
	}
	rc.mu.Lock()
	rc.revision++
	for k := range rc.entries {
		for _, p := range prefixes {
			if p != "" && strings.HasPrefix(k, p) {
				rc.removeLocked(k)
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
	hooks := append([]func(){}, rc.hooks...)
	rc.mu.Unlock()
	// 先失效底层快照，再推进响应版本，防止新请求在两步之间读到旧快照并缓存。
	for _, fn := range hooks {
		fn()
	}
	rc.mu.Lock()
	rc.revision++
	clear(rc.entries)
	rc.order.Init()
	rc.bytes = 0
	rc.mu.Unlock()
}
