package model

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

// 每个来源在同一游戏只有一个主条目，来源内部的 ID 区分大小写。
type GameSource struct {
	GameID       uint       `json:"game_id,omitempty"`
	Source       string     `json:"source"`
	ExternalID   string     `json:"external_id"`
	MatchMethod  string     `json:"match_method"`
	Verified     bool       `json:"verified"`
	LastSyncedAt *time.Time `json:"last_synced_at,omitempty" gorm:"->"`
}

var ErrSourceConflict = errors.New("该来源 ID 已绑定其他游戏")
var sourceKey = regexp.MustCompile("^[a-z][a-z0-9_-]{0,39}$")

func builtinSource(s string) bool { return s == "steam" || s == "bangumi" || s == "modrinth" }

func (g Game) SourceIDs() map[string]string {
	out := map[string]string{}
	if g.SteamAppID != nil && *g.SteamAppID > 0 {
		out["steam"] = strconv.FormatInt(*g.SteamAppID, 10)
	}
	if g.BangumiID != nil && *g.BangumiID > 0 {
		out["bangumi"] = strconv.Itoa(*g.BangumiID)
	}
	if g.ModrinthID != nil && *g.ModrinthID != "" {
		out["modrinth"] = *g.ModrinthID
	}
	return out
}

func SyncGameSources(tx *gorm.DB, g Game, method string) error {
	return replaceSources(tx, g.ID, g.SourceIDs(), true, method)
}

// 其他来源仅记录管理员明确绑定的 ID。三种内置来源由兼容字段统一写入。
func ReplaceExtraSources(tx *gorm.DB, id uint, sources []GameSource) error {
	wanted := map[string]string{}
	for _, s := range sources {
		key := strings.ToLower(strings.TrimSpace(s.Source))
		ext := strings.TrimSpace(s.ExternalID)
		if builtinSource(key) || !sourceKey.MatchString(key) || ext == "" || len(ext) > 192 || wanted[key] != "" {
			return errors.New("来源需使用唯一英文标识，外部 ID 不能为空，内置来源请通过对应字段编辑")
		}
		wanted[key] = ext
	}
	return replaceSources(tx, id, wanted, false, "manual")
}

func replaceSources(tx *gorm.DB, id uint, wanted map[string]string, builtin bool, method string) error {
	var current []GameSource
	if err := tx.Where("game_id = ?", id).Find(&current).Error; err != nil {
		return err
	}
	for _, row := range current {
		if builtinSource(row.Source) != builtin {
			continue
		}
		if wanted[row.Source] == row.ExternalID {
			delete(wanted, row.Source)
			continue
		}
		if err := removeSource(tx, row); err != nil {
			return err
		}
	}
	for key, ext := range wanted {
		r := tx.Exec(`INSERT INTO game_sources(game_id,source,external_id,match_method,verified)
 VALUES(?,?,?,?,?) ON CONFLICT(source,external_id) DO NOTHING`, id, key, ext, method, method == "manual" || method == "confirmed")
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected != 1 {
			return fmt.Errorf("%w (%s %s)", ErrSourceConflict, key, ext)
		}
	}
	return nil
}

func removeSource(tx *gorm.DB, row GameSource) error {
	if err := tx.Exec("DELETE FROM source_snapshots WHERE source=? AND external_id=?", row.Source, row.ExternalID).Error; err != nil {
		return err
	}
	return tx.Exec("DELETE FROM game_sources WHERE game_id=? AND source=? AND external_id=?", row.GameID, row.Source, row.ExternalID).Error
}

// 合并前移动完整绑定，避免级联删除旧快照或覆盖目标已有的同来源 ID。
func MoveGameSources(tx *gorm.DB, src, dst uint) error {
	if !tx.Migrator().HasTable("game_sources") {
		return nil
	}
	var n int64
	if err := tx.Raw(`SELECT COUNT(*) FROM game_sources s JOIN game_sources d ON s.source=d.source WHERE s.game_id=? AND d.game_id=?`, src, dst).Scan(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return errors.New("两个游戏在同一来源有不同 ID，请先核对并解除错误绑定")
	}
	return tx.Exec("UPDATE game_sources SET game_id=? WHERE game_id=?", dst, src).Error
}

