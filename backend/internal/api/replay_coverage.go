package api

import (
	"math"
	"slices"
	"sort"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"
)

// This is an observation about the available recordings, independent of the
// lifecycle status. Only the summary survives the session snapshot build.
type replayReport struct {
	Broadcasts []replayBroadcast `json:"broadcasts,omitempty"`
	Excluded   []string          `json:"excluded,omitempty"`
	Review     bool              `json:"review,omitempty"`
	Valid      bool              `json:"valid"`
	Waiting    bool              `json:"waiting"`
	Missing    []string          `json:"missing,omitempty"`
	Events     []replayEvent     `json:"events,omitempty"`
	Tracks     []replayTrack     `json:"tracks,omitempty"`
	Begin      int               `json:"begin"`
	Finish     int               `json:"finish"`
}

type replayTrack struct {
	Key    string        `json:"key"`
	Ranges []replayRange `json:"ranges"`
}
type replayRange struct {
	Start int `json:"start"`
	End   int `json:"end"`
	// The two pages that touch the boundaries of this continuous recording.
	first, last replayPage
}
type replayPage struct {
	BVID       string `json:"bvid"`
	Page       int    `json:"page"`
	start, end int
}
type replayBoundary struct {
	Key    string      `json:"key"`
	Before *replayPage `json:"before,omitempty"`
	After  *replayPage `json:"after,omitempty"`
}
type replayJump struct {
	Key string `json:"key"`
	replayPage
	StartSec int `json:"start_sec"`
	Until    int `json:"until"`
}
type replayPeer struct {
	Key     string `json:"key"`
	BVID    string `json:"bvid"`
	Pages   []int  `json:"pages"`
	Matched int    `json:"matched"`
}
type replayEvent struct {
	Type         string           `json:"type"`
	Keys         []string         `json:"keys"`
	Start        int              `json:"start"`
	End          int              `json:"end"`
	Seconds      int              `json:"seconds"`
	Bounds       []replayBoundary `json:"bounds,omitempty"`
	Alternatives []replayJump     `json:"alternatives,omitempty"`
	Peer         *replayPeer      `json:"peer,omitempty"`
	BVID         string           `json:"bvid,omitempty"`
	From         int              `json:"from,omitempty"`
	To           int              `json:"to,omitempty"`
}

var replayVariants = []string{model.VariantOfficial, model.VariantClean, model.VariantDanmaku}

func replayVariant(v model.Video) string {
	if v.SourceType == model.SourceOfficial {
		return model.VariantOfficial
	}
	return v.Variant
}

// Inspect the upstream page numbers before deduplication, manual overrides
// and timeline ordering. A difference in the number of parts is not a hole.
func replayNumbering(v model.Video) [][2]int {
	pages := make([]int, 0, len(v.Parts))
	for _, p := range v.Parts {
		if p.Page > 0 {
			pages = append(pages, p.Page)
		}
	}
	slices.Sort(pages)
	var holes [][2]int
	last := 0
	for _, page := range pages {
		if page-last > 1 {
			holes = append(holes, [2]int{last + 1, page - 1})
		}
		last = page
	}
	return holes
}

// Sort by aligned start and merge half-open intervals, including adjacent
// pages, overlapping backups and multiple sequential BVs of a single edition.
func replayUnion(pages []replayPage) []replayRange {
	sort.SliceStable(pages, func(i, j int) bool { return pages[i].start < pages[j].start })
	var out []replayRange
	for _, p := range pages {
		if len(out) == 0 || p.start > out[len(out)-1].End {
			out = append(out, replayRange{Start: p.start, End: p.end, first: p, last: p})
		} else if prev := &out[len(out)-1]; p.end > prev.End {
			prev.End, prev.last = p.end, p
		}
	}
	return out
}

type replayPages map[string][]replayPage

