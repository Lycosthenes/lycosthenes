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
	for _, suf := range []string{"-弹幕版", "-纯净版", "（弹幕版）", "(弹幕版)", "（纯净版）", "(纯净版)"} {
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
	trimmed := strings.TrimSpace(partTitle)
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

// EnrichVideoTimeline 计算一个视频下所有分P的 StartOffset：
//   - 若分P名带有录播姬真实时间戳（如 251225_190036 或 03月08日19点04分），当相邻两P之间断流/下播休息超过 20 秒时，自动把真实空隙计入 StartOffset！
//     这样一天两播合成一个 BV 的第三方录播与主播拆成两个 BV 的官方回放在时间轴上完全物理等比例，不会错位！
//   - 同时自动标记出主播在直播中途修改直播间标题的分P（RoomTitleChange = true）。
func EnrichVideoTimeline(v *model.Video) (firstWallClock *time.Time) {
	if v.Variant == "" {
		v.Variant = DetectVideoVariantForVideo(v.SourceType, v.Title, v.OwnerMID, "")
	}
	v.TitleGames = ExtractTitleGameHints(v.Title)

	sort.Slice(v.Parts, func(i, j int) bool {
		return v.Parts[i].Page < v.Parts[j].Page
	})

	baseYear := inferBaseYearForVideo(v.StreamDate, v.PubDate)
	var baseTime *time.Time
	var prevRecTime time.Time
	var prevEndWall time.Time
	prevRoomTitle := ""
	cumOffset := 0

	for i := range v.Parts {
		p := &v.Parts[i]
		recTime, roomTitle, hasClock := ParseRecorderPartMetaWithBaseYear(p.PartTitle, baseYear)
		if hasClock {
			// 处理跨年直播（例如 12月31日 23点 -> 01月01日 00点）
			if !prevRecTime.IsZero() && prevRecTime.Month() == time.December && recTime.Month() == time.January && recTime.Before(prevRecTime) {
				recTime = recTime.AddDate(1, 0, 0)
			}
			prevRecTime = recTime

			p.RecordedClock = recTime.Format("15:04:05")
			p.RoomTitle = roomTitle
			if roomTitle != "" && prevRoomTitle != "" && roomTitle != prevRoomTitle {
				p.RoomTitleChange = true
			}
			if roomTitle != "" {
				prevRoomTitle = roomTitle
			}

			if baseTime == nil {
				t0 := recTime
				baseTime = &t0
				firstWallClock = &t0
				p.StartOffset = 0
			} else {
				wallOffset := int(recTime.Sub(*baseTime).Seconds())
				// 如果真实时钟与上一P结束相差超过 20 秒（例如下播休息了 1 小时或断流重连了几分钟），按真实物理时钟对齐！
				if !prevEndWall.IsZero() {
					gap := int(recTime.Sub(prevEndWall).Seconds())
					if gap > 20 {
						p.GapBeforeSec = gap
					}
				}
				if wallOffset > cumOffset+20 {
					cumOffset = wallOffset
				}
				p.StartOffset = cumOffset
			}
			prevEndWall = recTime.Add(time.Duration(p.Duration) * time.Second)
			cumOffset = p.StartOffset + p.Duration
		} else {
			p.StartOffset = cumOffset
			cumOffset += p.Duration
		}
	}

	if cumOffset > 0 {
		v.Duration = cumOffset
	}
	return firstWallClock
}
