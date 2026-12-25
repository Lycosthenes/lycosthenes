package api

import (
	"encoding/json"
	"testing"

	"biliup-clip/backend/internal/model"
)

func TestFeedbackFixLinkValidatesReportedSegment(t *testing.T) {
	for _, tt := range []struct {
		name           string
		targetUUID     string
		resultUUID     string
		resultStart    float64
		resultEnd      float64
		updatedInPlace bool
		admin          bool
		wantStatus     string
	}{
		{name: "unrelated adopted segment", targetUUID: "reported", resultUUID: "new", resultStart: 600, resultEnd: 800},
		{name: "unrelated existing segment", targetUUID: "reported", resultUUID: "other", resultStart: 101, resultEnd: 299, updatedInPlace: true},
		{name: "tiny interval within target", targetUUID: "reported", resultUUID: "new", resultStart: 110, resultEnd: 130},
		{name: "whole session feedback", resultUUID: "new", resultStart: 101, resultEnd: 299, admin: true},
		{name: "missing target", targetUUID: "missing", resultUUID: "new", resultStart: 101, resultEnd: 299, admin: true},
		{name: "reported segment edited in place", targetUUID: "reported", resultUUID: "reported", resultStart: 102, resultEnd: 298, updatedInPlace: true, wantStatus: "resolved"},
		{name: "overlapping candidate", targetUUID: "reported", resultUUID: "new", resultStart: 105, resultEnd: 300, wantStatus: "proposed"},
		{name: "overlapping AI draft replacement", targetUUID: "ai-draft-d1", resultUUID: "new", resultStart: 400, resultEnd: 499, wantStatus: "resolved"},
		{name: "unrelated AI draft replacement", targetUUID: "ai-draft-d1", resultUUID: "new", resultStart: 510, resultEnd: 620},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv, session, originalGame, fixedGame := setupCollabTestServer(t)
			owner := "owner"
			candidateOwner := "candidate"
			reported := model.Segment{
				UUID: "reported", SessionID: session.ID, SubmitterID: owner,
				StartTime: 100, EndTime: 300, GameID: originalGame.ID, Score: 6,
			}
			if err := srv.db.Create(&reported).Error; err != nil {
				t.Fatal(err)
			}
			rawDrafts, err := json.Marshal([]model.AIDraftSegment{{
				ID: "d1", StartTime: 400, EndTime: 500, Status: "pending",
			}})
			if err != nil {
				t.Fatal(err)
			}
			if err := srv.db.Create(&model.AIAnalysisJob{
				SessionID: session.ID, Status: "done", DraftsJSON: string(rawDrafts),
			}).Error; err != nil {
				t.Fatal(err)
			}
			fb := model.FeedbackReport{
				SessionID: session.ID, SegmentUUID: tt.targetUUID, SubmitterID: "reporter",
				Status: "open", Category: "wrong_game", Message: "game needs correction",
			}
			if err := srv.db.Create(&fb).Error; err != nil {
				t.Fatal(err)
			}
			result := model.Segment{
				UUID: tt.resultUUID, SessionID: session.ID, SubmitterID: candidateOwner,
				StartTime: tt.resultStart, EndTime: tt.resultEnd, GameID: fixedGame.ID, Score: 1,
			}
			if tt.resultUUID == reported.UUID {
				result.SubmitterID = owner
				result.Score = reported.Score
				if err := srv.db.Save(&result).Error; err != nil {
					t.Fatal(err)
				}
			} else if err := srv.db.Create(&result).Error; err != nil {
				t.Fatal(err)
			}

			resolved, status := srv.feedbackSvc.ApplyFixLink(fb.ID, result, fixedGame.Name, result.SubmitterID, "", tt.updatedInPlace, tt.admin)
			if status != tt.wantStatus || resolved != (tt.wantStatus == "resolved") {
				t.Fatalf("got resolved=%v, status=%q, want status=%q", resolved, status, tt.wantStatus)
			}
			var updated model.FeedbackReport
			if err := srv.db.First(&updated, fb.ID).Error; err != nil {
				t.Fatal(err)
			}
			wantStatus, wantProposal := "open", ""
			if resolved {
				wantStatus = "resolved"
			}
			if tt.wantStatus != "" {
				wantProposal = result.UUID
			}
			if updated.Status != wantStatus || updated.ProposedSegmentUUID != wantProposal {
				t.Fatalf("feedback persisted status=%q, proposal=%q; want status=%q, proposal=%q",
					updated.Status, updated.ProposedSegmentUUID, wantStatus, wantProposal)
			}
		})
	}
}
