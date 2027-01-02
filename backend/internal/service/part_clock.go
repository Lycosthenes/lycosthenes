package service

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"
)

var (
	// 匹配 Cyan_Rose_Sea 录播姬分P名格式：
	// 示例1: 261218_173611_024_刷一会等选人大会
	// 示例2: 251222_172205_该玩年度肉鸽了-弹幕版
	reLegacyClock  = regexp.MustCompile(`^20([0-9]{2})_([0-9]{2})_([0-9]{2})_([0-9]{6})_(.*)$`)
	reRecorderPart = regexp.MustCompile(`^(\d{2})(\d{2})(\d{2})_(\d{2})(\d{2})(\d{2})(?:_\d{1,3})?_(.*)$`)

	// 匹配 少年Pi的奇妙录播 (7026006) 分P名格式：
	// 示例1: 03月08日19点04分-黑牢（弹幕版）
	// 示例2: 03月08日19点04分-黑牢
	reCNMonthDayClock = regexp.MustCompile(`^(\d{1,2})月(\d{1,2})日(\d{1,2})点(\d{1,2})分(?:[-_\s]*(.*))?$`)

	// 匹配主播官方回放标题中的日期与场次小时：2026年12月17日19点场
	reOfficialTitleClock = regexp.MustCompile(`(20[12]\d)年(\d{1,2})月(\d{1,2})日(\d{1,2})点场`)

	chinaTZ = time.FixedZone("CST", 8*3600)
)

func cleanRoomTitleSuffix(raw string) string {
	rt := strings.TrimSpace(raw)
	for _, suf := range []string{"-弹幕版", "-纯净版", "（带弹幕版）", "（弹幕版）", "(弹幕版)", "（纯净版）", "(纯净版)"} {
		rt = strings.TrimSuffix(rt, suf)
	}
	return strings.TrimSpace(rt)
}

// ParseRecorderPartMeta 解析第三方录播分P标题中的精确北京时间与当时直播间标题（兼容 YYMMDD_HHMMSS 格式）
func ParseRecorderPartMeta(partTitle string) (recTime time.Time, roomTitle string, ok bool) {
	return ParseRecorderPartMetaWithBaseYear(partTitle, 0)
}

// ParseRecorderPartMetaWithBaseYear 同时支持：
// 1) YYMMDD_HHMMSS_房间标题（Cyan_Rose_Sea，精确到秒，自带年份）
// 2) MM月DD日HH点mm分-房间标题（7026006 少年Pi的奇妙录播，精确到分，结合 baseYear 补全）
func ParseRecorderPartMetaWithBaseYear(partTitle string, baseYear int) (recTime time.Time, roomTitle string, ok bool) {
	trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(partTitle), "备份"))
	if m := reLegacyClock.FindStringSubmatch(trimmed); m != nil {
		trimmed = m[1] + m[2] + m[3] + "_" + m[4] + "_" + m[5]
	}
	if m := reRecorderPart.FindStringSubmatch(trimmed); len(m) == 8 {
		tsStr := fmt.Sprintf("20%s-%s-%s %s:%s:%s", m[1], m[2], m[3], m[4], m[5], m[6])
		t, err := time.ParseInLocation("2006-01-02 15:04:05", tsStr, chinaTZ)
		if err != nil {
			return time.Time{}, "", false
		}
		return t, cleanRoomTitleSuffix(m[7]), true
	}
	if baseYear >= 2015 && baseYear <= 2035 {
		if m := reCNMonthDayClock.FindStringSubmatch(trimmed); len(m) == 6 {
			tsStr := fmt.Sprintf("%04d-%s-%s %s:%s:00", baseYear, pad2(m[1]), pad2(m[2]), pad2(m[3]), pad2(m[4]))
			t, err := time.ParseInLocation("2006-01-02 15:04:05", tsStr, chinaTZ)
			if err != nil {
				return time.Time{}, "", false
			}
			return t, cleanRoomTitleSuffix(m[5]), true
		}
	}
	return time.Time{}, "", false
}

