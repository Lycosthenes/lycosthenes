package steam

import (
	"sync"
	"time"
)

const defaultCacheMaxEntries = 2000

type ttlCacheEntry[V any] struct {
	value V
	exp   time.Time
}

// ttlCache is a bounded, concurrency-safe generic TTL cache used across
// Steam, Bangumi, and Modrinth lookup results.
type ttlCache[K comparable, V any] struct {
	mu         sync.RWMutex
	entries    map[K]ttlCacheEntry[V]
	maxEntries int
	now        func() time.Time
}

func newTTLCache[K comparable, V any](maxEntries int) *ttlCache[K, V] {
	if maxEntries <= 0 {
		maxEntries = defaultCacheMaxEntries
	}
	return &ttlCache[K, V]{
		entries:    make(map[K]ttlCacheEntry[V]),
		maxEntries: maxEntries,
		now:        time.Now,
	}
}

func (c *ttlCache[K, V]) Get(key K) (V, bool) {
	var zero V
	now := c.now()

	c.mu.RLock()
	entry, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok {
		return zero, false
	}
	if !now.Before(entry.exp) {
		c.mu.Lock()
		if cur, exists := c.entries[key]; exists && !c.now().Before(cur.exp) {
			delete(c.entries, key)
		}
		c.mu.Unlock()
		return zero, false
	}
	return entry.value, true
}

func (c *ttlCache[K, V]) Set(key K, value V, ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	now := c.now()
	exp := now.Add(ttl)

	c.mu.Lock()
	defer c.mu.Unlock()

	if _, exists := c.entries[key]; !exists && len(c.entries) >= c.maxEntries {
		// 1) Evict all expired entries first.
		for k, e := range c.entries {
			if !now.Before(e.exp) {
				delete(c.entries, k)
			}
		}
		// 2) If still at capacity, evict the soonest-expiring entry.
		if len(c.entries) >= c.maxEntries {
			var oldestKey K
			var oldestExp time.Time
			first := true
			for k, e := range c.entries {
				if first || e.exp.Before(oldestExp) {
					oldestKey = k
					oldestExp = e.exp
					first = false
				}
			}
			if !first {
				delete(c.entries, oldestKey)
			}
		}
	}

	c.entries[key] = ttlCacheEntry[V]{value: value, exp: exp}
}

func (c *ttlCache[K, V]) Len() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.entries)
}
