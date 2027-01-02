package database

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"biliup-clip/backend/internal/observability"
)

func TestUpgradeVisitEventsFromV5(t *testing.T) {
	db := migrationDB(t, filepath.Join(t.TempDir(), "before-visits.db"))
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrator().DropTable(&observability.VisitEvent{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Where("version >= ?", 6).Delete(&schemaMigration{}).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	if !db.Migrator().HasIndex(&observability.VisitEvent{}, "idx_visit_time") {
		t.Fatal("missing retention and range index")
	}
	columns, err := db.Migrator().ColumnTypes(&observability.VisitEvent{})
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(columns))
	for i, col := range columns {
		names[i] = col.Name()
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"action", "bv_id", "client", "device", "entry", "event_id", "event_kind", "game_id", "occurred_ms", "part", "session_id", "start_sec", "variant", "visit_key"}) {
		t.Fatalf("unexpected anonymous event columns: %v", names)
	}
	e := observability.VisitEvent{EventID: "received", Client: observability.ClientWeb, OccurredMS: 1, EventKind: "game_open", GameID: 11}
	if err := observability.AddVisit(t.Context(), db, e); err != nil {
		t.Fatal(err)
	}
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	var got observability.VisitEvent
	if err := db.First(&got).Error; err != nil || got != e {
		t.Fatalf("restart: %+v, %v", got, err)
	}
	if version, err := schemaVersion(db); err != nil || version != len(migrations) {
		t.Fatalf("version: %d, %v", version, err)
	}
}

func TestVisitUpgradeFromV8(t *testing.T) {
	db := migrationDB(t, filepath.Join(t.TempDir(), "visits-v8.db"))
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"DELETE FROM schema_migrations WHERE version>=9", "DROP TABLE visit_daily", "DROP TABLE visit_events",
		"CREATE TABLE visit_events(event_id text NOT NULL PRIMARY KEY,occurred_ms integer NOT NULL,event_kind text NOT NULL,client text NOT NULL,session_id integer NOT NULL,game_id integer NOT NULL,variant text NOT NULL)"} {
		if err := db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i, ms := range []int64{time.Now().UnixMilli(), time.Now().UnixMilli(), 1} {
		if err := db.Exec("INSERT INTO visit_events VALUES(?,?,'game_open','web',0,123,'')", i, ms).Error; err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := migrate(db); err != nil {
			t.Fatal(err)
		}
	}
	var row observability.VisitDaily
	if err := db.First(&row).Error; err != nil || row.Count != 2 || row.GameID != 123 {
		t.Fatal(row, err)
	}
	var event observability.VisitEvent
	if err := db.First(&event).Error; err != nil || event.VisitKey != "" || event.Entry != "" || event.StartSec != nil {
		t.Fatal(event, err)
	}
	if !db.Migrator().HasIndex(&event, "idx_visit_key") {
		t.Fatal("missing visit key index")
	}
}
