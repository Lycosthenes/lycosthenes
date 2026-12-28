package database

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"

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
		dialector = sqlite.Open(cfg.SQLitePath + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_pragma=cache_size(-32000)&_pragma=temp_store(MEMORY)&_pragma=mmap_size(67108864)")
	}

	gormLogger := logger.New(
		log.New(os.Stdout, "", log.LstdFlags),
		logger.Config{
			SlowThreshold:             time.Second,
			LogLevel:                  logger.Warn,
			IgnoreRecordNotFoundError: true,
			Colorful:                  false,
		},
	)
	db, err := gorm.Open(dialector, &gorm.Config{
		Logger: gormLogger,
	})
	if err != nil {
		return nil, err
	}

	initialized := false
	defer func() {
		if !initialized {
			if conn, err := db.DB(); err == nil {
				_ = conn.Close()
			}
		}
	}()
	if err := prepareActiveJobIndex(db); err != nil {
		return nil, err
	}
	if err := db.AutoMigrate(
		&model.AppSetting{},
		&model.StreamSession{},
		&model.Video{},
		&model.VideoPart{},
		&model.Game{},
		&model.Segment{},
		&model.SegmentVote{},
		&model.Contributor{},
		&model.AIAnalysisJob{},
		&model.AuditLog{},
		&model.FeedbackReport{},
		&model.FeedbackAgreement{},
		&model.GuestbookMessage{},
		&model.UnconfirmedClaimLog{},
		&model.GameIDRedirect{},
		&model.SystemAlert{},
		&model.SyncTaskRun{},
		&model.UIPreferenceStat{},
		&model.UnconfirmedRequest{},
	); err != nil {
		return nil, err
	}

	seedDefaultCategories(db)
	seedNonSteamPopularGames(db)
	backfillGamePlatforms(db)
	initialized = true
	return db, nil
}

// 旧版允许同场同时存在多条排队任务。保留运行中的任务，否则保留最早入队的任务。
// 不猜测并行中的任务是否已经向上游计费。
func prepareActiveJobIndex(db *gorm.DB) error {
	const index = "idx_ai_active_session"
	jobs := &model.AIAnalysisJob{}
	if !db.Migrator().HasTable(jobs) || db.Migrator().HasIndex(jobs, index) {
		return nil
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var rows []model.AIAnalysisJob
		if err := tx.Select("id", "session_id", "status").Where("status IN ?", []string{"running", "queued"}).
			Order("session_id, CASE WHEN status = 'running' THEN 0 ELSE 1 END, id").Find(&rows).Error; err != nil {
			return err
		}
		var cancel []uint
		for i, row := range rows {
			if i == 0 || row.SessionID != rows[i-1].SessionID {
				continue
			}
			if row.Status == "running" {
				return fmt.Errorf("场次 #%d 存在多个运行中的 AI 任务，请核对任务状态后重试迁移", row.SessionID)
			}
			cancel = append(cancel, row.ID)
		}
		if len(cancel) > 0 {
			if err := tx.Model(jobs).Where("id IN ? AND status = ?", cancel, "queued").Updates(map[string]any{
				"status": "canceled", "error_kind": service.AIErrorDuplicate, "stage": "升级时合并同场重复排队任务", "finished_at": time.Now(),
			}).Error; err != nil {
				return err
			}
		}
		return tx.Migrator().CreateIndex(jobs, index)
	})
}

// RepairVideoMetadata 在后台配置恢复之后修正历史数据，避免按环境变量误改来源。
func RepairVideoMetadata(db *gorm.DB, cfg *config.Config) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if err := backfillOrphanVideos(tx); err != nil {
			return err
		}
		return fixVideoSourceOwnership(tx, cfg)
	})
}

