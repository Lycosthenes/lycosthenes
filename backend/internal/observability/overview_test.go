package observability

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func assertMonitorMetric(t *testing.T, name string, got *float64, want float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s is null, want %v", name, want)
	}
	if *got != want {
		t.Fatalf("%s = %v, want %v", name, *got, want)
	}
}

func TestOverviewUTCWindowsAndEmptyData(t *testing.T) {
	// 非整点时区，验证按 UTC 对齐，并且跨日后仍能补齐所有桶。
	now := time.Date(2026, 12, 29, 5, 46, 14, 900_000_000, time.FixedZone("UTC+0545", 5*3600+45*60))
	for _, tc := range []struct {
		window, period time.Duration
		points         int
	}{
		{5 * time.Minute, time.Minute, 5},
		{time.Hour, time.Minute, 60},
		{24 * time.Hour, time.Hour, 24},
		{7 * 24 * time.Hour, time.Hour, 168},
	} {
		t.Run(tc.window.String(), func(t *testing.T) {
			c := NewCollector(newHistoryDB(t))
			load := func() Overview {
				t.Helper()
				o, err := c.Overview(t.Context(), now, tc.window, Inbound, TrafficViewer)
				if err != nil {
					t.Fatal(err)
				}
				return o
			}
			o := load()
			if o.AsOf.Location() != time.UTC || !o.AsOf.Equal(now) || o.BootID != c.BootID() || o.PeriodSec != int64(tc.period/time.Second) || len(o.Trend) != tc.points || o.Routes == nil || len(o.Routes) != 0 {
				t.Fatalf("invalid empty window: %s, %d points, %d routes", o.AsOf, len(o.Trend), len(o.Routes))
			}
			raw, err := json.Marshal(o.Summary)
			if err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"failure_rate", "mean_ms", "p95_ms", "p99_ms", "max_ms", "cache_hit_rate", "snapshot_hit_rate"} {
				if !strings.Contains(string(raw), `"`+key+`":null`) {
					t.Fatalf("empty %s not null: %s", key, raw)
				}
			}
			assertMonitorMetric(t, "empty window qps", o.Summary.QPS, 0)
			end := now.UTC().Truncate(tc.period).Add(tc.period)
			start := end.Add(-tc.window)
			c.store.AddRequest(requestSample("outside-before", start.Add(-time.Microsecond), 503, 1))
			c.store.AddRequest(requestSample("first", start, 200, 10))
			c.store.AddRequest(requestSample("last", now, 200, 0))
			c.store.AddRequest(requestSample("outside-after", end, 503, 1))
			flushStore(t, c.store, now)
			o = load()
			if o.Summary.Count != 2 || o.Summary.Failures != 0 || len(o.Routes) != 1 {
				t.Fatalf("window bounds: %+v", o.Summary)
			}
			assertMonitorMetric(t, "window qps", o.Summary.QPS, 2/float64(now.Unix()+1-start.Unix()))
			for i, p := range o.Trend {
				if p.StartUnix != start.Add(time.Duration(i)*tc.period).Unix() {
					t.Fatalf("misaligned UTC point %d at %d", i, p.StartUnix)
				}
				switch i {
				case 0:
					if p.Count != 1 {
						t.Fatal("lost first bucket")
					}
					assertMonitorMetric(t, "full bucket qps", p.QPS, 1/float64(o.PeriodSec))
				case tc.points - 1:
					if p.Count != 1 {
						t.Fatal("lost active bucket")
					}
					assertMonitorMetric(t, "partial bucket qps", p.QPS, 1/float64(now.Unix()+1-p.StartUnix))
					assertMonitorMetric(t, "measured zero duration", p.P95MS, 0)
					assertMonitorMetric(t, "zero failure", p.FailureRate, 0)
				default:
					if p.Count != 0 || p.P95MS != nil || p.MeanMS != nil || p.FailureRate != nil {
						t.Fatalf("non-empty gap %+v", p)
					}
				}
			}
		})
	}
	c := NewCollector(newHistoryDB(t))
	if _, err := c.Overview(t.Context(), now, 6*time.Minute, Inbound, TrafficViewer); err == nil {
		t.Fatal("unsupported window accepted")
	}
}

