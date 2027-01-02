package steam

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"biliup-clip/backend/internal/observability"
)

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
	if items, ok := c.modrinthCache.Get(cacheKey); ok {
		return items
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
	u := c.endpoints.modrinthBase + "/v2/search?" + q.Encode()

	req, err := http.NewRequestWithContext(mrCtx, http.MethodGet, u, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", modrinthUA)

	resp, err := observability.Do(c.httpClient, req, observability.ProviderModrinth, "search")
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
		Hits []struct {
			ProjectID   string `json:"project_id"`
			Slug        string `json:"slug"`
			Title       string `json:"title"`
			Description string `json:"description"`
			IconURL     string `json:"icon_url"`
			Downloads   int    `json:"downloads"`
		} `json:"hits"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || parsed.Hits == nil {
		observability.MarkProviderError(resp)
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
		c.modrinthCache.Set(cacheKey, out, ttl)
	}
	return out
}
