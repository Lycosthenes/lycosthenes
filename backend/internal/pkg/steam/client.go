package steam

import (
	"bytes"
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
	"time"
	"unicode"
)

const defaultUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"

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

type bgmCacheEntry struct {
	items []BangumiGameCandidate
	exp   time.Time
}

type steamSearchCacheEntry struct {
	items []SearchResultItem
	exp   time.Time
}

type bgmEnCacheEntry struct {
	pairs []cnEnPair
	exp   time.Time
}

type modrinthCacheEntry struct {
	items []ModrinthModpackCandidate
	exp   time.Time
}

type Client struct {
	httpClient    *http.Client
	directClient  *http.Client
	bgmCache      sync.Map // map[string]bgmCacheEntry
	steamCache    sync.Map // map[string]steamSearchCacheEntry
	bgmEnCache    sync.Map // map[string]bgmEnCacheEntry
	modrinthCache sync.Map // map[string]modrinthCacheEntry
}

func NewClient() *Client {
	return &Client{
		httpClient: &http.Client{Timeout: 6 * time.Second},
		directClient: &http.Client{
			Timeout: 6 * time.Second,
			Transport: &http.Transport{
				Proxy: nil,
			},
		},
	}
}

type SearchResultItem struct {
	AppID       int64  `json:"appid"`
	Name        string `json:"name"`
	NameCN      string `json:"name_cn,omitempty"`
	HeaderImage string `json:"header_image"`
}

func HeaderURL(appID int64) string {
	return fmt.Sprintf("https://shared.akamai.steamstatic.com/store_item_assets/steam/apps/%d/header.jpg", appID)
}

