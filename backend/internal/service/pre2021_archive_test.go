package service

import (
	"testing"
	"time"

	"biliup-clip/backend/internal/model"
)

func TestInferStreamDateFromTitle_YearlessAndCrossYear(t *testing.T) {
	mustDate := func(s string) time.Time {
		tm, err := time.Parse("2006-01-02", s)
		if err != nil {
			t.Fatalf("parse %s: %v", s, err)
		}
		return tm
	}

	cases := []struct {
		name  string
		title string
		pub   string
		want  string
	}{
		{
			name:  "2018 bracket M.D normal",
			title: "【1.10 Stick Fight】和朋友乱斗",
			pub:   "2018-01-12",
			want:  "2018-01-10",
		},
		{
			name:  "2018->2019 cross-year rollback",
			title: "【12.25 EBF5 OW 爬塔 FF14 萌汉王 】",
			pub:   "2019-01-01",
			want:  "2018-12-25",
		},
		{
			name:  "2019->2020 cross-year no space after date",
			title: "【12.29明日方舟 怪物猎人世界】",
			pub:   "2020-01-02",
			want:  "2019-12-29",
		},
		{
			name:  "2020->2021 cross-year",
			title: "【12.30 鬼泣5 盗贼之海 MC 杀戮尖塔 公主连结】",
			pub:   "2021-01-04",
			want:  "2020-12-30",
		},
		{
			name:  "2018 bracket only date",
			title: "【1.27】A_Pi的手机帝国",
			pub:   "2018-01-28",
			want:  "2018-01-27",
		},
		{
			name:  "2016 full flex date still works",
			title: "嗯。。。 2016-7-3 战神Pi凌晨3点直播的录播",
			pub:   "2016-07-04",
			want:  "2016-07-03",
		},
		{
			name:  "bracket M月D日",
			title: "【1月5日 以撒】直播录像",
			pub:   "2019-01-06",
			want:  "2019-01-05",
		},
		{
			name:  "version number 1.12.2 must NOT match as date",
			title: "【1.12.2整合包】MC直播录像",
			pub:   "2019-05-10",
			want:  "2019-05-10",
		},
		{
			name:  "speed multiplier 1.5倍速 must NOT match as date",
			title: "【1.5倍速】纯享版录像",
			pub:   "2020-06-08",
			want:  "2020-06-08",
		},
		{
			name:  "version 2.0版本 must NOT match as date",
			title: "【2.0版本更新】直播录像",
			pub:   "2021-03-04",
			want:  "2021-03-04",
		},
		{
			name:  "regular 6-digit date still takes precedence",
			title: "【直播录像】【少年Pi】251027（逃离鸭科夫）",
			pub:   "2025-10-28",
			want:  "2025-10-27",
		},
		{
			name:  "game starting with 星 must NOT be rejected",
			title: "【2.8 星露谷物语 杀戮尖塔】",
			pub:   "2021-03-01",
			want:  "2021-02-08",
		},
		{
			name:  "game starting with 集 must NOT be rejected",
			title: "【4.11 集合吧！动物森友会 伊甸之路】",
			pub:   "2020-04-18",
			want:  "2020-04-11",
		},
		{
			name:  "full-width digits in bracket date",
			title: "【６.8公主连结 明日方舟 人类一败涂地】",
			pub:   "2020-06-09",
			want:  "2020-06-08",
		},
		{
			name:  "flashback 梦回2016 uses explicit nostalgic year",
			title: "【1.29 梦回2016】以撒 叁零零",
			pub:   "2018-06-03",
			want:  "2016-01-29",
		},
		{
			name:  "future release date in title must NOT override bracket stream date",
			title: "【5.10 怪物猎人 世界 】2019年9月6日",
			pub:   "2019-05-18",
			want:  "2019-05-10",
		},
		{
			name:  "unbracketed leading M.D date",
			title: "3.24，12周目之前与之后的故事",
			pub:   "2018-04-07",
			want:  "2018-03-24",
		},
		{
			name:  "explicit Chinese M月D日 anywhere in title",
			title: "pi和小伙伴们的日常3月6日",
			pub:   "2018-03-10",
			want:  "2018-03-06",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := InferStreamDateFromTitle(tc.title, mustDate(tc.pub))
			if got != tc.want {
				t.Fatalf("InferStreamDateFromTitle(%q, %s) = %s, want %s", tc.title, tc.pub, got, tc.want)
			}
		})
	}
}

