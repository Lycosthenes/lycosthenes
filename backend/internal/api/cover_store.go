package api

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"biliup-clip/backend/internal/observability"

	"github.com/gin-gonic/gin"
)

var safeCoverFilenameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

var coverHTTPClient = &http.Client{
	Timeout: 12 * time.Second,
}

const maxCoverUploadBytes = 5 << 20 // 5 MB

// CoverMeta 描述游戏本地封面的几何尺寸与健康度，供后台体检面板直接渲染横/竖/低清预警
type CoverMeta struct {
	Exists      bool   `json:"exists"`
	IsLocal     bool   `json:"is_local"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
	FileSize    int64  `json:"file_size,omitempty"`
	Orientation string `json:"orientation,omitempty"` // landscape | portrait | square
	LowRes      bool   `json:"low_res,omitempty"`
}

func (s *Server) coversDir() string {
	return filepath.Join(s.cfg.EffectiveDataDir(), "covers")
}

// GET / HEAD /covers/:filename — 优先从持久化数据目录 data/covers/ 读取游戏封面，回退到 frontend/dist/covers/
func (s *Server) handleGetCover(c *gin.Context) {
	name := strings.TrimSpace(c.Param("filename"))
	if !safeCoverFilenameRe.MatchString(name) || strings.Contains(name, "..") {
		c.Status(http.StatusNotFound)
		return
	}

	candidates := []string{filepath.Join(s.coversDir(), name)}
	if distDir := strings.TrimSpace(s.cfg.StaticDistDir); distDir != "" {
		candidates = append(candidates, filepath.Join(distDir, "covers", name))
	}

	for _, full := range candidates {
		if info, err := os.Stat(full); err == nil && !info.IsDir() {
			c.Header("Cache-Control", "public, max-age=604800")
			c.File(full)
			return
		}
	}
	c.Status(http.StatusNotFound)
}

func detectImageExt(contentType string, body []byte, rawURL string) string {
	ct := strings.ToLower(strings.TrimSpace(contentType))
	switch {
	case strings.Contains(ct, "image/webp") || (len(body) >= 12 && bytes.Equal(body[:4], []byte("RIFF")) && bytes.Equal(body[8:12], []byte("WEBP"))):
		return ".webp"
	case strings.Contains(ct, "image/png") || (len(body) >= 8 && bytes.Equal(body[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})):
		return ".png"
	case strings.Contains(ct, "image/jpeg") || strings.Contains(ct, "image/jpg") || (len(body) >= 3 && body[0] == 0xff && body[1] == 0xd8 && body[2] == 0xff):
		return ".jpg"
	}
	lowerURL := strings.ToLower(rawURL)
	switch {
	case strings.Contains(lowerURL, ".webp"):
		return ".webp"
	case strings.Contains(lowerURL, ".png"):
		return ".png"
	default:
		return ".jpg"
	}
}

func isValidImageBytes(contentType string, body []byte) bool {
	if len(body) < 100 {
		return false
	}
	if len(body) >= 3 && body[0] == 0xff && body[1] == 0xd8 && body[2] == 0xff {
		return true
	}
	if len(body) >= 8 && bytes.Equal(body[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return true
	}
	if len(body) >= 12 && bytes.Equal(body[:4], []byte("RIFF")) && bytes.Equal(body[8:12], []byte("WEBP")) {
		return true
	}
	ct := strings.ToLower(strings.TrimSpace(contentType))
	return strings.HasPrefix(ct, "image/") && len(body) >= 256
}

// decodeWebPDimensions 零依赖解析 WebP (VP8 / VP8L / VP8X) 宽高，补充 Go stdlib image.DecodeConfig 的盲区
func decodeWebPDimensions(buf []byte) (int, int, bool) {
	if len(buf) < 30 || !bytes.Equal(buf[0:4], []byte("RIFF")) || !bytes.Equal(buf[8:12], []byte("WEBP")) {
		return 0, 0, false
	}
	chunk := string(buf[12:16])
	switch chunk {
	case "VP8X":
		if len(buf) < 30 {
			return 0, 0, false
		}
		w := 1 + int(buf[24]) | int(buf[25])<<8 | int(buf[26])<<16
		h := 1 + int(buf[27]) | int(buf[28])<<8 | int(buf[29])<<16
		return w, h, w > 0 && h > 0
	case "VP8 ":
		if len(buf) < 30 || buf[23] != 0x9d || buf[24] != 0x01 || buf[25] != 0x2a {
			return 0, 0, false
		}
		w := int(binary.LittleEndian.Uint16(buf[26:28]) & 0x3fff)
		h := int(binary.LittleEndian.Uint16(buf[28:30]) & 0x3fff)
		return w, h, w > 0 && h > 0
	case "VP8L":
		if len(buf) < 25 || buf[20] != 0x2f {
			return 0, 0, false
		}
		bits := binary.LittleEndian.Uint32(buf[21:25])
		w := int(bits&0x3fff) + 1
		h := int((bits>>14)&0x3fff) + 1
		return w, h, w > 0 && h > 0
	}
	return 0, 0, false
}

// inspectLocalCover 读取本地封面文件头，返回几何尺寸与横竖/低清标记（不解码整张图，单张耗时微秒级）
func (s *Server) inspectLocalCover(headerImage string) CoverMeta {
	raw := strings.TrimSpace(headerImage)
	if raw == "" {
		return CoverMeta{}
	}
	if !strings.HasPrefix(raw, "/covers/") {
		return CoverMeta{Exists: true, IsLocal: false}
	}
	rel := strings.TrimPrefix(raw, "/covers/")
	if idx := strings.IndexAny(rel, "?#"); idx >= 0 {
		rel = rel[:idx]
	}
	if !safeCoverFilenameRe.MatchString(rel) || strings.Contains(rel, "..") {
		return CoverMeta{Exists: false, IsLocal: true}
	}

	candidates := []string{filepath.Join(s.coversDir(), rel)}
	if distDir := strings.TrimSpace(s.cfg.StaticDistDir); distDir != "" {
		candidates = append(candidates, filepath.Join(distDir, "covers", rel))
	}

	var full string
	var info os.FileInfo
	for _, cand := range candidates {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			full = cand
			info = st
			break
		}
	}
	if full == "" {
		return CoverMeta{Exists: false, IsLocal: true}
	}

	meta := CoverMeta{
		Exists:   true,
		IsLocal:  true,
		FileSize: info.Size(),
	}
	f, err := os.Open(full)
	if err != nil {
		return meta
	}
	defer f.Close()

	cfg, _, err := image.DecodeConfig(f)
	w, h := cfg.Width, cfg.Height
	if err != nil || w <= 0 || h <= 0 {
		_, _ = f.Seek(0, io.SeekStart)
		head := make([]byte, 64)
		n, _ := f.Read(head)
		if ww, hh, ok := decodeWebPDimensions(head[:n]); ok {
			w, h = ww, hh
		}
	}
	if w > 0 && h > 0 {
		meta.Width = w
		meta.Height = h
		ratio := float64(w) / float64(h)
		switch {
		case ratio > 1.15:
			meta.Orientation = "landscape"
		case ratio < 0.85:
			meta.Orientation = "portrait"
		default:
			meta.Orientation = "square"
		}
		meta.LowRes = w < 300 || h < 140
	}
	return meta
}

// saveGameCoverBytes 将经过校验的图片字节原子落盘到 data/covers/game_<id><ext>，清理同 ID 旧后缀并返回带版本时间戳的同源路径
func (s *Server) saveGameCoverBytes(gameID uint, contentType string, body []byte, nameHint string) (string, error) {
	if gameID == 0 {
		return "", fmt.Errorf("无效的游戏 ID")
	}
	if len(body) > maxCoverUploadBytes {
		return "", fmt.Errorf("封面文件过大（上限 5 MB）")
	}
	if !isValidImageBytes(contentType, body) {
		return "", fmt.Errorf("仅支持有效的 JPG / PNG / WebP 图片")
	}

	dir := s.coversDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	ext := detectImageExt(contentType, body, nameHint)
	filename := fmt.Sprintf("game_%s%s", strconv.FormatUint(uint64(gameID), 10), ext)
	targetPath := filepath.Join(dir, filename)
	tmpPath := targetPath + ".tmp"
	if err := os.WriteFile(tmpPath, body, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}

	// 清理同一 gameID 遗留的不同后缀封面（例如从 .jpg 换成 .webp 时避免残留）
	for _, oldExt := range []string{".jpg", ".png", ".webp"} {
		if oldExt == ext {
			continue
		}
		_ = os.Remove(filepath.Join(dir, fmt.Sprintf("game_%s%s", strconv.FormatUint(uint64(gameID), 10), oldExt)))
	}

	return fmt.Sprintf("/covers/%s?v=%d", filename, time.Now().Unix()), nil
}

// deleteLocalCover 删除指定游戏 ID 对应的本地封面文件（用于游戏删除/合并清理）
func (s *Server) deleteLocalCover(gameID uint) {
	if gameID == 0 {
		return
	}
	dir := s.coversDir()
	for _, ext := range []string{".jpg", ".png", ".webp"} {
		_ = os.Remove(filepath.Join(dir, fmt.Sprintf("game_%s%s", strconv.FormatUint(uint64(gameID), 10), ext)))
	}
}

// localizeGameCover 将外部 http(s) 封面图下载落盘到 backend/data/covers/game_<id><ext>，返回同源 /covers/...?v=ts 路径。
// 若下载失败（如外网不可达），静默回退返回原始 rawURL，不影响游戏入库流程。
func (s *Server) localizeGameCover(ctx context.Context, gameID uint, rawURL string) string {
	u := strings.TrimSpace(rawURL)
	if u == "" || gameID == 0 || strings.HasPrefix(u, "/covers/") {
		return u
	}
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return u
	}

	reqCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u, nil)
	if err != nil {
		return u
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")

	resp, err := observability.Do(coverHTTPClient, req, observability.ProviderCDN, "cover")
	if err != nil {
		log.Printf("⚠️  [Covers] 下载游戏 #%d 封面失败，保留外链: %v", gameID, err)
		return u
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		log.Printf("⚠️  [Covers] 下载游戏 #%d 封面返回 HTTP %d，保留外链", gameID, resp.StatusCode)
		return u
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCoverUploadBytes+1))
	if err != nil {
		log.Printf("⚠️  [Covers] 读取游戏 #%d 封面失败，保留外链: %v", gameID, err)
		return u
	}

	saved, err := s.saveGameCoverBytes(gameID, resp.Header.Get("Content-Type"), body, u)
	if err != nil {
		log.Printf("⚠️  [Covers] 保存游戏 #%d 封面失败（%v），保留外链", gameID, err)
		return u
	}
	return saved
}
