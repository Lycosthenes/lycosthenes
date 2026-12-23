package service

import (
	"math"
	"testing"
	"time"

	"biliup-clip/backend/internal/model"
)

func mustCST(t *testing.T, s string) time.Time {
	t.Helper()
	parsed, err := time.ParseInLocation("2006-01-02 15:04:05", s, chinaTZ)
	if err != nil {
		t.Fatalf("parse time %q: %v", s, err)
	}
	return parsed
}

// TestStreamDisconnect_BroadcastDateNormalization 验证跨零点凌晨 00~05 点场归属前一日，
// 而次日正常晚间场（如 18 点场）绝不误合并到前一天。
func TestStreamDisconnect_BroadcastDateNormalization(t *testing.T) {
	cases := []struct {
		name       string
		rawDate    string
		title      string
		partClock  string
		wantDate   string
	}{
		{
			name:     "2026-12-15 跨零点 01点场归入前一日",
			rawDate:  "2026-12-16",
			title:    "【直播回放】毒匕数值高 2026年12月16日01点场",
			wantDate: "2026-12-15",
		},
		{
			name:     "2026-12-16 晚间 18点场保持当日（不得误合并到 12-15）",
			rawDate:  "2026-12-16",
			title:    "【直播回放】训训 2026年12月16日18点场",
			wantDate: "2026-12-16",
		},
		{
			name:     "2026-11-30 跨零点 02点场归入 11-30",
			rawDate:  "2026-12-01",
			title:    "【直播回放】火纹结局了 2026年12月01日02点场",
			wantDate: "2026-11-30",
		},
		{
			name:     "2026-11-02 跨零点 02点场短尾段归入 11-02",
			rawDate:  "2026-11-03",
			title:    "【直播回放】深空当铺，绝命毒师篇 2026年11月03日02点场",
			wantDate: "2026-11-02",
		},
		{
			name:      "第三方首P凌晨 00:35 且无显式前日标题归入前一日",
			rawDate:   "2026-12-16",
			title:     "【直播录像】【少年Pi】深夜续播",
			partClock: "2026-12-16 00:35:10",
			wantDate:  "2026-12-15",
		},
		{
			name:     "跨年边界 2026-01-01 01点场归入 2025-12-31",
			rawDate:  "2026-01-01",
			title:    "【直播回放】跨年直播 2026年01月01日01点场",
			wantDate: "2025-12-31",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var clock time.Time
			hasClock := false
			if tc.partClock != "" {
				clock = mustCST(t, tc.partClock)
				hasClock = true
			}
			got := NormalizeBroadcastDate(tc.rawDate, tc.title, clock, hasClock)
			if got != tc.wantDate {
				t.Fatalf("NormalizeBroadcastDate(%q, %q) = %q, want %q", tc.rawDate, tc.title, got, tc.wantDate)
			}
		})
	}
}

