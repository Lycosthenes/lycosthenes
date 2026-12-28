package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/bilibili"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func schedulerFixture(t *testing.T) (*AIAutoTagService, *AIAutoTagService, <-chan struct{}, chan<- struct{}) {
	t.Helper()
	dsn := t.TempDir() + "/queue.db?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
	start, release := make(chan struct{}, 20), make(chan struct{}, 20)
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		start <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_ = json.NewEncoder(w).Encode(ExternalAnalyzeResponse{
			Model: "local", Segments: []ExternalAnalyzeSegment{{GameID: 1, EndTime: 100}},
		})
	}))
	t.Cleanup(mock.Close)

	open := func() *AIAutoTagService {
		db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
		if err != nil {
			t.Fatal(err)
		}
		conn, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		if err := db.AutoMigrate(&model.AppSetting{}, &model.StreamSession{}, &model.Video{}, &model.VideoPart{}, &model.AIAnalysisJob{}, &model.SyncTaskRun{}, &model.Game{}, &model.Segment{}); err != nil {
			t.Fatal(err)
		}
		a := NewAIAutoTagService(&config.Config{AIProvider: AIProviderExternal, AIBaseURL: mock.URL}, db, nil, nil, nil)
		a.SetLoadShotFunc(func(context.Context, *model.VideoPart) (*bilibili.VideoshotData, error) { return nil, nil })
		return a
	}
	a, b := open(), open()
	t.Cleanup(func() {
		first, second := a.StopDispatch(), b.StopDispatch()
		a.CancelWorkers()
		b.CancelWorkers()
		close(release)
		<-first
		<-second
	})
	if err := a.db.Create(&model.Game{Name: "Local Game"}).Error; err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 4; i++ {
		sess := model.StreamSession{StreamDate: fmt.Sprintf("2026-12-%02d", i), Title: "recording", Videos: []model.Video{
			{BVID: fmt.Sprintf("BV%dA", i), Duration: 200, SourceType: model.SourceOfficial},
			{BVID: fmt.Sprintf("BV%dB", i), Duration: 180, SourceType: model.SourceThirdParty},
		}}
		if err := a.db.Create(&sess).Error; err != nil {
			t.Fatal(err)
		}
	}
	return a, b, start, release
}

func waitAnalysis(t *testing.T, start <-chan struct{}) {
	t.Helper()
	select {
	case <-start:
	case <-time.After(3 * time.Second):
		t.Fatal("engine did not start")
	}
}

func TestUnifiedQueuePausedAndSerial(t *testing.T) {
	a, b, start, release := schedulerFixture(t)
	a.SetQueuePaused(true)
	batch, err := a.EnqueueBatch(BatchEnqueueRequest{SessionIDs: []uint{1}})
	if err != nil || batch.Enqueued != 1 {
		t.Fatal(batch, err)
	}
	duplicate, err := a.StartAnalysis(1, "")
	if err != nil || duplicate.ID != batch.JobIDs[0] || duplicate.Status != "queued" {
		t.Fatalf("duplicate %+v %v", duplicate, err)
	}
	manual, err := b.StartAnalysisWithOptions(2, "BV2B", AnalysisOptions{IgnoreBudget: true})
	if err != nil || manual.BVID != "BV2B" || manual.Status != "queued" || !manual.IgnoreBudget || manual.Trigger != "manual" {
		t.Fatalf("manual %+v %v", manual, err)
	}
	auto, err := a.StartAnalysisWithOptions(3, "", AnalysisOptions{IsAuto: true})
	if err != nil || auto.Status != "queued" || auto.Trigger != "auto" {
		t.Fatalf("auto %+v %v", auto, err)
	}
	if st := b.GetQueueState(); !st.Paused || st.QueuedCount != 3 || st.RunningCount != 0 {
		t.Fatalf("paused: %+v", st)
	}
	select {
	case <-start:
		t.Fatal("paused engine started")
	default:
	}
	if _, err := a.CancelJob(auto.ID); err != nil {
		t.Fatal(err)
	}
	a.SetQueuePaused(false)
	waitAnalysis(t, start)
	b.dispatchQueue()
	if st := b.GetQueueState(); st.RunningCount != 1 || st.QueuedCount != 1 {
		t.Fatalf("limit bypassed: %+v", st)
	}
	release <- struct{}{}
	waitAnalysis(t, start)
	if job, err := a.GetLatestJob(2); err != nil || job.Status != "running" || job.BVID != "BV2B" {
		t.Fatal(job, err)
	}
	release <- struct{}{}
	waitIdle(t, a)
}

