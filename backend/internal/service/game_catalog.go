package service

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"biliup-clip/backend/internal/model"
	"gorm.io/gorm"
)

var modrinthProjectID = regexp.MustCompile("^[A-Za-z0-9]{1,64}$")

func minecraftName(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "minecraft", "我的世界":
		return true
	}
	return false
}

func MinecraftRoot(g model.Game) bool {
	if g.Type != model.GameTypeNonSteam || g.ParentID != nil || g.SteamAppID != nil {
		return false
	}
	if g.CatalogKey != nil {
		return *g.CatalogKey == model.CatalogMinecraft
	}
	// 兼容没有固定标识的旧数据，禁止通过别名或子串误认地下城系列。
	return minecraftName(g.Name) || minecraftName(g.NameEN)
}

var childLabels = map[string]string{
	model.SubKindModpack: "整合包", model.SubKindMod: "模组", model.SubKindMinigame: "小游戏",
	model.SubKindEvent: "活动", model.SubKindSpinoff: "衍生模式",
}

// PrepareGameCategory 是自建、后台编辑和 AI 入库共用的两级目录校验。调用者决定是否持久化。
func PrepareGameCategory(db *gorm.DB, g *model.Game) (*model.Game, error) {
	g.Name = strings.TrimSpace(g.Name)
	g.SubKind = strings.TrimSpace(g.SubKind)
	if g.Name == "" {
		return nil, errors.New("游戏名称不能为空")
	}
	if g.ParentID == nil {
		if g.SubKind != "" || g.ModrinthID != nil {
			return nil, errors.New("子项需要指定父游戏")
		}
		if g.CatalogKey != nil && *g.CatalogKey == model.CatalogMinecraft && !MinecraftRoot(*g) {
			return nil, errors.New("Minecraft 本体必须保留为非 Steam 顶级游戏")
		}
		if MinecraftRoot(*g) {
			key := model.CatalogMinecraft
			g.CatalogKey = &key
		}
		return nil, nil
	}
	if *g.ParentID == 0 || *g.ParentID == g.ID || g.Type == model.GameTypeCategory || g.CatalogKey != nil {
		return nil, errors.New("父游戏无效，内置目录和直播环节不能成为子项")
	}
	var p model.Game
	if err := db.First(&p, *g.ParentID).Error; err != nil {
		return nil, fmt.Errorf("父游戏不可用: %w", err)
	}
	if p.ParentID != nil || p.Type == model.GameTypeCategory {
		return nil, errors.New("只能选择顶级游戏为父项")
	}
	if g.ID != 0 {
		var n int64
		if err := db.Model(&model.Game{}).Where("parent_id = ?", g.ID).Count(&n).Error; err != nil {
			return nil, err
		}
		if n > 0 {
			return nil, errors.New("请先移走该游戏下的子项，目录只支持两级")
		}
	}
	if g.SubKind == "" {
		g.SubKind = model.SubKindModpack
	}
	label, ok := childLabels[g.SubKind]
	if !ok {
		return nil, errors.New("未知子项类型")
	}
	mc := MinecraftRoot(p)
	if g.ModrinthID != nil {
		id := strings.TrimSpace(*g.ModrinthID)
		if !mc || g.Type != model.GameTypeNonSteam || g.SubKind != model.SubKindModpack || !modrinthProjectID.MatchString(id) || g.BangumiID != nil || g.SteamAppID != nil {
			return nil, errors.New("Modrinth 项目需要有效项目 ID，且必须归入 Minecraft 整合包")
		}
		g.ModrinthID = &id
	}
	if mc {
		if minecraftName(g.Name) || minecraftName(g.NameEN) {
			return nil, errors.New("子项不能与 Minecraft 本体同名")
		}
		if g.Platforms == "" {
			g.Platforms = "PC"
		}
		// 只更新系统生成的分类，保留人工填写的题材。
		if g.Genres == "" || g.Genres == "非Steam游戏" || generatedMinecraftGenre(g.Genres) {
			g.Genres = "Minecraft " + label
		}
		aliases := []string{}
		for _, a := range strings.Split(g.Aliases, ",") {
			a = strings.TrimSpace(a)
			if a != "" && !minecraftName(a) && !strings.EqualFold(a, "mc") && a != "整合包" && a != "麦块" && a != "我的世界整合包" {
				aliases = append(aliases, a)
			}
		}
		g.Aliases = strings.Join(aliases, ",")
	}
	if g.Platforms == "" {
		g.Platforms = p.Platforms
	}
	if g.HeaderImage == "" {
		g.HeaderImage = p.HeaderImage
	}
	return &p, nil
}

