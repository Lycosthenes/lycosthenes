package database

import (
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
	backfillOrphanVideos(db)
	fixVideoSourceOwnership(db, cfg)
	return db, nil
}

// fixVideoSourceOwnership 自动根据预设 TARGET_UP_MID (13046) 修正历史导入视频的官方/第三方标记与纯净/弹幕变体
func fixVideoSourceOwnership(db *gorm.DB, cfg *config.Config) {
	if cfg.TargetUPMID <= 0 {
		return
	}
	var videos []model.Video
	db.Find(&videos)
	for _, v := range videos {
		if v.SyncStatus == model.VideoSyncLocked {
			continue
		}
		expectedSource := model.SourceThirdParty
		if v.OwnerMID == cfg.TargetUPMID {
			expectedSource = model.SourceOfficial
		}
		// 启动时没有完整的分 P 和后台正则配置，不能用主标题覆盖已有的第三方版本。
		if expectedSource == model.SourceThirdParty && v.SourceType == expectedSource &&
			(v.Variant == model.VariantClean || v.Variant == model.VariantDanmaku) {
			continue
		}
		variantMode := ""
		if src := cfg.FindBackupSourceByMID(v.OwnerMID); src != nil {
			variantMode = src.VariantMode
		}
		expectedVariant := service.DetectVideoVariantForVideo(expectedSource, v.Title, v.OwnerMID, variantMode)
		if v.SourceType != expectedSource || v.Variant != expectedVariant {
			db.Model(&model.Video{}).Where("id = ?", v.ID).Updates(map[string]any{
				"source_type": expectedSource,
				"variant":     expectedVariant,
			})
		}
	}
}

// backfillOrphanVideos 自动为历史未绑定场次的视频创建或归入同一天直播场次
func backfillOrphanVideos(db *gorm.DB) {
	var orphans []model.Video
	db.Where("session_id = 0 OR session_id IS NULL").Find(&orphans)
	for _, v := range orphans {
		dateStr := v.StreamDate
		if dateStr == "" {
			dateStr = v.PubDate.Format("2006-01-02")
		}
		var sess model.StreamSession
		if err := db.Where("stream_date = ?", dateStr).First(&sess).Error; err != nil {
			sess = model.StreamSession{
				StreamDate: dateStr,
				Title:      dateStr + " 直播场次",
			}
			db.Create(&sess)
		}
		db.Model(&model.Video{}).Where("id = ?", v.ID).Update("session_id", sess.ID)
	}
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
