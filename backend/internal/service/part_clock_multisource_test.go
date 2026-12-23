package service

import (
	"reflect"
	"testing"
	"time"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
)

func TestMultiSourceVariantAndParsing7026006(t *testing.T) {
	// 1. Variant detection: default_clean defaults to clean unless title mentions 弹幕
	if got := DetectVideoVariantForVideo(model.SourceThirdParty, "【2025.03.08】黑.牢", 7026006, "default_clean"); got != model.VariantClean {
		t.Fatalf("expected clean for unmarked default_clean title, got %s", got)
	}
	if got := DetectVideoVariantForVideo(model.SourceThirdParty, "【2025.03.08】黑.牢 (弹幕版)", 7026006, "default_clean"); got != model.VariantDanmaku {
		t.Fatalf("expected danmaku for (弹幕版) default_clean title, got %s", got)
	}
	// 1957464 defaults to danmaku unless title mentions 纯净/无弹幕
	if got := DetectVideoVariantForVideo(model.SourceThirdParty, "【直播录像】【少年Pi】（直播弹幕SC内压）260406", 1957464, "default_danmaku"); got != model.VariantDanmaku {
		t.Fatalf("expected danmaku for 1957464, got %s", got)
	}
	if got := DetectVideoVariantForVideo(model.SourceThirdParty, "【直播录像】【少年Pi】260406 纯净流", 1957464, "default_danmaku"); got != model.VariantClean {
		t.Fatalf("expected clean for 1957464 纯净流, got %s", got)
	}

	// 2. CN Month/Day/Hour/Min part clock parsing + room title cleaning
	recT, roomTitle, ok := ParseRecorderPartMetaWithBaseYear("03月08日19点04分-黑牢（弹幕版）", 2025)
	if !ok {
		t.Fatalf("expected CN part clock to parse")
	}
	if recT.Format("2006-01-02 15:04:05") != "2025-03-08 19:04:00" {
		t.Fatalf("unexpected recT: %s", recT.Format("2006-01-02 15:04:05"))
	}
	if roomTitle != "黑牢" {
		t.Fatalf("expected roomTitle=黑牢, got %q", roomTitle)
	}

	// 3. Cross-year rollover & gap detection inside EnrichVideoTimeline
	v := &model.Video{
		SourceType: model.SourceThirdParty,
		OwnerMID:   7026006,
		Variant:    model.VariantClean,
		Title:      "【2024.12.31 怪猎 孤星猎人】跨年直播",
		StreamDate: "2024-12-31",
		Parts: []model.VideoPart{
			{Page: 1, PartTitle: "12月31日23点30分-跨年场", Duration: 1800},
			{Page: 2, PartTitle: "01月01日00点10分-新年加播", Duration: 1800},
		},
	}
	firstClock := EnrichVideoTimeline(v)
	if firstClock == nil || firstClock.Format("2006-01-02 15:04") != "2024-12-31 23:30" {
		t.Fatalf("unexpected firstClock: %v", firstClock)
	}
	if v.Variant != model.VariantClean {
		t.Fatalf("expected VariantClean, got %s", v.Variant)
	}
	if v.Parts[1].GapBeforeSec != 600 {
		t.Fatalf("expected 600s gap across midnight/new-year, got %d", v.Parts[1].GapBeforeSec)
	}
	if !v.Parts[1].RoomTitleChange {
		t.Fatalf("expected RoomTitleChange=true when room title changed")
	}
	if !reflect.DeepEqual(v.TitleGames, []string{"怪猎", "孤星猎人"}) {
		t.Fatalf("expected bracket hints [怪猎 孤星猎人], got %v", v.TitleGames)
	}

	// 4. Historical date inference (2016~2025)
	pub := time.Date(2016, 7, 3, 10, 0, 0, 0, chinaTZ)
	if got := InferStreamDateFromTitle("嗯。。。 2016-7-3 战神Pi凌晨3点直播的录播", pub); got != "2016-07-03" {
		t.Fatalf("expected 2016-07-03, got %s", got)
	}
	if got := InferStreamDateFromTitle("【2025.03.08】黑.牢 (弹幕版)", time.Now()); got != "2025-03-08" {
		t.Fatalf("expected 2025-03-08, got %s", got)
	}

	// 5. Default Config starts blank with zero hardcoded streamers, while BackupSourceConfig title filter works cleanly
	cfg := config.Load()
	if cfg.TargetUPMID != 0 || len(cfg.BackupSources) != 0 {
		t.Fatalf("expected blank default config, got TargetUPMID=%d backups=%d", cfg.TargetUPMID, len(cfg.BackupSources))
	}
	src7026 := config.BackupSourceConfig{
		MID:          7026006,
		TitleExclude: []string{"合集", "切片", "蛋定的海龟"},
		VariantMode:  "default_clean",
	}
	if !src7026.MatchesTitle("【2025.03.08】黑.牢 (弹幕版)") {
		t.Fatalf("expected replay title to match")
	}
	if src7026.MatchesTitle("蛋定的海龟 INSIDE 我根本不知道这是个什么游戏，真的！P1-3") {
		t.Fatalf("expected excluded keyword title to be rejected")
	}
}

func TestDetectVideoVariantWithPartsAndSingleLateOfficialOffset(t *testing.T) {
	// 1. 主标题漏写弹幕版但多数分P含「带弹幕版」自动纠正为 danmaku
	got := DetectVideoVariantWithParts(
		model.SourceThirdParty,
		"【2024.08.05 失落城堡2 模拟农场】今天和老陆玩失落城堡",
		7026006,
		"default_clean",
		[]string{
			"08月05日18点35分-今天和老陆玩失落城堡（带弹幕版）",
			"08月05日19点05分-今天和老陆玩失落城堡（带弹幕版）",
		},
	)
	if got != model.VariantDanmaku {
		t.Fatalf("expected danmaku via part majority vote, got %s", got)
	}

	// 2. 单段晚开播官方回放（缺失上半场，仅存次日 0点场）自动按第三方分P时钟与尾段时长推算精确 offset_sec
	vids := []model.Video{
		{
			ID:         1,
			SourceType: model.SourceOfficial,
			Title:      "【直播回放】星露谷 2024年5月10日0点场",
			StreamDate: "2024-05-09",
			Duration:   3600,
			OffsetSec:  0,
		},
		{
			ID:         2,
			SourceType: model.SourceThirdParty,
			Title:      "【直播录像】【少年Pi】240509（哈迪斯2、星露谷）",
			StreamDate: "2024-05-09",
			Duration:   10800,
			Parts: []model.VideoPart{
				{Page: 1, PartTitle: "240509_220000_哈一把.fin", Duration: 3600},
				{Page: 2, PartTitle: "240509_230000_哈一把.fin", Duration: 3600},
				{Page: 3, PartTitle: "240510_002500_星露谷.fin", Duration: 3600},
			},
		},
	}
	updates := RecomputeMultiOfficialOffsets(vids)
	// 22:00:00 -> 00:25:00 = 8700s（含25分钟断流空档）
	if off, ok := updates[1]; !ok || off != 8700 {
		t.Fatalf("expected official video #1 offset=8700, got ok=%v off=%v", ok, off)
	}
}
