package database

import (
	"path/filepath"
	"testing"

	"biliup-clip/backend/internal/model"
)

func TestCatalogIdentityUpgrade(t *testing.T) {
	db := migrationDB(t, filepath.Join(t.TempDir(), "catalog.db"))
	// Simulate the pre-migration table, including two roots and a similarly named Steam game.
	for _, sql := range []string{
		"CREATE TABLE games(id INTEGER PRIMARY KEY, type TEXT, parent_id INTEGER, name TEXT, name_en TEXT, steam_app_id INTEGER)",
		"INSERT INTO games VALUES (1,'steam',NULL,'Minecraft Dungeons','Minecraft Dungeons',12),(2,'non_steam',NULL,'Minecraft','Minecraft',NULL),(42,'non_steam',NULL,'我的世界','Minecraft',NULL),(43,'non_steam',42,'RLCraft','',NULL)",
	} {
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := migrateGameCatalogIdentity(db); err != nil {
			t.Fatal(err)
		}
		var root model.Game
		if err := db.Where("catalog_key = ?", model.CatalogMinecraft).First(&root).Error; err != nil || root.ID != 42 {
			t.Fatalf("wrong parent %+v %v", root, err)
		}
		if err := db.Exec("UPDATE games SET name='新版', name_en='' WHERE id=42").Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, col := range []string{"catalog_key", "modrinth_id"} {
		if err := db.Exec("UPDATE games SET " + col + "='dup' WHERE id IN (1,2)").Error; err == nil {
			t.Errorf("missing unique index on %s", col)
		}
	}
}

func TestCatalogSeedReusesLocalizedMinecraft(t *testing.T) {
	db := migrationDB(t, filepath.Join(t.TempDir(), "legacy.db"))
	if err := db.AutoMigrate(&model.Game{}); err != nil {
		t.Fatal(err)
	}
	g := model.Game{Name: "我的世界", Type: model.GameTypeNonSteam}
	if err := db.Create(&g).Error; err != nil {
		t.Fatal(err)
	}
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	var roots []model.Game
	if err := minecraftRoots(db).Find(&roots).Error; err != nil || len(roots) != 1 || roots[0].ID != g.ID || roots[0].CatalogKey == nil {
		t.Fatalf("%+v %v", roots, err)
	}
}
