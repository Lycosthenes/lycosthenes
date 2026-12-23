package service

import (
	"testing"
	"time"

	"biliup-clip/backend/internal/model"
)

func TestCompareOfficialVideosChronological(t *testing.T) {
	vLateLong := model.Video{
		ID:         1,
		BVID:       "BV1YDyKzBEoF",
		Title:      "【直播回放】xrb 2026年12月12日17点场",
		SourceType: model.SourceOfficial,
		Duration:   33616,
		OffsetSec:  2946,
		PubDate:    time.Date(2026, 12, 13, 3, 0, 0, 0, time.UTC),
	}
	vEarlyShort := model.Video{
		ID:         2,
		BVID:       "BV1h3yPz4EAG",
		Title:      "【直播回放】xrb 2026年12月12日16点场",
		SourceType: model.SourceOfficial,
		Duration:   2946,
		OffsetSec:  0,
		PubDate:    time.Date(2026, 12, 12, 18, 0, 0, 0, time.UTC),
	}

	if !CompareOfficialVideosChronological(vEarlyShort, vLateLong) {
		t.Fatalf("expected 16点场 (offset=0) to sort before 17点场 (offset=2946)")
	}
	if CompareOfficialVideosChronological(vLateLong, vEarlyShort) {
		t.Fatalf("expected 17点场 (offset=2946) NOT to sort before 16点场 (offset=0)")
	}

	// 同 offset=0 时回退按官方标题开播小时升序
	vLateZero := vLateLong
	vLateZero.OffsetSec = 0
	if !CompareOfficialVideosChronological(vEarlyShort, vLateZero) {
		t.Fatalf("expected 16点场 to sort before 17点场 even when both have offset=0")
	}
}

func TestSelectAnalysisVideosMultiOfficial(t *testing.T) {
	off1 := model.Video{
		ID:         10,
		BVID:       "BV1OFF000001",
		Title:      "【直播回放】主播 2026年12月12日16点场",
		SourceType: model.SourceOfficial,
		Duration:   3000,
		OffsetSec:  0,
		Parts:      []model.VideoPart{{Page: 1, Duration: 3000}},
	}
	off2 := model.Video{
		ID:         11,
		BVID:       "BV1OFF000002",
		Title:      "【直播回放】主播 2026年12月12日17点场",
		SourceType: model.SourceOfficial,
		Duration:   33000,
		OffsetSec:  3000,
		Parts:      []model.VideoPart{{Page: 1, Duration: 18000}, {Page: 2, Duration: 15000}},
	}

	// 仅有多段官方回放：应按时间顺序串联全部官方源，而不是只选最长的一个
	got := selectAnalysisVideos([]model.Video{off2, off1}, "")
	if len(got) != 2 {
		t.Fatalf("expected 2 concatenated official videos, got %d", len(got))
	}
	if got[0].BVID != off1.BVID || got[1].BVID != off2.BVID {
		t.Fatalf("expected chronological order [%s, %s], got [%s, %s]", off1.BVID, off2.BVID, got[0].BVID, got[1].BVID)
	}

	// 指定其中一个官方 BV 时，依然串联全部官方源避免漏扫前半场/后半场
	gotPref := selectAnalysisVideos([]model.Video{off2, off1}, off2.BVID)
	if len(gotPref) != 2 || gotPref[0].BVID != off1.BVID {
		t.Fatalf("expected preferred official BV to still concatenate all official videos, got %+v", gotPref)
	}

	// 存在完整覆盖全场（>=90% 官方总长）的高密度第三方纯净流时，仍优先单个高密度第三方源
	tpFull := model.Video{
		ID:         12,
		BVID:       "BV1TP0000001",
		Title:      "【第三方纯净流】261212 全场",
		SourceType: model.SourceThirdParty,
		Variant:    model.VariantClean,
		Duration:   35500,
		OffsetSec:  0,
		Parts:      make([]model.VideoPart, 20),
	}
	gotTP := selectAnalysisVideos([]model.Video{off2, off1, tpFull}, "")
	if len(gotTP) != 1 || gotTP[0].BVID != tpFull.BVID {
		t.Fatalf("expected full high-density third-party video to win, got %+v", gotTP)
	}

	// 第三方源严重缺漏（仅录了半场，不足官方合并总长 90%）时，自动回退为多段官方串联全扫
	tpPartial := tpFull
	tpPartial.Duration = 16000
	gotPartial := selectAnalysisVideos([]model.Video{off2, off1, tpPartial}, "")
	if len(gotPartial) != 2 || gotPartial[0].BVID != off1.BVID || gotPartial[1].BVID != off2.BVID {
		t.Fatalf("expected multi-official fallback when third-party only covers partial stream, got %+v", gotPartial)
	}
}