func generatedMinecraftGenre(s string) bool {
	for _, label := range childLabels {
		if s == "Minecraft "+label || s == "我的世界 "+label {
			return true
		}
	}
	return false
}

// FindCatalogGame 首先按来源标识查重。按名称兜底只允许在同一父项中匹配。
// 不给仅同名的本地记录静默绑定未经核对的外部 ID。
func FindCatalogGame(db *gorm.DB, g model.Game) (*model.Game, error) {
	var existing model.Game
	// 编辑时排除当前条目，查询分支之间不能累积 WHERE 条件。
	if g.ID != 0 {
		db = db.Where("id <> ?", g.ID).Session(&gorm.Session{})
	}
	lookup := func(query *gorm.DB) (bool, error) {
		err := query.Preload("Parent").First(&existing).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return err == nil, err
	}
	var query *gorm.DB
	switch {
	case g.CatalogKey != nil:
		query = db.Where("catalog_key = ?", *g.CatalogKey)
	case g.ModrinthID != nil:
		query = db.Where("modrinth_id = ?", *g.ModrinthID)
	case g.BangumiID != nil && *g.BangumiID > 0:
		query = db.Where("bangumi_id = ?", *g.BangumiID)
	}
	if query != nil {
		found, err := lookup(query)
		if err != nil {
			return nil, err
		}
		if found {
			return &existing, nil
		}
	}
	query = db.Where("LOWER(TRIM(name)) = ?", strings.ToLower(g.Name))
	if g.ParentID != nil {
		query = query.Where("parent_id = ?", *g.ParentID)
	} else {
		query = query.Where("parent_id IS NULL")
	}
	found, err := lookup(query)
	if err != nil {
		return nil, err
	}
	if !found && g.ParentID != nil {
		// 旧名称作为别名保留。只在同一个父项内匹配，避免不同游戏共用短称时串项。
		var siblings []model.Game
		if err := db.Where("parent_id = ?", *g.ParentID).Preload("Parent").Find(&siblings).Error; err != nil {
			return nil, err
		}
		for _, sibling := range siblings {
			for _, alias := range strings.Split(sibling.NameEN+","+sibling.Aliases, ",") {
				if strings.EqualFold(strings.TrimSpace(alias), g.Name) {
					if found && sibling.ID != existing.ID {
						return nil, errors.New("同一目录有多个同名别称，请选择已有子项")
					}
					existing = sibling
					found = true
					break
				}
			}
		}
	}
	if !found {
		return nil, nil
	}
	if g.ModrinthID != nil && existing.SubKind != model.SubKindModpack {
		return nil, errors.New("同名子项属于其他分类，请核对整合包名称")
	}
	if g.ModrinthID != nil && existing.ModrinthID != nil && *g.ModrinthID != *existing.ModrinthID {
		return nil, errors.New("同名子项已有不同的 Modrinth 项目 ID，请核对名称")
	}
	return &existing, nil
}

// 外部 ID 没有命中时，跨来源的同名作品交给管理员核对，不使用标题自动绑定。
// 这里只检查独立游戏的显示名与原名，别名和子项的范围过宽。
func CheckNewGameSource(db *gorm.DB, g model.Game) error {
	if g.ParentID != nil || (g.SteamAppID == nil && g.BangumiID == nil) {
		return nil
	}
	keys := []string{}
	for _, name := range []string{g.Name, g.NameEN} {
		if k := strings.ToLower(strings.TrimSpace(name)); k != "" {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	q := db.Model(&model.Game{}).Where("parent_id IS NULL AND type <> ?", model.GameTypeCategory)
	if g.SteamAppID != nil {
		q = q.Where("steam_app_id IS NULL")
	} else {
		q = q.Where("bangumi_id IS NULL")
	}
	var existing model.Game
	err := q.Where("(LOWER(TRIM(name)) IN ? OR LOWER(TRIM(name_en)) IN ?)", keys, keys).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("已有同名游戏 #%d「%s」，请先在游戏管理中核对来源，独立作品可由管理员单独建档", existing.ID, existing.Name)
}
