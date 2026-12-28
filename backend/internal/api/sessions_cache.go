package api

import (
	"sync"
	"sync/atomic"
	"time"
)

// 场次列表和随机切片池共用单次构建、TTL 及失效规则。构建时不持有读写锁，
// 写请求无需等待查询结束；失效前已开始的构建不能覆盖新版本。
type snapshotCache[T any] struct {
	mu       sync.RWMutex
	buildMu  sync.Mutex
	snap     *T
	revision uint64
	fresh    func(*T) bool
	builds   atomic.Uint64
	failures atomic.Uint64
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
	c.buildMu.Lock()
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

func (s *Server) getSessionsSnapshot() (*sessionsSnapshot, error) {
	return s.sessionsCache.get(s.buildSessionsSnapshot)
}

type randomClipPoolCache = snapshotCache[randomClipPoolSnapshot]

func newRandomClipPoolCache() *randomClipPoolCache {
	return &randomClipPoolCache{fresh: func(snap *randomClipPoolSnapshot) bool {
		return time.Since(snap.builtAt) < randomClipPoolTTL
	}}
}

func (s *Server) getRandomClipPool() (*randomClipPoolSnapshot, error) {
	return s.randomPool.get(s.buildRandomClipPool)
}