func PlatformName(s string) string {
	s = strings.TrimSpace(s)
	switch strings.ToLower(s) {
	case "steam", "pc", "windows", "win", "电脑":
		return "PC"
	case "switch", "nintendo switch", "ns":
		return "Switch"
	case "switch 2", "switch2", "nintendo switch 2", "ns2":
		return "Switch 2"
	case "手游", "mobile", "手机":
		return "手游"
	case "android", "安卓":
		return "Android"
	case "ios":
		return "iOS"
	case "web", "网页":
		return "Web"
	case "ps1", "ps2", "ps3", "ps4", "ps5", "psv", "psp", "3ds", "nds", "gba":
		return strings.ToUpper(s)
	case "xbox":
		return "Xbox"
	case "wiiu", "wii u":
		return "Wii U"
	}
	return s
}

func Tokens(raw string, platform bool) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return strings.ContainsRune(",，;；", r) || (platform && (r == '/' || r == '、'))
	})
	seen := map[string]bool{}
	var out []string
	for _, part := range parts {
		v := strings.TrimSpace(part)
		if platform {
			v = PlatformName(v)
		}
		key := strings.ToLower(v)
		if v != "" && !seen[key] {
			out = append(out, v)
			seen[key] = true
		}
	}
	return out
}

func RuntimePlatforms(raw string, steam bool) string {
	if steam {
		raw += ",PC"
	}
	return strings.Join(Tokens(raw, true), ",")
}

func clearMetadata(tx *gorm.DB, id uint) error {
	for _, table := range []string{"game_names", "game_platforms", "game_genres", "game_channels"} {
		if err := tx.Exec("DELETE FROM "+table+" WHERE game_id=?", id).Error; err != nil {
			return err
		}
	}
	return nil
}

func SyncGameMetadata(tx *gorm.DB, g Game) error {
	if err := clearMetadata(tx, g.ID); err != nil {
		return err
	}
	for kind, names := range map[string][]string{"display": {g.Name}, "original": {g.NameEN}, "alias": Tokens(g.Aliases, false)} {
		for i, name := range names {
			if strings.TrimSpace(name) == "" {
				continue
			}
			if err := tx.Exec("INSERT INTO game_names(game_id,kind,name,position) VALUES(?,?,?,?)", g.ID, kind, name, i).Error; err != nil {
				return err
			}
		}
	}
	for i, name := range Tokens(RuntimePlatforms(g.Platforms, g.SteamAppID != nil), true) {
		code := strings.ToLower(strings.ReplaceAll(name, " ", ""))
		if err := tx.Exec("INSERT INTO platforms(code,name) VALUES(?,?) ON CONFLICT DO NOTHING", code, name).Error; err != nil {
			return err
		}
		if err := tx.Exec("INSERT INTO game_platforms(game_id,platform_code,position) VALUES(?,?,?)", g.ID, code, i).Error; err != nil {
			return err
		}
	}
	for i, name := range Tokens(g.Genres, false) {
		if err := tx.Exec("INSERT INTO genres(name) VALUES(?) ON CONFLICT DO NOTHING", name).Error; err != nil {
			return err
		}
		if err := tx.Exec("INSERT INTO game_genres(game_id,genre,position) VALUES(?,?,?)", g.ID, name, i).Error; err != nil {
			return err
		}
	}
	id := g.ID
	return tx.Exec(`INSERT INTO game_channels(game_id,channel) SELECT game_id,source FROM game_sources WHERE game_id=? AND source IN ('steam','epic','gog','nintendo','psn','xbox')`, id).Error
}