func fixVideoSourceOwnership(db *gorm.DB, cfg *config.Config) error {
	mid := cfg.SnapshotRuntimeSources().TargetUPMID
	if mid <= 0 {
		return nil
	}
	// 仅修正来源或版本不一致的记录。已有效的第三方版本可能经过人工校正。
	var videos []model.Video
	if err := db.Where("sync_status IS NULL OR sync_status <> ?", model.VideoSyncLocked).
		Where(`(owner_mid = ? AND (source_type <> ? OR variant IS NULL OR variant <> ?))
			OR (owner_mid <> ? AND (source_type <> ? OR variant IS NULL OR variant NOT IN ?))`,
			mid, model.SourceOfficial, model.VariantOfficial, mid, model.SourceThirdParty, []string{model.VariantClean, model.VariantDanmaku}).
		Preload("Parts", func(q *gorm.DB) *gorm.DB { return q.Select("video_id", "part_title") }).
		Find(&videos).Error; err != nil {
		return err
	}
	for _, v := range videos {
		source, variant := model.SourceOfficial, model.VariantOfficial
		if v.OwnerMID != mid {
			source = model.SourceThirdParty
			var mode, extracted string
			if src := cfg.FindBackupSourceByMID(v.OwnerMID); src != nil {
				mode, extracted = src.VariantMode, src.TitleRules.ExtractVariant(v.Title)
			}
			titles := make([]string, len(v.Parts))
			for i, p := range v.Parts {
				titles[i] = p.PartTitle
			}
			variant = service.ResolveVideoVariant(source, v.Title, mode, extracted, titles)
		}
		if err := db.Model(&model.Video{}).Where("id = ? AND (sync_status IS NULL OR sync_status <> ?)", v.ID, model.VideoSyncLocked).
			Updates(map[string]any{"source_type": source, "variant": variant}).Error; err != nil {
			return err
		}
	}
	return nil
}

// backfillOrphanVideos 自动为历史未绑定场次的视频创建或归入同一天直播场次。
func backfillOrphanVideos(db *gorm.DB) error {
	var orphans []model.Video
	if err := db.Where("session_id = 0 OR session_id IS NULL").
		Where("sync_status IS NULL OR sync_status <> ?", model.VideoSyncLocked).Find(&orphans).Error; err != nil {
		return err
	}
	for _, v := range orphans {
		dateStr := v.StreamDate
		if dateStr == "" {
			dateStr = v.PubDate.Format("2006-01-02")
		}
		var sess model.StreamSession
		err := db.Where("stream_date = ?", dateStr).First(&sess).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			sess = model.StreamSession{StreamDate: dateStr, Title: dateStr + " 直播场次"}
			if err := db.Create(&sess).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if err := db.Model(&model.Video{}).Where("id = ?", v.ID).Update("session_id", sess.ID).Error; err != nil {
			return err
		}
	}
	return nil
}

// seedDefaultCategories 初始化非 Steam 常用直播环节，开箱即用
func seedDefaultCategories(db *gorm.DB) {
	var count int64
	db.Model(&model.Game{}).Where("type = ?", model.GameTypeCategory).Count(&count)
	if count > 0 {
		return
	}

	defaults := []model.Game{
		{
			Type:    model.GameTypeCategory,
			Name:    "杂谈 / 读评论",
			Aliases: "聊天,日常,杂谈,读SC,互动",
			Genres:  "常规环节",
			Color:   "#10b981",
		},
		{
			Type:    model.GameTypeCategory,
			Name:    "看视频 / 鉴赏",
			Aliases: "看切片,一起看,二创鉴赏",
			Genres:  "常规环节",
			Color:   "#f59e0b",
		},
		{
			Type:    model.GameTypeCategory,
			Name:    "待机 / 中场休息",
			Aliases: "黑屏,片头,片尾,休息,上厕所,OP,ED",
			Genres:  "跳过环节",
			Color:   "#6b7280",
		},
	}

	for _, g := range defaults {
		db.Create(&g)
	}
	log.Println("[DB] Seeded default stream categories")
}

