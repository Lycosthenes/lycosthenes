package service

import (
	"testing"

	"biliup-clip/backend/internal/model"
)

func TestShortRecordingsByVersion(t *testing.T) {
	s := model.StreamSession{StreamDate: "2026-09-10", Videos: []model.Video{
		{BVID: "am", SourceType: model.SourceOfficial, Duration: 11944},
		{BVID: "pm", SourceType: model.SourceOfficial, Duration: 30537, OffsetSec: 22239},
		{BVID: "clean", SourceType: model.SourceThirdParty, Variant: model.VariantClean, Parts: []model.VideoPart{
			{Page: 1, Duration: 11918, PartTitle: "260910_115729_午"}, {Page: 2, Duration: 30481, PartTitle: "260910_180808_晚"},
		}},
		{BVID: "other", SourceType: model.SourceThirdParty, Variant: model.VariantDanmaku, Parts: []model.VideoPart{
			{Page: 1, Duration: 8916, PartTitle: "260909_东方红魔乡"}, {Page: 2, Duration: 4358, PartTitle: "260911_东方红魔乡"},
		}},
	}}
	if got := shortRecordings(s, 1500); len(got) != 0 {
		t.Fatal(got)
	}
	s.Videos[2].Parts = s.Videos[2].Parts[:1]
	if got := shortRecordings(s, 1500); len(got) != 1 || got[0].BVID != "clean" {
		t.Fatal(got)
	}
	s.Videos[2].SyncStatus = model.VideoSyncLocked
	if got := shortRecordings(s, 1500); len(got) != 0 {
		t.Fatal(got)
	}
}

func TestPreserveOvernightRecordings(t *testing.T) {
	for _, titles := range [][2]string{{"261215_晚", "261216_凌晨"}, {"261215_220000_晚", "261217_010000_凌晨"}, {"261215_晚", "未标日期"}, {"261215_晚", "261239_无效"}} {
		v := model.Video{SourceType: model.SourceThirdParty, Parts: []model.VideoPart{{PartTitle: titles[0]}, {PartTitle: titles[1]}}}
		if IsCrossDayCompilation(v, "2026-12-15") {
			t.Fatal(titles)
		}
	}
}

func TestAutomaticAnalysisSkipsCompilations(t *testing.T) {
	s := model.StreamSession{StreamDate: "2026-09-10", Videos: []model.Video{
		{BVID: "other", StreamDate: "2026-09-10", SourceType: model.SourceThirdParty, SyncStatus: model.VideoSyncUpdating, Parts: []model.VideoPart{
			{Page: 1, Duration: 8916, PartTitle: "260909_东方红魔乡"}, {Page: 2, Duration: 4358, PartTitle: "260911_东方红魔乡"},
		}},
		{BVID: "day", SourceType: model.SourceOfficial, Duration: 3600, SyncStatus: model.VideoSyncSettled},
	}}
	if !sourcesSettled(&s) || PickBestAnalysisVideo(s.Videos, "").BVID != "day" || PickBestAnalysisVideo(s.Videos, "other").BVID != "other" {
		t.Fatal("incorrect analysis source")
	}
	s.Videos = s.Videos[:1]
	if sourcesSettled(&s) {
		t.Fatal("no daily recording")
	}
}
