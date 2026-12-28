package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"

	"github.com/gin-gonic/gin"
)

func TestSiteInfoOnlySharesTitleFilters(t *testing.T) {
	s, _, _, _ := setupCollabTestServer(t)
	rules := config.TitleRulesConfig{IncludeRegex: "回放", ExcludeRegex: "切片", VariantCleanRegex: "纯净", TitleCleanRegex: "^前缀"}
	s.cfg.ApplySourcesConfig(config.SourcesConfig{
		OfficialTitleRules: rules,
		BackupSources:      []config.BackupSourceConfig{{MID: 7, TitleRules: rules}},
	})
	w := httptest.NewRecorder()
	s.RouterWithMode(false).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/site/info", nil))
	var got config.SourcesConfig
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 || len(got.BackupSources) != 1 {
		t.Fatalf("invalid site response: status=%d, err=%v", w.Code, err)
	}
	if got.OfficialTitleRules != rules.FilterOnly() || got.BackupSources[0].TitleRules != rules.FilterOnly() {
		t.Fatal("public sources must only include title filters")
	}
	if s.cfg.TitleRulesForVideo(model.SourceThirdParty, 7) != rules {
		t.Fatal("site info changed the configured rules")
	}
}

func TestPreviewRecordingVariants(t *testing.T) {
	s, db := setupDataAuditTestServer(t)
	sess := model.StreamSession{StreamDate: "2026-12-27", Title: "录像"}
	if err := db.Create(&sess).Error; err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct{ bv, title, part string }{
		{"clean", "【直播录像】（无弹幕纯净流）261227", "261227_172424_121_没看弹幕不吵架"},
		{"marked", "回放", "08月05日18点35分-玩游戏（带弹幕版）"},
		{"room", "没看弹幕不吵架", "没看弹幕不吵架"},
	} {
		v := model.Video{SessionID: sess.ID, BVID: tc.bv, OwnerMID: 7, SourceType: model.SourceThirdParty, Title: tc.title, Duration: 1800}
		if err := db.Create(&v).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&model.VideoPart{VideoID: v.ID, CID: int64(i + 1), Page: 1, PartTitle: tc.part}).Error; err != nil {
			t.Fatal(err)
		}
	}
	router := gin.New()
	router.POST("/preview", s.handleAdminPreviewTitleRules)
	for _, tc := range []struct {
		rules config.TitleRulesConfig
		want  map[string]string
	}{
		{config.TitleRulesConfig{}, map[string]string{"clean": "clean", "marked": "danmaku", "room": "clean"}},
		{config.TitleRulesConfig{VariantCleanRegex: "^回放$", VariantDanmakuRegex: "^没看弹幕"}, map[string]string{"clean": "clean", "marked": "clean", "room": "danmaku"}},
	} {
		body, err := json.Marshal(previewTitleRulesRequest{MID: 7, VariantMode: "default_clean", SampleMode: "local", TitleRules: tc.rules})
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/preview", bytes.NewReader(body)))
		var got struct {
			Items []previewTitleRuleItem `json:"items"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 || len(got.Items) != len(tc.want) {
			t.Fatalf("unexpected response: %d %s", w.Code, w.Body.String())
		}
		for _, it := range got.Items {
			if it.EffectiveVariant != tc.want[it.BVID] {
				t.Errorf("%s: got %s, want %s", it.BVID, it.EffectiveVariant, tc.want[it.BVID])
			}
		}
	}
}
