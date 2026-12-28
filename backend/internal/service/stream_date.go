package service

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/bilibili"
)

var (
	reFullDateSync        = regexp.MustCompile(`(20[12][0-9])[-./年\s]?(0[1-9]|1[0-2])[-./月\s]?(0[1-9]|[12][0-9]|3[01])`)
	reFlexDateSync        = regexp.MustCompile(`(20[12][0-9])[-./年](\d{1,2})[-./月](\d{1,2})(?:日|[^\d]|$)`)
	reShortDateSync       = regexp.MustCompile(`(?:^|[^\dA-Za-z])(1[6-9]|2[0-9])(0[1-9]|1[0-2])(0[1-9]|[12][0-9]|3[01])(?:$|[^\dA-Za-z])`)
	reBracketMonthDaySync = regexp.MustCompile(`(?:【|\[)\s*(1[0-2]|0?[1-9])\s*(?:\.|月)\s*(3[01]|[12][0-9]|0?[1-9])(?:日)?`)
	reLeadingMonthDaySync = regexp.MustCompile(`^\s*(1[0-2]|0?[1-9])\s*(?:\.|月)\s*(3[01]|[12][0-9]|0?[1-9])(?:日)?`)
	reCnMonthDaySync      = regexp.MustCompile(`(1[0-2]|0?[1-9])月(3[01]|[12][0-9]|0?[1-9])日`)
	reFlashbackYearSync   = regexp.MustCompile(`梦回\s*(201[4-9]|202[0-9])`)
)

