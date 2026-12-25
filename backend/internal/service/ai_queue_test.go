package service

import (
	"context"
	"testing"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/bilibili"
)

func TestAIQueueRetryLineageAndUnresolvedFailed(t *testing.T) {
	db := openTestDBForAI(t)
	if err := db.AutoMigrate(&model.StreamSession{}, &model.Video{}, &model.VideoPart{}); err != nil {
		t.Fatalf("migrate session tables: %v", err)
	}

	s1 := model.StreamSession{StreamDate: "2026-12-20", Title: "Session 1"}
	s2 := model.StreamSession{StreamDate: "2026-12-21", Title: "Session 2"}
	if err := db.Create(&s1).Error; err != nil {
		t.Fatalf("create s1: %v", err)
	}
	if err := db.Create(&s2).Error; err != nil {
		t.Fatalf("create s2: %v", err)
	}
	db.Create(&model.Video{SessionID: s1.ID, BVID: "BV1TEST00001", Title: "V1"})
	db.Create(&model.Video{SessionID: s2.ID, BVID: "BV1TEST00002", Title: "V2"})

	svc := NewAIAutoTagService(&config.Config{
		AIProvider: AIProviderOpenAI,
		AIAPIKey:   "sk-test-dummy",
		AIModel:    "gpt-test",
	}, db, nil, nil, nil)
	svc.SetLoadShotFunc(func(ctx context.Context, part *model.VideoPart) (*bilibili.VideoshotData, error) {
		return &bilibili.VideoshotData{}, nil
	})
	// 暂停队列，防止后台 goroutine 真正发起网络请求
	svc.SetQueuePaused(true)

	// 场次 1：第 1 次失败（模拟历史旧数据 attempt=0）
	j1Fail := model.AIAnalysisJob{
		SessionID: s1.ID,
		BVID:      "BV1TEST00001",
		Status:    AIJobStatusFailed,
		ErrorMsg:  "timeout",
		Trigger:   "batch",
		Attempt:   0,
	}
	db.Create(&j1Fail)

	// 场次 2：先失败后成功，不应再计入 unresolved_failed 也不应被批量重试
	j2Fail := model.AIAnalysisJob{
		SessionID: s2.ID,
		BVID:      "BV1TEST00002",
		Status:    AIJobStatusFailed,
		ErrorMsg:  "old error",
		Trigger:   "batch",
		Attempt:   1,
	}
	db.Create(&j2Fail)
	j2Done := model.AIAnalysisJob{
		SessionID:    s2.ID,
		BVID:         "BV1TEST00002",
		Status:       AIJobStatusDone,
		Trigger:      "retry",
		RetryOfJobID: j2Fail.ID,
		Attempt:      2,
	}
	db.Create(&j2Done)

	st := svc.GetQueueState()
	if st.UnresolvedFailed != 1 {
		t.Fatalf("expected unresolved_failed=1, got %d", st.UnresolvedFailed)
	}

	// 单条重试场次 1
	retried, err := svc.RetryJob(j1Fail.ID, false)
	if err != nil {
		t.Fatalf("RetryJob failed: %v", err)
	}
	if retried.RetryOfJobID != j1Fail.ID {
		t.Fatalf("expected RetryOfJobID=%d, got %d", j1Fail.ID, retried.RetryOfJobID)
	}
	if retried.Attempt != 2 {
		t.Fatalf("expected Attempt=2, got %d", retried.Attempt)
	}
	if retried.Trigger != "retry" {
		t.Fatalf("expected trigger=retry, got %q", retried.Trigger)
	}

	// 重新排队后，场次 1 最新状态已变为 queued，待处理失败应立即清零
	st = svc.GetQueueState()
	if st.UnresolvedFailed != 0 {
		t.Fatalf("expected unresolved_failed=0 after retry queued, got %d", st.UnresolvedFailed)
	}

	// 模拟第 2 次也失败，然后测试 RetryFailedJobs 只重跑场次 1 且 attempt=3
	db.Model(&model.AIAnalysisJob{}).Where("id = ?", retried.ID).Update("status", AIJobStatusFailed)
	batchRes, err := svc.RetryFailedJobs(20, false)
	if err != nil {
		t.Fatalf("RetryFailedJobs failed: %v", err)
	}
	if batchRes.Enqueued != 1 || len(batchRes.JobIDs) != 1 {
		t.Fatalf("expected exactly 1 session retried, got %+v", batchRes)
	}
	var third model.AIAnalysisJob
	db.First(&third, batchRes.JobIDs[0])
	if third.SessionID != s1.ID || third.RetryOfJobID != retried.ID || third.Attempt != 3 {
		t.Fatalf("unexpected 3rd attempt job: %+v", third)
	}
}

func TestAIQueueSkipsCanceledAndDuplicateJobsBeforePausing(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	db := openTestDBForAI(t)
	svc := NewAIAutoTagService(&config.Config{}, db, nil, nil, nil)
	svc.SetLoadShotFunc(func(context.Context, *model.VideoPart) (*bilibili.VideoshotData, error) {
		t.Error("disabled engine must not load sprites")
		return nil, nil
	})
	queued := []model.AIAnalysisJob{
		{SessionID: 1, Status: AIJobStatusQueued},
		{SessionID: 2, Status: AIJobStatusQueued},
		{SessionID: 3, Status: AIJobStatusQueued},
	}
	if err := db.Create(&queued).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CancelJob(queued[0].ID); err != nil {
		t.Fatal(err)
	}
	svc.maxConcurrency = 2
	svc.runningSess[queued[1].SessionID] = 100
	svc.dispatchQueue()
	if state := svc.GetQueueState(); !state.Paused || state.QueuedCount != 1 || state.RunningCount != 1 {
		t.Fatalf("unexpected queue state: %+v", state)
	}
	for i, want := range []string{AIJobStatusCanceled, AIJobStatusCanceled, AIJobStatusQueued} {
		job, err := svc.GetLatestJob(queued[i].SessionID)
		if err != nil || job == nil || job.Status != want {
			t.Fatalf("job %d: got %+v, %v, want %s", i, job, err, want)
		}
	}
}
