package config

import (
	"strings"
	"testing"
	"time"
)

func TestTitleRulesValidate(t *testing.T) {
	valid := TitleRulesConfig{
		IncludeRegex:        `少年\s*pi`,
		ExcludeRegex:        `【(?:切片|精华)】`,
		CaseInsensitive:     true,
		DateRegex:           `【(?P<year>\d{4})\.(?P<month>\d{1,2})\.(?P<day>\d{1,2})(?:\s+(?P<hour>\d{1,2})点)?】`,
		VariantCleanRegex:   `纯净|无弹幕`,
		VariantDanmakuRegex: `弹幕版`,
		GameExtractRegex:    `】(?P<game>[^（(【]+)`,
		TitleCleanRegex:     `^【[^】]+】\s*`,
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("expected valid rules, got error: %v", err)
	}

	// 非法正则语法
	badSyntax := TitleRulesConfig{IncludeRegex: `[unclosed`}
	if err := badSyntax.Validate(); err == nil {
		t.Fatal("expected syntax error for unclosed regex")
	}

	// 超长正则
	tooLong := TitleRulesConfig{ExcludeRegex: strings.Repeat("a", MaxTitleRegexLen+1)}
	if err := tooLong.Validate(); err == nil {
		t.Fatal("expected length error for oversized regex")
	}

	// date_regex 缺少必需命名分组
	badDate := TitleRulesConfig{DateRegex: `(\d{4})-(\d{2})-(\d{2})`}
	if err := badDate.Validate(); err == nil {
		t.Fatal("expected error when date_regex lacks (?P<month>) and (?P<day>)")
	}
}

func TestTitleRulesEvaluateAndExtract(t *testing.T) {
	rules := TitleRulesConfig{
		IncludeRegex:        `少年\s*pi`,
		ExcludeRegex:        `【(?:切片|精华)】`,
		CaseInsensitive:     true,
		DateRegex:           `【(?P<year>\d{4})\.(?P<month>\d{1,2})\.(?P<day>\d{1,2})(?:\s+(?P<hour>\d{1,2})点)?】`,
		VariantCleanRegex:   `纯净|无弹幕`,
		VariantDanmakuRegex: `弹幕版`,
		GameExtractRegex:    `】(?P<game>[^（(【]+)`,
		TitleCleanRegex:     `^(?:【[^】]+】\s*|少年PI\s*)`,
	}

	pub := time.Date(2026, 12, 26, 2, 0, 0, 0, time.UTC)

	r1 := rules.EvaluateTitle("少年PI 【2026.12.25 20点】黑神话/杀戮尖塔 (纯净版)", "", nil, pub)
	if !r1.Included || r1.MatchedRule != "passed" {
		t.Fatalf("expected r1 included, got %+v", r1)
	}
	if r1.ExtractedDate != "2026-12-25" || r1.ExtractedHour != 20 {
		t.Fatalf("unexpected extracted date/hour: %+v", r1)
	}
	if r1.ExtractedVariant != "clean" {
		t.Fatalf("expected clean variant, got %q", r1.ExtractedVariant)
	}
	if len(r1.ExtractedGames) != 2 || r1.ExtractedGames[0] != "黑神话" || r1.ExtractedGames[1] != "杀戮尖塔" {
		t.Fatalf("unexpected extracted games: %+v", r1.ExtractedGames)
	}
	if r1.CleanedTitle != "【2026.12.25 20点】黑神话/杀戮尖塔 (纯净版)" {
		t.Fatalf("unexpected cleaned title: %q", r1.CleanedTitle)
	}

	r2 := rules.EvaluateTitle("少年Pi 【切片】名场面合集", "", nil, pub)
	if r2.Included || r2.MatchedRule != "regex_exclude" {
		t.Fatalf("expected r2 excluded by regex_exclude, got %+v", r2)
	}

	r3 := rules.EvaluateTitle("其他主播 【2026.12.25】杂谈", "", nil, pub)
	if r3.Included || r3.MatchedRule != "regex_include" {
		t.Fatalf("expected r3 excluded by regex_include, got %+v", r3)
	}
}

func TestTitleRulesCrossYearDateWithoutYearGroup(t *testing.T) {
	rules := TitleRulesConfig{
		DateRegex: `(?P<month>\d{1,2})月(?P<day>\d{1,2})日`,
	}
	janPub := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	d, h, ok := rules.ExtractDate("12月31日 跨年直播", janPub)
	if !ok || d != "2025-12-31" || h != -1 {
		t.Fatalf("expected 2025-12-31 cross-year date, got d=%q h=%d ok=%v", d, h, ok)
	}
}
