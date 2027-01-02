package api

import (
	"crypto/subtle"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"biliup-clip/backend/internal/bootstrap"
	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/observability"
	"biliup-clip/backend/internal/pkg/bilibili"
	"biliup-clip/backend/internal/pkg/steam"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type Server struct {
	contributorWrites  sync.RWMutex
	moderationSessions sync.Map // 短期网页会话，关闭进程即失效

	monitor       *observability.Collector
	cfg           *config.Config
	db            *gorm.DB
	bili          *bilibili.Client
	steam         *steam.Client
	mediaCache    *service.MediaCacheService
	shots         *service.VideoshotLoader
	consensus     *service.ConsensusService
	feedbackSvc   *service.FeedbackService
	collabSvc     *service.CollaborationService
	syncSvc       *service.StreamSyncService
	aiSvc         *service.AIAutoTagService
	alertSvc      *service.AlertService
	limiter       *ipRateLimiter
	visitLimiter  *ipRateLimiter
	changes       *service.ChangeFeed
	respCache     *responseCache
	randomPool    *randomClipPoolCache
	sessionsCache *sessionsSnapshotCache
	galleryDrafts *snapshotCache[galleryDraftSnapshot]
	sessionHits   requestTimes
	sessionMisses requestTimes
	recentTasks   *snapshotCache[service.RecentTasks]
	adminToken    string
	ipHashSalt    string
	startedAt     time.Time
}

// NewServer 只接收已初始化的服务，构造路由不访问数据库或启动任务。
func NewServer(app *bootstrap.Application) *Server {
	srv := &Server{
		monitor:       app.Monitor,
		cfg:           app.Config,
		db:            app.DB,
		bili:          app.BiliClient,
		steam:         app.Steam,
		mediaCache:    app.MediaCache,
		shots:         app.Shots,
		consensus:     app.ConsensusSvc,
		feedbackSvc:   app.Feedback,
		collabSvc:     app.Collaboration,
		syncSvc:       app.SyncSvc,
		aiSvc:         app.AI,
		alertSvc:      app.Alerts,
		changes:       app.Changes,
		limiter:       newIPRateLimiter(60, time.Minute),
		visitLimiter:  newIPRateLimiter(60, time.Minute),
		respCache:     newResponseCache(),
		randomPool:    newRandomClipPoolCache(),
		sessionsCache: newSessionsSnapshotCache(),
		galleryDrafts: newGalleryDraftCache(),
		recentTasks:   &snapshotCache[service.RecentTasks]{fresh: func(tasks *service.RecentTasks) bool { return time.Since(tasks.AsOf) < 30*time.Second }},
		adminToken:    app.AdminToken,
		ipHashSalt:    app.IPHashSalt,
		startedAt:     time.Now(),
	}
	srv.changes.SetHandler(srv.onChange)
	srv.respCache.OnInvalidate(srv.galleryDrafts.Invalidate)
	srv.respCache.OnInvalidate(srv.randomPool.Invalidate)
	srv.respCache.OnInvalidate(srv.sessionsCache.Invalidate)
	return srv
}

const ctxKeyAdminEnabled = "biliup_admin_enabled"

func (s *Server) Router() *gin.Engine {
	return s.RouterWithMode(true)
}

// accessLogMiddleware 输出精简、无 ANSI 乱码的面向运维访问日志：
// 静默跳过健康检查、静态资源及 2xx 高频后台轮询，仅记录报错（>=400）、慢请求（>=1s）和写操作。
func accessLogMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		path := c.Request.URL.Path
		method := observability.HTTPMethod(c.Request.Method)
		c.Next()

		status := c.Writer.Status()
		latency := time.Since(start)

		isErr := status >= 400
		isSlow := latency >= time.Second
		isWrite := isWriteMethod(method)

		if !isErr && !isSlow {
			if path == "/api/v1/health" || path == "/api/v1/telemetry/visits" ||
				strings.HasPrefix(path, "/assets/") ||
				strings.HasPrefix(path, "/covers/") ||
				path == "/logo.png" || path == "/favicon.png" || path == "/favicon.ico" || path == "/apple-touch-icon.png" {
				return
			}
			// 高频只读轮询（任务中心 4s 轮询、健康心跳、首页静态只读请求）正常返回时不刷屏
			if !isWrite {
				return
			}
		}

		// 公网未开后台端口时对 /admin 返回 404 是预期隔离，仅在非 404 或异常时重点突出
		tag := "HTTP"
		if status >= 500 {
			tag = "HTTP ERR"
		} else if status >= 400 {
			tag = "HTTP WARN"
		} else if isSlow {
			tag = "HTTP SLOW"
		}
		id, _ := observability.RequestFromContext(c.Request.Context())
		log.Printf("[%s %d] %s %s (%s) request_id=%s", tag, status, method, requestRoute(c), latency.Round(time.Millisecond), id)
	}
}

