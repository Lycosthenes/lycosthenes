package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
)

func (s *Server) handleAIStatus(c *gin.Context) {
	c.JSON(http.StatusOK, s.aiSvc.GetStatus())
}

func (s *Server) handleGetSessionAIDrafts(c *gin.Context) {
	sid, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || sid == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的场次 ID"})
		return
	}
	job, err := s.aiSvc.GetWorkbenchAIJob(uint(sid))
	if queryFailed(c, err) {
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"job":    job,
		"status": s.aiSvc.GetStatus(),
	})
}

func (s *Server) handleStartSessionAIAnalysis(c *gin.Context) {
	sid, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || sid == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的场次 ID"})
		return
	}
	var req struct {
		BVID         string `json:"bvid"`
		IgnoreBudget bool   `json:"ignore_budget"`
	}
	_ = c.ShouldBindJSON(&req)

	job, err := s.aiSvc.StartAnalysisWithOptions(uint(sid), strings.TrimSpace(req.BVID), service.AnalysisOptions{
		IgnoreBudget: req.IgnoreBudget,
		IsAuto:       false,
	})
	if err != nil {
		var qErr *service.QuotaBlockedError
		if errors.As(err, &qErr) {
			c.JSON(http.StatusTooManyRequests, gin.H{
				"error":          qErr.Reason,
				"code":           "quota_exceeded",
				"circuit_broken": qErr.CircuitBroken,
			})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"job": job,
	})
}

func (s *Server) handlePrepareSessionAISheets(c *gin.Context) {
	sid, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || sid == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的场次 ID"})
		return
	}
	var req struct {
		BVID       string  `json:"bvid"`
		RangeStart float64 `json:"range_start"`
		RangeEnd   float64 `json:"range_end"`
		MaxFrames  int     `json:"max_frames"`
	}
	_ = c.ShouldBindJSON(&req)

	res, err := s.aiSvc.PrepareContactSheets(c.Request.Context(), uint(sid), strings.TrimSpace(req.BVID), req.RangeStart, req.RangeEnd, req.MaxFrames)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}

func (s *Server) handleImportSessionAIDrafts(c *gin.Context) {
	sid, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || sid == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的场次 ID"})
		return
	}
	var req service.ImportDraftInput
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求 JSON 格式错误: " + err.Error()})
		return
	}
	job, err := s.aiSvc.ImportAnalysisDrafts(c.Request.Context(), uint(sid), req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"job": job})
}

func draftWriteError(c *gin.Context, err error) {
	status := http.StatusBadRequest
	if errors.Is(err, service.ErrDraftChanged) {
		status = http.StatusConflict
	}
	c.JSON(status, gin.H{"error": err.Error()})
}

func (s *Server) handleAdoptSessionAIDrafts(c *gin.Context) {
	pubUserID := s.extractPublicUserID(c)
	if pubUserID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "缺少客户端匿名身份密钥 X-Private-User-ID"})
		return
	}

	sid, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || sid == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的场次 ID"})
		return
	}

	var req struct {
		DraftJobID    uint     `json:"draft_job_id"`
		DraftIDs      []string `json:"draft_ids"`      // 为空表示一键采纳全部待审核草稿
		MinConfidence int      `json:"min_confidence"` // 可选：仅采纳置信度 >= 此值的草稿
		Nickname      string   `json:"nickname"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "采纳参数无效"})
		return
	}

	res, err := s.aiSvc.AdoptDrafts(
		c.Request.Context(),
		uint(sid),
		req.DraftIDs,
		req.MinConfidence,
		pubUserID,
		req.Nickname,
		s.isAdmin(c),
		req.DraftJobID,
	)
	if err != nil {
		draftWriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func (s *Server) handleDismissSessionAIDraft(c *gin.Context) {
	sid, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || sid == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的场次 ID"})
		return
	}
	draftID := strings.TrimSpace(c.Param("draftId"))
	if draftID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少草稿 ID"})
		return
	}
	var req struct {
		DraftJobID uint `json:"draft_job_id"`
	}
	if c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "忽略参数无效"})
			return
		}
	}
	job, err := s.aiSvc.DismissDraft(uint(sid), draftID, req.DraftJobID)
	if err != nil {
		draftWriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"job": job})
}

func (s *Server) handleUpdateSessionAIDraft(c *gin.Context) {
	sid, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || sid == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的场次 ID"})
		return
	}
	draftID := strings.TrimSpace(c.Param("draftId"))
	if draftID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "缺少草稿 ID"})
		return
	}
	var req struct {
		DraftJobID uint     `json:"draft_job_id"`
		StartTime  *float64 `json:"start_time"`
		EndTime    *float64 `json:"end_time"`
		GameID     *uint    `json:"game_id"`
		SubTag     *string  `json:"sub_tag"`
		Note       *string  `json:"note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	job, err := s.aiSvc.UpdateDraft(uint(sid), draftID, req.StartTime, req.EndTime, req.GameID, req.SubTag, req.Note, req.DraftJobID)
	if err != nil {
		draftWriteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"job": job})
}
