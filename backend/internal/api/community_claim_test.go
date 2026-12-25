package api

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"biliup-clip/backend/internal/model"

	"github.com/gin-gonic/gin"
)

func seedCommunityClaimRequest(t *testing.T, srv *Server, sessionID uint) model.UnconfirmedRequest {
	t.Helper()
	row := model.UnconfirmedRequest{
		DraftID: "u-test", SessionID: sessionID, StartTime: 120, EndTime: 600, Status: "open",
	}
	if err := srv.db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	return row
}

func sendCommunityClaimRequest(r *gin.Engine, row model.UnconfirmedRequest, gameID uint) *httptest.ResponseRecorder {
	path := fmt.Sprintf("/api/v1/unconfirmed-drafts/%d/%s/identify", row.SessionID, row.DraftID)
	body := bytes.NewBufferString(fmt.Sprintf(`{"game_id":%d}`, gameID))
	req := httptest.NewRequest(http.MethodPost, path, body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Private-User-ID", "community-claim-user-12345")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func loadCommunityClaimRequest(t *testing.T, srv *Server, id uint) model.UnconfirmedRequest {
	t.Helper()
	var row model.UnconfirmedRequest
	if err := srv.db.First(&row, id).Error; err != nil {
		t.Fatal(err)
	}
	return row
}

func assertOpenCommunityClaim(t *testing.T, row model.UnconfirmedRequest) {
	t.Helper()
	if row.Status != "open" || row.ClaimedGameID != 0 || row.ClaimedGameName != "" ||
		row.ClaimedSegmentUUID != "" || row.ClaimedBy != "" || row.ClaimedAt != nil {
		t.Fatalf("expected an open request with no claim details, got %+v", row)
	}
}

func TestCommunityClaimRollsBackOnFailure(t *testing.T) {
	for _, tc := range []struct {
		name    string
		trigger string
		status  int
	}{
		{
			name: "request update affects no rows",
			// Ignore the write to exercise an update that loses the reservation
			// even though the initial read found the request open.
			trigger: `CREATE TRIGGER skip_reservation BEFORE UPDATE ON unconfirmed_requests
				WHEN NEW.status = 'claimed' BEGIN SELECT RAISE(IGNORE); END`,
			status: http.StatusConflict,
		},
		{
			name: "vote write fails",
			trigger: `CREATE TRIGGER fail_vote BEFORE INSERT ON segment_votes
				BEGIN SELECT RAISE(ABORT, 'test vote failure'); END`,
			status: http.StatusInternalServerError,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, session, game, _ := setupCollabTestServer(t)
			row := seedCommunityClaimRequest(t, srv, session.ID)
			if err := srv.db.Exec(tc.trigger).Error; err != nil {
				t.Fatal(err)
			}

			w := sendCommunityClaimRequest(srv.RouterWithMode(false), row, game.ID)
			if w.Code != tc.status {
				t.Fatalf("expected %d, got %d: %s", tc.status, w.Code, w.Body.String())
			}
			assertOpenCommunityClaim(t, loadCommunityClaimRequest(t, srv, row.ID))
			for _, m := range []any{&model.Segment{}, &model.SegmentVote{}, &model.UnconfirmedClaimLog{}} {
				var count int64
				if err := srv.db.Model(m).Count(&count).Error; err != nil || count != 0 {
					t.Fatalf("%T count = %d, err = %v", m, count, err)
				}
			}
			var contributor model.Contributor
			if err := srv.db.First(&contributor).Error; err != nil {
				t.Fatal(err)
			}
			if contributor.TotalSegments != 0 || contributor.Reputation != 0 {
				t.Fatalf("failed claim granted contribution credit: %+v", contributor)
			}
		})
	}
}

