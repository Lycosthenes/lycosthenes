package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/bilibili"

	"gorm.io/gorm"
)

// VideoshotLoader 为时间轴、视觉打标和定时预热提供同一套雪碧图元数据缓存。
type VideoshotLoader struct {
	db           *gorm.DB
	pureDataMode bool
	fetch        func(context.Context, string, int64) (*bilibili.VideoshotData, error)
}

func NewVideoshotLoader(db *gorm.DB, bili *bilibili.Client, pureDataMode bool) *VideoshotLoader {
	loader := &VideoshotLoader{db: db, pureDataMode: pureDataMode}
	if bili != nil {
		loader.fetch = bili.GetVideoshot
	}
	return loader
}

func (l *VideoshotLoader) Load(ctx context.Context, part *model.VideoPart) (*bilibili.VideoshotData, error) {
	shot, _, err := l.load(ctx, part)
	return shot, err
}

// Warm 只在本次预热成功写入新缓存时返回 true。
func (l *VideoshotLoader) Warm(ctx context.Context, part *model.VideoPart) (bool, error) {
	_, written, err := l.load(ctx, part)
	return written, err
}

func cachedVideoshot(raw string) *bilibili.VideoshotData {
	var shot bilibili.VideoshotData
	if raw == "" || json.Unmarshal([]byte(raw), &shot) != nil || len(shot.Images) == 0 {
		return nil
	}
	// 老缓存可能缺少行列数，沿用 GetVideoshot 的默认网格，避免帧坐标计算除零。
	if shot.ImgXLen <= 0 {
		shot.ImgXLen = 10
	}
	if shot.ImgYLen <= 0 {
		shot.ImgYLen = 10
	}
	return &shot
}

func (l *VideoshotLoader) load(ctx context.Context, part *model.VideoPart) (*bilibili.VideoshotData, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if part == nil {
		return nil, false, errors.New("缺少分P信息")
	}
	snapshot := *part
	if shot := cachedVideoshot(snapshot.VideoshotJSON); shot != nil {
		return shot, false, nil
	}
	if l.pureDataMode {
		return nil, false, errors.New("当前服务端处于纯数据模式（0 请求 B站），请安装油猴插件在本地浏览器直拉雪碧图")
	}
	if snapshot.ID == 0 || snapshot.CID <= 0 || snapshot.BVID == "" {
		return nil, false, errors.New("分P信息不完整")
	}
	if l.fetch == nil {
		return nil, false, errors.New("未配置 B站客户端")
	}
	shot, err := l.fetch(ctx, snapshot.BVID, snapshot.CID)
	if err != nil {
		return nil, false, err
	}
	if shot == nil || len(shot.Images) == 0 {
		return nil, false, errors.New("该分P无雪碧图")
	}
	raw, err := json.Marshal(shot)
	if err != nil {
		return nil, false, err
	}
	db := l.db.WithContext(ctx)
	written, err := saveVideoshot(db, &snapshot, string(raw))
	if err != nil {
		return nil, false, err
	}
	if written {
		return shot, true, nil
	}
	// 等待上游期间可能已有客户端补齐缓存，仅采纳同一分P的最新数据。
	var current model.VideoPart
	if err := videoshotPart(db, &snapshot).Select("videoshot_json").Take(&current).Error; err != nil {
		return nil, false, err
	}
	if cached := cachedVideoshot(current.VideoshotJSON); cached != nil {
		return cached, false, nil
	}
	return nil, false, errors.New("雪碧图缓存已变化，请重新加载分P")
}

func videoshotPart(db *gorm.DB, part *model.VideoPart) *gorm.DB {
	return db.Model(&model.VideoPart{}).Where("id = ? AND cid = ? AND bvid = ?", part.ID, part.CID, part.BVID)
}

// 仅当分P身份和读取时的缓存均未变化时写入。历史 NULL 和空字符串都表示未缓存。
func saveVideoshot(db *gorm.DB, part *model.VideoPart, raw string) (bool, error) {
	result := videoshotPart(db, part).
		Where("COALESCE(videoshot_json, '') = ?", part.VideoshotJSON).
		Update("videoshot_json", raw)
	return result.RowsAffected == 1, result.Error
}

