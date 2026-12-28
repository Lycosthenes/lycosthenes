package observability

import (
	"cmp"
	"context"
	"slices"
	"time"
)

type Stats struct {
	Count           int64    `json:"count"`
	QPS             *float64 `json:"qps"`
	Failures        int64    `json:"failures"`
	FailureRate     *float64 `json:"failure_rate"`
	Slow            int64    `json:"slow"`
	Status1xx       int64    `json:"status_1xx"`
	Status2xx       int64    `json:"status_2xx"`
	Status3xx       int64    `json:"status_3xx"`
	Status4xx       int64    `json:"status_4xx"`
	Status5xx       int64    `json:"status_5xx"`
	NoResponse      int64    `json:"no_response"`
	MeanMS          *float64 `json:"mean_ms"`
	P95MS           *float64 `json:"p95_ms"`
	P99MS           *float64 `json:"p99_ms"`
	MaxMS           *float64 `json:"max_ms"`
	CacheHitRate    *float64 `json:"cache_hit_rate"`
	SnapshotHitRate *float64 `json:"snapshot_hit_rate"`
	ResponseBytes   int64    `json:"response_bytes"`
	MeasuredSizes   int64    `json:"measured_sizes"`
	Retries         int64    `json:"retries"`
}

type TrendPoint struct {
	StartUnix int64 `json:"start_unix"`
	Stats
}

type RouteStats struct {
	Method    string   `json:"method"`
	Operation string   `json:"operation"`
	Provider  Provider `json:"provider"`
	Stats
}

type Overview struct {
	AsOf           time.Time    `json:"as_of"`
	PeriodSec      int64        `json:"period_sec"`
	BootID         string       `json:"boot_id"`
	InFlight       int          `json:"in_flight"`
	CurrentQPS     float64      `json:"current_qps"`
	DroppedTotal   uint64       `json:"dropped_total"`
	ArchiveDropped uint64       `json:"archive_dropped"`
	FlushFailed    bool         `json:"flush_failed"`
	Summary        Stats        `json:"summary"`
	Trend          []TrendPoint `json:"trend"`
	Routes         []RouteStats `json:"routes"`
}

func ratio(n, d int64) *float64 {
	if d <= 0 {
		return nil
	}
	v := float64(n) / float64(d)
	return &v
}

func (b *HTTPBucket) stats(seconds int64) Stats {
	s := Stats{
		Count: b.Count, QPS: ratio(b.Count, seconds), Failures: b.Failures, FailureRate: ratio(b.Failures, b.Count), Slow: b.Slow,
		Status1xx: b.Status1xx, Status2xx: b.Status2xx, Status3xx: b.Status3xx, Status4xx: b.Status4xx, Status5xx: b.Status5xx, NoResponse: b.NoResponse,
		MeanMS: ratio(b.TotalUS, 1000*b.Count), CacheHitRate: ratio(b.CacheHits, b.CacheHits+b.CacheMisses),
		SnapshotHitRate: ratio(b.SnapshotHits, b.SnapshotHits+b.SnapshotMisses),
		ResponseBytes:   b.ResponseBytes, MeasuredSizes: b.MeasuredSizes, Retries: b.Retries,
	}
	if b.Count > 0 {
		s.MaxMS = ratio(b.MaxUS, 1000)
		if p, ok := b.Latency.PercentileUS(95, b.MaxUS); ok {
			s.P95MS = ratio(p, 1000)
		}
		if p, ok := b.Latency.PercentileUS(99, b.MaxUS); ok {
			s.P99MS = ratio(p, 1000)
		}
	}
	return s
}

// Overview 用连续的 UTC 时间桶展示趋势，最后一个桶只统计到当前秒。
// 实时 QPS、在途数和丢弃量取当前进程，历史值由所有共享数据库的进程汇总。
func (c *Collector) Overview(ctx context.Context, now time.Time, window time.Duration, stream Stream, traffic Traffic) (Overview, error) {
	start, period, n, err := overviewWindow(now, window)
	if err != nil {
		return Overview{}, err
	}
	end := start + n*period
	rows, err := c.store.Buckets(ctx, start, end, period, stream, traffic)
	if err != nil {
		return Overview{}, err
	}
	o := Overview{AsOf: now.UTC(), PeriodSec: period, BootID: c.bootID, Trend: make([]TrendPoint, n), Routes: make([]RouteStats, 0),
		ArchiveDropped: c.store.Dropped(), FlushFailed: c.flushFailed.Load()}
	c.activeMu.Lock()
	o.InFlight = c.activeCounts[traffic]
	c.activeMu.Unlock()
	if stream == Outbound {
		o.CurrentQPS = c.calls.qps(traffic, now)
		o.DroppedTotal = c.callDrops.Load()
	} else {
		o.CurrentQPS = c.requests.qps(traffic, now)
		o.DroppedTotal = c.requestDrops.Load()
	}

	type route struct {
		method, operation string
		provider          Provider
	}
	byRoute := make(map[route]*HTTPBucket)
	points := make([]HTTPBucket, n)
	var all HTTPBucket
	for i := range rows {
		row := &rows[i]
		all.Merge(*row)
		points[(row.StartUnix-start)/period].Merge(*row)
		key := route{row.Method, row.Operation, row.Provider}
		if byRoute[key] == nil {
			byRoute[key] = &HTTPBucket{}
		}
		byRoute[key].Merge(*row)
	}
	seconds := now.Unix() + 1 - start
	o.Summary = all.stats(seconds)
	for i := range points {
		t := start + int64(i)*period
		o.Trend[i] = TrendPoint{t, points[i].stats(min(period, now.Unix()+1-t))}
	}
	for key, b := range byRoute {
		o.Routes = append(o.Routes, RouteStats{key.method, key.operation, key.provider, b.stats(seconds)})
	}
	slices.SortFunc(o.Routes, func(a, b RouteStats) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.Operation, b.Operation), cmp.Compare(a.Method, b.Method), cmp.Compare(a.Provider, b.Provider))
	})
	return o, nil
}
