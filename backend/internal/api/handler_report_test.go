package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestAnnualReportAndContributorLeaderboard(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open memory sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&model.AppSetting{},
		&model.StreamSession{},
		&model.Video{},
		&model.VideoPart{},
		&model.Game{},
		&model.Segment{},
		&model.SegmentVote{},
		&model.Contributor{},
		&model.AuditLog{},
		&model.AIAnalysisJob{},
		&model.UnconfirmedClaimLog{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	g1 := model.Game{Type: model.GameTypeSteam, Name: "Path of Exile 2", Platforms: "Steam", Genres: "动作,角色扮演"}
	gCat := model.Game{Type: model.GameTypeCategory, Name: "中场休息"}
	db.Create(&g1)
	db.Create(&gCat)

	sess := model.StreamSession{StreamDate: "2026-12-20", Title: "PoE2 开荒"}
	db.Create(&sess)
	vid := model.Video{
		SessionID:  sess.ID,
		BVID:       "BV1report0001",
		AID:        123456,
		Title:      "PoE2",
		Duration:   20000,
		SourceType: model.SourceOfficial,
		Variant:    model.VariantOfficial,
		StreamDate: "2026-12-20",
	}
	db.Create(&vid)
	db.Create(&model.VideoPart{VideoID: vid.ID, BVID: vid.BVID, CID: 1001, Page: 1, Duration: 7200})
	db.Create(&model.VideoPart{VideoID: vid.ID, BVID: vid.BVID, CID: 1002, Page: 2, Duration: 12800})

	// 2.5h segment starting at P2 + 300s (7500s) -> should project to page 2, local_start 300
	db.Create(&model.Segment{
		UUID:        "seg-report-1",
		SessionID:   sess.ID,
		BVID:        vid.BVID,
		StartTime:   7500,
		EndTime:     16500,
		GameID:      g1.ID,
		SubmitterID: "abcdef1234567890abcdef1234567890",
		Score:       3,
		Upvotes:     3,
		CreatedAt:   time.Now(),
	})
	// Category segment should be excluded from annual report
	db.Create(&model.Segment{
		UUID:        "seg-cat-1",
		SessionID:   sess.ID,
		BVID:        vid.BVID,
		StartTime:   0,
		EndTime:     4000,
		GameID:      gCat.ID,
		SubmitterID: "abcdef1234567890abcdef1234567890",
		Score:       2,
		Upvotes:     2,
	})

	// Contributors: 1 normal + 1 shadowbanned
	db.Create(&model.Contributor{
		UserID:        "abcdef1234567890abcdef1234567890",
		Nickname:      "热心切片侠",
		TrustLevel:    model.TrustTrusted,
		Reputation:    40,
		TotalSegments: 1,
		LastIPHash:    "secret-ip-hash",
	})
	db.Create(&model.Contributor{
		UserID:        "baduser9999999999999999999999999",
		Nickname:      "捣乱者",
		TrustLevel:    0,
		Reputation:    999,
		TotalSegments: 99,
		Shadowbanned:  true,
	})
	db.Create(&model.UnconfirmedClaimLog{
		SessionID:   sess.ID,
		DraftID:     "d1",
		GameID:      g1.ID,
		GameName:    g1.Name,
		SubmitterID: "abcdef1234567890abcdef1234567890",
		Status:      "active",
	})

	cfg := &config.Config{SQLitePath: ":memory:"}
	srv := NewServer(cfg, db, nil, nil, nil, service.NewConsensusService(db), nil, nil)
	r := srv.RouterWithMode(false) // public port :8080 mode

	// 1. Test /api/v1/annual-report
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/annual-report", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("annual-report status=%d body=%s", w.Code, w.Body.String())
	}
	var report annualReportResponse
	if err := json.Unmarshal(w.Body.Bytes(), &report); err != nil {
		t.Fatalf("unmarshal report: %v", err)
	}
	if len(report.Games) != 1 || report.Games[0].Name != "Path of Exile 2" {
		t.Fatalf("expected 1 non-category game, got %+v", report.Games)
	}
	if report.Games[0].Years["2026"].Dur != 9000 {
		t.Fatalf("expected 2026 dur 9000, got %d", report.Games[0].Years["2026"].Dur)
	}
	if len(report.Marathons) != 1 {
		t.Fatalf("expected 1 marathon record, got %d", len(report.Marathons))
	}
	m := report.Marathons[0]
	if m.Page != 2 || m.LocalStart != 300 || m.AID != 123456 {
		t.Fatalf("expected projected P2 t=300 aid=123456, got page=%d local=%d aid=%d", m.Page, m.LocalStart, m.AID)
	}

	// 2. Test /api/v1/contributors/leaderboard
	w2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/contributors/leaderboard", nil)
	r.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("leaderboard status=%d body=%s", w2.Code, w2.Body.String())
	}
	bodyStr := w2.Body.String()
	if contains := json.Valid(w2.Body.Bytes()); !contains {
		t.Fatalf("invalid json")
	}
	var lb struct {
		Total int                          `json:"total"`
		Items []contributorLeaderboardItem `json:"items"`
	}
	if err := json.Unmarshal(w2.Body.Bytes(), &lb); err != nil {
		t.Fatalf("unmarshal lb: %v", err)
	}
	if lb.Total != 1 || len(lb.Items) != 1 {
		t.Fatalf("expected 1 non-shadowbanned contributor, got %+v", lb)
	}
	item := lb.Items[0]
	if item.ShortID != "abcdef" || item.Score != 43 || item.Claims != 1 || item.ValidSegments != 2 {
		t.Fatalf("unexpected leaderboard item: %+v", item)
	}
	if containsSecret := (len(bodyStr) > 0 && (containsSubstr(bodyStr, "secret-ip-hash") || containsSubstr(bodyStr, "abcdef1234567890"))); containsSecret {
		t.Fatalf("sensitive field leaked in leaderboard response: %s", bodyStr)
	}
}

func containsSubstr(s, sub string) bool {
	return len(sub) > 0 && len(s) >= len(sub) && indexOf(s, sub) >= 0
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
