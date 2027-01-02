package service

import (
	"biliup-clip/backend/internal/model"
	"encoding/json"
	"reflect"
	"testing"
)

func TestTimelineClockPrefixAndRollover(t *testing.T) {
	raw := []model.VideoPart{
		{Page: 1, Duration: 120, PartTitle: "未命名片段"},
		{Page: 2, Duration: 60, PartTitle: "2022_12_31_235800_房间"},
		{Page: 3, Duration: 60, PartTitle: "备份01月01日00点01分-房间"},
		{Page: 4, Duration: 60, PartTitle: "01月01日00点04分-回归"},
	}
	v := model.Video{StreamDate: "2022-12-31", Parts: raw}
	base := EnrichVideoTimeline(&v)
	if base == nil || base.Format("20060102 150405") != "20221231 235600" || v.Duration != 540 || v.Parts[1].StartOffset != 120 || v.Parts[2].GapBeforeSec != 120 || v.Parts[3].StartOffset != 480 || !v.Parts[3].RoomTitleChange {
		t.Fatalf("unexpected clock %v %+v", base, v.Parts)
	}
	if raw[1].StartOffset != 0 {
		t.Fatal("mutated input")
	}
	copyV := v
	EnrichVideoTimeline(&copyV)
	if !reflect.DeepEqual(copyV, v) {
		t.Fatal("second projection drifted")
	}
}

func TestTimelineCorrectedCIDAndGap(t *testing.T) {
	v := model.Video{StreamDate: "2024-06-05", OffsetSec: 50, Parts: []model.VideoPart{
		{Page: 1, CID: 100, Duration: 5000, TimelineOrder: -1},
		{Page: 2, CID: 200, Duration: 60, TimelineOrder: 2, PartTitle: "06月06日00点30分-开播", ClockTitle: "06月06日00点00分-开播"},
		{Page: 20, CID: 300, Duration: 60, TimelineOrder: 1, PartTitle: "06月05日23点55分-开播"},
	}}
	EnrichVideoTimeline(&v)
	if v.Duration != 360 || len(v.Parts) != 2 || v.Parts[0].Page != 20 || v.Parts[1].RecordedClock != "00:00:00" || v.Parts[1].PartTitle == v.Parts[1].ClockTitle {
		t.Fatal(v.Parts)
	}
	if _, ok := ProjectSegmentToVideo(model.Segment{StartTime: 110, EndTime: 350}, v); ok {
		t.Fatal("gap projected")
	}
	if j, ok := ProjectSegmentToVideo(model.Segment{StartTime: 115, EndTime: 370}, v); !ok || j.CID != 200 || j.Page != 2 || !j.ClippedHead {
		t.Fatal(j)
	}
}

func TestTimelineAutomaticCorrections(t *testing.T) {
	for _, tt := range []struct {
		name   string
		titles []string
		pages  []int
	}{
		{"two versions", []string{"弹幕版P1：20180223_171548_bilibili", "纯净版P1：20180223_171548"}, []int{1}},
		{"different recordings", []string{"弹幕版P1：20180223_171548_bilibili", "纯净版P1：20180223_181548"}, []int{1, 2}},
		{"backup", []string{"备份05月28日20点57分-开播", "05月28日21点57分-测试", "05月28日20点57分-开播（带弹幕版）"}, []int{1, 2}},
		{"reordered", []string{"230211_173209_舟", "230211_173409_舟", "230211_173309_舟"}, []int{1, 3, 2}},
		{"ambiguous", []string{"230211_173209_舟", "230211_173409_舟", "230211_173400_舟"}, []int{1, 2, 3}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v := model.Video{StreamDate: "2024-05-28"}
			for i, title := range tt.titles {
				v.Parts = append(v.Parts, model.VideoPart{Page: i + 1, PartTitle: title, Duration: 60})
			}
			EnrichVideoTimeline(&v)
			var got []int
			for _, p := range v.Parts {
				got = append(got, p.Page)
			}
			if !reflect.DeepEqual(got, tt.pages) {
				t.Fatal(got)
			}
		})
	}
	title := "弹幕版P1：20180223_171548_bilibili"
	if clock, _, ok := firstRecordingClock(title, 2019); !ok || clock.Format("2006-01-02") != "2018-02-23" {
		t.Fatal(clock)
	}
	if _, _, ok := ParseRecorderPartMeta(title); ok {
		t.Fatal("archive clock used for gaps")
	}
}

