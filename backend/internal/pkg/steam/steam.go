package steam

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"biliup-clip/backend/internal/observability"
)

var reSteamSearchRow = regexp.MustCompile(`(?s)data-ds-appid="(\d+)".*?<span class="title">(.*?)</span>`)

// builtinCNToEN 常见 Steam 英文名锁中文译名的热门游戏快速直达字典（0 网络延迟兜底）
var builtinCNToEN = map[string]string{
	"杀戮尖塔":     "Slay the Spire",
	"杀戮尖塔2":    "Slay the Spire 2",
	"塔塔":       "Slay the Spire",
	"以撒的结合":    "The Binding of Isaac: Rebirth",
	"以撒":       "The Binding of Isaac: Rebirth",
	"流放之路：降临":  "Path of Exile 2",
	"流放之路2":    "Path of Exile 2",
	"流放之路":     "Path of Exile",
	"蔚蓝":       "Celeste",
	"小丑牌":      "Balatro",
	"空洞骑士":     "Hollow Knight",
	"丝之歌":      "Hollow Knight: Silksong",
	"星露谷":      "Stardew Valley",
	"星露谷物语":    "Stardew Valley",
	"怪物猎人：荒野":  "Monster Hunter Wilds",
	"怪猎荒野":     "Monster Hunter Wilds",
	"怪物猎人：世界":  "Monster Hunter: World",
	"老头环":      "ELDEN RING",
	"法环":       "ELDEN RING",
	"黑夜君临":     "ELDEN RING NIGHTREIGN",
	"风暴之城":     "Against the Storm",
	"英灵神殿":     "Valheim",
	"脑叶公司":     "Lobotomy Corporation",
	"边狱巴士":     "Limbus Company",
	"废墟图书馆":    "Library Of Ruina",
	"哈迪斯":      "Hades",
	"哈迪斯2":     "Hades II",
	"泰拉瑞亚":     "Terraria",
	"饥荒":       "Don't Starve Together",
	"雨中冒险2":    "Risk of Rain 2",
	"死亡细胞":     "Dead Cells",
	"吸血鬼幸存者":   "Vampire Survivors",
	"博德之门3":    "Baldur's Gate 3",
	"赛博朋克2077": "Cyberpunk 2077",
	"只狼":       "Sekiro: Shadows Die Twice",
	"黑暗之魂3":    "DARK SOULS III",
	"黑魂3":      "DARK SOULS III",
	"双人成行":     "It Takes Two",
	"双影奇境":     "Split Fiction",
	"致命公司":     "Lethal Company",
	"动物井":      "ANIMAL WELL",
	"潜水员戴夫":    "DAVE THE DIVER",
	"缺氧":       "Oxygen Not Included",
	"环世界":      "RimWorld",
	"边缘世界":     "RimWorld",
	"异星工厂":     "Factorio",
	"戴森球计划":    "Dyson Sphere Program",
	"文明6":      "Sid Meier's Civilization VI",
	"文明7":      "Sid Meier's Civilization VII",
	"女神异闻录5":   "Persona 5 Royal",
	"p5r":      "Persona 5 Royal",
	"p3r":      "Persona 3 Reload",
	"p4g":      "Persona 4 Golden",
}

type SearchResultItem struct {
	AppID       int64  `json:"appid"`
	Name        string `json:"name"`
	NameCN      string `json:"name_cn,omitempty"`
	HeaderImage string `json:"header_image"`
}

type AppDetails struct {
	AppID       int64
	Name        string
	NameEN      string
	HeaderImage string
	Genres      []string
	ReleaseDate string
}

