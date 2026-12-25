package api

import (
	"bytes"
	"encoding/base64"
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

func setupCollabTestServer(t *testing.T) (*Server, model.StreamSession, model.Game, model.Game) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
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
		&model.AIAnalysisJob{},
		&model.UnconfirmedClaimLog{},
		&model.UnconfirmedRequest{},
		&model.FeedbackReport{},
		&model.FeedbackAgreement{},
		&model.AuditLog{},
	); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	sess := model.StreamSession{StreamDate: "2026-12-20", Title: "12月20日直播录像"}
	db.Create(&sess)
	vid := model.Video{SessionID: sess.ID, BVID: "BV1Collab123", Title: sess.Title, Duration: 7200, SourceType: "official"}
	db.Create(&vid)
	db.Create(&model.VideoPart{VideoID: vid.ID, CID: 10001, Page: 1, PartTitle: "P1", Duration: 7200, StartOffset: 0})

	g1 := model.Game{Name: "杀戮尖塔", Type: model.GameTypeSteam, Color: "#ef4444"}
	g2 := model.Game{Name: "小丑牌", Type: model.GameTypeSteam, Color: "#3b82f6"}
	db.Create(&g1)
	db.Create(&g2)

	cfg := &config.Config{
		AdminToken:   "test-admin-token",
		DataDir:      t.TempDir(),
		PureDataMode: true,
	}
	consensus := service.NewConsensusService(db)
	srv := NewServer(cfg, db, nil, nil, nil, consensus, nil, nil)
	return srv, sess, g1, g2
}

