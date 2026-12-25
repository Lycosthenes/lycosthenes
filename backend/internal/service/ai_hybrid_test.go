package service

import (
	"strings"
	"testing"

	"biliup-clip/backend/internal/model"
)

func TestSelectAnalysisVideos_SequentialThirdPartyChain(t *testing.T) {
	v1 := model.Video{
		ID:         1,
		BVID:       "BV1part1",
		SourceType: model.SourceThirdParty,
		OwnerMID:   7026006,
		OwnerName:  "少年Pi的奇妙录播",
		Variant:    "danmaku",
		Duration:   5400,
		OffsetSec:  0,
	}
	v2 := model.Video{
		ID:         2,
		BVID:       "BV1part2",
		SourceType: model.SourceThirdParty,
		OwnerMID:   7026006,
		OwnerName:  "少年Pi的奇妙录播",
		Variant:    "danmaku",
		Duration:   4800,
		OffsetSec:  5400,
	}
	otherOwner := model.Video{
		ID:         3,
		BVID:       "BV1other",
		SourceType: model.SourceThirdParty,
		OwnerMID:   999999,
		OwnerName:  "其他录播组",
		Variant:    "danmaku",
		Duration:   3600,
		OffsetSec:  10200,
	}

	got := selectAnalysisVideos([]model.Video{v2, otherOwner, v1}, "")
	if len(got) != 2 {
		t.Fatalf("expected 2 chained videos from 7026006, got %d: %+v", len(got), got)
	}
	if got[0].BVID != "BV1part1" || got[1].BVID != "BV1part2" {
		t.Fatalf("expected chronological order BV1part1 -> BV1part2, got %s -> %s", got[0].BVID, got[1].BVID)
	}

	// 重叠的第三方录播（offset 均为 0）不应被错误串联
	dup := v2
	dup.OffsetSec = 0
	gotOverlap := selectAnalysisVideos([]model.Video{v1, dup}, "")
	if len(gotOverlap) != 1 {
		t.Fatalf("overlapping third-party videos must not be chained, got %d", len(gotOverlap))
	}
}

func TestBuildPartTitleHints_CompressAndKeepMinuteSwitches(t *testing.T) {
	v := model.Video{
		BVID:      "BV1qy4y1G7dJ",
		Title:     "【8.31 明日方舟 以撒 塞尔达】",
		OffsetSec: 0,
		Parts: []model.VideoPart{
			{Page: 1, StartOffset: 0, Duration: 1800, PartTitle: "明日方舟"},
			{Page: 2, StartOffset: 1800, Duration: 1800, PartTitle: "明日方舟"},
			{Page: 3, StartOffset: 3600, Duration: 1800, PartTitle: "明日方舟 9分The Binding of Isaac: Repentance"},
			{Page: 4, StartOffset: 5400, Duration: 1800, PartTitle: "P4"}, // 无意义分P名应跳过
			{Page: 5, StartOffset: 7200, Duration: 1800, PartTitle: "录播姬标题", RoomTitle: "已有房名"},
		},
	}

	hints := buildPartTitleHints([]model.Video{v})
	if len(hints) != 2 {
		t.Fatalf("expected 2 compressed part hints, got %d: %v", len(hints), hints)
	}
	if !strings.Contains(hints[0], "P1-P2") || !strings.Contains(hints[0], "明日方舟") {
		t.Fatalf("expected P1-P2 compressed run, got: %s", hints[0])
	}
	if !strings.Contains(hints[1], "P3") || !strings.Contains(hints[1], "9分The Binding of Isaac") {
		t.Fatalf("expected P3 minute switch hint preserved, got: %s", hints[1])
	}
}

func TestAIConfig_AssistLLMConfigAndHybridCost(t *testing.T) {
	cfg := normalizeAIConfig(AIConfig{
		Provider:            AIProviderExternal,
		BaseURL:             "http://127.0.0.1:9001",
		AssistProvider:      AIProviderOpenAI,
		AssistBaseURL:       "https://api.openai.com/v1/",
		AssistAPIKey:        "sk-test-assist-123456",
		AssistModel:         "gpt-4o-mini",
		AssistMinConfidence: 68,
		AssistOnLowRes:      true,
		InputPricePer1M:     0.15,
		OutputPricePer1M:    0.60,
	})

	assistCfg, ok := cfg.AssistLLMConfig()
	if !ok {
		t.Fatalf("expected valid assist LLM config")
	}
	if assistCfg.Provider != AIProviderOpenAI || assistCfg.Model != "gpt-4o-mini" || assistCfg.BaseURL != "https://api.openai.com/v1" {
		t.Fatalf("unexpected assist config: %+v", assistCfg)
	}
	if cost := cfg.EstimateCost(1_000_000, 1_000_000); cost != 0.75 {
		t.Fatalf("expected hybrid cost 0.75, got %v", cost)
	}

	// 纯 external（未配置 assist）费用应恒为 0
	pureExt := normalizeAIConfig(AIConfig{
		Provider:         AIProviderExternal,
		BaseURL:          "http://127.0.0.1:9001",
		InputPricePer1M:  3,
		OutputPricePer1M: 15,
	})
	if pureExt.HasAssistLLM() {
		t.Fatalf("pure external should not report HasAssistLLM")
	}
	if cost := pureExt.EstimateCost(500_000, 500_000); cost != 0 {
		t.Fatalf("pure external cost should be 0, got %v", cost)
	}
}

func TestFindAssistPatchTargetsAndMerge(t *testing.T) {
	segs := []ExternalAnalyzeSegment{
		{StartTime: 0, EndTime: 3600, Kind: "game", GameID: 10, GameName: "明日方舟", Confidence: 82},
		{StartTime: 3605, EndTime: 3900, Kind: "game", GameID: 0, GameName: "未知游戏 #1（待确认）", Confidence: 50},
		{StartTime: 3905, EndTime: 3920, Kind: "game", GameID: 0, GameName: "未知游戏 #2（待确认）", Confidence: 50}, // <30s 跳过
		{StartTime: 3925, EndTime: 7200, Kind: "game", GameID: 20, GameName: "塞尔达传说：旷野之息", Confidence: 58},  // <65 触发补盲
	}

	targets := findAssistPatchTargets(segs, 65)
	if len(targets) != 2 || targets[0] != 1 || targets[1] != 3 {
		t.Fatalf("expected targets [1, 3], got %v", targets)
	}

	// 模拟 LLM 将 seg[1] 补盲为「塞尔达传说：旷野之息」，合并后应与 seg[3] 前后顺接合并（若紧邻）
	patched := []ExternalAnalyzeSegment{
		{StartTime: 0, EndTime: 3600, Kind: "game", GameID: 10, GameName: "明日方舟", Confidence: 82},
		{StartTime: 3605, EndTime: 3900, Kind: "game", GameID: 0, GameName: "塞尔达传说：旷野之息", Confidence: 90},
		{StartTime: 3925, EndTime: 7200, Kind: "game", GameID: 20, GameName: "塞尔达传说：旷野之息", Confidence: 92},
	}
	merged := mergeAdjacentExternalSegments(patched)
	if len(merged) != 2 {
		t.Fatalf("expected 2 merged segments, got %d: %+v", len(merged), merged)
	}
	if merged[1].StartTime != 3605 || merged[1].EndTime != 7200 || merged[1].GameID != 20 {
		t.Fatalf("unexpected merged segment: %+v", merged[1])
	}
}