// Only suggest whole missing parts for highly correlated editions by the
// same uploader. Page numbers always refer to the intact reference edition.
func (g replayPages) counterpart(e replayEvent, videos []model.Video) *replayPeer {
	if len(e.Bounds) != 1 || e.Keys[0] == model.VariantOfficial {
		return nil
	}
	b := e.Bounds[0]
	edge := b.Before
	if edge == nil {
		edge = b.After
	}
	if b.After != nil && edge.BVID != b.After.BVID {
		return nil
	}
	var owner int64
	for _, v := range videos {
		if v.BVID == edge.BVID {
			owner = v.OwnerMID
			break
		}
	}
	if owner <= 0 {
		return nil
	}
	key := model.VariantClean
	if b.Key == key {
		key = model.VariantDanmaku
	}
	for _, other := range videos {
		if replayVariant(other) != key || other.OwnerMID != owner {
			continue
		}
		peer := replayPeer{Key: key, BVID: other.BVID}
		var reference []replayPage
		covered := 0
		for _, p := range g[key] {
			if p.BVID != other.BVID {
				continue
			}
			reference = append(reference, p)
			if p.start >= e.Start && p.end <= e.End {
				peer.Pages = append(peer.Pages, p.Page)
				covered += p.end - p.start
			}
		}
		if covered*5 < e.Seconds*3 {
			continue
		}
		total, adjacent := 0, false
		for _, p := range g[b.Key] {
			if p.BVID != edge.BVID {
				continue
			}
			total++
			for _, q := range reference {
				if math.Abs(float64(p.start-q.start)) <= 5 && math.Abs(float64(p.end-q.end)) <= 5 {
					peer.Matched++
					if (b.Before != nil && p == *b.Before) || (b.After != nil && p == *b.After) {
						adjacent = true
					}
					break
				}
			}
		}
		if adjacent && peer.Matched >= 2 && peer.Matched*5 >= total*4 {
			return &peer
		}
	}
	return nil
}

func (g replayPages) jumps(e replayEvent, tracks []replayTrack) []replayJump {
	var jumps []replayJump
	for _, tr := range tracks {
		if slices.Contains(e.Keys, tr.Key) {
			continue
		}
		for _, r := range tr.Ranges {
			if r.Start > e.Start || r.End <= e.Start {
				continue
			}
			var page replayPage
			for _, p := range g[tr.Key] {
				if p.start <= e.Start && p.end > e.Start && (page.Page == 0 || p.end > page.end) {
					page = p
				}
			}
			if page.Page > 0 {
				jumps = append(jumps, replayJump{Key: tr.Key, replayPage: page, StartSec: e.Start - page.start, Until: min(r.End, e.End)})
			}
			break
		}
	}
	sort.SliceStable(jumps, func(i, j int) bool { return jumps[i].Until > jumps[j].Until })
	return jumps
}

const minReplayGap = 60

// Split a version's absence at common downtime. A missing section must
// actually be recorded in at least one of the other versions.
func (r *replayReport) addGaps(tr replayTrack, total []replayRange) {
	for i := 0; i <= len(tr.Ranges); i++ {
		left, right := r.Begin, r.Finish
		kind := "middle"
		b := replayBoundary{Key: tr.Key}
		if i > 0 {
			prev := &tr.Ranges[i-1]
			b.Before, left = &prev.last, prev.End
		} else {
			kind = "head"
		}
		if i < len(tr.Ranges) {
			next := &tr.Ranges[i]
			b.After, right = &next.first, next.Start
		} else {
			kind = "tail"
		}
		if right-left < minReplayGap {
			continue
		}
		for _, span := range total {
			start, end := max(left, span.Start), min(right, span.End)
			if end-start < minReplayGap {
				continue
			}
			idx := slices.IndexFunc(r.Events, func(e replayEvent) bool { return e.Type == kind && e.Start == start && e.End == end })
			if idx < 0 {
				idx = len(r.Events)
				r.Events = append(r.Events, replayEvent{Type: kind, Start: start, End: end, Seconds: end - start})
			}
			e := &r.Events[idx]
			e.Keys = append(e.Keys, tr.Key)
			e.Bounds = append(e.Bounds, b)
		}
	}
}

