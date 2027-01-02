package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"biliup-clip/backend/internal/bootstrap"
	"biliup-clip/backend/internal/config"
)

func TestSourceRemarks(t *testing.T) {
	s, _, _, _ := setupCollabTestServer(t)
	admin, public := s.RouterWithMode(true), s.RouterWithMode(false)
	call := func(method, path string, body any, status int) config.SourcesConfig {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(data))
		router := public
		if strings.HasPrefix(path, "/api/v1/admin/") {
			router = admin
			req.Header.Set("X-Admin-Token", s.cfg.AdminToken)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s: status %d: %s", method, path, w.Code, w.Body.String())
		}
		var result config.SourcesConfig
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	const settings = "/api/v1/admin/sources/config"
	const site = "/api/v1/site/info"
	call(http.MethodGet, site, nil, 200) // 缓存修改前的站点信息
	payload := config.SourcesConfig{
		TargetUPMID: 1, TargetUPName: "主播", OfficialRemark: "  官方  ",
		BackupSources: []config.BackupSourceConfig{{
			MID: 2, Name: "原名", ShortName: "简称", Remark: "  旧录播  ", Archived: true,
		}},
	}
	check := func(got config.SourcesConfig, official, backup string) {
		t.Helper()
		if got.OfficialRemark != official || got.TargetUPName != "主播" || len(got.BackupSources) != 1 {
			t.Fatalf("unexpected sources: %+v", got)
		}
		if src := got.BackupSources[0]; src.Remark != backup || src.Name != "原名" || src.ShortName != "简称" || !src.Archived {
			t.Fatalf("unexpected backup source: %+v", src)
		}
	}
	check(call(http.MethodPatch, settings, payload, 200), "官方", "旧录播")
	check(call(http.MethodGet, settings, nil, 200), "官方", "旧录播")
	check(call(http.MethodGet, site, nil, 200), "官方", "旧录播")
	reloaded := &config.Config{}
	if err := bootstrap.LoadPersistedSourcesConfig(s.db, reloaded); err != nil {
		t.Fatal(err)
	}
	check(reloaded.SnapshotSourcesConfig(), "官方", "旧录播")

	payload.OfficialRemark = strings.Repeat("字", 21)
	call(http.MethodPatch, settings, payload, 400)
	payload.OfficialRemark = " "
	payload.BackupSources[0].Remark = strings.Repeat("字", 21)
	call(http.MethodPatch, settings, payload, 400)
	check(call(http.MethodGet, settings, nil, 200), "官方", "旧录播")

	payload.BackupSources[0].Remark = "　"
	check(call(http.MethodPatch, settings, payload, 200), "", "")
	check(call(http.MethodGet, site, nil, 200), "", "")
}
