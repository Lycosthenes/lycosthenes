package steam

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"biliup-clip/backend/internal/observability"
)

func TestTTLCacheExpirationAndBounds(t *testing.T) {
	now := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	cache := newTTLCache[string, int](2)
	cache.now = func() time.Time { return now }

	cache.Set("a", 1, 10*time.Second)
	cache.Set("b", 2, 20*time.Second)

	if v, ok := cache.Get("a"); !ok || v != 1 {
		t.Fatalf("expected hit for a=1, got %v %v", v, ok)
	}

	// Capacity full (2): setting "c" should evict soonest-expiring "a".
	cache.Set("c", 3, 30*time.Second)
	if cache.Len() != 2 {
		t.Fatalf("expected len 2, got %d", cache.Len())
	}
	if _, ok := cache.Get("a"); ok {
		t.Fatalf("expected soonest-expiring key a to be evicted")
	}
	if v, ok := cache.Get("b"); !ok || v != 2 {
		t.Fatalf("expected b=2 to remain, got %v %v", v, ok)
	}

	// Advance past b's expiry.
	now = now.Add(25 * time.Second)
	if _, ok := cache.Get("b"); ok {
		t.Fatalf("expected expired key b to miss")
	}
	if v, ok := cache.Get("c"); !ok || v != 3 {
		t.Fatalf("expected c=3 to still be valid, got %v %v", v, ok)
	}
}

func TestTTLCacheConcurrentAccess(t *testing.T) {
	cache := newTTLCache[int, int](64)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		g := g
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				k := (g*31 + i) % 100
				cache.Set(k, i, time.Minute)
				_, _ = cache.Get(k)
			}
		}()
	}
	wg.Wait()
	if cache.Len() > 64 {
		t.Fatalf("cache exceeded maxEntries: %d", cache.Len())
	}
}

type mockTransport struct{ handler http.HandlerFunc }

func (m mockTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	m.handler(w, req)
	resp := w.Result()
	resp.Request = req
	return resp, nil
}

func newMockClient(handler http.HandlerFunc) *Client {
	c := NewClient()
	c.httpClient.Transport = mockTransport{handler}
	c.directClient.Transport = mockTransport{handler}
	return c
}

func TestSearchStoreMergesSourcesAndCaches(t *testing.T) {
	var storeHits atomic.Int32
	client := newMockClient(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/storesearch/":
			storeHits.Add(1)
			term := r.URL.Query().Get("term")
			cc := r.URL.Query().Get("cc")
			if term == "Slay the Spire" && cc == "CN" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"items": []map[string]any{
						{"id": 646570, "name": "Slay the Spire"},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		case r.URL.Path == "/search/results/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results_html": `<a data-ds-appid="2868840"><span class="title">Slay the Spire 2</span></a>`,
			})
		case r.URL.Path == "/api/1.0/games":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"steamAppID": "646570", "external": "Slay the Spire"},
				{"steamAppID": "100001", "external": "Spire Mod"},
			})
		default:
			http.NotFound(w, r)
		}
	})

	items, err := client.SearchStore(context.Background(), "杀戮尖塔")
	if err != nil {
		t.Fatalf("SearchStore error: %v", err)
	}
	if len(items) < 2 {
		t.Fatalf("expected merged deduplicated items, got %+v", items)
	}
	if items[0].AppID != 646570 || !strings.Contains(items[0].Name, "杀戮尖塔") {
		t.Fatalf("expected builtin CN->EN hit first with CN hint, got %+v", items[0])
	}
	// Verify second call serves from cache without hitting storesearch again.
	before := storeHits.Load()
	cached, err := client.SearchStore(context.Background(), "杀戮尖塔")
	if err != nil || len(cached) != len(items) {
		t.Fatalf("expected cached result, got len=%d err=%v", len(cached), err)
	}
	if storeHits.Load() != before {
		t.Fatalf("expected cache hit with 0 new HTTP requests, got delta %d", storeHits.Load()-before)
	}
}

func TestGetAppDetailsFallsBackToSteamCMDMirror(t *testing.T) {
	client := newMockClient(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/appdetails":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"646570": map[string]any{"success": false},
			})
		case r.URL.Path == "/v1/info/646570":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "success",
				"data": map[string]any{
					"646570": map[string]any{
						"common": map[string]any{
							"name": "Slay the Spire",
							"name_localized": map[string]string{
								"schinese": "杀戮尖塔",
							},
							"steam_release_date": "1548201600",
							"header_image": map[string]string{
								"schinese": "header_schinese.jpg",
							},
						},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	})

	collector := observability.NewCollector(nil)
	details, err := client.GetAppDetails(observability.WithSink(t.Context(), collector), 646570)
	if err != nil {
		t.Fatalf("GetAppDetails error: %v", err)
	}
	calls := collector.Calls(nil, 10, nil).Items
	if len(calls) != 3 || calls[0].Provider != observability.ProviderSteam || calls[0].ErrorKind != observability.ErrorProvider ||
		calls[0].OperationID != calls[1].OperationID || calls[1].Attempt != 2 || calls[2].Attempt != 1 ||
		calls[2].Provider != observability.ProviderSteamCMD || calls[2].ErrorKind != "" {
		t.Fatalf("store fallback calls: %+v", calls)
	}
	if details.Name != "杀戮尖塔" || details.NameEN != "Slay the Spire" {
		t.Fatalf("unexpected details names: %+v", details)
	}
	if !strings.HasSuffix(details.HeaderImage, "/646570/header_schinese.jpg") {
		t.Fatalf("unexpected header image: %s", details.HeaderImage)
	}
	if details.ReleaseDate == "" {
		t.Fatalf("expected release date to be parsed from unix timestamp")
	}
}

