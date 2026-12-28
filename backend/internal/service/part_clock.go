package service

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"biliup-clip/backend/internal/config"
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

	// 匹配标题中所有中文/英文圆括号内容，用于提取 Cyan_Rose_Sea 标题末尾的游戏清单
	reParenGroup = regexp.MustCompile(`[（(]([^）)]+)[）)]`)

	// 匹配 7026006 标题开头方括号中的日期后游戏提示：如 `【2025.03.04 怪猎 孤星猎人】边看边刷有品位`
	reBracketDateHints = regexp.MustCompile(`【\s*20[12]\d[-./年]\d{1,2}[-./月]\d{1,2}日?\s+([^】]+)】`)

	// 录播姬使用「-弹幕版」「（带弹幕版）」等后缀，早期归档使用「弹幕版P1：」前缀。
	// 房间标题正文中的「没看弹幕」等不表示视频版本。
	reDanmakuPartLabel  = regexp.MustCompile(`^带?弹幕版(?:[Pp]\d+|$)|(?:[-_]\s*带?弹幕版|[（(【\[]\s*带?弹幕版\s*[）)】\]])$`)
	reDanmakuTitleLabel = regexp.MustCompile(`弹幕版|带弹幕|弹幕(?:SC)?内压|弹幕测试`)

	chinaTZ = time.FixedZone("CST", 8*3600)
)

// DetectVideoVariant 根据视频来源与标题特征识别：官方原流 / 第三方弹幕SC内压版 / 第三方无弹幕纯净流
func DetectVideoVariant(sourceType, title string) string {
	return DetectVideoVariantForVideo(sourceType, title, 0, "")
}

// DetectVideoVariantForVideo 在只有主标题时应用内置版本规则。
func DetectVideoVariantForVideo(sourceType, title string, ownerMID int64, variantMode string) string {
	return DetectVideoVariantWithParts(sourceType, title, ownerMID, variantMode, nil)
}

// DetectVideoVariantWithParts 在没有自定义正则时应用内置版本规则。
func DetectVideoVariantWithParts(sourceType, title string, _ int64, variantMode string, partTitles []string) string {
	return ResolveVideoVariant(sourceType, title, variantMode, "", partTitles)
}

// ResolveVideoVariant 供同步与预览共用。第三方源的正则判定和主标题标记优先于分 P 推断。
func ResolveVideoVariant(sourceType, title, variantMode, extractedVariant string, partTitles []string) string {
	if sourceType == model.SourceOfficial {
		return model.VariantOfficial
	}
	if extractedVariant == model.VariantClean || extractedVariant == model.VariantDanmaku {
		return extractedVariant
	}
	if strings.Contains(title, "纯净") || strings.Contains(title, "无弹幕") {
		return model.VariantClean
	}
	if strings.TrimSpace(variantMode) != "default_clean" || reDanmakuTitleLabel.MatchString(title) {
		return model.VariantDanmaku
	}
	// 默认纯净的录播源有时漏标版本，至少一半分 P 带有明确标记时才纠正。
	danmakuCnt := 0
	for _, pt := range partTitles {
		if reDanmakuPartLabel.MatchString(strings.TrimSpace(pt)) {
			danmakuCnt++
		}
	}
	if danmakuCnt > 0 && danmakuCnt*2 >= len(partTitles) {
		return model.VariantDanmaku
	}
	return model.VariantClean
}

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

// EnrichVideoTimeline 计算一个视频下所有分P的 StartOffset：
// - 若分P名带有录播姬真实时间戳（如 251225_190036 或 03月08日19点04分），当相邻两P之间断流/下播休息超过 20 秒时，自动把真实空隙计入 StartOffset！
//   这样一天两播合成一个 BV 的第三方录播与主播拆成两个 BV 的官方回放在时间轴上完全物理等比例，不会错位！
// - 同时自动标记出主播在直播中途修改直播间标题的分P（RoomTitleChange = true）。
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

type recorderBlock struct {
	startOffset int
	duration    int
	wallTime    time.Time
	hasWall     bool
}