func containsChinese(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// extractMixedLatin 若输入如 "Celeste蔚蓝"，自动拆出其中的纯英文部分 "Celeste"
func extractMixedLatin(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == ' ' || r == ':') {
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if len(out) >= 3 && out != s {
		return out
	}
	return ""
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
	if v, ok := c.steamCache.Load(cacheKey); ok {
		entry := v.(steamSearchCacheEntry)
		if time.Now().Before(entry.exp) {
			return entry.items, nil
		}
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
				if err == nil && len(items) > 0 {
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
				if err == nil && len(items) > 0 {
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
		if err == nil && len(items) > 0 {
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
	if len(out) > 0 {
		c.steamCache.Store(cacheKey, steamSearchCacheEntry{
			items: out,
			exp:   time.Now().Add(3 * time.Minute),
		})
	}
	return out, nil
}

func (c *Client) rawStoreSearchAPI(ctx context.Context, term, cc string) ([]SearchResultItem, error) {
	u := fmt.Sprintf("https://store.steampowered.com/api/storesearch/?term=%s&l=schinese&cc=%s", url.QueryEscape(term), cc)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUA)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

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
		return nil, err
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
	u := fmt.Sprintf("https://store.steampowered.com/search/results/?term=%s&start=0&count=8&infinite=1&l=schinese&cc=HK", url.QueryEscape(term))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUA)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}

	var parsed struct {
		ResultsHTML string `json:"results_html"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}

	matches := reSteamSearchRow.FindAllStringSubmatch(parsed.ResultsHTML, 8)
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

type cnEnPair struct {
	cn string
	en string
}

// lookupBangumiEnglishTitles 借助 Bangumi (bgm.tv) 开放游戏条目库 (type=4) 把任意中文译名转换为英文原名
func (c *Client) lookupBangumiEnglishTitles(ctx context.Context, cnTerm string) []cnEnPair {
	key := strings.ToLower(strings.TrimSpace(cnTerm))
	if key == "" {
		return nil
	}
	if v, ok := c.bgmEnCache.Load(key); ok {
		entry := v.(bgmEnCacheEntry)
		if time.Now().Before(entry.exp) {
			return entry.pairs
		}
	}

	bgmCtx, cancel := context.WithTimeout(ctx, 2200*time.Millisecond)
	defer cancel()

	u := fmt.Sprintf("https://api.bgm.tv/search/subject/%s?type=4&responseGroup=small&max_results=3", url.PathEscape(cnTerm))
	req, err := http.NewRequestWithContext(bgmCtx, http.MethodGet, u, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "BiliUPVideoClip/1.0 (https://github.com/biliup-video-clip)")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	if err != nil {
		return nil
	}

	var parsed struct {
		List []struct {
			Name   string `json:"name"`
			NameCN string `json:"name_cn"`
		} `json:"list"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil
	}

	out := make([]cnEnPair, 0, 3)
	for _, it := range parsed.List {
		en := strings.TrimSpace(it.Name)
		cn := strings.TrimSpace(it.NameCN)
		if en == "" || en == cnTerm {
			continue
		}
		if cn == "" {
			cn = cnTerm
		}
		out = append(out, cnEnPair{cn: cn, en: en})
	}
	if len(out) > 0 {
		c.bgmEnCache.Store(key, bgmEnCacheEntry{pairs: out, exp: time.Now().Add(10 * time.Minute)})
	}
	return out
}

type AppDetails struct {
	AppID       int64
	Name        string
	NameEN      string
	HeaderImage string
	Genres      []string
	ReleaseDate string
}

// searchCheapSharkMirror 免代理第三方 Steam 折扣/元数据开放镜像（全球直连，Steam Store 不可达时自动兜底）
func (c *Client) searchCheapSharkMirror(ctx context.Context, term string) ([]SearchResultItem, error) {
	mCtx, cancel := context.WithTimeout(ctx, 3000*time.Millisecond)
	defer cancel()

	u := fmt.Sprintf("https://www.cheapshark.com/api/1.0/games?title=%s&limit=8", url.QueryEscape(term))
	req, err := http.NewRequestWithContext(mCtx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "BiliUPVideoClip/1.2")

	resp, err := c.directClient.Do(req)
	if err != nil {
		resp, err = c.httpClient.Do(req)
		if err != nil {
			return nil, err
		}
	}
	defer resp.Body.Close()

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
	mCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	key := strconv.FormatInt(appID, 10)
	u := fmt.Sprintf("https://api.steamcmd.net/v1/info/%s", key)
	req, err := http.NewRequestWithContext(mCtx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "BiliUPVideoClip/1.2")

	resp, err := c.directClient.Do(req)
	if err != nil {
		resp, err = c.httpClient.Do(req)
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
		return nil, err
	}
	entry, ok := parsed.Data[key]
	if !ok || (entry.Common.Name == "" && len(entry.Common.NameLocalized) == 0) {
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
	u := fmt.Sprintf("https://store.steampowered.com/api/appdetails?appids=%s&l=schinese&cc=%s", key, cc)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUA)
	resp, err := c.httpClient.Do(req)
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
		return nil, err
	}

	entry, ok := raw[key]
	if !ok || !entry.Success {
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

// BangumiGameCandidate 全平台游戏检索候选（覆盖 Switch / PSV / Xbox / PS5 / PS4 / PSP / 3DS / NDS / GBA / 手游 / 非 Steam PC 等）
type BangumiGameCandidate struct {
	BangumiID   int      `json:"bangumi_id"`
	Name        string   `json:"name"`
	NameEN      string   `json:"name_en,omitempty"`
	HeaderImage string   `json:"header_image,omitempty"`
	ReleaseDate string   `json:"release_date,omitempty"`
	Platforms   []string `json:"platforms,omitempty"`
	Genres      []string `json:"genres,omitempty"`
}

var bgmMetaToPlatform = map[string]string{
	"NS":      "Switch",
	"NS2":     "Switch 2",
	"PSV":     "PSV",
	"PSP":     "PSP",
	"PS5":     "PS5",
	"PS4":     "PS4",
	"PS3":     "PS3",
	"PS2":     "PS2",
	"PS":      "PS1",
	"XSX":     "Xbox",
	"XboxOne": "Xbox",
	"Xbox360": "Xbox",
	"Xbox":    "Xbox",
	"3DS":     "3DS",
	"NDS":     "NDS",
	"GBA":     "GBA",
	"Wii":     "Wii",
	"WiiU":    "WiiU",
	"PC":      "PC",
	"Windows": "PC",
	"iOS":     "手游",
	"Android": "手游",
}

var bgmMetaToGenre = map[string]string{
	"RPG":      "RPG",
	"ARPG":     "ARPG",
	"SRPG":     "战棋SRPG",
	"JRPG":     "JRPG",
	"ACT":      "动作",
	"AAVG":     "动作冒险",
	"AVG":      "冒险",
	"ADV":      "文字冒险",
	"SLG":      "策略",
	"FPS":      "FPS",
	"TPS":      "射击",
	"STG":      "射击",
	"FTG":      "格斗",
	"RAC":      "竞速",
	"SPG":      "体育",
	"MUG":      "音游",
	"PUZ":      "解谜",
	"SIM":      "模拟",
	"Sandbox":  "沙盒",
	"Galgame":  "视觉小说",
	"VN":       "视觉小说",
	"Roguelike": "肉鸽",
	"MOBA":     "MOBA",
}

// platformFilterToBgmMetaTags 将前端友好的主机平台键映射为 Bangumi v0 的 meta_tags 过滤组
func platformFilterToBgmMetaTags(platform string) []string {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "switch", "ns":
		return []string{"NS"}
	case "switch 2", "switch2", "ns2":
		return []string{"NS2"}
	case "psv", "vita", "ps vita":
		return []string{"PSV"}
	case "xbox", "xsx", "xboxone", "xbox360":
		return []string{"XSX", "XboxOne"}
	case "ps5":
		return []string{"PS5"}
	case "ps4":
		return []string{"PS4"}
	case "playstation", "ps":
		return []string{"PS5", "PS4"}
	case "psp":
		return []string{"PSP"}
	case "3ds":
		return []string{"3DS"}
	case "nds":
		return []string{"NDS"}
	case "gba":
		return []string{"GBA"}
	case "nintendo_handheld":
		return []string{"3DS", "NDS", "GBA"}
	case "手游", "mobile", "ios", "android":
		return []string{"iOS"}
	default:
		return nil
	}
}

// SearchBangumiGames 从 Bangumi v0 开放游戏库检索多平台主机/掌机/非 Steam 游戏（支持 Switch / PSV / Xbox / PS5 / PS4 / PSP / 3DS / GBA / 手游）
// 当 term 为空但指定了 platformFilter 时，自动按热度返回该平台热门游戏库供直接浏览选标！
func (c *Client) SearchBangumiGames(ctx context.Context, term, platformFilter string) []BangumiGameCandidate {
	term = strings.TrimSpace(term)
	platformFilter = strings.TrimSpace(platformFilter)
	metaTags := platformFilterToBgmMetaTags(platformFilter)

	if term == "" && len(metaTags) == 0 {
		return nil
	}

	cacheKey := strings.ToLower(platformFilter) + "::" + strings.ToLower(term)
	if v, ok := c.bgmCache.Load(cacheKey); ok {
		entry := v.(bgmCacheEntry)
		if time.Now().Before(entry.exp) {
			return entry.items
		}
	}

	limit := 8
	if term == "" {
		limit = 12
	}

	var out []BangumiGameCandidate
	if len(metaTags) <= 1 {
		var singleTag []string
		if len(metaTags) == 1 {
			singleTag = metaTags
		}
		out = c.queryBangumiV0(ctx, term, singleTag, limit)
	} else {
		// 如 Xbox (XSX + XboxOne) 或 任天堂掌机 (3DS + NDS + GBA)，并行查多个子平台并按 BangumiID 去重合并
		var mu sync.Mutex
		var wg sync.WaitGroup
		perLimit := 6
		if term == "" {
			perLimit = 8
		}
		buckets := make([][]BangumiGameCandidate, len(metaTags))
		for i, mt := range metaTags {
			i, mt := i, mt
			wg.Add(1)
			go func() {
				defer wg.Done()
				res := c.queryBangumiV0(ctx, term, []string{mt}, perLimit)
				mu.Lock()
				buckets[i] = res
				mu.Unlock()
			}()
		}
		wg.Wait()

		seen := make(map[int]bool)
		for _, b := range buckets {
			for _, it := range b {
				if seen[it.BangumiID] {
					continue
				}
				seen[it.BangumiID] = true
				out = append(out, it)
				if len(out) >= limit {
					break
				}
			}
			if len(out) >= limit {
				break
			}
		}
	}

	// 若 v0 无结果且有关键词（未指定严格主机平台过滤），回退旧版 Bangumi 搜索兜底
	if len(out) == 0 && term != "" && len(metaTags) == 0 {
		out = c.searchBangumiLegacy(ctx, term)
	}

	if len(out) > 0 {
		ttl := 3 * time.Minute
		if term == "" {
			ttl = 15 * time.Minute
		}
		c.bgmCache.Store(cacheKey, bgmCacheEntry{items: out, exp: time.Now().Add(ttl)})
	}
	return out
}

func (c *Client) queryBangumiV0(ctx context.Context, term string, metaTags []string, limit int) []BangumiGameCandidate {
	bgmCtx, cancel := context.WithTimeout(ctx, 3800*time.Millisecond)
	defer cancel()

	filter := map[string]any{
		"type": []int{4},
	}
	if len(metaTags) > 0 {
		filter["meta_tags"] = metaTags
	}
	sortMode := "match"
	if term == "" {
		sortMode = "heat"
	}

	payload, err := json.Marshal(map[string]any{
		"keyword": term,
		"sort":    sortMode,
		"filter":  filter,
	})
	if err != nil {
		return nil
	}

	u := fmt.Sprintf("https://api.bgm.tv/v0/search/subjects?limit=%d", limit)
	req, err := http.NewRequestWithContext(bgmCtx, http.MethodPost, u, bytes.NewReader(payload))
	if err != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "BiliUPVideoClip/1.0 (https://github.com/biliup-video-clip)")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil
	}

	var parsed struct {
		Data []struct {
			ID       int      `json:"id"`
			Name     string   `json:"name"`
			NameCN   string   `json:"name_cn"`
			Date     string   `json:"date"`
			Image    string   `json:"image"`
			MetaTags []string `json:"meta_tags"`
			Images   struct {
				Large  string `json:"large"`
				Common string `json:"common"`
				Medium string `json:"medium"`
			} `json:"images"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil
	}

	out := make([]BangumiGameCandidate, 0, len(parsed.Data))
	for _, it := range parsed.Data {
		display := strings.TrimSpace(it.NameCN)
		en := strings.TrimSpace(it.Name)
		if display == "" {
			display = en
			en = ""
		}
		if display == "" {
			continue
		}

		img := it.Images.Large
		if img == "" {
			img = it.Images.Common
		}
		if img == "" {
			img = it.Images.Medium
		}
		if img == "" {
			img = it.Image
		}
		if strings.HasPrefix(img, "http://") {
			img = "https://" + strings.TrimPrefix(img, "http://")
		}

		platSeen := make(map[string]bool)
		platforms := make([]string, 0, 5)
		genreSeen := make(map[string]bool)
		genres := make([]string, 0, 3)

		for _, mt := range it.MetaTags {
			if p, ok := bgmMetaToPlatform[mt]; ok && !platSeen[p] {
				platSeen[p] = true
				platforms = append(platforms, p)
			}
			if g, ok := bgmMetaToGenre[mt]; ok && !genreSeen[g] {
				genreSeen[g] = true
				genres = append(genres, g)
			}
		}

		// 若本次查询带特定平台筛选，确保该平台排在第一位方便直观识别
		if len(metaTags) == 1 {
			if primary, ok := bgmMetaToPlatform[metaTags[0]]; ok {
				if !platSeen[primary] {
					platforms = append([]string{primary}, platforms...)
				} else if len(platforms) > 1 && platforms[0] != primary {
					reordered := []string{primary}
					for _, p := range platforms {
						if p != primary {
							reordered = append(reordered, p)
						}
					}
					platforms = reordered
				}
			}
		}

		out = append(out, BangumiGameCandidate{
			BangumiID:   it.ID,
			Name:        display,
			NameEN:      en,
			HeaderImage: img,
			ReleaseDate: it.Date,
			Platforms:   platforms,
			Genres:      genres,
		})
	}
	return out
}

// GetBangumiSubject 按 Bangumi Subject ID 精确拉取单个游戏条目的权威元数据（中文名、原名、封面、发售日、平台、类型）
func (c *Client) GetBangumiSubject(ctx context.Context, subjectID int) (*BangumiGameCandidate, error) {
	if subjectID <= 0 {
		return nil, fmt.Errorf("invalid bangumi subject id: %d", subjectID)
	}
	bgmCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	u := fmt.Sprintf("https://api.bgm.tv/v0/subjects/%d", subjectID)
	req, err := http.NewRequestWithContext(bgmCtx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "BiliUPVideoClip/1.0 (https://github.com/biliup-video-clip)")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("bangumi subject %d status %d", subjectID, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}

	var it struct {
		ID       int      `json:"id"`
		Name     string   `json:"name"`
		NameCN   string   `json:"name_cn"`
		Date     string   `json:"date"`
		MetaTags []string `json:"meta_tags"`
		Images   struct {
			Large  string `json:"large"`
			Common string `json:"common"`
			Medium string `json:"medium"`
		} `json:"images"`
		Infobox []struct {
			Key   string `json:"key"`
			Value any    `json:"value"`
		} `json:"infobox"`
	}
	if err := json.Unmarshal(body, &it); err != nil {
		return nil, err
	}

	display := strings.TrimSpace(it.NameCN)
	en := strings.TrimSpace(it.Name)
	if display == "" {
		display = en
		en = ""
	}

	img := it.Images.Large
	if img == "" {
		img = it.Images.Common
	}
	if img == "" {
		img = it.Images.Medium
	}
	if strings.HasPrefix(img, "http://") {
		img = "https://" + strings.TrimPrefix(img, "http://")
	}

	platSeen := make(map[string]bool)
	platforms := make([]string, 0, 6)
	genreSeen := make(map[string]bool)
	genres := make([]string, 0, 4)

	addPlat := func(raw string) {
		k := strings.TrimSpace(raw)
		if p, ok := bgmMetaToPlatform[k]; ok {
			if !platSeen[p] {
				platSeen[p] = true
				platforms = append(platforms, p)
			}
			return
		}
		low := strings.ToLower(k)
		switch {
		case strings.Contains(low, "switch 2") || low == "ns2":
			k = "Switch 2"
		case strings.Contains(low, "switch") || low == "ns":
			k = "Switch"
		case strings.Contains(low, "ps5"):
			k = "PS5"
		case strings.Contains(low, "ps4"):
			k = "PS4"
		case strings.Contains(low, "psv") || strings.Contains(low, "vita"):
			k = "PSV"
		case strings.Contains(low, "psp"):
			k = "PSP"
		case strings.Contains(low, "xbox"):
			k = "Xbox"
		case strings.Contains(low, "3ds"):
			k = "3DS"
		case strings.Contains(low, "ios") || strings.Contains(low, "android"):
			k = "手游"
		case low == "pc" || strings.Contains(low, "windows"):
			k = "PC"
		default:
			return
		}
		if !platSeen[k] {
			platSeen[k] = true
			platforms = append(platforms, k)
		}
	}

	for _, mt := range it.MetaTags {
		if p, ok := bgmMetaToPlatform[mt]; ok && !platSeen[p] {
			platSeen[p] = true
			platforms = append(platforms, p)
		}
		if g, ok := bgmMetaToGenre[mt]; ok && !genreSeen[g] {
			genreSeen[g] = true
			genres = append(genres, g)
		}
	}

	for _, box := range it.Infobox {
		switch strings.TrimSpace(box.Key) {
		case "平台":
			switch v := box.Value.(type) {
			case string:
				addPlat(v)
			case []any:
				for _, item := range v {
					if m, ok := item.(map[string]any); ok {
						if s, ok := m["v"].(string); ok {
							addPlat(s)
						}
					}
				}
			}
		case "游戏类型":
			if s, ok := box.Value.(string); ok {
				for _, part := range strings.FieldsFunc(s, func(r rune) bool {
					return r == ',' || r == '，' || r == '/' || r == '、' || r == ' '
				}) {
					part = strings.TrimSpace(part)
					if g, ok := bgmMetaToGenre[part]; ok {
						if !genreSeen[g] {
							genreSeen[g] = true
							genres = append(genres, g)
						}
					} else if part != "" && len([]rune(part)) <= 8 && !genreSeen[part] {
						genreSeen[part] = true
						genres = append(genres, part)
					}
				}
			}
		}
	}

	return &BangumiGameCandidate{
		BangumiID:   it.ID,
		Name:        display,
		NameEN:      en,
		HeaderImage: img,
		ReleaseDate: strings.TrimSpace(it.Date),
		Platforms:   platforms,
		Genres:      genres,
	}, nil
}

func (c *Client) searchBangumiLegacy(ctx context.Context, term string) []BangumiGameCandidate {
	bgmCtx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()

	u := fmt.Sprintf("https://api.bgm.tv/search/subject/%s?type=4&responseGroup=small&max_results=6", url.PathEscape(term))
	req, err := http.NewRequestWithContext(bgmCtx, http.MethodGet, u, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "BiliUPVideoClip/1.0 (https://github.com/biliup-video-clip)")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	if err != nil {
		return nil
	}

	var parsed struct {
		List []struct {
			ID      int    `json:"id"`
			Name    string `json:"name"`
			NameCN  string `json:"name_cn"`
			AirDate string `json:"air_date"`
			Images  struct {
				Large  string `json:"large"`
				Common string `json:"common"`
				Medium string `json:"medium"`
			} `json:"images"`
		} `json:"list"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil
	}

	out := make([]BangumiGameCandidate, 0, len(parsed.List))
	for _, it := range parsed.List {
		display := strings.TrimSpace(it.NameCN)
		en := strings.TrimSpace(it.Name)
		if display == "" {
			display = en
			en = ""
		}
		if display == "" {
			continue
		}
		img := it.Images.Large
		if img == "" {
			img = it.Images.Common
		}
		if img == "" {
			img = it.Images.Medium
		}
		if strings.HasPrefix(img, "http://") {
			img = "https://" + strings.TrimPrefix(img, "http://")
		}
		out = append(out, BangumiGameCandidate{
			BangumiID:   it.ID,
			Name:        display,
			NameEN:      en,
			HeaderImage: img,
			ReleaseDate: it.AirDate,
		})
	}
	return out
}

// ModrinthModpackCandidate Minecraft 整合包检索候选（Modrinth 开放 API，免密钥直连）
type ModrinthModpackCandidate struct {
	ProjectID   string `json:"project_id"`
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	IconURL     string `json:"icon_url,omitempty"`
	Downloads   int    `json:"downloads"`
}

// SearchModrinthModpacks 检索 Minecraft 知名整合包（如 RLCraft / ATM9 / DawnCraft / Create 等）并获取官方图标
// allowBrowseEmpty 为 true 时（如用户点选了「MC 整合包」库标签），即使未输入关键词也会展示最热门整合包
func (c *Client) SearchModrinthModpacks(ctx context.Context, term string, allowBrowseEmpty bool) []ModrinthModpackCandidate {
	term = strings.TrimSpace(term)
	if term == "" && !allowBrowseEmpty {
		return nil
	}

	cacheKey := strings.ToLower(term)
	if term == "" {
		cacheKey = "__popular__"
	}
	if v, ok := c.modrinthCache.Load(cacheKey); ok {
		entry := v.(modrinthCacheEntry)
		if time.Now().Before(entry.exp) {
			return entry.items
		}
	}

	mrCtx, cancel := context.WithTimeout(ctx, 3000*time.Millisecond)
	defer cancel()

	q := url.Values{}
	if term != "" {
		q.Set("query", term)
	} else {
		q.Set("index", "downloads")
	}
	q.Set("facets", `[["project_type:modpack"]]`)
	q.Set("limit", "8")
	u := "https://api.modrinth.com/v2/search?" + q.Encode()

	req, err := http.NewRequestWithContext(mrCtx, http.MethodGet, u, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "BiliUPVideoClip/1.0")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	if err != nil {
		return nil
	}

	var parsed struct {
		Hits []struct {
			ProjectID   string `json:"project_id"`
			Slug        string `json:"slug"`
			Title       string `json:"title"`
			Description string `json:"description"`
			IconURL     string `json:"icon_url"`
			Downloads   int    `json:"downloads"`
		} `json:"hits"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil
	}

	out := make([]ModrinthModpackCandidate, 0, len(parsed.Hits))
	for _, h := range parsed.Hits {
		if strings.TrimSpace(h.Title) == "" {
			continue
		}
		out = append(out, ModrinthModpackCandidate{
			ProjectID:   h.ProjectID,
			Slug:        h.Slug,
			Title:       h.Title,
			Description: h.Description,
			IconURL:     h.IconURL,
			Downloads:   h.Downloads,
		})
	}
	if len(out) > 0 {
		ttl := 3 * time.Minute
		if term == "" {
			ttl = 15 * time.Minute
		}
		c.modrinthCache.Store(cacheKey, modrinthCacheEntry{items: out, exp: time.Now().Add(ttl)})
	}
	return out
}
