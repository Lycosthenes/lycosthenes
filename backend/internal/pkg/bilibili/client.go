package bilibili

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"biliup-clip/backend/internal/observability"
)

const defaultUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"

var bvRegex = regexp.MustCompile(`(?i)(BV[0-9A-Za-z]{10})`)

type Client struct {
	httpClient *http.Client

	cookieMu sync.RWMutex
	cookie   string

	wbiMu     sync.Mutex
	wbiImgKey string
	wbiSubKey string
	wbiExp    time.Time
}

func NewClient(cookie string) *Client {
	c := &Client{
		httpClient: &http.Client{Timeout: 15 * time.Second},
	}
	if strings.TrimSpace(cookie) != "" {
		c.SetCookie(cookie)
	}
	return c
}

// SetCookie 线程安全更新 B站登录态 Cookie，并清空旧 WBI 缓存使其按新身份重签
func (c *Client) SetCookie(raw string) {
	cleaned := NormalizeCookieHeader(raw)
	c.cookieMu.Lock()
	c.cookie = cleaned
	c.cookieMu.Unlock()

	c.wbiMu.Lock()
	c.wbiImgKey = ""
	c.wbiSubKey = ""
	c.wbiExp = time.Time{}
	c.wbiMu.Unlock()
}

func (c *Client) GetCookie() string {
	c.cookieMu.RLock()
	defer c.cookieMu.RUnlock()
	return c.cookie
}

func (c *Client) HasCookie() bool {
	return c.GetCookie() != ""
}

// ExtractBVID 从任意链接或文本中提取标准 BV 号
func ExtractBVID(input string) (string, error) {
	m := bvRegex.FindStringSubmatch(strings.TrimSpace(input))
	if len(m) < 2 {
		return "", errors.New("未识别到有效的 BV 号")
	}
	raw := m[1]
	return "BV" + raw[2:], nil
}

type VideoViewData struct {
	BVID     string `json:"bvid"`
	AID      int64  `json:"aid"`
	Videos   int    `json:"videos"`
	Pic      string `json:"pic"`
	Title    string `json:"title"`
	PubDate  int64  `json:"pubdate"`
	Duration int    `json:"duration"`
	Owner    struct {
		MID  int64  `json:"mid"`
		Name string `json:"name"`
		Face string `json:"face"`
	} `json:"owner"`
	Pages []struct {
		CID      int64  `json:"cid"`
		Page     int    `json:"page"`
		Part     string `json:"part"`
		Duration int    `json:"duration"`
	} `json:"pages"`
}

// GetVideoView 获取 B站视频元数据与全部分P列表
func (c *Client) GetVideoView(ctx context.Context, bvid string) (*VideoViewData, error) {
	u := fmt.Sprintf("https://api.bilibili.com/x/web-interface/view?bvid=%s", url.QueryEscape(bvid))
	var resp struct {
		Code    int            `json:"code"`
		Message string         `json:"message"`
		Data    *VideoViewData `json:"data"`
	}
	validate := func() error {
		if resp.Code != 0 || resp.Data == nil {
			return fmt.Errorf("bilibili view api error (%d): %s", resp.Code, resp.Message)
		}
		return nil
	}
	if err := c.doGet(ctx, "video_view", u, "", &resp, validate); err != nil {
		return nil, err
	}
	resp.Data.Pic = NormalizeImageURL(resp.Data.Pic)
	return resp.Data, nil
}

// VideoshotData 对应 B站原生进度条预览雪碧图接口返回结构
type VideoshotData struct {
	ImgXLen  int      `json:"img_x_len"`  // 每张雪碧图横向小图数 (通常为 10)
	ImgYLen  int      `json:"img_y_len"`  // 每张雪碧图纵向小图数 (通常为 10)
	ImgXSize int      `json:"img_x_size"` // 单张小图宽度 (如 160)
	ImgYSize int      `json:"img_y_size"` // 单张小图高度 (如 90)
	Images   []string `json:"image"`      // 雪碧图大图 URL 数组
	Index    []int    `json:"index"`      // 每一帧对应的精确秒数数组
}

// GetVideoshot 获取指定分P的雪碧图与时间戳索引（毫秒级获取几小时回放缩略图的核心）
func (c *Client) GetVideoshot(ctx context.Context, bvid string, cid int64) (*VideoshotData, error) {
	u := fmt.Sprintf("https://api.bilibili.com/x/player/videoshot?bvid=%s&cid=%d&index=1", url.QueryEscape(bvid), cid)
	var resp struct {
		Code    int            `json:"code"`
		Message string         `json:"message"`
		Data    *VideoshotData `json:"data"`
	}
	validate := func() error {
		if resp.Code != 0 || resp.Data == nil {
			return fmt.Errorf("bilibili videoshot api error (%d): %s", resp.Code, resp.Message)
		}
		return nil
	}
	if err := c.doGet(ctx, "videoshot", u, "", &resp, validate); err != nil {
		return nil, err
	}

	for i, img := range resp.Data.Images {
		resp.Data.Images[i] = NormalizeImageURL(img)
	}
	if resp.Data.ImgXLen <= 0 {
		resp.Data.ImgXLen = 10
	}
	if resp.Data.ImgYLen <= 0 {
		resp.Data.ImgYLen = 10
	}
	return resp.Data, nil
}

// FetchImage 带 B站 Referer 抓取图片二进制流（用于本地缓存代理，绕过防盗链 403）
func (c *Client) FetchImage(ctx context.Context, imgURL string) ([]byte, string, error) {
	parsed, err := url.Parse(imgURL)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return nil, "", errors.New("invalid image url")
	}
	host := strings.ToLower(parsed.Hostname())
	if !strings.HasSuffix(host, ".hdslb.com") && host != "hdslb.com" {
		return nil, "", errors.New("host not allowed by image proxy")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, imgURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", defaultUA)
	req.Header.Set("Referer", "https://www.bilibili.com/")

	resp, err := observability.Do(c.httpClient, req, observability.ProviderCDN, "image")
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("upstream image status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 15*1024*1024))
	if err != nil {
		return nil, "", err
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		ct = "image/jpeg"
	}
	return data, ct, nil
}

// 由调用方按业务语义判断响应是否有效。nav 允许未登录的响应，传入 nil。
func (c *Client) doGet(ctx context.Context, operation, rawURL, referer string, target any, validate func() error) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", defaultUA)
	if referer == "" {
		referer = "https://www.bilibili.com/"
	}
	req.Header.Set("Referer", referer)
	req.Header.Set("Origin", "https://www.bilibili.com")
	if ck := c.GetCookie(); ck != "" {
		req.Header.Set("Cookie", ck)
	}

	resp, err := observability.Do(c.httpClient, req, observability.ProviderBilibili, operation)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("bilibili http status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 10*1024*1024))
	if err != nil {
		return err
	}
	err = json.Unmarshal(body, target)
	if err == nil && validate != nil {
		err = validate()
	}
	if err != nil {
		observability.MarkProviderError(resp)
	}
	return err
}

func NormalizeImageURL(u string) string {
	u = strings.TrimSpace(u)
	if strings.HasPrefix(u, "//") {
		return "https:" + u
	}
	if strings.HasPrefix(u, "http://") {
		return "https://" + strings.TrimPrefix(u, "http://")
	}
	return u
}
