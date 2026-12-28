package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"biliup-clip/backend/internal/model"
	"gorm.io/gorm"
)

func TestTaskLeasesRenewAndRecoverOnlyExpired(t *testing.T) {
	a, b, _, _ := schedulerFixture(t)
	s := NewStreamSyncService(a.cfg, a.db, nil, nil)
	other := NewStreamSyncService(b.cfg, b.db, nil, nil)
	run, err := s.startSyncTaskRun(context.Background(), "latest", "periodic")
	if err != nil {
		t.Fatal(err)
	}
	now := run.StartedAt
	until := now.Add(taskLease)
	if run.HeartbeatAt == nil || !run.HeartbeatAt.Equal(now) || run.LeaseUntil == nil || !run.LeaseUntil.Equal(until) || run.WorkerID != s.workerID {
		t.Fatalf("invalid initial lease: %+v", run)
	}
	jobs := []model.AIAnalysisJob{
		{SessionID: 1, Status: "running", WorkerID: a.workerID, HeartbeatAt: &now, LeaseUntil: &until},
		{SessionID: 2, Status: "running", WorkerID: b.workerID, HeartbeatAt: &now, LeaseUntil: &until},
		{SessionID: 3, Status: "queued"},
		{SessionID: 4, Status: "done", LeaseUntil: &until},
	}
	if err := a.db.Create(&jobs).Error; err != nil {
		t.Fatal(err)
	}
	if b.updateRunningJob(jobs[0].ID, map[string]any{"status": "done"}) {
		t.Fatal("another worker finished AI job")
	}
	other.finishSyncTaskRun(run, "done", "wrong worker", 0, 0, 0, "")
	later := now.Add(heartbeatInterval)
	for _, test := range []struct {
		table any
		id    uint
		owner string
		at    time.Time
		want  bool
	}{
		{&model.AIAnalysisJob{}, jobs[0].ID, b.workerID, later, false},
		{&model.AIAnalysisJob{}, jobs[0].ID, a.workerID, later, true},
		{&model.AIAnalysisJob{}, jobs[1].ID, b.workerID, until, false},
		{&model.SyncTaskRun{}, run.ID, other.workerID, later, false},
		{&model.SyncTaskRun{}, run.ID, s.workerID, later, true},
	} {
		if ok, err := renewTask(a.db, test.table, test.id, test.owner, test.at); err != nil || ok != test.want {
			t.Errorf("renew %T #%d got %v %v, want %v", test.table, test.id, ok, err, test.want)
		}
	}
	if err := RecoverExpiredTasks(b.db, until); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"running", "failed", "queued", "done"} {
		j, err := b.GetLatestJob(jobs[i].SessionID)
		if err != nil || j == nil || j.Status != want {
			t.Fatalf("job %d: %+v %v", i, j, err)
		}
		if i == 0 && (!j.UpdatedAt.Equal(jobs[i].UpdatedAt) || !j.HeartbeatAt.Equal(later)) {
			t.Fatal("heartbeat modified business timestamp or did not renew")
		}
		if i == 1 && (j.ErrorKind != "interrupted" || j.FinishedAt == nil) {
			t.Fatal("missing interruption")
		}
	}
	if runs, err := other.ListSyncTaskRuns(1); err != nil || len(runs) != 1 || runs[0].Status != "running" || !runs[0].HeartbeatAt.Equal(later) {
		t.Fatalf("live sync lost: %+v", runs)
	}
	if err := RecoverExpiredTasks(b.db, later.Add(taskLease)); err != nil {
		t.Fatal(err)
	}
	s.finishSyncTaskRun(run, "done", "late result", 0, 0, 0, "")
	if runs, err := s.ListSyncTaskRuns(1); err != nil || len(runs) != 1 || runs[0].Status != "failed" || runs[0].FinishedAt == nil {
		t.Fatalf("late result overwrote recovery: %+v", runs)
	}
	if a.updateRunningJob(jobs[0].ID, map[string]any{"status": "done"}) {
		t.Fatal("expired AI job overwritten")
	}
}

