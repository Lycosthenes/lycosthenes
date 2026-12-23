package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"

	"biliup-clip/backend/internal/pkg/bilibili"

	"golang.org/x/sync/singleflight"
)

type MediaCacheService struct {
	cacheDir string
	bili     *bilibili.Client
	sf       singleflight.Group
}

func NewMediaCacheService(cacheDir string, bili *bilibili.Client) (*MediaCacheService, error) {
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return nil, err
	}
	return &MediaCacheService{
		cacheDir: cacheDir,
		bili:     bili,
	}, nil
}

// GetOrFetchImage 磁盘缓存 + singleflight 并发防击穿，解决 B站图片防盗链与高频加载
func (s *MediaCacheService) GetOrFetchImage(ctx context.Context, rawURL string) ([]byte, string, error) {
	normalized := bilibili.NormalizeImageURL(rawURL)
	hash := sha256.Sum256([]byte(normalized))
	key := hex.EncodeToString(hash[:])
	filePath := filepath.Join(s.cacheDir, key+".img")

	if data, err := os.ReadFile(filePath); err == nil && len(data) > 0 {
		return data, detectImageContentType(data), nil
	}

	res, err, _ := s.sf.Do(key, func() (any, error) {
		if data, err := os.ReadFile(filePath); err == nil && len(data) > 0 {
			return data, nil
		}
		data, _, fetchErr := s.bili.FetchImage(ctx, normalized)
		if fetchErr != nil {
			return nil, fetchErr
		}
		_ = os.WriteFile(filePath, data, 0o644)
		return data, nil
	})
	if err != nil {
		return nil, "", err
	}

	data := res.([]byte)
	return data, detectImageContentType(data), nil
}

// CachePathForURL 返回某张图片在本地磁盘缓存中的路径（不会发起任何网络请求，适用于纯数据模式及本地视觉引擎）
func (s *MediaCacheService) CachePathForURL(rawURL string) (string, bool) {
	normalized := bilibili.NormalizeImageURL(rawURL)
	hash := sha256.Sum256([]byte(normalized))
	key := hex.EncodeToString(hash[:])
	filePath := filepath.Join(s.cacheDir, key+".img")
	if info, err := os.Stat(filePath); err == nil && info.Size() > 0 {
		return filePath, true
	}
	return filePath, false
}

func detectImageContentType(data []byte) string {
	if len(data) >= 4 && string(data[:4]) == "\x89PNG" {
		return "image/png"
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "image/webp"
	}
	return "image/jpeg"
}