func (s *Server) RouterWithMode(adminEnabled bool) *gin.Engine {
	r := gin.New()
	listener := observability.ListenerPublic
	if adminEnabled {
		listener = observability.ListenerAdmin
		if strings.TrimSpace(s.cfg.AdminPort) == "" {
			listener = observability.ListenerShared
		}
	}
	distDir := strings.TrimSpace(s.cfg.StaticDistDir)
	var spa bool
	if distDir != "" {
		st, err := os.Stat(distDir)
		spa = err == nil && st.IsDir()
	}
	r.Use(func(c *gin.Context) {
		c.Set(ctxKeyAdminEnabled, adminEnabled)
		c.Next()
	})
	if s.monitor != nil {
		r.Use(s.monitorMiddleware(listener, spa))
	}
	r.Use(accessLogMiddleware())
	r.Use(gin.CustomRecoveryWithWriter(nil, recoverRequest))
	r.Use(corsMiddleware())
	r.Use(gzipMiddleware())
	r.Use(s.cacheInvalidationMiddleware())

	// 同源游戏封面静态路由（优先读持久化 data/covers/，回退读 frontend/dist/covers/；同时支持 HEAD 避免落入 SPA index.html）
	r.GET("/covers/:filename", s.handleGetCover)
	r.HEAD("/covers/:filename", s.handleGetCover)

	// 站点品牌图标静态路由（优先读持久化 data/branding/，回退读 frontend/dist/ 内通用默认图标）
	for _, brandFile := range []string{"logo.png", "favicon.png", "favicon.ico", "apple-touch-icon.png"} {
		bf := brandFile
		r.GET("/"+bf, func(c *gin.Context) { s.handleServeBrandAsset(c, bf) })
		r.HEAD("/"+bf, func(c *gin.Context) { s.handleServeBrandAsset(c, bf) })
	}

	v1 := r.Group("/api/v1", s.contributorWriteGuard)
	{
		v1.GET("/health", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"status": "ok"})
		})
		v1.GET("/site/info", s.handleSiteInfo)
		v1.GET("/proxy/image", s.handleProxyImage)

		// B站账号登录 / Cookie 管理（仅在启用后台的本机管理端口注册，公网端口彻底返回 404）
		v1.GET("/bili/auth/status", s.handleBiliAuthStatus)
		if adminEnabled {
			v1.GET("/bili/auth/qrcode", s.adminOnlyMiddleware(), s.handleBiliAuthQRCode)
			v1.GET("/bili/auth/qrcode/poll", s.adminOnlyMiddleware(), s.handleBiliAuthQRPoll)
			v1.POST("/bili/auth/cookie", s.adminOnlyMiddleware(), s.writeLimitMiddleware(), s.handleBiliAuthSetCookie)
			v1.POST("/bili/auth/logout", s.adminOnlyMiddleware(), s.handleBiliAuthLogout)
		}

		// 直播场次（支持官方+第三方多源共存、以及无官方仅第三方留档的场次）
		v1.GET("/sessions", s.handleListSessions)
		v1.POST("/sessions/lookup", s.handleLookupSessionsByBVIDs)
		v1.GET("/sessions/tagged-index", s.handleTaggedSessionsIndex)
		v1.GET("/sessions/:id", s.handleGetSession)

		// 跨环境身份识别与加密漫游接口（换电脑/清浏览器恢复同一贡献者身份）
		v1.GET("/identity/me", s.handleIdentityMe)
		s.registerModeration(v1)
		v1.POST("/identity/bind", s.writeLimitMiddleware(), s.handleIdentityBind)
		v1.POST("/identity/recover", s.writeLimitMiddleware(), s.handleIdentityRecover)

		// 管理员专属后台数据查看与修改接口（仅本机管理端口挂载，公网端口物理不存在 -> 404）
		if adminEnabled {
			admin := v1.Group("/admin", func(c *gin.Context) {
				setPrivateNoStore(c)
				c.Next()
			}, s.adminOnlyMiddleware())
			{
				s.registerMonitoring(admin)
				admin.GET("/overview", s.handleAdminOverview)
				admin.GET("/analytics", s.handleAdminAnalytics)
				admin.GET("/health-check", s.handleAdminHealthCheck)
				admin.GET("/site-settings", s.handleAdminGetSiteSettings)
				admin.PATCH("/site-settings", s.handleAdminUpdateSiteSettings)
				admin.GET("/system/status", s.handleAdminSystemStatus)
				admin.GET("/backup/sqlite", s.handleAdminBackupSQLite)
				admin.POST("/system/cleanup-thumbs", s.handleAdminCleanupOrphanThumbs)
				admin.GET("/conflicts", s.handleAdminListConflicts)
				admin.POST("/conflicts/resolve", s.handleAdminResolveConflict)
				admin.GET("/segments", s.handleAdminListSegments)
				admin.POST("/segments/batch", s.handleAdminBatchSegments)
				admin.GET("/segments/trash", s.handleAdminListTrashSegments)
				admin.DELETE("/segments/trash/purge", s.handleAdminPurgeTrash)
				admin.PATCH("/segments/:uuid", s.handleAdminPatchSegment)
				admin.DELETE("/segments/:uuid", s.handleDeleteSegment)
				admin.POST("/segments/:uuid/restore", s.handleAdminRestoreSegment)
				admin.POST("/segments/:uuid/lock", s.handleLockSegment)
				admin.GET("/claims", s.handleAdminListClaims)
				admin.POST("/claims/:id/revert", s.handleAdminRevertClaim)
				admin.GET("/ai-jobs", s.handleAdminListAIJobs)
				admin.POST("/ai-jobs/:sessionId/drafts/:draftId/dismiss", s.handleAdminDismissUnconfirmedDraft)
				admin.DELETE("/ai-jobs/:sessionId", s.handleAdminDeleteSessionAIJobs)
				admin.GET("/vision/tasks", s.handleAdminVisionTasks)
				admin.GET("/vision/labels", s.handleAdminVisionLabels)
				admin.GET("/datasets/labels", s.handleAdminVisionLabels)
				admin.GET("/ai/config", s.handleAdminGetAIConfig)
				admin.PATCH("/ai/config", s.handleAdminPatchAIConfig)
				admin.POST("/ai/test", s.handleAdminTestAI)
				admin.GET("/ai/usage", s.handleAdminGetAIUsage)
				admin.POST("/ai/reset-breaker", s.handleAdminResetAIBreaker)
				admin.GET("/alerts", s.handleAdminListAlerts)
				admin.POST("/alerts/:id/ack", s.handleAdminAckAlert)
				admin.POST("/alerts/ack-all", s.handleAdminAckAllAlerts)
				admin.GET("/alerts/channels", s.handleAdminGetAlertChannels)
				admin.PATCH("/alerts/channels", s.handleAdminPatchAlertChannels)
				admin.POST("/alerts/test", s.handleAdminTestAlertChannels)
				admin.GET("/sources/config", s.handleAdminGetSourcesConfig)
				admin.PATCH("/sources/config", s.handleAdminPatchSourcesConfig)
				admin.POST("/sources/preview-rules", s.handleAdminPreviewTitleRules)
				admin.GET("/tasks/overview", s.handleAdminTasksOverview)
				admin.GET("/tasks/ai", s.handleAdminListTaskAIJobs)
				admin.GET("/tasks/ai/:id/drafts", s.handleAdminGetAIJobDrafts)
				admin.POST("/tasks/ai/enqueue", s.handleAdminEnqueueAITasks)
				admin.POST("/tasks/ai/pause", s.handleAdminSetAIQueuePause)
				admin.POST("/tasks/ai/clear-queued", s.handleAdminClearQueuedAITasks)
				admin.POST("/tasks/ai/retry-failed", s.handleAdminRetryFailedAITasks)
				admin.POST("/tasks/ai/:id/cancel", s.handleAdminCancelAITask)
				admin.POST("/tasks/ai/:id/retry", s.handleAdminRetryAITask)
				admin.GET("/tasks/sync-runs", s.handleAdminListSyncTaskRuns)
				admin.GET("/votes", s.handleAdminListVotes)
				admin.GET("/contributors", s.handleAdminListContributors)
				admin.POST("/contributors/merge/preview", s.contributorMerge(true))
				admin.POST("/contributors/merge", s.contributorMerge(false))
				admin.PATCH("/contributors/:userId", s.handleAdminPatchContributor)
				admin.POST("/contributors/:userId/nuke", s.handleAdminNukeContributor)
				admin.GET("/ip-clusters", s.handleAdminIPClusters)
				admin.POST("/ip-clusters/:ipHash/shadowban", s.handleAdminShadowbanIPCluster)
				admin.POST("/sessions/merge", s.handleAdminMergeSessions)
				admin.POST("/sessions/auto-merge", s.handleAdminAutoMergeSplitSessions)
				admin.POST("/sessions/split", s.handleAdminSplitVideoToNewSession)
				admin.POST("/sessions/cleanup-empty", s.handleAdminCleanupEmptySessions)
				admin.PATCH("/sessions/:id", s.handleAdminPatchSession)
				admin.POST("/sessions/:id/refresh", s.handleAdminRefreshSession)
				admin.POST("/sessions/:id/recompute-offsets", s.handleAdminRecomputeSessionOffsets)
				admin.POST("/sessions/:id/bind-video", s.handleAdminBindVideoToSession)
				admin.PATCH("/videos/:bvid", s.handleAdminPatchVideo)
				admin.POST("/videos/:bvid/refresh", s.handleAdminRefreshVideo)
				admin.DELETE("/videos/:bvid", s.handleAdminDeleteVideo)
				admin.GET("/sync/policy", s.handleAdminGetSyncPolicy)
				admin.PATCH("/sync/policy", s.handleAdminPatchSyncPolicy)
				admin.POST("/sync/trigger", s.handleAdminTriggerSync)
				admin.GET("/games", s.handleAdminListGames)
				admin.POST("/games", s.handleAdminCreateGame)
				admin.GET("/games/duplicates", s.handleAdminDetectDuplicateGames)
				admin.POST("/games/merge/preview", s.handleAdminMergeGamesPreview)
				admin.POST("/games/merge", s.handleAdminMergeGames)
				admin.POST("/games/batch", s.handleAdminBatchGames)
				admin.POST("/games/enrich/preview", s.handleAdminEnrichGamesPreview)
				admin.POST("/games/enrich/apply", s.handleAdminEnrichGamesApply)
				admin.PATCH("/games/:id", s.handleAdminPatchGame)
				admin.DELETE("/games/:id", s.handleAdminDeleteGame)
				admin.POST("/games/:id/cover", s.handleAdminUploadGameCover)
				admin.GET("/feedback", s.handleAdminListFeedback)
				admin.PATCH("/feedback/:id", s.handleAdminPatchFeedback)
				admin.GET("/unconfirmed-requests", s.handleAdminListUnconfirmedRequests)
				admin.POST("/unconfirmed-requests/:id/dismiss", s.handleAdminDismissUnconfirmedRequest)
				admin.GET("/guestbook", s.handleAdminListGuestbook)
				admin.PATCH("/guestbook/settings", s.handleAdminUpdateGuestbookSettings)
				admin.PATCH("/guestbook/:id", s.handleAdminPatchGuestbookMessage)
				admin.DELETE("/guestbook/:id", s.handleAdminDeleteGuestbookMessage)
				admin.GET("/audit-logs", s.handleAdminAuditLogs)
				admin.GET("/export", s.handleAdminExportSnapshot)
				admin.GET("/telemetry/ui-preference", s.handleAdminGetUIPreferenceStats)
			}
		}

		// AI 视觉自动分析打标 & 外部离线解析导入（草稿预览只读开放；触发/导入/审核仅本机管理端口挂载）
		v1.GET("/ai/status", s.handleAIStatus)
		v1.GET("/sessions/:id/ai-drafts", s.handleGetSessionAIDrafts)
		if adminEnabled {
			v1.POST("/sessions/:id/ai-analyze", s.adminOnlyMiddleware(), s.writeLimitMiddleware(), s.handleStartSessionAIAnalysis)
			v1.POST("/sessions/:id/ai-prepare", s.adminOnlyMiddleware(), s.handlePrepareSessionAISheets)
			v1.POST("/sessions/:id/ai-drafts/import", s.adminOnlyMiddleware(), s.handleImportSessionAIDrafts)
			v1.POST("/sessions/:id/ai-drafts/adopt", s.adminOnlyMiddleware(), s.writeLimitMiddleware(), s.handleAdoptSessionAIDrafts)
			v1.POST("/sessions/:id/ai-drafts/:draftId/dismiss", s.adminOnlyMiddleware(), s.writeLimitMiddleware(), s.handleDismissSessionAIDraft)
			v1.PATCH("/sessions/:id/ai-drafts/:draftId", s.adminOnlyMiddleware(), s.writeLimitMiddleware(), s.handleUpdateSessionAIDraft)
		}

		// 视频、全分P贯通雪碧图与多源时间轴对齐接口（主动导入/同步/改偏移等运维操作仅本机管理端口注册，公网返回 404）
		v1.GET("/videos", s.handleListVideos)
		v1.GET("/videos/:bvid", s.handleGetVideo)
		v1.GET("/videos/:bvid/timeline-shots", s.handleGetVideoTimelineShots)
		v1.POST("/videos/:bvid/videoshot-cache", s.writeLimitMiddleware(), s.handleCacheVideoShots)
		v1.GET("/videos/:bvid/parts/:cid/videoshot", s.handleGetVideoshot)
		v1.GET("/sync/status", s.handleSyncStatus)
		if adminEnabled {
			v1.POST("/videos/import", s.adminOnlyMiddleware(), s.writeLimitMiddleware(), s.handleImportVideo)
			v1.POST("/videos/:bvid/align", s.adminOnlyMiddleware(), s.writeLimitMiddleware(), s.handleAlignVideo)
			v1.POST("/videos/:bvid/auto-align", s.adminOnlyMiddleware(), s.writeLimitMiddleware(), s.handleAutoVisualAlign)
			v1.POST("/videos/sync-up", s.adminOnlyMiddleware(), s.writeLimitMiddleware(), s.handleSyncUPVideos)
		}

		// 游戏字典与 Steam 海报墙接口
		v1.GET("/games", s.handleListGamesGallery)
		v1.GET("/games/search", s.handleSearchGames)
		v1.GET("/games/random-clip", s.handleRandomGameClip)
		v1.GET("/games/random-deck", s.handleRandomGameDeck)
		v1.GET("/games/:id", s.handleGetGameDetail)
		v1.POST("/games/steam", s.writeLimitMiddleware(), s.handleEnsureSteamGame)
		v1.POST("/games/custom", s.writeLimitMiddleware(), s.handleCreateCustomGame)

		// 协作广场 & 众包帮认未知游戏（统一待处理池、社区帮认求助发布、4帧预览图、认领提交）
		v1.GET("/collab/tasks", s.handleListCollabTasks)
		v1.GET("/unconfirmed-drafts", s.handleListUnconfirmedDrafts)
		v1.GET("/unconfirmed-thumbs/:filename", s.handleGetUnconfirmedThumb)
		v1.POST("/unconfirmed-requests", s.writeLimitMiddleware(), s.handleCreateUnconfirmedRequest)
		v1.POST("/unconfirmed-drafts/:sessionId/:draftId/identify", s.writeLimitMiddleware(), s.handleIdentifyUnconfirmedDraft)

		// SponsorBlock 式众包片段与投票接口（公网严格禁绝 DELETE/LOCK 指令，仅本机管理端口允许删除与锁定）
		v1.GET("/segments", s.handleGetSegments)
		v1.POST("/segments", s.writeLimitMiddleware(), s.handleCreateSegment)
		v1.POST("/segments/:uuid/vote", s.writeLimitMiddleware(), s.handleVoteSegment)
		v1.POST("/segments/:uuid/return-to-identify", s.writeLimitMiddleware(), s.handleReturnSegmentToIdentify)

		// 用户纠错反馈提交通道（游戏详情页与协作广场公开展示脱敏纠错、同感 +1、社区提议修正、原报错者核验结单；删除/强制覆盖仅限本机后台）
		v1.GET("/feedback/mine", s.handleListMyFeedback)
		v1.POST("/feedback", s.writeLimitMiddleware(), s.handleCreateFeedback)
		v1.POST("/feedback/:id/agree", s.writeLimitMiddleware(), s.handleAgreeFeedback)
		v1.POST("/feedback/:id/propose-fix", s.writeLimitMiddleware(), s.handleProposeFeedbackFix)
		v1.POST("/feedback/:id/confirm-resolved", s.writeLimitMiddleware(), s.handleConfirmFeedbackResolved)

		// 临时公开使用反馈留言区（公网仅允许查看与发表，删除/置顶/隐藏/回复/关闭开关仅限本机管理端口）
		v1.GET("/guestbook", s.handleListGuestbook)
		v1.POST("/guestbook", s.writeLimitMiddleware(), s.handleCreateGuestbookMessage)

		// 贡献榜 & 年度直播报告（公开只读）
		v1.GET("/contributors", s.handleListContributors)
		v1.GET("/contributors/leaderboard", s.handleGetContributorLeaderboard)
		v1.GET("/annual-report", s.handleGetAnnualReport)

		// 旧网页仍可能上报。在限流和写库前排除管理访问，未启用监控时也生效。
		telemetry := v1.Group("/telemetry", func(c *gin.Context) {
			if s.isManagementTraffic(c, listener) {
				setPrivateNoStore(c)
				c.AbortWithStatus(http.StatusNoContent)
				return
			}
			c.Next()
		})
		telemetry.POST("/ui-preference", s.writeLimitMiddleware(), s.handleReportUIPreference)
		telemetry.POST("/visits", s.handleReportVisit)
	}

	// 可选：单端口模式直接托管打包后的 Vue 前端 dist/（便于一键内网穿透或单二进制部署）
	if spa {
		r.NoRoute(func(c *gin.Context) {
			reqPath := c.Request.URL.Path
			if strings.HasPrefix(reqPath, "/api/") {
				c.JSON(http.StatusNotFound, gin.H{"error": "API route not found"})
				return
			}
			if strings.HasPrefix(reqPath, "/covers/") {
				c.Status(http.StatusNotFound)
				return
			}
			if !adminEnabled && (reqPath == "/admin" || strings.HasPrefix(reqPath, "/admin/")) {
				c.String(http.StatusNotFound, "404 page not found")
				return
			}
			clean := filepath.Clean(strings.TrimPrefix(reqPath, "/"))
			candidate := filepath.Join(distDir, clean)
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				if strings.HasPrefix(clean, "assets/") || strings.HasPrefix(clean, "assets\\") {
					c.Header("Cache-Control", "public, max-age=31536000, immutable")
				} else if strings.HasPrefix(clean, "covers/") || strings.HasPrefix(clean, "covers\\") ||
					clean == "logo.png" || clean == "favicon.png" || clean == "favicon.ico" || clean == "apple-touch-icon.png" {
					c.Header("Cache-Control", "public, max-age=86400")
				} else if clean == "index.html" {
					setPublicEdgeCache(c, 60)
				}
				c.File(candidate)
				return
			}
			setPublicEdgeCache(c, 60)
			c.File(filepath.Join(distDir, "index.html"))
		})
	}

	return r
}

