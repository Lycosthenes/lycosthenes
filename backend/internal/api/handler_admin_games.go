package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/steam"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// StandardGamePlatforms 与 StandardGameGenres 定义后台推荐的标准词表（兼容自定义输入，仅做同义词归一与脏词清洗）
var StandardGamePlatforms = []string{
	"Steam", "PC", "Switch", "Switch 2", "PS5", "PS4", "PS3", "Xbox", "PSP", "PSV", "3DS", "NDS", "GBA", "手游",
}

var StandardGameGenres = []string{
	"动作", "冒险", "角色扮演", "策略", "肉鸽", "模拟", "生存", "沙盒", "休闲",
	"独立", "联机", "恐怖", "解谜", "战棋", "竞速", "音游", "卡牌", "射击",
	"格斗", "MOBA", "自走棋", "视觉小说", "棋牌", "体育",
}

var genreDirtyDrop = map[string]bool{
	"主机/多平台游戏": true,
	"多平台游戏":    true,
	"游戏":       true,
	"单机游戏":     true,
	"网络游戏":     true,
	"抢先体验":     true,
	"免费开玩":     true,
	"免费游玩":     true,
}

// normalizeGenresCSV 对游戏类型标签做同义词归一、去脏词、去重保序
func normalizeGenresCSV(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '，' || r == '、' || r == ';' || r == '；' || r == '/'
	})
	seen := make(map[string]bool, len(parts))
	out := make([]string, 0, len(parts))
	add := func(tag string) {
		tag = strings.TrimSpace(tag)
		if tag == "" || genreDirtyDrop[tag] {
			return
		}
		if !seen[tag] {
			seen[tag] = true
			out = append(out, tag)
		}
	}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || genreDirtyDrop[p] {
			continue
		}
		low := strings.ToLower(p)
		switch low {
		case "action", "act":
			add("动作")
		case "adventure", "avg", "adv":
			add("冒险")
		case "aavg", "动作冒险":
			add("动作")
			add("冒险")
		case "rpg", "jrpg", "crpg", "角色扮演":
			add("角色扮演")
		case "arpg", "动作角色扮演":
			add("动作")
			add("角色扮演")
		case "srpg", "战棋srpg":
			add("战棋")
			add("策略")
		case "strategy", "slg", "rts", "即时战略":
			add("策略")
		case "roguelike", "roguelite", "肉鸽", "轻度rogue":
			add("肉鸽")
		case "simulation", "sim", "生活模拟":
			add("模拟")
		case "sandbox", "沙盒建造":
			add("沙盒")
		case "survival", "生存":
			add("生存")
		case "casual", "休闲":
			add("休闲")
		case "indie", "独立":
			add("独立")
		case "horror", "恐怖":
			add("恐怖")
		case "puzzle", "puz", "解谜":
			add("解谜")
		case "racing", "rac", "竞速":
			add("竞速")
		case "music", "rhythm", "mug", "音游":
			add("音游")
		case "card", "deckbuilder", "卡牌":
			add("卡牌")
		case "fps", "tps", "stg", "shooter", "战术射击", "射击":
			add("射击")
		case "ftg", "fighting", "格斗":
			add("格斗")
		case "moba":
			add("MOBA")
		case "visual novel", "vn", "galgame", "文字冒险", "视觉小说":
			add("视觉小说")
		case "sports", "spg", "体育":
			add("体育")
		case "multiplayer", "co-op", "多人联机", "联机":
			add("联机")
		default:
			add(p)
		}
	}
	return strings.Join(out, ",")
}

func mergeCSVUnique(existing, incoming string, normFn func(string) string) string {
	combined := strings.TrimSpace(existing)
	inc := strings.TrimSpace(incoming)
	if combined == "" {
		return normFn(inc)
	}
	if inc == "" {
		return normFn(combined)
	}
	return normFn(combined + "," + inc)
}

func mergeAliasesCSV(existing string, extras ...string) string {
	seen := make(map[string]bool)
	out := make([]string, 0)
	addRaw := func(raw string) {
		for _, p := range strings.FieldsFunc(raw, func(r rune) bool {
			return r == ',' || r == '，' || r == ';' || r == '；'
		}) {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			key := strings.ToLower(p)
			if !seen[key] {
				seen[key] = true
				out = append(out, p)
			}
		}
	}
	addRaw(existing)
	for _, ex := range extras {
		addRaw(ex)
	}
	return strings.Join(out, ",")
}

func isASCIIOnly(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	for _, r := range s {
		if r > 127 {
			return false
		}
	}
	return true
}

type gameUsageAggregate struct {
	SegmentCount int64
	AIDraftCount int64
	SessionIDs   map[uint]bool
	ChildCount   int64
}

// collectAdminGameUsage 聚合全库每款游戏在人工 segments、生效中 AI 草稿、场次去重、子项目上的完整引用计数
func (s *Server) collectAdminGameUsage(games []model.Game) (map[uint]*gameUsageAggregate, error) {
	stats := make(map[uint]*gameUsageAggregate, len(games))
	getStat := func(id uint) *gameUsageAggregate {
		st, ok := stats[id]
		if !ok {
			st = &gameUsageAggregate{SessionIDs: make(map[uint]bool)}
			stats[id] = st
		}
		return st
	}

	for _, g := range games {
		getStat(g.ID)
		if g.ParentID != nil && *g.ParentID > 0 {
			getStat(*g.ParentID).ChildCount++
		}
	}

	// 1. 人工 segments（未删除、未影子隐藏）
	type segRow struct {
		GameID    uint
		SessionID uint
	}
	var segRows []segRow
	if err := s.db.Model(&model.Segment{}).
		Select("game_id, session_id").
		Where("shadow_hidden = ?", false).
		Scan(&segRows).Error; err != nil {
		return nil, err
	}
	for _, r := range segRows {
		if r.GameID == 0 {
			continue
		}
		st := getStat(r.GameID)
		st.SegmentCount++
		if r.SessionID > 0 {
			st.SessionIDs[r.SessionID] = true
		}
	}

	// 2. 已完成 AI 分析草稿（与前台陈列馆一致的匹配逻辑，覆盖未采纳但已展示的游戏）
	pendingAIDrafts, _, err := s.loadGalleryAIDrafts(games)
	if err != nil {
		return nil, err
	}
	for _, entry := range pendingAIDrafts {
		if entry.GameID == 0 {
			continue
		}
		st := getStat(entry.GameID)
		st.AIDraftCount++
		if entry.SessionID > 0 {
			st.SessionIDs[entry.SessionID] = true
		}
	}

	return stats, nil
}

type adminGameSummary struct {
	Total             int `json:"total"`
	Steam             int `json:"steam"`
	NonSteam          int `json:"non_steam"`
	Category          int `json:"category"`
	NoCover           int `json:"no_cover"`
	PortraitOrLowRes  int `json:"portrait_or_low_res"`
	MissingPlatforms  int `json:"missing_platforms"`
	MissingGenres     int `json:"missing_genres"`
	MissingRelease    int `json:"missing_release"`
	MissingNameEN     int `json:"missing_name_en"`
	MissingExtID      int `json:"missing_ext_id"`
	EnglishOnlyName   int `json:"english_only_name"`
	Orphans           int `json:"orphans"`
	HasParent         int `json:"has_parent"`
}