func TestLegacyTasksHaveGracePeriod(t *testing.T) {
	a, _, _, _ := schedulerFixture(t)
	now := time.Now().UTC()
	old := now.Add(-legacyTaskGrace - time.Minute).In(time.FixedZone("east", 8*3600))
	recent := now.In(time.FixedZone("west", -5*3600))
	for i, when := range []time.Time{old, recent} {
		if err := a.db.Create(&model.AIAnalysisJob{SessionID: uint(i + 1), Status: "running", UpdatedAt: when}).Error; err != nil {
			t.Fatal(err)
		}
		if err := a.db.Create(&model.SyncTaskRun{Kind: "latest", Status: "running", StartedAt: when}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := RecoverExpiredTasks(a.db, now); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"failed", "running"} {
		j, err := a.GetLatestJob(uint(i + 1))
		if err != nil || j == nil || j.Status != want {
			t.Fatalf("legacy AI: %+v %v", j, err)
		}
		var run model.SyncTaskRun
		if err := a.db.First(&run, i+1).Error; err != nil || run.Status != want {
			t.Fatalf("legacy sync: %+v %v", run, err)
		}
	}
}

func TestSyncStopsAcceptingAndRecordsCancellation(t *testing.T) {
	a, _, _, _ := schedulerFixture(t)
	s := NewStreamSyncService(a.cfg, a.db, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Cancel after the durable task has been created, before a video request starts.
	if err := a.db.Callback().Query().Before("gorm:query").Register("test:cancel_sync", func(tx *gorm.DB) {
		if tx.Statement.Table == "videos" {
			cancel()
		}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RefreshUpdatingVideos(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if runs, err := s.ListSyncTaskRuns(1); err != nil || len(runs) != 1 || runs[0].Status != "failed" || runs[0].FinishedAt == nil {
		t.Fatalf("sync cancellation: %+v", runs)
	}
	done := s.StartBackgroundLoop(context.Background())
	s.StopBackgroundLoop()
	s.StopBackgroundLoop()
	waitStopped(t, done)
	if _, err := s.SyncStreams(context.Background(), SyncRequest{}, "manual"); !errors.Is(err, ErrServiceStopping) {
		t.Fatal(err)
	}
	if runs, err := s.ListSyncTaskRuns(5); err != nil || len(runs) != 1 {
		t.Fatal("sync accepted after stop")
	}
}

func TestForcedShutdownOnlyInterruptsOwnRunningTasks(t *testing.T) {
	a, b, _, _ := schedulerFixture(t)
	s := NewStreamSyncService(a.cfg, a.db, nil, nil)
	other := NewStreamSyncService(b.cfg, b.db, nil, nil)
	for _, svc := range []*StreamSyncService{s, other} {
		if _, err := svc.startSyncTaskRun(context.Background(), "latest", "manual"); err != nil {
			t.Fatal(err)
		}
	}
	jobs := []model.AIAnalysisJob{
		{SessionID: 1, Status: "running", WorkerID: a.workerID},
		{SessionID: 2, Status: "running", WorkerID: b.workerID},
		{SessionID: 3, Status: "done", WorkerID: a.workerID},
		{SessionID: 4, Status: "queued"},
	}
	if err := a.db.Create(&jobs).Error; err != nil {
		t.Fatal(err)
	}
	if err := InterruptUnfinishedTasks(context.Background(), a, s); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"failed", "running", "done", "queued"} {
		job, err := b.GetLatestJob(uint(i + 1))
		if err != nil || job.Status != want || (i == 0 && job.ErrorKind != "interrupted") {
			t.Fatalf("AI %d: %+v %v", i, job, err)
		}
	}
	if runs, err := other.ListSyncTaskRuns(2); err != nil || len(runs) != 2 || runs[0].Status != "running" || runs[1].Status != "failed" {
		t.Fatalf("wrong shutdown scope: %+v", runs)
	}
}
