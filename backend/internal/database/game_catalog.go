package database

import (
	"errors"

	"biliup-clip/backend/internal/model"
	"gorm.io/gorm"
)

// 旧库可能同时有中文和英文条目。优先沿用子项最多的父游戏，不能根据本机 ID 或模糊别名判断。
// v2 预置时旧库不一定已有 catalog_key 列。
func minecraftRoots(db *gorm.DB) *gorm.DB {
	return db.Where("type = ? AND parent_id IS NULL AND steam_app_id IS NULL", model.GameTypeNonSteam).
		Where("(LOWER(TRIM(name)) IN ? OR LOWER(TRIM(name_en)) = ?)", []string{"minecraft", "我的世界"}, "minecraft").
		Order("(SELECT COUNT(*) FROM games AS child WHERE child.parent_id = games.id) DESC").Order("games.id")
}

func migrateGameCatalogIdentity(tx *gorm.DB) error {
	m := tx.Migrator()
	for _, field := range []string{"CatalogKey", "ModrinthID"} {
		if !m.HasColumn(&model.Game{}, field) {
			if err := m.AddColumn(&model.Game{}, field); err != nil {
				return err
			}
		}
		if !m.HasIndex(&model.Game{}, field) {
			if err := m.CreateIndex(&model.Game{}, field); err != nil {
				return err
			}
		}
	}
	var count int64
	if err := tx.Model(&model.Game{}).Where("catalog_key = ?", model.CatalogMinecraft).Count(&count).Error; err != nil || count != 0 {
		return err
	}
	var root model.Game
	err := minecraftRoots(tx).Where("catalog_key IS NULL").First(&root).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return tx.Model(&root).UpdateColumn("catalog_key", model.CatalogMinecraft).Error
}