func waitIdle(t *testing.T, a *AIAutoTagService) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if st := a.GetQueueState(); st.RunningCount == 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("worker not idle")
}

func TestEnqueueOneActiveJobAcrossConnections(t *testing.T) {
	a, b, _, _ := schedulerFixture(t)
	a.SetQueuePaused(true)
	b.SetQueuePaused(true)
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			svc := []*AIAutoTagService{a, b}[i%2]
			if i%3 == 0 {
				if _, err := svc.EnqueueBatch(BatchEnqueueRequest{SessionIDs: []uint{1}}); err != nil {
					t.Error(err)
				}
				return
			}
			if _, err := svc.StartAnalysisWithOptions(1, "", AnalysisOptions{IsAuto: i%3 == 1}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	var jobs []model.AIAnalysisJob
	if err := a.db.Find(&jobs).Error; err != nil || len(jobs) != 1 || jobs[0].Status != "queued" {
		t.Fatalf("got %d jobs: %v", len(jobs), err)
	}
}

func waitStopped(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not stop")
	}
}

func TestSchedulerRestartAndDrain(t *testing.T) {
	a, b, start, release := schedulerFixture(t)
	job, err := a.StartAnalysis(1, "")
	if err != nil {
		t.Fatal(err)
	}
	waitAnalysis(t, start)
	next, err := b.StartAnalysis(2, "BV2B")
	if err != nil || next.Status != "queued" {
		t.Fatal(next, err)
	}
	drained := a.StopDispatch()
	select {
	case <-drained:
		t.Fatal("returned before engine completed")
	default:
	}
	if _, err := a.StartAnalysis(3, ""); !errors.Is(err, ErrServiceStopping) {
		t.Fatalf("submit during shutdown: %v", err)
	}
	release <- struct{}{}
	waitStopped(t, drained)
	if first, err := b.GetLatestJob(1); err != nil || first.ID != job.ID || first.Status != "done" {
		t.Fatal(first, err)
	}
	if st := b.GetQueueState(); st.Paused || st.QueuedCount != 1 || st.RunningCount != 0 {
		t.Fatalf("shutdown lost queue: %+v", st)
	}
	ctx, stop := context.WithCancel(context.Background())
	done := b.StartScheduler(ctx)
	defer func() { stop(); waitStopped(t, done) }()
	waitAnalysis(t, start)
	if running, err := b.GetLatestJob(2); err != nil || running.ID != next.ID || running.WorkerID != b.workerID || running.LeaseUntil == nil {
		t.Fatal(running, err)
	}
	stop()
	workers := b.StopDispatch()
	b.CancelWorkers()
	waitStopped(t, workers)
	if last, err := b.GetLatestJob(2); err != nil || last.Status != "failed" || last.ErrorKind != "interrupted" || last.FinishedAt == nil {
		t.Fatal(last, err)
	}
	if cfg := b.LoadAIConfig(); cfg.ConsecutiveFailures != 0 || cfg.CircuitBroken {
		t.Fatal("shutdown damaged circuit breaker")
	}
}

