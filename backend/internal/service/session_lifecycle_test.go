package service

import (
	"testing"
	"time"

	"biliup-clip/backend/internal/model"
)

func TestEvaluateVideoSyncStatus(t *testing.T) {
	policy := DefaultSyncPolicy(30)
	now := time.Date(2026, 12, 22, 22, 0, 0, 0, cstLocation)

	// 1. 当天新入库视频应为 updating
	st, changed := EvaluateVideoSyncStatus(nil, 0, 3, 5400, "2026-12-22", now.Add(-2*time.Hour), now, policy)
	if st != model.VideoSyncUpdating || !changed {
		t.Fatalf("expected new recent video updating/changed=true, got %s/%v", st, changed)
	}

	// 2. 历史老场次首次入库直接 settled
	st, changed = EvaluateVideoSyncStatus(nil, 0, 15, 26000, "2026-12-10", now.Add(-12*24*time.Hour), now, policy)
	if st != model.VideoSyncSettled || changed {
		t.Fatalf("expected historical video settled/changed=false, got %s/%v", st, changed)
	}

	// 3. 分P增长时重新进入 updating
	oldTime := now.Add(-10 * time.Hour)
	existing := &model.Video{
		Duration:           9000,
		SyncStatus:         model.VideoSyncUpdating,
		LastPartsChangedAt: &oldTime,
	}
	st, changed = EvaluateVideoSyncStatus(existing, 5, 6, 10800, "2026-12-20", now.Add(-40*time.Hour), now, policy)
	if st != model.VideoSyncUpdating || !changed {
		t.Fatalf("expected growing video updating/changed=true, got %s/%v", st, changed)
	}

	// 4. 超过默认静默期 8h 未增长 -> 自动封口 settled
	st, changed = EvaluateVideoSyncStatus(existing, 5, 5, 9000, "2026-12-20", now.Add(-50*time.Hour), now, policy)
	if st != model.VideoSyncSettled || changed {
		t.Fatalf("expected quiet old updating video to settle, got %s/%v", st, changed)
	}

	// 5. locked 状态永不被自动改写
	existingLocked := &model.Video{
		Duration:   9000,
		SyncStatus: model.VideoSyncLocked,
	}
	st, changed = EvaluateVideoSyncStatus(existingLocked, 5, 9, 16000, "2026-12-22", now, now, policy)
	if st != model.VideoSyncLocked || changed {
		t.Fatalf("expected locked video to remain locked, got %s/%v", st, changed)
	}
}

func TestRecentVideoSettlesAfterQuietPeriodAndResumesOnGrowth(t *testing.T) {
	policy := DefaultSyncPolicy(15)
	policy.SettleQuietHours = 2
	lastChange := time.Date(2026, 12, 29, 3, 22, 40, 0, cstLocation)
	video := model.Video{
		Duration:           31546,
		SyncStatus:         model.VideoSyncUpdating,
		LastPartsChangedAt: &lastChange,
	}
	check := func(elapsed time.Duration, parts, duration int, wantStatus string, wantChanged bool) {
		t.Helper()
		status, changed := EvaluateVideoSyncStatus(&video, 4, parts, duration, "2026-12-28",
			lastChange, lastChange.Add(elapsed), policy)
		if status != wantStatus || changed != wantChanged {
			t.Fatalf("after %v: got %s/%v, want %s/%v", elapsed, status, changed, wantStatus, wantChanged)
		}
		video.SyncStatus = status
	}

	check(2*time.Hour-time.Second, 4, video.Duration, model.VideoSyncUpdating, false)
	check(2*time.Hour, 4, video.Duration, model.VideoSyncSettled, false)
	check(3*time.Hour, 4, video.Duration, model.VideoSyncSettled, false)
	check(4*time.Hour, 5, video.Duration, model.VideoSyncUpdating, true)
}

