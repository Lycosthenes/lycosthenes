package service

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"
)

// 早期合稿的文件名标记的是整段素材的时间。切割后每 P 可能沿用同一时间，
// 仅用于判断直播日期和成对的版本，不能逐 P 插入断流。
var archiveLabel = regexp.MustCompile("^(弹幕版|纯净版)[Pp]([0-9]+)[:：](20[0-9]{6}_[0-9]{6})(?:$|[^0-9])")

func firstRecordingClock(title string, year int) (time.Time, string, bool) {
	if m := archiveLabel.FindStringSubmatch(strings.TrimSpace(title)); m != nil && m[2] == "1" {
		t, err := time.ParseInLocation("20060102_150405", m[3], chinaTZ)
		if err == nil {
			return t, "", true
		}
	}
	return ParseRecorderPartMetaWithBaseYear(title, year)
}

// 仅在两组分 P 逐项同号、录制时间相同、时长误差不超过两秒时折叠。
// 残缺版、分割位置不同和混剪保留原状，交由按 CID 设置的校正处理。
func collapsePairedEditions(parts []model.VideoPart) []model.VideoPart {
	n := len(parts) / 2
	if n == 0 || n*2 != len(parts) || !strings.HasPrefix(parts[0].PartTitle, "弹幕版") {
		return parts
	}
	for i, p := range parts[:n] {
		q := parts[i+n]
		a := archiveLabel.FindStringSubmatch(p.PartTitle)
		b := archiveLabel.FindStringSubmatch(q.PartTitle)
		if a == nil || b == nil || a[1] != "弹幕版" || b[1] != "纯净版" || a[2] != strconv.Itoa(i+1) || b[2] != a[2] || a[3] != b[3] || p.Duration <= 0 || q.Duration <= 0 || p.Duration-q.Duration > 2 || q.Duration-p.Duration > 2 {
			return parts
		}
	}
	return parts[:n]
}

// 备份有时就是唯一的可用片段。只有同一个时钟、房间标题、近乎等长且至少一个
// 明确为备份时才保留先出现的 P。修正版长度有变化时需单独核对。
func collapseClockBackups(parts []model.VideoPart, year int) []model.VideoPart {
	hasBackup := false
	for _, p := range parts {
		if strings.HasPrefix(p.PartTitle, "备份") {
			hasBackup = true
			break
		}
	}
	if !hasBackup {
		return parts
	}
	seen := map[time.Time]model.VideoPart{}
	out := parts[:0]
	for _, p := range parts {
		if t, title, ok := recorderClock(p, year); ok && title != "" && p.Duration >= 60 {
			if prev, found := seen[t]; found && (strings.HasPrefix(p.PartTitle, "备份") || strings.HasPrefix(prev.PartTitle, "备份")) && prev.Duration-p.Duration <= 3 && p.Duration-prev.Duration <= 3 {
				if _, other, _ := recorderClock(prev, year); other == title {
					continue
				}
			}
			seen[t] = p
		}
		out = append(out, p)
	}
	return out
}

// 只自动纠正带完整年月日、精确到秒且重排后没有明显重叠的录播姬分 P。
func orderRecorderParts(parts []model.VideoPart) {
	if len(parts) < 2 {
		return
	}
	ordered := true
	for i, p := range parts {
		if len(p.PartTitle) < 14 || p.PartTitle[6] != '_' || p.PartTitle[13] != '_' || p.Duration <= 0 {
			return
		}
		if i > 0 && p.PartTitle[:13] < parts[i-1].PartTitle[:13] {
			ordered = false
		}
	}
	if ordered {
		return
	}
	candidate := append([]model.VideoPart(nil), parts...)
	sort.Slice(candidate, func(i, j int) bool { return candidate[i].PartTitle[:13] < candidate[j].PartTitle[:13] })
	var first, prev, end time.Time
	for i, p := range candidate {
		t, _, ok := ParseRecorderPartMeta(p.PartTitle)
		if !ok || (i > 0 && (t.Sub(first) > 24*time.Hour || t.Before(end.Add(-5*time.Second)) || !t.After(prev))) {
			return
		}
		if i == 0 {
			first = t
		}
		prev = t
		end = t.Add(time.Duration(p.Duration) * time.Second)
	}
	copy(parts, candidate)
}
