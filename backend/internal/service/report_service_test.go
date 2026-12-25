package service

import (
	"encoding/json"
	"testing"
	"time"

	"biliup-clip/backend/internal/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func openReportTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&model.Game{},
		&model.StreamSession{},
		&model.Video{},
		&model.VideoPart{},
		&model.Segment{},
		&model.AIAnalysisJob{},
		&model.Contributor{},
		&model.UnconfirmedClaimLog{},
		&model.UnconfirmedRequest{},
		&model.FeedbackReport{},
	); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	return db
}

func TestReportServiceBuildAnnualReport(t *testing.T) {
	db := openReportTestDB(t)
	consensus := NewConsensusService(db)
	svc := NewReportService(db, consensus)
	svc.now = func() time.Time { return time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC) }

	appID := int64(646570)
	gameA := model.Game{Name: "杀戮尖塔", NameEN: "Slay the Spire", Type: model.GameTypeSteam, SteamAppID: &appID}
	gameB := model.Game{Name: "蔚蓝", NameEN: "Celeste", Type: model.GameTypeNonSteam}
	cat := model.Game{Name: "杂谈", Type: model.GameTypeCategory}
	db.Create(&gameA)
	db.Create(&gameB)
	db.Create(&cat)

	sess := model.StreamSession{StreamDate: "2026-12-20", Title: "年底冲塔"}
	db.Create(&sess)
	video := model.Video{SessionID: sess.ID, BVID: "BV1TESTREPORT1", SourceType: model.SourceOfficial, Duration: 10000}
	db.Create(&video)
	db.Create(&model.VideoPart{VideoID: video.ID, BVID: video.BVID, Page: 1, CID: 1001, Duration: 10000})

	// Adopted human marathon segment for gameA (4000s) + category segment (should be excluded).
	db.Create(&model.Segment{
		UUID:      "seg-a-1",
		SessionID: sess.ID,
		BVID:      video.BVID,
		StartTime: 0,
		EndTime:   4000,
		GameID:    gameA.ID,
		Score:     5,
	})
	db.Create(&model.Segment{
		UUID:      "seg-cat",
		SessionID: sess.ID,
		BVID:      video.BVID,
		StartTime: 4000,
		EndTime:   4600,
		GameID:    cat.ID,
		Score:     5,
	})

	// AI drafts: one overlaps human (0..3800, should be skipped), one non-overlapping for gameB (5000..7000, should be included).
	draftsBytes, _ := json.Marshal([]model.AIDraftSegment{
		{ID: "d1", StartTime: 0, EndTime: 3800, MatchedGameID: &gameA.ID, Status: "pending"},
		{ID: "d2", StartTime: 5000, EndTime: 7000, MatchedGameID: &gameB.ID, Status: "pending"},
	})
	db.Create(&model.AIAnalysisJob{
		SessionID:  sess.ID,
		BVID:       video.BVID,
		Status:     "done",
		DraftsJSON: string(draftsBytes),
	})

	resp, err := svc.BuildAnnualReport()
	if err != nil {
		t.Fatalf("BuildAnnualReport error: %v", err)
	}
	if resp.TotalSessions != 1 || resp.AnchorDate != "2026-12-20" || resp.DefaultYear != "2026" {
		t.Fatalf("unexpected report header: %+v", resp)
	}
	if len(resp.Games) != 2 {
		t.Fatalf("expected 2 non-category games (human + non-overlapping AI), got %d: %+v", len(resp.Games), resp.Games)
	}
	if resp.Games[0].ID != gameA.ID || resp.Games[0].Total.Dur != 4000 {
		t.Fatalf("expected gameA first with 4000s, got %+v", resp.Games[0])
	}
	if resp.Games[1].ID != gameB.ID || resp.Games[1].Total.Dur != 2000 {
		t.Fatalf("expected gameB second with 2000s, got %+v", resp.Games[1])
	}
	if len(resp.Marathons) != 1 || resp.Marathons[0].GameID != gameA.ID || resp.Marathons[0].JumpURL == "" {
		t.Fatalf("expected 1 marathon for gameA with jump URL, got %+v", resp.Marathons)
	}
}

func TestReportServiceBuildContributorLeaderboard(t *testing.T) {
	db := openReportTestDB(t)
	consensus := NewConsensusService(db)
	svc := NewReportService(db, consensus)
	fixedNow := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return fixedNow }

	db.Create(&model.Contributor{UserID: "user_alice_1234", Nickname: "Alice", Reputation: 20, TrustLevel: 2})
	db.Create(&model.Contributor{UserID: "user_bob_5678", Nickname: "", Reputation: 5, TrustLevel: 1})
	db.Create(&model.Contributor{UserID: "user_banned_999", Nickname: "Shadow", Reputation: 999, Shadowbanned: true})

	db.Create(&model.Segment{UUID: "s1", SessionID: 1, GameID: 1, SubmitterID: "user_alice_1234", Score: 3, CreatedAt: fixedNow.AddDate(0, 0, -5)})
	db.Create(&model.UnconfirmedClaimLog{SessionID: 1, DraftID: "d1", GameID: 1, SubmitterID: "user_bob_5678", Status: "active", CreatedAt: fixedNow.AddDate(0, 0, -2)})
	db.Create(&model.FeedbackReport{SessionID: 1, Category: "wrong_game", Message: "fix", Status: "resolved", ResolvedBy: "user_bob_5678", UpdatedAt: fixedNow.AddDate(0, 0, -1)})

	items, err := svc.BuildContributorLeaderboard()
	if err != nil {
		t.Fatalf("BuildContributorLeaderboard error: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 non-shadowbanned contributors, got %d", len(items))
	}
	// Alice: rep 20 + 0 = 20; Bob: rep 5 + 2 claims * 3 = 11 -> Alice ranks first.
	if items[0].Nickname != "Alice" || items[0].Score != 20 {
		t.Fatalf("expected Alice first with score 20, got %+v", items[0])
	}
	if items[1].Claims != 2 || items[1].Score != 11 || items[1].Nickname == "" {
		t.Fatalf("expected Bob second with 2 claims & score 11 & fallback nick, got %+v", items[1])
	}
}