// SearchStore 增强版 Steam 中文检索：
// 并行组合 [Steam 原生 storesearch] + [Steam 全量 search/results (HK区支持跨区游戏)] + [中文译名 -> Bangumi/内置字典转英文原名反查 Steam]
// 彻底解决《杀戮尖塔》《以撒的结合》《流放之路：降临》《蔚蓝》《小丑牌》等中文名在 Steam 接口搜出空结果的问题！
// 优化：内置 TTL 缓存 + 原词与 Bangumi 英文翻译并发执行 + 4.5s 总体上限，不再被慢接口串行拖死。
func (c *Client) SearchStore(ctx context.Context, term string) ([]SearchResultItem, error) {
	term = strings.TrimSpace(term)
	if term == "" {
		return nil, nil
	}

	cacheKey := strings.ToLower(term)
	if items, ok := c.steamCache.Get(cacheKey); ok {
		return items, nil
	}

	searchCtx, cancel := context.WithTimeout(ctx, 4500*time.Millisecond)
	defer cancel()

	type queryJob struct {
		q      string
		cnHint string
		weight int // 权重越小排序越靠前
	}

	baseJobs := []queryJob{{q: term, weight: 2}}
	lowerTerm := strings.ToLower(term)
	hasBuiltinEN := false
	if en, ok := builtinCNToEN[lowerTerm]; ok {
		baseJobs = append([]queryJob{{q: en, cnHint: term, weight: 0}}, baseJobs...)
		hasBuiltinEN = true
	} else if en, ok := builtinCNToEN[term]; ok {
		baseJobs = append([]queryJob{{q: en, cnHint: term, weight: 0}}, baseJobs...)
		hasBuiltinEN = true
	}

	if latin := extractMixedLatin(term); latin != "" {
		baseJobs = append([]queryJob{{q: latin, cnHint: term, weight: 1}}, baseJobs...)
	}

	type weightedItem struct {
		item   SearchResultItem
		weight int
	}

	var incomplete atomic.Bool
	var mu sync.Mutex
	var wg sync.WaitGroup
	collected := make([]weightedItem, 0, 20)

	runJob := func(targetWG *sync.WaitGroup, jb queryJob) {
		// 并发查询 CN 区（优先命中简中译名如《舒舒服服小岛时光》）与 US 区（兼容锁国区 / 英文原名）
		for _, cc := range []string{"CN", "US"} {
			cc := cc
			ccPenalty := 0
			if cc == "US" {
				ccPenalty = 3
			}
			targetWG.Add(1)
			go func() {
				defer targetWG.Done()
				items, err := c.rawStoreSearchAPI(searchCtx, jb.q, cc)
				if err != nil {
					incomplete.Store(true)
					return
				}
				if len(items) > 0 {
					mu.Lock()
					for idx, it := range items {
						if jb.cnHint != "" && !containsChinese(it.Name) {
							it.NameCN = jb.cnHint
							it.Name = fmt.Sprintf("%s (%s)", jb.cnHint, it.Name)
						}
						collected = append(collected, weightedItem{item: it, weight: jb.weight*10 + ccPenalty + idx})
					}
					mu.Unlock()
				}
			}()
		}

		// 免代理第三方 Steam 公开镜像库 CheapShark（英文词或经 Bangumi 译出英文原名时可零代理直连兜底）
		if !containsChinese(jb.q) {
			targetWG.Add(1)
			go func() {
				defer targetWG.Done()
				items, err := c.searchCheapSharkMirror(searchCtx, jb.q)
				if err != nil {
					incomplete.Store(true)
					return
				}
				if len(items) > 0 {
					mu.Lock()
					for idx, it := range items {
						if jb.cnHint != "" && !containsChinese(it.Name) {
							it.NameCN = jb.cnHint
							it.Name = fmt.Sprintf("%s (%s)", jb.cnHint, it.Name)
						}
						collected = append(collected, weightedItem{item: it, weight: 30 + jb.weight*10 + idx})
					}
					mu.Unlock()
				}
			}()
		}
	}

	// 1) 立即并发启动原词 / 内置英译词检索（0ms 启动，不再串行干等 Bangumi！）
	for _, jb := range baseJobs {
		runJob(&wg, jb)
	}

	// 2) 若包含中文且未命中内置高速字典，独立并发查 Bangumi 英文原名再补查 Steam/CheapShark
	if containsChinese(term) && !hasBuiltinEN {
		wg.Add(1)
		go func() {
			defer wg.Done()
			bgmPairs := c.lookupBangumiEnglishTitles(searchCtx, term)
			if bgmPairs == nil || searchCtx.Err() != nil {
				incomplete.Store(true)
			}
			if len(bgmPairs) == 0 || searchCtx.Err() != nil {
				return
			}
			var subWG sync.WaitGroup
			for i, pair := range bgmPairs {
				if i >= 2 {
					break
				}
				runJob(&subWG, queryJob{
					q:      pair.en,
					cnHint: pair.cn,
					weight: 1 + i,
				})
			}
			subWG.Wait()
		}()
	}

	// 3) 同时补一路 Steam 商店 HTML 搜索结果解析（能搜到锁国区或仅描述中含该中文词的独立游戏，如《逃离鸭科夫》）
	wg.Add(1)
	go func() {
		defer wg.Done()
		items, err := c.rawSearchResultsHTML(searchCtx, term)
		if err != nil {
			incomplete.Store(true)
			return
		}
		if len(items) > 0 {
			mu.Lock()
			for idx, it := range items {
				collected = append(collected, weightedItem{item: it, weight: 25 + idx})
			}
			mu.Unlock()
		}
	}()

	wg.Wait()

	// 按权重排序并按 AppID 去重
	sort.SliceStable(collected, func(i, j int) bool {
		return collected[i].weight < collected[j].weight
	})

	seen := make(map[int64]bool)
	out := make([]SearchResultItem, 0, 16)
	for _, w := range collected {
		if seen[w.item.AppID] {
			continue
		}
		seen[w.item.AppID] = true
		out = append(out, w.item)
		if len(out) >= 16 {
			break
		}
	}
	if incomplete.Load() {
		return out, fmt.Errorf("incomplete Steam search")
	}
	if len(out) > 0 {
		c.steamCache.Set(cacheKey, out, 3*time.Minute)
	}
	return out, nil
}

