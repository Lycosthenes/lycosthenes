package observability

import (
	"slices"
	"sync"
	"time"
)

// 完成记录入队后只读。取页时复制有界的指针切片，筛选、序列化不阻塞新请求。
type ring[T RequestRecord | OutboundCall] struct {
	mu    sync.RWMutex
	items []*T
	last  uint64
	rate  [10]secondCounts
}

type secondCounts struct {
	second int64
	counts map[Traffic]int
}

func (r *ring[T]) append(record *T, traffic Traffic, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.items[r.last%uint64(len(r.items))] = record
	r.last++
	second := now.Unix()
	b := &r.rate[second%int64(len(r.rate))]
	if b.second != second || b.counts == nil {
		b.second = second
		if b.counts == nil {
			b.counts = make(map[Traffic]int)
		}
		clear(b.counts)
	}
	b.counts[traffic]++
	b.counts[""]++
}

func (r *ring[T]) qps(traffic Traffic, now time.Time) float64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var n int
	for _, b := range r.rate {
		if age := now.Unix() - b.second; age >= 0 && age < int64(len(r.rate)) {
			n += b.counts[traffic]
		}
	}
	return float64(n) / float64(len(r.rate))
}

func (r *ring[T]) read(boot string, stream Stream, after *Cursor, limit int, match func(*T) bool) Page[T] {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	page := Page[T]{Items: make([]T, 0, limit), NextCursor: Cursor{BootID: boot, Stream: stream}}
	r.mu.RLock()
	last := r.last
	capacity := uint64(len(r.items))
	first := last - min(last, capacity)
	if after != nil {
		if after.BootID != boot || after.Stream != stream || after.Sequence > last {
			page.Reset = true
		} else if after.Sequence < first {
			page.Overwritten = first - after.Sequence
		} else {
			first = after.Sequence
		}
	}
	records := make([]*T, last-first)
	if n := copy(records, r.items[first%capacity:]); n < len(records) {
		copy(records[n:], r.items)
	}
	r.mu.RUnlock()
	page.NextCursor.Sequence = last
	if after == nil || page.Reset {
		// 新页面从最新的匹配项开始，相同时间戳不影响先后顺序。
		for i := len(records) - 1; i >= 0 && len(page.Items) < limit; i-- {
			if match == nil || match(records[i]) {
				page.Items = append(page.Items, *records[i])
			}
		}
		slices.Reverse(page.Items)
		return page
	}
	for i, record := range records {
		if match == nil || match(record) {
			page.Items = append(page.Items, *record)
			if len(page.Items) == limit {
				page.NextCursor.Sequence = first + uint64(i+1)
				page.HasMore = page.NextCursor.Sequence < last
				break
			}
		}
	}
	return page
}