func TestOverviewMergedPercentilesAndRouteRanking(t *testing.T) {
	db := newHistoryDB(t)
	c := NewCollector(db)
	other := NewStore(db, "another-process")
	now := time.Now().UTC().Truncate(time.Minute).Add(15 * time.Second)
	first := now.Add(-4 * time.Minute)
	// 95 次 1ms、4 次 100ms、1 次 2s。P95/P99 在全量直方图上计算。
	for i := range 95 {
		r := requestSample(fmt.Sprint(i), first, 200, 1000)
		r.ResponseCache = CacheBypass
		if i < 2 {
			r.ResponseCache = CacheHit
		}
		if i == 2 {
			r.ResponseCache = CacheMiss
		}
		if i == 0 {
			r.SnapshotCache = CacheHit
		}
		if i > 0 && i < 4 {
			r.SnapshotCache = CacheMiss
		}
		if i%2 == 0 {
			other.AddRequest(r)
		} else {
			c.store.AddRequest(r)
		}
	}
	for i, code := range []int{503, 409, 200, 429} {
		r := requestSample(fmt.Sprintf("extra-%d", i), now.Add(-time.Minute), code, 100_000)
		r.Client = ClientUserscript
		switch i {
		case 1:
			r.Route = "/a"
			r.Method = "POST"
		case 2:
			r.Route = "/a"
		case 3:
			r.Route = "/z"
		}
		c.store.AddRequest(r)
	}
	r := requestSample("slow", now, 500, 2_000_000)
	r.Route = "/z"
	r.ErrorKind = ErrorTimeout
	c.store.AddRequest(r)
	admin := requestSample("admin", now, 500, 1)
	admin.Traffic = TrafficAdmin
	c.store.AddRequest(admin)
	flushStore(t, c.store, now)
	flushStore(t, other, now)
	o, err := c.Overview(t.Context(), now, 5*time.Minute, Inbound, TrafficViewer)
	if err != nil {
		t.Fatal(err)
	}
	s := o.Summary
	if s.Count != 100 || s.Failures != 2 || s.Status5xx != 2 || s.Status4xx != 2 || s.Status2xx != 96 || s.Slow != 1 {
		t.Fatalf("summary: %+v", s)
	}
	assertMonitorMetric(t, "failure rate", s.FailureRate, 0.02)
	assertMonitorMetric(t, "cache rate", s.CacheHitRate, 2.0/3)
	assertMonitorMetric(t, "snapshot rate", s.SnapshotHitRate, 0.25)
	assertMonitorMetric(t, "mean", s.MeanMS, 24.95)
	assertMonitorMetric(t, "P95", s.P95MS, 1)
	assertMonitorMetric(t, "P99", s.P99MS, 100)
	assertMonitorMetric(t, "max", s.MaxMS, 2000)
	if len(o.Routes) != 4 || o.Routes[0].Count != 96 || o.Routes[1].Operation != "/z" || o.Routes[1].Count != 2 ||
		o.Routes[2].Operation != "/a" || o.Routes[2].Method != "GET" || o.Routes[3].Method != "POST" {
		t.Fatalf("ranking: %+v", o.Routes)
	}
	assertMonitorMetric(t, "slow route failure rate", o.Routes[1].FailureRate, 0.5)
	assertMonitorMetric(t, "first minute P99", o.Trend[0].P99MS, 1)
	assertMonitorMetric(t, "last minute P95", o.Trend[4].P95MS, 2000)
}

func TestOverviewOutboundIsSeparateFromRequests(t *testing.T) {
	c := NewCollector(newHistoryDB(t))
	now := time.Now().UTC()
	c.store.AddRequest(requestSample("viewer", now, 500, 10))
	for i := range 2 {
		attempt := OutboundCall{
			CallID: fmt.Sprint(i), ParentRequestID: "viewer", OperationID: "operation", Attempt: i + 1,
			Traffic: TrafficViewer, Method: "GET", Provider: ProviderBilibili, Operation: "video_view",
			Result: Result{FinishedAt: now, DurationUS: 1000},
		}
		code := 200
		if i == 0 {
			attempt.ErrorKind = ErrorTransport
		} else {
			attempt.StatusCode = &code
		}
		c.store.AddCall(attempt)
		c.calls.append(&attempt, attempt.Traffic, now)
	}
	flushStore(t, c.store, now)
	o, err := c.Overview(t.Context(), now, time.Hour, Outbound, TrafficViewer)
	if err != nil {
		t.Fatal(err)
	}
	if o.CurrentQPS != 0.2 || o.Summary.Count != 2 || o.Summary.NoResponse != 1 || o.Summary.Retries != 1 ||
		o.Summary.CacheHitRate != nil || len(o.Routes) != 1 || o.Routes[0].Provider != ProviderBilibili {
		t.Fatalf("calls: %+v", o.Summary)
	}
	assertMonitorMetric(t, "attempt failure rate", o.Summary.FailureRate, 0.5)
}

func TestOverviewWithoutStoreIsUnavailable(t *testing.T) {
	c := NewCollector(nil)
	if _, err := c.Overview(t.Context(), time.Now(), time.Hour, Inbound, TrafficViewer); err == nil {
		t.Fatal("history unavailable was reported as empty")
	}
	if _, err := c.Exceptions(t.Context(), time.Now(), "", "", "", 10); err == nil {
		t.Fatal("exceptions unavailable were reported as empty")
	}
}