type adminGameRow struct {
	model.Game
	SegmentCount  int64     `json:"segment_count"`
	AIDraftCount  int64     `json:"ai_draft_count"`
	SessionCount  int       `json:"session_count"`
	ChildrenCount int64     `json:"children_count"`
	CoverMeta     CoverMeta `json:"cover_meta"`
	MissingFlags  []string  `json:"missing_flags"`
	IsOrphan      bool      `json:"is_orphan"`
}

func computeGameMissingFlags(g model.Game, cm CoverMeta) []string {
	if g.Type == model.GameTypeCategory {
		return nil
	}
	flags := make([]string, 0, 7)
	if strings.TrimSpace(g.HeaderImage) == "" || (cm.IsLocal && !cm.Exists) {
		flags = append(flags, "no_cover")
	} else if cm.Orientation == "portrait" || cm.LowRes {
		flags = append(flags, "cover_issue")
	}
	if strings.TrimSpace(g.Platforms) == "" {
		flags = append(flags, "no_platforms")
	}
	if strings.TrimSpace(g.Genres) == "" {
		flags = append(flags, "no_genres")
	}
	if strings.TrimSpace(g.ReleaseDate) == "" {
		flags = append(flags, "no_release_date")
	}
	if strings.TrimSpace(g.NameEN) == "" {
		flags = append(flags, "no_name_en")
	}
	if g.SteamAppID == nil && g.BangumiID == nil && g.ParentID == nil {
		flags = append(flags, "no_ext_id")
	}
	if isASCIIOnly(g.Name) {
		flags = append(flags, "english_name")
	}
	return flags
}

