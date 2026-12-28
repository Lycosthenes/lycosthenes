package bootstrap

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"strings"

	"biliup-clip/backend/internal/database"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/observability"
	"biliup-clip/backend/internal/pkg/steam"
	"biliup-clip/backend/internal/service"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Application 只装配 Web 进程需要的服务。CLI 不初始化管理员密钥或 AI 执行器。
type Application struct {
	*Runtime
	Monitor       *observability.Collector
	Steam         *steam.Client
	MediaCache    *service.MediaCacheService
	AI            *service.AIAutoTagService
	Alerts        *service.AlertService
	Feedback      *service.FeedbackService
	Collaboration *service.CollaborationService
	AdminToken    string
	IPHashSalt    string
}

func NewApplication(rt *Runtime) (*Application, error) {
	media, err := service.NewMediaCacheService(rt.Config.CacheDir, rt.BiliClient)
	if err != nil {
		return nil, fmt.Errorf("初始化媒体缓存: %w", err)
	}
	if err := migrateManualCoverage(rt); err != nil {
		return nil, err
	}
	salt, _, err := loadOrGenerateSetting(rt.DB, "ip_hash_salt", rt.Config.IPHashSalt, "salt-")
	if err != nil {
		return nil, fmt.Errorf("初始化 IP 哈希盐: %w", err)
	}
	token, created, err := loadOrGenerateSetting(rt.DB, "admin_token", rt.Config.AdminToken, "bclip-admin-")
	if err != nil {
		return nil, fmt.Errorf("初始化管理员密钥: %w", err)
	}
	if created {
		log.Printf("🔑 [Admin] 已自动生成并持久化本地管理员密钥（可在 .env 中通过 ADMIN_TOKEN 覆盖）: %s", token)
	}
	app := &Application{
		Monitor: observability.NewCollector(rt.DB),
		Runtime: rt, Steam: steam.NewClient(), MediaCache: media, AdminToken: token, IPHashSalt: salt,
		Alerts:        service.NewAlertService(rt.DB),
		Feedback:      service.NewFeedbackService(rt.DB, rt.ConsensusSvc),
		Collaboration: service.NewCollaborationService(rt.DB),
	}
	app.AI = service.NewAIAutoTagService(rt.Config, rt.DB, app.Steam, media, rt.ConsensusSvc)
	app.AI.SetCallSink(app.Monitor)
	app.Alerts.SetCallSink(app.Monitor)
	app.AI.SetChangeFeed(rt.Changes)
	app.AI.SetLoadShotFunc(rt.Shots.Load)
	app.AI.SetAlertService(app.Alerts)
	rt.SyncSvc.SetAlertService(app.Alerts)
	rt.SyncSvc.SetAIAutoTagService(app.AI)
	return app, nil
}

func migrateManualCoverage(rt *Runtime) error {
	var n int
	err := database.RunDataMigration(rt.DB, "manual_drafts_v1", func(tx *gorm.DB) error {
		var err error
		n, err = service.NewCollaborationService(tx).BackfillManualCoveredDrafts()
		return err
	})
	if err == nil && n > 0 {
		rt.Changes.Publish(service.DraftsChanged)
		log.Printf("[Migration] 已处理 %d 条被人工切片覆盖的历史草稿和求助", n)
	}
	return err
}

// 环境变量只在当前进程生效。并发初始化时仅首个写入者生成密钥，其余进程读取同一个值。
func loadOrGenerateSetting(db *gorm.DB, key, envVal, prefix string) (string, bool, error) {
	if v := strings.TrimSpace(envVal); v != "" {
		return v, false, nil
	}
	read := func() (string, error) {
		var row model.AppSetting
		err := db.Where("key = ?", key).Limit(1).Find(&row).Error
		return strings.TrimSpace(row.Value), err
	}
	if v, err := read(); err != nil || v != "" {
		return v, false, err
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", false, err
	}
	row := model.AppSetting{Key: key, Value: prefix + hex.EncodeToString(buf)}
	written := db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"}),
		Where:     clause.Where{Exprs: []clause.Expression{gorm.Expr("TRIM(COALESCE(app_settings.value, '')) = ''")}},
	}).Create(&row)
	if written.Error != nil {
		return "", false, written.Error
	}
	if written.RowsAffected == 1 {
		return row.Value, true, nil
	}
	v, err := read()
	if err == nil && v == "" {
		err = fmt.Errorf("配置 %s 未持久化", key)
	}
	return v, false, err
}
