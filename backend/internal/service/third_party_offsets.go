package service

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"
)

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
//   - 有官方回放时仅依据同一 UP 的可信首 P 录制时钟调整零偏移源；
//   - 若同组视频之间已经互不重叠（含人工调整的空档偏移），保持原偏移不变；
//   - 若同组内存在标题重复或首 P 录制时间相同的回放，跳过该组。
func RecomputeMultiThirdPartyOffsets(videos []model.Video) map[uint]float64 {
	videos = DailyRecordings(videos, "")
	for _, v := range videos {
		if v.SourceType == model.SourceOfficial {
			return recorderStartOffsets(videos)
		}
	}

	videos = analysisSources(videos)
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

// 有官方回放时，同 UP 的拆稿和全天版可能并存，不能按投稿时长串接。
// 只使用可识别的首 P，以该 UP 当日最早的零偏移录像为基准。允许次日凌晨续播。
func recorderStartOffsets(videos []model.Video) map[uint]float64 {
	starts := map[uint]time.Time{}
	earliest := map[int64]time.Time{}
	for _, v := range videos {
		if v.SourceType != model.SourceThirdParty || v.OwnerMID <= 0 || v.OffsetSec != 0 || v.Duration <= 0 {
			continue
		}
		for _, p := range v.Parts {
			if p.Page != 1 || p.TimelineOrder < 0 || partRank(p) != 1 {
				continue
			}
			t, _, ok := recorderClock(p, inferBaseYearForVideo(v.StreamDate, v.PubDate))
			if !ok {
				continue
			}
			starts[v.ID] = t
			if v.StreamDate != "" && t.Format("2006-01-02") != v.StreamDate {
				continue
			}
			if first, ok := earliest[v.OwnerMID]; !ok || t.Before(first) {
				earliest[v.OwnerMID] = t
			}
		}
	}
	updates := map[uint]float64{}
	for _, v := range videos {
		t, ok := starts[v.ID]
		first, hasFirst := earliest[v.OwnerMID]
		if !ok || !hasFirst || v.SyncStatus == model.VideoSyncLocked {
			continue
		}
		delta := t.Sub(first)
		if delta >= time.Hour && delta < 18*time.Hour {
			updates[v.ID] = delta.Seconds()
		}
	}
	return updates
}