// StoreUploaded 校验油猴客户端回传的数据，已有有效缓存或并发更新的分P均跳过。
func (l *VideoshotLoader) StoreUploaded(ctx context.Context, bvid string, items []VideoshotUpload) (cached, skipped int, err error) {
	if len(items) == 0 {
		return 0, 0, nil
	}
	if len(items) > 120 {
		items = items[:120]
	}
	db := l.db.WithContext(ctx)
	var parts []model.VideoPart
	if err := db.Select("id", "bvid", "cid", "videoshot_json").Where("bvid = ?", bvid).Find(&parts).Error; err != nil {
		return 0, 0, err
	}
	if len(parts) == 0 {
		return 0, 0, gorm.ErrRecordNotFound
	}
	byCID := make(map[int64]*model.VideoPart, len(parts))
	for i := range parts {
		byCID[parts[i].CID] = &parts[i]
	}

	// 在写事务外完成校验和序列化，缩短 SQLite 写锁持有时间。
	type upload struct {
		part *model.VideoPart
		raw  string
	}
	var pending []upload
	for _, item := range items {
		part := byCID[item.CID]
		if part == nil || cachedVideoshot(part.VideoshotJSON) != nil {
			continue
		}
		clean, valid := sanitizeVideoshotData(&item.Data)
		if !valid {
			continue
		}
		raw, err := json.Marshal(clean)
		if err != nil {
			return 0, 0, err
		}
		pending = append(pending, upload{part, string(raw)})
		delete(byCID, item.CID)
	}
	if len(pending) == 0 {
		return 0, len(items), nil
	}
	err = db.Transaction(func(tx *gorm.DB) error {
		for _, p := range pending {
			written, err := saveVideoshot(tx, p.part, p.raw)
			if err != nil {
				return err
			}
			if written {
				cached++
			}
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	return cached, len(items) - cached, nil
}

type VideoshotUpload struct {
	CID  int64                  `json:"cid"`
	Data bilibili.VideoshotData `json:"data"`
}

// sanitizeVideoshotData 严格校验众包回传的 B站雪碧图元数据，只允许合法 hdslb.com CDN 图片 URL 与合理尺寸参数
func sanitizeVideoshotData(in *bilibili.VideoshotData) (*bilibili.VideoshotData, bool) {
	if in == nil || len(in.Images) == 0 || len(in.Images) > 80 {
		return nil, false
	}
	xLen := in.ImgXLen
	yLen := in.ImgYLen
	xSize := in.ImgXSize
	ySize := in.ImgYSize
	if xLen <= 0 || xLen > 30 || yLen <= 0 || yLen > 30 {
		return nil, false
	}
	if xSize < 16 || xSize > 1920 || ySize < 16 || ySize > 1080 {
		return nil, false
	}
	if len(in.Index) > 20000 {
		return nil, false
	}

	cleanImages := make([]string, 0, len(in.Images))
	for _, rawImg := range in.Images {
		uStr := strings.TrimSpace(rawImg)
		if uStr == "" || len(uStr) > 512 {
			return nil, false
		}
		if strings.HasPrefix(uStr, "//") {
			uStr = "https:" + uStr
		} else if strings.HasPrefix(uStr, "http://") {
			uStr = "https://" + strings.TrimPrefix(uStr, "http://")
		}
		parsed, err := url.Parse(uStr)
		if err != nil || parsed.Scheme != "https" || parsed.User != nil {
			return nil, false
		}
		host := strings.ToLower(parsed.Hostname())
		if host == "" || (!strings.HasSuffix(host, ".hdslb.com") && host != "hdslb.com") {
			return nil, false
		}
		if parsed.RawQuery != "" || parsed.Fragment != "" {
			// 雪碧图静态 CDN 路径不含鉴权参数，去掉多余 query/fragment
			parsed.RawQuery = ""
			parsed.Fragment = ""
		}
		cleanImages = append(cleanImages, parsed.String())
	}

	cleanIndex := make([]int, 0, len(in.Index))
	for _, ts := range in.Index {
		if ts < 0 || ts > 86400*3 {
			return nil, false
		}
		cleanIndex = append(cleanIndex, ts)
	}

	return &bilibili.VideoshotData{
		ImgXLen:  xLen,
		ImgYLen:  yLen,
		ImgXSize: xSize,
		ImgYSize: ySize,
		Images:   cleanImages,
		Index:    cleanIndex,
	}, true
}