func (s *Server) handleSiteInfo(c *gin.Context) {
	adminEnabled := c.GetBool(ctxKeyAdminEnabled)
	// 禁止 CDN 边缘缓存站内实时统计（特别是 unconfirmed_count / segments），依靠进程内 respCache（写操作即刻失效）避免公网回弹旧数字
	c.Header("Cache-Control", "no-cache")
	c.Header("CDN-Cache-Control", "no-store")
	cacheKey := "site_info:pub"
	if adminEnabled {
		cacheKey = "site_info:adm"
	}
	if s.respCache.ServeJSON(c, cacheKey) {
		return
	}

	var sessionCount, videoCount, gameCount int64
	db := s.db.WithContext(c.Request.Context())
	if queryFailed(c, db.Model(&model.StreamSession{}).Count(&sessionCount).Error) ||
		queryFailed(c, db.Model(&model.Video{}).Count(&videoCount).Error) {
		return
	}
	var allGames []model.Game
	if queryFailed(c, db.Select("id,type").Find(&allGames).Error) {
		return
	}
	nonCategoryIDs := make(map[uint]bool, len(allGames))
	for _, g := range allGames {
		if g.Type != model.GameTypeCategory {
			nonCategoryIDs[g.ID] = true
			gameCount++
		}
	}
	var manual []model.Segment
	if queryFailed(c, db.Select("session_id,start_time,end_time").Where("score > ? AND shadow_hidden = ?", service.HideScoreThreshold, false).Find(&manual).Error) {
		return
	}
	bySession := make(map[uint][]model.Segment)
	for _, seg := range manual {
		bySession[seg.SessionID] = append(bySession[seg.SessionID], seg)
	}
	humanSegCount := int64(len(manual))
	drafts, err := s.galleryDraftsForRequest(c)
	if queryFailed(c, err) {
		return
	}
	var aiVisibleCount int64
	for _, entry := range drafts.pending {
		if nonCategoryIDs[entry.GameID] && !aiDraftOverlapsHuman(entry.Draft.StartTime, entry.Draft.EndTime, bySession[entry.SessionID]) {
			aiVisibleCount++
		}
	}

	_, collabCounts, _, err := s.buildCollabTaskPool("")
	if queryFailed(c, err) {
		return
	}
	unconfirmedCount := int64(collabCounts.Identify)
	collabTaskCount := int64(collabCounts.All)
	totalVisibleSegments := humanSegCount + aiVisibleCount
	rtCfg := s.loadSiteRuntimeSettings()
	srcSnap := s.cfg.SnapshotRuntimeSources()
	for i := range srcSnap.BackupSources {
		src := &srcSnap.BackupSources[i]
		src.TitleRules = src.TitleRules.FilterOnly()
	}
	payload, err := marshalMonitored(c, gin.H{
		"target_up_mid":        srcSnap.TargetUPMID,
		"target_up_name":       srcSnap.TargetUPName,
		"official_remark":      srcSnap.OfficialRemark,
		"site_title":           rtCfg.SiteTitle,
		"gallery_title":        rtCfg.GalleryTitle,
		"official_series_id":   srcSnap.OfficialSeriesID,
		"official_title_rules": srcSnap.OfficialTitleRules.FilterOnly(),
		"backup_up_mid":        srcSnap.BackupUPMID,
		"backup_up_name":       srcSnap.BackupUPName,
		"backup_title_filter":  srcSnap.BackupTitleFilter,
		"backup_sources":       srcSnap.BackupSources,
		"pure_data_mode":       s.cfg.PureDataMode,
		"admin_enabled":        adminEnabled,
		"guestbook_mode":       rtCfg.GuestbookMode,
		"readonly_mode":        rtCfg.ReadonlyMode,
		"min_trust_write":      rtCfg.MinTrustWrite,
		"announcement":         rtCfg.Announcement,
		"announcement_level":   rtCfg.AnnouncementLevel,
		"stats": gin.H{
			"sessions":          sessionCount,
			"videos":            videoCount,
			"games":             gameCount,
			"segments":          totalVisibleSegments,
			"unconfirmed_count": unconfirmedCount,
			"collab_task_count": collabTaskCount,
		},
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.respCache.SetAndServeJSON(c, cacheKey, payload, min(30*time.Second, time.Until(drafts.expiresAt)))
}

func (s *Server) handleServeBrandAsset(c *gin.Context, filename string) {
	brandingDir := filepath.Join(s.cfg.EffectiveDataDir(), "branding")
	candidates := []string{
		filepath.Join(brandingDir, filename),
	}
	// 当站点仅自定义了 data/branding/logo.png 时，favicon / apple-touch-icon 自动复用该 logo，保持标签页图标与导航栏 Logo 一致
	if filename != "logo.png" {
		candidates = append(candidates, filepath.Join(brandingDir, "logo.png"))
	}
	if distDir := strings.TrimSpace(s.cfg.StaticDistDir); distDir != "" {
		candidates = append(candidates, filepath.Join(distDir, filename))
	}
	candidates = append(candidates,
		filepath.Join("..", "frontend", "public", filename),
		filepath.Join("frontend", "public", filename),
	)
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			c.Header("Cache-Control", "public, max-age=86400")
			c.File(p)
			return
		}
	}
	c.Status(http.StatusNotFound)
}