func TestAdminRevertCommunityClaim(t *testing.T) {
	srv, session, game, nextGame := setupCollabTestServer(t)
	row := seedCommunityClaimRequest(t, srv, session.ID)
	publicRouter := srv.RouterWithMode(false)
	adminRouter := srv.RouterWithMode(true)

	w := sendCommunityClaimRequest(publicRouter, row, game.ID)
	if w.Code != http.StatusOK {
		t.Fatalf("claim returned %d: %s", w.Code, w.Body.String())
	}
	var claim model.UnconfirmedClaimLog
	if err := srv.db.Where("draft_id = ?", row.DraftID).First(&claim).Error; err != nil {
		t.Fatal(err)
	}
	dismissReq := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/v1/admin/unconfirmed-requests/%d/dismiss", row.ID), nil)
	dismissReq.Header.Set("X-Admin-Token", srv.adminToken)
	dismissResp := httptest.NewRecorder()
	adminRouter.ServeHTTP(dismissResp, dismissReq)
	if dismissResp.Code != http.StatusConflict {
		t.Fatalf("dismissing a claimed request returned %d: %s", dismissResp.Code, dismissResp.Body.String())
	}
	revert := func(wantStatus int) {
		path := fmt.Sprintf("/api/v1/admin/claims/%d/revert", claim.ID)
		req := httptest.NewRequest(http.MethodPost, path, nil)
		req.Header.Set("X-Admin-Token", srv.adminToken)
		w := httptest.NewRecorder()
		adminRouter.ServeHTTP(w, req)
		if w.Code != wantStatus {
			t.Fatalf("expected revert to return %d, got %d: %s", wantStatus, w.Code, w.Body.String())
		}
	}

	if err := srv.db.Exec(`CREATE TRIGGER fail_segment_delete BEFORE UPDATE OF deleted_at ON segments
		BEGIN SELECT RAISE(ABORT, 'test soft-delete failure'); END`).Error; err != nil {
		t.Fatal(err)
	}
	revert(http.StatusInternalServerError)
	claimed := loadCommunityClaimRequest(t, srv, row.ID)
	if claimed.Status != "claimed" || claimed.ClaimedSegmentUUID != claim.AdoptedSegmentUUID {
		t.Fatalf("failed revert should keep the original claim intact, got %+v", claimed)
	}
	if err := srv.db.First(&claim, claim.ID).Error; err != nil {
		t.Fatal(err)
	}
	if claim.Status != "active" || claim.RevertedAt != nil {
		t.Fatalf("failed revert changed the claim log: %+v", claim)
	}
	if err := srv.db.Exec("DROP TRIGGER fail_segment_delete").Error; err != nil {
		t.Fatal(err)
	}

	revert(http.StatusOK)
	assertOpenCommunityClaim(t, loadCommunityClaimRequest(t, srv, row.ID))
	if err := srv.db.First(&claim, claim.ID).Error; err != nil {
		t.Fatal(err)
	}
	if claim.Status != "reverted" || claim.RevertedAt == nil {
		t.Fatalf("expected the claim log to be marked reverted, got %+v", claim)
	}
	var segment model.Segment
	if err := srv.db.Unscoped().Where("uuid = ?", claim.AdoptedSegmentUUID).First(&segment).Error; err != nil {
		t.Fatal(err)
	}
	if !segment.DeletedAt.Valid {
		t.Fatalf("expected the claimed segment to be soft-deleted")
	}

	w = sendCommunityClaimRequest(publicRouter, row, nextGame.ID)
	if w.Code != http.StatusOK {
		t.Fatalf("claim after revert returned %d: %s", w.Code, w.Body.String())
	}
	revert(http.StatusOK)
	reclaimed := loadCommunityClaimRequest(t, srv, row.ID)
	if reclaimed.Status != "claimed" || reclaimed.ClaimedGameID != nextGame.ID ||
		reclaimed.ClaimedSegmentUUID == "" || reclaimed.ClaimedSegmentUUID == claim.AdoptedSegmentUUID {
		t.Fatalf("repeated revert should leave the new claim intact, got %+v", reclaimed)
	}
}