// GET /api/v1/admin/games — 全量游戏字典 + AI/人工全维引用计数 + 封面几何检测 + 健康度摘要
func (s *Server) handleAdminListGames(c *gin.Context) {
	var games []model.Game
	s.db.Preload("Parent").Order("id DESC").Find(&games)

	usage, usageErr := s.collectAdminGameUsage(games)
	if queryFailed(c, usageErr) {
		return
	}
	q := strings.ToLower(strings.TrimSpace(c.Query("q")))

	summary := adminGameSummary{Total: len(games)}
	rows := make([]adminGameRow, 0, len(games))

	for _, g := range games {
		switch g.Type {
		case model.GameTypeSteam:
			summary.Steam++
		case model.GameTypeNonSteam:
			summary.NonSteam++
		case model.GameTypeCategory:
			summary.Category++
		}
		if g.ParentID != nil && *g.ParentID > 0 {
			summary.HasParent++
		}

		st := usage[g.ID]
		var segCnt, aiCnt, childCnt int64
		var sessCnt int
		if st != nil {
			segCnt = st.SegmentCount
			aiCnt = st.AIDraftCount
			childCnt = st.ChildCount
			sessCnt = len(st.SessionIDs)
		}

		cm := s.inspectLocalCover(g.HeaderImage)
		flags := computeGameMissingFlags(g, cm)
		isOrphan := g.Type != model.GameTypeCategory && segCnt == 0 && aiCnt == 0 && childCnt == 0

		if g.Type != model.GameTypeCategory {
			for _, f := range flags {
				switch f {
				case "no_cover":
					summary.NoCover++
				case "cover_issue":
					summary.PortraitOrLowRes++
				case "no_platforms":
					summary.MissingPlatforms++
				case "no_genres":
					summary.MissingGenres++
				case "no_release_date":
					summary.MissingRelease++
				case "no_name_en":
					summary.MissingNameEN++
				case "no_ext_id":
					summary.MissingExtID++
				case "english_name":
					summary.EnglishOnlyName++
				}
			}
			if isOrphan {
				summary.Orphans++
			}
		}

		if q != "" {
			hay := strings.ToLower(fmt.Sprintf("%d %s %s %s %s %s", g.ID, g.Name, g.NameEN, g.Aliases, g.Platforms, g.Genres))
			if g.SteamAppID != nil {
				hay += fmt.Sprintf(" %d", *g.SteamAppID)
			}
			if g.BangumiID != nil {
				hay += fmt.Sprintf(" %d", *g.BangumiID)
			}
			if !strings.Contains(hay, q) {
				continue
			}
		}

		rows = append(rows, adminGameRow{
			Game:          g,
			SegmentCount:  segCnt,
			AIDraftCount:  aiCnt,
			SessionCount:  sessCnt,
			ChildrenCount: childCnt,
			CoverMeta:     cm,
			MissingFlags:  flags,
			IsOrphan:      isOrphan,
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"items":              rows,
		"summary":            summary,
		"standard_platforms": StandardGamePlatforms,
		"standard_genres":    StandardGameGenres,
	})
}

// POST /api/v1/admin/games — 管理员直接新建游戏（支持 Steam AppID / Bangumi ID / 自定义 / 子整合包）
func (s *Server) handleAdminCreateGame(c *gin.Context) {
	var req struct {
		Type        string `json:"type"`
		Name        string `json:"name"`
		NameEN      string `json:"name_en"`
		Aliases     string `json:"aliases"`
		SteamAppID  *int64 `json:"steam_appid"`
		BangumiID   *int   `json:"bangumi_id"`
		Platforms   string `json:"platforms"`
		Genres      string `json:"genres"`
		ReleaseDate string `json:"release_date"`
		HeaderImage string `json:"header_image"`
		QuickTags   string `json:"quick_tags"`
		SubKind     string `json:"sub_kind"`
		Color       string `json:"color"`
		ParentID    *uint  `json:"parent_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	name := strings.TrimSpace(req.Name)
	nameEN := strings.TrimSpace(req.NameEN)
	headerImg := strings.TrimSpace(req.HeaderImage)
	genres := normalizeGenresCSV(req.Genres)
	platforms := normalizePlatformsCSV(req.Platforms)
	releaseDate := strings.TrimSpace(req.ReleaseDate)
	gameType := strings.TrimSpace(req.Type)

	// 1. Steam AppID 自动拉取与查重
	if req.SteamAppID != nil && *req.SteamAppID > 0 {
		appID := *req.SteamAppID
		var existing model.Game
		if err := s.db.Preload("Parent").Where("steam_app_id = ?", appID).First(&existing).Error; err == nil {
			c.JSON(http.StatusConflict, gin.H{"error": fmt.Sprintf("Steam AppID %d 已存在（#%d %s）", appID, existing.ID, existing.Name), "existing": existing})
			return
		}
		gameType = model.GameTypeSteam
		if details, err := s.steam.GetAppDetails(c.Request.Context(), appID); err == nil && details != nil {
			if name == "" {
				name = details.Name
			}
			if nameEN == "" {
				nameEN = details.NameEN
			}
			if headerImg == "" {
				headerImg = details.HeaderImage
			}
			if genres == "" && len(details.Genres) > 0 {
				genres = normalizeGenresCSV(strings.Join(details.Genres, ","))
			}
			if releaseDate == "" {
				releaseDate = details.ReleaseDate
			}
		}
		if headerImg == "" {
			headerImg = steam.HeaderURL(appID)
		}
		platforms = mergePlatformsCSV("Steam", platforms)
	}

	// 2. Bangumi ID 自动拉取与查重
	if req.BangumiID != nil && *req.BangumiID > 0 {
		bgmID := *req.BangumiID
		var existing model.Game
		if err := s.db.Preload("Parent").Where("bangumi_id = ?", bgmID).First(&existing).Error; err == nil {
			c.JSON(http.StatusConflict, gin.H{"error": fmt.Sprintf("Bangumi ID %d 已存在（#%d %s）", bgmID, existing.ID, existing.Name), "existing": existing})
			return
		}
		if cand, err := s.steam.GetBangumiSubject(c.Request.Context(), bgmID); err == nil && cand != nil {
			if name == "" {
				name = cand.Name
			}
			if nameEN == "" {
				nameEN = cand.NameEN
			}
			if headerImg == "" {
				headerImg = cand.HeaderImage
			}
			if releaseDate == "" {
				releaseDate = cand.ReleaseDate
			}
			if len(cand.Platforms) > 0 {
				platforms = mergePlatformsCSV(platforms, strings.Join(cand.Platforms, ","))
			}
			if len(cand.Genres) > 0 {
				genres = mergeCSVUnique(genres, strings.Join(cand.Genres, ","), normalizeGenresCSV)
			}
		}
	}

	if name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "游戏名称不能为空"})
		return
	}
	if gameType == "" {
		if req.SteamAppID != nil && *req.SteamAppID > 0 {
			gameType = model.GameTypeSteam
		} else {
			gameType = model.GameTypeNonSteam
		}
	}

	var parentGame *model.Game
	if req.ParentID != nil && *req.ParentID > 0 {
		var p model.Game
		if err := s.db.First(&p, *req.ParentID).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "指定的父游戏不存在"})
			return
		}
		parentGame = &p
		if headerImg == "" && p.HeaderImage != "" {
			headerImg = p.HeaderImage
		}
		if platforms == "" && p.Platforms != "" {
			platforms = p.Platforms
		}
	}

	color := strings.TrimSpace(req.Color)
	if color == "" {
		if parentGame != nil && parentGame.Color != "" {
			color = parentGame.Color
		} else {
			color = pickColorByPlatform(platforms)
		}
	}

	subKind := strings.TrimSpace(req.SubKind)
	if parentGame != nil && subKind == "" {
		subKind = model.SubKindModpack
	}

	game := model.Game{
		Type:        gameType,
		ParentID:    req.ParentID,
		SubKind:     subKind,
		QuickTags:   strings.TrimSpace(req.QuickTags),
		Platforms:   platforms,
		SteamAppID:  req.SteamAppID,
		BangumiID:   req.BangumiID,
		Name:        name,
		NameEN:      nameEN,
		Aliases:     mergeAliasesCSV(req.Aliases),
		HeaderImage: headerImg,
		Genres:      genres,
		ReleaseDate: releaseDate,
		Color:       color,
	}
	if err := s.db.Create(&game).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if strings.HasPrefix(game.HeaderImage, "http://") || strings.HasPrefix(game.HeaderImage, "https://") {
		if localized := s.localizeGameCover(c.Request.Context(), game.ID, game.HeaderImage); localized != game.HeaderImage {
			game.HeaderImage = localized
			_ = s.db.Model(&game).Update("header_image", localized).Error
		}
	}
	s.db.Preload("Parent").First(&game, game.ID)
	s.writeAuditLog(c, "create_game", "game", strconv.FormatUint(uint64(game.ID), 10), game.Name)
	c.JSON(http.StatusCreated, game)
}

// PATCH /api/v1/admin/games/:id — 编辑游戏全量字段（含 type / steam_appid / bangumi_id / release_date / color）
func (s *Server) handleAdminPatchGame(c *gin.Context) {
	gid, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效游戏 ID"})
		return
	}
	var game model.Game
	if err := s.db.First(&game, uint(gid)).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "游戏不存在"})
		return
	}
	var req struct {
		Type           *string `json:"type"`
		Name           *string `json:"name"`
		NameEN         *string `json:"name_en"`
		Aliases        *string `json:"aliases"`
		Platforms      *string `json:"platforms"`
		Genres         *string `json:"genres"`
		ReleaseDate    *string `json:"release_date"`
		QuickTags      *string `json:"quick_tags"`
		SubKind        *string `json:"sub_kind"`
		HeaderImage    *string `json:"header_image"`
		Color          *string `json:"color"`
		ParentID       *uint   `json:"parent_id"`
		ClearParent    bool    `json:"clear_parent"`
		SteamAppID     *int64  `json:"steam_appid"`
		ClearSteamID   bool    `json:"clear_steam_appid"`
		BangumiID      *int    `json:"bangumi_id"`
		ClearBangumiID bool    `json:"clear_bangumi_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if req.Type != nil {
		t := strings.TrimSpace(*req.Type)
		if t == model.GameTypeSteam || t == model.GameTypeNonSteam || t == model.GameTypeCategory {
			game.Type = t
		}
	}
	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		game.Name = strings.TrimSpace(*req.Name)
	}
	if req.NameEN != nil {
		game.NameEN = strings.TrimSpace(*req.NameEN)
	}
	if req.Aliases != nil {
		game.Aliases = mergeAliasesCSV(*req.Aliases)
	}
	if req.Platforms != nil {
		game.Platforms = normalizePlatformsCSV(*req.Platforms)
	}
	if req.Genres != nil {
		game.Genres = normalizeGenresCSV(*req.Genres)
	}
	if req.ReleaseDate != nil {
		game.ReleaseDate = strings.TrimSpace(*req.ReleaseDate)
	}
	if req.QuickTags != nil {
		game.QuickTags = strings.TrimSpace(*req.QuickTags)
	}
	if req.SubKind != nil {
		sk := strings.TrimSpace(*req.SubKind)
		if sk == "" || sk == model.SubKindModpack || sk == model.SubKindSpinoff || sk == model.SubKindEvent {
			game.SubKind = sk
		}
	}
	if req.ClearSteamID {
		game.SteamAppID = nil
		if game.Type == model.GameTypeSteam {
			game.Type = model.GameTypeNonSteam
		}
	} else if req.SteamAppID != nil {
		if *req.SteamAppID <= 0 {
			game.SteamAppID = nil
		} else {
			var conflict model.Game
			if err := s.db.Where("steam_app_id = ? AND id != ?", *req.SteamAppID, game.ID).First(&conflict).Error; err == nil {
				c.JSON(http.StatusConflict, gin.H{"error": fmt.Sprintf("Steam AppID %d 已被 #%d %s 占用，请考虑合并游戏", *req.SteamAppID, conflict.ID, conflict.Name)})
				return
			}
			v := *req.SteamAppID
			game.SteamAppID = &v
			if game.Type != model.GameTypeCategory {
				game.Type = model.GameTypeSteam
			}
			game.Platforms = mergePlatformsCSV(game.Platforms, "Steam")
		}
	}
	if req.ClearBangumiID {
		game.BangumiID = nil
	} else if req.BangumiID != nil {
		if *req.BangumiID <= 0 {
			game.BangumiID = nil
		} else {
			v := *req.BangumiID
			game.BangumiID = &v
		}
	}
	if req.HeaderImage != nil {
		rawImg := strings.TrimSpace(*req.HeaderImage)
		if rawImg != "" && (strings.HasPrefix(rawImg, "http://") || strings.HasPrefix(rawImg, "https://")) {
			rawImg = s.localizeGameCover(c.Request.Context(), game.ID, rawImg)
		}
		game.HeaderImage = rawImg
	}
	if req.Color != nil && strings.TrimSpace(*req.Color) != "" {
		game.Color = strings.TrimSpace(*req.Color)
	}
	if req.ClearParent {
		game.ParentID = nil
	} else if req.ParentID != nil && *req.ParentID > 0 && *req.ParentID != game.ID {
		pid := *req.ParentID
		game.ParentID = &pid
	}

	if err := s.db.Save(&game).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.db.Preload("Parent").First(&game, game.ID)
	s.writeAuditLog(c, "patch_game", "game", strconv.FormatUint(gid, 10), game.Name)
	c.JSON(http.StatusOK, gin.H{
		"game":       game,
		"cover_meta": s.inspectLocalCover(game.HeaderImage),
	})
}