func (s *Server) extractPublicUserID(c *gin.Context) string {
	priv := strings.TrimSpace(c.GetHeader("X-Private-User-ID"))
	if len(priv) < 8 {
		return ""
	}
	return service.HashPrivateUserID(priv)
}

func (s *Server) isAdmin(c *gin.Context) bool {
	if !c.GetBool(ctxKeyAdminEnabled) {
		return false
	}
	if s.adminToken == "" {
		return false
	}
	token := strings.TrimSpace(c.GetHeader("X-Admin-Token"))
	if token == "" || len(token) != len(s.adminToken) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(token), []byte(s.adminToken)) == 1
}

func corsMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		// 允许网站前端及 B站油猴脚本 (https://www.bilibili.com) 跨域请求
		origin := c.GetHeader("Origin")
		if origin == "" {
			origin = "*"
		}
		c.Header("Access-Control-Allow-Origin", origin)
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Private-User-ID, X-Admin-Token, X-Lyco-Client, X-Lyco-Purpose")
		c.Header("Access-Control-Max-Age", "86400")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

// 轻量级 IP 写操作限流器，防止恶意刷片段或刷票（含过期桶惰性回收与容量上限保护，防止公网长期运行内存泄漏）
const defaultRateLimiterMaxEntries = 10000

type ipBucket struct {
	count   int
	resetAt time.Time
}

