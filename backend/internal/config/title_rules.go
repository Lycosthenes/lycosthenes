package config

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const MaxTitleRegexLen = 256

// TitleRulesConfig 描述单个数据源（官方或第三方）的标题正则筛选与结构化信息提取规则。
// 所有字段均可选；留空时保持原有关键词筛选与启发式解析逻辑，完全向后兼容。
type TitleRulesConfig struct {
	IncludeRegex        string `json:"include_regex,omitempty"`         // 命中才收录（Go RE2）
	ExcludeRegex        string `json:"exclude_regex,omitempty"`         // 命中即排除（Go RE2）
	CaseInsensitive     bool   `json:"case_insensitive,omitempty"`      // 统一大小写不敏感开关（兼顾 Go 与 JS）
	DateRegex           string `json:"date_regex,omitempty"`            // 命名分组 (?P<year>\d{4}) (?P<month>\d{1,2}) (?P<day>\d{1,2}) [可选 (?P<hour>\d{1,2})]
	VariantCleanRegex   string `json:"variant_clean_regex,omitempty"`   // 命中判为纯净/无弹幕版
	VariantDanmakuRegex string `json:"variant_danmaku_regex,omitempty"` // 命中判为弹幕版
	GameExtractRegex    string `json:"game_extract_regex,omitempty"`    // 提取标题中的游戏名提示，优先读取 (?P<game>...) 或第 1 分组
	TitleCleanRegex     string `json:"title_clean_regex,omitempty"`     // 清洗掉匹配到的固定前后缀噪点
}

// TitleEvalResult 描述单条视频标题在规则下的筛选判定与结构化提取结果。
type TitleEvalResult struct {
	Included         bool     `json:"included"`
	MatchedRule      string   `json:"matched_rule"` // "passed" | "keyword_include" | "keyword_exclude" | "regex_include" | "regex_exclude"
	Reason           string   `json:"reason"`
	ExtractedDate    string   `json:"extracted_date,omitempty"`
	ExtractedHour    int      `json:"extracted_hour"`
	ExtractedVariant string   `json:"extracted_variant,omitempty"`
	ExtractedGames   []string `json:"extracted_games,omitempty"`
	CleanedTitle     string   `json:"cleaned_title,omitempty"`
}

// CompiledTitleRules 缓存编译后的正则表达式，避免在全量同步/对账热路径重复编译。
type CompiledTitleRules struct {
	includeRe        *regexp.Regexp
	excludeRe        *regexp.Regexp
	dateRe           *regexp.Regexp
	variantCleanRe   *regexp.Regexp
	variantDanmakuRe *regexp.Regexp
	gameExtractRe    *regexp.Regexp
	titleCleanRe     *regexp.Regexp
}

var compiledTitleRulesCache sync.Map // map[TitleRulesConfig]*CompiledTitleRules

// Normalize 去除各正则字段首尾空白。
func (r TitleRulesConfig) Normalize() TitleRulesConfig {
	r.IncludeRegex = strings.TrimSpace(r.IncludeRegex)
	r.ExcludeRegex = strings.TrimSpace(r.ExcludeRegex)
	r.DateRegex = strings.TrimSpace(r.DateRegex)
	r.VariantCleanRegex = strings.TrimSpace(r.VariantCleanRegex)
	r.VariantDanmakuRegex = strings.TrimSpace(r.VariantDanmakuRegex)
	r.GameExtractRegex = strings.TrimSpace(r.GameExtractRegex)
	r.TitleCleanRegex = strings.TrimSpace(r.TitleCleanRegex)
	return r
}

// IsEmpty 判断是否未配置任何正则规则。
func (r TitleRulesConfig) IsEmpty() bool {
	n := r.Normalize()
	return n.IncludeRegex == "" &&
		n.ExcludeRegex == "" &&
		n.DateRegex == "" &&
		n.VariantCleanRegex == "" &&
		n.VariantDanmakuRegex == "" &&
		n.GameExtractRegex == "" &&
		n.TitleCleanRegex == ""
}

// FilterOnly 返回仅包含筛选字段的副本（用于公开 /api/v1/site/info 给前端/油猴匹配）。
func (r TitleRulesConfig) FilterOnly() TitleRulesConfig {
	n := r.Normalize()
	return TitleRulesConfig{
		IncludeRegex:    n.IncludeRegex,
		ExcludeRegex:    n.ExcludeRegex,
		CaseInsensitive: n.CaseInsensitive,
	}
}

func compileOneTitleRegex(fieldName, pattern string, caseInsensitive bool) (*regexp.Regexp, error) {
	p := strings.TrimSpace(pattern)
	if p == "" {
		return nil, nil
	}
	if len(p) > MaxTitleRegexLen {
		return nil, fmt.Errorf("%s 长度超过 %d 字符上限", fieldName, MaxTitleRegexLen)
	}
	if caseInsensitive && !strings.HasPrefix(p, "(?i)") && !strings.HasPrefix(p, "(?i:") {
		p = "(?i)" + p
	}
	re, err := regexp.Compile(p)
	if err != nil {
		return nil, fmt.Errorf("%s 正则语法错误: %w", fieldName, err)
	}
	return re, nil
}