// POST /api/v1/admin/games/:id/cover — 支持 multipart 文件上传或 JSON base64 data_url（剪贴板 Ctrl+V 粘贴）直接替换游戏封面
func (s *Server) handleAdminUploadGameCover(c *gin.Context) {
	gid, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效游戏 ID"})
		return
	}
	var game model.Game
	if err := s.db.First(&game, uint(gid)).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "游戏不存在"})
		return
	}

	var body []byte
	var contentType, nameHint string

	ct := strings.ToLower(c.GetHeader("Content-Type"))
	if strings.Contains(ct, "multipart/form-data") {
		fh, err := c.FormFile("file")
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请上传名为 file 的图片文件"})
			return
		}
		if fh.Size > maxCoverUploadBytes {
			c.JSON(http.StatusBadRequest, gin.H{"error": "封面文件过大（上限 5 MB）"})
			return
		}
		f, err := fh.Open()
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "无法读取上传文件"})
			return
		}
		defer f.Close()
		body, err = io.ReadAll(io.LimitReader(f, maxCoverUploadBytes+1))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "读取图片失败"})
			return
		}
		contentType = fh.Header.Get("Content-Type")
		nameHint = fh.Filename
	} else {
		var req struct {
			DataURL  string `json:"data_url"`
			Filename string `json:"filename"`
		}
		if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.DataURL) == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请提供图片文件或 data_url"})
			return
		}
		raw := strings.TrimSpace(req.DataURL)
		if strings.HasPrefix(raw, "data:") {
			comma := strings.IndexByte(raw, ',')
			if comma < 0 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 data_url 格式"})
				return
			}
			meta := raw[5:comma]
			if semi := strings.IndexByte(meta, ';'); semi >= 0 {
				contentType = meta[:semi]
			} else {
				contentType = meta
			}
			raw = raw[comma+1:]
		}
		decoded, err := base64.StdEncoding.DecodeString(raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "base64 图片解码失败"})
			return
		}
		body = decoded
		nameHint = req.Filename
	}

	savedURL, err := s.saveGameCoverBytes(game.ID, contentType, body, nameHint)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	game.HeaderImage = savedURL
	if err := s.db.Model(&game).Update("header_image", savedURL).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.writeAuditLog(c, "upload_game_cover", "game", strconv.FormatUint(gid, 10), savedURL)
	c.JSON(http.StatusOK, gin.H{
		"header_image": savedURL,
		"cover_meta":   s.inspectLocalCover(savedURL),
		"game":         game,
	})
}

// DELETE /api/v1/admin/games/:id — 安全删除游戏（仅当 0 人工片段、0 生效 AI 草稿、0 子游戏时放行）
func (s *Server) handleAdminDeleteGame(c *gin.Context) {
	gid, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效游戏 ID"})
		return
	}
	var game model.Game
	if err := s.db.First(&game, uint(gid)).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "游戏不存在"})
		return
	}
	if game.Type == model.GameTypeCategory {
		c.JSON(http.StatusBadRequest, gin.H{"error": "系统内置直播环节分类不可删除"})
		return
	}

	var allGames []model.Game
	s.db.Find(&allGames)
	usage, usageErr := s.collectAdminGameUsage(allGames)
	if queryFailed(c, usageErr) {
		return
	}
	st := usage[game.ID]
	if st != nil && (st.SegmentCount > 0 || st.AIDraftCount > 0 || st.ChildCount > 0) {
		c.JSON(http.StatusConflict, gin.H{
			"error": fmt.Sprintf(
				"游戏 #%d「%s」仍有引用（人工片段 %d / AI 草稿 %d / 子项目 %d），禁止直接删除，请先使用「合并游戏」迁移引用",
				game.ID, game.Name, st.SegmentCount, st.AIDraftCount, st.ChildCount,
			),
		})
		return
	}

	if err := s.db.Delete(&game).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.deleteLocalCover(game.ID)
	s.writeAuditLog(c, "delete_game", "game", strconv.FormatUint(gid, 10), game.Name)
	c.JSON(http.StatusOK, gin.H{"ok": true, "deleted_id": game.ID})
}

type mergeImpactSummary struct {
	SourceGame     model.Game `json:"source_game"`
	TargetGame     model.Game `json:"target_game"`
	MovedSegments  int64      `json:"moved_segments"`
	MovedChildren  int64      `json:"moved_children"`
	UpdatedAIJobs  int        `json:"updated_ai_jobs"`
	UpdatedDrafts  int        `json:"updated_ai_drafts"`
	ResultAliases  string     `json:"result_aliases"`
	WillInheritCov bool       `json:"will_inherit_cover"`
}

func (s *Server) computeMergeImpact(src, dst model.Game) mergeImpactSummary {
	var segCnt, childCnt int64
	s.db.Model(&model.Segment{}).Where("game_id = ?", src.ID).Count(&segCnt)
	s.db.Model(&model.Game{}).Where("parent_id = ?", src.ID).Count(&childCnt)

	var jobs []model.AIAnalysisJob
	s.db.Where("status = ? AND drafts_json != ''", service.AIJobStatusDone).Find(&jobs)
	srcNameKey := normalizeGameKey(src.Name)
	jobHits, draftHits := 0, 0
	for _, job := range jobs {
		var drafts []model.AIDraftSegment
		if err := json.Unmarshal([]byte(job.DraftsJSON), &drafts); err != nil {
			continue
		}
		hitInJob := false
		for _, d := range drafts {
			matched := (d.MatchedGameID != nil && *d.MatchedGameID == src.ID) ||
				(srcNameKey != "" && normalizeGameKey(d.GameName) == srcNameKey)
			if matched {
				draftHits++
				hitInJob = true
			}
		}
		if hitInJob {
			jobHits++
		}
	}

	aliases := mergeAliasesCSV(dst.Aliases, src.Name, src.NameEN, src.Aliases)
	return mergeImpactSummary{
		SourceGame:     src,
		TargetGame:     dst,
		MovedSegments:  segCnt,
		MovedChildren:  childCnt,
		UpdatedAIJobs:  jobHits,
		UpdatedDrafts:  draftHits,
		ResultAliases:  aliases,
		WillInheritCov: strings.TrimSpace(dst.HeaderImage) == "" && strings.TrimSpace(src.HeaderImage) != "",
	}
}

