package service

import (
	"context"
	"testing"
	"time"

	"biliup-clip/backend/internal/model"
)

func enableLocalTagging(t *testing.T, a *AIAutoTagService) {
	t.Helper()
	cfg := a.LoadAIConfig()
	cfg.AutoTagEnabled = true
	if _, err := a.SaveAIConfig(cfg, false); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetQueuePaused(true); err != nil {
		t.Fatal(err)
	}
}

func TestAutoTagRefreshesGrownDraftOnceAndSharesDailyQueue(t *testing.T) {
	a, b, start, release := schedulerFixture(t)
	enableLocalTagging(t, a)
	now := time.Now()
	past := now.Add(-time.Hour)
	jobs := []model.AIAnalysisJob{
		{SessionID: 4, Status: AIJobStatusDone, CreatedAt: past, StartedAt: &past, DraftsJSON: "[]"},
		{SessionID: 3, Status: AIJobStatusDone, CreatedAt: past},
		{SessionID: 2, Status: AIJobStatusCanceled},
	}
	if err := a.db.Create(&jobs).Error; err != nil {
		t.Fatal(err)
	}
	if err := a.db.Create(&model.Segment{UUID: "manual", SessionID: 1, StartTime: 0, EndTime: 200, Score: 2}).Error; err != nil {
		t.Fatal(err)
	}
	if err := a.db.Model(&model.StreamSession{}).Where("id IN ?", []uint{1, 4}).Update("last_recording_growth_at", now.UTC()).Error; err != nil {
		t.Fatal(err)
	}
	check := func(want int) {
		t.Helper()
		if got := a.RunAutoTagPendingSessions(context.Background()); got != want {
			t.Fatalf("got %d queued, want %d", got, want)
		}
	}
	// 更新中的源、已有人工切片、旧导入和主动取消的场次均不应入队。
	if err := a.db.Model(&model.Video{}).Where("session_id = 4").Update("sync_status", "updating").Error; err != nil {
		t.Fatal(err)
	}
	check(0)
	if n, err := b.EnqueueDailyVision(context.Background(), 8); n != 0 || err != nil {
		t.Fatalf("daily queued %d %v", n, err)
	}
	if err := a.db.Model(&model.Video{}).Where("session_id = 4").Update("sync_status", "settled").Error; err != nil {
		t.Fatal(err)
	}
	check(1)
	if n, err := b.EnqueueDailyVision(context.Background(), 8); n != 0 || err != nil {
		t.Fatalf("duplicate daily job %d %v", n, err)
	}
	if job, err := a.GetWorkbenchAIJob(4); err != nil || job == nil || job.DraftJobID != jobs[0].ID || job.Status != "queued" {
		t.Fatalf("previous drafts lost: %+v %v", job, err)
	}
	if _, err := b.SetQueuePaused(false); err != nil {
		t.Fatal(err)
	}
	waitAnalysis(t, start)
	release <- struct{}{}
	waitIdle(t, b)
	check(0)
	if job, err := a.GetLatestJob(4); err != nil || job == nil || job.ID == jobs[0].ID || job.Status != "done" || len(job.Drafts) == 0 {
		t.Fatalf("no refreshed result: %+v %v", job, err)
	}
	var original model.AIAnalysisJob
	if err := a.db.First(&original, jobs[0].ID).Error; err != nil || original.DraftsJSON != "[]" {
		t.Fatalf("previous job changed: %+v %v", original, err)
	}
}

func TestAutoTagRechecksBeforeStartAndBeforeSaving(t *testing.T) {
	a, b, start, release := schedulerFixture(t)
	enableLocalTagging(t, a)
	for sid := uint(1); sid <= 3; sid++ {
		if err := a.db.Create(&model.AIAnalysisJob{SessionID: sid, Status: AIJobStatusDone}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if n, err := b.EnqueueDailyVision(context.Background(), 8); err != nil || n != 1 {
		t.Fatalf("backfill %d %v", n, err)
	}
	change := func(status string) {
		t.Helper()
		if err := a.db.Model(&model.Video{}).Where("session_id = 4").Update("sync_status", status).Error; err != nil {
			t.Fatal(err)
		}
	}
	change("updating")
	if _, err := a.SetQueuePaused(false); err != nil {
		t.Fatal(err)
	}
	if job, err := a.GetLatestJob(4); err != nil || job != nil {
		t.Fatalf("job started during growth: %+v %v", job, err)
	}
	change("settled")
	if a.RunAutoTagPendingSessions(context.Background()) != 1 {
		t.Fatal("did not resume after settling")
	}
	waitAnalysis(t, start)
	if err := a.db.Model(&model.StreamSession{}).Where("id=4").Update("last_recording_growth_at", time.Now().UTC()).Error; err != nil {
		t.Fatal(err)
	}
	release <- struct{}{}
	waitIdle(t, a)
	if job, err := a.GetLatestJob(4); err != nil || job != nil {
		t.Fatalf("stale result saved: %+v %v", job, err)
	}
	if a.RunAutoTagPendingSessions(context.Background()) != 1 {
		t.Fatal("growth during analysis was lost")
	}
	waitAnalysis(t, start)
	release <- struct{}{}
	waitIdle(t, a)
	if job, err := a.GetLatestJob(4); err != nil || job == nil || job.Status != "done" {
		t.Fatal(job, err)
	}
	if n, err := b.EnqueueDailyVision(context.Background(), 8); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}

func TestPendingAnalysisHonorsCompleteness(t *testing.T) {
	p := DefaultSyncPolicy(15)
	p.MissingGraceHours = 6
	now := time.Date(2026, 12, 28, 21, 0, 0, 0, cstLocation)
	s := model.StreamSession{StreamDate: "2026-12-28", Videos: []model.Video{{SourceType: model.SourceThirdParty, SyncStatus: model.VideoSyncSettled, Duration: 3600}}}
	if ReadyForAnalysis(&s, now, p) || !ReadyForAnalysis(&s, now.Add(3*time.Hour), p) {
		t.Fatal("missing source grace ignored")
	}
	s.CompletenessOverride = "force_updating"
	if ReadyForAnalysis(&s, now.Add(24*time.Hour), p) {
		t.Fatal("forced update ignored")
	}
	s.CompletenessOverride = "complete"
	s.Videos[0].SyncStatus = model.VideoSyncUpdating
	if ReadyForAnalysis(&s, now, p) {
		t.Fatal("override bypassed active recording")
	}
	s.CompletenessOverride = ""
	s.Videos[0].SyncStatus = model.VideoSyncSettled
	s.Videos = append(s.Videos, model.Video{SourceType: model.SourceOfficial, SyncStatus: model.VideoSyncSettled, Duration: 1800})
	if ReadyForAnalysis(&s, now.Add(24*time.Hour), p) {
		t.Fatal("duration mismatch was automatically analyzed")
	}
}
