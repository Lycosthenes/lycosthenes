package api

import (
	"net/http"
	"time"

	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
)

type (
	annualReportResponse       = service.AnnualReportResponse
	contributorLeaderboardItem = service.ContributorLeaderboardItem
)

// GET /api/v1/annual-report — 公开只读年度直播报告（与首页游戏陈列馆保持同一全量统计口径，接入内存缓存）
func (s *Server) handleGetAnnualReport(c *gin.Context) {
	setPublicEdgeCache(c, 30)
	const cacheKey = "annual_report:v1"
	if s.respCache.ServeJSON(c, cacheKey) {
		return
	}

	reportSvc := service.NewReportService(s.db.WithContext(c.Request.Context()), s.consensus)
	payload, err := reportSvc.BuildAnnualReport()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	rawJSON, err := marshalMonitored(c, payload)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.respCache.SetAndServeJSON(c, cacheKey, rawJSON, 30*time.Second)
}

// GET /api/v1/contributors/leaderboard — 公开只读社区协作者荣誉榜（严格脱敏、防刷分过滤）
func (s *Server) handleGetContributorLeaderboard(c *gin.Context) {
	setPublicEdgeCache(c, 30)
	const cacheKey = "contrib_leaderboard:v1"
	if s.respCache.ServeJSON(c, cacheKey) {
		return
	}

	reportSvc := service.NewReportService(s.db.WithContext(c.Request.Context()), s.consensus)
	items, err := reportSvc.BuildContributorLeaderboard()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	rawJSON, err := marshalMonitored(c, gin.H{
		"total": len(items),
		"items": items,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.respCache.SetAndServeJSON(c, cacheKey, rawJSON, 30*time.Second)
}
