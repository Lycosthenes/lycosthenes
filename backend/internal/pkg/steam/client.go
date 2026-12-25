package steam

import (
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode"
)

const (
	defaultUA  = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"
	bgmUA      = "BiliUPVideoClip/1.0 (https://github.com/biliup-video-clip)"
	mirrorUA   = "BiliUPVideoClip/1.2"
	modrinthUA = "BiliUPVideoClip/1.0"
)

type endpoints struct {
	steamStoreBase string
	cheapSharkBase string
	steamCMDBase   string
	bangumiBase    string
	modrinthBase   string
}

func defaultEndpoints() endpoints {
	return endpoints{
		steamStoreBase: "https://store.steampowered.com",
		cheapSharkBase: "https://www.cheapshark.com",
		steamCMDBase:   "https://api.steamcmd.net",
		bangumiBase:    "https://api.bgm.tv",
		modrinthBase:   "https://api.modrinth.com",
	}
}

type Client struct {
	httpClient    *http.Client
	directClient  *http.Client
	endpoints     endpoints
	bgmCache      *ttlCache[string, []BangumiGameCandidate]
	steamCache    *ttlCache[string, []SearchResultItem]
	bgmEnCache    *ttlCache[string, []cnEnPair]
	modrinthCache *ttlCache[string, []ModrinthModpackCandidate]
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
		endpoints:     defaultEndpoints(),
		bgmCache:      newTTLCache[string, []BangumiGameCandidate](defaultCacheMaxEntries),
		steamCache:    newTTLCache[string, []SearchResultItem](defaultCacheMaxEntries),
		bgmEnCache:    newTTLCache[string, []cnEnPair](defaultCacheMaxEntries),
		modrinthCache: newTTLCache[string, []ModrinthModpackCandidate](defaultCacheMaxEntries),
	}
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

func normalizeHTTPS(raw string) string {
	if strings.HasPrefix(raw, "http://") {
		return "https://" + strings.TrimPrefix(raw, "http://")
	}
	return raw
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