// ParseOfficialTitleApproxStart 解析官方回放标题如“2025年12月25日19点场”的大致开播时间，作为视觉精配的搜索先验
func ParseOfficialTitleApproxStart(title string) (time.Time, bool) {
	m := reOfficialTitleClock.FindStringSubmatch(title)
	if len(m) != 5 {
		return time.Time{}, false
	}
	tsStr := fmt.Sprintf("%s-%02s-%02s %02s:00:00", m[1], pad2(m[2]), pad2(m[3]), pad2(m[4]))
	t, err := time.ParseInLocation("2006-01-02 15:04:05", tsStr, chinaTZ)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func pad2(s string) string {
	if len(s) == 1 {
		return "0" + s
	}
	return s
}

func partRank(p model.VideoPart) int {
	if p.TimelineOrder > 0 {
		return p.TimelineOrder
	}
	return p.Page
}

// timelinePartsForVideo 保留站内真实 Page/CID，避免在浅拷贝上排序、过滤时修改原始记录。
func timelinePartsForVideo(v *model.Video) []model.VideoPart {
	parts := v.Parts
	if len(parts) == 0 {
		return parts
	}
	adjusted := false
	out := make([]model.VideoPart, 0, len(parts))
	for _, p := range parts {
		if p.TimelineOrder != 0 || p.ClockTitle != "" {
			adjusted = true
		}
		if p.TimelineOrder >= 0 {
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := partRank(out[i]), partRank(out[j])
		if a != b {
			return a < b
		}
		return out[i].Page < out[j].Page
	})
	if !adjusted && v.SourceType != model.SourceOfficial {
		out = collapsePairedEditions(out)
		out = collapseClockBackups(out, inferBaseYearForVideo(v.StreamDate, v.PubDate))
		orderRecorderParts(out)
	}
	return out
}

func recorderClock(p model.VideoPart, year int) (time.Time, string, bool) {
	title := p.PartTitle
	if p.ClockTitle != "" {
		title = p.ClockTitle
	}
	return ParseRecorderPartMetaWithBaseYear(title, year)
}

// EnrichVideoTimeline 根据有效分 P 累计时长。首个可靠时钟向前推算时间原点，
// 未带时钟的 P 仍占用时长。只在真实起点比累计终点晚 20 秒以上时插入空档。
func EnrichVideoTimeline(v *model.Video) *time.Time {
	if v.Variant == "" {
		v.Variant = DetectVideoVariantForVideo(v.SourceType, v.Title, v.OwnerMID, "")
	}
	v.TitleGames = ExtractTitleGameHints(v.Title)
	if len(v.Parts) == 0 {
		return nil
	}
	v.Parts = timelinePartsForVideo(v)
	year := inferBaseYearForVideo(v.StreamDate, v.PubDate)
	var base *time.Time
	var prev time.Time
	prevTitle := ""
	end := 0
	for i := range v.Parts {
		p := &v.Parts[i]
		p.RecordedClock, p.RoomTitle, p.RoomTitleChange, p.GapBeforeSec = "", "", false, 0
		if t, room, ok := recorderClock(*p, year); ok {
			if prev.Month() == time.December && t.Month() == time.January && t.Before(prev) && t.Year() == prev.Year() {
				t = t.AddDate(1, 0, 0)
			}
			year = t.Year()
			p.RecordedClock, p.RoomTitle = t.Format("15:04:05"), room
			p.RoomTitleChange = room != "" && prevTitle != "" && room != prevTitle
			if room != "" {
				prevTitle = room
			}
			if base == nil {
				origin := t.Add(-time.Duration(end) * time.Second)
				base = &origin
			} else if wall := int(t.Sub(*base) / time.Second); wall > end+20 {
				p.GapBeforeSec = wall - end
				// 相邻 P 都有时钟时，展示实际停播时长，避免把此前容忍的取整误差算入停播。
				if i > 0 && v.Parts[i-1].RecordedClock != "" {
					if gap := int(t.Sub(prev)/time.Second) - v.Parts[i-1].Duration; gap > 20 {
						p.GapBeforeSec = gap
					}
				}
				end = wall
			}
			prev = t
		}
		p.StartOffset = end
		end += max(0, p.Duration)
	}
	if end > 0 || len(v.Parts) == 0 {
		v.Duration = end
	}
	v.RecordingStart = base
	return base
}
