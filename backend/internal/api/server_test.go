package api

import (
	"biliup-clip/backend/internal/bootstrap"
	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/service"
	"gorm.io/gorm"
)

// Handler 测试使用裁剪过的表结构，显式传入所需服务，无需运行启动迁移。
func newTestServer(cfg *config.Config, db *gorm.DB, consensus *service.ConsensusService, syncSvc *service.StreamSyncService) *Server {
	changes := service.NewChangeFeed(db, nil)
	if syncSvc != nil {
		syncSvc.SetChangeFeed(changes)
	}
	return NewServer(&bootstrap.Application{
		Runtime:    &bootstrap.Runtime{Config: cfg, DB: db, ConsensusSvc: consensus, SyncSvc: syncSvc, Changes: changes, Shots: service.NewVideoshotLoader(db, nil, cfg.PureDataMode)},
		AdminToken: cfg.AdminToken, IPHashSalt: cfg.IPHashSalt,
		Feedback: service.NewFeedbackService(db, consensus), Collaboration: service.NewCollaborationService(db), Alerts: service.NewAlertService(db),
	})
}
