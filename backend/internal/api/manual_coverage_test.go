package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"
)

func TestManualCoverageConflictRollsBackSegmentWrites(t *testing.T) {
	for _, action := range []string{"create", "edit", "claim", "fix", "restore", "batch", "resolve"} {
		t.Run(action, func(t *testing.T) {
			s, session, game, other := setupCollabTestServer(t)
			req := seedCommunityClaimRequest(t, s, session.ID)
			job := model.AIAnalysisJob{SessionID: session.ID, Status: "done", DraftsJSON: `[{"id":"review","status":"pending","game_name":"未知游戏","start_time":120,"end_time":600}]`}
			if err := s.db.Create(&job).Error; err != nil {
				t.Fatal(err)
			}
			if err := s.db.Exec(`CREATE TRIGGER stale_job BEFORE UPDATE OF drafts_json ON ai_analysis_jobs
				BEGIN SELECT RAISE(IGNORE); END`).Error; err != nil {
				t.Fatal(err)
			}
			const privateID = "coverage-rollback-test"
			seg := model.Segment{UUID: "manual", SessionID: session.ID, StartTime: 120, EndTime: 600,
				GameID: game.ID, SubmitterID: service.HashPrivateUserID(privateID), ShadowHidden: action == "batch"}
			existing := action != "create" && action != "claim"
			if existing {
				if err := s.db.Create(&seg).Error; err != nil {
					t.Fatal(err)
				}
			}
			path := "/api/v1/segments"
			body := fmt.Sprintf(`{"session_id":%d,"start_time":120,"end_time":600,"game_id":%d}`, session.ID, other.ID)
			switch action {
			case "claim":
				path = fmt.Sprintf("/api/v1/unconfirmed-drafts/%d/%s/identify", session.ID, req.DraftID)
			case "fix":
				fb := model.FeedbackReport{SessionID: session.ID, SegmentUUID: seg.UUID, Category: "wrong_game", SubmitterID: "reporter"}
				if err := s.db.Create(&fb).Error; err != nil {
					t.Fatal(err)
				}
				path = fmt.Sprintf("/api/v1/feedback/%d/propose-fix", fb.ID)
			case "restore":
				if err := s.db.Delete(&seg).Error; err != nil {
					t.Fatal(err)
				}
				path = "/api/v1/admin/segments/manual/restore"
			case "batch":
				path, body = "/api/v1/admin/segments/batch", `{"uuids":["manual"],"action":"shadow_show"}`
			case "resolve":
				path, body = "/api/v1/admin/conflicts/resolve", `{"keep_uuid":"manual","lock_kept":true}`
			}
			r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-Private-User-ID", privateID)
			r.Header.Set("X-Admin-Token", s.adminToken)
			w := httptest.NewRecorder()
			s.RouterWithMode(true).ServeHTTP(w, r)
			if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "待认领片段已更新") {
				t.Fatalf("%s: %d %s", path, w.Code, w.Body)
			}
			assertOpenCommunityClaim(t, loadCommunityClaimRequest(t, s, req.ID))
			var segments []model.Segment
			if err := s.db.Unscoped().Find(&segments).Error; err != nil {
				t.Fatal(err)
			}
			if existing {
				if len(segments) != 1 || segments[0].GameID != game.ID || segments[0].Locked ||
					segments[0].DeletedAt.Valid != seg.DeletedAt.Valid || segments[0].ShadowHidden != seg.ShadowHidden {
					t.Fatalf("original segment changed: %+v", segments)
				}
			} else if len(segments) > 0 {
				t.Fatal("orphan segment after coverage conflict")
			}
			for _, m := range []any{&model.SegmentVote{}, &model.UnconfirmedClaimLog{}, &model.AuditLog{}} {
				var n int64
				if err := s.db.Model(m).Count(&n).Error; err != nil || n != 0 {
					t.Fatalf("%T: %d %v", m, n, err)
				}
			}
		})
	}
}