// extractThirdPartyRecordingBlocks 从第三方录播分P中提取按断流/休息切开的连续录制块（含精确物理起点与块时长）
func extractThirdPartyRecordingBlocks(videos []model.Video) []recorderBlock {
	var bestVideo *model.Video
	for i := range videos {
		v := &videos[i]
		if v.SourceType != model.SourceThirdParty || len(v.Parts) == 0 {
			continue
		}
		if bestVideo == nil || len(v.Parts) > len(bestVideo.Parts) {
			bestVideo = v
		}
	}
	if bestVideo == nil {
		return nil
	}

	cp := *bestVideo
	cp.Parts = append([]model.VideoPart(nil), bestVideo.Parts...)
	EnrichVideoTimeline(&cp)

	baseYear := inferBaseYearForVideo(cp.StreamDate, cp.PubDate)
	var blocks []recorderBlock
	curIdx := -1
	for i, p := range cp.Parts {
		recT, _, hasT := ParseRecorderPartMetaWithBaseYear(p.PartTitle, baseYear)
		if i == 0 || p.GapBeforeSec >= 20 {
			blocks = append(blocks, recorderBlock{
				startOffset: p.StartOffset,
				duration:    p.Duration,
				wallTime:    recT,
				hasWall:     hasT,
			})
			curIdx = len(blocks) - 1
		} else if curIdx >= 0 {
			blocks[curIdx].duration = (p.StartOffset + p.Duration) - blocks[curIdx].startOffset
		}
	}
	return blocks
}

// findSingleLateOfficialOffset 当一场直播只有 1 段官方回放，但官方缺失前半场（例如官方只留存 22点场/0点场/1点场/2点场，
// 而第三方录播从 17~19 点完整录制），通过比对第三方分P的真实挂钟时间与剩余尾段时长，精确推算该官方回放的 offset_sec。
func findSingleLateOfficialOffset(off model.Video, videos []model.Video) (float64, bool) {
	offT, hasOffT := ParseOfficialTitleApproxStart(off.Title)
	if !hasOffT || off.Duration <= 0 {
		return 0, false
	}
	var bestTP *model.Video
	for i := range videos {
		v := &videos[i]
		if v.SourceType != model.SourceThirdParty || len(v.Parts) == 0 {
			continue
		}
		if bestTP == nil || v.Duration > bestTP.Duration || (v.Duration == bestTP.Duration && len(v.Parts) > len(bestTP.Parts)) {
			bestTP = v
		}
	}
	if bestTP == nil {
		return 0, false
	}

	cp := *bestTP
	cp.Parts = append([]model.VideoPart(nil), bestTP.Parts...)
	firstWall := EnrichVideoTimeline(&cp)
	if firstWall == nil || firstWall.IsZero() {
		return 0, false
	}
	// 仅在官方标题小时明确晚于第三方开播 >= 30 分钟，且第三方总时长明显长于官方 >= 30 分钟时介入
	if offT.Sub(*firstWall) < 30*time.Minute {
		return 0, false
	}
	lastP := cp.Parts[len(cp.Parts)-1]
	tpEnd := lastP.StartOffset + lastP.Duration
	if tpEnd-off.Duration < 1800 {
		return 0, false
	}

	baseYear := inferBaseYearForVideo(cp.StreamDate, cp.PubDate)
	durTol := math.Max(180, float64(off.Duration)*0.10)
	bestOffset := 0
	bestErr := math.MaxFloat64
	found := false

	for _, p := range cp.Parts {
		recT, _, ok := ParseRecorderPartMetaWithBaseYear(p.PartTitle, baseYear)
		if !ok {
			continue
		}
		// 官方 “H点场” 对应 [H:00, H:59] 开播，允许前后 10 分钟时钟误差
		if recT.Before(offT.Add(-10*time.Minute)) || recT.After(offT.Add(70*time.Minute)) {
			continue
		}
		tailDur := tpEnd - p.StartOffset
		durErr := math.Abs(float64(tailDur - off.Duration))
		if durErr <= durTol && durErr < bestErr {
			bestErr = durErr
			bestOffset = p.StartOffset
			found = true
		}
	}
	if !found || bestOffset <= 60 {
		return 0, false
	}
	return float64(bestOffset), true
}