func TestRecomputeMultiThirdPartyOffsets(t *testing.T) {
	t0 := time.Date(2018, 1, 13, 10, 0, 0, 0, time.UTC)

	t.Run("2018 same-day game split concatenates sequentially", func(t *testing.T) {
		vids := []model.Video{
			{ID: 1, OwnerMID: 7026006, SourceType: model.SourceThirdParty, Variant: model.VariantClean, Title: "【1.12 Stick Fight】", Duration: 3600, PubDate: t0, OffsetSec: 0},
			{ID: 2, OwnerMID: 7026006, SourceType: model.SourceThirdParty, Variant: model.VariantClean, Title: "【1.12 MC】", Duration: 5400, PubDate: t0.Add(2 * time.Hour), OffsetSec: 0},
		}
		got := RecomputeMultiThirdPartyOffsets(vids)
		if len(got) != 1 || got[2] != 3600 {
			t.Fatalf("expected video 2 offset=3600, got %+v", got)
		}
	})

	t.Run("3-video reverse chronological arrival shifts all cleanly", func(t *testing.T) {
		// 先入库了 B(0) 和 C(3000)，现在最早的 A(0) 到来造成 A/B 在 0 秒重叠
		vids := []model.Video{
			{ID: 10, OwnerMID: 7026006, SourceType: model.SourceThirdParty, Variant: model.VariantClean, Title: "【1.15 游戏C】", Duration: 2000, PubDate: t0.Add(4 * time.Hour), OffsetSec: 3000},
			{ID: 11, OwnerMID: 7026006, SourceType: model.SourceThirdParty, Variant: model.VariantClean, Title: "【1.15 游戏B】", Duration: 3000, PubDate: t0.Add(2 * time.Hour), OffsetSec: 0},
			{ID: 12, OwnerMID: 7026006, SourceType: model.SourceThirdParty, Variant: model.VariantClean, Title: "【1.15 游戏A】", Duration: 4000, PubDate: t0, OffsetSec: 0},
		}
		got := RecomputeMultiThirdPartyOffsets(vids)
		if got[11] != 4000 || got[10] != 7000 {
			t.Fatalf("expected B=4000 and C=7000, got %+v", got)
		}
	})

	t.Run("part range P1-5 sorts before P6-14 regardless of pub_date", func(t *testing.T) {
		vids := []model.Video{
			{ID: 21, OwnerMID: 7026006, SourceType: model.SourceThirdParty, Variant: model.VariantClean, Title: "【1.26 怪猎】P6-14", Duration: 6000, PubDate: t0, OffsetSec: 0},
			{ID: 22, OwnerMID: 7026006, SourceType: model.SourceThirdParty, Variant: model.VariantClean, Title: "【1.26 怪猎】P1-5", Duration: 4200, PubDate: t0.Add(10 * time.Minute), OffsetSec: 0},
		}
		got := RecomputeMultiThirdPartyOffsets(vids)
		if len(got) != 1 || got[21] != 4200 {
			t.Fatalf("expected P6-14 (id=21) offset=4200, got %+v", got)
		}
	})

	t.Run("already non-overlapping manual offsets preserved", func(t *testing.T) {
		vids := []model.Video{
			{ID: 31, OwnerMID: 7026006, SourceType: model.SourceThirdParty, Variant: model.VariantClean, Title: "【1.12 Stick Fight】", Duration: 3600, PubDate: t0, OffsetSec: 0},
			{ID: 32, OwnerMID: 7026006, SourceType: model.SourceThirdParty, Variant: model.VariantClean, Title: "【1.12 MC】", Duration: 5400, PubDate: t0.Add(2 * time.Hour), OffsetSec: 4500},
		}
		if got := RecomputeMultiThirdPartyOffsets(vids); len(got) != 0 {
			t.Fatalf("expected manual non-overlapping offsets untouched, got %+v", got)
		}
	})

	t.Run("duplicate re-upload with identical title skipped", func(t *testing.T) {
		vids := []model.Video{
			{ID: 41, OwnerMID: 7026006, SourceType: model.SourceThirdParty, Variant: model.VariantClean, Title: "【2024.08.05 失落城堡2】今天和老陆玩", Duration: 29836, PubDate: t0, OffsetSec: 0},
			{ID: 42, OwnerMID: 7026006, SourceType: model.SourceThirdParty, Variant: model.VariantClean, Title: "【2024.08.05 失落城堡2】今天和老陆玩", Duration: 29844, PubDate: t0.Add(time.Hour), OffsetSec: 0},
		}
		if got := RecomputeMultiThirdPartyOffsets(vids); len(got) != 0 {
			t.Fatalf("expected duplicate re-uploads skipped, got %+v", got)
		}
	})

	t.Run("session with official replay skipped", func(t *testing.T) {
		vids := []model.Video{
			{ID: 50, OwnerMID: 13046, SourceType: model.SourceOfficial, Variant: model.VariantOfficial, Title: "官方回放", Duration: 30000, PubDate: t0},
			{ID: 51, OwnerMID: 7026006, SourceType: model.SourceThirdParty, Variant: model.VariantClean, Title: "全天", Duration: 30000, PubDate: t0},
			{ID: 52, OwnerMID: 7026006, SourceType: model.SourceThirdParty, Variant: model.VariantClean, Title: "上午片段", Duration: 9000, PubDate: t0.Add(time.Hour)},
		}
		if got := RecomputeMultiThirdPartyOffsets(vids); len(got) != 0 {
			t.Fatalf("expected session with official skipped, got %+v", got)
		}
	})

	t.Run("cross-owner superset guard prevents concatenating full-day + subset", func(t *testing.T) {
		vids := []model.Video{
			{ID: 60, OwnerMID: 1957464, SourceType: model.SourceThirdParty, Variant: model.VariantDanmaku, Title: "全天录像", Duration: 36000, PubDate: t0},
			{ID: 61, OwnerMID: 7026006, SourceType: model.SourceThirdParty, Variant: model.VariantClean, Title: "全天录像", Duration: 36000, PubDate: t0},
			{ID: 62, OwnerMID: 7026006, SourceType: model.SourceThirdParty, Variant: model.VariantClean, Title: "上午场节选", Duration: 12000, PubDate: t0.Add(time.Hour)},
		}
		if got := RecomputeMultiThirdPartyOffsets(vids); len(got) != 0 {
			t.Fatalf("expected cross-owner superset guard to skip, got %+v", got)
		}
	})
}

