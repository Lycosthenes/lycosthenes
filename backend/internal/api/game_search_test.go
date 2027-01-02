package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/steam"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupGameSearchTestServer(t *testing.T) (*Server, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open in-memory sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.Game{}, &model.Segment{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	srv := &Server{
		db:    db,
		steam: steam.NewClient(),
	}
	return srv, db
}

func TestHandleSearchGamesRecencyAndRelevance(t *testing.T) {
	srv, db := setupGameSearchTestServer(t)

	now := time.Now()
	appID := int64(646570)
	games := []model.Game{
		{ID: 1, Type: model.GameTypeNonSteam, Name: "未用过的老游戏", UpdatedAt: now.Add(-48 * time.Hour)},
		{ID: 2, Type: model.GameTypeSteam, SteamAppID: &appID, Name: "杀戮尖塔", NameEN: "Slay the Spire", Aliases: "塔塔,STS", Platforms: "Steam", UpdatedAt: now.Add(-24 * time.Hour)},
		{ID: 3, Type: model.GameTypeNonSteam, Name: "杀戮尖塔2", NameEN: "Slay the Spire 2", Platforms: "Steam", UpdatedAt: now.Add(-12 * time.Hour)},
		{ID: 4, Type: model.GameTypeNonSteam, Name: "全站刚标过的游戏", UpdatedAt: now.Add(-36 * time.Hour)},
		{ID: 5, Type: model.GameTypeNonSteam, Name: "我刚用过的游戏", UpdatedAt: now.Add(-36 * time.Hour)},
	}
	for i := range games {
		if err := db.Create(&games[i]).Error; err != nil {
			t.Fatalf("create game %d: %v", games[i].ID, err)
		}
	}

	myPrivateID := "0123456789abcdef0123456789abcdef"
	myPubID := service.HashPrivateUserID(myPrivateID)

	segs := []model.Segment{
		{UUID: "s1", SessionID: 1, StartTime: 0, EndTime: 600, GameID: 4, SubmitterID: "other_user", CreatedAt: now.Add(-10 * time.Minute)},
		{UUID: "s2", SessionID: 1, StartTime: 600, EndTime: 1200, GameID: 5, SubmitterID: myPubID, CreatedAt: now.Add(-20 * time.Minute)},
		{UUID: "s3", SessionID: 1, StartTime: 1200, EndTime: 1800, GameID: 3, SubmitterID: myPubID, CreatedAt: now.Add(-5 * time.Minute)},
		{UUID: "s4", SessionID: 1, StartTime: 1800, EndTime: 2400, GameID: 2, SubmitterID: "other_user", CreatedAt: now.Add(-2 * time.Hour)},
	}
	for i := range segs {
		if err := db.Create(&segs[i]).Error; err != nil {
			t.Fatalf("create seg %s: %v", segs[i].UUID, err)
		}
	}

	r := gin.New()
	r.GET("/api/v1/games/search", srv.handleSearchGames)

	// 1) 空搜索：当前用户最近使用的游戏排最前（3 -> 5），接着全站最近使用的（4 -> 2），最后未用过的（1）
	req := httptest.NewRequest(http.MethodGet, "/api/v1/games/search?q=&steam=false&external=false&limit=50", nil)
	req.Header.Set("X-Private-User-ID", myPrivateID)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d, body=%s", w.Code, w.Body.String())
	}

	var resp struct {
		Local     []model.Game `json:"local"`
		RecentIDs []uint       `json:"recent_ids"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	wantOrder := []uint{3, 5, 4, 2, 1}
	if len(resp.Local) != len(wantOrder) {
		t.Fatalf("got %d local games, want %d", len(resp.Local), len(wantOrder))
	}
	for i, wantID := range wantOrder {
		if resp.Local[i].ID != wantID {
			t.Fatalf("empty search index %d: got game ID %d (%s), want %d", i, resp.Local[i].ID, resp.Local[i].Name, wantID)
		}
	}
	if len(resp.RecentIDs) < 4 || resp.RecentIDs[0] != 3 || resp.RecentIDs[1] != 5 || resp.RecentIDs[2] != 4 || resp.RecentIDs[3] != 2 {
		t.Fatalf("unexpected recent_ids: %v", resp.RecentIDs)
	}

	// 2) 带空格模糊搜索："杀戮 尖塔" 能命中 2 和 3，且精确/规范化匹配 "杀戮尖塔"(ID=2) 排在前缀匹配 "杀戮尖塔2"(ID=3) 前面
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/games/search?q=%E6%9D%80%E6%88%AE%20%E5%B0%96%E5%A1%94&steam=false&external=false", nil)
	req2.Header.Set("X-Private-User-ID", myPrivateID)
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req2)
	var resp2 struct {
		Local []model.Game `json:"local"`
	}
	if err := json.Unmarshal(w2.Body.Bytes(), &resp2); err != nil {
		t.Fatalf("unmarshal resp2: %v", err)
	}
	if len(resp2.Local) != 2 || resp2.Local[0].ID != 2 || resp2.Local[1].ID != 3 {
		t.Fatalf("fuzzy search got %+v, want [2, 3]", resp2.Local)
	}

	// 3) 同等相关度前缀搜索："杀戮" 同时前缀匹配 2 和 3，最近用过的 ID=3 排在 ID=2 前面！
	req3 := httptest.NewRequest(http.MethodGet, "/api/v1/games/search?q=%E6%9D%80%E6%88%AE&steam=false&external=false", nil)
	req3.Header.Set("X-Private-User-ID", myPrivateID)
	w3 := httptest.NewRecorder()
	r.ServeHTTP(w3, req3)
	var resp3 struct {
		Local []model.Game `json:"local"`
	}
	if err := json.Unmarshal(w3.Body.Bytes(), &resp3); err != nil {
		t.Fatalf("unmarshal resp3: %v", err)
	}
	if len(resp3.Local) != 2 || resp3.Local[0].ID != 3 || resp3.Local[1].ID != 2 {
		t.Fatalf("tie-break recency search got %+v, want [3, 2]", resp3.Local)
	}
}

type unavailableGameSource struct{}

func (unavailableGameSource) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, http.ErrHandlerTimeout
}

func TestHandleSearchGamesPartialResults(t *testing.T) {
	srv, db := setupGameSearchTestServer(t)
	if err := db.Create(&model.Game{ID: 1, Name: "Example", Type: model.GameTypeNonSteam}).Error; err != nil {
		t.Fatal(err)
	}
	previous := http.DefaultTransport
	http.DefaultTransport = unavailableGameSource{}
	t.Cleanup(func() { http.DefaultTransport = previous })
	r := gin.New()
	r.GET("/search", srv.handleSearchGames)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/search?q=Example&steam=false", nil))
	var body struct {
		Local   []model.Game
		Sources []string `json:"degraded_sources"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || len(body.Local) != 1 || len(body.Sources) != 2 || body.Sources[0] != "Bangumi" || body.Sources[1] != "Modrinth" {
		t.Fatalf("unexpected response %d %s", w.Code, w.Body.String())
	}
}
