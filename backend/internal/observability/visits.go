package observability

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const visitRetention = 7 * 24 * time.Hour

// VisitEvent 只存已校验的匿名操作。EventID 每次操作独立生成，只在重试时复用。
// SessionID 是直播场次编号。回放可另带来源游戏，VisitKey 只用于短期匿名会话。
type VisitEvent struct {
	EventID    string `gorm:"primaryKey;not null;size:64" json:"-"`
	OccurredMS int64  `gorm:"not null;index:idx_visit_time"`
	EventKind  string `gorm:"not null;size:16"`
	Client     Client `gorm:"not null;size:16"`
	SessionID  uint   `gorm:"not null"`
	GameID     uint   `gorm:"not null"`
	Variant    string `gorm:"not null;size:16"`
	Entry      string `gorm:"not null;default:'';size:16"`
	Device     string `gorm:"not null;default:'';size:16"`
	Action     string `gorm:"not null;default:'';size:16"`
	BVID       string `gorm:"not null;default:'';size:32"`
	Part       int    `gorm:"not null;default:0"`
	StartSec   *int
	VisitKey   string `gorm:"not null;default:'';size:32;index:idx_visit_key"`
}

func (VisitEvent) TableName() string { return "visit_events" }

func AddVisit(ctx context.Context, db *gorm.DB, e VisitEvent) error {
	if db == nil {
		return errors.New("访问统计数据库未初始化")
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		inserted := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "event_id"}}, DoNothing: true}).Create(&e)
		if inserted.Error != nil || inserted.RowsAffected == 0 {
			return inserted.Error
		}
		return addDaily(tx, e)
	})
}

// CleanupVisits 每次最多清理一批。满批时通知调用方在下个刷新周期继续。
func CleanupVisits(ctx context.Context, db *gorm.DB, now time.Time) (bool, error) {
	if db == nil {
		return false, errors.New("访问统计数据库未初始化")
	}
	db = db.WithContext(ctx)
	expired := db.Model(&VisitEvent{}).Select("event_id").
		Where("occurred_ms <= ?", now.Add(-visitRetention).UnixMilli()).Order("occurred_ms").Limit(cleanupBatch)
	result := db.Where("event_id IN (?)", expired).Delete(&VisitEvent{})
	if result.Error != nil {
		return false, result.Error
	}
	more, err := cleanupDaily(db, now)
	return result.RowsAffected == cleanupBatch || more, err
}

// ReplayOpens 包含 VersionSelects。按版本分布的分母为全部跳转次数。
type VisitCounts struct {
	PageViews      int64 `json:"page_views"`
	GameOpens      int64 `json:"game_opens"`
	ReplayOpens    int64 `json:"replay_opens"`
	VersionSelects int64 `json:"version_selects"`
	Official       int64 `json:"official"`
	Clean          int64 `json:"clean"`
	Danmaku        int64 `json:"danmaku"`
}

func (c *VisitCounts) add(v VisitCounts) {
	c.PageViews += v.PageViews
	c.GameOpens += v.GameOpens
	c.ReplayOpens += v.ReplayOpens
	c.VersionSelects += v.VersionSelects
	c.Official += v.Official
	c.Clean += v.Clean
	c.Danmaku += v.Danmaku
}

type VisitTrendPoint struct {
	StartUnix int64 `json:"start_unix"`
	VisitCounts
}

type VisitGame struct {
	GameID uint   `json:"game_id"`
	Name   string `json:"name"`
	Count  int64  `json:"count"`
}

type VisitSession struct {
	SessionID  uint   `json:"session_id"`
	Title      string `json:"title"`
	StreamDate string `json:"stream_date"`
	Count      int64  `json:"count"`
	Official   int64  `json:"official"`
	Clean      int64  `json:"clean"`
	Danmaku    int64  `json:"danmaku"`
}

type VisitOverview struct {
	Audience  VisitAudience     `json:"audience"`
	AsOf      time.Time         `json:"as_of"`
	PeriodSec int64             `json:"period_sec"`
	Summary   VisitCounts       `json:"summary"`
	Trend     []VisitTrendPoint `json:"trend"`
	Games     []VisitGame       `json:"games"`
	Sessions  []VisitSession    `json:"sessions"`
}