func TestCancelRunningAndRetryPreservesVideo(t *testing.T) {
	a, _, start, release := schedulerFixture(t)
	job, err := a.StartAnalysis(2, "BV2B")
	if err != nil {
		t.Fatal(err)
	}
	waitAnalysis(t, start)
	a.SetQueuePaused(true)
	if canceled, err := a.CancelJob(job.ID); err != nil || canceled.Status != "canceled" {
		t.Fatal(canceled, err)
	}
	retry, err := a.RetryJob(job.ID, true)
	if err != nil || retry.Status != "queued" || retry.RetryOfJobID != job.ID || retry.BVID != "BV2B" || retry.Attempt != 2 || !retry.IgnoreBudget {
		t.Fatal(retry, err)
	}
	waitIdle(t, a)
	var old model.AIAnalysisJob
	if err := a.db.First(&old, job.ID).Error; err != nil || old.Status != "canceled" || old.ErrorKind != "canceled" {
		t.Fatal(old, err)
	}
	a.SetQueuePaused(false)
	waitAnalysis(t, start)
	release <- struct{}{}
	waitIdle(t, a)
	if done, err := a.GetLatestJob(2); err != nil || done.Status != "done" || done.ID != retry.ID || done.BVID != "BV2B" {
		t.Fatal(done, err)
	}
}

