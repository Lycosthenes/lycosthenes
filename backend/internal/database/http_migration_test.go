package database

import (
	"path/filepath"
	"testing"

	"biliup-clip/backend/internal/observability"
)

func TestUpgradeHTTPMonitoringFromV4(t *testing.T) {
	db := migrationDB(t, filepath.Join(t.TempDir(), "before-http.db"))
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrator().DropTable(&observability.HTTPBucket{}, &observability.HTTPException{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Where("version >= ?", 5).Delete(&schemaMigration{}).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migrate(db); err != nil {
			t.Fatal(err)
		}
		if !db.Migrator().HasIndex(&observability.HTTPBucket{}, "idx_http_bucket_time") ||
			!db.Migrator().HasIndex(&observability.HTTPException{}, "idx_http_exc_expiry") {
			t.Fatal("missing history or cleanup index")
		}
	}
}

func TestUpgradeHTTPTraceFromV6(t *testing.T) {
	db := migrationDB(t, filepath.Join(t.TempDir(), "before-trace.db"))
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	row := observability.HTTPException{EventID: "call-id", OperationID: "op-id", Stream: observability.Outbound}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	const index = "idx_http_exc_operation"
	if err := db.Migrator().DropIndex(&row, index); err != nil {
		t.Fatal(err)
	}
	if err := db.Where("version >= ?", 7).Delete(&schemaMigration{}).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migrate(db); err != nil {
			t.Fatal(err)
		}
		if !db.Migrator().HasIndex(&row, index) {
			t.Fatal("missing operation index")
		}
		var got observability.HTTPException
		if err := db.Where("operation_id = ?", row.OperationID).Take(&got).Error; err != nil || got != row {
			t.Fatalf("migration lost archived call: %+v %v", got, err)
		}
	}
}
