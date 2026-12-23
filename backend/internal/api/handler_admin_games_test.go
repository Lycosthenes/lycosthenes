package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"
)

func makeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 40, G: 120, B: 220, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestAdminGamesManagementSuite(t *testing.T) {
	srv, _ := setupDataAuditTestServer(t)
	srv.cfg.SQLitePath = filepath.Join(t.TempDir(), "test.db")
	if err := srv.db.AutoMigrate(&model.GameIDRedirect{}); err != nil {
		t.Fatalf("migrate redirect: %v", err)
	}
	srv.adminToken = "test-admin-secret"
	router := srv.RouterWithMode(true)

	doAdmin := func(method, path string, body any) *httptest.ResponseRecorder {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, rdr)
		req.Header.Set("X-Admin-Token", "test-admin-secret")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	// 1. 建立父游戏 MC + 两个重复子整合包 + 一个真孤儿
	mc := model.Game{Type: model.GameTypeNonSteam, Name: "Minecraft", Platforms: "PC", Genres: "沙盒"}
	srv.db.Create(&mc)
	pid := mc.ID
	modA := model.Game{Type: model.GameTypeNonSteam, Name: "Minecraft：亚特兰蒂斯", ParentID: &pid, SubKind: model.SubKindModpack, Platforms: "PC", Genres: "动作角色扮演,主机/多平台游戏"}
	modB := model.Game{Type: model.GameTypeNonSteam, Name: "亚特兰蒂斯", ParentID: &pid, SubKind: model.SubKindModpack}
	orphan := model.Game{Type: model.GameTypeNonSteam, Name: "测试孤儿游戏"}
	srv.db.Create(&modA)
	srv.db.Create(&modB)
	srv.db.Create(&orphan)

	// 在 modA 上挂一条人工 segment，在 modA 上也挂一条 AI 草稿
	sess := model.StreamSession{StreamDate: "2026-12-20", Title: "test"}
	srv.db.Create(&sess)
	srv.db.Create(&model.Segment{
		UUID:        "seg-merge-1",
		SessionID:   sess.ID,
		StartTime:   10,
		EndTime:     120,
		GameID:      modA.ID,
		SubmitterID: "tester",
		Score:       5,
	})
	modAID := modA.ID
	draftsRaw, _ := json.Marshal([]model.AIDraftSegment{
		{
			ID:            "d1",
			StartTime:     200,
			EndTime:       500,
			Kind:          "game",
			GameName:      modA.Name,
			MatchedGameID: &modAID,
			Status:        service.AIDraftStatusPending,
		},
	})
	srv.db.Create(&model.AIAnalysisJob{
		SessionID:  sess.ID,
		Status:     service.AIJobStatusDone,
		DraftsJSON: string(draftsRaw),
	})

	// 2. 上传本地封面（横版 460x215 PNG base64）+ 验证 HEAD /covers/:filename 与 404 防护
	pngBytes := makeTestPNG(t, 460, 215)
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	wUp := doAdmin("POST", fmt.Sprintf("/api/v1/admin/games/%d/cover", modA.ID), map[string]string{
		"data_url": dataURL,
		"filename": "cover.png",
	})
	if wUp.Code != http.StatusOK {
		t.Fatalf("upload cover failed: %d %s", wUp.Code, wUp.Body.String())
	}
	var upResp struct {
		HeaderImage string    `json:"header_image"`
		CoverMeta   CoverMeta `json:"cover_meta"`
	}
	_ = json.Unmarshal(wUp.Body.Bytes(), &upResp)
	if !strings.HasPrefix(upResp.HeaderImage, fmt.Sprintf("/covers/game_%d.png?v=", modA.ID)) {
		t.Fatalf("unexpected header_image: %s", upResp.HeaderImage)
	}
	if upResp.CoverMeta.Width != 460 || upResp.CoverMeta.Height != 215 || upResp.CoverMeta.Orientation != "landscape" {
		t.Fatalf("unexpected cover meta: %+v", upResp.CoverMeta)
	}

	headReq := httptest.NewRequest(http.MethodHead, fmt.Sprintf("/covers/game_%d.png", modA.ID), nil)
	headW := httptest.NewRecorder()
	router.ServeHTTP(headW, headReq)
	if headW.Code != http.StatusOK || !strings.HasPrefix(headW.Header().Get("Content-Type"), "image/") {
		t.Fatalf("HEAD cover expected 200 image/*, got %d %s", headW.Code, headW.Header().Get("Content-Type"))
	}

	missReq := httptest.NewRequest(http.MethodGet, "/covers/nonexistent_9999.jpg", nil)
	missW := httptest.NewRecorder()
	router.ServeHTTP(missW, missReq)
	if missW.Code != http.StatusNotFound {
		t.Fatalf("missing cover expected 404, got %d", missW.Code)
	}

	// 3. 重复检测应抓出 "Minecraft：亚特兰蒂斯" vs "亚特兰蒂斯"
	wDup := doAdmin("GET", "/api/v1/admin/games/duplicates", nil)
	if wDup.Code != http.StatusOK {
		t.Fatalf("duplicates failed: %d %s", wDup.Code, wDup.Body.String())
	}
	if !strings.Contains(wDup.Body.String(), "剥离父游戏前缀后主名一致") {
		t.Fatalf("expected parent-prefix duplicate detection, got: %s", wDup.Body.String())
	}

	// 4. 禁止删除有引用的游戏，放行删除真孤儿
	wDelRef := doAdmin("DELETE", fmt.Sprintf("/api/v1/admin/games/%d", modA.ID), nil)
	if wDelRef.Code != http.StatusConflict {
		t.Fatalf("expected 409 deleting referenced game, got %d", wDelRef.Code)
	}
	wDelOrphan := doAdmin("DELETE", fmt.Sprintf("/api/v1/admin/games/%d", orphan.ID), nil)
	if wDelOrphan.Code != http.StatusOK {
		t.Fatalf("expected 200 deleting orphan game, got %d %s", wDelOrphan.Code, wDelOrphan.Body.String())
	}

	// 5. 全链路安全合并 modA -> modB（应迁移 segment、改写 ai_analysis_jobs、继承封面、归一化 genres、写入 GameIDRedirect）
	wMerge := doAdmin("POST", "/api/v1/admin/games/merge", map[string]any{
		"source_game_id": modA.ID,
		"target_game_id": modB.ID,
	})
	if wMerge.Code != http.StatusOK {
		t.Fatalf("merge failed: %d %s", wMerge.Code, wMerge.Body.String())
	}
	var mergeResp struct {
		MovedSegments   int64      `json:"moved_segments"`
		UpdatedAIJobs   int        `json:"updated_ai_jobs"`
		UpdatedAIDrafts int        `json:"updated_ai_drafts"`
		TargetGame      model.Game `json:"target_game"`
	}
	_ = json.Unmarshal(wMerge.Body.Bytes(), &mergeResp)
	if mergeResp.MovedSegments != 1 || mergeResp.UpdatedAIJobs != 1 || mergeResp.UpdatedAIDrafts != 1 {
		t.Fatalf("unexpected merge counts: %+v", mergeResp)
	}
	if !strings.HasPrefix(mergeResp.TargetGame.HeaderImage, fmt.Sprintf("/covers/game_%d.png?v=", modB.ID)) {
		t.Fatalf("expected inherited local cover on target, got: %s", mergeResp.TargetGame.HeaderImage)
	}
	if strings.Contains(mergeResp.TargetGame.Genres, "主机/多平台游戏") || !strings.Contains(mergeResp.TargetGame.Genres, "动作,角色扮演") {
		t.Fatalf("expected normalized genres on target, got: %s", mergeResp.TargetGame.Genres)
	}

	// 验证 ai_analysis_jobs 已更新为 modB.ID
	var jobAfter model.AIAnalysisJob
	srv.db.First(&jobAfter)
	var draftsAfter []model.AIDraftSegment
	_ = json.Unmarshal([]byte(jobAfter.DraftsJSON), &draftsAfter)
	if len(draftsAfter) != 1 || draftsAfter[0].MatchedGameID == nil || *draftsAfter[0].MatchedGameID != modB.ID || draftsAfter[0].GameName != modB.Name {
		t.Fatalf("ai_analysis_jobs draft not rewritten: %+v", draftsAfter)
	}

	// 验证 vision/labels 导出了 redirects
	wLabels := doAdmin("GET", "/api/v1/admin/vision/labels", nil)
	if wLabels.Code != http.StatusOK {
		t.Fatalf("vision labels failed: %d", wLabels.Code)
	}
	var labelsResp struct {
		Redirects map[string]uint `json:"redirects"`
	}
	_ = json.Unmarshal(wLabels.Body.Bytes(), &labelsResp)
	if labelsResp.Redirects[fmt.Sprintf("%d", modA.ID)] != modB.ID {
		t.Fatalf("expected redirect %d -> %d, got: %+v", modA.ID, modB.ID, labelsResp.Redirects)
	}
}