func TestAutoTagQueuesOnlyEligibleAndKeepsInterruptedForReview(t *testing.T) {
	a, b, _, _ := schedulerFixture(t)
	cfg := a.LoadAIConfig()
	cfg.AutoTagEnabled = true
	if _, err := a.SaveAIConfig(cfg, false); err != nil {
		t.Fatal(err)
	}
	a.SetQueuePaused(true)
	expired := time.Now().UTC().Add(-time.Minute)
	rows := []model.AIAnalysisJob{
		{SessionID: 4, Status: "running", WorkerID: "old", LeaseUntil: &expired, BVID: "BV4B"},
		{SessionID: 4, Status: "canceled", ErrorKind: "duplicate"},
		{SessionID: 3, Status: "queued"},
		{SessionID: 2, Status: "done"},
	}
	if err := a.db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if err := RecoverExpiredTasks(b.db, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := b.RunAutoTagPendingSessions(context.Background()); got != 1 {
		t.Fatalf("auto selected %d", got)
	}
	if got, err := b.GetLatestJob(1); err != nil || got == nil || got.Trigger != "auto" || got.Status != "queued" {
		t.Fatalf("auto %+v, %v", got, err)
	}
	if got := b.RunAutoTagPendingSessions(context.Background()); got != 0 {
		t.Fatalf("unexpected repeat %d", got)
	}
	if j, err := b.GetLatestJob(4); err != nil || j.ErrorKind != "interrupted" {
		t.Fatal(j, err)
	}
	retry, err := b.RetryFailedJobs(10, true)
	if err != nil || retry.Enqueued != 1 {
		t.Fatal(retry, err)
	}
	if j, err := b.GetLatestJob(4); err != nil || j.Status != "queued" || j.RetryOfJobID != rows[0].ID || j.BVID != "BV4B" || !j.IgnoreBudget {
		t.Fatal(j, err)
	}
}

func TestQueueRechecksBudgetAtStart(t *testing.T) {
	a, b, start, _ := schedulerFixture(t)
	a.SetQueuePaused(true)
	if _, err := a.StartAnalysis(1, ""); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	previous := now.AddDate(0, -2, 0)
	if err := a.db.Create(&model.AIAnalysisJob{SessionID: 2, Status: "done", CreatedAt: previous, StartedAt: &now, InputTokens: 42}).Error; err != nil {
		t.Fatal(err)
	}
	cfg := a.LoadAIConfig()
	cfg.DailyMaxJobs = 1
	if _, err := a.SaveAIConfig(cfg, false); err != nil {
		t.Fatal(err)
	}
	if q := a.GetQuotaSnapshot(); q.Today.Jobs != 1 || q.Month.TotalTokens != 42 {
		t.Fatalf("queued last month, executed today: %+v", q)
	}
	b.SetQueuePaused(false)
	if st := a.GetQueueState(); !st.Paused || st.QueuedCount != 1 || st.RunningCount != 0 {
		t.Fatalf("budget bypassed: %+v", st)
	}
	if _, err := b.StartAnalysis(3, ""); !errors.Is(err, ErrAIQuotaBlocked) {
		t.Fatal(err)
	}
	if active, err := a.StartAnalysis(1, ""); err != nil || active.Status != "queued" {
		t.Fatal(active, err)
	}
	select {
	case <-start:
		t.Fatal("budget bypassed")
	default:
	}
}

func TestRemoteCancellationKeepsSlotUntilWorkerExits(t *testing.T) {
	a, b, start, release := schedulerFixture(t)
	job, err := a.StartAnalysis(1, "")
	if err != nil {
		t.Fatal(err)
	}
	waitAnalysis(t, start)
	if _, err := b.CancelJob(job.ID); err != nil {
		t.Fatal(err)
	}
	retry, err := b.RetryJob(job.ID, false)
	if err != nil || retry.Status != AIJobStatusQueued {
		t.Fatalf("retry started before remote worker stopped: %+v, %v", retry, err)
	}
	if state := b.GetQueueState(); state.RunningCount != 1 || state.QueuedCount != 1 {
		t.Fatalf("slot released early: %+v", state)
	}
	release <- struct{}{}
	waitAnalysis(t, start)
	if j, err := a.GetLatestJob(1); err != nil || j.ID != retry.ID || j.Status != AIJobStatusRunning {
		t.Fatal(j, err)
	}
	release <- struct{}{}
	waitIdle(t, a)
	var old model.AIAnalysisJob
	if err := a.db.First(&old, job.ID).Error; err != nil || old.Status != AIJobStatusCanceled || old.LeaseUntil != nil {
		t.Fatalf("canceled worker retained lease: %+v, %v", old, err)
	}
}

func TestStopDispatchDoesNotWaitForLock(t *testing.T) {
	a, _, _, _ := schedulerFixture(t)
	a.mu.Lock()
	result := make(chan (<-chan struct{}), 1)
	go func() { result <- a.StopDispatch() }()
	select {
	case done := <-result:
		select {
		case <-done:
			a.mu.Unlock()
			t.Fatal("drained while dispatch could still register a worker")
		default:
		}
		a.mu.Unlock()
		waitStopped(t, done)
	case <-time.After(time.Second):
		a.mu.Unlock()
		t.Fatal("shutdown timer blocked behind queue lock")
	}
}

func TestAutoQuotaCountsOnlyAutomaticExecutions(t *testing.T) {
	a, _, _, _ := schedulerFixture(t)
	cfg := a.LoadAIConfig()
	cfg.AutoTagMaxPerDay = 1
	if _, err := a.SaveAIConfig(cfg, false); err != nil {
		t.Fatal(err)
	}
	for i, trigger := range []string{"manual", "auto"} {
		if err := a.db.Create(&model.AIAnalysisJob{SessionID: uint(i + 1), Status: "done", Trigger: trigger}).Error; err != nil {
			t.Fatal(err)
		}
		if err := a.CheckQuotaBeforeRun(true, false); (i == 0 && err != nil) || (i == 1 && !errors.Is(err, ErrAIQuotaBlocked)) {
			t.Fatalf("after %s: %v", trigger, err)
		}
		if err := a.CheckQuotaBeforeRun(false, false); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSchedulerPausesOnCircuitBreaker(t *testing.T) {
	a, b, start, release := schedulerFixture(t)
	if _, err := a.SetQueuePaused(true); err != nil {
		t.Fatal(err)
	}
	j, err := b.StartAnalysis(1, "")
	if err != nil {
		t.Fatal(err)
	}
	a.recordJobFailure(AIErrorQuotaExhausted, "local fixture")
	st, err := b.SetQueuePaused(false)
	if err != nil || !st.Paused || st.QueuedCount != 1 || st.RunningCount != 0 {
		t.Fatalf("breaker bypassed: %+v %v", st, err)
	}
	if _, err := a.ResetCircuitBreaker(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.SetQueuePaused(false); err != nil {
		t.Fatal(err)
	}
	waitAnalysis(t, start)
	release <- struct{}{}
	waitIdle(t, b)
	if last, err := a.GetLatestJob(1); err != nil || last.ID != j.ID || last.Status != "done" {
		t.Fatal(last, err)
	}
}
