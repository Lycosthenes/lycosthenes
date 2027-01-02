package api

import (
	"math"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"
)

// 只分组播放入口，所有秒数仍使用原场次时间轴，保留切片、草稿及分 P 链接。
type replayBroadcast struct {
	Start   int               `json:"start"`
	End     int               `json:"end"`
	Clock   string            `json:"clock"`
	Sources []broadcastSource `json:"sources"`
}

type broadcastSource struct {
	BVID string `json:"bvid"`
	From int    `json:"from"`
	To   int    `json:"to"`
}

const (
	reviewBreak    = 60 * 60
	broadcastBreak = 2 * 60 * 60
	// 官方片头片尾与录播姬通常有数十秒的差距。
	boundaryTolerance = 180
)

// 两条独立官方投稿和第三方分 P 时钟须同时支持这次停播。
// 官方偏移本身可能就是从录播姬推算出来的，因此还要核对两条官方标题。
func broadcastOrigin(videos []model.Video, day string, left, right int) (time.Time, bool) {
	var before, after *model.Video
	for i := range videos {
		v := &videos[i]
		if v.SourceType != model.SourceOfficial {
			continue
		}
		if math.Abs(v.OffsetSec+float64(v.Duration-left)) <= boundaryTolerance {
			before = v
		}
		if math.Abs(v.OffsetSec-float64(right)) <= boundaryTolerance {
			after = v
		}
	}
	if before == nil || after == nil || before.BVID == after.BVID {
		return time.Time{}, false
	}
	first, ok := service.ParseOfficialTitleApproxStart(before.Title)
	second, ok2 := service.ParseOfficialTitleApproxStart(after.Title)
	if !ok || !ok2 || !first.Before(second) || first.Format(time.DateOnly) != day || second.Format(time.DateOnly) != day {
		return time.Time{}, false
	}
	inHour := func(t, hour time.Time) bool {
		return !t.Before(hour.Add(-5*time.Minute)) && t.Before(hour.Add(65*time.Minute))
	}
	for _, v := range videos {
		if v.SourceType != model.SourceThirdParty || v.RecordingStart == nil {
			continue
		}
		offset := int(math.Round(v.OffsetSec))
		origin := v.RecordingStart.Add(-time.Duration(offset) * time.Second)
		if !inHour(origin.Add(time.Duration(math.Round(before.OffsetSec))*time.Second), first) ||
			!inHour(origin.Add(time.Duration(right)*time.Second), second) {
			continue
		}
		for i, p := range v.Parts {
			if i == 0 || p.RecordedClock == "" || p.GapBeforeSec < broadcastBreak {
				continue
			}
			prev := v.Parts[i-1]
			if prev.RecordedClock != "" && prev.Duration > 0 && p.Duration > 0 &&
				absSeconds(offset+prev.StartOffset+prev.Duration-left) <= boundaryTolerance &&
				absSeconds(offset+p.StartOffset-right) <= boundaryTolerance {
				return origin, true
			}
		}
	}
	return time.Time{}, false
}

func absSeconds(n int) int { return max(n, -n) }

func (g replayPages) broadcast(start, end int, origin time.Time) replayBroadcast {
	b := replayBroadcast{Start: start, End: end, Clock: origin.Add(time.Duration(start) * time.Second).Format(time.TimeOnly)}
	latest := make(map[string]int)
	for _, key := range replayVariants {
		for _, p := range g[key] {
			if p.start < start || p.end > end {
				continue
			}
			// 页码跳号或人工重排时分开列出，避免把不存在的页也算入。
			if i, ok := latest[p.BVID]; ok {
				last := &b.Sources[i]
				if p.Page == last.To+1 {
					last.To = p.Page
					continue
				}
			}
			latest[p.BVID] = len(b.Sources)
			b.Sources = append(b.Sources, broadcastSource{BVID: p.BVID, From: p.Page, To: p.Page})
		}
	}
	return b
}
