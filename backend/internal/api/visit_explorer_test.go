package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/observability"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func TestVisitContextAndExplorer(t *testing.T) {
	s := visitTestServer(t)
	public, admin := s.RouterWithMode(false), s.RouterWithMode(true)
	var video model.Video
	if err := s.db.Where("bvid=?", "BV1234567802").First(&video).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&model.VideoPart{VideoID: video.ID, BVID: video.BVID, CID: 77, Page: 2, Duration: 120}).Error; err != nil {
		t.Fatal(err)
	}
	key := uuid.NewString()
	common := `"visit_id":"` + key + `","device":"mobile",`
	page := visitPayload(common + `"event_kind":"page_view","entry":"games"`)
	jump := visitPayload(common + `"event_kind":"version_select","entry":"game_modal","origin_game_id":9001,"session_id":51,"variant":"clean","action":"select","bvid":"BV1234567802","part":2,"start_sec":0`)
	postVisit(t, public, page, nil, 204)
	postVisit(t, public, visitPayload(common+`"event_kind":"game_open","entry":"game_modal","game_id":9001`), nil, 204)
	postVisit(t, public, jump, nil, 204)
	postVisit(t, public, jump, nil, 204)
	for _, body := range []string{
		strings.Replace(page, "games", "admin", 1), strings.Replace(page, key, "account", 1), strings.Replace(page, "mobile", "ua", 1),
		strings.Replace(jump, "game_modal", "videos", 1), strings.Replace(jump, "9001", "9999", 1), strings.Replace(jump, "7802", "7801", 1),
		strings.Replace(jump, `"part":2`, `"part":5`, 1), strings.Replace(jump, `"start_sec":0`, `"start_sec":121`, 1),
		strings.Replace(jump, `"select"`, `"resume"`, 1), visitPayload(`"event_kind":"page_view","entry":"games","search":"private"`),
	} {
		postVisit(t, public, body, nil, 400)
	}
	o := monitorRead[observability.VisitOverview](t, admin, "visits")
	if o.Summary.PageViews != 1 || o.Summary.ReplayOpens != 1 || o.Audience.Visits != 1 || o.Audience.OpenedPairs != 1 || len(o.Audience.Devices) != 1 || o.Audience.Devices[0].Value != "mobile" {
		t.Fatal(o.Audience)
	}
	paths := monitorRead[observability.VisitPage[observability.VisitPath]](t, admin, "visits/paths")
	if len(paths.Items) != 1 || paths.Items[0].Games != 1 || paths.Items[0].PageViews != 1 || paths.Items[0].ReplayOpens != 1 || len(paths.Items[0].VisitKey) != 32 {
		t.Fatal(paths)
	}
	path := monitorRead[observability.VisitPage[observability.VisitDetail]](t, admin, "visits/events?visit_key="+paths.Items[0].VisitKey)
	if len(path.Items) != 3 || path.Items[0].OccurredMS > path.Items[2].OccurredMS {
		t.Fatal(path)
	}
	detail := monitorRead[observability.VisitPage[observability.VisitDetail]](t, admin, "visits/events?game_id=9001&session_id=51&device=mobile&variant=clean&action=select&entry=game_modal&event_kind=version_select&bvid=BV1234567802&q="+url.QueryEscape("测试游戏"))
	if len(detail.Items) != 1 {
		t.Fatal(detail)
	}
	r := detail.Items[0]
	if r.Part != 2 || r.StartSec == nil || *r.StartSec != 0 || r.Name != "测试游戏" || r.Title != "多版本回放" || r.BVID != video.BVID {
		t.Fatal(r)
	}
	for _, term := range []string{"%", "_", "未找到"} {
		res := monitorRead[observability.VisitPage[observability.VisitDetail]](t, admin, "visits/events?q="+url.QueryEscape(term))
		if len(res.Items) > 0 {
			t.Fatal(term, res)
		}
	}
	first := monitorRead[observability.VisitPage[observability.VisitDetail]](t, admin, "visits/events?limit=2")
	if len(first.Items) != 2 || !first.HasMore {
		t.Fatal(first)
	}
	second := monitorRead[observability.VisitPage[observability.VisitDetail]](t, admin, fmt.Sprintf("visits/events?limit=2&offset=2&as_of_ms=%d", first.AsOfMS))
	if len(second.Items) != 1 || second.HasMore || second.Items[0].EventKind == first.Items[0].EventKind || second.Items[0].EventKind == first.Items[1].EventKind {
		t.Fatal(second)
	}
	for _, group := range []string{"games", "sessions", "sources"} {
		for _, window := range []string{"1h", "30d", "90d"} {
			ranks := monitorRead[observability.VisitPage[observability.VisitRank]](t, admin, "visits/rankings?group="+group+"&range="+window)
			if len(ranks.Items) != 1 || ranks.Items[0].Count != 1 || ranks.Items[0].LastMS == 0 || (group != "games" && ranks.Items[0].Clean != 1) || (group == "sources" && ranks.Items[0].BVID != video.BVID) {
				t.Fatal(group, window, ranks)
			}
		}
	}
	history := monitorRead[observability.VisitHistory](t, admin, "visits/history")
	if history.Today != o.Summary {
		t.Fatal(history)
	}
	for _, endpoint := range []string{"visits/events", "visits/paths", "visits/rankings", "visits/history"} {
		if w := monitorHTTP(public, "GET", monitorPath+endpoint, "", true); w.Code != 404 {
			t.Fatal(endpoint, w.Code)
		}
		if w := monitorHTTP(admin, "GET", monitorPath+endpoint, "", false); w.Code != 401 {
			t.Fatal(endpoint, w.Code)
		}
		raw := monitorHTTP(admin, "GET", monitorPath+endpoint, "", true).Body.String()
		if strings.Contains(raw, key) || strings.Contains(raw, "event_id") || strings.Contains(raw, "client_tag") {
			t.Fatal(endpoint, "unexpected identifiers")
		}
	}
	for _, query := range []string{"events?range=90d", "events?limit=201", "paths?offset=-1", "events?game_id=bad", "events?entry=admin", "events?date=2026-02-30", "events?visit_key=abc", "rankings?group=other", "events?as_of_ms=0"} {
		if w := monitorHTTP(admin, "GET", monitorPath+"visits/"+query, "", true); w.Code != 400 {
			t.Fatal(query, w.Code)
		}
	}
}