func (c *Client) rawStoreSearchAPI(ctx context.Context, term, cc string) ([]SearchResultItem, error) {
	u := fmt.Sprintf("%s/api/storesearch/?term=%s&l=schinese&cc=%s", c.endpoints.steamStoreBase, url.QueryEscape(term), cc)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUA)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")

	resp, err := observability.Do(c.httpClient, req, observability.ProviderSteam, "store_search")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("search status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Items []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		observability.MarkProviderError(resp)
		return nil, err
	}

	if parsed.Items == nil {
		observability.MarkProviderError(resp)
		return nil, fmt.Errorf("missing Steam items")
	}
	out := make([]SearchResultItem, 0, len(parsed.Items))
	for _, it := range parsed.Items {
		if it.ID <= 0 {
			continue
		}
		out = append(out, SearchResultItem{
			AppID:       it.ID,
			Name:        it.Name,
			HeaderImage: HeaderURL(it.ID),
		})
	}
	return out, nil
}

func (c *Client) rawSearchResultsHTML(ctx context.Context, term string) ([]SearchResultItem, error) {
	u := fmt.Sprintf("%s/search/results/?term=%s&start=0&count=8&infinite=1&l=schinese&cc=HK", c.endpoints.steamStoreBase, url.QueryEscape(term))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUA)

	resp, err := observability.Do(c.httpClient, req, observability.ProviderSteam, "search_html")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("search status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}

	var parsed struct {
		ResultsHTML *string `json:"results_html"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		observability.MarkProviderError(resp)
		return nil, err
	}

	if parsed.ResultsHTML == nil {
		observability.MarkProviderError(resp)
		return nil, fmt.Errorf("missing Steam results")
	}
	matches := reSteamSearchRow.FindAllStringSubmatch(*parsed.ResultsHTML, 8)
	out := make([]SearchResultItem, 0, len(matches))
	for _, m := range matches {
		// data-ds-appid 可能是逗号分隔的 bundle，取第一个正整数
		firstID := strings.Split(m[1], ",")[0]
		appID, err := strconv.ParseInt(strings.TrimSpace(firstID), 10, 64)
		if err != nil || appID <= 0 {
			continue
		}
		title := strings.TrimSpace(m[2])
		out = append(out, SearchResultItem{
			AppID:       appID,
			Name:        title,
			HeaderImage: HeaderURL(appID),
		})
	}
	return out, nil
}

// searchCheapSharkMirror 免代理第三方 Steam 折扣/元数据开放镜像（全球直连，Steam Store 不可达时自动兜底）
func (c *Client) searchCheapSharkMirror(ctx context.Context, term string) ([]SearchResultItem, error) {
	ctx = observability.WithOperation(ctx, observability.ProviderCheapShark, "search")
	mCtx, cancel := context.WithTimeout(ctx, 3000*time.Millisecond)
	defer cancel()

	u := fmt.Sprintf("%s/api/1.0/games?title=%s&limit=8", c.endpoints.cheapSharkBase, url.QueryEscape(term))
	req, err := http.NewRequestWithContext(mCtx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", mirrorUA)

	resp, err := observability.Do(c.directClient, req, observability.ProviderCheapShark, "search")
	if err != nil {
		resp, err = observability.Do(c.httpClient, req, observability.ProviderCheapShark, "search")
		if err != nil {
			return nil, err
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("search status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	if err != nil {
		return nil, err
	}

	var rows []struct {
		SteamAppID string `json:"steamAppID"`
		External   string `json:"external"`
		Thumb      string `json:"thumb"`
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		observability.MarkProviderError(resp)
		return nil, err
	}

	out := make([]SearchResultItem, 0, len(rows))
	for _, r := range rows {
		id, err := strconv.ParseInt(strings.TrimSpace(r.SteamAppID), 10, 64)
		if err != nil || id <= 0 || strings.TrimSpace(r.External) == "" {
			continue
		}
		out = append(out, SearchResultItem{
			AppID:       id,
			Name:        strings.TrimSpace(r.External),
			HeaderImage: HeaderURL(id),
		})
	}
	return out, nil
}

// getAppDetailsFromSteamCMDMirror 第三方公开 SteamCMD 元数据镜像（api.steamcmd.net，国内免代理直连且自带简中译名与封面 hash）
func (c *Client) getAppDetailsFromSteamCMDMirror(ctx context.Context, appID int64) (*AppDetails, error) {
	ctx = observability.WithOperation(ctx, observability.ProviderSteamCMD, "app_details")
	mCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	key := strconv.FormatInt(appID, 10)
	u := fmt.Sprintf("%s/v1/info/%s", c.endpoints.steamCMDBase, key)
	req, err := http.NewRequestWithContext(mCtx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", mirrorUA)

	resp, err := observability.Do(c.directClient, req, observability.ProviderSteamCMD, "app_details")
	if err != nil {
		resp, err = observability.Do(c.httpClient, req, observability.ProviderSteamCMD, "app_details")
		if err != nil {
			return nil, err
		}
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Status string `json:"status"`
		Data   map[string]struct {
			Common struct {
				Name             string            `json:"name"`
				NameLocalized    map[string]string `json:"name_localized"`
				SteamReleaseDate string            `json:"steam_release_date"`
				HeaderImage      map[string]string `json:"header_image"`
			} `json:"common"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		observability.MarkProviderError(resp)
		return nil, err
	}
	entry, ok := parsed.Data[key]
	if !ok || (entry.Common.Name == "" && len(entry.Common.NameLocalized) == 0) {
		observability.MarkProviderError(resp)
		return nil, fmt.Errorf("steamcmd mirror: app %d not found", appID)
	}

	cnName := strings.TrimSpace(entry.Common.NameLocalized["schinese"])
	if cnName == "" {
		cnName = strings.TrimSpace(entry.Common.NameLocalized["tchinese"])
	}
	enName := strings.TrimSpace(entry.Common.Name)
	displayName := cnName
	if displayName == "" {
		displayName = enName
	}

	img := HeaderURL(appID)
	if h := strings.TrimSpace(entry.Common.HeaderImage["schinese"]); h != "" {
		img = fmt.Sprintf("https://shared.akamai.steamstatic.com/store_item_assets/steam/apps/%d/%s", appID, h)
	} else if h := strings.TrimSpace(entry.Common.HeaderImage["english"]); h != "" {
		img = fmt.Sprintf("https://shared.akamai.steamstatic.com/store_item_assets/steam/apps/%d/%s", appID, h)
	}

	relDate := ""
	if ts, err := strconv.ParseInt(strings.TrimSpace(entry.Common.SteamReleaseDate), 10, 64); err == nil && ts > 0 {
		relDate = time.Unix(ts, 0).Format("2006-01-02")
	}

	return &AppDetails{
		AppID:       appID,
		Name:        displayName,
		NameEN:      enName,
		HeaderImage: img,
		ReleaseDate: relDate,
	}, nil
}