// TestStreamDisconnect_SameDayBriefDrop_20261012 复现 2026-10-12 真实场景：
// 17:52 开播 5 分钟断流 49 秒，同小时产生两个官方 BV（327s 碎片 + 29272s 主体）与 1 个第三方完整录播。
func TestStreamDisconnect_SameDayBriefDrop_20261012(t *testing.T) {
	videos := []model.Video{
		{
			ID:         101,
			BVID:       "BV1Wyp96HE6A",
			Title:      "【直播回放】塔后mc地下城 2026年10月12日17点场",
			SourceType: model.SourceOfficial,
			Duration:   327,
			PubDate:    mustCST(t, "2026-10-12 18:05:42"),
			Parts:      []model.VideoPart{{Page: 1, CID: 1, Duration: 327}},
		},
		{
			ID:         102,
			BVID:       "BV1Qdpo66EF4",
			Title:      "【直播回放】火纹 2026年10月12日17点场",
			SourceType: model.SourceOfficial,
			Duration:   29272,
			PubDate:    mustCST(t, "2026-10-13 02:46:05"),
			Parts:      []model.VideoPart{{Page: 1, CID: 2, Duration: 29272}},
		},
		{
			ID:         103,
			BVID:       "BV11yp96HEUn",
			Title:      "【直播录像】【少年Pi】（无弹幕纯净流）261012",
			SourceType: model.SourceThirdParty,
			Duration:   29513,
			Parts: []model.VideoPart{
				{Page: 1, CID: 11, Duration: 308, PartTitle: "261012_175249_866_塔后mc地下城"},
				{Page: 2, CID: 12, Duration: 1803, PartTitle: "261012_175846_822_塔后mc地下城"},
				{Page: 3, CID: 13, Duration: 27402, PartTitle: "261012_182849_214_火纹"},
			},
		},
	}

	updates := RecomputeMultiOfficialOffsets(videos)
	if got := updates[102]; math.Abs(got-357) > 1 {
		t.Fatalf("2026-10-12 main official BV1Qdpo66EF4 offset = %.1f, want 357 (308s + 49s gap)", got)
	}
	if _, changedFirst := updates[101]; changedFirst {
		t.Fatalf("2026-10-12 first official fragment should stay at offset 0, got update %v", updates[101])
	}

	// 验证片段投影：前 5 分钟落在碎片 BV1Wyp96HE6A，断流后落在主回放 BV1Qdpo66EF4
	videos[1].OffsetSec = updates[102]
	segEarly := model.Segment{StartTime: 120, EndTime: 300}
	if proj, ok := ProjectSegmentToVideo(segEarly, videos[0]); !ok || proj.LocalStart != 120 {
		t.Fatalf("early segment should project onto BV1Wyp96HE6A at 120s, got ok=%v proj=%+v", ok, proj)
	}
	if _, ok := ProjectSegmentToVideo(segEarly, videos[1]); ok {
		t.Fatalf("early segment [120,300] should NOT project onto second official BV starting at 357s")
	}

	segMain := model.Segment{StartTime: 3600, EndTime: 7200}
	if _, ok := ProjectSegmentToVideo(segMain, videos[0]); ok {
		t.Fatalf("main segment [3600,7200] should NOT project onto 327s first fragment")
	}
	if proj, ok := ProjectSegmentToVideo(segMain, videos[1]); !ok || proj.LocalStart != 3243 {
		t.Fatalf("main segment should project onto BV1Qdpo66EF4 at 3243s, got ok=%v proj=%+v", ok, proj)
	}
}

// TestStreamDisconnect_CrossMidnight59MinGap_20261215 复现 2026-12-15 跨零点断播 59 分钟真实场景：
// P13 结束于 00:07:35，断流 3535 秒后 01:06:30 重连生成 12月16日01点场 BV1TsUgz2EuB。
func TestStreamDisconnect_CrossMidnight59MinGap_20261215(t *testing.T) {
	tp := model.Video{
		ID:         203,
		BVID:       "BV1wgUTz8Exk",
		Title:      "【直播录像】【少年Pi】（无弹幕纯净流）261215",
		SourceType: model.SourceThirdParty,
		Duration:   31856,
		Parts: []model.VideoPart{
			{Page: 1, CID: 21, Duration: 21643, PartTitle: "261215_173702_763_毒匕数值高"},
			{Page: 2, CID: 22, Duration: 1771, PartTitle: "261215_233804_996_毒匕数值高"},
			{Page: 3, CID: 23, Duration: 1803, PartTitle: "261216_010630_897_毒匕数值高"},
			{Page: 4, CID: 24, Duration: 6639, PartTitle: "261216_013628_809_毒匕数值高"},
		},
	}

	EnrichVideoTimeline(&tp)
	if tp.Parts[2].GapBeforeSec != 3535 {
		t.Fatalf("2026-12-15 P14 GapBeforeSec = %d, want 3535 (59m cross-midnight gap)", tp.Parts[2].GapBeforeSec)
	}
	if tp.Parts[2].StartOffset != 26968 {
		t.Fatalf("2026-12-15 P14 StartOffset = %d, want 26968", tp.Parts[2].StartOffset)
	}

	videos := []model.Video{
		{
			ID:         201,
			BVID:       "BV1JiUMzhE5e",
			Title:      "【直播回放】毒匕数值高 2026年12月15日17点场",
			SourceType: model.SourceOfficial,
			Duration:   23489,
			PubDate:    mustCST(t, "2026-12-16 00:44:57"),
		},
		{
			ID:         202,
			BVID:       "BV1TsUgz2EuB",
			Title:      "【直播回放】毒匕数值高 2026年12月16日01点场",
			SourceType: model.SourceOfficial,
			Duration:   8457,
			PubDate:    mustCST(t, "2026-12-16 03:46:21"),
		},
		tp,
	}

	updates := RecomputeMultiOfficialOffsets(videos)
	if got := updates[202]; math.Abs(got-26968) > 1 {
		t.Fatalf("2026-12-15 post-midnight official BV1TsUgz2EuB offset = %.1f, want 26968", got)
	}
}

