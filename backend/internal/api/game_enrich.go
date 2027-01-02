package api

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/steam"
	"biliup-clip/backend/internal/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func validateGameLocks(fields []string) (string, error) {
	for _, k := range fields {
		switch k {
		case "name", "name_en", "aliases", "genres", "platforms", "release_date", "header_image":
		default:
			return "", fmt.Errorf("不可锁定的字段 %q", k)
		}
	}
	return mergeAliasesCSV(strings.Join(fields, ",")), nil
}

func buildEnrichment(g model.Game, app *steam.AppDetails, bgm *steam.BangumiGameCandidate) enrichSuggestion {
	current := map[string]string{"name": g.Name, "name_en": g.NameEN, "aliases": g.Aliases, "platforms": model.RuntimePlatforms(g.Platforms, g.SteamAppID != nil), "genres": g.Genres, "release_date": g.ReleaseDate, "header_image": g.HeaderImage}
	s := enrichSuggestion{GameID: g.ID, GameName: g.Name, HeaderImage: g.HeaderImage, Confidence: "high", Current: current, Proposed: map[string]string{}, Origins: map[string]string{}, BoundIDs: g.SourceIDs()}
	// 单值字段仅填空，多值字段保留人工内容并追加新值。
	add := func(k, v, source string) {
		v = strings.TrimSpace(v)
		if v == "" || g.FieldLocked(k) {
			return
		}
		prev := current[k]
		if p, ok := s.Proposed[k]; ok {
			prev = p
		}
		next := v
		switch k {
		case "platforms":
			next = mergePlatformsCSV(prev, v)
		case "genres":
			next = mergeAliasesCSV(prev, normalizeGenresCSV(v))
		case "aliases":
			if strings.EqualFold(g.Name, v) || strings.EqualFold(g.NameEN, v) || strings.EqualFold(s.Proposed["name_en"], v) {
				return
			}
			next = mergeAliasesCSV(prev, v)
		default:
			if prev != "" {
				return
			}
		}
		if next != "" && next != prev {
			s.Proposed[k] = next
			s.Origins[k] = mergeAliasesCSV(s.Origins[k], source)
		}
	}
	if app != nil {
		s.Source = "Steam"
		add("name_en", app.NameEN, "Steam")
		add("header_image", app.HeaderImage, "Steam")
		add("release_date", app.ReleaseDate, "Steam")
		add("genres", strings.Join(app.Genres, ","), "Steam")
	}
	if bgm != nil {
		s.Source = mergeAliasesCSV(s.Source, "Bangumi")
		if g.BangumiID == nil {
			s.BangumiID = &bgm.BangumiID
			s.Confidence = "medium"
		}
		add("name_en", bgm.NameEN, "Bangumi")
		add("header_image", bgm.HeaderImage, "Bangumi")
		add("release_date", bgm.ReleaseDate, "Bangumi")
		add("genres", strings.Join(bgm.Genres, ","), "Bangumi")
		add("platforms", strings.Join(bgm.Platforms, ","), "Bangumi")
		add("aliases", bgm.Name, "Bangumi")
		add("aliases", bgm.NameEN, "Bangumi")
	}
	if app != nil {
		add("aliases", app.Name, "Steam")
		add("aliases", app.NameEN, "Steam")
	}
	return s
}

// 只缓存已绑定来源的最新响应。未确认的同名候选不能写入来源表。
func storeSourceSnapshot(db *gorm.DB, id uint, source, externalID string, details any) error {
	raw, err := json.Marshal(details)
	if err != nil {
		return err
	}
	return db.Exec(`INSERT INTO source_snapshots(source,external_id,payload,synced_at)
 SELECT source,external_id,?,? FROM game_sources WHERE game_id=? AND source=? AND external_id=?
 ON CONFLICT(source,external_id) DO UPDATE SET payload=EXCLUDED.payload,synced_at=EXCLUDED.synced_at`, string(raw), time.Now().UTC(), id, source, externalID).Error
}

