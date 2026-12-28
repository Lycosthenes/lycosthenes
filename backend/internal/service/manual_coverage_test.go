package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"biliup-clip/backend/internal/model"
	"gorm.io/gorm"
)

const coverageDrafts = `[
	{"id":"target","status":"pending","game_name":"未知游戏","start_time":0,"end_time":200},
	{"id":"untouched","status":"pending","game_name":"未知游戏","start_time":250,"end_time":500}
]`

func TestManualCoverageBackfillRollbackAndRetry(t *testing.T) {
	db := newRevertClaimDB(t)
	if err := db.AutoMigrate(&model.Segment{}, &model.Game{}, &model.UnconfirmedRequest{}); err != nil {
		t.Fatal(err)
	}
	svc := NewCollaborationService(db)
	game := model.Game{ID: 7, Name: "游戏", NameEN: "Game", HeaderImage: "cover.png"}
	first := model.AIAnalysisJob{SessionID: 1, Status: AIJobStatusDone, DraftsJSON: coverageDrafts}
	last := model.AIAnalysisJob{SessionID: 129, Status: AIJobStatusDone, DraftsJSON: "bad json"}
	req := model.UnconfirmedRequest{SessionID: 1, DraftID: "u-1", StartTime: 0, EndTime: 200}
	for _, row := range []any{&game, &req,
		&model.AIAnalysisJob{SessionID: 1, Status: AIJobStatusDone, DraftsJSON: "old invalid json"},
		&first, &model.AIAnalysisJob{SessionID: 1, Status: "failed"}, &last,
		&model.Segment{UUID: "part-b", SessionID: 1, StartTime: 35, EndTime: 100, GameID: game.ID},
		&model.Segment{UUID: "shadow", SessionID: 1, StartTime: 250, EndTime: 500, GameID: game.ID, ShadowHidden: true},
		&model.Segment{UUID: "rejected", SessionID: 1, StartTime: 250, EndTime: 500, GameID: game.ID, Score: HideScoreThreshold},
	} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	// 第二批失败时第一批的社区求助及 AI 草稿都应回滚。
	segments := make([]model.Segment, 129)
	for i := range segments {
		segments[i] = model.Segment{UUID: fmt.Sprintf("part-a-%d", i), SessionID: uint(i + 1), EndTime: 40, GameID: game.ID}
	}
	if err := db.CreateInBatches(&segments, 25).Error; err != nil {
		t.Fatal(err)
	}
	assertUnchanged := func() {
		t.Helper()
		var r model.UnconfirmedRequest
		var j model.AIAnalysisJob
		if err := db.First(&r, req.ID).Error; err != nil || r.Status != "open" || r.ClaimedSegmentUUID != "" {
			t.Fatal(r, err)
		}
		if err := db.First(&j, first.ID).Error; err != nil || j.DraftsJSON != coverageDrafts {
			t.Fatal(j, err)
		}
	}
	if count, err := svc.BackfillManualCoveredDrafts(); err == nil || count != 0 {
		t.Fatalf("corrupt second batch: %d %v", count, err)
	}
	assertUnchanged()
	if err := db.Model(&last).Update("drafts_json", "[]").Error; err != nil {
		t.Fatal(err)
	}
	outerFailure := errors.New("migration failed after backfill")
	err := db.Transaction(func(tx *gorm.DB) error {
		count, err := NewCollaborationService(tx).BackfillManualCoveredDrafts()
		if err != nil || count != 2 {
			return fmt.Errorf("nested backfill: %d %v", count, err)
		}
		return outerFailure
	})
	if !errors.Is(err, outerFailure) {
		t.Fatal(err)
	}
	assertUnchanged()
	for _, want := range []int{2, 0} {
		if count, err := svc.BackfillManualCoveredDrafts(); err != nil || count != want {
			t.Fatalf("retry: %d %v", count, err)
		}
	}
	if err := db.First(&req, req.ID).Error; err != nil || req.Status != "covered" || req.ClaimedSegmentUUID != "part-b" || req.ClaimedGameID != game.ID {
		t.Fatal(req, err)
	}
	if err := db.First(&first, first.ID).Error; err != nil {
		t.Fatal(err)
	}
	var ds []model.AIDraftSegment
	if err := json.Unmarshal([]byte(first.DraftsJSON), &ds); err != nil || len(ds) != 2 {
		t.Fatal(first, err)
	}
	if d := ds[0]; d.Status != "adopted" || d.AdoptedSegmentUUID != "part-b" || d.MatchedGameID == nil || *d.MatchedGameID != game.ID ||
		d.GameName != game.Name || d.SuggestedNameEN != game.NameEN || d.SuggestedHeaderImg != game.HeaderImage || ds[1].Status != "pending" {
		t.Fatalf("wrong covered drafts: %+v", ds)
	}
}

func TestManualCoverageWriteConflictsRollBack(t *testing.T) {
	db := newRevertClaimDB(t)
	if err := db.AutoMigrate(&model.Segment{}, &model.Game{}, &model.UnconfirmedRequest{}); err != nil {
		t.Fatal(err)
	}
	svc := NewCollaborationService(db)
	req := model.UnconfirmedRequest{SessionID: 1, DraftID: "u-1", EndTime: 200}
	job := model.AIAnalysisJob{SessionID: 1, Status: AIJobStatusDone, DraftsJSON: coverageDrafts}
	for _, row := range []any{&req, &job, &model.Segment{UUID: "manual", SessionID: 1, EndTime: 200}} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		table string
		want  error
	}{{"ai_analysis_jobs", ErrDraftChanged}, {"unconfirmed_requests", ErrRequestClosed}} {
		if err := db.Exec("CREATE TRIGGER skip_write BEFORE UPDATE ON " + tc.table + " BEGIN SELECT RAISE(IGNORE); END").Error; err != nil {
			t.Fatal(err)
		}
		if err := svc.SyncManualCoveredDrafts(1); !errors.Is(err, tc.want) {
			t.Fatalf("lost CAS on %s: %v", tc.table, err)
		}
		if err := db.Exec("DROP TRIGGER skip_write").Error; err != nil {
			t.Fatal(err)
		}
		if err := db.First(&req, req.ID).Error; err != nil || req.Status != "open" {
			t.Fatal(req, err)
		}
		if err := db.First(&job, job.ID).Error; err != nil || job.DraftsJSON != coverageDrafts {
			t.Fatal(job, err)
		}
	}
}