// TestStreamDisconnect_DayAndEveningSplit_20261118 复现 2026-11-18 上午 11 点场 + 休息 4h14m + 晚间 18 点场场景：
// 第三方录播合在一个 BV 中，晚间官方 BV 必须对齐到物理时间差 25017s，而非紧接 9778s。
func TestStreamDisconnect_DayAndEveningSplit_20261118(t *testing.T) {
	videos := []model.Video{
		{
			ID:         301,
			BVID:       "BV1fcsU6AEoD",
			Title:      "【直播回放】笑死，家边上有小鬼 2026年11月18日11点场",
			SourceType: model.SourceOfficial,
			Duration:   9778,
			PubDate:    mustCST(t, "2026-11-18 14:27:38"),
		},
		{
			ID:         302,
			BVID:       "BV1yesD6EEFc",
			Title:      "【直播回放】笑死，家边上有小鬼 2026年11月18日18点场",
			SourceType: model.SourceOfficial,
			Duration:   28911,
			PubDate:    mustCST(t, "2026-11-19 03:06:37"),
		},
		{
			ID:         303,
			BVID:       "BV1Dis16kEc9",
			Title:      "【直播录像】【少年Pi】（无弹幕纯净流）261118",
			SourceType: model.SourceThirdParty,
			Duration:   38603,
			Parts: []model.VideoPart{
				{Page: 1, CID: 31, Duration: 9754, PartTitle: "261118_112543_935_装修？nice，这样我才能直接玩游戏"},
				{Page: 2, CID: 32, Duration: 28849, PartTitle: "261118_182240_250_先塔，八点开人生第一把LOL"},
			},
		},
	}

	updates := RecomputeMultiOfficialOffsets(videos)
	if got := updates[302]; math.Abs(got-25017) > 1 {
		t.Fatalf("2026-11-18 evening official BV1yesD6EEFc offset = %.1f, want 25017 (4h14m physical gap)", got)
	}
}

// TestStreamDisconnect_MicroFragmentSameHour_20251204 复现 2025-12-04 含 68 秒同小时碎片的三段官方 BV 排序与偏移计算。
func TestStreamDisconnect_MicroFragmentSameHour_20251204(t *testing.T) {
	videos := []model.Video{
		{
			ID:         401,
			BVID:       "BV12e2BBiEDm", // 故意乱序传入，验证能按标题小时 + PubDate 稳定排正
			Title:      "【直播回放】pipi up大侦探 2025年12月04日23点场",
			SourceType: model.SourceOfficial,
			Duration:   8442,
			PubDate:    mustCST(t, "2025-12-05 02:39:08"),
		},
		{
			ID:         402,
			BVID:       "BV1ig2iBLEkc",
			Title:      "【直播回放】pipi up大侦探 2025年12月04日18点场",
			SourceType: model.SourceOfficial,
			Duration:   17529,
			PubDate:    mustCST(t, "2025-12-05 00:09:14"),
		},
		{
			ID:         403,
			BVID:       "BV1552iBkEKh",
			Title:      "【直播回放】pipi up大侦探 2025年12月04日23点场",
			SourceType: model.SourceOfficial,
			Duration:   68,
			PubDate:    mustCST(t, "2025-12-04 23:43:40"),
		},
	}

	updates := RecomputeMultiOfficialOffsets(videos)
	if got := updates[403]; got < 17529 {
		t.Fatalf("2025-12-04 68s fragment offset = %.1f, want >= 17529", got)
	}
	if got := updates[401]; got < updates[403]+68 {
		t.Fatalf("2025-12-04 final continuation offset = %.1f, want >= %.1f", got, updates[403]+68)
	}
}