func compareReplays(s *model.StreamSession, holes map[string][][2]int) replayReport {
	r := replayReport{Valid: true}
	videos := service.DailyRecordings(s.Videos, s.StreamDate)
	if len(videos) != len(s.Videos) {
		for _, v := range s.Videos {
			if service.IsCrossDayCompilation(v, s.StreamDate) {
				r.Excluded = append(r.Excluded, v.BVID)
			}
		}
	}
	if s.CompletenessStatus == model.SessionCompletenessLiveUpdating || s.CompletenessStatus == model.SessionCompletenessWaitingOfficial ||
		slices.ContainsFunc(videos, func(v model.Video) bool { return v.SyncStatus == model.VideoSyncUpdating }) {
		r.Waiting = true
		return r
	}
	switch s.CompletenessStatus {
	case model.SessionCompletenessMissingOfficial:
		r.Missing = append(r.Missing, "official")
	case model.SessionCompletenessMissingThirdParty:
		r.Missing = append(r.Missing, "third")
	}
	g := replayPages{}
	var pages []replayPage
	for _, v := range videos {
		key := replayVariant(v)
		if !slices.Contains(replayVariants, key) {
			r.Valid = false
			continue
		}
		for _, hole := range holes[v.BVID] {
			r.Events = append(r.Events, replayEvent{Type: "holes", Keys: []string{key}, BVID: v.BVID, From: hole[0], To: hole[1]})
		}
		startCount := len(pages)
		for _, p := range v.Parts {
			if p.Duration <= 0 || p.Page <= 0 {
				continue
			}
			start := int(math.Floor(v.OffsetSec+0.5)) + p.StartOffset
			page := replayPage{BVID: v.BVID, Page: p.Page, start: start, end: start + p.Duration}
			g[key] = append(g[key], page)
			pages = append(pages, page)
		}
		if len(pages) == startCount {
			r.Valid = false
		}
	}
	if slices.ContainsFunc(videos, func(v model.Video) bool { return v.SourceType == model.SourceThirdParty }) && s.CompletenessStatus != model.SessionCompletenessHistoricalArchive {
		for _, key := range []string{model.VariantClean, model.VariantDanmaku} {
			if !slices.ContainsFunc(videos, func(v model.Video) bool { return replayVariant(v) == key }) {
				r.Missing = append(r.Missing, key)
			}
		}
	}
	if r.Valid && len(g) == 1 {
		total := replayUnion(pages)
		for i := 1; i < len(total); i++ {
			if total[i].Start-total[i-1].End >= reviewBreak {
				r.Review = true
				break
			}
		}
	}
	if !r.Valid || len(g) < 2 {
		return r
	}
	var keys []string
	for _, key := range replayVariants {
		if len(g[key]) == 0 {
			continue
		}
		keys = append(keys, key)
		r.Tracks = append(r.Tracks, replayTrack{Key: key, Ranges: replayUnion(g[key])})
	}
	total := replayUnion(pages)
	r.Begin, r.Finish = total[0].Start, total[len(total)-1].End
	blockStart := r.Begin
	var origin time.Time
	for i := 1; i < len(total); i++ {
		start, end := total[i-1].End, total[i].Start
		if end-start >= broadcastBreak {
			if base, ok := broadcastOrigin(videos, s.StreamDate, start, end); ok {
				origin = base
				r.Broadcasts = append(r.Broadcasts, g.broadcast(blockStart, start, origin))
				blockStart = end
				continue
			}
		}
		if end-start >= reviewBreak {
			r.Review = true
		}
		if end-start >= minReplayGap {
			r.Events = append(r.Events, replayEvent{Type: "shared", Keys: keys, Start: start, End: end, Seconds: end - start})
		}
	}
	if len(r.Broadcasts) > 0 {
		r.Broadcasts = append(r.Broadcasts, g.broadcast(blockStart, r.Finish, origin))
	}
	for _, tr := range r.Tracks {
		r.addGaps(tr, total)
	}
	for i := range r.Events {
		e := &r.Events[i]
		if len(e.Bounds) == 0 {
			continue
		}
		e.Peer = g.counterpart(*e, videos)
		e.Alternatives = g.jumps(*e, r.Tracks)
	}
	sort.SliceStable(r.Events, func(i, j int) bool {
		a, b := r.Events[i], r.Events[j]
		if a.Type == "holes" || b.Type == "holes" {
			return a.Type == "holes" && b.Type != "holes"
		}
		if a.Seconds != b.Seconds {
			return a.Seconds > b.Seconds
		}
		return a.Start < b.Start
	})
	if len(r.Events) == 0 {
		r.Tracks = nil
	}
	return r
}

// Each facet is counted once per session, after search and ordinary filters,
// before applying the selected facet and pagination.
func (r *replayReport) matches(issue, variant string, seconds int, counts map[string]int) bool {
	var seen []string
	add := func(k string) {
		if !slices.Contains(seen, k) {
			seen = append(seen, k)
			counts[k]++
		}
	}
	for _, k := range r.Missing {
		add(k)
	}
	for _, e := range r.Events {
		if e.Type != "holes" && e.Seconds < seconds {
			continue
		}
		if e.Type == "shared" {
			add("shared")
			if variant != "" {
				continue
			}
		} else if variant != "" && !slices.Contains(e.Keys, variant) {
			continue
		}
		add("all")
		add(e.Type)
		if e.Peer != nil {
			add("whole")
		}
	}
	return issue == "" || slices.Contains(seen, issue)
}