func overviewWindow(now time.Time, window time.Duration) (start, period, n int64, err error) {
	switch window {
	case 5 * time.Minute, time.Hour:
		period = minuteSeconds
	case 24 * time.Hour, 7 * 24 * time.Hour:
		period = hourSeconds
	default:
		return 0, 0, 0, errors.New("不支持的监控区间")
	}
	n = int64(window/time.Second) / period
	start = now.UTC().Truncate(time.Duration(period)*time.Second).Unix() - (n-1)*period
	return start, period, n, nil
}

const visitVersions = `
	COUNT(*) FILTER (WHERE variant = 'official') AS official,
	COUNT(*) FILTER (WHERE variant = 'clean') AS clean,
	COUNT(*) FILTER (WHERE variant = 'danmaku') AS danmaku`

// ReadVisits 在同一快照内统计趋势和排行，避免并发上报使它们互相矛盾。
// 先按业务 ID 聚合并截取前十，再关联名称。已删除的游戏或场次仍保留历史次数。
func ReadVisits(ctx context.Context, db *gorm.DB, now time.Time, window time.Duration) (VisitOverview, error) {
	if db == nil {
		return VisitOverview{}, errors.New("访问统计数据库未初始化")
	}
	start, period, n, err := overviewWindow(now, window)
	if err != nil {
		return VisitOverview{}, err
	}
	o := VisitOverview{
		AsOf: now.UTC(), PeriodSec: period, Trend: make([]VisitTrendPoint, n),
		Games: []VisitGame{}, Sessions: []VisitSession{},
	}
	for i := range o.Trend {
		o.Trend[i].StartUnix = start + int64(i)*period
	}
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		events := func() *gorm.DB {
			return tx.Model(&VisitEvent{}).Where("occurred_ms BETWEEN ? AND ?", start*1000, now.UnixMilli())
		}
		var points []struct {
			Bucket int
			VisitCounts
		}
		if err := events().Select(`
			(occurred_ms - ?) / ? AS bucket,
			COUNT(*) FILTER (WHERE event_kind = 'page_view') AS page_views,
			COUNT(*) FILTER (WHERE event_kind = 'game_open') AS game_opens,
			COUNT(*) FILTER (WHERE event_kind IN ('replay_open', 'version_select')) AS replay_opens,
			COUNT(*) FILTER (WHERE event_kind = 'version_select') AS version_selects, `+visitVersions,
			start*1000, period*1000).Group("bucket").Scan(&points).Error; err != nil {
			return err
		}
		for _, p := range points {
			o.Trend[p.Bucket].VisitCounts = p.VisitCounts
			o.Summary.add(p.VisitCounts)
		}
		if err := readAudience(tx, start*1000, now, &o.Audience); err != nil {
			return err
		}
		if o.Summary.GameOpens > 0 {
			top := events().Where("event_kind = 'game_open'").Select("game_id, COUNT(*) AS count").
				Group("game_id").Order("count DESC, game_id").Limit(10)
			if err := tx.Table("(?) AS r", top).Select("r.*, COALESCE(g.name, '') AS name").
				Joins("LEFT JOIN games g ON g.id = r.game_id").
				Order("r.count DESC, r.game_id").Scan(&o.Games).Error; err != nil {
				return err
			}
		}
		if o.Summary.ReplayOpens > 0 {
			top := events().Where("event_kind IN ('replay_open', 'version_select')").
				Select("session_id, COUNT(*) AS count, " + visitVersions).
				Group("session_id").Order("count DESC, session_id").Limit(10)
			return tx.Table("(?) AS r", top).
				Select("r.*, COALESCE(s.title, '') AS title, COALESCE(s.stream_date, '') AS stream_date").
				Joins("LEFT JOIN stream_sessions s ON s.id = r.session_id").
				Order("r.count DESC, r.session_id").Scan(&o.Sessions).Error
		}
		return nil
	}, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return VisitOverview{}, err
	}
	return o, nil
}
