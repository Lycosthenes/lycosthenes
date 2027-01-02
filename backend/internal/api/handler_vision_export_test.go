package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"biliup-clip/backend/internal/model"
)

func TestAdminVisionExportEndpoints(t *testing.T) {
	srv, db := setupDataAuditTestServer(t)
	srv.adminToken = "test-admin-token"

	g1 := model.Game{Name: "杂谈 / 读评论", Type: "category"}
	g2 := model.Game{Name: "黑神话：悟空", NameEN: "Black Myth: Wukong", Type: "game", ReleaseDate: "2024-08-20"}
	if err := db.Create(&g1).Error; err != nil {
		t.Fatalf("create g1: %v", err)
	}
	if err := db.Create(&g2).Error; err != nil {
		t.Fatalf("create g2: %v", err)
	}

	s1 := model.StreamSession{StreamDate: "2026-05-01", Title: "Tagged Session"}
	s2 := model.StreamSession{StreamDate: "2026-05-02", Title: "Pending Session"}
	db.Create(&s1)
	db.Create(&s2)

	v1 := model.Video{SessionID: s1.ID, BVID: "BV1TAGGED001", SourceType: model.SourceOfficial, Variant: model.VariantOfficial, Title: "Tagged Video", Duration: 7200}
	v2 := model.Video{SessionID: s2.ID, BVID: "BV1PENDING02", SourceType: model.SourceOfficial, Variant: model.VariantOfficial, Title: "Pending Video", Duration: 3600}
	db.Create(&v1)
	db.Create(&v2)

	db.Create(&model.VideoPart{
		VideoID:       v2.ID,
		BVID:          v2.BVID,
		CID:           10002,
		Page:          1,
		Duration:      3600,
		PartTitle:     "P1",
		VideoshotJSON: `{"img_x_len":10,"img_y_len":10,"img_x_size":160,"img_y_size":90,"image":["https://example.com/s0.jpg"],"index":[0,10,20]}`,
	})

	db.Create(&model.Segment{
		SessionID: s1.ID,
		GameID:    g2.ID,
		StartTime: 100,
		EndTime:   1800,
		Score:     1,
	})

	router := srv.RouterWithMode(true)

	// 1. Unauthorized request must fail
	reqUnauth := httptest.NewRequest(http.MethodGet, "/api/v1/admin/vision/tasks", nil)
	wUnauth := httptest.NewRecorder()
	router.ServeHTTP(wUnauth, reqUnauth)
	if wUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without admin token, got %d", wUnauth.Code)
	}

	// 2. GET /api/v1/admin/vision/tasks?mode=pending should only return s2
	reqTasks := httptest.NewRequest(http.MethodGet, "/api/v1/admin/vision/tasks?mode=pending&limit=10", nil)
	reqTasks.Header.Set("X-Admin-Token", srv.adminToken)
	wTasks := httptest.NewRecorder()
	router.ServeHTTP(wTasks, reqTasks)
	if wTasks.Code != http.StatusOK {
		t.Fatalf("expected 200 for tasks, got %d: %s", wTasks.Code, wTasks.Body.String())
	}
	var tasksResp struct {
		Total int `json:"total"`
		Tasks []struct {
			SessionID uint   `json:"session_id"`
			BVID      string `json:"bvid"`
			Parts     []struct {
				CID       int64 `json:"cid"`
				Videoshot *struct {
					Images []string `json:"image"`
				} `json:"videoshot"`
			} `json:"parts"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(wTasks.Body.Bytes(), &tasksResp); err != nil {
		t.Fatalf("decode tasks: %v", err)
	}
	if tasksResp.Total != 1 || len(tasksResp.Tasks) != 1 || tasksResp.Tasks[0].SessionID != s2.ID {
		t.Fatalf("expected only pending session s2 (id=%d), got %+v", s2.ID, tasksResp)
	}
	if len(tasksResp.Tasks[0].Parts) != 1 || tasksResp.Tasks[0].Parts[0].Videoshot == nil || len(tasksResp.Tasks[0].Parts[0].Videoshot.Images) != 1 {
		t.Fatalf("expected parsed videoshot metadata in part, got %+v", tasksResp.Tasks[0].Parts)
	}

	// 3. GET /api/v1/admin/vision/labels should return games catalog and s1 interval
	reqLabels := httptest.NewRequest(http.MethodGet, "/api/v1/admin/vision/labels", nil)
	reqLabels.Header.Set("X-Admin-Token", srv.adminToken)
	wLabels := httptest.NewRecorder()
	router.ServeHTTP(wLabels, reqLabels)
	if wLabels.Code != http.StatusOK {
		t.Fatalf("expected 200 for labels, got %d: %s", wLabels.Code, wLabels.Body.String())
	}
	var labelsResp struct {
		Games     map[string]visionGameExport       `json:"games"`
		Intervals map[string][]visionIntervalExport `json:"intervals"`
	}
	if err := json.Unmarshal(wLabels.Body.Bytes(), &labelsResp); err != nil {
		t.Fatalf("decode labels: %v", err)
	}
	if len(labelsResp.Games) < 2 {
		t.Fatalf("expected >=2 games, got %d", len(labelsResp.Games))
	}
	if len(labelsResp.Intervals) != 1 {
		t.Fatalf("expected 1 labeled session interval, got %+v", labelsResp.Intervals)
	}
}

func TestAdminVisionTasksSequentialThirdPartyChain(t *testing.T) {
	srv, db := setupDataAuditTestServer(t)
	srv.adminToken = "test-admin-token"

	s := model.StreamSession{StreamDate: "2018-01-12", Title: "【1.12 Stick Fight】"}
	db.Create(&s)

	v1 := model.Video{SessionID: s.ID, BVID: "BV1SPLIT0001", OwnerMID: 7026006, SourceType: model.SourceThirdParty, Variant: model.VariantClean, Title: "【1.12 Stick Fight】", Duration: 3600, OffsetSec: 0}
	v2 := model.Video{SessionID: s.ID, BVID: "BV1SPLIT0002", OwnerMID: 7026006, SourceType: model.SourceThirdParty, Variant: model.VariantClean, Title: "【1.12 MC】", Duration: 5400, OffsetSec: 3600}
	db.Create(&v1)
	db.Create(&v2)

	db.Create(&model.VideoPart{VideoID: v1.ID, BVID: v1.BVID, CID: 20001, Page: 1, Duration: 3600, PartTitle: "P1"})
	db.Create(&model.VideoPart{VideoID: v2.ID, BVID: v2.BVID, CID: 20002, Page: 1, Duration: 2400, PartTitle: "MC-1"})
	db.Create(&model.VideoPart{VideoID: v2.ID, BVID: v2.BVID, CID: 20003, Page: 2, Duration: 3000, PartTitle: "MC-2"})

	router := srv.RouterWithMode(true)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/vision/tasks?mode=month&month=2018-01&include_tagged=true", nil)
	req.Header.Set("X-Admin-Token", srv.adminToken)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp struct {
		Tasks []struct {
			SessionID uint             `json:"session_id"`
			Duration  int              `json:"duration"`
			OffsetSec float64          `json:"offset_sec"`
			Parts     []visionTaskPart `json:"parts"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.Tasks) != 1 {
		t.Fatalf("expected 1 task, got %d", len(resp.Tasks))
	}
	task := resp.Tasks[0]
	if task.Duration != 9000 || task.OffsetSec != 0 || len(task.Parts) != 3 {
		t.Fatalf("expected flattened 3-part chain dur=9000 offset=0, got dur=%d offset=%.1f parts=%+v", task.Duration, task.OffsetSec, task.Parts)
	}
	if task.Parts[0].BVID != "BV1SPLIT0001" || task.Parts[0].StartOffset != 0 {
		t.Fatalf("unexpected part 0: %+v", task.Parts[0])
	}
	if task.Parts[1].BVID != "BV1SPLIT0002" || task.Parts[1].StartOffset != 3600 {
		t.Fatalf("unexpected part 1: %+v", task.Parts[1])
	}
	if task.Parts[2].BVID != "BV1SPLIT0002" || task.Parts[2].StartOffset != 6000 {
		t.Fatalf("unexpected part 2: %+v", task.Parts[2])
	}
}

