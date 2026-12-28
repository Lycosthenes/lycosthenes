package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
)

type taskAIJobAttempt struct {
	ID            uint       `json:"id"`
	Attempt       int        `json:"attempt"`
	RetryOfJobID  uint       `json:"retry_of_job_id,omitempty"`
	BVID          string     `json:"bvid"`
	Provider      string     `json:"provider"`
	Model         string     `json:"model"`
	Status        string     `json:"status"`
	Stage         string     `json:"stage"`
	Trigger       string     `json:"trigger"`
	Summary       string     `json:"summary,omitempty"`
	DraftsCount   int        `json:"drafts_count"`
	InputTokens   int64      `json:"input_tokens"`
	OutputTokens  int64      `json:"output_tokens"`
	EstimatedCost float64    `json:"estimated_cost"`
	ErrorKind     string     `json:"error_kind,omitempty"`
	ErrorMsg      string     `json:"error_msg,omitempty"`
	StartedAt     *time.Time `json:"started_at,omitempty"`
	FinishedAt    *time.Time `json:"finished_at,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

type taskAIJobRow struct {
	ID               uint               `json:"id"`
	SessionID        uint               `json:"session_id"`
	StreamDate       string             `json:"stream_date"`
	SessionTitle     string             `json:"session_title"`
	BVID             string             `json:"bvid"`
	Provider         string             `json:"provider"`
	Model            string             `json:"model"`
	Status           string             `json:"status"`
	Stage            string             `json:"stage"`
	Progress         int                `json:"progress"`
	Trigger          string             `json:"trigger"`
	RetryOfJobID     uint               `json:"retry_of_job_id,omitempty"`
	Attempt          int                `json:"attempt"`
	SupersededBy     uint               `json:"superseded_by,omitempty"`
	SupersededStatus string             `json:"superseded_status,omitempty"`
	History          []taskAIJobAttempt `json:"history,omitempty"`
	Summary          string             `json:"summary,omitempty"`
	DraftsCount      int                `json:"drafts_count"`
	FramesAnalyzed   int                `json:"frames_analyzed"`
	InputTokens      int64              `json:"input_tokens"`
	OutputTokens     int64              `json:"output_tokens"`
	EstimatedCost    float64            `json:"estimated_cost"`
	ErrorKind        string             `json:"error_kind,omitempty"`
	ErrorMsg         string             `json:"error_msg,omitempty"`
	StartedAt        *time.Time         `json:"started_at,omitempty"`
	FinishedAt       *time.Time         `json:"finished_at,omitempty"`
	CreatedAt        time.Time          `json:"created_at"`
	UpdatedAt        time.Time          `json:"updated_at"`
}

// GET /api/v1/admin/tasks/overview — 任务中心总览：AI 队列状态、同步器实时状态、今日用量、近 24h 统计
func (s *Server) handleAdminTasksOverview(c *gin.Context) {
	setPrivateNoStore(c)
	diagnostics, err := s.diagnostics(c.Request.Context())
	if queryFailed(c, err) {
		return
	}
	var queueState service.AIQueueState
	var quotaSnap *service.AIQuotaSnapshot
	var aiStatus service.AIStatusInfo
	if s.aiSvc != nil {
		queueState = s.aiSvc.GetQueueState()
		var snap service.AIQuotaSnapshot
		aiStatus, snap = s.aiSvc.StatusAndQuota(queueState.RunningCount)
		quotaSnap = &snap
	}

	var syncStatus *service.SyncStatus
	var recentSyncRuns []model.SyncTaskRun
	if s.syncSvc != nil {
		st := s.syncSvc.GetStatus()
		syncStatus = &st
		recentSyncRuns, err = s.syncSvc.ListSyncTaskRuns(30)
		if queryFailed(c, err) {
			return
		}
	}

	var unackedAlerts int64
	if s.alertSvc != nil {
		unackedAlerts = s.alertSvc.CountUnacked()
	}

	c.JSON(http.StatusOK, gin.H{
		"diagnostics":    diagnostics,
		"ai_status":      aiStatus,
		"ai_queue":       queueState,
		"ai_quota":       quotaSnap,
		"sync_status":    syncStatus,
		"sync_runs":      recentSyncRuns,
		"unacked_alerts": unackedAlerts,
	})
}

// GET /api/v1/admin/tasks/ai?status=all|active|queued|running|done|failed|canceled&q=&limit=80&group=session|flat
func (s *Server) handleAdminListTaskAIJobs(c *gin.Context) {
	status := strings.ToLower(strings.TrimSpace(c.DefaultQuery("status", "all")))
	groupMode := strings.ToLower(strings.TrimSpace(c.DefaultQuery("group", "session")))
	if groupMode != "flat" {
		groupMode = "session"
	}
	q := strings.TrimSpace(c.Query("q"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "80"))
	if limit <= 0 || limit > 200 {
		limit = 80
	}

	db := s.db.WithContext(c.Request.Context())
	tx := db.Model(&model.AIAnalysisJob{})
	if groupMode == "session" {
		tx = tx.Scopes(service.LatestAIAttempts)
	}
	switch status {
	case "active":
		tx = tx.Where("status IN ?", []string{service.AIJobStatusRunning, service.AIJobStatusQueued})
	case service.AIJobStatusQueued, service.AIJobStatusRunning, service.AIJobStatusDone, service.AIJobStatusFailed, service.AIJobStatusCanceled:
		tx = tx.Where("status = ?", status)
	}

	var jobs []model.AIAnalysisJob
	// 优先把 running 与 queued 排在最前面，其余按最新 ID 倒序
	if queryFailed(c, tx.Order("CASE WHEN status = 'running' THEN 0 WHEN status = 'queued' THEN 1 ELSE 2 END ASC, id DESC").
		Limit(limit*2).
		Find(&jobs).Error) {
		return
	}

	sessIDs := make([]uint, 0, len(jobs))
	seenSID := make(map[uint]bool, len(jobs))
	for _, j := range jobs {
		if !seenSID[j.SessionID] {
			seenSID[j.SessionID] = true
			sessIDs = append(sessIDs, j.SessionID)
		}
	}
	sessMap := make(map[uint]model.StreamSession, len(sessIDs))
	if len(sessIDs) > 0 {
		var sessions []model.StreamSession
		if queryFailed(c, db.Where("id IN ?", sessIDs).Find(&sessions).Error) {
			return
		}
		for _, ss := range sessions {
			sessMap[ss.ID] = ss
		}
	}

	qLower := strings.ToLower(q)
	selectedJobs := make([]model.AIAnalysisJob, 0, len(jobs))
	selectedSIDSet := make(map[uint]bool, len(jobs))
	selectedSIDs := make([]uint, 0, len(jobs))
	for _, j := range jobs {
		ss := sessMap[j.SessionID]
		if qLower != "" {
			match := strings.Contains(strings.ToLower(ss.Title), qLower) ||
				strings.Contains(ss.StreamDate, qLower) ||
				strings.Contains(strings.ToLower(j.BVID), qLower) ||
				strings.Contains(strings.ToLower(j.Model), qLower) ||
				strings.Contains(strings.ToLower(j.ErrorMsg), qLower) ||
				strconv.FormatUint(uint64(j.SessionID), 10) == qLower ||
				strconv.FormatUint(uint64(j.ID), 10) == qLower ||
				(j.RetryOfJobID > 0 && strconv.FormatUint(uint64(j.RetryOfJobID), 10) == qLower)
			if !match {
				continue
			}
		}
		selectedJobs = append(selectedJobs, j)
		if !selectedSIDSet[j.SessionID] {
			selectedSIDSet[j.SessionID] = true
			selectedSIDs = append(selectedSIDs, j.SessionID)
		}
		if len(selectedJobs) >= limit {
			break
		}
	}

	// 一次性加载入选场次的完整尝试序列，计算历史折叠列表、准确尝试序号以及平铺视图下的被取代关系
	sessJobsAsc := make(map[uint][]*model.AIAnalysisJob, len(selectedSIDs))
	attempts := make(map[uint]*model.AIAnalysisJob)
	latestBySession := make(map[uint]*model.AIAnalysisJob, len(selectedSIDs))
	if len(selectedSIDs) > 0 {
		var allHist []model.AIAnalysisJob
		if queryFailed(c, db.Where("session_id IN ?", selectedSIDs).Order("id ASC").Find(&allHist).Error) {
			return
		}
		for i := range allHist {
			hj := &allHist[i]
			// 迁移时取消的重复记录保留在历史中，不取代实际任务，也不作为旧重试的前驱。
			if hj.ErrorKind != service.AIErrorDuplicate {
				if prev := latestBySession[hj.SessionID]; prev != nil && hj.Trigger == "retry" && hj.RetryOfJobID == 0 {
					hj.RetryOfJobID = prev.ID
				}
				latestBySession[hj.SessionID] = hj
			}
			sessJobsAsc[hj.SessionID] = append(sessJobsAsc[hj.SessionID], hj)
			hj.Attempt = max(hj.Attempt, len(sessJobsAsc[hj.SessionID]))
			attempts[hj.ID] = hj
		}
	}

	rows := make([]taskAIJobRow, 0, len(selectedJobs))
	for _, j := range selectedJobs {
		ss := sessMap[j.SessionID]
		draftsCount := strings.Count(j.DraftsJSON, `"start_time"`)
		if attempt := attempts[j.ID]; attempt != nil {
			j.Attempt, j.RetryOfJobID = attempt.Attempt, attempt.RetryOfJobID
		}

		row := taskAIJobRow{
			ID:             j.ID,
			SessionID:      j.SessionID,
			StreamDate:     ss.StreamDate,
			SessionTitle:   ss.Title,
			BVID:           j.BVID,
			Provider:       j.Provider,
			Model:          j.Model,
			Status:         j.Status,
			Stage:          j.Stage,
			Progress:       j.Progress,
			Trigger:        j.Trigger,
			RetryOfJobID:   j.RetryOfJobID,
			Attempt:        max(1, j.Attempt),
			Summary:        j.Summary,
			DraftsCount:    draftsCount,
			FramesAnalyzed: j.FramesAnalyzed,
			InputTokens:    j.InputTokens,
			OutputTokens:   j.OutputTokens,
			EstimatedCost:  j.EstimatedCost,
			ErrorKind:      j.ErrorKind,
			ErrorMsg:       j.ErrorMsg,
			StartedAt:      j.StartedAt,
			FinishedAt:     j.FinishedAt,
			CreatedAt:      j.CreatedAt,
			UpdatedAt:      j.UpdatedAt,
		}

		allList := sessJobsAsc[j.SessionID]
		if groupMode == "session" {
			if len(allList) > 1 {
				hist := make([]taskAIJobAttempt, 0, len(allList)-1)
				for i := len(allList) - 1; i >= 0; i-- {
					hj := allList[i]
					if hj.ID == j.ID {
						continue
					}
					hist = append(hist, taskAIJobAttempt{
						ID:            hj.ID,
						Attempt:       hj.Attempt,
						RetryOfJobID:  hj.RetryOfJobID,
						BVID:          hj.BVID,
						Provider:      hj.Provider,
						Model:         hj.Model,
						Status:        hj.Status,
						Stage:         hj.Stage,
						Trigger:       hj.Trigger,
						Summary:       hj.Summary,
						DraftsCount:   strings.Count(hj.DraftsJSON, `"start_time"`),
						InputTokens:   hj.InputTokens,
						OutputTokens:  hj.OutputTokens,
						EstimatedCost: hj.EstimatedCost,
						ErrorKind:     hj.ErrorKind,
						ErrorMsg:      hj.ErrorMsg,
						StartedAt:     hj.StartedAt,
						FinishedAt:    hj.FinishedAt,
						CreatedAt:     hj.CreatedAt,
						UpdatedAt:     hj.UpdatedAt,
					})
				}
				row.History = hist
			}
		} else if latest := latestBySession[j.SessionID]; latest != nil && latest.ID != j.ID {
			row.SupersededBy = latest.ID
			row.SupersededStatus = latest.Status
		}

		rows = append(rows, row)
	}

	var queueState service.AIQueueState
	if s.aiSvc != nil {
		queueState = s.aiSvc.GetQueueState()
	}

	c.JSON(http.StatusOK, gin.H{
		"items": rows,
		"queue": queueState,
		"group": groupMode,
	})
}

// POST /api/v1/admin/tasks/ai/enqueue — 批量将指定场次或最新未打标场次加入 AI 识别队列
func (s *Server) handleAdminEnqueueAITasks(c *gin.Context) {
	if s.aiSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "AI 服务未初始化"})
		return
	}
	var req service.BatchEnqueueRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
		return
	}
	res, err := s.aiSvc.EnqueueBatch(req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	s.writeAuditLog(c, "enqueue_ai_tasks", "ai_queue", fmt.Sprintf("count=%d", res.Enqueued),
		fmt.Sprintf("enqueued=%d skipped=%d recent=%d ignore_budget=%v", res.Enqueued, res.Skipped, req.RecentUntagged, req.IgnoreBudget))
	c.JSON(http.StatusOK, gin.H{
		"ok":     true,
		"result": res,
		"queue":  s.aiSvc.GetQueueState(),
	})
}

// POST /api/v1/admin/tasks/ai/pause — 暂停或恢复 AI 队列消费
func (s *Server) handleAdminSetAIQueuePause(c *gin.Context) {
	if s.aiSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "AI 服务未初始化"})
		return
	}
	var req struct {
		Paused bool `json:"paused"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	state, err := s.aiSvc.SetQueuePaused(req.Paused)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.writeAuditLog(c, "set_ai_queue_pause", "ai_queue", strconv.FormatBool(req.Paused), fmt.Sprintf("paused=%v", req.Paused))
	c.JSON(http.StatusOK, gin.H{"ok": true, "queue": state})
}