// seedNonSteamPopularGames 幂等预置高频非 Steam 主播游戏库（LOL / 云顶之弈 / Minecraft / 无畏契约）及快捷玩法模式标签
func seedNonSteamPopularGames(db *gorm.DB) {
	ensureGame := func(spec model.Game) model.Game {
		var existing model.Game
		if err := db.Where("name = ?", spec.Name).First(&existing).Error; err == nil {
			updates := map[string]any{}
			if existing.QuickTags == "" && spec.QuickTags != "" {
				updates["quick_tags"] = spec.QuickTags
			}
			if existing.HeaderImage == "" && spec.HeaderImage != "" {
				updates["header_image"] = spec.HeaderImage
			}
			if existing.NameEN == "" && spec.NameEN != "" {
				updates["name_en"] = spec.NameEN
			}
			if existing.Aliases == "" && spec.Aliases != "" {
				updates["aliases"] = spec.Aliases
			}
			if existing.ParentID == nil && spec.ParentID != nil {
				updates["parent_id"] = spec.ParentID
			}
			if existing.SubKind == "" && spec.SubKind != "" {
				updates["sub_kind"] = spec.SubKind
			}
			if existing.Platforms == "" && spec.Platforms != "" {
				updates["platforms"] = spec.Platforms
			}
			if len(updates) > 0 {
				db.Model(&existing).Updates(updates)
			}
			return existing
		}
		db.Create(&spec)
		return spec
	}

	lol := ensureGame(model.Game{
		Type:        model.GameTypeNonSteam,
		Name:        "英雄联盟",
		NameEN:      "League of Legends",
		Aliases:     "LOL,lol,英雄联盟,撸啊撸,选人大会,朋友圈杯,大乱斗,极地大乱斗,斗魂竞技场,峡谷,海克斯大乱斗",
		Genres:      "MOBA,竞技",
		Platforms:   "PC",
		QuickTags:   "峡谷排位,极地大乱斗,斗魂竞技场,自定义内战,训练赛,选人大会,朋友圈杯",
		HeaderImage: "https://lain.bgm.tv/pic/cover/l/45/eb/18011_XPP9G.jpg",
		Color:       "#0ea5e9",
	})

	lolID := lol.ID
	ensureGame(model.Game{
		Type:        model.GameTypeNonSteam,
		ParentID:    &lolID,
		SubKind:     model.SubKindSpinoff,
		Name:        "云顶之弈",
		NameEN:      "Teamfight Tactics",
		Aliases:     "TFT,tft,云顶,云顶之弈,下棋,金铲铲",
		Genres:      "自走棋,策略",
		Platforms:   "PC,手游",
		QuickTags:   "排位上分,娱乐匹配,双人作战,限时娱乐模式",
		HeaderImage: "https://lain.bgm.tv/pic/cover/l/e3/7c/295238_NBt6H.jpg",
		Color:       "#38bdf8",
	})

	ensureGame(model.Game{
		Type:        model.GameTypeNonSteam,
		Name:        "Minecraft",
		NameEN:      "Minecraft",
		Aliases:     "MC,mc,我的世界,麦块,整合包,我的世界整合包",
		Genres:      "沙盒,生存,联机",
		Platforms:   "PC,Switch,PS5,PS4,Xbox,PSV,手游",
		QuickTags:   "原版生存,多人联机,整合包开荒,小游戏/服务器,建筑",
		HeaderImage: "https://lain.bgm.tv/pic/cover/l/ca/a0/12596_f047b.jpg",
		Color:       "#22c55e",
	})

	ensureGame(model.Game{
		Type:        model.GameTypeNonSteam,
		Name:        "无畏契约",
		NameEN:      "VALORANT",
		Aliases:     "瓦罗兰特,瓦,Valorant,valorant,无畏契约",
		Genres:      "FPS,战术射击",
		Platforms:   "PC,PS5,Xbox",
		QuickTags:   "排位赛,极速/乱斗,自定义内战",
		HeaderImage: "https://lain.bgm.tv/pic/cover/l/25/d0/303543_JcXDb.jpg",
		Color:       "#ef4444",
	})
}

// backfillGamePlatforms 为历史已入库但尚未写入 platforms 字段的 Steam 游戏自动补齐 Steam 平台标识
func backfillGamePlatforms(db *gorm.DB) {
	db.Model(&model.Game{}).
		Where("steam_app_id IS NOT NULL AND (platforms = '' OR platforms IS NULL)").
		Update("platforms", "Steam")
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