func TestRequestPurposeAndNames(t *testing.T) {
	s := visitTestServer(t)
	public, admin := s.RouterWithMode(false), s.RouterWithMode(true)
	for _, purpose := range []string{"init", "poll", "prefetch", "private-secret-example"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/games/9001", nil)
		req.Header.Set("X-Lyco-Purpose", purpose)
		w := httptest.NewRecorder()
		public.ServeHTTP(w, req)
	}
	all := monitorRead[observability.Page[observability.RequestRecord]](t, admin, "requests")
	if len(all.Items) != 4 || all.Items[2].Purpose != "prefetch" || all.Items[2].TargetName != "测试游戏" {
		t.Fatal(all)
	}
	filtered := monitorRead[observability.Page[observability.RequestRecord]](t, admin, "requests?hide_auto=1&limit=1")
	if len(filtered.Items) != 1 || filtered.Items[0].Purpose != "" || filtered.Items[0].TargetName != "测试游戏" {
		t.Fatal(filtered)
	}
	o := monitorRead[observability.VisitOverview](t, admin, "visits")
	if o.Summary.GameOpens != 0 {
		t.Fatal("http counted as opening")
	}
}

func TestVisitDateFilter(t *testing.T) {
	now := time.Now().In(visitZone)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, visitZone).AddDate(0, 0, -1)
	s := visitTestServer(t)
	admin := s.RouterWithMode(true)
	for _, d := range []int64{-1, 0, 86399999, 86400000} {
		if err := observability.AddVisit(t.Context(), s.db, observability.VisitEvent{EventID: fmt.Sprint(d), OccurredMS: start.UnixMilli() + d, EventKind: "page_view", Entry: "games"}); err != nil {
			t.Fatal(err)
		}
	}
	events := monitorRead[observability.VisitPage[observability.VisitDetail]](t, admin, "visits/events?date="+start.Format(time.DateOnly))
	if len(events.Items) != 2 || events.Items[1].OccurredMS != start.UnixMilli() {
		t.Fatal(events)
	}
}

func TestVisitPathIncludesFirstPartialHour(t *testing.T) {
	now := time.Date(2026, 12, 29, 7, 15, 0, 0, visitZone)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/?visit_key="+strings.Repeat("a", 32)+"&range=7d", nil)
	f, _, ok := parseVisitQuery(c, now, false)
	if !ok || f.StartMS != now.Add(-7*24*time.Hour).UnixMilli()+1 || f.EndMS != now.UnixMilli() {
		t.Fatal(f)
	}
}
