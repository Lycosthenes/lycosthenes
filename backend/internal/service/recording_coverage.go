package service

import (
	"math"
	"sort"

	"biliup-clip/backend/internal/model"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// PreloadTimelineParts 用于列表和报表，避免加载整库雪碧图及无关字段。
func PreloadTimelineParts(db *gorm.DB) *gorm.DB {
	return db.Select("video_id", "page", "duration", "part_title", "timeline_order", "clock_title")
}

type recordingCoverage []ManualInterval

// DailyRecordings 仅保留可归入本直播日的录像，不改写传入的切片。
func DailyRecordings(videos []model.Video, streamDate string) []model.Video {
	var filtered []model.Video
	for i, v := range videos {
		if IsCrossDayCompilation(v, streamDate) {
			if filtered == nil {
				filtered = make([]model.Video, 0, len(videos)-1)
				filtered = append(filtered, videos[:i]...)
			}
			continue
		}
		if filtered != nil {
			filtered = append(filtered, v)
		}
	}
	if filtered != nil {
		return filtered
	}
	return videos
}

func recordingVariant(v model.Video) string {
	if v.SourceType == model.SourceOfficial {
		return model.VariantOfficial
	}
	if v.Variant == "" || v.Variant == model.VariantOfficial {
		return model.SourceThirdParty
	}
	return v.Variant
}

// variantDurations 按版本合并同一直播日的多段 BV，剔除重叠和无录像的空档。
func variantDurations(videos []model.Video) map[string]int {
	tracks := make(map[string]recordingCoverage)
	for _, v := range videos {
		key := recordingVariant(v)
		tracks[key] = tracks[key].appendVideo(v)
	}
	durations := make(map[string]int, len(tracks))
	for key, intervals := range tracks {
		var seconds float64
		for _, iv := range intervals.merged() {
			seconds += iv.End - iv.Start
		}
		if seconds > 0 {
			durations[key] = int(math.Round(seconds))
		}
	}
	return durations
}

func (intervals recordingCoverage) appendVideo(v model.Video) recordingCoverage {
	// 列表和详情已有有效分 P 及其偏移。原始多 P 的偏移尚未填充，按录制时钟重建。
	if n := len(v.Parts); n > 1 && v.Parts[n-1].StartOffset == 0 {
		EnrichVideoTimeline(&v)
	} else if n == 1 && v.Parts[0].TimelineOrder < 0 {
		return intervals
	}
	before := len(intervals)
	for _, p := range v.Parts {
		if p.Duration > 0 {
			start := v.OffsetSec + float64(p.StartOffset)
			intervals = append(intervals, ManualInterval{Start: start, End: start + float64(p.Duration)})
		}
	}
	if len(intervals) == before && v.Duration > 0 {
		intervals = append(intervals, ManualInterval{Start: v.OffsetSec, End: v.OffsetSec + float64(v.Duration)})
	}
	return intervals
}

// 多机位取并集。一个源掉线时，其余源仍可提供录像。
func coveredIntervals(videos []model.Video) recordingCoverage {
	var intervals recordingCoverage
	for _, v := range videos {
		if !IsCrossDayCompilation(v, v.StreamDate) {
			intervals = intervals.appendVideo(v)
		}
	}
	return intervals.merged()
}

func (intervals recordingCoverage) merged() recordingCoverage {
	sort.Slice(intervals, func(i, j int) bool { return intervals[i].Start < intervals[j].Start })
	merged := intervals[:0]
	for _, iv := range intervals {
		if n := len(merged); n > 0 && iv.Start <= merged[n-1].End {
			merged[n-1].End = max(merged[n-1].End, iv.End)
		} else {
			merged = append(merged, iv)
		}
	}
	return merged
}

func (c recordingCoverage) duration(start, end float64) float64 {
	// 无片源元数据时沿用原始段长。
	if len(c) == 0 {
		return end - start
	}
	total := 0.0
	for _, iv := range c {
		total += max(0, min(end, iv.End)-max(start, iv.Start))
	}
	return total
}

// 在写入前切开跨空档的草稿。拆出的新段必须有独立 ID，以免认领互相影响。
func clipDraftsToRecordings(drafts []model.AIDraftSegment, videos []model.Video) []model.AIDraftSegment {
	coverage := coveredIntervals(videos)
	if len(coverage) == 0 {
		return drafts
	}
	out := make([]model.AIDraftSegment, 0, len(drafts))
	for _, d := range drafts {
		first := true
		for _, iv := range coverage {
			part := d
			part.StartTime = max(d.StartTime, iv.Start)
			part.EndTime = min(d.EndTime, iv.End)
			if part.EndTime <= part.StartTime {
				continue
			}
			if !first {
				part.ID = uuid.NewString()
			}
			first = false
			out = append(out, part)
		}
	}
	return out
}