// POST /api/v1/admin/games/merge/preview — 合并前预览完整影响面（人工切片 + AI 草稿 + 子游戏 + 互补字段）
func (s *Server) handleAdminMergeGamesPreview(c *gin.Context) {
	var req struct {
		SourceGameID uint `json:"source_game_id" binding:"required"`
		TargetGameID uint `json:"target_game_id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.SourceGameID == req.TargetGameID {
		c.JSON(http.StatusBadRequest, gin.H{"error": "需要指定两个不同的游戏 ID"})
		return
	}
	var src, dst model.Game
	if err := s.db.Preload("Parent").First(&src, req.SourceGameID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "源游戏不存在"})
		return
	}
	if err := s.db.Preload("Parent").First(&dst, req.TargetGameID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "目标游戏不存在"})
		return
	}
	c.JSON(http.StatusOK, s.computeMergeImpact(src, dst))
}

// copyLocalCoverForTarget 在合并时当目标游戏无封面而源游戏有本地封面时，将其复制到目标 game_<dstID><ext>
func (s *Server) copyLocalCoverForTarget(srcHeader string, dstID uint) string {
	raw := strings.TrimSpace(srcHeader)
	if !strings.HasPrefix(raw, "/covers/") {
		return raw
	}
	rel := strings.TrimPrefix(raw, "/covers/")
	if idx := strings.IndexAny(rel, "?#"); idx >= 0 {
		rel = rel[:idx]
	}
	srcPath := filepath.Join(s.coversDir(), rel)
	body, err := os.ReadFile(srcPath)
	if err != nil {
		return raw
	}
	saved, err := s.saveGameCoverBytes(dstID, "", body, rel)
	if err != nil {
		return raw
	}
	return saved
}

// POST /api/v1/admin/games/merge — 全链路事务级安全合并（segments + 子游戏 + ai_analysis_jobs.drafts_json + 字段互补 + game_id_redirects）
func (s *Server) handleAdminMergeGames(c *gin.Context) {
	var req struct {
		SourceGameID uint `json:"source_game_id" binding:"required"`
		TargetGameID uint `json:"target_game_id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.SourceGameID == req.TargetGameID {
		c.JSON(http.StatusBadRequest, gin.H{"error": "需要指定两个不同的游戏 ID"})
		return
	}
	var src, dst model.Game
	if err := s.db.First(&src, req.SourceGameID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "源游戏不存在"})
		return
	}
	if err := s.db.First(&dst, req.TargetGameID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "目标游戏不存在"})
		return
	}
	if src.Type == model.GameTypeCategory {
		c.JSON(http.StatusBadRequest, gin.H{"error": "不能把内置直播环节分类作为源游戏合并删除"})
		return
	}

	var movedSegs, movedChildren int64
	var updatedJobs, updatedDrafts int
	srcNameKey := normalizeGameKey(src.Name)

	// 如果目标无封面而源有本地封面，先复制落盘给目标，避免删除源封面后丢失
	inheritedCover := ""
	if strings.TrimSpace(dst.HeaderImage) == "" && strings.TrimSpace(src.HeaderImage) != "" {
		inheritedCover = s.copyLocalCoverForTarget(src.HeaderImage, dst.ID)
	}

	err := s.db.Transaction(func(tx *gorm.DB) error {
		// 1. 迁移人工切片（含软删记录，避免恢复时悬空）
		resSeg := tx.Unscoped().Model(&model.Segment{}).Where("game_id = ?", src.ID).Update("game_id", dst.ID)
		if resSeg.Error != nil {
			return resSeg.Error
		}
		movedSegs = resSeg.RowsAffected

		// 2. 迁移子游戏（若子游戏本身就是 dst 则清 parent_id 避免成环）
		if err := tx.Model(&model.Game{}).Where("id = ? AND parent_id = ?", dst.ID, src.ID).Update("parent_id", nil).Error; err != nil {
			return err
		}
		resChild := tx.Model(&model.Game{}).Where("parent_id = ?", src.ID).Update("parent_id", dst.ID)
		if resChild.Error != nil {
			return resChild.Error
		}
		movedChildren = resChild.RowsAffected

		// 3. 同步改写所有 ai_analysis_jobs.drafts_json 中指向 src 的草稿
		var jobs []model.AIAnalysisJob
		if err := tx.Where("drafts_json != ''").Find(&jobs).Error; err != nil {
			return err
		}
		dstIDCopy := dst.ID
		for _, job := range jobs {
			var drafts []model.AIDraftSegment
			if err := json.Unmarshal([]byte(job.DraftsJSON), &drafts); err != nil {
				continue
			}
			dirty := false
			for i := range drafts {
				d := &drafts[i]
				if (d.MatchedGameID != nil && *d.MatchedGameID == src.ID) ||
					(srcNameKey != "" && normalizeGameKey(d.GameName) == srcNameKey) {
					d.MatchedGameID = &dstIDCopy
					d.GameName = dst.Name
					if d.SuggestedName != "" && normalizeGameKey(d.SuggestedName) == srcNameKey {
						d.SuggestedName = dst.Name
					}
					dirty = true
					updatedDrafts++
				}
			}
			if dirty {
				job.Drafts = drafts
				if err := service.SaveJobDrafts(tx, &job); err != nil {
					return err
				}
				updatedJobs++
			}
		}

		// 4. 迁移众包帮认记录中的 game_id
		_ = tx.Model(&model.UnconfirmedClaimLog{}).Where("game_id = ?", src.ID).Updates(map[string]any{
			"game_id":   dst.ID,
			"game_name": dst.Name,
		}).Error

		// 5. 先删源游戏释放唯一索引（如 steam_app_id），再保存字段互补后的目标游戏
		if err := tx.Delete(&src).Error; err != nil {
			return err
		}

		// 字段互补合并
		extraAliases := make([]string, 0, 3)
		if src.Name != "" && src.Name != dst.Name {
			extraAliases = append(extraAliases, src.Name)
		}
		if src.NameEN != "" && src.NameEN != dst.NameEN && src.NameEN != dst.Name {
			extraAliases = append(extraAliases, src.NameEN)
		}
		if src.Aliases != "" {
			extraAliases = append(extraAliases, src.Aliases)
		}
		dst.Aliases = mergeAliasesCSV(dst.Aliases, extraAliases...)
		if dst.NameEN == "" && src.NameEN != "" {
			dst.NameEN = src.NameEN
		}
		if src.Platforms != "" {
			dst.Platforms = mergePlatformsCSV(dst.Platforms, src.Platforms)
		}
		if src.Genres != "" {
			dst.Genres = mergeCSVUnique(dst.Genres, src.Genres, normalizeGenresCSV)
		}
		if dst.ReleaseDate == "" && src.ReleaseDate != "" {
			dst.ReleaseDate = src.ReleaseDate
		}
		if dst.SteamAppID == nil && src.SteamAppID != nil {
			dst.SteamAppID = src.SteamAppID
			if dst.Type == model.GameTypeNonSteam {
				dst.Type = model.GameTypeSteam
			}
		}
		if dst.BangumiID == nil && src.BangumiID != nil {
			dst.BangumiID = src.BangumiID
		}
		if inheritedCover != "" {
			dst.HeaderImage = inheritedCover
		}
		if err := tx.Save(&dst).Error; err != nil {
			return err
		}

		// 6. 记录并路径压缩 GameIDRedirect（供离线 vision-tagger 指纹库自动重定向）
		if err := tx.Model(&model.GameIDRedirect{}).Where("new_game_id = ?", src.ID).Update("new_game_id", dst.ID).Error; err != nil {
			return err
		}
		redir := model.GameIDRedirect{
			OldGameID: src.ID,
			NewGameID: dst.ID,
			OldName:   src.Name,
			MergedAt:  time.Now(),
		}
		if err := tx.Save(&redir).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	s.deleteLocalCover(src.ID)
	s.writeAuditLog(
		c, "merge_games", "game",
		fmt.Sprintf("%d->%d", src.ID, dst.ID),
		fmt.Sprintf("%s => %s (segs=%d, ai_drafts=%d, children=%d)", src.Name, dst.Name, movedSegs, updatedDrafts, movedChildren),
	)
	c.JSON(http.StatusOK, gin.H{
		"ok":                true,
		"merged_into":       dst.ID,
		"deleted_game":      src.ID,
		"moved_segments":    movedSegs,
		"moved_children":    movedChildren,
		"updated_ai_jobs":   updatedJobs,
		"updated_ai_drafts": updatedDrafts,
		"target_game":       dst,
	})
}

type duplicateGamePairV2 struct {
	GameA       model.Game `json:"game_a"`
	CountA      int64      `json:"count_a"`
	AICountA    int64      `json:"ai_count_a"`
	SessionsA   int        `json:"sessions_a"`
	GameB       model.Game `json:"game_b"`
	CountB      int64      `json:"count_b"`
	AICountB    int64      `json:"ai_count_b"`
	SessionsB   int        `json:"sessions_b"`
	Reason      string     `json:"reason"`
	Confidence  string     `json:"confidence"` // high | medium | low
}

// stripParentPrefix 去掉 "父游戏：子名" 或 "父游戏: 子名" 前缀，精准捕捉 "#20 Minecraft：亚特兰蒂斯" vs "#163 亚特兰蒂斯"
func stripParentPrefix(name string, parent *model.Game) string {
	s := strings.TrimSpace(name)
	if parent != nil {
		for _, pName := range []string{parent.Name, parent.NameEN} {
			pName = strings.TrimSpace(pName)
			if pName == "" {
				continue
			}
			low := strings.ToLower(s)
			pLow := strings.ToLower(pName)
			if strings.HasPrefix(low, pLow) {
				rest := strings.TrimSpace(s[len(pName):])
				rest = strings.TrimLeft(rest, ":：-—·/ ")
				if rest != "" {
					return rest
				}
			}
		}
	}
	return s
}

// GET /api/v1/admin/games/duplicates — 升级版重复检测（精确名 + 同外源 ID + 剥离父前缀 + 别名交叉 + 高置信子串包含）
func (s *Server) handleAdminDetectDuplicateGames(c *gin.Context) {
	var games []model.Game
	s.db.Preload("Parent").Order("id ASC").Find(&games)

	usage, usageErr := s.collectAdminGameUsage(games)
	if queryFailed(c, usageErr) {
		return
	}

	type normInfo struct {
		name     string
		stripped string
		nameEN   string
		all      map[string]bool
	}
	infos := make([]normInfo, len(games))
	for i, g := range games {
		m := make(map[string]bool)
		n := normalizeGameKey(g.Name)
		st := normalizeGameKey(stripParentPrefix(g.Name, g.Parent))
		ne := normalizeGameKey(g.NameEN)
		if n != "" {
			m[n] = true
		}
		if st != "" {
			m[st] = true
		}
		if ne != "" {
			m[ne] = true
		}
		for _, a := range strings.Split(g.Aliases, ",") {
			if k := normalizeGameKey(a); len([]rune(k)) >= 2 {
				m[k] = true
			}
		}
		infos[i] = normInfo{name: n, stripped: st, nameEN: ne, all: m}
	}

	pairs := make([]duplicateGamePairV2, 0)
	for i := 0; i < len(games); i++ {
		if games[i].Type == model.GameTypeCategory {
			continue
		}
		for j := i + 1; j < len(games); j++ {
			if games[j].Type == model.GameTypeCategory {
				continue
			}
			// 已有明确父子关系不误报为重复
			if (games[i].ParentID != nil && *games[i].ParentID == games[j].ID) ||
				(games[j].ParentID != nil && *games[j].ParentID == games[i].ID) {
				continue
			}

			reason := ""
			conf := ""
			if games[i].BangumiID != nil && games[j].BangumiID != nil && *games[i].BangumiID == *games[j].BangumiID {
				reason = fmt.Sprintf("Bangumi ID 完全相同 (%d)", *games[i].BangumiID)
				conf = "high"
			} else if infos[i].name != "" && infos[i].name == infos[j].name {
				reason = "中文主名规范化完全一致"
				conf = "high"
			} else if infos[i].stripped != "" && infos[i].stripped == infos[j].stripped &&
				(games[i].ParentID != nil || games[j].ParentID != nil) {
				reason = "剥离父游戏前缀后主名一致"
				conf = "high"
			} else if infos[i].nameEN != "" && infos[i].nameEN == infos[j].nameEN {
				reason = "英文名规范化完全一致"
				conf = "high"
			} else {
				for k := range infos[i].all {
					if len([]rune(k)) >= 3 && infos[j].all[k] {
						reason = "别名 / 中英文名交叉命中"
						conf = "medium"
						break
					}
				}
			}

			// 低置信度检测：同父级下或长名称互相包含（如 "XXX 重制版" vs "XXX"，避免短词误报）
			if reason == "" && len([]rune(infos[i].name)) >= 5 && len([]rune(infos[j].name)) >= 5 {
				short, long := infos[i].name, infos[j].name
				if len([]rune(short)) > len([]rune(long)) {
					short, long = long, short
				}
				if strings.Contains(long, short) && float64(len([]rune(short)))/float64(len([]rune(long))) >= 0.72 {
					// 排除纯数字续作（如 "游戏2" vs "游戏" 差末位数字）
					tail := strings.TrimPrefix(long, short)
					isSequel := len(tail) > 0 && unicode.IsDigit([]rune(tail)[0])
					if !isSequel {
						reason = "名称高度包含（建议人工核对是否同作）"
						conf = "low"
					}
				}
			}

			if reason != "" {
				a, b := games[i], games[j]
				sa, sb := usage[a.ID], usage[b.ID]
				scoreA := len(sa.SessionIDs)*10 + int(sa.SegmentCount)
				scoreB := len(sb.SessionIDs)*10 + int(sb.SegmentCount)
				// 让引用更丰富 / 有外源 ID 的排在 GameB（推荐保留目标）
				if scoreA > scoreB || (scoreA == scoreB && a.SteamAppID != nil && b.SteamAppID == nil) {
					a, b = b, a
					sa, sb = sb, sa
				}
				pairs = append(pairs, duplicateGamePairV2{
					GameA:      a,
					CountA:     sa.SegmentCount,
					AICountA:   sa.AIDraftCount,
					SessionsA:  len(sa.SessionIDs),
					GameB:      b,
					CountB:     sb.SegmentCount,
					AICountB:   sb.AIDraftCount,
					SessionsB:  len(sb.SessionIDs),
					Reason:     reason,
					Confidence: conf,
				})
			}
		}
	}

	confRank := map[string]int{"high": 0, "medium": 1, "low": 2}
	sort.Slice(pairs, func(i, j int) bool {
		if confRank[pairs[i].Confidence] != confRank[pairs[j].Confidence] {
			return confRank[pairs[i].Confidence] < confRank[pairs[j].Confidence]
		}
		return (pairs[i].SessionsA + pairs[i].SessionsB) > (pairs[j].SessionsA + pairs[j].SessionsB)
	})

	c.JSON(http.StatusOK, gin.H{"items": pairs, "total": len(pairs)})
}

// POST /api/v1/admin/games/batch — 批量治理：追加/覆盖平台或类型、设父游戏、归一化词表、清理 0 引用孤儿
func (s *Server) handleAdminBatchGames(c *gin.Context) {
	var req struct {
		Action    string `json:"action" binding:"required"` // add_platforms | set_platforms | add_genres | set_genres | set_parent | normalize_vocab | delete_orphans
		GameIDs   []uint `json:"game_ids"`
		Value     string `json:"value"`
		ParentID  *uint  `json:"parent_id"`
		SubKind   string `json:"sub_kind"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var targets []model.Game
	q := s.db.Where("type != ?", model.GameTypeCategory)
	if len(req.GameIDs) > 0 {
		q = q.Where("id IN ?", req.GameIDs)
	} else if req.Action != "normalize_vocab" && req.Action != "delete_orphans" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "该批量操作需要指定 game_ids"})
		return
	}
	q.Find(&targets)

	affected := 0
	details := make([]string, 0)
	var deletedCoverGameIDs []uint

	var batchErr error
	switch req.Action {
	case "add_platforms":
		val := normalizePlatformsCSV(req.Value)
		if val == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "平台值不能为空"})
			return
		}
		batchErr = s.db.Transaction(func(tx *gorm.DB) error {
			for _, g := range targets {
				next := mergePlatformsCSV(g.Platforms, val)
				if next != g.Platforms {
					if err := tx.Model(&g).Update("platforms", next).Error; err != nil {
						return err
					}
					affected++
				}
			}
			return nil
		})
	case "set_platforms":
		val := normalizePlatformsCSV(req.Value)
		batchErr = s.db.Transaction(func(tx *gorm.DB) error {
			for _, g := range targets {
				if val != g.Platforms {
					if err := tx.Model(&g).Update("platforms", val).Error; err != nil {
						return err
					}
					affected++
				}
			}
			return nil
		})
	case "add_genres":
		val := normalizeGenresCSV(req.Value)
		if val == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "类型值不能为空"})
			return
		}
		batchErr = s.db.Transaction(func(tx *gorm.DB) error {
			for _, g := range targets {
				next := mergeCSVUnique(g.Genres, val, normalizeGenresCSV)
				if next != g.Genres {
					if err := tx.Model(&g).Update("genres", next).Error; err != nil {
						return err
					}
					affected++
				}
			}
			return nil
		})
	case "set_genres":
		val := normalizeGenresCSV(req.Value)
		batchErr = s.db.Transaction(func(tx *gorm.DB) error {
			for _, g := range targets {
				if val != g.Genres {
					if err := tx.Model(&g).Update("genres", val).Error; err != nil {
						return err
					}
					affected++
				}
			}
			return nil
		})
	case "set_parent":
		batchErr = s.db.Transaction(func(tx *gorm.DB) error {
			for _, g := range targets {
				if req.ParentID != nil && *req.ParentID == g.ID {
					continue
				}
				updates := map[string]any{"parent_id": req.ParentID}
				if req.ParentID == nil {
					updates["sub_kind"] = ""
				} else if req.SubKind != "" {
					updates["sub_kind"] = req.SubKind
				}
				if err := tx.Model(&g).Updates(updates).Error; err != nil {
					return err
				}
				affected++
			}
			return nil
		})
	case "normalize_vocab":
		batchErr = s.db.Transaction(func(tx *gorm.DB) error {
			for _, g := range targets {
				nextP := normalizePlatformsCSV(g.Platforms)
				if g.SteamAppID != nil && *g.SteamAppID > 0 {
					nextP = mergePlatformsCSV(nextP, "Steam")
				}
				nextG := normalizeGenresCSV(g.Genres)
				updates := map[string]any{}
				if nextP != g.Platforms {
					updates["platforms"] = nextP
				}
				if nextG != g.Genres {
					updates["genres"] = nextG
				}
				if len(updates) > 0 {
					if err := tx.Model(&g).Updates(updates).Error; err != nil {
						return err
					}
					affected++
					details = append(details, fmt.Sprintf("#%d %s", g.ID, g.Name))
				}
			}
			return nil
		})
	case "delete_orphans":
		var allGames []model.Game
		if err := s.db.Find(&allGames).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		usage, usageErr := s.collectAdminGameUsage(allGames)
		if queryFailed(c, usageErr) {
			return
		}
		batchErr = s.db.Transaction(func(tx *gorm.DB) error {
			for _, g := range targets {
				st := usage[g.ID]
				if st != nil && (st.SegmentCount > 0 || st.AIDraftCount > 0 || st.ChildCount > 0) {
					continue
				}
				if err := tx.Delete(&g).Error; err != nil {
					return err
				}
				deletedCoverGameIDs = append(deletedCoverGameIDs, g.ID)
				affected++
				details = append(details, fmt.Sprintf("#%d %s", g.ID, g.Name))
			}
			return nil
		})
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "不支持的批量动作: " + req.Action})
		return
	}
	if batchErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "批量更新失败: " + batchErr.Error()})
		return
	}
	for _, gid := range deletedCoverGameIDs {
		s.deleteLocalCover(gid)
	}

	s.writeAuditLog(c, "batch_games_"+req.Action, "game", strconv.Itoa(affected), strings.Join(details, ", "))
	c.JSON(http.StatusOK, gin.H{
		"ok":       true,
		"action":   req.Action,
		"affected": affected,
		"details":  details,
	})
}

type enrichSuggestion struct {
	GameID      uint              `json:"game_id"`
	GameName    string            `json:"game_name"`
	Source      string            `json:"source"` // steam | bangumi_id | bangumi_exact
	Confidence  string            `json:"confidence"`
	Current     map[string]string `json:"current"`
	Proposed    map[string]string `json:"proposed"`
	BangumiID   *int              `json:"bangumi_id,omitempty"`
	HeaderImage string            `json:"header_image,omitempty"`
}

// findExactBangumiCandidate 仅在中文名或英文名规范化完全一致时返回 Bangumi 命中，杜绝模糊匹配抓错图
func (s *Server) findExactBangumiCandidate(ctx context.Context, name, nameEN string) *steam.BangumiGameCandidate {
	queries := make([]string, 0, 2)
	if strings.TrimSpace(name) != "" {
		queries = append(queries, strings.TrimSpace(name))
	}
	if strings.TrimSpace(nameEN) != "" && nameEN != name {
		queries = append(queries, strings.TrimSpace(nameEN))
	}
	targetKeys := map[string]bool{}
	if k := normalizeGameKey(name); k != "" {
		targetKeys[k] = true
	}
	if k := normalizeGameKey(nameEN); k != "" {
		targetKeys[k] = true
	}
	for _, q := range queries {
		cands := s.steam.SearchBangumiGames(ctx, q, "")
		for i := range cands {
			cand := cands[i]
			if targetKeys[normalizeGameKey(cand.Name)] || (cand.NameEN != "" && targetKeys[normalizeGameKey(cand.NameEN)]) {
				return &cand
			}
		}
	}
	return nil
}

// POST /api/v1/admin/games/enrich/preview — 预览元数据自动补全建议（仅返回空字段补全 diff，人工勾选确认后才落库）
func (s *Server) handleAdminEnrichGamesPreview(c *gin.Context) {
	var req struct {
		GameIDs []uint `json:"game_ids"`
		Limit   int    `json:"limit"`
	}
	_ = c.ShouldBindJSON(&req)
	limit := req.Limit
	if limit <= 0 || limit > 30 {
		limit = 20
	}

	var games []model.Game
	q := s.db.Where("type != ?", model.GameTypeCategory)
	if len(req.GameIDs) > 0 {
		q = q.Where("id IN ?", req.GameIDs)
	} else {
		q = q.Where("header_image = '' OR platforms = '' OR genres = '' OR release_date = '' OR name_en = ''")
	}
	q.Order("id DESC").Limit(limit).Find(&games)

	suggestions := make([]enrichSuggestion, 0, len(games))
	for _, g := range games {
		cur := map[string]string{
			"name_en":      g.NameEN,
			"platforms":    g.Platforms,
			"genres":       g.Genres,
			"release_date": g.ReleaseDate,
			"header_image": g.HeaderImage,
		}
		prop := map[string]string{}
		source := ""
		conf := "high"
		var newBgmID *int

		if g.SteamAppID != nil && *g.SteamAppID > 0 {
			if d, err := s.steam.GetAppDetails(c.Request.Context(), *g.SteamAppID); err == nil && d != nil {
				source = "steam"
				if g.NameEN == "" && d.NameEN != "" {
					prop["name_en"] = d.NameEN
				}
				if g.Genres == "" && len(d.Genres) > 0 {
					if ng := normalizeGenresCSV(strings.Join(d.Genres, ",")); ng != "" {
						prop["genres"] = ng
					}
				}
				if g.ReleaseDate == "" && d.ReleaseDate != "" {
					prop["release_date"] = d.ReleaseDate
				}
				if g.Platforms == "" {
					prop["platforms"] = "Steam"
				}
				if g.HeaderImage == "" && d.HeaderImage != "" {
					prop["header_image"] = d.HeaderImage
				}
			}
		} else if g.BangumiID != nil && *g.BangumiID > 0 {
			if cand, err := s.steam.GetBangumiSubject(c.Request.Context(), *g.BangumiID); err == nil && cand != nil {
				source = "bangumi_id"
				if g.NameEN == "" && cand.NameEN != "" {
					prop["name_en"] = cand.NameEN
				}
				if g.Platforms == "" && len(cand.Platforms) > 0 {
					prop["platforms"] = normalizePlatformsCSV(strings.Join(cand.Platforms, ","))
				}
				if g.Genres == "" && len(cand.Genres) > 0 {
					if ng := normalizeGenresCSV(strings.Join(cand.Genres, ",")); ng != "" {
						prop["genres"] = ng
					}
				}
				if g.ReleaseDate == "" && cand.ReleaseDate != "" {
					prop["release_date"] = cand.ReleaseDate
				}
				if g.HeaderImage == "" && cand.HeaderImage != "" {
					prop["header_image"] = cand.HeaderImage
				}
			}
		} else if g.ParentID == nil {
			if cand := s.findExactBangumiCandidate(c.Request.Context(), g.Name, g.NameEN); cand != nil {
				// 精确命中后再查 subject 详情拿到完整 infobox 平台/类型
				full := cand
				if detailed, err := s.steam.GetBangumiSubject(c.Request.Context(), cand.BangumiID); err == nil && detailed != nil {
					full = detailed
				}
				source = "bangumi_exact"
				conf = "medium"
				bid := full.BangumiID
				newBgmID = &bid
				if g.NameEN == "" && full.NameEN != "" {
					prop["name_en"] = full.NameEN
				}
				if g.Platforms == "" && len(full.Platforms) > 0 {
					prop["platforms"] = normalizePlatformsCSV(strings.Join(full.Platforms, ","))
				}
				if g.Genres == "" && len(full.Genres) > 0 {
					if ng := normalizeGenresCSV(strings.Join(full.Genres, ",")); ng != "" {
						prop["genres"] = ng
					}
				}
				if g.ReleaseDate == "" && full.ReleaseDate != "" {
					prop["release_date"] = full.ReleaseDate
				}
				if g.HeaderImage == "" && full.HeaderImage != "" {
					prop["header_image"] = full.HeaderImage
				}
			}
		}

		if len(prop) > 0 || newBgmID != nil {
			suggestions = append(suggestions, enrichSuggestion{
				GameID:      g.ID,
				GameName:    g.Name,
				Source:      source,
				Confidence:  conf,
				Current:     cur,
				Proposed:    prop,
				BangumiID:   newBgmID,
				HeaderImage: prop["header_image"],
			})
		}
		time.Sleep(120 * time.Millisecond)
	}

	c.JSON(http.StatusOK, gin.H{
		"scanned":     len(games),
		"suggestions": suggestions,
	})
}

// POST /api/v1/admin/games/enrich/apply — 应用人工确认勾选的元数据补全项（自动本地化封面）
func (s *Server) handleAdminEnrichGamesApply(c *gin.Context) {
	var req struct {
		Items []struct {
			GameID      uint              `json:"game_id"`
			Proposed    map[string]string `json:"proposed"`
			BangumiID   *int              `json:"bangumi_id"`
			Overwrite   bool              `json:"overwrite"`
		} `json:"items" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	updated := 0
	for _, it := range req.Items {
		var game model.Game
		if err := s.db.First(&game, it.GameID).Error; err != nil {
			continue
		}
		dirty := false
		if it.BangumiID != nil && *it.BangumiID > 0 && (game.BangumiID == nil || it.Overwrite) {
			bid := *it.BangumiID
			game.BangumiID = &bid
			dirty = true
		}
		if v := strings.TrimSpace(it.Proposed["name_en"]); v != "" && (game.NameEN == "" || it.Overwrite) {
			game.NameEN = v
			dirty = true
		}
		if v := normalizePlatformsCSV(it.Proposed["platforms"]); v != "" && (game.Platforms == "" || it.Overwrite) {
			game.Platforms = mergePlatformsCSV(game.Platforms, v)
			dirty = true
		}
		if v := normalizeGenresCSV(it.Proposed["genres"]); v != "" && (game.Genres == "" || it.Overwrite) {
			game.Genres = mergeCSVUnique(game.Genres, v, normalizeGenresCSV)
			dirty = true
		}
		if v := strings.TrimSpace(it.Proposed["release_date"]); v != "" && (game.ReleaseDate == "" || it.Overwrite) {
			game.ReleaseDate = v
			dirty = true
		}
		if v := strings.TrimSpace(it.Proposed["header_image"]); v != "" && (game.HeaderImage == "" || it.Overwrite) {
			if strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") {
				v = s.localizeGameCover(c.Request.Context(), game.ID, v)
			}
			game.HeaderImage = v
			dirty = true
		}
		if dirty {
			if err := s.db.Save(&game).Error; err == nil {
				updated++
			}
		}
	}

	s.writeAuditLog(c, "enrich_games_apply", "game", strconv.Itoa(updated), fmt.Sprintf("applied=%d/%d", updated, len(req.Items)))
	c.JSON(http.StatusOK, gin.H{"ok": true, "updated": updated})
}
