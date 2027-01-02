package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupFeedbackTestServer(t *testing.T) (*Server, *gin.Engine, *gorm.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(
		&model.AppSetting{},
		&model.Contributor{},
		&model.Game{},
		&model.GameIDRedirect{},
		&model.StreamSession{},
		&model.Video{},
		&model.VideoPart{},
		&model.Segment{},
		&model.AIAnalysisJob{},
		&model.FeedbackReport{},
		&model.FeedbackAgreement{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	consensus := service.NewConsensusService(db)
	srv := &Server{
		cfg:         &config.Config{AdminToken: "test-admin"},
		db:          db,
		consensus:   consensus,
		feedbackSvc: service.NewFeedbackService(db, consensus),
		respCache:   newResponseCache(),
	}
	r := gin.New()
	r.Use(srv.cacheInvalidationMiddleware())
	r.GET("/api/v1/feedback/mine", srv.handleListMyFeedback)
	r.POST("/api/v1/feedback", srv.handleCreateFeedback)
	r.POST("/api/v1/feedback/:id/agree", srv.handleAgreeFeedback)
	return srv, r, db
}

func TestPublicSegmentFeedbackAndAgreeFlow(t *testing.T) {
	srv, r, db := setupFeedbackTestServer(t)

	// 1. 提交「标早了」且留空文字，验证自动回填默认描述
	body1 := `{"session_id":10,"bvid":"BV1TEST","segment_uuid":"seg-uuid-1","category":"too_early","message":"","nickname":"小Pi粉"}`
	req1 := httptest.NewRequest(http.MethodPost, "/api/v1/feedback", bytes.NewBufferString(body1))
	req1.Header.Set("Content-Type", "application/json")
	req1.Header.Set("X-Private-User-ID", "priv-user-alpha")
	req1.RemoteAddr = "10.0.0.1:1234"
	w1 := httptest.NewRecorder()
	r.ServeHTTP(w1, req1)
	if w1.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", w1.Code, w1.Body.String())
	}
	var resp1 struct {
		OK             bool              `json:"ok"`
		PublicFeedback PublicFeedbackDTO `json:"public_feedback"`
	}
	if err := json.Unmarshal(w1.Body.Bytes(), &resp1); err != nil {
		t.Fatalf("unmarshal resp1: %v", err)
	}
	if !resp1.OK || resp1.PublicFeedback.ID == 0 || resp1.PublicFeedback.Category != "too_early" {
		t.Fatalf("unexpected public feedback: %+v", resp1.PublicFeedback)
	}
	if resp1.PublicFeedback.Message == "" {
		t.Fatalf("expected default message for too_early, got empty")
	}

	// 2. 同一用户点两次同感 +1，应严格去重只记 1 次；不同用户可累加到 2
	agreeURL := fmt.Sprintf("/api/v1/feedback/%d/agree", resp1.PublicFeedback.ID)
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodPost, agreeURL, nil)
		req.Header.Set("X-Private-User-ID", "priv-user-beta")
		req.RemoteAddr = "10.0.0.2:1234"
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("agree %d failed: %d %s", i, w.Code, w.Body.String())
		}
		var ag struct {
			AgreeCount    int  `json:"agree_count"`
			AlreadyAgreed bool `json:"already_agreed"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &ag)
		if ag.AgreeCount != 1 {
			t.Fatalf("expected agree_count=1 after attempt %d, got %d", i, ag.AgreeCount)
		}
		if i == 1 && !ag.AlreadyAgreed {
			t.Fatalf("expected already_agreed=true on second attempt")
		}
	}

	reqGamma := httptest.NewRequest(http.MethodPost, agreeURL, nil)
	reqGamma.Header.Set("X-Private-User-ID", "priv-user-gamma")
	reqGamma.RemoteAddr = "10.0.0.3:1234"
	wGamma := httptest.NewRecorder()
	r.ServeHTTP(wGamma, reqGamma)
	if wGamma.Code != http.StatusOK {
		t.Fatalf("gamma agree failed: %d", wGamma.Code)
	}

	// 3. 插入一条被 Shadowban 用户的反馈 + 一条 ignored + 一条 resolved
	bannedPub := "pub-banned-troll"
	db.Create(&model.Contributor{UserID: bannedPub, Shadowbanned: true})
	db.Create(&model.FeedbackReport{
		SessionID: 10, SegmentUUID: "seg-uuid-1", Category: "other",
		Message: "捣乱内容", SubmitterID: bannedPub, Status: "open",
	})
	db.Create(&model.FeedbackReport{
		SessionID: 10, SegmentUUID: "seg-uuid-1", Category: "wrong_time",
		Message: "无效反馈", SubmitterID: "someone", Status: "ignored",
	})
	db.Create(&model.FeedbackReport{
		SessionID: 10, SegmentUUID: "seg-uuid-1", Category: "too_late",
		Message: "晚了5分钟", SubmitterID: "someone-2", Status: "resolved", AdminNote: "已往回调 5 分钟",
	})

	fbMap, err := loadPublicFeedbacksBySegments(srv.db, []string{"seg-uuid-1"})
	if err != nil {
		t.Fatal(err)
	}
	list := fbMap["seg-uuid-1"]
	if len(list) != 2 {
		t.Fatalf("expected 2 visible public feedbacks (excluding banned & ignored), got %d: %+v", len(list), list)
	}
	if list[0].Status != "open" || list[0].AgreeCount != 2 {
		t.Fatalf("expected open feedback with agree_count=2 first, got %+v", list[0])
	}
	if list[1].Status != "resolved" || list[1].AdminNote != "已往回调 5 分钟" {
		t.Fatalf("expected resolved feedback with admin_note second, got %+v", list[1])
	}
}

func TestMyFeedbackTracksGameRelocation(t *testing.T) {
	_, r, db := setupFeedbackTestServer(t)

	gameA := model.Game{Type: "steam", Name: "酒鬼女神的酒诡"}
	gameB := model.Game{Type: "steam", Name: "加尔巴泰因: 冒险者公会事务所"}
	db.Create(&gameA)
	db.Create(&gameB)

	sess := model.StreamSession{StreamDate: "2026-10-06", Title: "【直播回放】2026年10月06日"}
	db.Create(&sess)
	db.Create(&model.Video{BVID: "BV16JpA6iEDD", Title: sess.Title, SourceType: "official", SessionID: sess.ID})

	// 场景 1：AI 草稿原识别为游戏 A，用户提交反馈后，管理员用人工切片覆盖为游戏 B
	draftsRaw, _ := json.Marshal([]model.AIDraftSegment{
		{
			ID:            "draft-1",
			StartTime:     74,
			EndTime:       4970,
			Kind:          "game",
			GameName:      gameA.Name,
			MatchedGameID: &gameA.ID,
			Status:        "pending",
		},
	})
	db.Create(&model.AIAnalysisJob{
		SessionID:  sess.ID,
		BVID:       "BV16JpA6iEDD",
		Status:     "done",
		DraftsJSON: string(draftsRaw),
	})

	privUser := "priv-user-reloc-001"
	pubUser := service.HashPrivateUserID(privUser)
	db.Create(&model.FeedbackReport{
		SessionID:   sess.ID,
		BVID:        "BV16JpA6iEDD",
		SegmentUUID: "ai-draft-draft-1",
		Category:    "wrong_game",
		Message:     "加尔巴泰因：冒险者公会事务所",
		SubmitterID: pubUser,
		Status:      "resolved",
		AdminNote:   "已修正",
	})

	// 管理员新增覆盖该时段的人工切片，归属到游戏 B
	db.Create(&model.Segment{
		UUID:        "seg-new-b",
		SessionID:   sess.ID,
		BVID:        "BV16JpA6iEDD",
		StartTime:   57,
		EndTime:     5004,
		GameID:      gameB.ID,
		SubmitterID: "admin",
	})

	// 场景 2：用户在游戏 A 的人工切片提交反馈（记录了原 game_id=A），管理员直接改了该切片的 game_id=B
	segEdit := model.Segment{
		UUID:        "seg-edited-a-to-b",
		SessionID:   sess.ID,
		BVID:        "BV16JpA6iEDD",
		StartTime:   6000,
		EndTime:     9000,
		GameID:      gameB.ID,
		SubmitterID: "admin",
	}
	db.Create(&segEdit)
	db.Create(&model.FeedbackReport{
		SessionID:   sess.ID,
		GameID:      gameA.ID,
		BVID:        "BV16JpA6iEDD",
		SegmentUUID: segEdit.UUID,
		Category:    "wrong_game",
		Message:     "应为游戏 B",
		SubmitterID: pubUser,
		Status:      "resolved",
		AdminNote:   "已更正游戏",
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/feedback/mine", nil)
	req.Header.Set("X-Private-User-ID", privUser)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Items []MyFeedbackDTO `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(resp.Items) != 2 {
		t.Fatalf("expected 2 feedback items, got %d", len(resp.Items))
	}
	for _, it := range resp.Items {
		if !it.GameChanged {
			t.Fatalf("expected game_changed=true for feedback #%d (%s), got %+v", it.ID, it.SegmentUUID, it)
		}
		if it.OriginalGameID != gameA.ID || it.OriginalGameName != gameA.Name {
			t.Fatalf("expected original game A (%d), got (%d, %s)", gameA.ID, it.OriginalGameID, it.OriginalGameName)
		}
		if it.CurrentGameID != gameB.ID || it.CurrentGameName != gameB.Name {
			t.Fatalf("expected current game B (%d), got (%d, %s)", gameB.ID, it.CurrentGameID, it.CurrentGameName)
		}
		if it.TargetGameID != gameB.ID || it.TargetGameName != gameB.Name {
			t.Fatalf("expected target game B (%d), got (%d, %s)", gameB.ID, it.TargetGameID, it.TargetGameName)
		}
	}
}
