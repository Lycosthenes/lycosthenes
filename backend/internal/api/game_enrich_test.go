package api

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/database"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/steam"
	"biliup-clip/backend/internal/service"
	"github.com/gin-gonic/gin"
)

func TestMultiSourceCatalogAndLocks(t *testing.T) {
	db, err := database.Init(&config.Config{SQLitePath: filepath.Join(t.TempDir(), "sources.db")})
	if err != nil {
		t.Fatal(err)
	}
	conn, _ := db.DB()
	defer conn.Close()
	s := &Server{db: db, cfg: &config.Config{}, respCache: newResponseCache()}
	r := gin.New()
	r.PATCH("/game/:id", s.handleAdminPatchGame)
	r.POST("/apply", s.handleAdminEnrichGamesApply)
	call := func(method, path, body string, code int) {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		if w.Code != code {
			t.Fatalf("want %d got %d %s", code, w.Code, w.Body.String())
		}
	}
	b, app := 4040, int64(123456)
	g := model.Game{Name: "游戏", Type: "steam", Platforms: "Steam", Genres: "动作", SteamAppID: &app, BangumiID: &b}
	if err := db.Create(&g).Error; err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/game/%d", g.ID)
	bg := &steam.BangumiGameCandidate{BangumiID: b, Name: "游戏别称", NameEN: "Alias", Genres: []string{"卡牌", "动作"}, Platforms: []string{"Nintendo Switch", "Mobile"}, HeaderImage: "bgm"}
	st := &steam.AppDetails{AppID: app, Name: "游戏", NameEN: "Title", HeaderImage: "steam", Genres: []string{"ACT", "RPG"}}
	result := buildEnrichment(g, st, bg)
	if result.Proposed["name_en"] != "Title" || result.Proposed["platforms"] != "PC,Switch,手游" || result.Proposed["genres"] != "动作,角色扮演,卡牌" || result.Origins["genres"] != "Steam,Bangumi" || result.Proposed["header_image"] != "steam" {
		t.Fatalf("wrong precedence %+v", result)
	}
	if err := storeSourceSnapshot(db, g.ID, "steam", "123456", st); err != nil {
		t.Fatal(err)
	}
	call("PATCH", path, `{"locked_fields":["bad"]}`, 400)
	call("PATCH", path, `{"locked_fields":["name_en","genres"],"extra_sources":[{"source":"GOG","external_id":"Test-ID"}]}`, 200)
	read := func() model.Game {
		t.Helper()
		items := []model.Game{{ID: g.ID}}
		if err := db.First(&items[0], g.ID).Error; err != nil {
			t.Fatal(err)
		}
		if err := model.LoadCatalog(db, items); err != nil {
			t.Fatal(err)
		}
		return items[0]
	}
	got := read()
	if len(got.Sources) != 3 || got.Sources[2].LastSyncedAt == nil || len(got.Channels) != 2 || !got.FieldLocked("genres") {
		t.Fatalf("sources or locks %+v", got)
	}
	if buildEnrichment(got, st, bg).Proposed["name_en"] != "" {
		t.Fatal("locked field proposed")
	}
	call("POST", "/apply", fmt.Sprintf(`{"items":[{"game_id":%d,"bound_ids":{},"proposed":{"genres":"策略"}}]}`, g.ID), 409)
	call("POST", "/apply", fmt.Sprintf(`{"items":[{"game_id":%d,"bound_ids":{"steam":"123456","bangumi":"4040"},"overwrite":true,"proposed":{"name_en":"New","genres":"策略","platforms":"Switch","aliases":"新名称"}}]}`, g.ID), 200)
	got = read()
	if got.NameEN != "" || got.Genres != "动作" || got.Platforms != "PC,Switch" || got.Aliases != "新名称" {
		t.Fatalf("locked data changed or missing values: %+v", got)
	}
	other := model.Game{Name: "other", Type: "non_steam"}
	if err := db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	call("POST", "/apply", fmt.Sprintf(`{"items":[{"game_id":%d,"proposed":{"aliases":"错误别名"}},{"game_id":%d,"bangumi_id":4040}]}`, g.ID, other.ID), 409)
	if err := service.CheckNewGameSource(db, model.Game{Name: "OTHER", SteamAppID: &app}); err == nil {
		t.Fatal("missed conflicting name")
	}
	if read().Aliases != "新名称" {
		t.Fatal("conflict partially committed")
	}
	call("PATCH", path, `{"clear_steam_appid":true,"extra_sources":[]}`, 200)
	got = read()
	if len(got.Sources) != 1 || got.Sources[0].Source != "bangumi" || len(got.Channels) > 0 {
		t.Fatalf("stale mappings: %+v", got)
	}
	var count int64
	if err := db.Table("source_snapshots").Count(&count).Error; err != nil || count != 0 {
		t.Fatal("stale snapshot")
	}
}

func TestGalleryChildPlatforms(t *testing.T) {
	db, err := database.Init(&config.Config{SQLitePath: filepath.Join(t.TempDir(), "child-platforms.db")})
	if err != nil {
		t.Fatal(err)
	}
	conn, _ := db.DB()
	defer conn.Close()
	parent := model.Game{Name: "Parent", Type: model.GameTypeNonSteam, Platforms: "PC"}
	if err := db.Create(&parent).Error; err != nil {
		t.Fatal(err)
	}
	child := model.Game{Name: "Child", Type: model.GameTypeNonSteam, Platforms: "PC,Mobile", ParentID: &parent.ID, SubKind: "spinoff"}
	if err := db.Create(&child).Error; err != nil {
		t.Fatal(err)
	}
	s := &Server{db: db, cfg: &config.Config{}, respCache: newResponseCache()}
	r := gin.New()
	r.GET("/games", s.handleListGamesGallery)
	r.GET("/games/:id", s.handleGetGameDetail)
	get := func(path string, dest any) {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), dest) != nil {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	var gallery struct{ Items []gameGalleryCard }
	get("/games?platform=手游", &gallery)
	var detail struct{ Children []gameChildBrief }
	get(fmt.Sprintf("/games/%d", parent.ID), &detail)
	for _, g := range gallery.Items {
		if g.ID != parent.ID {
			continue
		}
		for _, kids := range [][]gameChildBrief{g.Children, detail.Children} {
			if len(kids) != 1 || kids[0].ID != child.ID || kids[0].Platforms != "PC,手游" || g.Platforms != "PC" {
				t.Fatalf("parent %s children %+v", g.Platforms, kids)
			}
		}
		return
	}
	t.Fatal("child platform did not match parent")
}
