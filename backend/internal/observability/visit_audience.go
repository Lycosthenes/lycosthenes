package observability

import (
	"time"

	"gorm.io/gorm"
)

type VisitBreakdown struct {
	Value       string `json:"value"`
	PageViews   int64  `json:"page_views"`
	GameOpens   int64  `json:"game_opens"`
	ReplayOpens int64  `json:"replay_opens"`
}

type VisitAudience struct {
	LastMS         int64            `json:"last_ms"`
	Active         int64            `json:"active"`
	Today          int64            `json:"today"`
	Visits         int64            `json:"visits"`
	Multiple       int64            `json:"multiple"`
	Unlinked       int64            `json:"unlinked"`
	OpenedPairs    int64            `json:"opened_pairs"`
	ConvertedPairs int64            `json:"converted_pairs"`
	RepeatedPairs  int64            `json:"repeated_pairs"`
	Entries        []VisitBreakdown `json:"entries" gorm:"-"`
	Devices        []VisitBreakdown `json:"devices" gorm:"-"`
	Actions        []VisitBreakdown `json:"actions" gorm:"-"`
}

const breakdownCounts = `COUNT(*) FILTER (WHERE event_kind = 'page_view') AS page_views,
 COUNT(*) FILTER (WHERE event_kind = 'game_open') AS game_opens,
 COUNT(*) FILTER (WHERE event_kind IN ('replay_open', 'version_select')) AS replay_opens`

func readAudience(tx *gorm.DB, start int64, now time.Time, a *VisitAudience) error {
	end := now.UnixMilli()
	active, today := now.Add(-30*time.Minute).UnixMilli(), dayStart(visitDay(end))
	// 活跃与今日始终用各自的窗口，其他指标随所选时段变化。
	if err := tx.Raw(`WITH events AS (
 SELECT occurred_ms,event_kind,visit_key,game_id,entry FROM visit_events WHERE occurred_ms BETWEEN ? AND ?
 ), selected AS (SELECT * FROM events WHERE occurred_ms >= ?),
 visits AS (SELECT visit_key, COUNT(*) AS n FROM selected WHERE visit_key <> '' GROUP BY visit_key),
 pairs AS (SELECT visit_key,game_id,
 COUNT(*) FILTER (WHERE event_kind='game_open') AS opens,
 MIN(occurred_ms) FILTER (WHERE event_kind='game_open') AS first_open,
 MAX(occurred_ms) FILTER (WHERE event_kind IN ('replay_open','version_select') AND entry IN ('game_page','game_modal')) AS last_jump
 FROM selected WHERE visit_key <> '' AND game_id > 0 GROUP BY visit_key,game_id)
 SELECT (SELECT COALESCE(MAX(occurred_ms),0) FROM selected) AS last_ms,
 (SELECT COUNT(DISTINCT visit_key) FROM events WHERE occurred_ms >= ? AND visit_key <> '') AS active,
 (SELECT COUNT(DISTINCT visit_key) FROM events WHERE occurred_ms >= ? AND visit_key <> '') AS today,
 (SELECT COUNT(*) FROM visits) AS visits, (SELECT COUNT(*) FROM visits WHERE n>1) AS multiple,
 (SELECT COUNT(*) FROM selected WHERE visit_key='') AS unlinked,
 COUNT(*) FILTER (WHERE opens>0) AS opened_pairs,
 COUNT(*) FILTER (WHERE opens>1) AS repeated_pairs,
 COUNT(*) FILTER (WHERE first_open<last_jump) AS converted_pairs FROM pairs`,
		min(start, active, today), end, start, active, today).Scan(a).Error; err != nil {
		return err
	}
	for _, dim := range []struct {
		column string
		rows   *[]VisitBreakdown
	}{{"entry", &a.Entries}, {"device", &a.Devices}, {"action", &a.Actions}} {
		q := tx.Model(&VisitEvent{}).Where("occurred_ms BETWEEN ? AND ?", start, end)
		if dim.column == "action" {
			q = q.Where("event_kind IN ('replay_open','version_select')")
		}
		*dim.rows = []VisitBreakdown{}
		if err := q.Select(dim.column + " AS value, " + breakdownCounts).Group(dim.column).Order("COUNT(*) DESC, value").Scan(dim.rows).Error; err != nil {
			return err
		}
	}
	return nil
}
