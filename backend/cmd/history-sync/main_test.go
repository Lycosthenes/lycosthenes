package main

import (
	"testing"

	"biliup-clip/backend/internal/database"
	"biliup-clip/backend/internal/model"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestCursorErrorsAreNotTreatedAsFirstPage(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := loadCursor(db, "cursor"); err == nil {
		t.Fatal("missing cursor table treated as first page")
	}
	if err := db.AutoMigrate(&model.AppSetting{}); err != nil {
		t.Fatal(err)
	}
	if next, err := loadCursor(db, "cursor"); err != nil || next != 0 {
		t.Fatal(next, err)
	}
	for _, value := range []string{"-3", "bad", "123"} {
		if err := database.SetSetting(db, "cursor", value); err != nil {
			t.Fatal(err)
		}
		next, err := loadCursor(db, "cursor")
		if value == "123" {
			if err != nil || next != 123 {
				t.Fatal(next, err)
			}
		} else if err == nil {
			t.Fatalf("bad cursor %q accepted", value)
		}
	}
}
