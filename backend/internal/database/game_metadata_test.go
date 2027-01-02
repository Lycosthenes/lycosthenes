package database

import (
	"biliup-clip/backend/internal/model"
	"errors"
	"gorm.io/gorm"
	"path/filepath"
	"testing"
)

func TestGameMetadataUpgradeAndEdits(t *testing.T) {
	db := migrationDB(t, filepath.Join(t.TempDir(), "catalog.db"))
	if err := db.AutoMigrate(&model.Game{}); err != nil {
		t.Fatal(err)
	}
	app, bgm := int64(707), 301
	game := model.Game{Type: "steam", Name: "示例", NameEN: "Example", Aliases: "Ex,别称,ex", Genres: "动作,冒险", Platforms: "Steam,Nintendo Switch,Mobile / PC", SteamAppID: &app, BangumiID: &bgm}
	if err := db.Create(&game).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("ALTER TABLE games DROP COLUMN locked_fields").Error; err != nil {
		t.Fatal(err)
	}
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	read := func(g model.Game) model.Game {
		t.Helper()
		items := []model.Game{g}
		if err := model.LoadCatalog(db, items); err != nil {
			t.Fatal(err)
		}
		return items[0]
	}
	got := read(game)
	if len(got.Sources) != 2 || got.Sources[0].ExternalID != "301" || got.Sources[1].ExternalID != "707" || got.Platforms != "PC,Switch,手游" || got.Aliases != "Ex,别称" || got.Genres != "动作,冒险" || len(got.Channels) != 1 || got.Channels[0] != "steam" || got.EntityType != "game" {
		t.Fatalf("%+v", got)
	}
	assertCount := func(table string, id uint, n int64) {
		t.Helper()
		var c int64
		if err := db.Table(table).Where("game_id=?", id).Count(&c).Error; err != nil || c != n {
			t.Fatalf("%s count %d != %d %v", table, c, n, err)
		}
	}
	assertCount("game_names", game.ID, 4)
	if err := db.Model(&game).Updates(map[string]any{"aliases": "新名", "platforms": "PC,Switch 2", "genres": "联机"}).Error; err != nil {
		t.Fatal(err)
	}
	got = read(game)
	if got.Platforms != "PC,Switch 2" || got.Genres != "联机" || got.Aliases != "新名" {
		t.Fatalf("metadata drift: %+v", got)
	}
	dup := model.Game{Name: "duplicate", BangumiID: &bgm, Type: "non_steam"}
	if err := db.Create(&dup).Error; !errors.Is(err, model.ErrSourceConflict) {
		t.Fatalf("duplicate not rejected %v", err)
	}
	var count int64
	if err := db.Model(&model.Game{}).Where("name='duplicate'").Count(&count).Error; err != nil || count != 0 {
		t.Fatal("failed source assignment left game")
	}
	other := model.Game{Name: "other", Type: "non_steam"}
	if err := db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	extra := []model.GameSource{{Source: "GOG", ExternalID: "ID42"}}
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := model.ReplaceExtraSources(tx, other.ID, extra); err != nil {
			return err
		}
		return tx.Save(&other).Error
	}); err != nil {
		t.Fatal(err)
	}
	if len(read(other).Channels) != 1 {
		t.Fatal("missing GOG channel")
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := model.MoveGameSources(tx, other.ID, game.ID); err != nil {
			return err
		}
		if err := tx.Delete(&other).Error; err != nil {
			return err
		}
		game.SteamAppID = nil
		game.Type = "non_steam"
		return tx.Save(&game).Error
	}); err != nil {
		t.Fatal(err)
	}
	got = read(game)
	if len(got.Sources) != 2 || len(got.Channels) != 1 || got.Channels[0] != "gog" {
		t.Fatalf("unexpected sources: %+v", got)
	}
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&game).Error; err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"game_sources", "game_names", "game_platforms", "game_genres", "game_channels"} {
		assertCount(table, game.ID, 0)
	}
}

func TestDuplicateLegacySourceRollsBack(t *testing.T) {
	db := migrationDB(t, filepath.Join(t.TempDir(), "dup.db"))
	if err := db.AutoMigrate(&model.Game{}); err != nil {
		t.Fatal(err)
	}
	b := 55
	if err := db.Create(&[]model.Game{{Name: "a", BangumiID: &b}, {Name: "b", BangumiID: &b}}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Transaction(migrateGameSources); !errors.Is(err, model.ErrSourceConflict) {
		t.Fatal(err)
	}
	if db.Migrator().HasTable("game_sources") {
		t.Fatal("partial sources left after failed migration")
	}
}