func TestCollabPlazaFullLifecycleAndSecurity(t *testing.T) {
	srv, sess, g1, g2 := setupCollabTestServer(t)
	pubRouter := srv.RouterWithMode(false)
	adminRouter := srv.RouterWithMode(true)

	doReq := func(r *gin.Engine, method, path, privUser, adminTok string, body any) *httptest.ResponseRecorder {
		var buf *bytes.Reader
		if body != nil {
			raw, _ := json.Marshal(body)
			buf = bytes.NewReader(raw)
		} else {
			buf = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, buf)
		req.Header.Set("Content-Type", "application/json")
		if privUser != "" {
			req.Header.Set("X-Private-User-ID", privUser)
		}
		if adminTok != "" {
			req.Header.Set("X-Admin-Token", adminTok)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	userA := "priv-user-alpha-12345"
	userB := "priv-user-beta-67890"
	userC := "priv-user-gamma-54321"

	// 1. Lv.0 观众发布帮认求助（附带合法 JPEG 魔数缩略图）
	fakeJPEG := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, bytes.Repeat([]byte{0x42}, 64)...)
	thumbDataURL := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(fakeJPEG)
	w := doReq(pubRouter, http.MethodPost, "/api/v1/unconfirmed-requests", userA, "", map[string]any{
		"session_id":     sess.ID,
		"bvid":           "BV1Collab123",
		"start_time":     120,
		"end_time":       600,
		"clue_note":      "左下角有个像素骷髅血条，像是肉鸽卡牌",
		"nickname":       "切边界好人A",
		"thumb_data_url": thumbDataURL,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating unconfirmed request, got %d: %s", w.Code, w.Body.String())
	}
	var createResp struct {
		DraftID  string `json:"draft_id"`
		ThumbURL string `json:"thumb_url"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &createResp)
	if createResp.DraftID == "" || createResp.ThumbURL == "" {
		t.Fatalf("expected non-empty draft_id and thumb_url, got %+v", createResp)
	}

	// 同时间段重复发布必须 409 拦截
	wDup := doReq(pubRouter, http.MethodPost, "/api/v1/unconfirmed-requests", userB, "", map[string]any{
		"session_id": sess.ID,
		"start_time": 150,
		"end_time":   580,
		"clue_note":  "重复求助",
	})
	if wDup.Code != http.StatusConflict {
		t.Fatalf("expected 409 on duplicate overlap, got %d: %s", wDup.Code, wDup.Body.String())
	}

	// 校验协作广场接口与站点计数一致
	wTasks := doReq(pubRouter, http.MethodGet, "/api/v1/collab/tasks", userB, "", nil)
	if wTasks.Code != http.StatusOK {
		t.Fatalf("collab tasks failed: %d %s", wTasks.Code, wTasks.Body.String())
	}
	var tasksResp struct {
		Items  []CollabTaskItem `json:"items"`
		Counts collabPoolCounts `json:"counts"`
	}
	_ = json.Unmarshal(wTasks.Body.Bytes(), &tasksResp)
	if tasksResp.Counts.All != 1 || tasksResp.Counts.Identify != 1 || len(tasksResp.Items) != 1 {
		t.Fatalf("expected 1 identify task, got counts=%+v items=%d", tasksResp.Counts, len(tasksResp.Items))
	}

	// 2. 观众 B 认领社区求助 u-xxxx -> 自动落库正式 Segment 并退出待认池
	wClaim := doReq(pubRouter, http.MethodPost, fmt.Sprintf("/api/v1/unconfirmed-drafts/%d/%s/identify", sess.ID, createResp.DraftID), userB, "", map[string]any{
		"game_id":  g1.ID,
		"nickname": "认领老哥B",
	})
	if wClaim.Code != http.StatusOK {
		t.Fatalf("expected 200 claiming community request, got %d: %s", wClaim.Code, wClaim.Body.String())
	}
	var claimResp struct {
		SegmentUUID string `json:"segment_uuid"`
	}
	_ = json.Unmarshal(wClaim.Body.Bytes(), &claimResp)
	if claimResp.SegmentUUID == "" {
		t.Fatalf("expected created segment_uuid from claim")
	}

	// 3. 打回帮认权限边界：非原提交者 userC 尝试打回 userB 的切片 -> 403 Forbidden
	wForbid := doReq(pubRouter, http.MethodPost, "/api/v1/segments/"+claimResp.SegmentUUID+"/return-to-identify", userC, "", map[string]any{
		"clue_note": "恶意打回",
	})
	if wForbid.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when non-owner tries return-to-identify, got %d: %s", wForbid.Code, wForbid.Body.String())
	}

	// 4. 观众 C 提交「游戏认错了」纠错反馈 -> 出现在协作广场 wrong_game 分组
	wFb := doReq(pubRouter, http.MethodPost, "/api/v1/feedback", userC, "", map[string]any{
		"session_id":   sess.ID,
		"bvid":         "BV1Collab123",
		"segment_uuid": claimResp.SegmentUUID,
		"game_id":      g1.ID,
		"category":     "wrong_game",
		"message":      "这不是杀戮尖塔，是小丑牌！",
		"nickname":     "纠错观众C",
	})
	if wFb.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating feedback, got %d: %s", wFb.Code, wFb.Body.String())
	}
	var fbResp struct {
		Feedback model.FeedbackReport `json:"feedback"`
	}
	_ = json.Unmarshal(wFb.Body.Bytes(), &fbResp)

	wTasks2 := doReq(pubRouter, http.MethodGet, "/api/v1/collab/tasks?tab=wrong_game", userC, "", nil)
	var tasksResp2 struct {
		Items  []CollabTaskItem `json:"items"`
		Counts collabPoolCounts `json:"counts"`
	}
	_ = json.Unmarshal(wTasks2.Body.Bytes(), &tasksResp2)
	if tasksResp2.Counts.WrongGame != 1 || len(tasksResp2.Items) != 1 {
		t.Fatalf("expected 1 wrong_game task, got counts=%+v", tasksResp2.Counts)
	}

	// 5. 普通用户 userA 在协作广场一键提议修正为小丑牌 -> 创建竞争切片，不强删 userB 的原切片
	wProp := doReq(pubRouter, http.MethodPost, fmt.Sprintf("/api/v1/feedback/%d/propose-fix", fbResp.Feedback.ID), userA, "", map[string]any{
		"game_id":  g2.ID,
		"nickname": "协作者A",
	})
	if wProp.Code != http.StatusOK {
		t.Fatalf("expected 200 propose-fix, got %d: %s", wProp.Code, wProp.Body.String())
	}
	var propResp struct {
		AutoResolved bool   `json:"auto_resolved"`
		Status       string `json:"status"`
		SegmentUUID  string `json:"segment_uuid"`
	}
	_ = json.Unmarshal(wProp.Body.Bytes(), &propResp)
	if propResp.AutoResolved || propResp.Status != "proposed" {
		t.Fatalf("expected Lv.0 competing proposal to wait for verification, got %+v", propResp)
	}

	// 提议人 userA 不能自己确认结单 -> 403
	wSelfConf := doReq(pubRouter, http.MethodPost, fmt.Sprintf("/api/v1/feedback/%d/confirm-resolved", fbResp.Feedback.ID), userA, "", nil)
	if wSelfConf.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when proposer tries to confirm own fix, got %d", wSelfConf.Code)
	}

	// 原报错者 userC 确认已修好 -> 200 OK 且结单
	wConf := doReq(pubRouter, http.MethodPost, fmt.Sprintf("/api/v1/feedback/%d/confirm-resolved", fbResp.Feedback.ID), userC, "", nil)
	if wConf.Code != http.StatusOK {
		t.Fatalf("expected 200 when reporter confirms fix, got %d: %s", wConf.Code, wConf.Body.String())
	}

	// 6. 原提交者 userB 将自己未锁定的切片打回帮认池 -> 200 OK
	wRet := doReq(pubRouter, http.MethodPost, "/api/v1/segments/"+claimResp.SegmentUUID+"/return-to-identify", userB, "", map[string]any{
		"clue_note": "确实拿不准，打回求大佬认",
	})
	if wRet.Code != http.StatusOK {
		t.Fatalf("expected 200 when owner returns unlocked segment, got %d: %s", wRet.Code, wRet.Body.String())
	}
	var retResp struct {
		Request model.UnconfirmedRequest `json:"request"`
	}
	_ = json.Unmarshal(wRet.Body.Bytes(), &retResp)
	if retResp.Request.SourceKind != "returned" {
		t.Fatalf("expected source_kind=returned, got %q", retResp.Request.SourceKind)
	}

	// 7. 公网端口严禁暴露 admin 审核/驳回路由 -> 404；管理端口带 token -> 200
	wPubAdm := doReq(pubRouter, http.MethodGet, "/api/v1/admin/unconfirmed-requests", "", "test-admin-token", nil)
	if wPubAdm.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on public router for admin unconfirmed-requests, got %d", wPubAdm.Code)
	}
	wAdmList := doReq(adminRouter, http.MethodGet, "/api/v1/admin/unconfirmed-requests?status=open", "", "test-admin-token", nil)
	if wAdmList.Code != http.StatusOK {
		t.Fatalf("expected 200 on admin unconfirmed-requests, got %d: %s", wAdmList.Code, wAdmList.Body.String())
	}
	wAdmDis := doReq(adminRouter, http.MethodPost, fmt.Sprintf("/api/v1/admin/unconfirmed-requests/%d/dismiss", retResp.Request.ID), "", "test-admin-token", nil)
	if wAdmDis.Code != http.StatusOK {
		t.Fatalf("expected 200 dismissing community request, got %d: %s", wAdmDis.Code, wAdmDis.Body.String())
	}
}
