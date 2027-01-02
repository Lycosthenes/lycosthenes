package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/steam"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupDataAuditTestServer(t *testing.T) (*Server, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&model.Game{},
		&model.StreamSession{},
		&model.Video{},
		&model.VideoPart{},
		&model.Segment{},
		&model.AIAnalysisJob{},
		&model.FeedbackReport{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return &Server{
		cfg:       &config.Config{},
		db:        db,
		steam:     steam.NewClient(),
		consensus: service.NewConsensusService(db),
		respCache: newResponseCache(),
	}, db
}

func TestAIDraftOverlapsHuman(t *testing.T) {
	cases := []struct {
		name string
		s, e float64
		segs []model.Segment
		want bool
	}{
		{"无人工切片不重叠", 0, 3600, nil, false},
		{"不相邻时段不重叠", 3600, 7200, []model.Segment{{StartTime: 0, EndTime: 3500}}, false},
		{"边界轻微重叠(<35%)不隐藏", 3400, 7000, []model.Segment{{StartTime: 0, EndTime: 3600}}, false},
		{"单段覆盖>=35%隐藏", 0, 3600, []model.Segment{{StartTime: 100, EndTime: 2000}}, true},
		{"两段拼接覆盖>=35%隐藏", 0, 1000, []model.Segment{
			{StartTime: 0, EndTime: 200},
			{StartTime: 200, EndTime: 400},
		}, true},
		{"重复重叠的人工切片不重复累加覆盖率", 0, 1000, []model.Segment{
			{StartTime: 0, EndTime: 200},
			{StartTime: 0, EndTime: 200},
			{StartTime: 50, EndTime: 150},
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := aiDraftOverlapsHuman(tc.s, tc.e, tc.segs); got != tc.want {
				t.Fatalf("aiDraftOverlapsHuman(%v,%v)=%v, want %v", tc.s, tc.e, got, tc.want)
			}
		})
	}
}