func TestVisionPendingSkipsActiveSourcesBeforeLimit(t *testing.T) {
	srv, db := setupDataAuditTestServer(t)
	srv.adminToken = "local-test"
	for _, s := range []model.StreamSession{
		{StreamDate: "2020-01-03", Videos: []model.Video{{BVID: "BVactive", SourceType: model.SourceOfficial, SyncStatus: "updating"}}},
		{StreamDate: "2020-01-02", CompletenessOverride: "force_updating", Videos: []model.Video{{BVID: "BVforced", SourceType: model.SourceOfficial}}},
		{StreamDate: "2020-01-01", Videos: []model.Video{{BVID: "BVready", SourceType: model.SourceOfficial}}},
	} {
		if err := db.Create(&s).Error; err != nil {
			t.Fatal(err)
		}
	}
	router := srv.RouterWithMode(true)
	for query, want := range map[string]string{"mode=pending&limit=1": "BVready", "mode=pending&limit=1&include_tagged=true": "BVready", "sessions=1": "BVactive"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/vision/tasks?"+query, nil)
		req.Header.Set("X-Admin-Token", srv.adminToken)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		var got struct {
			Tasks []visionTaskItem `json:"tasks"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 || len(got.Tasks) != 1 || got.Tasks[0].BVID != want {
			t.Fatalf("%s: %s %v", query, w.Body.String(), err)
		}
	}
}
