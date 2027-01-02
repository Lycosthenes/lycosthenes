package observability

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"
)

// 以第一页的截止时刻为准，后续新上报不会挤动翻页位置。明细仍受当前保留期限约束。
type VisitQuery struct {
	StartMS, EndMS                                               int64
	Limit, Offset                                                int
	GameID, SessionID                                            uint
	Kind, Action, Variant, Entry, Device, BVID, VisitKey, Search string
}

type VisitPage[T any] struct {
	Items   []T   `json:"items"`
	HasMore bool  `json:"has_more"`
	AsOfMS  int64 `json:"as_of_ms"`
}

func visitPage[T any](db *gorm.DB, f VisitQuery) (VisitPage[T], error) {
	page := VisitPage[T]{Items: []T{}, AsOfMS: f.EndMS}
	err := db.Offset(f.Offset).Limit(f.Limit + 1).Scan(&page.Items).Error
	if len(page.Items) > f.Limit {
		page.HasMore = true
		page.Items = page.Items[:f.Limit]
	}
	return page, err
}

// 单独列出可展示字段，去重 ID 不进入后台响应或导出。
type VisitDetail struct {
	OccurredMS int64  `json:"occurred_ms"`
	EventKind  string `json:"event_kind"`
	Entry      string `json:"entry"`
	Device     string `json:"device"`
	Action     string `json:"action"`
	VisitKey   string `json:"visit_key"`
	GameID     uint   `json:"game_id"`
	Name       string `json:"name"`
	SessionID  uint   `json:"session_id"`
	Title      string `json:"title"`
	StreamDate string `json:"stream_date"`
	Variant    string `json:"variant"`
	BVID       string `json:"bvid"`
	Part       int    `json:"part"`
	StartSec   *int   `json:"start_sec"`
	OwnerName  string `json:"owner_name"`
}

func ReadVisitEvents(ctx context.Context, db *gorm.DB, f VisitQuery) (VisitPage[VisitDetail], error) {
	query := db.WithContext(ctx).Table("visit_events AS e").Where("e.occurred_ms BETWEEN ? AND ?", f.StartMS, f.EndMS).
		Joins("LEFT JOIN games g ON g.id=e.game_id").Joins("LEFT JOIN stream_sessions s ON s.id=e.session_id").Joins("LEFT JOIN videos v ON v.bvid=e.bv_id").
		Select(`e.occurred_ms,e.event_kind,e.entry,e.device,e.action,e.visit_key,e.game_id,g.name,e.session_id,s.title,s.stream_date,e.variant,e.bv_id,e.part,e.start_sec,v.owner_name`)
	if f.GameID != 0 {
		query = query.Where("e.game_id = ?", f.GameID)
	}
	if f.SessionID != 0 {
		query = query.Where("e.session_id = ?", f.SessionID)
	}
	for field, value := range map[string]string{"event_kind": f.Kind, "action": f.Action, "entry": f.Entry, "device": f.Device, "variant": f.Variant, "bv_id": f.BVID, "visit_key": f.VisitKey} {
		if value != "" {
			query = query.Where("e."+field+" = ?", value)
		}
	}
	if f.Search != "" {
		term := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(strings.ToLower(f.Search)) + "%"
		query = query.Where(`(lower(g.name) LIKE ? ESCAPE '!' OR lower(s.title) LIKE ? ESCAPE '!' OR s.stream_date LIKE ? ESCAPE '!' OR lower(e.bv_id) LIKE ? ESCAPE '!')`, term, term, term, term)
	}
	order := "e.occurred_ms DESC, e.event_id DESC"
	if f.VisitKey != "" {
		order = "e.occurred_ms, e.event_id"
	}
	return visitPage[VisitDetail](query.Order(order), f)
}

type VisitPath struct {
	VisitKey    string `json:"visit_key"`
	FirstMS     int64  `json:"first_ms"`
	LastMS      int64  `json:"last_ms"`
	Games       int64  `json:"games"`
	PageViews   int64  `json:"page_views"`
	GameOpens   int64  `json:"game_opens"`
	ReplayOpens int64  `json:"replay_opens"`
}

func ReadVisitPaths(ctx context.Context, db *gorm.DB, f VisitQuery) (VisitPage[VisitPath], error) {
	q := db.WithContext(ctx).Model(&VisitEvent{}).Where("occurred_ms BETWEEN ? AND ? AND visit_key<>''", f.StartMS, f.EndMS).
		Select(`visit_key,MIN(occurred_ms) AS first_ms,MAX(occurred_ms) AS last_ms,
 COUNT(DISTINCT game_id) FILTER (WHERE event_kind='game_open') AS games,` + breakdownCounts).
		Group("visit_key").Order("last_ms DESC,visit_key")
	return visitPage[VisitPath](q, f)
}