// CompareOfficialVideosChronological 按真实播放时间先后比较同场次的多段官方回放：
// 1. 优先按已对齐的时间轴偏移 offset_sec 升序（早开播的排在前面，兼容管理员手动微调偏移）；
// 2. 偏移相同时按官方标题解析出的精确开播年月日+小时升序（如 16点场 < 17点场，19点场 < 23点场 < 次日02点场）；
// 3. 其次按发布时间 pub_date 升序；最后按主键 ID 升序。
func CompareOfficialVideosChronological(a, b model.Video) bool {
	if math.Abs(a.OffsetSec-b.OffsetSec) > 0.5 {
		return a.OffsetSec < b.OffsetSec
	}
	ti, oki := ParseOfficialTitleApproxStart(a.Title)
	tj, okj := ParseOfficialTitleApproxStart(b.Title)
	if oki && okj && !ti.Equal(tj) {
		return ti.Before(tj)
	}
	if !a.PubDate.IsZero() && !b.PubDate.IsZero() && !a.PubDate.Equal(b.PubDate) {
		return a.PubDate.Before(b.PubDate)
	}
	return a.ID < b.ID
}

// RecomputeMultiOfficialOffsets 当同一场直播存在多个官方分段 BV（网络断流重连、跨零点断播或上下午分播），
// 或单段官方回放缺失前半场（仅存晚间/跨零点续播场）时，按时间顺序自动推算官方 BV 在场次统一时间轴上的精确 offset_sec：
// 1. 优先对齐第三方录播姬（如 Cyan_Rose_Sea）分P中记录的真实断流物理空档起点（精确到秒）；
// 2. 无第三方录播时，按前段官方结尾或标题小时差平滑顺延，避免多段官方回放叠在 0 秒冲突。
func RecomputeMultiOfficialOffsets(videos []model.Video) map[uint]float64 {
	var officials []model.Video
	for _, v := range videos {
		if v.SourceType == model.SourceOfficial {
			officials = append(officials, v)
		}
	}
	if len(officials) == 0 {
		return nil
	}
	if len(officials) == 1 {
		if computed, ok := findSingleLateOfficialOffset(officials[0], videos); ok {
			if math.Abs(officials[0].OffsetSec-computed) > 1 {
				return map[uint]float64{officials[0].ID: computed}
			}
		}
		return nil
	}

	// 按真实播出的先后顺序排序：优先官方标题的精确年月日+小时，其次发布时间（前段断流更早投稿），最后 ID
	sort.Slice(officials, func(i, j int) bool {
		ti, oki := ParseOfficialTitleApproxStart(officials[i].Title)
		tj, okj := ParseOfficialTitleApproxStart(officials[j].Title)
		if oki && okj && !ti.Equal(tj) {
			return ti.Before(tj)
		}
		if !officials[i].PubDate.IsZero() && !officials[j].PubDate.IsZero() && !officials[i].PubDate.Equal(officials[j].PubDate) {
			return officials[i].PubDate.Before(officials[j].PubDate)
		}
		return officials[i].ID < officials[j].ID
	})

	blocks := extractThirdPartyRecordingBlocks(videos)
	updates := make(map[uint]float64)

	var firstApprox time.Time
	hasFirstApprox := false
	if t0, ok := ParseOfficialTitleApproxStart(officials[0].Title); ok {
		firstApprox = t0
		hasFirstApprox = true
	}

	assignedOffsets := make([]float64, len(officials))
	lastBlockIdx := -1

	for k, off := range officials {
		offT, hasOffT := ParseOfficialTitleApproxStart(off.Title)
		var computed float64

		if k == 0 {
			computed = 0
			if len(blocks) > 0 {
				// 绝大多数情况下第一段官方对齐 Block 0；若官方缺失上半场、首段直接是晚间场（与 Block 0 相差 >3h），自动匹配对应块
				bestIdx := 0
				if hasOffT && blocks[0].hasWall && offT.Sub(blocks[0].wallTime) > 3*time.Hour {
					for bi, blk := range blocks {
						if blk.hasWall && math.Abs(blk.wallTime.Sub(offT).Minutes()) <= 90 {
							bestIdx = bi
							break
						}
					}
				}
				computed = float64(blocks[bestIdx].startOffset)
				lastBlockIdx = bestIdx
			}
		} else {
			prev := officials[k-1]
			cumPrev := assignedOffsets[k-1] + float64(prev.Duration)
			computed = cumPrev

			// 在第三方录播物理分块中寻找匹配当前官方续段的起播点
			bestIdx := -1
			bestScore := 0.0
			for bi := lastBlockIdx + 1; bi < len(blocks); bi++ {
				blk := blocks[bi]
				if float64(blk.startOffset) < assignedOffsets[k-1]+60 {
					continue
				}
				score := 0.0
				durDiff := math.Abs(float64(blk.duration - off.Duration))
				durTol := math.Max(180, float64(off.Duration)*0.15)
				if durDiff <= durTol {
					score += 200 - (durDiff/durTol)*50
				}
				if hasOffT && blk.hasWall {
					// 官方“17点场”代表 17:00~17:59 开播，因此取与 [offT, offT+59m] 的距离
					wallDiffMin := math.Abs(blk.wallTime.Sub(offT.Add(30 * time.Minute)).Minutes())
					if wallDiffMin <= 90 {
						score += 150 - wallDiffMin
					}
				}
				gapFromPrev := float64(blk.startOffset) - cumPrev
				if gapFromPrev >= -120 && gapFromPrev <= 600 {
					score += 100
				}
				if score > bestScore {
					bestScore = score
					bestIdx = bi
				}
			}

			if bestIdx >= 0 && bestScore >= 120 {
				computed = float64(blocks[bestIdx].startOffset)
				lastBlockIdx = bestIdx
			} else if hasOffT && hasFirstApprox {
				hourDelta := offT.Sub(firstApprox).Seconds()
				if hourDelta > cumPrev+1800 {
					computed = hourDelta
				}
			}
		}

		assignedOffsets[k] = computed
		if math.Abs(off.OffsetSec-computed) > 1 {
			updates[off.ID] = computed
		}
	}

	return updates
}