func TestComputeSessionCompleteness_HistoricalArchive(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	policy := DefaultSyncPolicy(0)

	t.Run("pre-2021-09-02 third-party only is historical_archive", func(t *testing.T) {
		sess := &model.StreamSession{
			StreamDate: "2021-09-01",
			Videos: []model.Video{
				{SourceType: model.SourceThirdParty, Variant: model.VariantClean, SyncStatus: model.VideoSyncSettled, Duration: 14400, PubDate: time.Date(2021, 9, 2, 0, 0, 0, 0, time.UTC)},
			},
		}
		status, _ := ComputeSessionCompleteness(sess, now, policy)
		if status != model.SessionCompletenessHistoricalArchive {
			t.Fatalf("expected %s, got %s", model.SessionCompletenessHistoricalArchive, status)
		}
	})

	t.Run("on-or-after 2021-09-02 third-party only remains missing_official", func(t *testing.T) {
		sess := &model.StreamSession{
			StreamDate: "2021-09-02",
			Videos: []model.Video{
				{SourceType: model.SourceThirdParty, Variant: model.VariantClean, SyncStatus: model.VideoSyncSettled, Duration: 14400, PubDate: time.Date(2021, 9, 3, 0, 0, 0, 0, time.UTC)},
			},
		}
		status, _ := ComputeSessionCompleteness(sess, now, policy)
		if status != model.SessionCompletenessMissingOfficial {
			t.Fatalf("expected %s, got %s", model.SessionCompletenessMissingOfficial, status)
		}
	})
}