func (c *Client) getAppDetailsFromStore(ctx context.Context, appID int64, cc string) (*AppDetails, error) {
	key := strconv.FormatInt(appID, 10)
	u := fmt.Sprintf("%s/api/appdetails?appids=%s&l=schinese&cc=%s", c.endpoints.steamStoreBase, key, cc)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUA)
	resp, err := observability.Do(c.httpClient, req, observability.ProviderSteam, "app_details")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 5*1024*1024))
	if err != nil {
		return nil, err
	}

	var raw map[string]struct {
		Success bool `json:"success"`
		Data    struct {
			Name        string `json:"name"`
			HeaderImage string `json:"header_image"`
			Genres      []struct {
				Description string `json:"description"`
			} `json:"genres"`
			ReleaseDate struct {
				Date string `json:"date"`
			} `json:"release_date"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		observability.MarkProviderError(resp)
		return nil, err
	}

	entry, ok := raw[key]
	if !ok || !entry.Success {
		observability.MarkProviderError(resp)
		return nil, fmt.Errorf("steam app %d not found in %s", appID, cc)
	}

	genres := make([]string, 0, len(entry.Data.Genres))
	for _, g := range entry.Data.Genres {
		if g.Description != "" {
			genres = append(genres, g.Description)
		}
	}

	img := entry.Data.HeaderImage
	if img == "" {
		img = HeaderURL(appID)
	}

	return &AppDetails{
		AppID:       appID,
		Name:        entry.Data.Name,
		HeaderImage: img,
		Genres:      genres,
		ReleaseDate: entry.Data.ReleaseDate.Date,
	}, nil
}

func (c *Client) GetAppDetails(ctx context.Context, appID int64) (*AppDetails, error) {
	ctx = observability.WithOperation(ctx, observability.ProviderSteam, "app_details")
	// 1) 优先直查 Steam Store (CN 优先获取简中名，HK 兜底跨区/锁国区游戏)
	if d, err := c.getAppDetailsFromStore(ctx, appID, "CN"); err == nil {
		return d, nil
	}
	if d, err := c.getAppDetailsFromStore(ctx, appID, "HK"); err == nil {
		return d, nil
	}
	// 2) 当服务端无法访问 Steam Store 时，自动回退到免代理公开镜像 api.steamcmd.net（带简中译名与官方封面）
	return c.getAppDetailsFromSteamCMDMirror(ctx, appID)
}
