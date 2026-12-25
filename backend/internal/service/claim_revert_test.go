package service

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"biliup-clip/backend/internal/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func newRevertClaimDB(t *testing.T) *gorm.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "claims.db")
	db, err := gorm.Open(sqlite.Open(path+"?_pragma=busy_timeout(5000)"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	if err := db.AutoMigrate(&model.UnconfirmedClaimLog{}, &model.AIAnalysisJob{}, &model.Contributor{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestRevertClaimConcurrent(t *testing.T) {
	db := newRevertClaimDB(t)
	svc := NewCollaborationService(db)
	claim := model.UnconfirmedClaimLog{SessionID: 10, DraftID: "draft", GameID: 7, Status: "active"}
	job := model.AIAnalysisJob{SessionID: 10, Status: "done", DraftsJSON: `[{"id":"draft","matched_game_id":7}]`}
	if err := db.Create(&claim).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.RevertClaim(claim.ID+1, false); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("unknown claim: %v", err)
	}

	type result struct {
		already bool
		err     error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			_, already, err := svc.RevertClaim(claim.ID, false)
			results <- result{already, err}
		}()
	}
	a, b := <-results, <-results
	if a.err != nil || b.err != nil || a.already == b.already {
		t.Fatalf("expected one successful revert and one no-op: %+v, %+v", a, b)
	}

	if err := db.First(&job, job.ID).Error; err != nil {
		t.Fatal(err)
	}
	var drafts []model.AIDraftSegment
	if err := json.Unmarshal([]byte(job.DraftsJSON), &drafts); err != nil {
		t.Fatal(err)
	}
	if len(drafts) != 1 || drafts[0].Status != "pending" || drafts[0].MatchedGameID != nil || drafts[0].GameName != "未知游戏（待确认）" {
		t.Fatalf("draft was not restored: %+v", drafts)
	}
}

func TestRevertClaimRollsBackDraftAndClaimOnShadowbanError(t *testing.T) {
	db := newRevertClaimDB(t)
	claim := model.UnconfirmedClaimLog{SessionID: 10, DraftID: "draft", GameID: 7, SubmitterID: "user", Status: "active"}
	job := model.AIAnalysisJob{SessionID: 10, Status: "done", DraftsJSON: `[{"id":"draft","matched_game_id":7}]`}
	for _, item := range []any{&claim, &job, &model.Contributor{UserID: "user", TrustLevel: model.TrustRegular}} {
		if err := db.Create(item).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Exec(`CREATE TRIGGER fail_ban BEFORE UPDATE OF shadowbanned ON contributors
		BEGIN SELECT RAISE(ABORT, 'ban failed'); END`).Error; err != nil {
		t.Fatal(err)
	}
	if _, _, err := NewCollaborationService(db).RevertClaim(claim.ID, true); err == nil {
		t.Fatal("expected shadowban error")
	}
	var stored model.UnconfirmedClaimLog
	if err := db.First(&stored, claim.ID).Error; err != nil {
		t.Fatal(err)
	}
	var current model.AIAnalysisJob
	if err := db.First(&current, job.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Status != "active" || stored.RevertedAt != nil || current.DraftsJSON != job.DraftsJSON {
		t.Fatalf("expected full rollback, got %+v, %s", stored, current.DraftsJSON)
	}
}
