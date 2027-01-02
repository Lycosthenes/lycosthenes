package api

import (
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const galleryDraftTTL = 2 * time.Minute

// 详情、站点统计和随机池按 games 表的别名匹配。图库列表另用 LoadCatalog
// 加载的结构化别名匹配，所有读者共享同一份只读任务数据。
type galleryDraftSnapshot struct {
	expiresAt time.Time
	source    *service.GalleryDraftSource
	pending   []service.GalleryAIDraftEntry
}

func newGalleryDraftCache() *snapshotCache[galleryDraftSnapshot] {
	return &snapshotCache[galleryDraftSnapshot]{fresh: func(s *galleryDraftSnapshot) bool {
		return time.Now().Before(s.expiresAt)
	}}
}

func buildGalleryDrafts(db *gorm.DB) (*galleryDraftSnapshot, error) {
	var games []model.Game
	if err := db.Select("id,name,name_en,aliases,steam_app_id,bangumi_id,modrinth_id").Find(&games).Error; err != nil {
		return nil, err
	}
	source, err := service.LoadGalleryDraftSource(db)
	if err != nil {
		return nil, err
	}
	return &galleryDraftSnapshot{source: source, pending: source.Resolve(games), expiresAt: time.Now().Add(galleryDraftTTL)}, nil
}

func (s *Server) galleryDraftsForRequest(c *gin.Context) (*galleryDraftSnapshot, error) {
	return s.galleryDrafts.forRequest(c, func() (*galleryDraftSnapshot, error) {
		return buildGalleryDrafts(s.db.WithContext(c.Request.Context()))
	})
}
