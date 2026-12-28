package observability

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"biliup-clip/backend/internal/model"
	"gorm.io/gorm"
)

func newVisitsDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := newHistoryDB(t)
	if err := db.AutoMigrate(&VisitEvent{}, &model.Game{}, &model.StreamSession{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestVisitOverviewWindows(t *testing.T) {
	now := time.Date(2026, 12, 29, 5, 46, 12, 130_000_000, time.FixedZone("UTC+0545", 5*3600+45*60))
	for _, tc := range []struct {
		window, period time.Duration
		n              int
	}{
		{5 * time.Minute, time.Minute, 5},
		{time.Hour, time.Minute, 60},
		{24 * time.Hour, time.Hour, 24},
		{7 * 24 * time.Hour, time.Hour, 168},
	} {
		t.Run(tc.window.String(), func(t *testing.T) {
			db := newVisitsDB(t)
			load := func() VisitOverview {
				t.Helper()
				o, err := ReadVisits(t.Context(), db, now, tc.window)
				if err != nil {
					t.Fatal(err)
				}
				return o
			}
			o := load()
			if o.AsOf != now.UTC() || o.PeriodSec != int64(tc.period/time.Second) || len(o.Trend) != tc.n ||
				o.Games == nil || o.Sessions == nil || o.Summary != (VisitCounts{}) {
				t.Fatalf("empty overview: %+v", o)
			}
			start := now.UTC().Truncate(tc.period).Add(tc.period - tc.window)
			for i, at := range []time.Time{start.Add(-time.Millisecond), start, now, now.Add(time.Millisecond)} {
				e := VisitEvent{EventID: fmt.Sprint(i), EventKind: "game_open", GameID: uint(i + 1), Client: ClientWeb, OccurredMS: at.UnixMilli()}
				if err := AddVisit(t.Context(), db, e); err != nil {
					t.Fatal(err)
				}
			}
			o = load()
			if o.Summary != (VisitCounts{GameOpens: 2}) || !slices.Equal(o.Games, []VisitGame{{GameID: 2, Count: 1}, {GameID: 3, Count: 1}}) {
				t.Fatalf("window includes incorrect events: %+v %+v", o.Summary, o.Games)
			}
			for i, p := range o.Trend {
				want := VisitCounts{}
				if i == 0 || i == tc.n-1 {
					want.GameOpens = 1
				}
				if p.StartUnix != start.Add(time.Duration(i)*tc.period).Unix() || p.VisitCounts != want {
					t.Fatalf("bucket %d: %+v", i, p)
				}
			}
		})
	}
}

func TestVisitOverviewDedupAndRankings(t *testing.T) {
	db := newVisitsDB(t)
	now := time.Now().UTC()
	if err := db.Create(&model.StreamSession{ID: 12, Title: "回放", StreamDate: "2026-12-28"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Game{ID: 12, Type: model.GameTypeSteam, Name: "游戏"}).Error; err != nil {
		t.Fatal(err)
	}
	add := func(id, kind string, game, session uint, variant string) {
		t.Helper()
		e := VisitEvent{EventID: id, OccurredMS: now.UnixMilli(), EventKind: kind, Client: ClientWeb, SessionID: session, GameID: game, Variant: variant}
		if err := AddVisit(t.Context(), db, e); err != nil {
			t.Fatal(err)
		}
	}
	for i := uint(12); i > 0; i-- {
		add(fmt.Sprintf("game-%d", i), "game_open", i, 0, "")
		add(fmt.Sprintf("session-%d", i), "replay_open", 0, i, "official")
	}
	add("event-for-dedup", "version_select", 0, 12, "clean")
	add("event-for-dedup", "replay_open", 0, 6, "official")
	add("next", "version_select", 0, 12, "danmaku")
	add("other", "replay_open", 0, 12, "clean")
	add("another", "game_open", 12, 0, "")
	o, err := ReadVisits(t.Context(), db, now, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	want := VisitCounts{GameOpens: 13, ReplayOpens: 15, VersionSelects: 2, Official: 12, Clean: 2, Danmaku: 1}
	if o.Summary != want || o.Trend[len(o.Trend)-1].VisitCounts != want {
		t.Fatalf("wrong counts: %+v", o.Summary)
	}
	if len(o.Games) != 10 || o.Games[0] != (VisitGame{GameID: 12, Name: "游戏", Count: 2}) {
		t.Fatalf("game ranking: %+v", o.Games)
	}
	if len(o.Sessions) != 10 || o.Sessions[0] != (VisitSession{SessionID: 12, Title: "回放", StreamDate: "2026-12-28", Count: 4, Official: 1, Clean: 2, Danmaku: 1}) {
		t.Fatalf("session ranking: %+v", o.Sessions)
	}
	for i := 1; i < 10; i++ {
		if o.Games[i].GameID != uint(i) || o.Sessions[i].SessionID != uint(i) {
			t.Fatalf("unstable tie break at %d", i)
		}
	}
	raw, err := json.Marshal(o)
	if err != nil {
		t.Fatal(err)
	}
	wire := string(raw)
	for _, key := range []string{`"game_opens":13`, `"replay_opens":15`, `"version_selects":2`, `"session_id":12`, `"stream_date":"2026-12-28"`, `"game_id":12`, `"start_unix":`} {
		if !strings.Contains(wire, key) {
			t.Fatalf("missing key %s", key)
		}
	}
	for _, key := range []string{"event-for-dedup", "event_id", "occurred_ms", "client"} {
		if strings.Contains(wire, key) {
			t.Fatalf("event detail in overview: %s", key)
		}
	}
}

func TestVisitCleanupBatchAndBoundary(t *testing.T) {
	db := newVisitsDB(t)
	now := time.Now()
	cutoff := now.Add(-7 * 24 * time.Hour).UnixMilli()
	events := make([]VisitEvent, 514)
	for i := range events {
		events[i] = VisitEvent{EventID: fmt.Sprint(i), EventKind: "game_open", Client: ClientWeb, GameID: 7, OccurredMS: cutoff - 512 + int64(i)}
	}
	if err := db.CreateInBatches(&events, 100).Error; err != nil {
		t.Fatal(err)
	}
	for i, remaining := range []int64{2, 1} {
		more, err := CleanupVisits(t.Context(), db, now)
		if err != nil || more != (i == 0) {
			t.Fatalf("cleanup %d: more=%t err=%v", i, more, err)
		}
		var n int64
		if err := db.Model(&VisitEvent{}).Count(&n).Error; err != nil || n != remaining {
			t.Fatalf("remaining: %d, %v", n, err)
		}
	}
	var only VisitEvent
	if err := db.First(&only).Error; err != nil || only.OccurredMS != cutoff+1 {
		t.Fatalf("retained: %+v, %v", only, err)
	}
}

func TestVisitErrors(t *testing.T) {
	db := newVisitsDB(t)
	now := time.Now()
	if _, err := ReadVisits(t.Context(), db, now, time.Minute); err == nil {
		t.Fatal("unexpected window accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := AddVisit(ctx, db, VisitEvent{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("write ignored cancellation: %v", err)
	}
	if _, err := CleanupVisits(ctx, db, now); !errors.Is(err, context.Canceled) {
		t.Fatalf("cleanup ignored cancellation: %v", err)
	}
	if _, err := ReadVisits(ctx, db, now, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("read ignored cancellation: %v", err)
	}
}
