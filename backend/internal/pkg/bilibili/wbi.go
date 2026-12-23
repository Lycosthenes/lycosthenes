package bilibili

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

var mixinKeyEncTab = []int{
	46, 47, 18, 2, 53, 8, 23, 32, 15, 50, 10, 31, 58, 3, 45, 35, 27, 43, 5, 49,
	33, 9, 42, 19, 29, 28, 14, 39, 12, 38, 41, 13, 37, 48, 7, 16, 24, 55, 40,
	61, 26, 17, 0, 1, 60, 51, 30, 4, 22, 25, 54, 21, 56, 59, 6, 63, 57, 62, 11,
	36, 20, 34, 44, 52,
}

func getMixinKey(orig string) string {
	var str strings.Builder
	for _, v := range mixinKeyEncTab {
		if v < len(orig) {
			str.WriteByte(orig[v])
		}
	}
	res := str.String()
	if len(res) > 32 {
		return res[:32]
	}
	return res
}

func (c *Client) ensureWBIKeys(ctx context.Context) (string, string, error) {
	c.wbiMu.Lock()
	defer c.wbiMu.Unlock()

	if c.wbiImgKey != "" && time.Now().Before(c.wbiExp) {
		return c.wbiImgKey, c.wbiSubKey, nil
	}

	body, err := c.doGet(ctx, "https://api.bilibili.com/x/web-interface/nav")
	if err != nil {
		return "", "", err
	}

	var resp struct {
		Data struct {
			WbiImg struct {
				ImgURL string `json:"img_url"`
				SubURL string `json:"sub_url"`
			} `json:"wbi_img"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", "", err
	}

	extractKey := func(u string) string {
		base := path.Base(u)
		if idx := strings.IndexByte(base, '.'); idx > 0 {
			return base[:idx]
		}
		return base
	}

	imgKey := extractKey(resp.Data.WbiImg.ImgURL)
	subKey := extractKey(resp.Data.WbiImg.SubURL)
	if imgKey == "" || subKey == "" {
		return "", "", fmt.Errorf("failed to obtain bilibili wbi keys")
	}

	c.wbiImgKey = imgKey
	c.wbiSubKey = subKey
	c.wbiExp = time.Now().Add(6 * time.Hour)
	return imgKey, subKey, nil
}

func signWBIParams(params map[string]string, imgKey, subKey string) string {
	mixinKey := getMixinKey(imgKey + subKey)
	currTime := strconv.FormatInt(time.Now().Unix(), 10)

	copied := make(map[string]string, len(params)+1)
	for k, v := range params {
		copied[k] = v
	}
	copied["wts"] = currTime

	keys := make([]string, 0, len(copied))
	for k := range copied {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	vals := url.Values{}
	for _, k := range keys {
		clean := strings.Map(func(r rune) rune {
			switch r {
			case '!', '\'', '(', ')', '*':
				return -1
			default:
				return r
			}
		}, copied[k])
		vals.Set(k, clean)
	}

	queryStr := vals.Encode()
	hash := md5.Sum([]byte(queryStr + mixinKey))
	vals.Set("w_rid", hex.EncodeToString(hash[:]))
	return vals.Encode()
}

type SpaceVideoItem struct {
	BVID    string `json:"bvid"`
	Title   string `json:"title"`
	Created int64  `json:"created"`
	Length  string `json:"length"`
}

// ListUPVideos 使用 WBI 签名拉取目标 UP 主视频列表（登录后配合 Cookie 与空间 Referer 可稳定检索历史投稿）
func (c *Client) ListUPVideos(ctx context.Context, mid int64, keyword string, page int) ([]SpaceVideoItem, error) {
	imgKey, subKey, err := c.ensureWBIKeys(ctx)
	if err != nil {
		return nil, err
	}

	params := map[string]string{
		"mid":              strconv.FormatInt(mid, 10),
		"ps":               "30",
		"pn":               strconv.Itoa(page),
		"tid":              "0",
		"order":            "pubdate",
		"platform":         "web",
		"web_location":     "1550101",
		"dm_img_list":      "[]",
		"dm_img_str":       "V2ViR0wgMS4wIChPcGVuR0wgRVMgMi4wIENocm9taXVtKQ",
		"dm_cover_img_str": "QU5HTEUgKEFwcGxlLCBBTkdMRSBNZXRhbCBSZW5kZXJlcjogQXBwbGUgTSwgVW5zcGVjaWZpZWQgVmVyc2lvbik",
		"dm_img_inter":     `{"ds":[],"wh":[3600,2400,2],"of":[0,0,0]}`,
	}
	if keyword != "" {
		params["keyword"] = keyword
	}

	signedQuery := signWBIParams(params, imgKey, subKey)
	u := "https://api.bilibili.com/x/space/wbi/arc/search?" + signedQuery
	ref := fmt.Sprintf("https://space.bilibili.com/%d/upload/video", mid)
	body, err := c.doGetWithReferer(ctx, u, ref)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			List struct {
				Vlist []SpaceVideoItem `json:"vlist"`
			} `json:"list"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, fmt.Errorf("bilibili space search error (%d): %s", resp.Code, resp.Message)
	}
	return resp.Data.List.Vlist, nil
}

type SeriesArchiveItem struct {
	BVID     string `json:"bvid"`
	Title    string `json:"title"`
	PubDate  int64  `json:"pubdate"`
	Duration int    `json:"duration"`
}

type SpaceSeriesMeta struct {
	SeriesID int64  `json:"series_id"`
	Name     string `json:"name"`
	Total    int    `json:"total"`
}

// ListSpaceSeries 免 WBI、零风控获取 UP 主的所有 Series 系列（如 13046 的“直播回放”、1957464 的“少年Pi2025录播”等）
func (c *Client) ListSpaceSeries(ctx context.Context, mid int64) ([]SpaceSeriesMeta, error) {
	u := fmt.Sprintf("https://api.bilibili.com/x/polymer/web-space/seasons_series_list?mid=%d&page_num=1&page_size=20", mid)
	body, err := c.doGet(ctx, u)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			ItemsLists struct {
				SeriesList []struct {
					Meta SpaceSeriesMeta `json:"meta"`
				} `json:"series_list"`
			} `json:"items_lists"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, fmt.Errorf("bilibili series list error (%d): %s", resp.Code, resp.Message)
	}

	out := make([]SpaceSeriesMeta, 0, len(resp.Data.ItemsLists.SeriesList))
	for _, s := range resp.Data.ItemsLists.SeriesList {
		out = append(out, s.Meta)
	}
	return out, nil
}

// ListSeriesArchives 免 WBI、免 Cookie 稳定获取指定系列下的投稿（彻底绕过 B站空间 412/-352 拦截）
func (c *Client) ListSeriesArchives(ctx context.Context, mid, seriesID int64, page, pageSize int) ([]SeriesArchiveItem, error) {
	u := fmt.Sprintf(
		"https://api.bilibili.com/x/series/archives?mid=%d&series_id=%d&only_normal=true&sort=desc&pn=%d&ps=%d",
		mid, seriesID, page, pageSize,
	)
	body, err := c.doGet(ctx, u)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Archives []SeriesArchiveItem `json:"archives"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, fmt.Errorf("bilibili series archives error (%d): %s", resp.Code, resp.Message)
	}
	return resp.Data.Archives, nil
}
