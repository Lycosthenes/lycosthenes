package database

import (
	"fmt"

	"biliup-clip/backend/internal/model"
	"gorm.io/gorm"
)

// SQLite 和 PostgreSQL 使用相同的外键和复合主键。旧字段继续兼容工作台和历史草稿。
func migrateGameSources(tx *gorm.DB) error {
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS game_sources (
 game_id BIGINT NOT NULL REFERENCES games(id) ON DELETE CASCADE,
 source VARCHAR(40) NOT NULL, external_id VARCHAR(192) NOT NULL,
 match_method VARCHAR(24) NOT NULL, verified BOOLEAN NOT NULL DEFAULT FALSE,
 PRIMARY KEY (game_id,source), UNIQUE(source,external_id),
 CHECK (source<>'' AND external_id<>''))`,
		`CREATE TABLE IF NOT EXISTS source_snapshots (
 source VARCHAR(40) NOT NULL, external_id VARCHAR(192) NOT NULL,
 payload TEXT NOT NULL, synced_at TIMESTAMP NOT NULL,
 PRIMARY KEY(source,external_id), FOREIGN KEY(source,external_id)
 REFERENCES game_sources(source,external_id) ON DELETE CASCADE)`,
	} {
		if err := tx.Exec(ddl).Error; err != nil {
			return err
		}
	}
	var games []model.Game
	if err := tx.Order("id").Find(&games).Error; err != nil {
		return err
	}
	for _, g := range games {
		if err := model.SyncGameSources(tx, g, "legacy"); err != nil {
			return fmt.Errorf("来源迁移失败 #%d: %w", g.ID, err)
		}
	}
	return nil
}

func migrateGameMetadata(tx *gorm.DB) error {
	if !tx.Migrator().HasColumn(&model.Game{}, "LockedFields") {
		if err := tx.Migrator().AddColumn(&model.Game{}, "LockedFields"); err != nil {
			return err
		}
	}
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS game_names (
 game_id BIGINT NOT NULL REFERENCES games(id) ON DELETE CASCADE,
 kind VARCHAR(16) NOT NULL, name VARCHAR(512) NOT NULL, position INTEGER NOT NULL,
 PRIMARY KEY(game_id,kind,name))`,
		`CREATE INDEX IF NOT EXISTS idx_game_names_name ON game_names(name)`,
		`CREATE TABLE IF NOT EXISTS platforms (code VARCHAR(128) PRIMARY KEY, name VARCHAR(128) NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS genres (name VARCHAR(256) PRIMARY KEY)`,
		`CREATE TABLE IF NOT EXISTS game_platforms (
 game_id BIGINT NOT NULL REFERENCES games(id) ON DELETE CASCADE,
 platform_code VARCHAR(128) NOT NULL REFERENCES platforms(code), position INTEGER NOT NULL,
 PRIMARY KEY(game_id,platform_code))`,
		`CREATE INDEX IF NOT EXISTS idx_game_platforms_code ON game_platforms(platform_code)`,
		`CREATE TABLE IF NOT EXISTS game_genres (
 game_id BIGINT NOT NULL REFERENCES games(id) ON DELETE CASCADE,
 genre VARCHAR(256) NOT NULL REFERENCES genres(name), position INTEGER NOT NULL,
 PRIMARY KEY(game_id,genre))`,
		`CREATE INDEX IF NOT EXISTS idx_game_genres_genre ON game_genres(genre)`,
		`CREATE TABLE IF NOT EXISTS game_channels (
 game_id BIGINT NOT NULL REFERENCES games(id) ON DELETE CASCADE,
 channel VARCHAR(40) NOT NULL, PRIMARY KEY(game_id,channel))`,
	} {
		if err := tx.Exec(ddl).Error; err != nil {
			return err
		}
	}
	var games []model.Game
	if err := tx.Order("id").Find(&games).Error; err != nil {
		return err
	}
	for _, g := range games {
		if err := model.SyncGameMetadata(tx, g); err != nil {
			return fmt.Errorf("游戏资料迁移失败 #%d: %w", g.ID, err)
		}
	}
	return nil
}
