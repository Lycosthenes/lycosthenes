package steam

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"biliup-clip/backend/internal/observability"
)

type cnEnPair struct {
	cn string
	en string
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
	"RPG":       "RPG",
	"ARPG":      "ARPG",
	"SRPG":      "战棋SRPG",
	"JRPG":      "JRPG",
	"ACT":       "动作",
	"AAVG":      "动作冒险",
	"AVG":       "冒险",
	"ADV":       "文字冒险",
	"SLG":       "策略",
	"FPS":       "FPS",
	"TPS":       "射击",
	"STG":       "射击",
	"FTG":       "格斗",
	"RAC":       "竞速",
	"SPG":       "体育",
	"MUG":       "音游",
	"PUZ":       "解谜",
	"SIM":       "模拟",
	"Sandbox":   "沙盒",
	"Galgame":   "视觉小说",
	"VN":        "视觉小说",
	"Roguelike": "肉鸽",
	"MOBA":      "MOBA",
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

// lookupBangumiEnglishTitles 借助 Bangumi (bgm.tv) 开放游戏条目库 (type=4) 把任意中文译名转换为英文原名
func (c *Client) lookupBangumiEnglishTitles(ctx context.Context, cnTerm string) []cnEnPair {
	key := strings.ToLower(strings.TrimSpace(cnTerm))
	if key == "" {
		return nil
	}
	if pairs, ok := c.bgmEnCache.Get(key); ok {
		return pairs
	}

	bgmCtx, cancel := context.WithTimeout(ctx, 2200*time.Millisecond)
	defer cancel()

	u := fmt.Sprintf("%s/search/subject/%s?type=4&responseGroup=small&max_results=3", c.endpoints.bangumiBase, url.PathEscape(cnTerm))
	req, err := http.NewRequestWithContext(bgmCtx, http.MethodGet, u, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", bgmUA)

	resp, err := observability.Do(c.httpClient, req, observability.ProviderBangumi, "titles")
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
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
		observability.MarkProviderError(resp)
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
		c.bgmEnCache.Set(key, out, 10*time.Minute)
	}
	return out
}

// SearchBangumiGames 从 Bangumi v0 开放游戏库检索多平台主机/掌机/非 Steam 游戏（支持 Switch / PSV / Xbox / PS5 / PS4 / PSP / 3DS / GBA / 手游）
// 当 term 为空但指定了 platformFilter 时，自动按热度返回该平台热门游戏库供直接浏览选标！
func (c *Client) SearchBangumiGames(ctx context.Context, term, platformFilter string) []BangumiGameCandidate {
	items, _ := c.SearchBangumiGamesWithStatus(ctx, term, platformFilter)
	return items
}

// SearchBangumiGamesWithStatus reports whether all queries completed. Helpers
// return nil on failure and a non-nil empty slice for a successful miss.
func (c *Client) SearchBangumiGamesWithStatus(ctx context.Context, term, platformFilter string) ([]BangumiGameCandidate, bool) {
	term = strings.TrimSpace(term)
	platformFilter = strings.TrimSpace(platformFilter)
	metaTags := platformFilterToBgmMetaTags(platformFilter)

	if term == "" && len(metaTags) == 0 {
		return nil, true
	}

	cacheKey := strings.ToLower(platformFilter) + "::" + strings.ToLower(term)
	if items, ok := c.bgmCache.Get(cacheKey); ok {
		return items, true
	}

	limit := 8
	if term == "" {
		limit = 12
	}

	complete := true
	var out []BangumiGameCandidate
	if len(metaTags) <= 1 {
		var singleTag []string
		if len(metaTags) == 1 {
			singleTag = metaTags
		}
		out = c.queryBangumiV0(ctx, term, singleTag, limit)
		complete = out != nil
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
				complete = complete && res != nil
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
		complete = complete && out != nil
	}

	if complete && len(out) > 0 {
		ttl := 3 * time.Minute
		if term == "" {
			ttl = 15 * time.Minute
		}
		c.bgmCache.Set(cacheKey, out, ttl)
	}
	return out, complete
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

	u := fmt.Sprintf("%s/v0/search/subjects?limit=%d", c.endpoints.bangumiBase, limit)
	req, err := http.NewRequestWithContext(bgmCtx, http.MethodPost, u, bytes.NewReader(payload))
	if err != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", bgmUA)

	resp, err := observability.Do(c.httpClient, req, observability.ProviderBangumi, "search")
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
		observability.MarkProviderError(resp)
		return nil
	}

	if parsed.Data == nil {
		observability.MarkProviderError(resp)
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

		img := normalizeHTTPS(firstNonEmpty(it.Images.Large, it.Images.Common, it.Images.Medium, it.Image))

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

	u := fmt.Sprintf("%s/v0/subjects/%d", c.endpoints.bangumiBase, subjectID)
	req, err := http.NewRequestWithContext(bgmCtx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", bgmUA)

	resp, err := observability.Do(c.httpClient, req, observability.ProviderBangumi, "subject")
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
		observability.MarkProviderError(resp)
		return nil, err
	}

	display := strings.TrimSpace(it.NameCN)
	en := strings.TrimSpace(it.Name)
	if display == "" {
		display = en
		en = ""
	}

	img := normalizeHTTPS(firstNonEmpty(it.Images.Large, it.Images.Common, it.Images.Medium))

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

	u := fmt.Sprintf("%s/search/subject/%s?type=4&responseGroup=small&max_results=6", c.endpoints.bangumiBase, url.PathEscape(term))
	req, err := http.NewRequestWithContext(bgmCtx, http.MethodGet, u, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", bgmUA)

	resp, err := observability.Do(c.httpClient, req, observability.ProviderBangumi, "legacy_search")
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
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
		observability.MarkProviderError(resp)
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
		img := normalizeHTTPS(firstNonEmpty(it.Images.Large, it.Images.Common, it.Images.Medium))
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
