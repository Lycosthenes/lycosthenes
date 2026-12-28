package observability

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestRingCursorBoundaries(t *testing.T) {
	now := time.Now()
	r := ring[RequestRecord]{items: make([]*RequestRecord, 3)}
	add := func(id string) {
		row := requestSample(id, now, 200, 20)
		r.append(&row, TrafficViewer, now)
	}
	add("a")
	add("b")
	add("c")
	add("d")
	first := r.read("boot", Inbound, nil, 2, nil)
	if len(first.Items) != 2 || first.Items[0].RequestID != "c" || first.Items[1].RequestID != "d" || first.NextCursor.Sequence != 4 || first.HasMore || first.Reset || first.Overwritten != 0 {
		t.Fatal(first)
	}
	add("e")
	missing := r.read("boot", Inbound, &first.NextCursor, 2, func(*RequestRecord) bool { return false })
	if missing.Items == nil || len(missing.Items) != 0 || missing.NextCursor.Sequence != 5 || missing.HasMore {
		t.Fatal(missing)
	}
	more := r.read("boot", Inbound, &Cursor{BootID: "boot", Stream: Inbound}, 1, func(r *RequestRecord) bool { return r.RequestID != "c" })
	if more.Overwritten != 2 || len(more.Items) != 1 || more.Items[0].RequestID != "d" || !more.HasMore || more.NextCursor.Sequence != 4 {
		t.Fatal(more)
	}
	last := r.read("boot", Inbound, &more.NextCursor, 1, nil)
	if last.Overwritten != 0 || len(last.Items) != 1 || last.Items[0].RequestID != "e" || last.HasMore {
		t.Fatal(last)
	}
	for _, old := range []Cursor{{"old", Inbound, 3}, {"boot", Outbound, 2}, {"boot", Inbound, 6}} {
		page := r.read("boot", Inbound, &old, 1, nil)
		if !page.Reset || page.Overwritten != 0 || len(page.Items) != 1 || page.Items[0].RequestID != "e" {
			t.Fatal(page)
		}
	}
	if r.qps("", now) != 0.5 || r.qps(TrafficViewer, now) != 0.5 || r.qps(TrafficAdmin, now) != 0 || r.qps("", now.Add(10*time.Second)) != 0 {
		t.Fatal("unexpected QPS")
	}
}

func TestCollectorConcurrencyAndTags(t *testing.T) {
	c := NewCollector(nil)
	now := time.Now().UTC()
	tag := c.ClientTag("private-sample", now)
	if len(tag) != 16 || tag != c.ClientTag("private-sample", now) || tag == c.ClientTag("private-sample", now.Add(24*time.Hour)) ||
		tag == NewCollector(nil).ClientTag("private-sample", now) || c.ClientTag("tiny", now) != "" {
		t.Fatal("client tag rotation")
	}
	var group sync.WaitGroup
	for i := range 8 {
		group.Go(func() {
			for j := range 100 {
				r := requestSample(fmt.Sprintf("%d-%d", i, j), now, 200, 20)
				c.Begin(r.InFlight)
				c.Active("", 4)
				c.Finish(r)
				c.Requests(nil, 10, nil)
			}
		})
	}
	group.Wait()
	if items, n := c.Active("", 10); len(items) != 0 || n != 0 {
		t.Fatal(items, n)
	}
	if p := c.Requests(nil, 2, nil); p.NextCursor.Sequence != 800 || p.DroppedTotal != 0 {
		t.Fatal(p)
	}
}

func TestCollectorDrainAndOverload(t *testing.T) {
	db := newHistoryDB(t)
	c := NewCollector(db)
	c.Start()
	c.Start()
	now := time.Now()
	for i := range 15 {
		r := requestSample(fmt.Sprint(i), now, 503, 125)
		c.Begin(r.InFlight)
		c.Finish(r)
	}
	if err := c.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	got, err := NewCollector(db).Exceptions(t.Context(), now.Add(-time.Second), Inbound, "", "", 20)
	if err != nil || len(got) != 15 {
		t.Fatal(len(got), err)
	}

	// 固定填满归档队列，验证业务侧不会等待写协程，环形缓冲仍可读。
	full := NewCollector(db)
	full.running = true
	for i := range cap(full.queue) + 1 {
		r := requestSample(fmt.Sprint(i), now, 200, 1)
		full.Begin(r.InFlight)
		full.Finish(r)
	}
	if p := full.Requests(nil, 1, nil); p.DroppedTotal != 1 || p.NextCursor.Sequence != uint64(cap(full.queue)+1) {
		t.Fatal(p)
	}
}