func TestPartialHumanTaggingKeepsNonOverlappingAIDraftsAndMatchesAliases(t *testing.T) {
	srv, db := setupDataAuditTestServer(t)

	games := []model.Game{
		{ID: 1, Type: model.GameTypeNonSteam, Name: "游戏A"},
		{ID: 2, Type: model.GameTypeNonSteam, Name: "游戏B", Aliases: "GameBeta,B别名"},
	}
	for i := range games {
		if err := db.Create(&games[i]).Error; err != nil {
			t.Fatalf("create game: %v", err)
		}
	}
	sess := model.StreamSession{ID: 10, StreamDate: "2026-03-10", Title: "测试场次"}
	if err := db.Create(&sess).Error; err != nil {
		t.Fatalf("create session: %v", err)
	}
	vid := model.Video{
		BVID:       "BV1test00001",
		SessionID:  10,
		Title:      "测试录播",
		SourceType: model.SourceOfficial,
		Variant:    model.VariantOfficial,
		Duration:   7200,
	}
	if err := db.Create(&vid).Error; err != nil {
		t.Fatalf("create video: %v", err)
	}
	// 人工只打了前半场（0..3600 游戏A）
	seg := model.Segment{
		UUID:        "human-seg-1",
		SessionID:   10,
		BVID:        "BV1test00001",
		GameID:      1,
		StartTime:   0,
		EndTime:     3600,
		SubmitterID: "tester",
		Upvotes:     1,
		Score:       1,
	}
	if err := db.Create(&seg).Error; err != nil {
		t.Fatalf("create seg: %v", err)
	}
	// AI 分析整场：前半场与人工重叠（应被去重），后半场通过别名匹配游戏B（必须保留展示）
	g1 := uint(1)
	drafts := []model.AIDraftSegment{
		{ID: "d1", StartTime: 100, EndTime: 3500, Kind: "game", MatchedGameID: &g1, GameName: "游戏A", Status: "pending"},
		{ID: "d2", StartTime: 3650, EndTime: 7100, Kind: "game", GameName: "B别名", Status: "pending"},
	}
	raw, _ := json.Marshal(drafts)
	job := model.AIAnalysisJob{SessionID: 10, BVID: "BV1test00001", Status: "done", DraftsJSON: string(raw)}
	if err := db.Create(&job).Error; err != nil {
		t.Fatalf("create job: %v", err)
	}

	r := gin.New()
	r.GET("/api/v1/games", srv.handleListGamesGallery)
	r.GET("/api/v1/games/:id", srv.handleGetGameDetail)

	// 1) 游戏列表应同时包含游戏A（人工）与游戏B（同场非重叠 AI 草稿 + 别名解析）
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/games", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("list games status=%d body=%s", w.Code, w.Body.String())
	}
	var listResp struct {
		Items []struct {
			ID           uint `json:"id"`
			SegmentCount int  `json:"segment_count"`
		} `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	counts := map[uint]int{}
	for _, it := range listResp.Items {
		counts[it.ID] = it.SegmentCount
	}
	if counts[1] != 1 {
		t.Fatalf("game 1 segment_count=%d, want 1 (overlapping AI draft should be deduplicated)", counts[1])
	}
	if counts[2] != 1 {
		t.Fatalf("game 2 segment_count=%d, want 1 (non-overlapping AI draft via alias should be visible)", counts[2])
	}

	// 2) 游戏B 详情页应返回该场次的 AI 草稿切片
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/api/v1/games/2", nil))
	if w2.Code != http.StatusOK {
		t.Fatalf("get game 2 status=%d body=%s", w2.Code, w2.Body.String())
	}
	var detailResp struct {
		Appearances []struct {
			SessionID   uint   `json:"session_id"`
			SegmentUUID string `json:"segment_uuid"`
			IsAIDraft   bool   `json:"is_ai_draft"`
		} `json:"appearances"`
	}
	if err := json.Unmarshal(w2.Body.Bytes(), &detailResp); err != nil {
		t.Fatalf("unmarshal detail: %v", err)
	}
	if len(detailResp.Appearances) != 1 || detailResp.Appearances[0].SessionID != 10 || !detailResp.Appearances[0].IsAIDraft {
		t.Fatalf("unexpected game 2 detail appearances: %+v", detailResp.Appearances)
	}
}

func TestHandleListSessionsSearchesBeyond1000Rows(t *testing.T) {
	srv, db := setupDataAuditTestServer(t)

	sessions := make([]model.StreamSession, 0, 1050)
	for i := 1; i <= 1050; i++ {
		title := fmt.Sprintf("常规场次 %d", i)
		date := fmt.Sprintf("2025-%02d-%02d", ((i-1)/28)%12+1, (i-1)%28+1)
		if i == 1 {
			title = "远古稀有场次-装机模拟器"
			date = "2021-01-01"
		}
		sessions = append(sessions, model.StreamSession{
			StreamDate: date,
			Title:      title,
		})
	}
	if err := db.CreateInBatches(&sessions, 200).Error; err != nil {
		t.Fatalf("batch create sessions: %v", err)
	}
	if err := db.Create(&model.Video{
		SessionID:  sessions[0].ID,
		BVID:       "BV1old000001",
		Title:      "2021-01-01 远古稀有场次-装机模拟器",
		SourceType: model.SourceOfficial,
		Variant:    model.VariantOfficial,
		Duration:   3600,
	}).Error; err != nil {
		t.Fatalf("create video for old session: %v", err)
	}

	r := gin.New()
	r.GET("/api/v1/sessions", srv.handleListSessions)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/sessions?q=2021-01-01", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("list sessions status=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Total int `json:"total"`
		Items []struct {
			StreamDate string `json:"stream_date"`
			Title      string `json:"title"`
		} `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal sessions: %v", err)
	}
	if resp.Total != 1 || len(resp.Items) != 1 || resp.Items[0].StreamDate != "2021-01-01" {
		t.Fatalf("expected old session beyond 1000 rows to be found, got total=%d items=%+v", resp.Total, resp.Items)
	}

	// 验证 /api/v1/sessions 返回 games 胶囊并支持按游戏别名搜索
	game := model.Game{ID: 88, Type: model.GameTypeSteam, Name: "Apex Legends™", Aliases: "派派,APEX", Color: "#ef4444"}
	if err := db.Create(&game).Error; err != nil {
		t.Fatalf("create game: %v", err)
	}
	if err := db.Create(&model.Segment{
		UUID:        "seg-alias-test",
		SessionID:   sessions[0].ID,
		BVID:        "BV1old000001",
		GameID:      88,
		StartTime:   0,
		EndTime:     1800,
		SubmitterID: "tester",
		Score:       1,
	}).Error; err != nil {
		t.Fatalf("create seg: %v", err)
	}
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/api/v1/sessions?q=%E6%B4%BE%E6%B4%BE", nil))
	if w2.Code != http.StatusOK {
		t.Fatalf("alias search status=%d body=%s", w2.Code, w2.Body.String())
	}
	var resp2 struct {
		Total int `json:"total"`
		Items []struct {
			ID    uint `json:"id"`
			Games []struct {
				ID   uint   `json:"id"`
				Name string `json:"name"`
			} `json:"games"`
		} `json:"items"`
	}
	if err := json.Unmarshal(w2.Body.Bytes(), &resp2); err != nil {
		t.Fatalf("unmarshal alias search: %v", err)
	}
	if resp2.Total != 1 || len(resp2.Items) != 1 || len(resp2.Items[0].Games) != 1 || resp2.Items[0].Games[0].ID != 88 {
		t.Fatalf("expected alias search to match session with game chip, got %+v", resp2)
	}
}

