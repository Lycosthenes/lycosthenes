package observability

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func newHistoryDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.AutoMigrate(&HTTPBucket{}, &HTTPException{}, &VisitEvent{}, &VisitDaily{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func requestSample(id string, at time.Time, code int, duration int64) RequestRecord {
	return RequestRecord{
		InFlight: InFlight{RequestID: id, Traffic: TrafficViewer, Method: "GET", Route: "/api/v1/sessions/:id", Listener: ListenerPublic, Client: ClientWeb, ClientTag: "must-stay-in-memory"},
		Result:   Result{StatusCode: &code, DurationUS: duration, FinishedAt: at},
		Target:   &RequestTarget{SessionID: 42, BVID: "BV1234567890", Page: 2},
		Database: &QueryCost{Count: 2, TotalUS: 225},
	}
}

func flushStore(t *testing.T, s *Store, at time.Time) {
	t.Helper()
	if err := s.Flush(t.Context(), at); err != nil {
		t.Fatal(err)
	}
}

func TestStoreCombinesBootsAndSeparatesWindows(t *testing.T) {
	db := newHistoryDB(t)
	a, b := NewStore(db, "a"), NewStore(db, "b")
	start := time.Now().UTC().Truncate(time.Hour).Add(-time.Hour)
	r := requestSample("r1", start.Add(time.Minute-time.Microsecond), 200, 700)
	r.ResponseBytes = new(int64)
	r.ResponseCache, r.SnapshotCache = CacheMiss, CacheHit
	a.AddRequest(r)
	flushStore(t, a, start.Add(time.Minute))
	// 当前进程重复提交累计快照，另一个进程对同一维度另有快照。
	r = requestSample("r2", start.Add(time.Second), 409, 1000)
	r.ErrorKind = ErrorConflict
	r.SnapshotCache = CacheMiss
	a.AddRequest(r)
	a.AddRequest(requestSample("boundary", start.Add(time.Minute), 204, 80))
	admin := requestSample("admin", start.Add(2*time.Second), 404, 90)
	admin.Traffic = TrafficAdmin
	a.AddRequest(admin)
	flushStore(t, a, start.Add(time.Minute))
	flushStore(t, a, start.Add(time.Minute))
	r = requestSample("r3", start.Add(3*time.Second), 503, slowUS)
	r.ErrorKind = ErrorTransport
	r.ResponseCache = CacheHit
	size := int64(1024)
	r.ResponseBytes = &size
	b.AddRequest(r)
	flushStore(t, b, start.Add(time.Minute))
	for _, tc := range []struct {
		period       int64
		count, total int64
	}{{60, 3, 1_001_700}, {3600, 4, 1_001_780}} {
		items, err := a.Buckets(t.Context(), start.Unix(), start.Unix()+tc.period, tc.period, Inbound, TrafficViewer)
		if err != nil || len(items) != 1 {
			t.Fatalf("buckets %+v: %v", items, err)
		}
		got := items[0]
		if got.BootID != "" || got.Revision != 0 || got.Count != tc.count || got.TotalUS != tc.total || got.MaxUS != slowUS ||
			got.Failures != 1 || got.Conflicts != 1 || got.Slow != 1 || got.Status4xx != 1 || got.Status5xx != 1 ||
			got.Status2xx != tc.count-2 || got.CacheHits != 1 || got.CacheMisses != 1 || got.SnapshotHits != 1 || got.SnapshotMisses != 1 ||
			got.MeasuredSizes != 2 || got.ResponseBytes != 1024 {
			t.Fatalf("merged stats %+v", got)
		}
		var observations int64
		for _, count := range got.Latency {
			observations += count
		}
		if observations != tc.count {
			t.Fatalf("histogram lost samples: %+v", got.Latency)
		}
	}
	all, err := b.Buckets(t.Context(), start.Unix(), start.Unix()+120, 60, Inbound, "")
	if err != nil || len(all) != 3 || all[2].StartUnix != start.Unix()+60 {
		t.Fatalf("boundary: %+v %v", all, err)
	}
	if _, err := a.Buckets(t.Context(), start.Unix(), start.Unix()+120, 5, Inbound, ""); err == nil {
		t.Fatal("invalid period accepted")
	}
}

func TestStoreExceptionsAndCallAttempts(t *testing.T) {
	s := NewStore(newHistoryDB(t), "a")
	start := time.Now().UTC().Truncate(time.Minute).Add(-time.Minute)
	r := requestSample("viewer", start, 200, slowUS)
	r.SerializeUS = new(int64)
	s.AddRequest(r)
	*r.StatusCode = 599
	r.Database.Count = 20
	s.AddRequest(requestSample("fast", start.Add(time.Second), 200, slowUS-1))
	status := 200
	call := OutboundCall{
		CallID: "c1", OperationID: "op", ParentRequestID: "viewer", Attempt: 1, SyncRunID: 2, AIJobID: 3,
		Traffic: TrafficViewer, Method: "GET", Operation: "video_view", Provider: ProviderBilibili,
		Result: Result{StatusCode: &status, ErrorKind: ErrorProvider, DurationUS: 100, FinishedAt: start.Add(2 * time.Second)},
	}
	s.AddCall(call)
	call.CallID, call.Attempt = "c2", 2
	call.Result = Result{ErrorKind: ErrorTimeout, DurationUS: 2 * slowUS, FinishedAt: start.Add(3 * time.Second)}
	s.AddCall(call)
	call.CallID, call.Attempt = "c3", 3
	call.Result = Result{ErrorKind: ErrorCanceled, DurationUS: 100, FinishedAt: start.Add(4 * time.Second)}
	s.AddCall(call)
	flushStore(t, s, time.Now())
	metrics, err := s.Buckets(t.Context(), start.Unix(), start.Unix()+60, 60, Outbound, TrafficViewer)
	if err != nil || len(metrics) != 1 || metrics[0].Count != 3 || metrics[0].Status2xx != 1 || metrics[0].NoResponse != 2 ||
		metrics[0].Failures != 2 || metrics[0].Retries != 2 || metrics[0].Canceled != 1 || metrics[0].MeasuredSizes != 0 {
		t.Fatalf("outbound: %+v %v", metrics, err)
	}
	errs, err := s.Exceptions(t.Context(), 0, Outbound, TrafficViewer, "error", 10)
	if err != nil || len(errs) != 3 || errs[0].EventID != "c3" || errs[1].StatusCode != nil || errs[2].ErrorKind != ErrorProvider ||
		errs[1].ExpiresMS-errs[1].FinishedMS != errorRetention.Milliseconds() ||
		errs[1].RequestID != "viewer" || errs[1].OperationID != "op" || errs[1].Attempt != 2 ||
		errs[1].AIJobID == nil || *errs[1].AIJobID != 3 || errs[1].SyncRunID == nil || *errs[1].SyncRunID != 2 {
		t.Fatalf("errors: %+v %v", errs, err)
	}
	slow, err := s.Exceptions(t.Context(), 0, "", "", "slow", 10)
	if err != nil || len(slow) != 2 || slow[0].EventID != "c2" || slow[1].EventID != "viewer" || slow[1].ExpiresMS-slow[1].FinishedMS != slowRetention.Milliseconds() {
		t.Fatalf("slow: %+v %v", slow, err)
	}
	body, err := json.Marshal(slow[1])
	if err != nil || strings.Contains(string(body), "must-stay-in-memory") || !strings.Contains(string(body), `"query_count":2`) ||
		!strings.Contains(string(body), `"session_id":42`) || !strings.Contains(string(body), `"status_code":200`) || !strings.Contains(string(body), `"serialize_us":0`) {
		t.Fatalf("projection changed: %s %v", body, err)
	}
	limited, err := s.Exceptions(t.Context(), start.Add(3*time.Second).UnixMilli(), "", "", "", 1)
	if err != nil || len(limited) != 1 || limited[0].EventID != "c3" {
		t.Fatal(limited, err)
	}
}

func TestStoreRetriesAndLateArrival(t *testing.T) {
	db := newHistoryDB(t)
	s := NewStore(db, "a")
	end := time.Now().UTC().Truncate(time.Hour)
	base := end.Add(-time.Hour)
	s.AddRequest(requestSample("a", base, 200, 1))
	flushStore(t, s, end.Add(time.Minute))
	if len(s.buckets) != 0 {
		t.Fatal("old snapshots not retired")
	}
	s.AddRequest(requestSample("b", base, 429, 2))
	if err := db.Exec("CREATE TRIGGER fault BEFORE INSERT ON http_exceptions BEGIN SELECT RAISE(ABORT,'rejected'); END").Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.Flush(t.Context(), end.Add(2*time.Minute)); err == nil {
			t.Fatal("rejection ignored")
		}
	}
	old, err := s.Buckets(t.Context(), base.Unix(), end.Unix(), 60, Inbound, "")
	if err != nil || len(old) != 1 || old[0].Count != 1 {
		t.Fatal("partial write", old, err)
	}
	s.AddRequest(requestSample("c", base, 409, 3))
	if err := db.Exec("DROP TRIGGER fault").Error; err != nil {
		t.Fatal(err)
	}
	flushStore(t, s, end.Add(3*time.Minute))
	for _, period := range []int64{60, 3600} {
		rows, err := s.Buckets(t.Context(), base.Unix(), end.Unix(), period, Inbound, "")
		if err != nil || len(rows) != 1 || rows[0].Count != 3 || rows[0].RateLimited != 1 || rows[0].Conflicts != 1 || rows[0].TotalUS != 6 {
			t.Fatalf("replayed: %+v %v", rows, err)
		}
	}
	exceptions, err := s.Exceptions(t.Context(), 0, "", "", "", 10)
	if err != nil || len(exceptions) != 2 {
		t.Fatal(exceptions, err)
	}
}

func TestStoreLimitsAndRetention(t *testing.T) {
	db := newHistoryDB(t)
	s := NewStore(db, "a")
	start := time.Now().UTC().Truncate(time.Hour)
	for i := range 2 * maxClientErrorsPerMinute {
		s.AddRequest(requestSample(fmt.Sprint(i), start, 404, 100))
		if i == maxClientErrorsPerMinute-1 {
			flushStore(t, s, start)
		}
	}
	s.AddRequest(requestSample("server", start, 500, 1))
	s.AddRequest(requestSample("slow", start, 200, slowUS))
	s.AddRequest(requestSample("next", start.Add(time.Minute), 429, 1))
	flushStore(t, s, start.Add(time.Minute))
	if s.Dropped() != maxClientErrorsPerMinute {
		t.Fatal(s.Dropped())
	}
	items, err := s.Buckets(t.Context(), start.Unix(), start.Unix()+3600, 3600, Inbound, TrafficViewer)
	if err != nil || len(items) != 1 || items[0].Count != 2*maxClientErrorsPerMinute+3 || items[0].Failures != 1 {
		t.Fatal(items, err)
	}
	check := func(table any, want int64) {
		t.Helper()
		var n int64
		if err := db.Model(table).Count(&n).Error; err != nil || n != want {
			t.Fatalf("%T count %d, expected %d: %v", table, n, want, err)
		}
	}
	check(&HTTPException{}, maxClientErrorsPerMinute+3)
	if err := AddVisit(t.Context(), db, VisitEvent{
		EventID: "visit", OccurredMS: start.UnixMilli(), Client: ClientWeb, EventKind: "game_open", GameID: 7,
	}); err != nil {
		t.Fatal(err)
	}
	check(&VisitEvent{}, 1)
	flushStore(t, s, start.Add(minuteRetention+time.Minute))
	check(&VisitEvent{}, 0)
	check(&HTTPBucket{}, 2)
	check(&HTTPException{}, maxClientErrorsPerMinute+2)
	flushStore(t, s, start.Add(errorRetention+time.Minute))
	check(&HTTPBucket{}, 1)
	check(&HTTPException{}, 0)
	flushStore(t, s, start.Add(hourRetention+time.Hour))
	check(&HTTPBucket{}, 0)
}

func TestStoreBoundedWhenUnavailable(t *testing.T) {
	s := NewStore(nil, "test")
	now := time.Now()
	for i := range maxPendingExceptions + 1 {
		s.AddRequest(requestSample(fmt.Sprint(i), now, 500, 1))
	}
	if len(s.exceptions) != maxPendingExceptions || s.Dropped() != 1 {
		t.Fatal(len(s.exceptions), s.Dropped())
	}
	for i := range maxPendingBuckets / 2 {
		r := requestSample("id", now, 200, 1)
		r.Route = fmt.Sprintf("/test-%d", i)
		s.AddRequest(r)
	}
	if len(s.buckets) != maxPendingBuckets || s.Dropped() != 2 {
		t.Fatal(len(s.buckets), s.Dropped())
	}
}
