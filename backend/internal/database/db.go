package database

import (
	"log"
	"os"
	"path/filepath"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"

	"github.com/glebarez/sqlite"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func Init(cfg *config.Config) (*gorm.DB, error) {
	var dialector gorm.Dialector

	if cfg.DatabaseURL != "" {
		log.Println("[DB] Connecting to PostgreSQL...")
		dialector = postgres.Open(cfg.DatabaseURL)
	} else {
		if err := os.MkdirAll(filepath.Dir(cfg.SQLitePath), 0o755); err != nil {
			return nil, err
		}
		log.Printf("[DB] DATABASE_URL not set, using local SQLite at %s (WAL mode, 32MB cache)\n", cfg.SQLitePath)
		dialector = sqlite.Open(cfg.SQLitePath + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=cache_size(-32000)&_pragma=temp_store(MEMORY)&_pragma=mmap_size(67108864)")
	}

	gormLogger := logger.New(
		log.New(os.Stdout, "", log.LstdFlags),
		logger.Config{
			SlowThreshold:             slowQueryThreshold,
			LogLevel:                  logger.Warn,
			IgnoreRecordNotFoundError: true,
			Colorful:                  false,
		},
	)
	db, err := gorm.Open(dialector, &gorm.Config{
		Logger: newQueryLogger(gormLogger, dialector.Name() == "sqlite"),
	})
	if err != nil {
		return nil, err
	}

	if err := migrate(db); err != nil {
		if conn, connErr := db.DB(); connErr == nil {
			_ = conn.Close()
		}
		return nil, err
	}
	return db, nil
}

// GetSetting 读取本地持久化配置项
func GetSetting(db *gorm.DB, key string) string {
	var row model.AppSetting
	if err := db.Where("key = ?", key).First(&row).Error; err != nil {
		return ""
	}
	return row.Value
}

// SetSetting 写入或更新本地持久化配置项
func SetSetting(db *gorm.DB, key, value string) error {
	row := model.AppSetting{Key: key, Value: value}
	return db.Save(&row).Error
}

// DeleteSetting 删除本地持久化配置项
func DeleteSetting(db *gorm.DB, key string) error {
	return db.Where("key = ?", key).Delete(&model.AppSetting{}).Error
}