func TestComputeSessionCompleteness(t *testing.T) {
	policy := DefaultSyncPolicy(30)
	now := time.Date(2026, 12, 22, 22, 0, 0, 0, cstLocation)

	// 1. 存在 updating 视频 -> live_updating
	sessUpdating := &model.StreamSession{
		StreamDate: "2026-12-22",
		Videos: []model.Video{
			{SourceType: model.SourceThirdParty, Variant: model.VariantClean, Duration: 3600, PartsCount: 2, SyncStatus: model.VideoSyncUpdating},
		},
	}
	if st, _ := ComputeSessionCompleteness(sessUpdating, now, policy); st != model.SessionCompletenessLiveUpdating {
		t.Fatalf("expected live_updating, got %s", st)
	}

	// 2. 30 小时前（在 48h 宽限期内）仅有第三方 -> waiting_official
	sessWaitOff := &model.StreamSession{
		StreamDate: "2026-12-21",
		Videos: []model.Video{
			{SourceType: model.SourceThirdParty, Variant: model.VariantClean, Duration: 26000, SyncStatus: model.VideoSyncSettled},
			{SourceType: model.SourceThirdParty, Variant: model.VariantDanmaku, Duration: 26000, SyncStatus: model.VideoSyncSettled},
		},
	}
	if st, _ := ComputeSessionCompleteness(sessWaitOff, now, policy); st != model.SessionCompletenessWaitingOfficial {
		t.Fatalf("expected waiting_official, got %s", st)
	}

	// 3. 72 小时前（超 48h 宽限期）仅有第三方 -> missing_official
	sessMissingOff := &model.StreamSession{
		StreamDate: "2026-12-19",
		Videos: []model.Video{
			{SourceType: model.SourceThirdParty, Variant: model.VariantClean, Duration: 26000, SyncStatus: model.VideoSyncSettled},
		},
	}
	if st, _ := ComputeSessionCompleteness(sessMissingOff, now, policy); st != model.SessionCompletenessMissingOfficial {
		t.Fatalf("expected missing_official, got %s", st)
	}

	// 4. 官方与第三方总时长差超过 25 分钟 -> duration_mismatch
	sessMismatch := &model.StreamSession{
		StreamDate: "2026-12-18",
		Videos: []model.Video{
			{SourceType: model.SourceOfficial, Variant: model.VariantOfficial, Duration: 30000, SyncStatus: model.VideoSyncSettled},
			{SourceType: model.SourceThirdParty, Variant: model.VariantClean, Duration: 9000, SyncStatus: model.VideoSyncSettled},
		},
	}
	if st, _ := ComputeSessionCompleteness(sessMismatch, now, policy); st != model.SessionCompletenessDurationMismatch {
		t.Fatalf("expected duration_mismatch, got %s", st)
	}

	// 5. 三源齐全且时长接近 -> complete
	sessComplete := &model.StreamSession{
		StreamDate: "2026-12-20",
		Videos: []model.Video{
			{SourceType: model.SourceOfficial, Variant: model.VariantOfficial, Duration: 26229, SyncStatus: model.VideoSyncSettled},
			{SourceType: model.SourceThirdParty, Variant: model.VariantClean, Duration: 26176, SyncStatus: model.VideoSyncSettled},
			{SourceType: model.SourceThirdParty, Variant: model.VariantDanmaku, Duration: 26176, SyncStatus: model.VideoSyncSettled},
		},
	}
	if st, _ := ComputeSessionCompleteness(sessComplete, now, policy); st != model.SessionCompletenessComplete {
		t.Fatalf("expected complete, got %s", st)
	}

	// 6. 管理员手工覆写优先级最高
	sessOverride := &model.StreamSession{
		StreamDate:           "2026-12-18",
		CompletenessOverride: "complete",
		Videos:               sessMismatch.Videos,
	}
	if st, _ := ComputeSessionCompleteness(sessOverride, now, policy); st != model.SessionCompletenessComplete {
		t.Fatalf("expected override complete, got %s", st)
	}
}

