package api

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"biliup-clip/backend/internal/model"
	"github.com/gin-gonic/gin"
)

func replayVideo(key string, starts ...int) model.Video {
	v := model.Video{OwnerMID: 12, SourceType: model.SourceThirdParty, Variant: key, BVID: key}
	if key == "official" {
		v.SourceType = model.SourceOfficial
	}
	for i, start := range starts {
		v.Parts = append(v.Parts, model.VideoPart{Page: i + 1, StartOffset: start, Duration: 900})
	}
	return v
}

func TestReplayPairedTail(t *testing.T) {
	off := replayVideo("official", 0)
	off.Parts[0].Duration = 3640
	clean := replayVideo("clean", 0, 900, 1800, 2700)
	dan := replayVideo("danmaku", 0, 900)
	s := model.StreamSession{Videos: []model.Video{off, clean, dan}, HasThirdParty: true}
	r := compareReplays(&s, nil)
	if len(r.Events) != 1 {
		t.Fatal(r)
	}
	e := r.Events[0]
	if e.Type != "tail" || e.Peer == nil || !slices.Equal(e.Peer.Pages, []int{3, 4}) || len(e.Alternatives) != 2 ||
		e.Alternatives[0].StartSec != 1800 || e.Alternatives[1].Page != 3 || e.Alternatives[1].Until != 3600 {
		t.Fatalf("%+v", e)
	}
	if !r.matches("whole", "danmaku", 1500, map[string]int{}) || r.matches("whole", "clean", 60, map[string]int{}) {
		t.Fatal("wrong edition")
	}
	s.Videos[2].OwnerMID++
	if compareReplays(&s, nil).Events[0].Peer != nil {
		t.Fatal("different uploaders")
	}
	s.Videos[2].SyncStatus = model.VideoSyncUpdating
	if a := compareReplays(&s, nil); !a.Waiting || len(a.Events) > 0 || len(a.Missing) > 0 {
		t.Fatal(a)
	}
}

func TestReplaySeparateBroadcastsAndRealGap(t *testing.T) {
	off := replayVideo("official", 0)
	later := off
	later.BVID = "second"
	later.OffsetSec = 5000
	clean := replayVideo("clean", 0, 5000)
	s := model.StreamSession{Videos: []model.Video{off, later, clean}, HasThirdParty: true}
	r := compareReplays(&s, nil)
	if len(r.Events) != 1 || r.Events[0].Type != "shared" || len(r.Events[0].Alternatives) > 0 || r.matches("all", "official", 60, map[string]int{}) {
		t.Fatal(r)
	}
	// A partial recording bridges only the beginning of the break.
	s.Videos = append(s.Videos, replayVideo("danmaku", 0, 900, 5000))
	r = compareReplays(&s, nil)
	if len(r.Events) != 2 || r.Events[0].Type != "shared" || r.Events[0].Start != 1800 || r.Events[1].Type != "middle" ||
		r.Events[1].Seconds != 900 || len(r.Events[1].Bounds) != 2 || r.Events[1].Alternatives[0].Page != 2 {
		t.Fatal(r)
	}
	if r.matches("middle", "", 1500, map[string]int{}) || !r.matches("middle", "", 300, map[string]int{}) {
		t.Fatal("wrong threshold")
	}
}

func TestReplayOriginalNumbering(t *testing.T) {
	v := replayVideo("clean", 0, 900, 1800)
	v.Parts[1].TimelineOrder = -1
	slices.Reverse(v.Parts)
	if len(replayNumbering(v)) != 0 {
		t.Fatal("hidden or reordered page")
	}
	v.Parts[0].Page = 5
	if !slices.Equal(replayNumbering(v), [][2]int{{3, 4}}) {
		t.Fatal("missed raw page gap")
	}
	s := model.StreamSession{Videos: []model.Video{v}, HasThirdParty: true, CompletenessStatus: model.SessionCompletenessHistoricalArchive}
	r := compareReplays(&s, map[string][][2]int{v.BVID: replayNumbering(v)})
	if len(r.Missing) != 0 || !r.matches("holes", "clean", 1500, map[string]int{}) {
		t.Fatal(r)
	}
}

func TestReplayFiltersBeforePagination(t *testing.T) {
	s, _, _, _ := setupCollabTestServer(t)
	snap := &sessionsSnapshot{builtAt: time.Now()}
	for i := 1; i <= 4; i++ {
		item := cachedSessionItem{sess: model.StreamSession{ID: uint(i)}, searchHaystack: "test"}
		if i != 1 {
			ev := replayEvent{Keys: []string{"clean"}, Type: "middle", Seconds: 600}
			item.report.Events = []replayEvent{ev, ev}
		}
		if i == 4 {
			item.searchHaystack = "other"
		}
		snap.items = append(snap.items, item)
	}
	s.sessionsCache.snap = snap
	router := gin.New()
	router.GET("/sessions", s.handleListSessions)
	for _, tc := range []struct {
		query     string
		total, id int
		replay    bool
	}{
		{"&replay=1&issue=middle&variant=clean&min_gap=300", 2, 3, true},
		{"&replay=1&issue=middle&variant=clean&min_gap=1500", 0, 0, true},
		{"", 3, 2, false},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/sessions?q=test&page=2&page_size=1"+tc.query, nil))
		var page struct {
			Items  []listedSession
			Total  int
			Counts map[string]int `json:"issue_counts"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil || page.Total != tc.total ||
			(tc.replay && page.Counts["middle"] != tc.total) || (tc.id == 0 && len(page.Items) > 0) ||
			(tc.id != 0 && (len(page.Items) != 1 || int(page.Items[0].ID) != tc.id || (page.Items[0].Report != nil) != tc.replay)) {
			t.Fatal(w.Body.String())
		}
	}
}