// 单条新增、Save 和 Model(&g).Updates 共用同一事务。重新读行可兼容局部更新。
// 首次安装时 v2 预置游戏早于 v11、v12，旧结构在迁移中一次性回填。
func (g *Game) AfterSave(tx *gorm.DB) error {
	if g.ID == 0 || !tx.Migrator().HasTable("game_channels") {
		return nil
	}
	var stored Game
	if err := tx.First(&stored, g.ID).Error; err != nil {
		return err
	}
	method := "import"
	if v, ok := tx.Get("catalog_method"); ok {
		method, _ = v.(string)
	}
	if err := SyncGameSources(tx, stored, method); err != nil {
		return err
	}
	return SyncGameMetadata(tx, stored)
}

func (g *Game) BeforeDelete(tx *gorm.DB) error {
	if g.ID == 0 || !tx.Migrator().HasTable("game_channels") {
		return nil
	}
	if err := clearMetadata(tx, g.ID); err != nil {
		return err
	}
	var sources []GameSource
	if err := tx.Where("game_id = ?", g.ID).Find(&sources).Error; err != nil {
		return err
	}
	for _, row := range sources {
		if err := removeSource(tx, row); err != nil {
			return err
		}
	}
	return nil
}

// 批量读取结构化字段，保留旧客户端的 CSV 形状，避免逐游戏查询。
func LoadCatalog(db *gorm.DB, games []Game) error {
	if len(games) == 0 {
		return nil
	}
	ids := make([]uint, 0, len(games))
	byID := map[uint]*Game{}
	for i := range games {
		g := &games[i]
		g.EntityType = "game"
		if g.Type == GameTypeCategory {
			g.EntityType = "category"
		} else if g.ParentID != nil && g.SubKind != "" {
			g.EntityType = g.SubKind
		}
		byID[g.ID] = g
		ids = append(ids, g.ID)
	}
	if !db.Migrator().HasTable("game_channels") {
		return nil
	}
	var sources []GameSource
	if err := db.Raw(`SELECT s.*,ss.synced_at AS last_synced_at FROM game_sources s LEFT JOIN source_snapshots ss
 ON ss.source=s.source AND ss.external_id=s.external_id WHERE s.game_id IN ? ORDER BY s.source`, ids).Scan(&sources).Error; err != nil {
		return err
	}
	for _, g := range byID {
		g.Sources = nil
		g.Channels = nil
		g.Platforms = ""
		g.Genres = ""
		g.Aliases = ""
	}
	for _, s := range sources {
		g := byID[s.GameID]
		g.Sources = append(g.Sources, s)
	}
	var rows []struct {
		GameID      uint
		Kind, Value string
	}
	if err := db.Raw(`SELECT game_id,kind,name AS value,position FROM game_names WHERE game_id IN ?
 UNION ALL SELECT game_id,'platform',p.name,position FROM game_platforms gp JOIN platforms p ON p.code=gp.platform_code WHERE game_id IN ?
 UNION ALL SELECT game_id,'genre',genre,position FROM game_genres WHERE game_id IN ?
 UNION ALL SELECT game_id,'channel',channel,0 FROM game_channels WHERE game_id IN ?
 ORDER BY game_id,kind,position,value`, ids, ids, ids, ids).Scan(&rows).Error; err != nil {
		return err
	}
	add := func(target *string, s string) {
		if *target != "" {
			*target += ","
		}
		*target += s
	}
	for _, r := range rows {
		g := byID[r.GameID]
		switch r.Kind {
		case "display":
			g.Name = r.Value
		case "original":
			g.NameEN = r.Value
		case "alias":
			add(&g.Aliases, r.Value)
		case "platform":
			add(&g.Platforms, r.Value)
		case "genre":
			add(&g.Genres, r.Value)
		case "channel":
			g.Channels = append(g.Channels, r.Value)
		}
	}
	return nil
}

func (g Game) FieldLocked(field string) bool {
	return strings.Contains(","+g.LockedFields+",", ","+field+",")
}
