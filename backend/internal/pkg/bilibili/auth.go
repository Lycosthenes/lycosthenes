package bilibili

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"biliup-clip/backend/internal/observability"

	qrcode "github.com/skip2/go-qrcode"
)

// NavUserInfo B站当前登录态信息（绝不向前端暴露原始 SESSDATA / Cookie）
type NavUserInfo struct {
	IsLogin     bool   `json:"is_login"`
	HasCookie   bool   `json:"has_cookie"`
	HasSESSDATA bool   `json:"has_sessdata"`
	MID         int64  `json:"mid,omitempty"`
	Uname       string `json:"uname,omitempty"`
	Face        string `json:"face,omitempty"`
	VIPLabel    string `json:"vip_label,omitempty"`
}

// QRCodeSession 扫码登录二维码会话（二维码 PNG 在本机内存生成，不经过任何外部二维码服务）
type QRCodeSession struct {
	QRCodeKey      string `json:"qrcode_key"`
	URL            string `json:"url"`
	QRImageDataURL string `json:"qr_image_data_url"`
}

// QRPollResult 扫码状态轮询结果
type QRPollResult struct {
	Status  string `json:"status"` // waiting | scanned | confirmed | expired
	Code    int    `json:"code"`
	Message string `json:"message"`
	Cookie  string `json:"-"` // 仅供服务端保存，绝不序列化返回前端
}

// NormalizeCookieHeader 清洗用户粘贴的 Cookie 文本（支持直接粘贴浏览器 Request Headers 中的整行 Cookie 或分号拼接串）
func NormalizeCookieHeader(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// 去除前导 "Cookie:" / "cookie:"
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "cookie:") {
		s = strings.TrimSpace(s[len("cookie:"):])
	}
	// 去除成对引号
	s = strings.Trim(s, `"'`)
	// 兼容换行符分隔的多行粘贴
	s = strings.ReplaceAll(s, "\r\n", "; ")
	s = strings.ReplaceAll(s, "\n", "; ")

	parts := strings.Split(s, ";")
	ordered := make([]string, 0, len(parts))
	seen := make(map[string]int)
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		k, v, ok := strings.Cut(p, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k == "" || strings.ContainsAny(k, " \t\r\n") {
			continue
		}
		pair := k + "=" + v
		if idx, exists := seen[k]; exists {
			ordered[idx] = pair
		} else {
			seen[k] = len(ordered)
			ordered = append(ordered, pair)
		}
	}
	return strings.Join(ordered, "; ")
}

