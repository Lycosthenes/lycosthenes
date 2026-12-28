package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"biliup-clip/backend/internal/model"
)

func TestAdoptAfterFailedRetryUsesSuccessfulVideoAndSkipsCoverage(t *testing.T) {
	s, sid := adoptionFixture(t)
	source, err := s.GetLatestJob(sid)
	if err != nil {
		t.Fatal(err)
	}
	failed := model.AIAnalysisJob{SessionID: sid, BVID: "BVfailed", Status: "failed"}
	if err := s.db.Create(&failed).Error; err != nil {
		t.Fatal(err)
	}
	note := "verified"
	if _, err := s.UpdateDraft(sid, "first", nil, nil, nil, nil, &note, source.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&model.Segment{UUID: "manual", SessionID: sid, StartTime: 65, EndTime: 100}).Error; err != nil {
		t.Fatal(err)
	}
	res, err := s.AdoptDrafts(context.Background(), sid, nil, 0, "reviewer", "name", false, source.ID)
	if err != nil || res.Job.ID != source.ID || res.AdoptedCount != 1 || res.Segments[0].BVID != source.BVID || res.Segments[0].Note != note {
		t.Fatalf("adopt: %+v, %v", res, err)
	}
	if len(res.Job.Drafts) != 2 || res.Job.Drafts[1].Status != "pending" {
		t.Fatalf("covered draft history lost: %+v", res.Job)
	}
	if job, err := s.GetWorkbenchAIJob(sid); err != nil || job.ID != failed.ID || job.Status != "failed" || len(job.Drafts) != 0 {
		t.Fatal(job, err)
	}
	if job, err := s.DismissDraft(sid, "second", source.ID); err != nil || job.ID != source.ID || job.Drafts[1].Status != "dismissed" {
		t.Fatal(job, err)
	}
	newer := model.AIAnalysisJob{SessionID: sid, Status: "done", DraftsJSON: source.DraftsJSON}
	snapshot, err := s.draftSource(sid, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&newer).Error; err != nil {
		t.Fatal(err)
	}
	if err := saveCurrentDrafts(s.db, snapshot); !errors.Is(err, ErrDraftChanged) {
		t.Fatalf("overwrote stale version: %v", err)
	}
}

func TestClaimAndRevertAreBoundToTheirDraftJob(t *testing.T) {
	db := newRevertClaimDB(t)
	if err := db.AutoMigrate(&model.Segment{}, &model.SegmentVote{}); err != nil {
		t.Fatal(err)
	}
	s := NewCollaborationService(db)
	const raw = `[{"status":"pending","id":"shared","game_name":"未知游戏","start_time":1,"end_time":200}]`
	source := model.AIAnalysisJob{SessionID: 1, Status: "done", DraftsJSON: raw}
	actor := model.Contributor{UserID: "helper"}
	for _, row := range []any{&source, &actor, &model.AIAnalysisJob{SessionID: 1, Status: "failed"}} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	in := DraftClaim{DraftJobID: source.ID, SessionID: 1, DraftID: "shared", Game: model.Game{ID: 7, Name: "confirmed"}, Contributor: actor}
	if created, err := s.ClaimAIDraft(in); err != nil || created {
		t.Fatal(created, err)
	}
	var claim model.UnconfirmedClaimLog
	if err := db.First(&claim).Error; err != nil || claim.DraftJobID != source.ID {
		t.Fatal(claim, err)
	}
	newer := model.AIAnalysisJob{SessionID: 1, Status: "done", DraftsJSON: source.DraftsJSON}
	if err := db.Create(&newer).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimAIDraft(in); !errors.Is(err, ErrDraftChanged) {
		t.Fatalf("stale claim accepted: %v", err)
	}
	if _, _, err := s.RevertClaim(claim.ID, false); err != nil {
		t.Fatal(err)
	}
	for _, job := range []*model.AIAnalysisJob{&source, &newer} {
		if err := db.First(job, job.ID).Error; err != nil {
			t.Fatal(err)
		}
	}
	var ds []model.AIDraftSegment
	if err := json.Unmarshal([]byte(source.DraftsJSON), &ds); err != nil || len(ds) != 1 || ds[0].MatchedGameID != nil || newer.DraftsJSON != raw {
		t.Fatal(ds, newer.DraftsJSON, err)
	}
	in.DraftJobID = newer.ID
	if err := db.Create(&model.Segment{UUID: "covers", SessionID: 1, StartTime: 10, EndTime: 180}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimAIDraft(in); !errors.Is(err, ErrDraftChanged) {
		t.Fatalf("covered claim accepted: %v", err)
	}
}
