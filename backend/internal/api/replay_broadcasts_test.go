package api

import (
	"slices"
	"testing"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"
)

func TestReplayBroadcastBoundaries(t *testing.T) {
	for _, tc := range []struct {
		date, titleDay, first, prev, next, clock string
		early, late, offset, firstCount, total   int
	}{
		{"2026-11-18", "2026年11月18日", "261118_112543_午", "261118_135550_午", "261118_182240_晚", "18:22:40", 9778, 28911, 25017, 6, 22},
		{"2026-09-10", "2026年09月10日", "260910_115729_午", "260910_145744_午", "260910_180808_晚", "18:08:08", 11944, 30537, 22239, 7, 24},
	} {
		t.Run(tc.date, func(t *testing.T) {
			am, pm := replayVideo("official", 0), replayVideo("official", 0)
			am.BVID, am.Title, am.Parts[0].Duration = "am", tc.titleDay+"11点场", tc.early
			pm.BVID, pm.Title, pm.Parts[0].Duration, pm.OffsetSec = "pm", tc.titleDay+"18点场", tc.late, float64(tc.offset)
			s := model.StreamSession{StreamDate: tc.date, Videos: []model.Video{am, pm}}
			for _, key := range []string{"clean", "danmaku"} {
				v := replayVideo(key, make([]int, tc.total)...)
				for i := range v.Parts {
					v.Parts[i].Duration = 1800
				}
				v.Parts[0].PartTitle, v.Parts[tc.firstCount].PartTitle = tc.first, tc.next
				v.Parts[tc.firstCount-1].PartTitle = tc.prev
				v.Parts[tc.firstCount-1].Duration = tc.early - 26 - 1800*(tc.firstCount-1)
				v.Parts[tc.total-1].Duration = tc.late - 1800*(tc.total-tc.firstCount-1)
				s.Videos = append(s.Videos, v)
			}
			if tc.date == "2026-09-10" {
				v := replayVideo("danmaku", 0, 8916, 13274)
				v.BVID = "collection"
				for i, title := range []string{"260909_东方红魔乡_Day1", "260911_东方红魔乡_Day2", "260912_东方红魔乡_Day3"} {
					v.Parts[i].PartTitle = title
					v.Parts[i].Duration = []int{8916, 4358, 2201}[i]
				}
				s.Videos = append(s.Videos, v)
			}
			for i := range s.Videos {
				service.EnrichVideoTimeline(&s.Videos[i])
			}
			r := compareReplays(&s, nil)
			if len(r.Broadcasts) != 2 || r.Review || len(r.Events) != 0 || len(r.Missing) != 0 {
				t.Fatalf("%+v", r)
			}
			if tc.date == "2026-09-10" && (!slices.Equal(r.Excluded, []string{"collection"}) || len(s.Videos) != 5) {
				t.Fatal("collection not retained separately")
			}
			a, b := r.Broadcasts[0], r.Broadcasts[1]
			if a.End != tc.early || b.Start != tc.offset || b.Clock != tc.clock ||
				!slices.Equal(a.Sources, []broadcastSource{{"am", 1, 1}, {"clean", 1, tc.firstCount}, {"danmaku", 1, tc.firstCount}}) ||
				!slices.Equal(b.Sources, []broadcastSource{{"pm", 1, 1}, {"clean", tc.firstCount + 1, tc.total}, {"danmaku", tc.firstCount + 1, tc.total}}) {
				t.Fatalf("%+v", r.Broadcasts)
			}
			// 同日第二场确实缺少末 P 时仍保留差异与正确续看入口。
			s.Videos[3].Parts = s.Videos[3].Parts[:tc.total-1]
			r = compareReplays(&s, nil)
			if len(r.Broadcasts) != 2 || len(r.Events) != 1 || r.Events[0].Type != "tail" || r.Events[0].Peer == nil || r.Events[0].Peer.Pages[0] != tc.total {
				t.Fatal(r)
			}
			// 标题不支持录播姬的日期或小时，不能仅凭已计算的 offset 自动拆场。
			s.Videos[1].Title = tc.titleDay + "23点场"
			r = compareReplays(&s, nil)
			if !r.Review || len(r.Broadcasts) != 0 || r.Events[0].Type != "shared" {
				t.Fatal(r)
			}
		})
	}
}

func TestReviewBreakWithoutIndependentClocks(t *testing.T) {
	for _, sec := range []int{3479, 3600, 7200, 14400} {
		a, b := replayVideo("official", 0), replayVideo("official", 0)
		a.BVID, b.BVID, b.OffsetSec = "am", "pm", float64(900+sec)
		s := model.StreamSession{Videos: []model.Video{a, b, replayVideo("clean", 0, 900+sec)}}
		r := compareReplays(&s, nil)
		if len(r.Broadcasts) != 0 || r.Review != (sec >= 3600) || len(r.Events) != 1 || r.Events[0].Type != "shared" {
			t.Fatal(sec, r)
		}
	}
}

func TestBroadcastGroupsInterleavedUploaders(t *testing.T) {
	g := replayPages{"clean": {
		{BVID: "a", Page: 1, start: 0, end: 100},
		{BVID: "b", Page: 1, start: 3, end: 103},
		{BVID: "a", Page: 2, start: 100, end: 200},
		{BVID: "b", Page: 3, start: 103, end: 203},
	}}
	if got := g.broadcast(0, 203, time.Time{}).Sources; !slices.Equal(got, []broadcastSource{{"a", 1, 2}, {"b", 1, 1}, {"b", 3, 3}}) {
		t.Fatal(got)
	}
}