type ipRateLimiter struct {
	mu          sync.Mutex
	buckets     map[string]*ipBucket
	limit       int
	window      time.Duration
	maxEntries  int
	lastCleanup time.Time
	nowFn       func() time.Time
}

func newIPRateLimiter(limit int, window time.Duration) *ipRateLimiter {
	return &ipRateLimiter{
		buckets:     make(map[string]*ipBucket),
		limit:       limit,
		window:      window,
		maxEntries:  defaultRateLimiterMaxEntries,
		lastCleanup: time.Now(),
		nowFn:       time.Now,
	}
}

func (l *ipRateLimiter) cleanupLocked(now time.Time) {
	for ip, b := range l.buckets {
		if now.After(b.resetAt) {
			delete(l.buckets, ip)
		}
	}
	l.lastCleanup = now
}

func (l *ipRateLimiter) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	nowFn := l.nowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn()

	if now.Sub(l.lastCleanup) >= l.window || (l.maxEntries > 0 && len(l.buckets) >= l.maxEntries) {
		l.cleanupLocked(now)
	}

	b, ok := l.buckets[ip]
	if !ok || now.After(b.resetAt) {
		// 极端场景（如伪造大量源 IP）下兜底回收最先到期的条目，限制内存上界
		if !ok && l.maxEntries > 0 && len(l.buckets) >= l.maxEntries {
			var oldestIP string
			var oldestReset time.Time
			for k, v := range l.buckets {
				if oldestIP == "" || v.resetAt.Before(oldestReset) {
					oldestIP = k
					oldestReset = v.resetAt
				}
			}
			if oldestIP != "" {
				delete(l.buckets, oldestIP)
			}
		}
		l.buckets[ip] = &ipBucket{count: 1, resetAt: now.Add(l.window)}
		return true
	}
	if b.count >= l.limit {
		return false
	}
	b.count++
	return true
}

func (s *Server) writeLimitMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !s.limiter.allow(c.ClientIP()) {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "操作过于频繁，请稍后再试"})
			return
		}
		c.Next()
	}
}
