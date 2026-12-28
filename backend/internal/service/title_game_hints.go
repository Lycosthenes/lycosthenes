package service

import (
	"regexp"
	"strings"

	"biliup-clip/backend/internal/config"
)

var (
	// 匹配标题中所有中文/英文圆括号内容，用于提取 Cyan_Rose_Sea 标题末尾的游戏清单
	reParenGroup = regexp.MustCompile(`[（(]([^）)]+)[）)]`)

	// 匹配 7026006 标题开头方括号中的日期后游戏提示：如 `【2025.03.04 怪猎 孤星猎人】边看边刷有品位`
	reBracketDateHints = regexp.MustCompile(`【\s*20[12]\d[-./年]\d{1,2}[-./月]\d{1,2}日?\s+([^】]+)】`)
)

// ExtractTitleGameHintsWithRules 优先应用数据源自定义 game_extract_regex，再合并内置启发式游戏名线索。
func ExtractTitleGameHintsWithRules(title string, rules config.TitleRulesConfig) []string {
	var out []string
	seen := make(map[string]bool)
	add := func(h string) {
		h = strings.TrimSpace(h)
		if h == "" {
			return
		}
		key := strings.ToLower(h)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, h)
	}
	for _, h := range rules.ExtractGames(title) {
		add(h)
	}
	for _, h := range ExtractTitleGameHints(title) {
		add(h)
	}
	return out
}

// ExtractTitleGameHints 从以下两类第三方标题中提取本场游戏名提示：
// 1) Cyan_Rose_Sea 末尾圆括号：`【直播录像】【少年Pi】（直播弹幕SC内压）251222（以撒的结合、杀戮尖塔、Celeste蔚蓝）`
// 2) 7026006 开头方括号日期后：`【2025.03.04 怪猎 孤星猎人】边看边刷有品位 (弹幕版)`
func ExtractTitleGameHints(title string) []string {
	ignoreKeywords := []string{"弹幕", "纯净", "内压", "更新中", "完结", "合集", "视角", "同栖"}
	shouldIgnore := func(s string) bool {
		for _, kw := range ignoreKeywords {
			if strings.Contains(s, kw) {
				return true
			}
		}
		return false
	}

	var out []string
	seen := make(map[string]bool)
	addHint := func(raw string) {
		name := strings.TrimSpace(raw)
		if name == "" || len([]rune(name)) > 24 || shouldIgnore(name) || seen[name] {
			return
		}
		seen[name] = true
		out = append(out, name)
	}

	// 1. 解析 `【2025.03.04 怪猎 孤星猎人】`
	if bm := reBracketDateHints.FindStringSubmatch(title); len(bm) == 2 {
		parts := strings.FieldsFunc(strings.TrimSpace(bm[1]), func(r rune) bool {
			return r == ' ' || r == '\t' || r == '、' || r == '/' || r == '，' || r == ',' || r == '+'
		})
		for _, p := range parts {
			addHint(p)
		}
	}

	// 2. 解析末尾圆括号清单
	matches := reParenGroup.FindAllStringSubmatch(title, -1)
	for _, m := range matches {
		inner := strings.TrimSpace(m[1])
		if shouldIgnore(inner) {
			continue
		}
		// 仅当包含顿号 `、` 或处于最后一个括号且非纯修饰词时提取
		parts := strings.FieldsFunc(inner, func(r rune) bool {
			return r == '、' || r == '/' || r == '，'
		})
		if len(parts) >= 2 || (len(matches) >= 2 && m[0] == matches[len(matches)-1][0]) {
			for _, p := range parts {
				addHint(p)
			}
		}
	}
	return out
}