func TestBangumiSearchAndSubjectParsing(t *testing.T) {
	client := newMockClient(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v0/search/subjects" && r.Method == http.MethodPost:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{
						"id":        424883,
						"name":      "The Legend of Zelda: Tears of the Kingdom",
						"name_cn":   "塞尔达传说 王国之泪",
						"date":      "2023-05-12",
						"meta_tags": []string{"AAVG", "NS"},
						"images":    map[string]string{"large": "http://lain.bgm.tv/pic/cover/l/zelda.jpg"},
					},
				},
			})
		case r.URL.Path == "/v0/subjects/424883":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":        424883,
				"name":      "The Legend of Zelda: Tears of the Kingdom",
				"name_cn":   "塞尔达传说 王国之泪",
				"date":      "2023-05-12",
				"meta_tags": []string{"AAVG"},
				"images":    map[string]string{"common": "http://lain.bgm.tv/pic/cover/c/zelda.jpg"},
				"infobox": []map[string]any{
					{"key": "平台", "value": []map[string]any{{"v": "Nintendo Switch"}}},
					{"key": "游戏类型", "value": "动作冒险 / 开放世界"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	})

	list := client.SearchBangumiGames(context.Background(), "塞尔达", "switch")
	if len(list) != 1 {
		t.Fatalf("expected 1 bangumi result, got %d", len(list))
	}
	if list[0].HeaderImage != "https://lain.bgm.tv/pic/cover/l/zelda.jpg" {
		t.Fatalf("expected https normalized image, got %s", list[0].HeaderImage)
	}
	if len(list[0].Platforms) == 0 || list[0].Platforms[0] != "Switch" {
		t.Fatalf("expected Switch platform first, got %+v", list[0].Platforms)
	}

	sub, err := client.GetBangumiSubject(context.Background(), 424883)
	if err != nil {
		t.Fatalf("GetBangumiSubject error: %v", err)
	}
	if sub.Name != "塞尔达传说 王国之泪" || len(sub.Platforms) == 0 || sub.Platforms[0] != "Switch" {
		t.Fatalf("unexpected subject: %+v", sub)
	}
	if len(sub.Genres) < 2 {
		t.Fatalf("expected genres parsed from meta_tags + infobox, got %+v", sub.Genres)
	}
}

func TestSearchModrinthModpacks(t *testing.T) {
	var hits atomic.Int32
	client := newMockClient(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/search" {
			hits.Add(1)
			fmt.Fprint(w, `{"hits":[{"project_id":"abc","slug":"rlcraft","title":"RLCraft","description":"Hardcore","icon_url":"https://cdn.modrinth.com/icon.png","downloads":12345}]}`)
			return
		}
		http.NotFound(w, r)
	})

	if res := client.SearchModrinthModpacks(context.Background(), "", false); res != nil {
		t.Fatalf("expected nil when empty term and allowBrowseEmpty=false")
	}

	res := client.SearchModrinthModpacks(context.Background(), "", true)
	if len(res) != 1 || res[0].Title != "RLCraft" {
		t.Fatalf("unexpected modrinth browse results: %+v", res)
	}
	// Second call hits cache.
	_ = client.SearchModrinthModpacks(context.Background(), "", true)
	if hits.Load() != 1 {
		t.Fatalf("expected 1 HTTP call due to cache, got %d", hits.Load())
	}
}

func TestPartialSearchRecovery(t *testing.T) {
	var recovered atomic.Bool
	client := newMockClient(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/storesearch/":
			if r.URL.Query().Get("cc") == "US" {
				if !recovered.Load() {
					w.WriteHeader(503)
				}
				fmt.Fprint(w, `{"items":[{"id":2,"name":"second"}]}`)
			} else {
				fmt.Fprint(w, `{"items":[{"id":1,"name":"first"}]}`)
			}
		case "/search/results/":
			fmt.Fprint(w, `{"results_html":""}`)
		case "/api/1.0/games":
			fmt.Fprint(w, "[]")
		case "/v2/search":
			if !recovered.Load() {
				w.WriteHeader(429)
			}
			fmt.Fprint(w, `{"hits":[]}`)
		default:
			if !recovered.Load() {
				w.WriteHeader(503)
			}
			fmt.Fprint(w, `{"data":[]}`)
		}
	})
	ctx := context.Background()
	for i, ok := range []bool{false, true} {
		recovered.Store(ok)
		items, err := client.SearchStore(ctx, "example")
		if (err == nil) != ok || len(items) != 1+i {
			t.Fatalf("recovered=%v items=%v err=%v", ok, items, err)
		}
		if _, complete := client.SearchBangumiGamesWithStatus(ctx, "example", "switch"); complete != ok {
			t.Fatal("wrong Bangumi status")
		}
		if (client.SearchModrinthModpacks(ctx, "example", false) != nil) != ok {
			t.Fatal("wrong Modrinth status")
		}
	}
}