// POST /api/v1/admin/tasks/ai/clear-queued — 批量清空尚未开始的排队任务
func (s *Server) handleAdminClearQueuedAITasks(c *gin.Context) {
	if s.aiSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "AI 服务未初始化"})
		return
	}
	affected, err := s.aiSvc.ClearQueuedJobs()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.writeAuditLog(c, "clear_ai_queue", "ai_queue", "queued", fmt.Sprintf("canceled=%d", affected))
	c.JSON(http.StatusOK, gin.H{"ok": true, "canceled": affected, "queue": s.aiSvc.GetQueueState()})
}

// POST /api/v1/admin/tasks/ai/retry-failed — 一键重试近期失败的 AI 任务
func (s *Server) handleAdminRetryFailedAITasks(c *gin.Context) {
	if s.aiSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "AI 服务未初始化"})
		return
	}
	var req struct {
		Limit        int  `json:"limit"`
		IgnoreBudget bool `json:"ignore_budget"`
	}
	_ = c.ShouldBindJSON(&req)
	res, err := s.aiSvc.RetryFailedJobs(req.Limit, req.IgnoreBudget)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	s.writeAuditLog(c, "retry_failed_ai_tasks", "ai_queue", fmt.Sprintf("count=%d", res.Enqueued), fmt.Sprintf("enqueued=%d", res.Enqueued))
	c.JSON(http.StatusOK, gin.H{"ok": true, "result": res, "queue": s.aiSvc.GetQueueState()})
}