func (s *Server) handleAdminEnrichGamesPreview(c *gin.Context) {
	var req struct {
		GameIDs []uint `json:"game_ids"`
		Limit   int    `json:"limit"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{"error": "请求参数错误"})
		return
	}
	if req.Limit <= 0 || req.Limit > 30 {
		req.Limit = 20
	}
	db := s.db.WithContext(c.Request.Context())
	q := db.Where("type <> ?", model.GameTypeCategory)
	if len(req.GameIDs) > 0 {
		q = q.Where("id IN ?", req.GameIDs)
	} else {
		q = q.Where("(header_image = '' OR platforms = '' OR genres = '' OR release_date = '' OR name_en = '') AND (parent_id IS NULL OR steam_app_id IS NOT NULL OR bangumi_id IS NOT NULL)")
	}
	var games []model.Game
	if queryFailed(c, q.Order("id DESC").Limit(req.Limit).Find(&games).Error) {
		return
	}
	suggestions := []enrichSuggestion{}
	warnings := []string{}
	for _, g := range games {
		var app *steam.AppDetails
		var bgm *steam.BangumiGameCandidate
		ids := g.SourceIDs()
		if g.SteamAppID != nil {
			d, err := s.steam.GetAppDetails(c.Request.Context(), *g.SteamAppID)
			if err == nil && d != nil && (d.AppID == 0 || d.AppID == *g.SteamAppID) {
				app = d
				if queryFailed(c, storeSourceSnapshot(db, g.ID, "steam", ids["steam"], app)) {
					return
				}
			} else {
				warnings = append(warnings, fmt.Sprintf("#%d Steam 暂时无法获取", g.ID))
			}
		}
		if g.BangumiID != nil {
			d, err := s.steam.GetBangumiSubject(c.Request.Context(), *g.BangumiID)
			if err == nil && d != nil && d.BangumiID == *g.BangumiID {
				bgm = d
				if queryFailed(c, storeSourceSnapshot(db, g.ID, "bangumi", ids["bangumi"], bgm)) {
					return
				}
			} else {
				warnings = append(warnings, fmt.Sprintf("#%d Bangumi 暂时无法获取", g.ID))
			}
		} else if g.ParentID == nil && (g.SteamAppID == nil || len(req.GameIDs) > 0) {
			if candidate := s.findExactBangumiCandidate(c.Request.Context(), g.Name, g.NameEN); candidate != nil {
				var used int64
				if queryFailed(c, db.Model(&model.Game{}).Where("bangumi_id=?", candidate.BangumiID).Count(&used).Error) {
					return
				}
				if used == 0 {
					bgm = candidate
				} else {
					warnings = append(warnings, fmt.Sprintf("#%d 的同名候选 Bangumi %d 已关联其他条目，请核对重复游戏", g.ID, candidate.BangumiID))
				}
			}
		}
		item := buildEnrichment(g, app, bgm)
		if len(item.Proposed) > 0 || item.BangumiID != nil {
			suggestions = append(suggestions, item)
		}
		if c.Request.Context().Err() != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	c.JSON(http.StatusOK, gin.H{"scanned": len(games), "suggestions": suggestions, "warnings": warnings})
}

type enrichmentUpdate struct {
	GameID    uint              `json:"game_id"`
	Proposed  map[string]string `json:"proposed"`
	BoundIDs  map[string]string `json:"bound_ids"`
	BangumiID *int              `json:"bangumi_id"`
	Overwrite bool              `json:"overwrite"`
}

func applyGameFields(g *model.Game, it enrichmentUpdate) bool {
	changed := false
	for k, target := range map[string]*string{"name_en": &g.NameEN, "aliases": &g.Aliases, "platforms": &g.Platforms, "genres": &g.Genres, "release_date": &g.ReleaseDate, "header_image": &g.HeaderImage} {
		v := strings.TrimSpace(it.Proposed[k])
		if v == "" || g.FieldLocked(k) {
			continue
		}
		switch k {
		case "aliases", "genres":
			v = mergeAliasesCSV(*target, v)
		case "platforms":
			v = mergePlatformsCSV(*target, v)
		default:
			if *target != "" && !it.Overwrite {
				continue
			}
		}
		if v != *target {
			*target = v
			changed = true
		}
	}
	return changed
}

func (s *Server) handleAdminEnrichGamesApply(c *gin.Context) {
	var req struct {
		Items []enrichmentUpdate `json:"items" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Items) > 30 {
		c.JSON(400, gin.H{"error": "补全请求无效，每批最多 30 款游戏"})
		return
	}
	pending := make([]model.Game, 0, len(req.Items))
	for _, it := range req.Items {
		var g model.Game
		if err := s.db.First(&g, it.GameID).Error; err != nil || g.Type == model.GameTypeCategory {
			c.JSON(400, gin.H{"error": "找不到可补全的游戏"})
			return
		}
		if it.BoundIDs != nil && !maps.Equal(it.BoundIDs, g.SourceIDs()) {
			c.JSON(409, gin.H{"error": "数据源已变更，请重新预览"})
			return
		}
		dirty := applyGameFields(&g, it)
		if it.BangumiID != nil && *it.BangumiID > 0 && g.BangumiID == nil {
			g.BangumiID = it.BangumiID
			dirty = true
		}
		if !dirty {
			continue
		}
		if g.HeaderImage != "" && g.HeaderImage == it.Proposed["header_image"] && !g.FieldLocked("header_image") && strings.HasPrefix(g.HeaderImage, "http") {
			g.HeaderImage = s.localizeGameCover(c.Request.Context(), g.ID, g.HeaderImage)
		}
		if _, err := service.PrepareGameCategory(s.db, &g); err != nil {
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}
		pending = append(pending, g)
	}
	// 封面请求在事务外完成。再次检查版本和锁，任一绑定冲突均回滚整批。
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		for i := range pending {
			g := &pending[i]
			var current model.Game
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&current, g.ID).Error; err != nil {
				return err
			}
			if !current.UpdatedAt.Equal(g.UpdatedAt) || current.LockedFields != g.LockedFields {
				return fmt.Errorf("#%d 记录已变动，请重新扫描", g.ID)
			}
			r := tx.Set("catalog_method", "confirmed").Model(g).Where("locked_fields = ?", g.LockedFields).Select("name_en", "aliases", "platforms", "genres", "release_date", "header_image", "bangumi_id", "catalog_key", "updated_at").Updates(g)
			if r.Error != nil {
				return fmt.Errorf("#%d 补全失败: %w", g.ID, r.Error)
			}
			if r.RowsAffected != 1 {
				return fmt.Errorf("#%d 已变动，请重新扫描", g.ID)
			}
		}
		return nil
	})
	if err != nil {
		c.JSON(409, gin.H{"error": err.Error()})
		return
	}
	updated := len(pending)
	s.writeAuditLog(c, "enrich_games_apply", "game", strconv.Itoa(updated), fmt.Sprintf("applied=%d/%d", updated, len(req.Items)))
	c.JSON(http.StatusOK, gin.H{"ok": true, "updated": updated})
}