func TestTimelineOffsetGuards(t *testing.T) {
	v := func(id uint, mid int64, title string) model.Video {
		return model.Video{ID: id, OwnerMID: mid, SourceType: model.SourceThirdParty, Duration: 2000, StreamDate: "2025-10-21", Parts: []model.VideoPart{{Page: 1, PartTitle: title, Duration: 2000}}}
	}
	vids := []model.Video{{ID: 1, SourceType: model.SourceOfficial}, v(2, 1, "251021_172814_早"), v(3, 1, "251021_214217_晚"), v(4, 1, "251021_214217_晚"), v(5, 2, "251021_214217_晚"), v(6, 1, "251021_214217_晚"), v(7, 1, "251021_172830_早")}
	vids[3].SyncStatus = model.VideoSyncLocked
	vids[5].OffsetSec = 73
	if got := SessionOffsetChanges(vids); !reflect.DeepEqual(got, map[uint]float64{3: 15243}) {
		t.Fatal(got)
	}
	vids[2].OffsetSec = 15243
	if got := SessionOffsetChanges(vids); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestTimelineRecordingUnionAndReport(t *testing.T) {
	db := openReportTestDB(t)
	sess := model.StreamSession{StreamDate: "2024-05-28", Title: "断流"}
	game := model.Game{Name: "Alice", Type: model.GameTypeNonSteam}
	for _, r := range []any{&game, &sess} {
		if err := db.Create(r).Error; err != nil {
			t.Fatal(err)
		}
	}
	vs := []model.Video{{SessionID: sess.ID, BVID: "BV1", SourceType: model.SourceThirdParty, Duration: 1200, Parts: []model.VideoPart{
		{Page: 1, CID: 101, PartTitle: "240528_180000_A", Duration: 600}, {Page: 2, CID: 102, PartTitle: "240528_183000_B", Duration: 600},
	}}, {SessionID: sess.ID, BVID: "BV2", SourceType: model.SourceOfficial, OffsetSec: 500, Duration: 300}}
	if err := db.Create(&vs).Error; err != nil {
		t.Fatal(err)
	}
	draft := model.AIDraftSegment{ID: "draft", StartTime: 200, EndTime: 2500, Status: "pending", MatchedGameID: &game.ID}
	got := clipDraftsToRecordings([]model.AIDraftSegment{draft}, vs)
	if len(got) != 2 || got[0].StartTime != 200 || got[0].EndTime != 800 || got[1].StartTime != 1800 || got[1].EndTime != 2400 || got[0].ID == got[1].ID {
		t.Fatal(got)
	}
	if n := computeCoveredDuration(vs); n != 1400 {
		t.Fatal(n)
	}
	b, _ := json.Marshal([]model.AIDraftSegment{draft})
	if err := db.Create(&model.AIAnalysisJob{SessionID: sess.ID, BVID: "BV1", Status: "done", DraftsJSON: string(b)}).Error; err != nil {
		t.Fatal(err)
	}
	rep, err := NewReportService(db, NewConsensusService(db)).BuildAnnualReport()
	if err != nil || len(rep.Games) != 1 || rep.Games[0].Total.Dur != 1200 {
		t.Fatal(err, rep)
	}
}

func TestTimelineSyncPreservesCorrections(t *testing.T) {
	_, db, v, view := syncFixture(t)
	if err := db.Model(&model.VideoPart{}).Where("cid = ?", 1001).Updates(map[string]any{"timeline_order": -1, "clock_title": "clock"}).Error; err != nil {
		t.Fatal(err)
	}
	view.Pages[1].CID = 1001
	if err := syncVideoParts(db, v.ID, view); err != nil {
		t.Fatal(err)
	}
	var p model.VideoPart
	if err := db.First(&p, "cid = ?", 1001).Error; err != nil || p.Page != 2 || p.TimelineOrder != -1 || p.ClockTitle != "clock" || p.VideoshotJSON != "cached" {
		t.Fatal(err, p)
	}
}

func TestTimelineOfficialContinuation(t *testing.T) {
	official := func(id uint, title string, dur int, off float64) model.Video {
		return model.Video{ID: id, SourceType: model.SourceOfficial, Title: title, Duration: dur, OffsetSec: off}
	}
	split := []model.Video{
		official(1, "2023年8月11日15点场", 7539, 0), official(2, "2023年8月11日18点场", 29273, 10800), official(3, "2023年8月12日2点场", 4646, 29404),
		{ID: 4, SourceType: model.SourceThirdParty, Parts: []model.VideoPart{{Page: 1, PartTitle: "2023_08_11_155526_开播", Duration: 36847}, {Page: 2, PartTitle: "230812_021126_再播", Duration: 4643}}},
	}
	if got := SessionOffsetChanges(split); !reflect.DeepEqual(got, map[uint]float64{2: 7539, 3: 36960}) {
		t.Fatal(got)
	}
	split = []model.Video{
		official(1, "2022年12月7日16点场", 18069, 0), official(2, "2022年12月7日21点场", 17540, 7977),
		{ID: 3, SourceType: model.SourceThirdParty, Parts: []model.VideoPart{{Page: 1, PartTitle: "2022_12_07_162851_开播", Duration: 16190}, {Page: 2, PartTitle: "221207_210024_再播", Duration: 19438}}},
	}
	if got := SessionOffsetChanges(split); !reflect.DeepEqual(got, map[uint]float64{2: 18069}) {
		t.Fatal(got)
	}
	split[0].SyncStatus = model.VideoSyncLocked
	split[0].OffsetSec = 60
	if got := SessionOffsetChanges(split); !reflect.DeepEqual(got, map[uint]float64{2: 18129}) {
		t.Fatal(got)
	}
}