// POST /api/v1/admin/tasks/ai/:id/cancel — 取消单个排队中或运行中的 AI 任务
func (s *Server) handleAdminCancelAITask(c *gin.Context) {
	if s.aiSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "AI 服务未初始化"})
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的任务 ID"})
		return
	}
	job, err := s.aiSvc.CancelJob(uint(id))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	s.writeAuditLog(c, "cancel_ai_task", "ai_job", strconv.FormatUint(id, 10), fmt.Sprintf("session=%d", job.SessionID))
	c.JSON(http.StatusOK, gin.H{"ok": true, "job": job, "queue": s.aiSvc.GetQueueState()})
}

// POST /api/v1/admin/tasks/ai/:id/retry — 重试单个失败或已取消的 AI 任务
func (s *Server) handleAdminRetryAITask(c *gin.Context) {
	if s.aiSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "AI 服务未初始化"})
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的任务 ID"})
		return
	}
	var req struct {
		IgnoreBudget bool `json:"ignore_budget"`
	}
	_ = c.ShouldBindJSON(&req)
	job, err := s.aiSvc.RetryJob(uint(id), req.IgnoreBudget)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	s.writeAuditLog(c, "retry_ai_task", "ai_job", strconv.FormatUint(id, 10), fmt.Sprintf("new_job=%d session=%d", job.ID, job.SessionID))
	c.JSON(http.StatusOK, gin.H{"ok": true, "job": job, "queue": s.aiSvc.GetQueueState()})
}