// Compile 校验并编译全部正则字段。
func (r TitleRulesConfig) Compile() (*CompiledTitleRules, error) {
	n := r.Normalize()
	if n.IsEmpty() {
		return &CompiledTitleRules{}, nil
	}
	var out CompiledTitleRules
	var err error
	if out.includeRe, err = compileOneTitleRegex("include_regex", n.IncludeRegex, n.CaseInsensitive); err != nil {
		return nil, err
	}
	if out.excludeRe, err = compileOneTitleRegex("exclude_regex", n.ExcludeRegex, n.CaseInsensitive); err != nil {
		return nil, err
	}
	if out.dateRe, err = compileOneTitleRegex("date_regex", n.DateRegex, n.CaseInsensitive); err != nil {
		return nil, err
	}
	if out.dateRe != nil {
		hasMonth := out.dateRe.SubexpIndex("month") >= 0
		hasDay := out.dateRe.SubexpIndex("day") >= 0
		if !hasMonth || !hasDay {
			return nil, fmt.Errorf("date_regex 必须包含命名分组 (?P<month>...) 和 (?P<day>...)（可选 (?P<year>...)、(?P<hour>...)）")
		}
	}
	if out.variantCleanRe, err = compileOneTitleRegex("variant_clean_regex", n.VariantCleanRegex, n.CaseInsensitive); err != nil {
		return nil, err
	}
	if out.variantDanmakuRe, err = compileOneTitleRegex("variant_danmaku_regex", n.VariantDanmakuRegex, n.CaseInsensitive); err != nil {
		return nil, err
	}
	if out.gameExtractRe, err = compileOneTitleRegex("game_extract_regex", n.GameExtractRegex, n.CaseInsensitive); err != nil {
		return nil, err
	}
	if out.titleCleanRe, err = compileOneTitleRegex("title_clean_regex", n.TitleCleanRegex, n.CaseInsensitive); err != nil {
		return nil, err
	}
	return &out, nil
}

// Validate 校验规则合法性，供管理后台保存接口与预览接口调用。
func (r TitleRulesConfig) Validate() error {
	_, err := r.Compile()
	return err
}

func (r TitleRulesConfig) cachedCompiled() *CompiledTitleRules {
	n := r.Normalize()
	if n.IsEmpty() {
		return nil
	}
	if cached, ok := compiledTitleRulesCache.Load(n); ok {
		return cached.(*CompiledTitleRules)
	}
	compiled, err := n.Compile()
	if err != nil {
		return nil
	}
	compiledTitleRulesCache.Store(n, compiled)
	return compiled
}

// Matches 检查标题是否通过 include_regex 与 exclude_regex 筛选。
func (r TitleRulesConfig) Matches(title string) bool {
	c := r.cachedCompiled()
	if c == nil {
		return true
	}
	if c.includeRe != nil && !c.includeRe.MatchString(title) {
		return false
	}
	if c.excludeRe != nil && c.excludeRe.MatchString(title) {
		return false
	}
	return true
}

// ExtractDate 使用 date_regex 提取 YYYY-MM-DD（若省略 year 分组则基于 pubTime 自动推断年份）与可选 hour。
func (r TitleRulesConfig) ExtractDate(title string, pubTime time.Time) (dateStr string, hour int, ok bool) {
	hour = -1
	c := r.cachedCompiled()
	if c == nil || c.dateRe == nil {
		return "", -1, false
	}
	m := c.dateRe.FindStringSubmatch(title)
	if len(m) == 0 {
		return "", -1, false
	}
	monthIdx := c.dateRe.SubexpIndex("month")
	dayIdx := c.dateRe.SubexpIndex("day")
	if monthIdx <= 0 || dayIdx <= 0 || monthIdx >= len(m) || dayIdx >= len(m) {
		return "", -1, false
	}
	month, errM := strconv.Atoi(strings.TrimSpace(m[monthIdx]))
	day, errD := strconv.Atoi(strings.TrimSpace(m[dayIdx]))
	if errM != nil || errD != nil || month < 1 || month > 12 || day < 1 || day > 31 {
		return "", -1, false
	}

	year := 0
	if yearIdx := c.dateRe.SubexpIndex("year"); yearIdx > 0 && yearIdx < len(m) {
		rawY := strings.TrimSpace(m[yearIdx])
		if y, err := strconv.Atoi(rawY); err == nil {
			if len(rawY) == 2 {
				y += 2000
			}
			year = y
		}
	}
	if year == 0 {
		if pubTime.IsZero() {
			year = time.Now().Year()
		} else {
			year = pubTime.Year()
			// 跨年补发：例如 1 月投稿 12 月录播
			if month == 12 && pubTime.Month() == time.January {
				year--
			}
		}
	}
	if year < 2010 || year > 2099 {
		return "", -1, false
	}

	if hourIdx := c.dateRe.SubexpIndex("hour"); hourIdx > 0 && hourIdx < len(m) {
		if h, err := strconv.Atoi(strings.TrimSpace(m[hourIdx])); err == nil && h >= 0 && h <= 23 {
			hour = h
		}
	}
	return fmt.Sprintf("%04d-%02d-%02d", year, month, day), hour, true
}

