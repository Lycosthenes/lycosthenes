package observability

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"
)

func traceCall(id, parent, op string, at time.Time) OutboundCall {
	code := 502
	return OutboundCall{
		CallID: id, ParentRequestID: parent, OperationID: op, Attempt: 1, StartedAt: at.Add(-time.Millisecond),
		Traffic: TrafficViewer, Method: "GET", Provider: ProviderBilibili, Operation: "video_view",
		Result: Result{FinishedAt: at, StatusCode: &code, DurationUS: 1000, ErrorKind: ErrorProvider},
	}
}

func readTrace(t *testing.T, c *Collector, now time.Time, parent, op string) TraceSnapshot {
	t.Helper()
	trace, err := c.Trace(t.Context(), now, parent, op)
	if err != nil {
		t.Fatal(err)
	}
	if trace.AsOf != now.UTC() || trace.Calls == nil || trace.Archive == nil {
		t.Fatalf("invalid trace shape: %+v", trace)
	}
	raw, err := json.Marshal(trace)
	if err != nil || strings.Contains(string(raw), "client_tag") || strings.Contains(string(raw), "must-stay-in-memory") {
		t.Fatalf("unsafe trace: %s %v", raw, err)
	}
	return trace
}

func TestTraceLiveAndArchived(t *testing.T) {
	db := newHistoryDB(t)
	c := NewCollector(db)
	now := time.Now()
	parent := requestSample("r", now, 500, 3000)
	c.Begin(parent.InFlight)
	c.RecordCall(traceCall("c2", "r", "op", now))
	c.RecordCall(traceCall("other", "r2", "op2", now))
	tr := readTrace(t, c, now, "r", "")
	if tr.Active == nil || tr.Active.RequestID != "r" || tr.Request != nil || len(tr.Calls) != 1 || tr.Calls[0].CallID != "c2" {
		t.Fatal(tr)
	}
	if rows, _ := c.Active("", 1); rows[0].ClientTag != parent.ClientTag {
		t.Fatal("redaction changed the active request")
	}

	c.Finish(parent)
	c.store.AddRequest(parent)
	c.store.AddCall(traceCall("c1", "r", "op", now.Add(-time.Second)))
	c.store.AddCall(traceCall("c2", "r", "op", now))
	c.store.AddCall(traceCall("other", "r2", "op2", now))
	flushStore(t, c.store, now)
	// 已到期但尚未物理清理的行不应展示。
	expired := HTTPException{EventID: "old", RequestID: "r", OperationID: "op", Stream: Outbound, ExpiresMS: now.UnixMilli()}
	if err := db.Create(&expired).Error; err != nil {
		t.Fatal(err)
	}
	tr = readTrace(t, c, now, "r", "")
	if tr.Active != nil || tr.Request == nil || tr.Request.RequestID != "r" || tr.Request.Target.Page != 2 ||
		len(tr.Calls) != 1 || tr.Calls[0].CallID != "c2" || len(tr.Archive) != 1 || tr.Archive[0].EventID != "c1" || tr.Truncated {
		t.Fatal(tr)
	}
	if c.Requests(nil, 1, nil).Items[0].ClientTag != parent.ClientTag {
		t.Fatal("redaction changed the stored request")
	}

	// 重启后只能看到归档，按操作查找不应返回父请求。
	restarted := NewCollector(db)
	tr = readTrace(t, restarted, now, "r", "")
	if tr.Request != nil || tr.Active != nil || len(tr.Calls) != 0 || len(tr.Archive) != 3 ||
		tr.Archive[0].EventID != "r" || tr.Archive[1].EventID != "c2" || tr.Archive[2].EventID != "c1" {
		t.Fatal(tr)
	}
	tr = readTrace(t, restarted, now, "", "op")
	if len(tr.Archive) != 2 || tr.Archive[0].Stream != Outbound || tr.Archive[1].Stream != Outbound {
		t.Fatal(tr)
	}
}

func TestTraceBackgroundOperationAndMiss(t *testing.T) {
	c := NewCollector(newHistoryDB(t))
	now := time.Now()
	call := traceCall("a", "", "task-op", now.Add(-time.Second))
	call.SyncRunID = 73
	c.store.AddCall(call)
	flushStore(t, c.store, now)
	call.CallID, call.Attempt = "b", 2
	c.RecordCall(call)
	c.RecordCall(traceCall("c", "", "task-op-2", now))
	tr := readTrace(t, c, now, "", "task-op")
	if tr.Active != nil || tr.Request != nil || len(tr.Calls) != 1 || tr.Calls[0].Attempt != 2 ||
		len(tr.Archive) != 1 || tr.Archive[0].SyncRunID == nil || *tr.Archive[0].SyncRunID != 73 {
		t.Fatal(tr)
	}
	for _, ids := range [][2]string{{"task-op", ""}, {"", "task"}, {"", "%"}} {
		tr = readTrace(t, c, now, ids[0], ids[1])
		if tr.Request != nil || tr.Active != nil || len(tr.Calls)+len(tr.Archive) != 0 || tr.Truncated {
			t.Fatal(tr)
		}
	}
}

