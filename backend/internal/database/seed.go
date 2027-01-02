package database

import (
	"errors"

	"biliup-clip/backend/internal/model"
	"gorm.io/gorm"
)

func initializeGameCatalog(tx *gorm.DB) error {
	if err := seedDefaultCategories(tx); err != nil {
		return err
	}
	if err := seedNonSteamPopularGames(tx); err != nil {
		return err
	}
	return backfillGamePlatforms(tx)
}

// seedDefaultCategories 初始化非 Steam 常用直播环节，开箱即用
func seedDefaultCategories(db *gorm.DB) error {
	var count int64
	if err := db.Model(&model.Game{}).Where("type = ?", model.GameTypeCategory).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return nil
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

	return db.Create(&defaults).Error
}

// seedNonSteamPopularGames 幂等预置高频非 Steam 主播游戏库（LOL / 云顶之弈 / Minecraft / 无畏契约）及快捷玩法模式标签
func seedNonSteamPopularGames(db *gorm.DB) error {
	ensureGame := func(spec model.Game) (model.Game, error) {
		var existing model.Game
		query := db.Where("name = ?", spec.Name)
		if spec.Name == "Minecraft" {
			query = minecraftRoots(db)
		}
		err := query.First(&existing).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			err = db.Create(&spec).Error
			return spec, err
		}
		if err != nil {
			return existing, err
		}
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
			err = db.Model(&existing).Updates(updates).Error
		}
		return existing, err
	}

	lol, err := ensureGame(model.Game{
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

	if err != nil {
		return err
	}
	lolID := lol.ID
	for _, spec := range []model.Game{
		{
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
		},
		{
			Type:        model.GameTypeNonSteam,
			Name:        "Minecraft",
			NameEN:      "Minecraft",
			Aliases:     "MC,我的世界,麦块,我的世界整合包",
			Genres:      "沙盒,生存,联机",
			Platforms:   "PC,Switch,PS5,PS4,Xbox,PSV,手游",
			QuickTags:   "原版生存,多人联机,整合包开荒,小游戏/服务器,建筑",
			HeaderImage: "https://lain.bgm.tv/pic/cover/l/ca/a0/12596_f047b.jpg",
			Color:       "#22c55e",
		},
		{
			Type:        model.GameTypeNonSteam,
			Name:        "无畏契约",
			NameEN:      "VALORANT",
			Aliases:     "瓦罗兰特,瓦,Valorant,valorant,无畏契约",
			Genres:      "FPS,战术射击",
			Platforms:   "PC,PS5,Xbox",
			QuickTags:   "排位赛,极速/乱斗,自定义内战",
			HeaderImage: "https://lain.bgm.tv/pic/cover/l/25/d0/303543_JcXDb.jpg",
			Color:       "#ef4444",
		},
	} {
		if _, err := ensureGame(spec); err != nil {
			return err
		}
	}
	return nil
}

// backfillGamePlatforms 为历史已入库但尚未写入 platforms 字段的 Steam 游戏自动补齐 Steam 平台标识
func backfillGamePlatforms(db *gorm.DB) error {
	return db.Model(&model.Game{}).
		Where("steam_app_id IS NOT NULL AND (platforms = '' OR platforms IS NULL)").
		Update("platforms", "Steam").Error
}
