package api

import (
	"sync"
	"sync/atomic"
	"time"

	"biliup-clip/backend/internal/observability"
	"github.com/gin-gonic/gin"
)

// 场次列表、图库草稿和随机切片池共用单次构建、TTL 及失效规则。构建时不持有读写锁，
// 写请求无需等待查询结束；失效前已开始的构建不能覆盖新版本。
type snapshotCache[T any] struct {
	mu       sync.RWMutex
	buildMu  sync.Mutex
	snap     *T
	revision uint64
	fresh    func(*T) bool
	builds   atomic.Uint64
	failures atomic.Uint64
	waits    atomic.Uint64
	waitNS   atomic.Int64
}

func (c *snapshotCache[T]) Invalidate() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.revision++
	c.snap = nil
	c.mu.Unlock()
}

func (c *snapshotCache[T]) current() (*T, uint64) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.snap != nil && c.fresh(c.snap) {
		return c.snap, c.revision
	}
	return nil, c.revision
}

func (c *snapshotCache[T]) get(build func() (*T, error)) (*T, error) {
	if c == nil {
		return build()
	}
	if snap, _ := c.current(); snap != nil {
		return snap, nil
	}
	if !c.buildMu.TryLock() {
		start := time.Now()
		c.waits.Add(1)
		c.buildMu.Lock()
		c.waitNS.Add(time.Since(start).Nanoseconds())
	}
	defer c.buildMu.Unlock()
	snap, revision := c.current()
	if snap != nil {
		return snap, nil
	}

	c.builds.Add(1)
	snap, err := build()
	if err != nil {
		c.failures.Add(1)
		return nil, err
	}
	c.mu.Lock()
	if c.revision == revision {
		c.snap = snap
	}
	c.mu.Unlock()
	return snap, nil
}

type sessionsSnapshotCache = snapshotCache[sessionsSnapshot]

func newSessionsSnapshotCache() *sessionsSnapshotCache {
	return &sessionsSnapshotCache{fresh: func(snap *sessionsSnapshot) bool {
		return time.Since(snap.builtAt) < sessionsSnapshotTTL
	}}
}

// 同时到达时，只有实际执行构建的请求记为未命中。
func (cache *snapshotCache[T]) forRequest(c *gin.Context, build func() (*T, error)) (*T, error) {
	rec := monitorRecord(c)
	if cache == nil || rec == nil {
		return cache.get(build)
	}
	rec.SnapshotCache = observability.CacheHit
	return cache.get(func() (*T, error) {
		rec.SnapshotCache = observability.CacheMiss
		return build()
	})
}

type randomClipPoolCache = snapshotCache[randomClipPoolSnapshot]

func newRandomClipPoolCache() *randomClipPoolCache {
	return &randomClipPoolCache{fresh: func(snap *randomClipPoolSnapshot) bool {
		return time.Since(snap.builtAt) < randomClipPoolTTL && time.Now().Before(snap.draftsExpire)
	}}
}

func (s *Server) getRandomClipPool(c *gin.Context) (*randomClipPoolSnapshot, error) {
	return s.randomPool.forRequest(c, func() (*randomClipPoolSnapshot, error) {
		return s.buildRandomClipPool(s.db.WithContext(c.Request.Context()))
	})
}