var (
	rePartRangeStart   = regexp.MustCompile(`(?i)(?:^|[^\dA-Za-z])P(\d{1,3})\s*[-~～]\s*(\d{1,3})(?:[^\d]|$)`)
	reVariantTagSuffix = regexp.MustCompile(`[\s（(]*(?:带?弹幕版?|纯净版?|无弹幕版?)[\s）)]*$`)
)

func normalizeThirdPartyTitleForDedup(title string) string {
	s := strings.TrimSpace(title)
	s = reVariantTagSuffix.ReplaceAllString(s, "")
	s = strings.ToLower(strings.TrimSpace(s))
	return s
}

func extractPartRangeStart(title string) (int, bool) {
	m := rePartRangeStart.FindStringSubmatch(title)
	if len(m) != 3 {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

func extractDaypartRank(title string) int {
	switch {
	case strings.Contains(title, "上午") || strings.Contains(title, "上半"):
		return 1
	case strings.Contains(title, "下午"):
		return 2
	case strings.Contains(title, "晚间") || strings.Contains(title, "晚上") || strings.Contains(title, "下半"):
		return 3
	default:
		return 0
	}
}

// RecomputeMultiThirdPartyOffsets 当无官方回放的场次内（如 2018 年早期 7026006 按游戏拆分投稿，或无官方单日多稿）
// 存在同一 UP 主、同一版本形态（clean/danmaku）的多条重叠视频时，按播出/投稿先后顺序顺延串接 offset_sec，
// 避免多款游戏的独立投稿在 0 秒重叠冲突。
// 安全护栏：
//   - 若场次已有官方回放，直接跳过（以官方时间轴为准）；
//   - 若同组视频之间已经互不重叠（含人工调整的空档偏移），保持原偏移不变；
//   - 若同组内存在标题重复或首 P 录制时间相同的回放，跳过该组。
func RecomputeMultiThirdPartyOffsets(videos []model.Video) map[uint]float64 {
	for _, v := range videos {
		if v.SourceType == model.SourceOfficial {
			return nil
		}
	}

	type groupKey struct {
		ownerMID int64
		variant  string
	}
	groups := make(map[groupKey][]model.Video)
	ownerMaxDur := make(map[int64]int)
	for _, v := range videos {
		if v.SourceType != model.SourceThirdParty || v.Duration <= 0 {
			continue
		}
		k := groupKey{ownerMID: v.OwnerMID, variant: v.Variant}
		groups[k] = append(groups[k], v)
		if v.Duration > ownerMaxDur[v.OwnerMID] {
			ownerMaxDur[v.OwnerMID] = v.Duration
		}
	}

	updates := make(map[uint]float64)
	for key, grp := range groups {
		if len(grp) < 2 {
			continue
		}

		// 护栏 1：标题重复或首 P 录制起点相同的平行版本，即使变体误标也不能串接
		seenTitle := make(map[string]bool, len(grp))
		seenStart := make(map[time.Time]bool, len(grp))
		hasDup := false
		sumDur := 0
		maxDur := 0
		for _, v := range grp {
			sumDur += v.Duration
			if v.Duration > maxDur {
				maxDur = v.Duration
			}
			nt := normalizeThirdPartyTitleForDedup(v.Title)
			if nt != "" {
				if seenTitle[nt] {
					hasDup = true
					break
				}
				seenTitle[nt] = true
			}
			for _, p := range v.Parts {
				if p.Page != 1 {
					continue
				}
				start, _, ok := ParseRecorderPartMetaWithBaseYear(p.PartTitle, inferBaseYearForVideo(v.StreamDate, v.PubDate))
				if ok {
					hasDup = seenStart[start]
					seenStart[start] = true
				}
				break
			}
			if hasDup {
				break
			}
		}
		if hasDup {
			continue
		}

		// 护栏 2：若存在其它第三方 UP 主的完整全天录像，且本组最长一条已覆盖其 85% 以上而总时长显著超出，说明本组含全天+片段子集，不串接
		otherMax := 0
		for mid, dur := range ownerMaxDur {
			if mid != key.ownerMID && dur > otherMax {
				otherMax = dur
			}
		}
		if otherMax > 0 && float64(maxDur) >= float64(otherMax)*0.85 && float64(sumDur) > float64(otherMax)*1.25 {
			continue
		}

		// 护栏 3：检查当前偏移是否已经互不重叠（若是，说明已串接过或管理员已手动设好偏移，保持不动）
		byOffset := append([]model.Video(nil), grp...)
		sort.Slice(byOffset, func(i, j int) bool {
			if math.Abs(byOffset[i].OffsetSec-byOffset[j].OffsetSec) > 0.5 {
				return byOffset[i].OffsetSec < byOffset[j].OffsetSec
			}
			return byOffset[i].ID < byOffset[j].ID
		})
		hasOverlap := false
		for i := 1; i < len(byOffset); i++ {
			prevEnd := byOffset[i-1].OffsetSec + float64(byOffset[i-1].Duration)
			if byOffset[i].OffsetSec < prevEnd-60 {
				hasOverlap = true
				break
			}
		}
		if !hasOverlap {
			continue
		}

		// 按播出先后顺序排序：分卷起始号(P1-5 < P6-14) -> 时段词(上午/上半 < 下午 < 晚间/下半) -> 发布时间 -> AID -> ID
		ordered := append([]model.Video(nil), grp...)
		sort.Slice(ordered, func(i, j int) bool {
			pi, oki := extractPartRangeStart(ordered[i].Title)
			pj, okj := extractPartRangeStart(ordered[j].Title)
			if oki && okj && pi != pj {
				return pi < pj
			}
			di := extractDaypartRank(ordered[i].Title)
			dj := extractDaypartRank(ordered[j].Title)
			if di > 0 && dj > 0 && di != dj {
				return di < dj
			}
			if !ordered[i].PubDate.IsZero() && !ordered[j].PubDate.IsZero() && !ordered[i].PubDate.Equal(ordered[j].PubDate) {
				return ordered[i].PubDate.Before(ordered[j].PubDate)
			}
			if ordered[i].AID > 0 && ordered[j].AID > 0 && ordered[i].AID != ordered[j].AID {
				return ordered[i].AID < ordered[j].AID
			}
			return ordered[i].ID < ordered[j].ID
		})

		cursor := 0.0
		for _, v := range ordered {
			if math.Abs(v.OffsetSec-cursor) > 1 {
				updates[v.ID] = cursor
			}
			cursor += float64(v.Duration)
		}
	}

	if len(updates) == 0 {
		return nil
	}
	return updates
}
