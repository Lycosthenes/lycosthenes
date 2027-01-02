package api

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"biliup-clip/backend/internal/model"
	"github.com/gin-gonic/gin"
)

func TestMinecraftCatalog(t *testing.T) {
	s, db := setupDataAuditTestServer(t)
	if err := db.AutoMigrate(&model.GameIDRedirect{}, &model.AuditLog{}); err != nil {
		t.Fatal(err)
	}
	s.adminToken = "local-test"
	r := gin.New()
	r.GET("/games/search", s.handleSearchGames)
	r.GET("/games/:id", s.handleGetGameDetail)
	r.POST("/custom", s.handleCreateCustomGame)
	r.POST("/admin", s.handleAdminCreateGame)
	r.PATCH("/games/:id", s.handleAdminPatchGame)
	r.POST("/batch", s.handleAdminBatchGames)
	call := func(method, path, body string, status int, ret any) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("X-Admin-Token", "local-test")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s: %d %s", path, body, w.Code, w.Body.String())
		}
		if ret != nil {
			if err := json.Unmarshal(w.Body.Bytes(), ret); err != nil {
				t.Fatal(err)
			}
		}
	}
	key := model.CatalogMinecraft
	// 保证即使父项在默认候选前 20 名以外也能导入。
	for i := 1; i <= 23; i++ {
		if err := db.Create(&model.Game{Name: fmt.Sprintf("Game %d", i), Type: model.GameTypeNonSteam}).Error; err != nil {
			t.Fatal(err)
		}
	}
	root := model.Game{ID: 41, Name: "方块游戏", Type: model.GameTypeNonSteam, CatalogKey: &key, Platforms: "PC,Switch"}
	for _, game := range []model.Game{root, {ID: 42, Name: "Minecraft Dungeons", Type: model.GameTypeSteam}, {ID: 43, Name: "直播环节", Type: model.GameTypeCategory}} {
		if err := db.Create(&game).Error; err != nil {
			t.Fatal(err)
		}
	}
	var existing model.Game
	call("POST", "/custom", `{"name":"Minecraft"}`, 200, &existing)
	if existing.ID != root.ID {
		t.Fatal("created duplicate root")
	}
	var pack model.Game
	call("POST", "/custom", `{"name":"Pack","parent_id":41,"sub_kind":"modpack","modrinth_id":"AbC12","aliases":"Minecraft,我的世界,MC,small-pack"}`, 200, &pack)
	if pack.Platforms != "PC" || pack.Aliases != "small-pack" || pack.ModrinthID == nil || *pack.ModrinthID != "AbC12" {
		t.Fatal(pack)
	}
	call("POST", "/custom", `{"name":"Renamed","parent_id":41,"modrinth_id":"AbC12"}`, 200, &existing)
	if existing.ID != pack.ID {
		t.Fatal("created duplicate pack")
	}
	call("POST", "/custom", `{"name":"pack","parent_id":41,"modrinth_id":"Other"}`, 409, nil)
	call("PATCH", fmt.Sprintf("/games/%d", pack.ID), `{"name":"New pack","aliases":"Old Pack","modrinth_id":"AbC12"}`, 200, nil)
	call("POST", "/custom", `{"name":"old pack","parent_id":41}`, 200, &existing)
	if existing.ID != pack.ID || existing.Name != "New pack" {
		t.Fatal("old name created a duplicate")
	}
	call("POST", "/custom", `{"name":"old pack","parent_id":41,"modrinth_id":"Other"}`, 409, nil)
	call("POST", "/admin", `{"name":"old pack","parent_id":41}`, 409, nil)
	call("POST", "/admin", `{"name":"old pack","parent_id":42,"sub_kind":"event"}`, 201, nil)
	var other model.Game
	if err := db.Where("parent_id = ?", 42).First(&other).Error; err != nil {
		t.Fatal(err)
	}
	call("POST", "/batch", fmt.Sprintf(`{"action":"set_parent","parent_id":41,"game_ids":[1,%d],"sub_kind":"event"}`, other.ID), 400, nil)
	var moved int64
	if err := db.Model(&model.Game{}).Where("parent_id = ? AND id IN ?", 41, []uint{1, other.ID}).Count(&moved).Error; err != nil || moved != 0 {
		t.Fatal("conflicting batch partially moved games")
	}
	call("PATCH", fmt.Sprintf("/games/%d", pack.ID), `{"sub_kind":"event"}`, 400, nil)
	for _, kind := range []string{"mod", "minigame", "event"} {
		call("POST", "/custom", fmt.Sprintf(`{"name":%q,"parent_id":41,"sub_kind":%q}`, kind, kind), 200, nil)
	}
	for _, body := range []string{
		`{"name":"invalid","sub_kind":"mod"}`, `{"name":"invalid","modrinth_id":"x"}`,
		`{"name":"invalid","parent_id":41,"sub_kind":"bad"}`, `{"name":"invalid","parent_id":43}`,
		`{"name":"invalid","parent_id":42,"modrinth_id":"x"}`, `{"name":"invalid","parent_id":0}`,
		fmt.Sprintf(`{"name":"invalid","parent_id":%d}`, pack.ID),
	} {
		call("POST", "/custom", body, 400, nil)
	}
	call("PATCH", "/games/41", `{"parent_id":42}`, 400, nil)
	call("PATCH", "/games/42", `{"parent_id":42}`, 400, nil)
	call("POST", "/batch", `{"action":"set_parent","parent_id":42,"game_ids":[1,41],"sub_kind":"event"}`, 400, nil)
	var first model.Game
	if err := db.First(&first, 1).Error; err != nil || first.ParentID != nil {
		t.Fatal("batch did not roll back")
	}
	var results struct{ Local, Parents []model.Game }
	call("GET", "/games/search?platform=Minecraft&external=false&steam=false", "", 200, &results)
	if len(results.Local) != 4 || len(results.Parents) != 20 || results.Parents[0].ID != 41 {
		t.Fatalf("local=%d parents=%+v", len(results.Local), results.Parents)
	}
	if err := db.Create(&model.GameIDRedirect{OldGameID: 499, NewGameID: 41}).Error; err != nil {
		t.Fatal(err)
	}
	var detail struct {
		RedirectedFrom uint `json:"redirected_from"`
		Game           model.Game
		Children       []model.Game
	}
	call("GET", "/games/499", "", 200, &detail)
	if detail.RedirectedFrom != 499 || detail.Game.ID != 41 || len(detail.Children) != 4 {
		t.Fatal(detail)
	}
	var extras []model.Game
	for i := 0; i < 505; i++ {
		extras = append(extras, model.Game{Name: fmt.Sprintf("Extra %d", i), Type: model.GameTypeSteam})
	}
	if err := db.CreateInBatches(&extras, 40).Error; err != nil {
		t.Fatal(err)
	}
	var total int64
	if err := db.Model(&model.Game{}).Count(&total).Error; err != nil {
		t.Fatal(err)
	}
	call("GET", "/games/search?external=false&steam=false&limit=500", "", 200, &results)
	if len(results.Local) != 500 {
		t.Fatal("regular search limit changed")
	}
	call("GET", "/games/search?external=false&steam=false&full_catalog=true", "", 200, &results)
	if int64(len(results.Local)) != total {
		t.Fatalf("incomplete catalog: %d of %d", len(results.Local), total)
	}
}