func hasCookieKey(cookie, key string) bool {
	for _, part := range strings.Split(cookie, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.EqualFold(strings.TrimSpace(k), key) && strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}

// EnsureBuvidCookie 若当前 Cookie 中缺少 buvid3/buvid4，自动调用 B站 finger/spi 接口补全浏览器指纹字段（降低 412/-352 概率）
func (c *Client) EnsureBuvidCookie(ctx context.Context, baseCookie string) string {
	cleaned := NormalizeCookieHeader(baseCookie)
	if cleaned == "" || hasCookieKey(cleaned, "buvid3") {
		return cleaned
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.bilibili.com/x/frontend/finger/spi", nil)
	if err != nil {
		return cleaned
	}
	req.Header.Set("User-Agent", defaultUA)
	req.Header.Set("Referer", "https://www.bilibili.com/")
	req.Header.Set("Cookie", cleaned)

	resp, err := observability.Do(c.httpClient, req, observability.ProviderBilibili, "buvid")
	if err != nil {
		return cleaned
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return cleaned
	}
	var spi struct {
		Code int `json:"code"`
		Data struct {
			B3 string `json:"b_3"`
			B4 string `json:"b_4"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &spi); err != nil || spi.Code != 0 {
		observability.MarkProviderError(resp)
		return cleaned
	}

	extra := make([]string, 0, 2)
	if spi.Data.B3 != "" {
		extra = append(extra, "buvid3="+spi.Data.B3)
	}
	if spi.Data.B4 != "" && !hasCookieKey(cleaned, "buvid4") {
		extra = append(extra, "buvid4="+spi.Data.B4)
	}
	if len(extra) == 0 {
		return cleaned
	}
	return NormalizeCookieHeader(cleaned + "; " + strings.Join(extra, "; "))
}

// GetNavUserInfo 向 B站 nav 接口验证当前 Cookie 是否有效并返回账号基础信息
func (c *Client) GetNavUserInfo(ctx context.Context) (*NavUserInfo, error) {
	ck := c.GetCookie()
	info := &NavUserInfo{
		HasCookie:   ck != "",
		HasSESSDATA: hasCookieKey(ck, "SESSDATA"),
	}
	if ck == "" {
		return info, nil
	}

	var resp struct {
		Code int `json:"code"`
		Data struct {
			IsLogin  bool   `json:"isLogin"`
			MID      int64  `json:"mid"`
			Uname    string `json:"uname"`
			Face     string `json:"face"`
			VipLabel struct {
				Text string `json:"text"`
			} `json:"vip_label"`
		} `json:"data"`
	}
	if err := c.doGet(ctx, "nav", "https://api.bilibili.com/x/web-interface/nav", "", &resp, nil); err != nil {
		return info, err
	}
	info.IsLogin = resp.Code == 0 && resp.Data.IsLogin
	if info.IsLogin {
		info.MID = resp.Data.MID
		info.Uname = resp.Data.Uname
		info.Face = NormalizeImageURL(resp.Data.Face)
		info.VIPLabel = resp.Data.VipLabel.Text
	}
	return info, nil
}

// GenerateLoginQRCode 申请 B站官方网页端登录二维码并在本地生成 PNG Data URL
func (c *Client) GenerateLoginQRCode(ctx context.Context) (*QRCodeSession, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://passport.bilibili.com/x/passport-login/web/qrcode/generate", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUA)
	req.Header.Set("Referer", "https://www.bilibili.com/")

	resp, err := observability.Do(c.httpClient, req, observability.ProviderBilibili, "qrcode_generate")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			URL       string `json:"url"`
			QRCodeKey string `json:"qrcode_key"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		observability.MarkProviderError(resp)
		return nil, err
	}
	if parsed.Code != 0 || parsed.Data.QRCodeKey == "" || parsed.Data.URL == "" {
		observability.MarkProviderError(resp)
		return nil, fmt.Errorf("生成 B站登录二维码失败 (%d): %s", parsed.Code, parsed.Message)
	}

	pngBytes, err := qrcode.Encode(parsed.Data.URL, qrcode.Medium, 256)
	if err != nil {
		return nil, fmt.Errorf("本地渲染二维码图片失败: %w", err)
	}
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)

	return &QRCodeSession{
		QRCodeKey:      parsed.Data.QRCodeKey,
		URL:            parsed.Data.URL,
		QRImageDataURL: dataURL,
	}, nil
}

// PollLoginQRCode 轮询二维码扫码状态；确认登录后自动提取 Set-Cookie 并补全 buvid3/buvid4
func (c *Client) PollLoginQRCode(ctx context.Context, qrcodeKey string) (*QRPollResult, error) {
	u := "https://passport.bilibili.com/x/passport-login/web/qrcode/poll?qrcode_key=" + url.QueryEscape(strings.TrimSpace(qrcodeKey))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUA)
	req.Header.Set("Referer", "https://www.bilibili.com/")

	resp, err := observability.Do(c.httpClient, req, observability.ProviderBilibili, "qrcode_poll")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			URL     string `json:"url"`
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		observability.MarkProviderError(resp)
		return nil, err
	}
	if parsed.Code != 0 {
		observability.MarkProviderError(resp)
		return nil, fmt.Errorf("轮询扫码状态失败 (%d): %s", parsed.Code, parsed.Message)
	}

	res := &QRPollResult{
		Code:    parsed.Data.Code,
		Message: parsed.Data.Message,
	}

	switch parsed.Data.Code {
	case 86101:
		res.Status = "waiting"
		res.Message = "等待哔哩哔哩 App 扫码"
	case 86090:
		res.Status = "scanned"
		res.Message = "已扫码，请在手机端点击「确认登录」"
	case 86038:
		res.Status = "expired"
		res.Message = "二维码已过期，请刷新重新扫码"
	case 0:
		res.Status = "confirmed"
		res.Message = "登录成功"
		pairs := make([]string, 0, 8)
		for _, ck := range resp.Cookies() {
			if ck.Name != "" && ck.Value != "" {
				pairs = append(pairs, ck.Name+"="+ck.Value)
			}
		}
		// 若 resp.Cookies() 缺少关键字段，兼容从 data.url query 参数补提取（B站部分版本也在 callback url 中携带）
		if parsed.Data.URL != "" {
			if cbURL, uErr := url.Parse(parsed.Data.URL); uErr == nil {
				q := cbURL.Query()
				for _, k := range []string{"DedeUserID", "DedeUserID__ckMd5", "SESSDATA", "bili_jct"} {
					if v := q.Get(k); v != "" {
						pairs = append(pairs, k+"="+v)
					}
				}
			}
		}
		merged := NormalizeCookieHeader(strings.Join(pairs, "; "))
		res.Cookie = c.EnsureBuvidCookie(ctx, merged)
	default:
		res.Status = "waiting"
	}

	return res, nil
}
