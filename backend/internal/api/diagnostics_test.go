package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/database"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"
)

func TestAdminDiagnostics(t *testing.T) {
	cfg := &config.Config{SQLitePath: t.TempDir() + "/diagnostics.db", AdminToken: "local-test", PureDataMode: true}
	db, err := database.Init(cfg)
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	s := newTestServer(cfg, db, service.NewConsensusService(db), nil)
	r := s.RouterWithMode(true)
	request := func(path string, admin bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/api/v1/"+path, nil)
		if admin {
			req.Header.Set("X-Admin-Token", cfg.AdminToken)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	const overview = "admin/tasks/overview"
	if w := request(overview, false); w.Code < 400 || strings.Contains(w.Body.String(), "diagnostics") {
		t.Fatal("diagnostics exposed")
	}
	finished := time.Now().Add(-time.Hour).Truncate(time.Second)
	started := finished.Add(-10 * time.Second)
	old := finished.Add(-24 * time.Hour)
	for _, row := range []any{
		&model.AIAnalysisJob{SessionID: 1, CreatedAt: started.Add(-time.Second), StartedAt: &started, FinishedAt: &finished, ErrorKind: "interrupted", Status: "failed"},
		&model.AIAnalysisJob{SessionID: 2, Status: "canceled", FinishedAt: &finished},
		&model.AIAnalysisJob{SessionID: 3, Status: "failed", FinishedAt: &old},
		&model.SyncTaskRun{StartedAt: started, FinishedAt: &finished, DurationMs: 2000, Status: "done"},
		&model.SyncTaskRun{StartedAt: started, FinishedAt: &finished, Summary: "同步中断", Status: "failed"},
		&model.SyncTaskRun{StartedAt: started, Status: "running"},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if w := request("sessions", false); w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
	}
	w := request(overview, true)
	var data struct {
		Diagnostics struct {
			Queries database.QuerySnapshot
			Cache   CacheStats
			Hit     latencyStats        `json:"sessions_hit"`
			Miss    latencyStats        `json:"sessions_miss"`
			Tasks   service.RecentTasks `json:"tasks_24h"`
		}
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
		t.Fatal(w.Code, w.Body)
	}
	d := data.Diagnostics
	if !d.Queries.Enabled || d.Cache.SessionBuilds != 1 || d.Cache.HitRate == nil || *d.Cache.HitRate != 0.5 || d.Hit.Samples != 1 || d.Miss.Samples != 1 {
		t.Fatal(w.Body)
	}
	ai, sync := d.Tasks.AI, d.Tasks.Sync
	if ai.Failed != 1 || ai.Interrupted != 1 || ai.Canceled != 1 || ai.MeanQueueMS == nil || *ai.MeanQueueMS != 1000 || ai.MeanRunMS == nil || *ai.MeanRunMS != 10000 {
		t.Fatal(w.Body)
	}
	if sync.FailureRate == nil || *sync.FailureRate != 0.5 || sync.Interrupted != 1 || sync.MeanRunMS == nil || *sync.MeanRunMS != 6000 {
		t.Fatal(w.Body)
	}
	// 复用最近的统计。过期后的失败不能缓存为空结果。
	if err := db.Migrator().DropTable(&model.SyncTaskRun{}); err != nil {
		t.Fatal(err)
	}
	if w := request(overview, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	s.recentTasks.Invalidate()
	if w := request(overview, true); w.Code != 500 || strings.Contains(w.Body.String(), "sync_task_runs") {
		t.Fatal(w.Code, w.Body)
	}
}

func TestSessionLatencyWindow(t *testing.T) {
	var r requestTimes
	if r.stats().P95MS != nil {
		t.Fatal("no data should not report zero latency")
	}
	for i := 1; i <= 257; i++ {
		r.record(time.Duration(i) * time.Millisecond)
	}
	st := r.stats()
	if st.Samples != 256 || st.P95MS == nil || *st.P95MS != 245 {
		t.Fatal(st)
	}
}