type VisitRank struct {
	GameID     uint   `json:"game_id,omitempty"`
	SessionID  uint   `json:"session_id,omitempty"`
	BVID       string `json:"bvid,omitempty"`
	Name       string `json:"name"`
	StreamDate string `json:"stream_date,omitempty"`
	OwnerName  string `json:"owner_name,omitempty"`
	LastMS     int64  `json:"last_ms"`
	Count      int64  `json:"count"`
	Official   int64  `json:"official"`
	Clean      int64  `json:"clean"`
	Danmaku    int64  `json:"danmaku"`
}

func ReadVisitRankings(ctx context.Context, db *gorm.DB, f VisitQuery, group string, daily bool) (VisitPage[VisitRank], error) {
	tx := db.WithContext(ctx)
	events := tx.Model(&VisitEvent{}).Where("occurred_ms BETWEEN ? AND ?", f.StartMS, f.EndMS)
	metrics := "MAX(occurred_ms) AS last_ms,COUNT(*) AS count," + visitVersions
	if daily {
		events = tx.Model(&VisitDaily{}).Where("day BETWEEN ? AND ?", visitDay(f.StartMS), visitDay(f.EndMS))
		metrics = `MAX(day)*86400000-28800000 AS last_ms,SUM(count) AS count,` + dailyVersions
	}
	key, join, fields := "session_id", "LEFT JOIN stream_sessions s ON s.id=r.session_id", "s.title AS name,s.stream_date"
	if group == "games" {
		events = events.Where("event_kind='game_open'")
		key, join, fields = "game_id", "LEFT JOIN games g ON g.id=r.game_id", "g.name"
	} else {
		events = events.Where("event_kind IN ('replay_open','version_select')")
		if group == "sources" {
			events = events.Where("bv_id<>''")
			key, join, fields = "bv_id", "LEFT JOIN videos v ON v.bvid=r.bv_id", "v.title AS name,v.owner_name,v.stream_date"
		}
	}
	ranks := events.Select(key + ", " + metrics).Group(key)
	q := tx.Table("(?) AS r", ranks).Joins(join).Select("r.*, " + fields).Order("r.count DESC,r.last_ms DESC,r." + key)
	return visitPage[VisitRank](q, f)
}

const dailyVersions = `COALESCE(SUM(count) FILTER (WHERE variant='official'),0) AS official,
 COALESCE(SUM(count) FILTER (WHERE variant='clean'),0) AS clean,
 COALESCE(SUM(count) FILTER (WHERE variant='danmaku'),0) AS danmaku`

type VisitHistory struct {
	Trend        []VisitTrendPoint `json:"trend"`
	Today        VisitCounts       `json:"today"`
	Yesterday    VisitCounts       `json:"yesterday"`
	Week         VisitCounts       `json:"week"`
	PreviousWeek VisitCounts       `json:"previous_week"`
}

func ReadVisitHistory(ctx context.Context, db *gorm.DB, now time.Time) (VisitHistory, error) {
	var h VisitHistory
	today := visitDay(now.UnixMilli())
	var rows []struct {
		Day int64
		VisitCounts
	}
	err := db.WithContext(ctx).Model(&VisitDaily{}).Where("day BETWEEN ? AND ?", today-dailyDays+1, today).
		Select(`day,COALESCE(SUM(count) FILTER (WHERE event_kind='page_view'),0) AS page_views,
 COALESCE(SUM(count) FILTER (WHERE event_kind='game_open'),0) AS game_opens,
 COALESCE(SUM(count) FILTER (WHERE event_kind IN ('replay_open','version_select')),0) AS replay_opens,
 COALESCE(SUM(count) FILTER (WHERE event_kind='version_select'),0) AS version_selects,` + dailyVersions).
		Group("day").Order("day").Scan(&rows).Error
	if err != nil {
		return h, err
	}
	// 从首个有记录的自然日开始补零，不把尚未采集的历史画成零。
	h.Trend = []VisitTrendPoint{}
	if len(rows) == 0 {
		return h, nil
	}
	for d := rows[0].Day; d <= today; d++ {
		h.Trend = append(h.Trend, VisitTrendPoint{StartUnix: dayStart(d) / 1000})
	}
	for _, row := range rows {
		h.Trend[row.Day-rows[0].Day].VisitCounts = row.VisitCounts
		age := today - row.Day
		if age == 0 {
			h.Today = row.VisitCounts
			continue
		}
		if age == 1 {
			h.Yesterday = row.VisitCounts
		}
		if age <= 7 {
			h.Week.add(row.VisitCounts)
		} else if age <= 14 {
			h.PreviousWeek.add(row.VisitCounts)
		}
	}
	return h, nil
}
