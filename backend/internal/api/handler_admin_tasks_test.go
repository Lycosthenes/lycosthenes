package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/bilibili"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestAdminTaskQueueLifecycle(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&model.AppSetting{},
		&model.StreamSession{},
		&model.Video{},
		&model.VideoPart{},
		&model.Game{},
		&model.Segment{},
		&model.AIAnalysisJob{},
		&model.SystemAlert{},
		&model.SyncTaskRun{},
		&model.AuditLog{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	sess := model.StreamSession{StreamDate: "2026-12-20", Title: "261220 直播测试"}
	db.Create(&sess)
	vid := model.Video{SessionID: sess.ID, BVID: "BV1tasktest01", SourceType: model.SourceOfficial, Duration: 7200, StreamDate: "2026-12-20", SyncStatus: model.VideoSyncSettled}
	db.Create(&vid)

	cfg := &config.Config{AdminToken: "secret-admin-token"}
	aiSvc := service.NewAIAutoTagService(cfg, db, nil, nil, nil)
	aiSvc.SetLoadShotFunc(func(_ context.Context, _ *model.VideoPart) (*bilibili.VideoshotData, error) {
		return nil, nil
	})
	_, err = aiSvc.SaveAIConfig(service.AIConfig{
		Provider: service.AIProviderOpenAI,
		BaseURL:  "https://example.invalid/v1",
		APIKey:   "sk-test-1234",
		Model:    "gpt-4o-mini",
	}, false)
	if err != nil {
		t.Fatalf("save ai config: %v", err)
	}
	// 先暂停队列消费以便稳定测试排队/取消/重试流程
	aiSvc.SetQueuePaused(true)

	srv := &Server{
		cfg:        cfg,
		db:         db,
		aiSvc:      aiSvc,
		alertSvc:   service.NewAlertService(db),
		adminToken: cfg.AdminToken,
	}

	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(ctxKeyAdminEnabled, true)
		c.Next()
	})
	admin := r.Group("/api/v1/admin", srv.adminOnlyMiddleware())
	admin.GET("/tasks/overview", srv.handleAdminTasksOverview)
	admin.GET("/tasks/ai", srv.handleAdminListTaskAIJobs)
	admin.POST("/tasks/ai/enqueue", srv.handleAdminEnqueueAITasks)
	admin.POST("/tasks/ai/pause", srv.handleAdminSetAIQueuePause)
	admin.POST("/tasks/ai/:id/cancel", srv.handleAdminCancelAITask)
	admin.POST("/tasks/ai/:id/retry", srv.handleAdminRetryAITask)
	admin.POST("/tasks/ai/clear-queued", srv.handleAdminClearQueuedAITasks)

	doReq := func(method, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Admin-Token", cfg.AdminToken)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// 1. 批量入队（按 recent_untagged 自动发现未打标场次）
	w := doReq(http.MethodPost, "/api/v1/admin/tasks/ai/enqueue", map[string]any{
		"recent_untagged":     5,
		"only_settled":        true,
		"skip_with_ai_drafts": true,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("enqueue status=%d body=%s", w.Code, w.Body.String())
	}
	var enqResp struct {
		OK     bool                       `json:"ok"`
		Result service.BatchEnqueueResult `json:"result"`
		Queue  service.AIQueueState       `json:"queue"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &enqResp); err != nil {
		t.Fatalf("decode enqueue: %v", err)
	}
	if enqResp.Result.Enqueued != 1 || len(enqResp.Result.JobIDs) != 1 || !enqResp.Queue.Paused || enqResp.Queue.QueuedCount != 1 {
		t.Fatalf("unexpected enqueue result: %+v queue=%+v", enqResp.Result, enqResp.Queue)
	}
	jobID := enqResp.Result.JobIDs[0]

	// 2. 重复入队同一场次应自动跳过
	wDup := doReq(http.MethodPost, "/api/v1/admin/tasks/ai/enqueue", map[string]any{
		"session_ids": []uint{sess.ID},
	})
	var dupResp struct {
		Result service.BatchEnqueueResult `json:"result"`
	}
	_ = json.Unmarshal(wDup.Body.Bytes(), &dupResp)
	if dupResp.Result.Enqueued != 0 || dupResp.Result.Skipped != 1 {
		t.Fatalf("expected duplicate enqueue skipped, got %+v", dupResp.Result)
	}

	// 3. 取消排队任务
	wCancel := doReq(http.MethodPost, "/api/v1/admin/tasks/ai/"+strconvUint(jobID)+"/cancel", nil)
	if wCancel.Code != http.StatusOK {
		t.Fatalf("cancel status=%d body=%s", wCancel.Code, wCancel.Body.String())
	}

	// 4. 重试已取消任务 -> 生成新 queued 任务
	wRetry := doReq(http.MethodPost, "/api/v1/admin/tasks/ai/"+strconvUint(jobID)+"/retry", map[string]any{})
	if wRetry.Code != http.StatusOK {
		t.Fatalf("retry status=%d body=%s", wRetry.Code, wRetry.Body.String())
	}

	// 5. 默认按场次收敛模式（group=session）：主卡片为最新 queued 任务，原 canceled 任务折叠进 history
	wList := doReq(http.MethodGet, "/api/v1/admin/tasks/ai?status=all", nil)
	if wList.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", wList.Code, wList.Body.String())
	}
	var listResp struct {
		Items []taskAIJobRow       `json:"items"`
		Queue service.AIQueueState `json:"queue"`
	}
	if err := json.Unmarshal(wList.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listResp.Items) != 1 ||
		listResp.Items[0].Status != service.AIJobStatusQueued ||
		listResp.Items[0].Attempt != 2 ||
		listResp.Items[0].RetryOfJobID != jobID ||
		len(listResp.Items[0].History) != 1 ||
		listResp.Items[0].History[0].ID != jobID {
		t.Fatalf("expected 1 grouped item with attempt=2, retry_of=%d and 1 history entry, got %+v", jobID, listResp.Items)
	}

	// 5b. 平铺流水模式（group=flat）：返回 2 条完整执行记录，旧任务标记 superseded_by 指向新任务
	wFlat := doReq(http.MethodGet, "/api/v1/admin/tasks/ai?status=all&group=flat", nil)
	if wFlat.Code != http.StatusOK {
		t.Fatalf("flat list status=%d body=%s", wFlat.Code, wFlat.Body.String())
	}
	var flatResp struct {
		Items []taskAIJobRow `json:"items"`
	}
	if err := json.Unmarshal(wFlat.Body.Bytes(), &flatResp); err != nil {
		t.Fatalf("decode flat list: %v", err)
	}
	if len(flatResp.Items) != 2 ||
		flatResp.Items[0].Status != service.AIJobStatusQueued ||
		flatResp.Items[1].SupersededBy != flatResp.Items[0].ID ||
		flatResp.Items[1].SupersededStatus != service.AIJobStatusQueued {
		t.Fatalf("expected flat mode with queued first and old canceled superseded_by new job, got %+v", flatResp.Items)
	}

	// 6. 清空排队任务
	wClear := doReq(http.MethodPost, "/api/v1/admin/tasks/ai/clear-queued", nil)
	if wClear.Code != http.StatusOK {
		t.Fatalf("clear status=%d body=%s", wClear.Code, wClear.Body.String())
	}
	var clearResp struct {
		Canceled int64                `json:"canceled"`
		Queue    service.AIQueueState `json:"queue"`
	}
	_ = json.Unmarshal(wClear.Body.Bytes(), &clearResp)
	if clearResp.Canceled != 1 || clearResp.Queue.QueuedCount != 0 {
		t.Fatalf("expected 1 queued canceled, got %+v", clearResp)
	}
}

func TestAdminTaskListRetainsMigrationDuplicatesOnlyAsHistory(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := db.AutoMigrate(&model.StreamSession{}, &model.AIAnalysisJob{}); err != nil {
		t.Fatal(err)
	}
	jobs := []model.AIAnalysisJob{
		{SessionID: 1, Status: "failed"},
		{SessionID: 1, Status: "canceled", ErrorKind: "duplicate"},
		{SessionID: 1, Status: "queued", Trigger: "retry"},
		{SessionID: 1, Status: "canceled", ErrorKind: "duplicate"},
	}
	if err := db.Create(&jobs).Error; err != nil {
		t.Fatal(err)
	}
	srv := &Server{db: db}
	router := gin.New()
	router.GET("/tasks", srv.handleAdminListTaskAIJobs)
	list := func(query string) []taskAIJobRow {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/tasks?"+query, nil))
		var result struct{ Items []taskAIJobRow }
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != http.StatusOK {
			t.Fatalf("list %s: %d %v", query, w.Code, err)
		}
		return result.Items
	}
	active := list("status=active")
	if len(active) != 1 || active[0].ID != jobs[2].ID || active[0].RetryOfJobID != jobs[0].ID ||
		len(active[0].History) != 3 || active[0].History[0].ID != jobs[3].ID {
		t.Fatalf("active attempt hidden by migration: %+v", active)
	}
	flat := list("group=flat")
	if len(flat) != len(jobs) {
		t.Fatalf("missing history: %+v", flat)
	}
	for _, row := range flat {
		if row.ID == jobs[2].ID {
			if row.SupersededBy != 0 || row.RetryOfJobID != jobs[0].ID {
				t.Errorf("incorrect retry lineage: %+v", row)
			}
		} else if row.SupersededBy != jobs[2].ID || row.SupersededStatus != "queued" {
			t.Errorf("incorrect current attempt: %+v", row)
		}
	}
	if err := db.Model(&jobs[2]).Updates(map[string]any{"status": "canceled", "error_kind": "canceled"}).Error; err != nil {
		t.Fatal(err)
	}
	if canceled := list("status=canceled"); len(canceled) != 1 || canceled[0].ID != jobs[2].ID {
		t.Fatalf("manual cancellation hidden by migration: %+v", canceled)
	}
}

func strconvUint(v uint) string {
	return string(bytes.TrimSpace([]byte(jsonUint(v))))
}

func jsonUint(v uint) []byte {
	b, _ := json.Marshal(v)
	return b
}
