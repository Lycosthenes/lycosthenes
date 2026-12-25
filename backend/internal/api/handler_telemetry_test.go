package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupTelemetryTestServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.AppSetting{}, &model.UIPreferenceStat{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	cfg := &config.Config{AdminToken: "test-admin-token"}
	return NewServer(cfg, db, nil, nil, nil, nil, nil, nil)
}

func TestUIPreferenceTelemetryDedupAndIsolation(t *testing.T) {
	srv := setupTelemetryTestServer(t)
	pubRouter := srv.RouterWithMode(false)
	adminRouter := srv.RouterWithMode(true)

	postPref := func(body map[string]any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/telemetry/ui-preference", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		pubRouter.ServeHTTP(w, req)
		return w
	}

	// 1. 白名单校验：非法 choice / feature / 短 client_id 拒绝
	if w := postPref(map[string]any{"client_id": "cli_valid_001", "feature": "game_timeline_view", "choice": "invalid", "device": "desktop"}); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid choice, got %d", w.Code)
	}
	if w := postPref(map[string]any{"client_id": "short", "feature": "game_timeline_view", "choice": "rail", "device": "desktop"}); w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for short client_id, got %d", w.Code)
	}

	// 2. 桌面访客 A：50/50 初始分流 rail，随后多次来回切换最终停在 heatmap -> 仍只算 1 UV，且 initial=rail, current=heatmap
	if w := postPref(map[string]any{"client_id": "cli_desktop_a", "feature": "game_timeline_view", "initial_choice": "rail", "choice": "rail", "device": "desktop", "is_manual_switch": false}); w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if w := postPref(map[string]any{"client_id": "cli_desktop_a", "feature": "game_timeline_view", "initial_choice": "rail", "choice": "heatmap", "device": "desktop", "is_manual_switch": true}); w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if w := postPref(map[string]any{"client_id": "cli_desktop_a", "feature": "game_timeline_view", "initial_choice": "rail", "choice": "rail", "device": "desktop", "is_manual_switch": true}); w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if w := postPref(map[string]any{"client_id": "cli_desktop_a", "feature": "game_timeline_view", "initial_choice": "rail", "choice": "heatmap", "device": "desktop", "is_manual_switch": true}); w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	// 3. 手机访客 B：初始 heatmap，切回 rail 并留存
	if w := postPref(map[string]any{"client_id": "cli_mobile_b1", "feature": "game_timeline_view", "initial_choice": "heatmap", "choice": "rail", "device": "mobile", "is_manual_switch": true}); w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	// 4. 公网端口严禁暴露 admin 统计接口
	reqPub := httptest.NewRequest(http.MethodGet, "/api/v1/admin/telemetry/ui-preference", nil)
	wPub := httptest.NewRecorder()
	pubRouter.ServeHTTP(wPub, reqPub)
	if wPub.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on public router for admin telemetry, got %d", wPub.Code)
	}

	// 5. 管理端口校验去重 UV、分端数据与净流向
	reqAdm := httptest.NewRequest(http.MethodGet, "/api/v1/admin/telemetry/ui-preference", nil)
	reqAdm.Header.Set("X-Admin-Token", "test-admin-token")
	wAdm := httptest.NewRecorder()
	adminRouter.ServeHTTP(wAdm, reqAdm)
	if wAdm.Code != http.StatusOK {
		t.Fatalf("expected 200 on admin router, got %d: %s", wAdm.Code, wAdm.Body.String())
	}

	var resp struct {
		Overall uiPreferenceBucket `json:"overall"`
		Desktop uiPreferenceBucket `json:"desktop"`
		Mobile  uiPreferenceBucket `json:"mobile"`
	}
	if err := json.Unmarshal(wAdm.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp.Overall.TotalUV != 2 || resp.Overall.RailUV != 1 || resp.Overall.HeatmapUV != 1 {
		t.Fatalf("unexpected overall stats: %+v", resp.Overall)
	}
	if resp.Desktop.TotalUV != 1 || resp.Desktop.HeatmapUV != 1 || resp.Desktop.RailToHeatmap != 1 {
		t.Fatalf("unexpected desktop stats: %+v", resp.Desktop)
	}
	if resp.Mobile.TotalUV != 1 || resp.Mobile.RailUV != 1 || resp.Mobile.HeatmapToRail != 1 {
		t.Fatalf("unexpected mobile stats: %+v", resp.Mobile)
	}
}