// normalizeFullWidthDigits 将标题中偶发的全角数字与全角点转为半角（如【６.8公主连结】->【6.8公主连结】）
func normalizeFullWidthDigits(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r >= '０' && r <= '９':
			b.WriteRune('0' + (r - '０'))
		case r == '．':
			b.WriteRune('.')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// isNonDateUnitSuffix 过滤【1.12.2】【1.5倍速】【2.0版本】等紧跟版本号或量词后缀的伪日期；
// 注意不可裁剪前导空格，也不能把常见游戏首字（如「星」露谷物语、「集」合吧！动物森友会）加入黑名单。
func isNonDateUnitSuffix(tail string) bool {
	if tail == "" {
		return false
	}
	if tail[0] == '.' || (tail[0] >= '0' && tail[0] <= '9') {
		return true
	}
	lower := strings.ToLower(tail)
	for _, bad := range []string{"倍", "版", "小时", "分钟", "gb", "mb", "kb", "hz", "fps"} {
		if strings.HasPrefix(lower, bad) {
			return true
		}
	}
	return false
}

// resolveYearlessMonthDay 结合发稿时间（以及标题中如「梦回2016」的显式年份）推导无年份月日对应的真实年份
func resolveYearlessMonthDay(normTitle, mm, dd string, pubTime time.Time) (string, bool) {
	if fm := reFlashbackYearSync.FindStringSubmatch(normTitle); len(fm) == 2 {
		cand := fmt.Sprintf("%s-%s-%s", fm[1], mm, dd)
		if _, err := time.Parse("2006-01-02", cand); err == nil {
			return cand, true
		}
	}
	if pubTime.IsZero() {
		return "", false
	}
	pubDay := time.Date(pubTime.Year(), pubTime.Month(), pubTime.Day(), 0, 0, 0, 0, time.UTC)
	for _, year := range []int{pubTime.Year(), pubTime.Year() - 1} {
		cand := fmt.Sprintf("%04d-%s-%s", year, mm, dd)
		t, err := time.Parse("2006-01-02", cand)
		if err != nil {
			continue
		}
		if !t.After(pubDay.AddDate(0, 0, 7)) {
			return cand, true
		}
	}
	return "", false
}

// InferStreamDateFromTitle 从标题智能提取直播日期（支持：
// "261218" -> "2026-12-18"、"2021年9月2日" -> "2021-09-02"、
// 以及早期 7026006 无年份格式 "【12.25 EBF5】"/"【6.25 梦回2016】"/"3.24，..." 结合 pubTime 自动跨年回推）
func InferStreamDateFromTitle(title string, pubTime time.Time) string {
	normTitle := normalizeFullWidthDigits(title)
	notFuture := func(t time.Time) bool {
		if pubTime.IsZero() {
			return true
		}
		pubDay := time.Date(pubTime.Year(), pubTime.Month(), pubTime.Day(), 0, 0, 0, 0, time.UTC)
		return !t.After(pubDay.AddDate(0, 0, 14))
	}

	if m := reFullDateSync.FindStringSubmatch(normTitle); len(m) == 4 {
		candidate := fmt.Sprintf("%s-%s-%s", m[1], m[2], m[3])
		if t, err := time.Parse("2006-01-02", candidate); err == nil && notFuture(t) {
			return candidate
		}
	}
	if m := reFlexDateSync.FindStringSubmatch(normTitle); len(m) == 4 {
		candidate := fmt.Sprintf("%s-%s-%s", m[1], pad2(m[2]), pad2(m[3]))
		if t, err := time.Parse("2006-01-02", candidate); err == nil && notFuture(t) {
			return candidate
		}
	}
	if m := reShortDateSync.FindStringSubmatch(normTitle); len(m) == 4 {
		candidate := fmt.Sprintf("20%s-%s-%s", m[1], m[2], m[3])
		if t, err := time.Parse("2006-01-02", candidate); err == nil && notFuture(t) {
			return candidate
		}
	}
	// 无年份括号月日格式：【1.10 Stick Fight】、【12.25 EBF5 ...】、【６.8公主连结】、【6.25 梦回2016】
	for _, re := range []*regexp.Regexp{reBracketMonthDaySync, reLeadingMonthDaySync} {
		if idx := re.FindStringSubmatchIndex(normTitle); len(idx) == 6 {
			tail := normTitle[idx[1]:]
			if !isNonDateUnitSuffix(tail) {
				if cand, ok := resolveYearlessMonthDay(normTitle, pad2(normTitle[idx[2]:idx[3]]), pad2(normTitle[idx[4]:idx[5]]), pubTime); ok {
					return cand
				}
			}
		}
	}
	// 标题任意位置的显式中文月日（如 "pi和小伙伴们的日常3月6日"）
	if m := reCnMonthDaySync.FindStringSubmatch(normTitle); len(m) == 3 {
		if cand, ok := resolveYearlessMonthDay(normTitle, pad2(m[1]), pad2(m[2]), pubTime); ok {
			return cand
		}
	}
	return pubTime.Format("2006-01-02")
}

// findContiguousOldestOfficialDate 计算当前已收录官方回放连续时间窗口内最早的一天日期
// 自动忽略跨度超过 60 天的孤立早期测试场次（如去年手动导入的一条视频），确保第三方补齐范围精准且不浪费翻页
func (s *StreamSyncService) findContiguousOldestOfficialDate() (string, error) {
	var dates []string
	if err := s.db.Model(&model.Video{}).
		Where("source_type = ? AND stream_date != ''", model.SourceOfficial).
		Distinct("stream_date").
		Pluck("stream_date", &dates).Error; err != nil {
		return "", fmt.Errorf("查询最早官方回放日期: %w", err)
	}
	if len(dates) == 0 {
		return "", nil
	}
	sort.Slice(dates, func(i, j int) bool { return dates[i] > dates[j] })

	oldest := dates[0]
	prevT, err := time.Parse("2006-01-02", oldest)
	if err != nil {
		return oldest, nil
	}
	for i := 1; i < len(dates); i++ {
		curT, err := time.Parse("2006-01-02", dates[i])
		if err != nil {
			continue
		}
		if prevT.Sub(curT) > 60*24*time.Hour {
			break
		}
		oldest = dates[i]
		prevT = curT
	}
	return oldest, nil
}

// inferViewItemDate 从 medialist 列表项推断真实直播日期（优先用分P录制时钟，其次用标题日期，兜底 pubdate）
func inferViewItemDate(item *bilibili.VideoViewData) string {
	if item == nil {
		return ""
	}
	pubTime := time.Unix(item.PubDate, 0)
	titleDate := InferStreamDateFromTitle(item.Title, pubTime)
	if len(item.Pages) > 0 {
		baseYear := inferBaseYearForVideo(titleDate, pubTime)
		if recT, _, ok := ParseRecorderPartMetaWithBaseYear(item.Pages[0].Part, baseYear); ok {
			return recT.Format("2006-01-02")
		}
	}
	return titleDate
}

func dateMinusDays(dateStr string, days int) string {
	t, err := time.Parse("2006-01-02", dateStr)
	if err != nil {
		return dateStr
	}
	return t.AddDate(0, 0, -days).Format("2006-01-02")
}

func inferBaseYearForVideo(streamDate string, pubDate time.Time) int {
	if len(streamDate) >= 4 {
		y := 0
		if _, err := fmt.Sscanf(streamDate[:4], "%d", &y); err == nil && y >= 2015 && y <= 2035 {
			return y
		}
	}
	if !pubDate.IsZero() {
		return pubDate.In(chinaTZ).Year()
	}
	return 0
}

// NormalizeBroadcastDate 将跨零点凌晨（00:00~05:59）断播续播产生的回放归一化到所属「直播日」（前一天）：
// - 例：`2026年12月16日01点场` 实际是 `2026-12-15` 晚间开播、跨零点断流后重连的续播，应归入 `2026-12-15`。
// - 同理，若第三方录播首P精确时间为凌晨 00:00~05:59 且标题未显式指向前一日，也归一化到前一天。
func NormalizeBroadcastDate(streamDate, title string, firstPartClock time.Time, hasPartClock bool) string {
	if offT, ok := ParseOfficialTitleApproxStart(title); ok {
		if offT.Hour() >= 0 && offT.Hour() <= 5 {
			return offT.AddDate(0, 0, -1).Format("2006-01-02")
		}
		return offT.Format("2006-01-02")
	}
	if hasPartClock && firstPartClock.Hour() >= 0 && firstPartClock.Hour() <= 5 {
		partDay := firstPartClock.Format("2006-01-02")
		if streamDate == "" || streamDate == partDay {
			return firstPartClock.AddDate(0, 0, -1).Format("2006-01-02")
		}
	}
	return streamDate
}

// 只有所有视频的直播日都需要调整时才改动场次日期。
func sessionBroadcastDate(sess *model.StreamSession) string {
	targetDate := sess.StreamDate
	for _, v := range sess.Videos {
		var firstClock time.Time
		var hasClock bool
		if len(v.Parts) > 0 {
			firstClock, _, hasClock = ParseRecorderPartMetaWithBaseYear(v.Parts[0].PartTitle, inferBaseYearForVideo(v.StreamDate, v.PubDate))
		}
		targetDate = NormalizeBroadcastDate(sess.StreamDate, v.Title, firstClock, hasClock)
		if targetDate == sess.StreamDate {
			break
		}
	}
	return targetDate
}