func TestPartialManualSegmentsMergeWithUncoveredAIDrafts(t *testing.T) {
	srv, db := setupDataAuditTestServer(t)

	games := []model.Game{
		{ID: 1, Type: model.GameTypeNonSteam, Name: "正确人工游戏A", Color: "#3b82f6"},
		{ID: 2, Type: model.GameTypeNonSteam, Name: "未覆盖AI游戏B", Color: "#10b981"},
		{ID: 3, Type: model.GameTypeNonSteam, Name: "被覆盖幽灵AI游戏C", Color: "#ef4444"},
	}
	for i := range games {
		if err := db.Create(&games[i]).Error; err != nil {
			t.Fatalf("create game: %v", err)
		}
	}
	sess := model.StreamSession{ID: 20, StreamDate: "2026-03-11", Title: "半人工混合场次"}
	if err := db.Create(&sess).Error; err != nil {
		t.Fatalf("create session: %v", err)
	}
	vid := model.Video{
		BVID:       "BV1partial01",
		SessionID:  20,
		Title:      "半人工混合录播",
		SourceType: model.SourceOfficial,
		Variant:    model.VariantOfficial,
		Duration:   7200,
	}
	if err := db.Create(&vid).Error; err != nil {
		t.Fatalf("create video: %v", err)
	}
	// 人工只标注了前半场（0..3600 游戏A），纠正了 AI 原先标的幽灵游戏C
	if err := db.Create(&model.Segment{
		UUID:        "manual-first-half",
		SessionID:   20,
		BVID:        "BV1partial01",
		GameID:      1,
		StartTime:   0,
		EndTime:     3600,
		SubmitterID: "contributor",
		Upvotes:     1,
		Score:       1,
	}).Error; err != nil {
		t.Fatalf("create manual segment: %v", err)
	}
	g2 := uint(2)
	g3 := uint(3)
	drafts := []model.AIDraftSegment{
		{ID: "ghost-c", StartTime: 100, EndTime: 3500, Kind: "game", MatchedGameID: &g3, GameName: "被覆盖幽灵AI游戏C", Status: "pending"},
		{ID: "valid-b", StartTime: 3650, EndTime: 7100, Kind: "game", MatchedGameID: &g2, GameName: "未覆盖AI游戏B", Status: "pending"},
	}
	raw, _ := json.Marshal(drafts)
	if err := db.Create(&model.AIAnalysisJob{
		SessionID:  20,
		BVID:       "BV1partial01",
		Status:     "done",
		DraftsJSON: string(raw),
	}).Error; err != nil {
		t.Fatalf("create ai job: %v", err)
	}

	r := gin.New()
	r.GET("/api/v1/segments", srv.handleGetSegments)
	r.GET("/api/v1/sessions", srv.handleListSessions)

	// 1) 油猴插件拉取 /api/v1/segments?bvid=...：session_segments 必须保留人工A + 未覆盖AI B，不能漏掉后半场，也不能泄露幽灵C
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/segments?bvid=BV1partial01", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("get segments status=%d body=%s", w.Code, w.Body.String())
	}
	var segResp struct {
		SessionSegments []struct {
			GameID    uint `json:"game_id"`
			IsAIDraft bool `json:"is_ai_draft"`
		} `json:"session_segments"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &segResp); err != nil {
		t.Fatalf("unmarshal segments: %v", err)
	}
	if len(segResp.SessionSegments) != 2 {
		t.Fatalf("expected 2 merged session_segments (manual A + uncovered AI B), got %+v", segResp.SessionSegments)
	}
	if segResp.SessionSegments[0].GameID != 1 || segResp.SessionSegments[0].IsAIDraft {
		t.Fatalf("expected first segment to be manual game 1, got %+v", segResp.SessionSegments[0])
	}
	if segResp.SessionSegments[1].GameID != 2 || !segResp.SessionSegments[1].IsAIDraft {
		t.Fatalf("expected second segment to be AI draft game 2, got %+v", segResp.SessionSegments[1])
	}

	// 2) 场次列表 /api/v1/sessions：游戏胶囊应只含 A 与 B，不应泄露已被人工覆盖的幽灵游戏 C
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/api/v1/sessions?q=2026-03-11", nil))
	if w2.Code != http.StatusOK {
		t.Fatalf("list sessions status=%d body=%s", w2.Code, w2.Body.String())
	}
	var sessResp struct {
		Items []struct {
			ID           uint `json:"id"`
			AIDraftCount int  `json:"ai_draft_count"`
			Games        []struct {
				ID uint `json:"id"`
			} `json:"games"`
		} `json:"items"`
	}
	if err := json.Unmarshal(w2.Body.Bytes(), &sessResp); err != nil {
		t.Fatalf("unmarshal sessions: %v", err)
	}
	if len(sessResp.Items) != 1 {
		t.Fatalf("expected 1 session, got %+v", sessResp.Items)
	}
	gotGames := map[uint]bool{}
	for _, g := range sessResp.Items[0].Games {
		gotGames[g.ID] = true
	}
	if !gotGames[1] || !gotGames[2] || gotGames[3] {
		t.Fatalf("expected session games {1,2} without ghost 3, got %+v", sessResp.Items[0].Games)
	}
	if sessResp.Items[0].AIDraftCount != 1 {
		t.Fatalf("expected ai_draft_count=1 (uncovered only), got %d", sessResp.Items[0].AIDraftCount)
	}
}
