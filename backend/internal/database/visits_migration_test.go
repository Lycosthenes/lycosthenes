package database

import (
	"path/filepath"
	"slices"
	"testing"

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
	if !slices.Equal(names, []string{"client", "event_id", "event_kind", "game_id", "occurred_ms", "session_id", "variant"}) {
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