func TestTraceLimitCountsDistinctCallsAndKeepsParent(t *testing.T) {
	db := newHistoryDB(t)
	c := NewCollector(db)
	now := time.Now()
	c.store.AddRequest(requestSample("r", now.Add(-time.Hour), 500, 1))
	for i := range traceCallLimit {
		call := traceCall(fmt.Sprint(i), "r", "op", now)
		c.RecordCall(call)
		c.store.AddCall(call)
	}
	flushStore(t, c.store, now)
	check := func(reader *Collector, live int, truncated bool) {
		t.Helper()
		tr := readTrace(t, reader, now, "r", "")
		if len(tr.Calls) != live || len(tr.Archive) != traceCallLimit-live+1 ||
			tr.Archive[0].EventID != "r" || tr.Truncated != truncated {
			t.Fatalf("live=%d archive=%d truncated=%t", len(tr.Calls), len(tr.Archive), tr.Truncated)
		}
	}
	check(c, 200, false)
	check(NewCollector(db), 0, false)
	c.store.AddCall(traceCall("archive-only", "r", "op", now.Add(-time.Minute)))
	flushStore(t, c.store, now)
	check(c, 200, true)
	check(NewCollector(db), 0, true)
	c.RecordCall(traceCall("live-only", "r", "op", now))
	check(c, 200, true)
	// 仅实时记录，环形缓冲已有覆盖且含重复记录。
	live := NewCollector(newHistoryDB(t))
	for i := range callCapacity + traceCallLimit + 1 {
		live.RecordCall(traceCall(fmt.Sprint(i), "r", "op", now))
	}
	live.RecordCall(traceCall(fmt.Sprint(callCapacity+traceCallLimit), "r", "op", now))
	tr := readTrace(t, live, now, "", "op")
	if !tr.Truncated || len(tr.Calls) != traceCallLimit || tr.Calls[0].CallID != fmt.Sprint(callCapacity+1) {
		t.Fatal("incorrect live ring boundary")
	}
}

func TestTraceConcurrentCapture(t *testing.T) {
	c := NewCollector(newHistoryDB(t))
	now := time.Now()
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range 100 {
			r := requestSample(fmt.Sprint(i), now, 200, 20)
			c.Begin(r.InFlight)
			c.RecordCall(traceCall("call-"+r.RequestID, r.RequestID, "op-"+r.RequestID, now))
			c.Finish(r)
		}
	})
	defer wg.Wait()
	for i := range 100 {
		tr := readTrace(t, c, now, fmt.Sprint(i), "")
		if tr.Request != nil && tr.Active != nil || len(tr.Calls) > 1 {
			t.Fatal(tr)
		}
	}
}

func TestTraceReleasesCollectorLocksBeforeSQL(t *testing.T) {
	db := newHistoryDB(t)
	c := NewCollector(db)
	queried := false
	err := db.Callback().Query().Before("gorm:query").Register("test:trace", func(tx *gorm.DB) {
		queried = true
		if _, ok := tx.Statement.Clauses["LIMIT"]; !ok {
			t.Error("unbounded trace query")
		}
		for _, lock := range []interface {
			TryLock() bool
			Unlock()
		}{&c.activeMu, &c.requests.mu, &c.calls.mu} {
			if !lock.TryLock() {
				t.Error("collector lock held during query")
				continue
			}
			lock.Unlock()
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	readTrace(t, c, time.Now(), "r", "")
	if !queried {
		t.Fatal("missing archive query")
	}
}

func TestTraceErrors(t *testing.T) {
	c := NewCollector(newHistoryDB(t))
	now := time.Now()
	for _, ids := range [][2]string{{"", ""}, {"request", "operation"}} {
		if _, err := c.Trace(t.Context(), now, ids[0], ids[1]); err == nil {
			t.Fatal("ambiguous query accepted")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.Trace(ctx, now, "", "op"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := NewCollector(nil).Trace(t.Context(), now, "r", ""); err == nil {
		t.Fatal("missing database silently ignored")
	}
}