// ExtractVariant 使用变体正则识别 "clean" 或 "danmaku"，未命中返回空字符串。
func (r TitleRulesConfig) ExtractVariant(title string) string {
	c := r.cachedCompiled()
	if c == nil {
		return ""
	}
	if c.variantCleanRe != nil && c.variantCleanRe.MatchString(title) {
		return "clean"
	}
	if c.variantDanmakuRe != nil && c.variantDanmakuRe.MatchString(title) {
		return "danmaku"
	}
	return ""
}

// ExtractGames 使用 game_extract_regex 提取标题中的游戏线索，支持多个匹配及常见分隔符拆分。
func (r TitleRulesConfig) ExtractGames(title string) []string {
	c := r.cachedCompiled()
	if c == nil || c.gameExtractRe == nil {
		return nil
	}
	matches := c.gameExtractRe.FindAllStringSubmatch(title, -1)
	if len(matches) == 0 {
		return nil
	}
	gameIdx := c.gameExtractRe.SubexpIndex("game")
	seen := make(map[string]struct{})
	out := make([]string, 0, len(matches))

	addToken := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		parts := strings.FieldsFunc(raw, func(ch rune) bool {
			return ch == '/' || ch == '|' || ch == '+' || ch == '、' || ch == '，' || ch == ',' || ch == '｜'
		})
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			key := strings.ToLower(p)
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, p)
		}
	}

	for _, m := range matches {
		if gameIdx > 0 && gameIdx < len(m) {
			addToken(m[gameIdx])
		} else if len(m) > 1 {
			addToken(m[1])
		} else if len(m) > 0 {
			addToken(m[0])
		}
	}
	return out
}

var reMultiSpaceClean = regexp.MustCompile(`\s{2,}`)

// CleanTitle 使用 title_clean_regex 去除标题中的固定模板噪点，若清洗后为空则回退原标题。
func (r TitleRulesConfig) CleanTitle(title string) string {
	c := r.cachedCompiled()
	if c == nil || c.titleCleanRe == nil {
		return ""
	}
	cleaned := c.titleCleanRe.ReplaceAllString(title, " ")
	cleaned = strings.TrimSpace(reMultiSpaceClean.ReplaceAllString(cleaned, " "))
	cleaned = strings.Trim(cleaned, "-_|/·•—–:： ")
	if cleaned == "" || cleaned == strings.TrimSpace(title) {
		return ""
	}
	return cleaned
}

// EvaluateTitle 执行完整的筛选判定与结构化信息提取，供管理后台正则沙盒预览使用。
func (r TitleRulesConfig) EvaluateTitle(title string, keywordInclude string, keywordExclude []string, pubTime time.Time) TitleEvalResult {
	res := TitleEvalResult{
		Included:      true,
		MatchedRule:   "passed",
		Reason:        "通过全部筛选规则",
		ExtractedHour: -1,
	}

	if kw := strings.TrimSpace(keywordInclude); kw != "" {
		if !strings.Contains(title, kw) {
			res.Included = false
			res.MatchedRule = "keyword_include"
			res.Reason = "未包含关键词: " + kw
		}
	}
	if res.Included {
		for _, ex := range keywordExclude {
			ex = strings.TrimSpace(ex)
			if ex != "" && strings.Contains(title, ex) {
				res.Included = false
				res.MatchedRule = "keyword_exclude"
				res.Reason = "命中排除关键词: " + ex
				break
			}
		}
	}

	c := r.cachedCompiled()
	if res.Included && c != nil {
		if c.includeRe != nil && !c.includeRe.MatchString(title) {
			res.Included = false
			res.MatchedRule = "regex_include"
			res.Reason = "未命中包含正则"
		} else if c.excludeRe != nil && c.excludeRe.MatchString(title) {
			res.Included = false
			res.MatchedRule = "regex_exclude"
			res.Reason = "命中排除正则"
		}
	}

	if d, h, ok := r.ExtractDate(title, pubTime); ok {
		res.ExtractedDate = d
		res.ExtractedHour = h
	}
	res.ExtractedVariant = r.ExtractVariant(title)
	res.ExtractedGames = r.ExtractGames(title)
	res.CleanedTitle = r.CleanTitle(title)
	return res
}
