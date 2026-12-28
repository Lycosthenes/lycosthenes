package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestSegmentTrustBoundaryIgnoresClientVideoMeta(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&model.AppSetting{},
		&model.Contributor{},
		&model.Game{},
		&model.StreamSession{},
		&model.Video{},
		&model.VideoPart{},
		&model.Segment{},
		&model.SegmentVote{},
		&model.AIAnalysisJob{},
		&model.UnconfirmedRequest{},
		&model.AuditLog{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	cfg := &config.Config{
		PureDataMode: true,
		TargetUPMID:  13046,
		BackupUPMID:  1957464,
		AdminToken:   "test-admin-token",
		IPHashSalt:   "test-salt",
	}
	consensus := service.NewConsensusService(db)
	syncSvc := service.NewStreamSyncService(cfg, db, nil, consensus)
	srv := newTestServer(cfg, db, consensus, syncSvc)
	router := srv.RouterWithMode(false)

	game := model.Game{Type: model.GameTypeSteam, Name: "Path of Exile 2", Color: "#ef4444"}
	if err := db.Create(&game).Error; err != nil {
		t.Fatalf("create game: %v", err)
	}
	realSess := model.StreamSession{StreamDate: "2026-12-20", Title: "2026-12-20 官方场"}
	if err := db.Create(&realSess).Error; err != nil {
		t.Fatalf("create session: %v", err)
	}
	fakeSess := model.StreamSession{StreamDate: "2026-12-19", Title: "伪造目标场"}
	if err := db.Create(&fakeSess).Error; err != nil {
		t.Fatalf("create fake session: %v", err)
	}
	vid := model.Video{
		SessionID:  realSess.ID,
		BVID:       "BV14NURzMEgY",
		Title:      "官方回放",
		Duration:   26000,
		StreamDate: "2026-12-20",
		OwnerMID:   13046,
		SourceType: model.SourceOfficial,
		Variant:    model.VariantOfficial,
		SyncStatus: model.VideoSyncSettled,
	}
	if err := db.Create(&vid).Error; err != nil {
		t.Fatalf("create video: %v", err)
	}

	// 1. 客户端携带未知 BV + 伪造 video_meta 试图强行建场次 -> 必须拒绝 (404) 且不得入库伪造视频
	forgedBody, _ := json.Marshal(map[string]any{
		"bvid":       "BV1FakeClient01",
		"start_time": 100,
		"end_time":   600,
		"game_id":    game.ID,
		"video_meta": map[string]any{
			"bvid":        "BV1FakeClient01",
			"title":       "恶意客户端伪造场次",
			"stream_date": "2026-12-25",
			"duration":    3600,
			"owner_mid":   999999,
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/segments", bytes.NewReader(forgedBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Private-User-ID", "user-trust-boundary-1")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 rejecting unknown BV with forged video_meta, got %d body=%s", w.Code, w.Body.String())
	}
	var cnt int64
	db.Model(&model.Video{}).Where("bvid = ?", "BV1FakeClient01").Count(&cnt)
	if cnt != 0 {
		t.Fatalf("expected forged video not to be inserted, found %d", cnt)
	}

	// 2. 客户端传已知 bvid，但故意伪造错误的 session_id -> 服务端必须强制以 bvid 归属的 realSess.ID 为准
	mismatchBody, _ := json.Marshal(map[string]any{
		"session_id": fakeSess.ID,
		"bvid":       "BV14NURzMEgY",
		"start_time": 120,
		"end_time":   720,
		"game_id":    game.ID,
	})
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/segments", bytes.NewReader(mismatchBody))
	req2.Header.Set("Content-Type", "application/json")
	req2.Header.Set("X-Private-User-ID", "user-trust-boundary-2")
	w2 := httptest.NewRecorder()
	router.ServeHTTP(w2, req2)
	if w2.Code != http.StatusCreated {
		t.Fatalf("expected 201 for valid bvid, got %d body=%s", w2.Code, w2.Body.String())
	}
	var created model.Segment
	if err := json.Unmarshal(w2.Body.Bytes(), &created); err != nil {
		t.Fatalf("unmarshal created segment: %v", err)
	}
	if created.SessionID != realSess.ID {
		t.Fatalf("expected authoritative session_id=%d, got %d", realSess.ID, created.SessionID)
	}

	// 3. 公网端口必须屏蔽 /api/v1/admin/sync/policy 与 /api/v1/videos/sync-up -> 404
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/admin/sync/policy"},
		{http.MethodPost, "/api/v1/admin/sync/trigger"},
		{http.MethodPost, "/api/v1/videos/sync-up"},
		{http.MethodPost, "/api/v1/videos/import"},
	} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		rw := httptest.NewRecorder()
		router.ServeHTTP(rw, r)
		if rw.Code != http.StatusNotFound {
			t.Fatalf("expected public %s %s -> 404, got %d", tc.method, tc.path, rw.Code)
		}
	}
}
