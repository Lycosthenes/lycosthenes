package observability

import (
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 日汇总保留 90 个 UTC+8 自然日。只保留内容计数，不留会话、精确时刻或跨内容关系。
const dayMS int64 = 86400000
const zoneMS int64 = 8 * 3600000
const dailyDays = 90

func visitDay(ms int64) int64  { return (ms + zoneMS) / dayMS }
func dayStart(day int64) int64 { return day*dayMS - zoneMS }

type VisitDaily struct {
	Day       int64  `gorm:"primaryKey;autoIncrement:false"`
	EventKind string `gorm:"primaryKey;size:16"`
	GameID    uint   `gorm:"primaryKey;autoIncrement:false"`
	SessionID uint   `gorm:"primaryKey;autoIncrement:false"`
	Variant   string `gorm:"primaryKey;size:16"`
	BVID      string `gorm:"primaryKey;size:32"`
	Count     int64  `gorm:"not null"`
}

func (VisitDaily) TableName() string { return "visit_daily" }

func MigrateVisitAnalytics(tx *gorm.DB) error {
	if err := tx.AutoMigrate(&VisitEvent{}, &VisitDaily{}); err != nil {
		return err
	}
	// 只在升级事务内执行一次。旧回放缺少 BV，不推算具体片源。
	return tx.Exec(`INSERT INTO visit_daily(day,event_kind,game_id,session_id,variant,bv_id,count)
 SELECT (occurred_ms+28800000)/86400000,event_kind,
 CASE WHEN event_kind='game_open' THEN game_id ELSE 0 END,session_id,variant,bv_id,COUNT(*)
 FROM visit_events WHERE occurred_ms > ? GROUP BY 1,2,3,4,5,6
 ON CONFLICT DO NOTHING`, time.Now().Add(-visitRetention).UnixMilli()).Error
}

func addDaily(tx *gorm.DB, e VisitEvent) error {
	row := VisitDaily{Day: visitDay(e.OccurredMS), EventKind: e.EventKind, SessionID: e.SessionID, Variant: e.Variant, BVID: e.BVID, Count: 1}
	if e.EventKind == "game_open" {
		row.GameID = e.GameID
	}
	return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "day"}, {Name: "event_kind"}, {Name: "game_id"}, {Name: "session_id"}, {Name: "variant"}, {Name: "bv_id"}},
		DoUpdates: clause.Assignments(map[string]any{"count": gorm.Expr("visit_daily.count + 1")})}).Create(&row).Error
}

func cleanupDaily(db *gorm.DB, now time.Time) (bool, error) {
	const keys = "day,event_kind,game_id,session_id,variant,bv_id"
	expired := db.Model(&VisitDaily{}).Select(keys).Where("day < ?", visitDay(now.UnixMilli())-dailyDays+1).Order("day").Limit(cleanupBatch)
	result := db.Where("("+keys+") IN (?)", expired).Delete(&VisitDaily{})
	return result.RowsAffected == cleanupBatch, result.Error
}