func TestGraceUsesRecordingClockAndSourceOffsets(t *testing.T) {
	policy := DefaultSyncPolicy(15)
	policy.MissingGraceHours = 6
	start := time.Date(2026, 12, 28, 14, 10, 0, 0, cstLocation)
	s := model.StreamSession{StreamDate: "2026-12-28", Title: "回放 2026年12月28日14点场", Videos: []model.Video{
		{SourceType: model.SourceThirdParty, Variant: model.VariantClean, SyncStatus: model.VideoSyncSettled, OffsetSec: 90, Parts: []model.VideoPart{
			{Page: 1, PartTitle: "261228_141130_000_第一场", Duration: 7200},
		}},
	}}
	assertStatus := func(now time.Time, want string) {
		t.Helper()
		got, detail := ComputeSessionCompleteness(&s, now, policy)
		if got != want {
			t.Fatalf("%v: %s (%s), want %s", now, got, detail, want)
		}
	}
	boundary := start.Add(6 * time.Hour)
	assertStatus(boundary.Add(-time.Second), model.SessionCompletenessWaitingOfficial)
	assertStatus(boundary, model.SessionCompletenessMissingOfficial)
	// 场次列表清除分 P 后也应与详情页同一时刻结束宽限。
	s.Videos[0].StreamDate = s.StreamDate
	EnrichVideoTimeline(&s.Videos[0])
	s.Videos[0].Parts = nil
	assertStatus(boundary.Add(-time.Second), model.SessionCompletenessWaitingOfficial)
	assertStatus(boundary, model.SessionCompletenessMissingOfficial)
	s.Videos = append(s.Videos, model.Video{SourceType: model.SourceOfficial, SyncStatus: model.VideoSyncSettled})
	assertStatus(boundary.Add(-time.Second), model.SessionCompletenessLiveUpdating)
	assertStatus(boundary, model.SessionCompletenessComplete)
	s.Videos = append(s.Videos, model.Video{SourceType: model.SourceThirdParty, Variant: model.VariantDanmaku, SyncStatus: model.VideoSyncSettled})
	assertStatus(start.Add(time.Hour), model.SessionCompletenessComplete)
	s.Videos = s.Videos[1:2]
	// 只有官方标题时，按标题中的 14 点而非固定 18 点。
	assertStatus(boundary.Add(-10*time.Minute-time.Second), model.SessionCompletenessLiveUpdating)
	assertStatus(boundary.Add(-10*time.Minute), model.SessionCompletenessMissingThirdParty)
}

func TestRecordingAgeMidnightAndFallback(t *testing.T) {
	now := time.Date(2027, 1, 1, 7, 0, 0, 0, cstLocation)
	for _, tc := range []struct {
		title, part string
		want        time.Duration
	}{
		{"", "270101_010000_000_跨年", 6 * time.Hour},
		{"2027年1月1日01点场", "", 6 * time.Hour},
		{"2026年12月31日16点场", "251223_010000_000_错年", 15 * time.Hour},
		{"", "无时钟", 13 * time.Hour},
	} {
		s := model.StreamSession{StreamDate: "2026-12-31", Title: tc.title, Videos: []model.Video{{Parts: []model.VideoPart{{Page: 1, PartTitle: tc.part}}}}}
		if got := estimateSessionAge(&s, now); got != tc.want {
			t.Errorf("%+v age=%v", tc, got)
		}
	}
}

func TestCompletenessUsesRecordedDuration(t *testing.T) {
	policy := DefaultSyncPolicy(15)
	now := time.Date(2026, 12, 31, 0, 0, 0, 0, cstLocation)
	check := func(s *model.StreamSession, want string) {
		t.Helper()
		if got, detail := ComputeSessionCompleteness(s, now, policy); got != want {
			t.Fatalf("got %s (%s), want %s", got, detail, want)
		}
	}

	// 11 月 18 日两条官方回放与一个跨午晚场的第三方 BV，对齐后仍有 4 小时以上空档。
	s := model.StreamSession{StreamDate: "2026-11-18", Videos: []model.Video{
		{SourceType: model.SourceOfficial, Duration: 9778},
		{SourceType: model.SourceOfficial, OffsetSec: 25017, Duration: 28911},
		{SourceType: model.SourceThirdParty, Variant: model.VariantClean, Duration: 38603, Parts: []model.VideoPart{
			{Page: 1, Duration: 9754, PartTitle: "261118_112543_935_午场"},
			{Page: 2, Duration: 28849, PartTitle: "261118_182240_250_晚场"},
		}},
	}}
	check(&s, model.SessionCompletenessComplete)
	if s.Videos[2].Parts[1].StartOffset != 0 {
		t.Fatal("checking the raw session changed the stored parts")
	}
	EnrichVideoTimeline(&s.Videos[2])
	check(&s, model.SessionCompletenessComplete)
	if s.Videos[2].Duration != 25017+28849 {
		t.Fatal("checking completeness changed the playback timeline")
	}
	// 多条官方 BV 的重叠区间、不同录播组的同版备份都只计一次。
	s.Videos = append(s.Videos,
		model.Video{SourceType: model.SourceOfficial, OffsetSec: 26000, Duration: 3600},
		model.Video{SourceType: model.SourceThirdParty, Variant: model.VariantClean, OffsetSec: 500, Duration: 3600},
	)
	check(&s, model.SessionCompletenessComplete)
	// 弹幕版只有晚场，尽管结束位置一致仍然需要告警。
	s.Videos = append(s.Videos, model.Video{SourceType: model.SourceThirdParty, Variant: model.VariantDanmaku, OffsetSec: 25017, Duration: 28849})
	check(&s, model.SessionCompletenessDurationMismatch)
	s.Videos = append(s.Videos, model.Video{SourceType: model.SourceThirdParty, Variant: model.VariantDanmaku, Duration: 9754})
	check(&s, model.SessionCompletenessComplete)
}