// GET /api/v1/admin/tasks/ai/:id/drafts — 获取指定 AI 任务的草稿明细（含内部识别日志 evidence）
func (s *Server) handleAdminGetAIJobDrafts(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的任务 ID"})
		return
	}
	var job model.AIAnalysisJob
	if recordFailed(c, s.db.WithContext(c.Request.Context()).First(&job, uint(id)).Error, "未找到该 AI 任务") {
		return
	}
	var drafts []model.AIDraftSegment
	if strings.TrimSpace(job.DraftsJSON) != "" {
		if queryFailed(c, json.Unmarshal([]byte(job.DraftsJSON), &drafts)) {
			return
		}
	}
	if drafts == nil {
		drafts = []model.AIDraftSegment{}
	}
	c.JSON(http.StatusOK, gin.H{
		"job_id":     job.ID,
		"session_id": job.SessionID,
		"model":      job.Model,
		"provider":   job.Provider,
		"summary":    job.Summary,
		"drafts":     drafts,
	})
}

// GET /api/v1/admin/tasks/sync-runs — 获取最近的 B站同步与对账任务历史记录
func (s *Server) handleAdminListSyncTaskRuns(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "50"))
	if s.syncSvc == nil {
		c.JSON(http.StatusOK, gin.H{"items": []model.SyncTaskRun{}})
		return
	}
	runs, err := s.syncSvc.ListSyncTaskRuns(limit)
	if queryFailed(c, err) {
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"items":  runs,
		"status": s.syncSvc.GetStatus(),
	})
}
