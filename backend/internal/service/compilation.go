package service

import (
	"strings"
	"time"

	"biliup-clip/backend/internal/model"
)

// IsCrossDayCompilation 仅识别每 P 都有独立日期、没有录播时钟的跨日合稿。
// 保留当天及次日凌晨的常规回放，无法确认或经过人工校时的素材不自动排除。
func IsCrossDayCompilation(v model.Video, streamDate string) bool {
	if v.SourceType != model.SourceThirdParty || len(v.Parts) < 2 || v.RecordingStart != nil {
		return false
	}
	var first, last time.Time
	for _, p := range v.Parts {
		title := strings.TrimSpace(p.PartTitle)
		if len(title) < 8 || title[6] != '_' || p.ClockTitle != "" || p.TimelineOrder != 0 {
			return false
		}
		if _, _, ok := ParseRecorderPartMeta(title); ok {
			return false
		}
		day, err := time.Parse("20060102", "20"+title[:6])
		if err != nil {
			return false
		}
		if first.IsZero() || day.Before(first) {
			first = day
		}
		if day.After(last) {
			last = day
		}
	}
	if first.Equal(last) {
		return false
	}
	if streamDate == "" {
		streamDate = v.StreamDate
	}
	day, err := time.Parse(time.DateOnly, streamDate)
	return err == nil && (first.Before(day) || last.After(day.AddDate(0, 0, 1)))
}
