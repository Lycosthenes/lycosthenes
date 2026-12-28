package observability

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"
)

func TestExceptionPageCursor(t *testing.T) {
	db := newHistoryDB(t)
	c := NewCollector(db)
	since := time.Now().Add(-time.Hour)
	add := func(id string, delta time.Duration, expires time.Time) {
		t.Helper()
		event := HTTPException{EventID: id, FinishedMS: since.Add(delta).UnixMilli(), ExpiresMS: expires.UnixMilli()}
		if err := db.Create(&event).Error; err != nil {
			t.Fatal(err)
		}
	}
	expires := time.Now().Add(time.Hour)
	add("old", -time.Millisecond, expires)
	add("expired", time.Minute, time.Now().Add(-time.Minute))
	add("z", 0, expires)
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		add(id, time.Minute, expires)
	}
	filter := ExceptionFilter{Limit: 2}
	checkPage := func(more bool, want ...string) {
		t.Helper()
		page, err := c.ExceptionPage(t.Context(), since, filter)
		if err != nil || page.Items == nil || page.HasMore != more || len(page.Items) != len(want) {
			t.Fatalf("page %+v, err %v", page, err)
		}
		for i, id := range want {
			if page.Items[i].EventID != id {
				t.Fatalf("page %+v, want %v", page, want)
			}
			filter.BeforeMS, filter.BeforeID = page.Items[i].FinishedMS, id
		}
	}
	checkPage(true, "e", "d")
	// 读下一页前新记录入库，且上一页的游标行被清理，仍能从同一毫秒的位置继续。
	add("f", time.Minute, expires)
	add("new", 2*time.Minute, expires)
	if err := db.Where("event_id = ?", "d").Delete(&HTTPException{}).Error; err != nil {
		t.Fatal(err)
	}
	checkPage(true, "c", "b")
	checkPage(false, "a", "z")
	checkPage(false)
}

func TestExceptionPageFilters(t *testing.T) {
	db := newHistoryDB(t)
	c := NewCollector(db)
	since := time.Now().Add(-time.Hour)
	success, fail, bad := 200, 503, 401
	rows := []HTTPException{
		{EventID: "in", Stream: Inbound, Traffic: TrafficViewer, Method: "GET", Operation: "/sessions/:id",
			StatusCode: &success, SessionID: idOrNil(321), GameID: idOrNil(456), Slow: true, BVID: "BVQwErTyUiOp"},
		{EventID: "call-id", Stream: Outbound, Traffic: TrafficViewer, Method: "GET", Operation: "video_view", Provider: ProviderBilibili,
			AIJobID: idOrNil(789), SyncRunID: idOrNil(654), RequestID: "Parent", OperationID: "Task", StatusCode: &fail, Slow: true},
		{EventID: "literal", Stream: Inbound, Traffic: TrafficAdmin, Method: "POST", Operation: "/test!%", StatusCode: &bad},
		{EventID: "slow", Stream: Outbound, Traffic: TrafficBackground, Method: "POST", Operation: "videoXview", Provider: ProviderAI,
			ErrorKind: ErrorTimeout, Slow: true},
		{EventID: "biz", Stream: Outbound, Traffic: TrafficBackground, Method: "GET", Operation: "video_view", Provider: ProviderBilibili,
			ErrorKind: ErrorProvider, StatusCode: &success},
	}
	for i := range rows {
		rows[i].FinishedMS = since.UnixMilli() + int64(i)
		rows[i].ExpiresMS = time.Now().Add(time.Hour).UnixMilli()
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	check := func(f ExceptionFilter, want ...string) {
		t.Helper()
		page, err := c.ExceptionPage(t.Context(), since, f)
		if err != nil || page.HasMore || page.Items == nil {
			t.Fatalf("filter %+v: %+v, %v", f, page, err)
		}
		var ids []string
		for _, item := range page.Items {
			ids = append(ids, item.EventID)
		}
		if !slices.Equal(ids, want) {
			t.Fatalf("filter %+v: got %v, want %v", f, ids, want)
		}
	}
	check(ExceptionFilter{Kind: "error"}, "biz", "slow", "literal", "call-id")
	check(ExceptionFilter{Kind: "slow"}, "slow", "call-id", "in")
	check(ExceptionFilter{Kind: "error", Status: 2}, "biz")
	check(ExceptionFilter{Status: 4}, "literal")
	check(ExceptionFilter{Status: 503}, "call-id")
	check(ExceptionFilter{Status: 500})
	check(ExceptionFilter{Method: "POST"}, "slow", "literal")
	check(ExceptionFilter{Operation: "video_view"}, "biz", "call-id")
	check(ExceptionFilter{Stream: Outbound, Traffic: TrafficViewer, Method: "GET", Provider: "bilibili", Operation: "video_view", Status: 5, Query: "PARENT"}, "call-id")
	check(ExceptionFilter{Provider: "bili"})
	check(ExceptionFilter{Operation: "video"})
	check(ExceptionFilter{Query: "BILI"}, "biz", "call-id")
	check(ExceptionFilter{Query: "VIDEO_VIEW"}, "biz", "call-id")
	check(ExceptionFilter{Query: "_"}, "biz", "call-id")
	check(ExceptionFilter{Query: "%"}, "literal")
	check(ExceptionFilter{Query: "!%"}, "literal")
	check(ExceptionFilter{Query: "TIMEout"}, "slow")
	check(ExceptionFilter{Query: "SESSIONS"}, "in")
	check(ExceptionFilter{Query: "test", Traffic: TrafficViewer})
	for _, q := range []string{"bVqw", "321", "456"} {
		check(ExceptionFilter{Query: q}, "in")
	}
	for _, q := range []string{"CALL-ID", "PAReNt", "tAsk", "789", "654"} {
		check(ExceptionFilter{Query: q}, "call-id")
	}
	for _, q := range []string{"32", "45", "78", "65", "0", "viewer", "GET", "429496729612345678901"} {
		check(ExceptionFilter{Query: q})
	}
}

func TestExceptionPageLimitsAndErrors(t *testing.T) {
	db := newHistoryDB(t)
	c := NewCollector(db)
	since := time.Now().Add(-time.Hour)
	rows := make([]HTTPException, 201)
	for i := range rows {
		rows[i] = HTTPException{EventID: fmt.Sprint(i), FinishedMS: since.UnixMilli(), ExpiresMS: since.Add(2 * time.Hour).UnixMilli()}
	}
	if err := db.CreateInBatches(&rows, 20).Error; err != nil {
		t.Fatal(err)
	}
	for limit, want := range map[int]int{0: 100, 1: 1, 201: 200} {
		page, err := c.ExceptionPage(t.Context(), since, ExceptionFilter{Limit: limit})
		if err != nil || len(page.Items) != want || !page.HasMore {
			t.Fatalf("limit %d: got %d, more %v, err %v", limit, len(page.Items), page.HasMore, err)
		}
	}
	all, err := c.Exceptions(t.Context(), since, "", "", "", 500)
	if err != nil || len(all) != len(rows) {
		t.Fatalf("legacy limit: got %d, err %v", len(all), err)
	}
	for _, f := range []ExceptionFilter{{Kind: "write"}, {Status: 6}, {Status: 600}, {BeforeMS: 1}, {BeforeID: "cursor"}, {BeforeMS: -1, BeforeID: "cursor"}} {
		if _, err := c.ExceptionPage(t.Context(), since, f); err == nil {
			t.Fatalf("accepted invalid filter %+v", f)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.ExceptionPage(ctx, since, ExceptionFilter{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("ignored cancellation: %v", err)
	}
}