func TestCompletenessDetectsMissingMiddlePart(t *testing.T) {
	s := model.StreamSession{StreamDate: "2026-11-18", Videos: []model.Video{
		{SourceType: model.SourceOfficial, Duration: 7200},
		{SourceType: model.SourceThirdParty, Variant: model.VariantClean, Parts: []model.VideoPart{
			{Page: 1, Duration: 2100, PartTitle: "261118_180000_000_开播"},
			{Page: 2, Duration: 3600, PartTitle: "261118_190000_000_续播"},
		}},
	}}
	policy := DefaultSyncPolicy(15)
	now := time.Date(2026, 12, 31, 0, 0, 0, 0, cstLocation)
	// 官方连续录制，纯净版缺 25 分钟，正好达到阈值。
	for _, enriched := range []bool{false, true} {
		if enriched {
			EnrichVideoTimeline(&s.Videos[1])
		}
		if got, detail := ComputeSessionCompleteness(&s, now, policy); got != model.SessionCompletenessDurationMismatch {
			t.Fatalf("enriched=%t: %s (%s)", enriched, got, detail)
		}
	}
	// 第三个版本与官方、纯净版各相差不到阈值，不能掩盖这两者之间的时长差。
	s.Videos = append(s.Videos, model.Video{SourceType: model.SourceThirdParty, Variant: model.VariantDanmaku, Duration: 6600})
	if got, detail := ComputeSessionCompleteness(&s, now, policy); got != model.SessionCompletenessDurationMismatch {
		t.Fatalf("missed short clean recording: %s (%s)", got, detail)
	}
	policy.DurationMismatchMinutes++
	if got, detail := ComputeSessionCompleteness(&s, now, policy); got != model.SessionCompletenessComplete {
		t.Fatalf("ignored configured threshold: %s (%s)", got, detail)
	}
}

func TestCompletenessIgnoresCrossDayCompilations(t *testing.T) {
	now := time.Date(2026, 12, 31, 0, 0, 0, 0, cstLocation)
	s := model.StreamSession{StreamDate: "2026-11-18", Videos: []model.Video{
		{SourceType: model.SourceOfficial, Duration: 3600},
		{SourceType: model.SourceThirdParty, Variant: model.VariantClean, StreamDate: "2026-11-18", SyncStatus: model.VideoSyncUpdating, Parts: []model.VideoPart{
			{Page: 1, Duration: 3600, PartTitle: "261118_游戏"},
			{Page: 2, Duration: 7200, PartTitle: "261122_游戏"},
		}},
	}}
	check := func(want string) {
		t.Helper()
		if got, detail := ComputeSessionCompleteness(&s, now, DefaultSyncPolicy(15)); got != want {
			t.Fatalf("got %s (%s), want %s", got, detail, want)
		}
	}
	check(model.SessionCompletenessMissingThirdParty)
	s.Videos = append(s.Videos, model.Video{SourceType: model.SourceThirdParty, Variant: model.VariantDanmaku, Duration: 3600})
	check(model.SessionCompletenessComplete)
	if s.Videos[1].Variant != model.VariantClean || coveredIntervals(s.Videos).duration(0, 10800) != 3600 {
		t.Fatal("compilation changed daily coverage or the original video slice")
	}
	s.CompletenessOverride = "force_updating"
	check(model.SessionCompletenessLiveUpdating)
}
