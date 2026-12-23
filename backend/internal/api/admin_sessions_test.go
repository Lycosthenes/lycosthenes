package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"biliup-clip/backend/internal/model"

	"github.com/gin-gonic/gin"
)

func TestAdminSessionAndVideoManagementEndpoints(t *testing.T) {
	srv, db := setupDataAuditTestServer(t)
	if err := db.AutoMigrate(&model.AuditLog{}); err != nil {
		t.Fatalf("migrate audit_log: %v", err)
	}
	srv.adminToken = "test-admin-secret"

	s1 := model.StreamSession{ID: 101, StreamDate: "2024-05-09", Title: "旧标题"}
	s2 := model.StreamSession{ID: 102, StreamDate: "2024-05-10", Title: "另一场"}
	if err := db.Create(&s1).Error; err != nil {
		t.Fatalf("create s1: %v", err)
	}
	if err := db.Create(&s2).Error; err != nil {
		t.Fatalf("create s2: %v", err)
	}

	vOff := model.Video{
		ID:         1,
		SessionID:  101,
		BVID:       "BV1off000001",
		SourceType: model.SourceOfficial,
		Variant:    model.VariantOfficial,
		Title:      "【直播回放】星露谷 2024年5月10日0点场",
		StreamDate: "2024-05-09",
		Duration:   3600,
	}
	vTP := model.Video{
		ID:         2,
		SessionID:  102,
		BVID:       "BV1tp0000002",
		SourceType: model.SourceThirdParty,
		Variant:    model.VariantClean,
		Title:      "【2024.05.09】哈一把",
		StreamDate: "2024-05-10",
		Duration:   10800,
	}
	if err := db.Create(&vOff).Error; err != nil {
		t.Fatalf("create vOff: %v", err)
	}
	if err := db.Create(&vTP).Error; err != nil {
		t.Fatalf("create vTP: %v", err)
	}
	parts := []model.VideoPart{
		{VideoID: 2, BVID: vTP.BVID, CID: 1001, Page: 1, PartTitle: "240509_220000_哈一把.fin", Duration: 3600},
		{VideoID: 2, BVID: vTP.BVID, CID: 1002, Page: 2, PartTitle: "240509_230000_哈一把.fin", Duration: 3600},
		{VideoID: 2, BVID: vTP.BVID, CID: 1003, Page: 3, PartTitle: "240510_002500_星露谷.fin", Duration: 3600},
	}
	for i := range parts {
		if err := db.Create(&parts[i]).Error; err != nil {
			t.Fatalf("create part: %v", err)
		}
	}

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(ctxKeyAdminEnabled, true)
		c.Next()
	})
	admin := r.Group("/api/v1/admin", srv.adminOnlyMiddleware())
	admin.PATCH("/sessions/:id", srv.handleAdminPatchSession)
	admin.POST("/sessions/:id/bind-video", srv.handleAdminBindVideoToSession)
	admin.POST("/sessions/:id/recompute-offsets", srv.handleAdminRecomputeSessionOffsets)
	admin.PATCH("/videos/:bvid", srv.handleAdminPatchVideo)

	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Admin-Token", "test-admin-secret")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// 1) PATCH /admin/sessions/101 更新标题与日期（并同步视频日期）
	w := doReq(http.MethodPatch, "/api/v1/admin/sessions/101", map[string]any{
		"title":       "新直播标题",
		"stream_date": "2024-05-09",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("patch session status=%d body=%s", w.Code, w.Body.String())
	}
	var updatedS1 model.StreamSession
	db.First(&updatedS1, 101)
	if updatedS1.Title != "新直播标题" {
		t.Fatalf("expected updated title, got %q", updatedS1.Title)
	}

	// 2) POST /admin/sessions/101/bind-video 把已在 s2 的第三方 BV 改绑到 s1 并改 variant=danmaku
	w = doReq(http.MethodPost, "/api/v1/admin/sessions/101/bind-video", map[string]any{
		"input":   "https://www.bilibili.com/video/BV1tp0000002/",
		"variant": "danmaku",
	})
	if w.Code != http.StatusOK {
		t.Fatalf("bind-video status=%d body=%s", w.Code, w.Body.String())
	}
	var reboundTP model.Video
	db.Where("bvid = ?", "BV1tp0000002").First(&reboundTP)
	if reboundTP.SessionID != 101 || reboundTP.StreamDate != "2024-05-09" || reboundTP.Variant != model.VariantDanmaku {
		t.Fatalf("unexpected rebound video: %+v", reboundTP)
	}

	// 3) POST /admin/sessions/101/recompute-offsets 自动推算晚开播官方回放偏移 = 8700s
	w = doReq(http.MethodPost, "/api/v1/admin/sessions/101/recompute-offsets", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("recompute-offsets status=%d body=%s", w.Code, w.Body.String())
	}
	var alignedOff model.Video
	db.Where("bvid = ?", "BV1off000001").First(&alignedOff)
	if alignedOff.OffsetSec != 8700 {
		t.Fatalf("expected official offset=8700, got %v", alignedOff.OffsetSec)
	}

	// 4) PATCH /admin/videos/BV1tp0000002 支持修改 variant + 改绑 session_id（校验目标存在）
	w = doReq(http.MethodPatch, "/api/v1/admin/videos/BV1tp0000002", map[string]any{
		"variant":    "clean",
		"offset_sec": -15,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("patch video status=%d body=%s", w.Code, w.Body.String())
	}
	db.Where("bvid = ?", "BV1tp0000002").First(&reboundTP)
	if reboundTP.Variant != model.VariantClean || reboundTP.OffsetSec != -15 {
		t.Fatalf("unexpected patched video: %+v", reboundTP)
	}

	// 5) 改绑到不存在的场次返回 400
	w = doReq(http.MethodPatch, "/api/v1/admin/videos/BV1tp0000002", map[string]any{
		"session_id": 999999,
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for nonexistent target session, got %d body=%s", w.Code, w.Body.String())
	}
}

func TestEnrichSessionSummaryOrdersOfficialsChronologically(t *testing.T) {
	sess := model.StreamSession{
		ID:         5,
		StreamDate: "2026-12-12",
		Videos: []model.Video{
			{
				ID:         10,
				BVID:       "BV1YDyKzBEoF",
				Title:      "【直播回放】xrb 2026年12月12日17点场",
				SourceType: model.SourceOfficial,
				Duration:   33616,
				OffsetSec:  2946,
			},
			{
				ID:         11,
				BVID:       "BV1h3yPz4EAG",
				Title:      "【直播回放】xrb 2026年12月12日16点场",
				SourceType: model.SourceOfficial,
				Duration:   2946,
				OffsetSec:  0,
			},
			{
				ID:         12,
				BVID:       "BV1TP0000001",
				Title:      "【第三方】261212 全场",
				SourceType: model.SourceThirdParty,
				Variant:    model.VariantClean,
				Duration:   36000,
				OffsetSec:  0,
			},
		},
	}

	enrichSessionSummary(&sess, 0)
	if len(sess.Videos) != 3 {
		t.Fatalf("expected 3 videos, got %d", len(sess.Videos))
	}
	if sess.Videos[0].BVID != "BV1h3yPz4EAG" || sess.Videos[1].BVID != "BV1YDyKzBEoF" || sess.Videos[2].BVID != "BV1TP0000001" {
		t.Fatalf("unexpected video order: [%s, %s, %s]", sess.Videos[0].BVID, sess.Videos[1].BVID, sess.Videos[2].BVID)
	}
}
