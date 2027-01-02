package api

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/bilibili"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

var reAdminDate = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

func (s *Server) adminOnlyMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !s.isAdmin(c) {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"error": "需要管理员密钥 X-Admin-Token 才可执行此操作",
			})
			return
		}
		c.Next()
	}
}

// GET /api/v1/admin/overview — 验证管理员权限并返回全库运维与防捣乱概览
func (s *Server) handleAdminOverview(c *gin.Context) {
	var totalSessions, taggedSessions, totalVideos, totalGames, totalSegments, disputedSegments, lockedSegments, shadowSegments, totalContributors, shadowUsers, totalVotes, openFeedback, guestbookUnreplied int64
	s.db.Model(&model.StreamSession{}).Count(&totalSessions)
	s.db.Model(&model.Segment{}).Distinct("session_id").Where("shadow_hidden = ?", false).Count(&taggedSessions)
	s.db.Model(&model.Video{}).Count(&totalVideos)
	s.db.Model(&model.Game{}).Where("type != ?", model.GameTypeCategory).Count(&totalGames)
	s.db.Model(&model.Segment{}).Where("shadow_hidden = ?", false).Count(&totalSegments)
	s.db.Model(&model.Segment{}).Where("shadow_hidden = ? AND (downvotes > 0 OR score <= 0)", false).Count(&disputedSegments)
	s.db.Model(&model.Segment{}).Where("locked = ?", true).Count(&lockedSegments)
	s.db.Model(&model.Segment{}).Where("shadow_hidden = ?", true).Count(&shadowSegments)
	s.db.Model(&model.Contributor{}).Count(&totalContributors)
	s.db.Model(&model.Contributor{}).Where("shadowbanned = ?", true).Count(&shadowUsers)
	s.db.Model(&model.SegmentVote{}).Count(&totalVotes)
	s.db.Model(&model.FeedbackReport{}).Where("status = ?", "open").Count(&openFeedback)
	s.db.Model(&model.GuestbookMessage{}).
		Where("hidden = ? AND shadow_hidden = ? AND (admin_reply = '' OR admin_reply IS NULL)", false, false).
		Count(&guestbookUnreplied)

	var trashSegments, recentClaims24h, recentSegs24h int64
	since24h := time.Now().Add(-24 * time.Hour)
	s.db.Unscoped().Model(&model.Segment{}).Where("deleted_at IS NOT NULL").Count(&trashSegments)
	s.db.Model(&model.UnconfirmedClaimLog{}).Where("status = ? AND created_at >= ?", "active", since24h).Count(&recentClaims24h)
	s.db.Model(&model.Segment{}).Where("shadow_hidden = ? AND created_at >= ?", false, since24h).Count(&recentSegs24h)
	conflicts, _ := s.detectOverlapConflicts()
	activeUnconfirmed, _, _ := s.collectActiveUnconfirmedDrafts()
	rtCfg := s.loadSiteRuntimeSettings()

	tags, err := service.LoadSessionTags(s.db.WithContext(c.Request.Context()), nil)
	if queryFailed(c, err) {
		return
	}
	pendingAIDrafts := 0
	for _, tag := range tags {
		if tag.Pending > 0 {
			pendingAIDrafts++
		}
	}

	var aiRunning, aiQueued int64
	s.db.Model(&model.AIAnalysisJob{}).Where("status = ?", service.AIJobStatusRunning).Count(&aiRunning)
	s.db.Model(&model.AIAnalysisJob{}).Where("status = ?", service.AIJobStatusQueued).Count(&aiQueued)
	syncRunning := s.syncSvc != nil && s.syncSvc.GetStatus().Running

	c.JSON(http.StatusOK, gin.H{
		"ok":             true,
		"pure_data_mode": s.cfg.PureDataMode,
		"readonly_mode":  rtCfg.ReadonlyMode,
		"stats": gin.H{
			"total_sessions":      totalSessions,
			"tagged_sessions":     taggedSessions,
			"total_videos":        totalVideos,
			"total_games":         totalGames,
			"total_segments":      totalSegments,
			"disputed_segments":   disputedSegments,
			"locked_segments":     lockedSegments,
			"shadow_segments":     shadowSegments,
			"trash_segments":      trashSegments,
			"overlap_conflicts":   len(conflicts),
			"total_contributors":  totalContributors,
			"shadowbanned_users":  shadowUsers,
			"total_votes":         totalVotes,
			"pending_ai_sessions": pendingAIDrafts,
			"active_unconfirmed":  len(activeUnconfirmed),
			"recent_claims_24h":   recentClaims24h,
			"recent_segments_24h": recentSegs24h,
			"open_feedback":       openFeedback,
			"guestbook_unreplied": guestbookUnreplied,
			"unacked_alerts":      s.alertSvc.CountUnacked(),
			"ai_circuit_broken":   s.aiSvc != nil && s.aiSvc.LoadAIConfig().CircuitBroken,
			"ai_running_jobs":     aiRunning,
			"ai_queued_jobs":      aiQueued,
			"sync_running":        syncRunning,
		},
	})
}

// GET /api/v1/admin/segments?filter=all|disputed|locked|shadow&q=...
func (s *Server) handleAdminListSegments(c *gin.Context) {
	filter := strings.TrimSpace(c.DefaultQuery("filter", "all"))
	q := strings.TrimSpace(c.Query("q"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}

	tx := s.db.Model(&model.Segment{}).Preload("Game.Parent")
	switch filter {
	case "disputed":
		tx = tx.Where("shadow_hidden = ? AND (downvotes > 0 OR score <= 0)", false)
	case "locked":
		tx = tx.Where("locked = ?", true)
	case "shadow":
		tx = tx.Where("shadow_hidden = ?", true)
	}
	if q != "" {
		like := "%" + q + "%"
		tx = tx.Joins("LEFT JOIN games ON games.id = segments.game_id").
			Where("segments.bvid LIKE ? OR segments.sub_tag LIKE ? OR segments.note LIKE ? OR segments.submitter_id LIKE ? OR games.name LIKE ?", like, like, like, like, like)
	}

	var segs []model.Segment
	if err := tx.Order("segments.created_at DESC").Limit(limit).Find(&segs).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// 关联场次信息 & 提交者信誉信息
	sessIDs := make([]uint, 0)
	userIDs := make([]string, 0)
	for _, seg := range segs {
		sessIDs = append(sessIDs, seg.SessionID)
		userIDs = append(userIDs, seg.SubmitterID)
	}
	sessMap := make(map[uint]model.StreamSession)
	if len(sessIDs) > 0 {
		var sessions []model.StreamSession
		s.db.Where("id IN ?", sessIDs).Find(&sessions)
		for _, ss := range sessions {
			sessMap[ss.ID] = ss
		}
	}
	contribMap := make(map[string]model.Contributor)
	if len(userIDs) > 0 {
		var contribs []model.Contributor
		s.db.Where("user_id IN ?", userIDs).Find(&contribs)
		for _, ct := range contribs {
			contribMap[ct.UserID] = ct
		}
	}

	type adminSegRow struct {
		model.Segment
		SessionDate        string `json:"session_date"`
		SessionTitle       string `json:"session_title"`
		SubmitterNickname  string `json:"submitter_nickname"`
		SubmitterTrust     int    `json:"submitter_trust_level"`
		SubmitterShadowban bool   `json:"submitter_shadowbanned"`
	}
	rows := make([]adminSegRow, 0, len(segs))
	for _, seg := range segs {
		ss := sessMap[seg.SessionID]
		ct := contribMap[seg.SubmitterID]
		rows = append(rows, adminSegRow{
			Segment:            seg,
			SessionDate:        ss.StreamDate,
			SessionTitle:       ss.Title,
			SubmitterNickname:  ct.Nickname,
			SubmitterTrust:     ct.TrustLevel,
			SubmitterShadowban: ct.Shadowbanned,
		})
	}
	c.JSON(http.StatusOK, gin.H{"items": rows})
}

// PATCH /api/v1/admin/segments/:uuid — 管理员直接修改任意切片字段
func (s *Server) handleAdminPatchSegment(c *gin.Context) {
	segUUID := strings.TrimSpace(c.Param("uuid"))
	var seg model.Segment
	if err := s.db.Where("uuid = ?", segUUID).First(&seg).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "切片不存在"})
		return
	}

	var req struct {
		StartTime    *float64 `json:"start_time"`
		EndTime      *float64 `json:"end_time"`
		GameID       *uint    `json:"game_id"`
		SubTag       *string  `json:"sub_tag"`
		Note         *string  `json:"note"`
		Locked       *bool    `json:"locked"`
		ShadowHidden *bool    `json:"shadow_hidden"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if req.StartTime != nil {
		seg.StartTime = *req.StartTime
	}
	if req.EndTime != nil {
		seg.EndTime = *req.EndTime
	}
	if seg.EndTime <= seg.StartTime+1 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "结束时间必须大于开始时间"})
		return
	}
	if req.GameID != nil {
		var g model.Game
		if err := s.db.First(&g, *req.GameID).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "指定游戏不存在"})
			return
		}
		seg.GameID = g.ID
	}
	if req.SubTag != nil {
		seg.SubTag = strings.TrimSpace(*req.SubTag)
	}
	if req.Note != nil {
		seg.Note = strings.TrimSpace(*req.Note)
	}
	if req.Locked != nil {
		seg.Locked = *req.Locked
	}
	if req.ShadowHidden != nil {
		seg.ShadowHidden = *req.ShadowHidden
	}

	if err := s.db.Save(&seg).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.consensus.InvalidateSession(seg.SessionID)
	s.db.Preload("Game.Parent").First(&seg, "uuid = ?", seg.UUID)
	s.writeAuditLog(c, "patch_segment", "segment", seg.UUID, fmt.Sprintf("game=%d [%.0f..%.0f] locked=%v hidden=%v", seg.GameID, seg.StartTime, seg.EndTime, seg.Locked, seg.ShadowHidden))
	c.JSON(http.StatusOK, seg)
}

// GET /api/v1/admin/votes — 查看最近投票明细（含脱敏 IP 哈希与权重）
func (s *Server) handleAdminListVotes(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	if limit <= 0 || limit > 300 {
		limit = 100
	}
	var votes []model.SegmentVote
	s.db.Order("updated_at DESC").Limit(limit).Find(&votes)
	c.JSON(http.StatusOK, gin.H{"items": votes})
}

// GET /api/v1/admin/contributors — 查看全量贡献者与防捣乱状态
func (s *Server) handleAdminListContributors(c *gin.Context) {
	var list []model.Contributor
	s.db.Order("shadowbanned DESC, trust_level DESC, total_segments DESC, updated_at DESC").Limit(200).Find(&list)
	c.JSON(http.StatusOK, gin.H{"items": list})
}

// PATCH /api/v1/admin/contributors/:userId — 修改贡献者信任等级 / 信誉分 / Shadowban 影子屏蔽
func (s *Server) handleAdminPatchContributor(c *gin.Context) {
	uid := strings.TrimSpace(c.Param("userId"))
	var contrib model.Contributor
	if err := s.db.Where("user_id = ?", uid).First(&contrib).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "贡献者不存在"})
		return
	}
	var req struct {
		Nickname     *string `json:"nickname"`
		TrustLevel   *int    `json:"trust_level"`
		Reputation   *int    `json:"reputation"`
		Shadowbanned *bool   `json:"shadowbanned"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.Nickname != nil {
		contrib.Nickname = strings.TrimSpace(*req.Nickname)
	}
	oldLevel, oldBan := contrib.TrustLevel, contrib.Shadowbanned
	if req.TrustLevel != nil {
		if *req.TrustLevel < model.TrustNewbie || *req.TrustLevel > model.TrustAdmin {
			c.JSON(400, gin.H{"error": "信任等级必须在 0 至 4 之间"})
			return
		}
		contrib.TrustLevel = *req.TrustLevel
	}
	if req.Reputation != nil {
		contrib.Reputation = *req.Reputation
	}
	if req.Shadowbanned != nil {
		contrib.Shadowbanned = *req.Shadowbanned
	}
	changedAccess := contrib.TrustLevel != oldLevel || contrib.Shadowbanned != oldBan
	actor := s.extractPublicUserID(c)
	if actor == "" {
		actor = "admin-token"
	}
	detail := fmt.Sprintf("trust=%d->%d rep=%d shadowbanned=%v->%v", oldLevel, contrib.TrustLevel, contrib.Reputation, oldBan, contrib.Shadowbanned)
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&contrib).Error; err != nil {
			return err
		}
		if changedAccess && oldLevel >= model.TrustModerator {
			if err := releaseModeratorTasks(tx, uid); err != nil {
				return err
			}
		}
		return tx.Create(&model.AuditLog{ActorID: actor, Action: "patch_contributor", TargetType: "contributor", TargetID: uid, Detail: detail}).Error
	})
	if err != nil {
		c.JSON(500, gin.H{"error": "权限更新未保存，请重试"})
		return
	}
	if changedAccess {
		s.revokeModeration(uid)
	}
	c.JSON(http.StatusOK, contrib)
}

// POST /api/v1/admin/contributors/:userId/nuke — 一键影子屏蔽并回滚某恶意用户的全部切片与投票
func (s *Server) handleAdminNukeContributor(c *gin.Context) {
	uid := strings.TrimSpace(c.Param("userId"))
	var contrib model.Contributor
	if err := s.db.Where("user_id = ?", uid).First(&contrib).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "贡献者不存在"})
		return
	}

	affectedSessions := make(map[uint]bool)
	var hiddenSegs int64
	var hiddenVotes int64

	err := s.db.Transaction(func(tx *gorm.DB) error {
		if contrib.TrustLevel >= model.TrustModerator {
			if err := releaseModeratorTasks(tx, uid); err != nil {
				return err
			}
		}
		contrib.Shadowbanned = true
		contrib.TrustLevel = model.TrustNewbie
		if err := tx.Save(&contrib).Error; err != nil {
			return err
		}

		// 1. 隐藏该用户提交的所有未锁定切片
		var segs []model.Segment
		tx.Where("submitter_id = ? AND locked = ?", uid, false).Find(&segs)
		for _, sg := range segs {
			affectedSessions[sg.SessionID] = true
		}
		res1 := tx.Model(&model.Segment{}).Where("submitter_id = ? AND locked = ?", uid, false).Update("shadow_hidden", true)
		hiddenSegs = res1.RowsAffected

		// 2. 隐藏该用户的所有投票并重算受影响切片的共识分
		var votes []model.SegmentVote
		tx.Where("user_id = ? AND shadow_hidden = ?", uid, false).Find(&votes)
		res2 := tx.Model(&model.SegmentVote{}).Where("user_id = ?", uid).Update("shadow_hidden", true)
		hiddenVotes = res2.RowsAffected

		recalcUUIDs := make(map[string]bool)
		for _, v := range votes {
			recalcUUIDs[v.SegmentUUID] = true
		}
		for segUUID := range recalcUUIDs {
			var seg model.Segment
			if err := tx.Where("uuid = ?", segUUID).First(&seg).Error; err == nil {
				affectedSessions[seg.SessionID] = true
				_ = recalcSegmentVotes(tx, &seg)
			}
		}
		return nil
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	for sid := range affectedSessions {
		s.consensus.InvalidateSession(sid)
	}
	s.revokeModeration(uid)
	s.writeAuditLog(c, "nuke_contributor", "contributor", uid, fmt.Sprintf("shadowbanned=true hidden_segs=%d hidden_votes=%d", hiddenSegs, hiddenVotes))
	c.JSON(http.StatusOK, gin.H{
		"ok":           true,
		"hidden_segs":  hiddenSegs,
		"hidden_votes": hiddenVotes,
		"contributor":  contrib,
	})
}

// POST /api/v1/admin/sessions/merge — 将源场次的视频与切片全部合并进目标场次
func (s *Server) handleAdminMergeSessions(c *gin.Context) {
	var req struct {
		SourceSessionID uint `json:"source_session_id" binding:"required"`
		TargetSessionID uint `json:"target_session_id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.SourceSessionID == req.TargetSessionID {
		c.JSON(http.StatusBadRequest, gin.H{"error": "需要指定两个不同的场次 ID"})
		return
	}
	var src, dst model.StreamSession
	if err := s.db.First(&src, req.SourceSessionID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "源场次不存在"})
		return
	}
	if err := s.db.First(&dst, req.TargetSessionID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "目标场次不存在"})
		return
	}

	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := service.RequireIdleAISessions(tx, src.ID, dst.ID); err != nil {
			return err
		}
		if err := tx.Model(&model.Video{}).Where("session_id = ?", src.ID).Update("session_id", dst.ID).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.Segment{}).Where("session_id = ?", src.ID).Update("session_id", dst.ID).Error; err != nil {
			return err
		}
		if err := tx.Model(&model.AIAnalysisJob{}).Where("session_id = ?", src.ID).Update("session_id", dst.ID).Error; err != nil {
			return err
		}
		return tx.Delete(&src).Error
	})
	if errors.Is(err, service.ErrAISessionBusy) {
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.consensus.InvalidateSession(src.ID)
	s.consensus.InvalidateSession(dst.ID)
	s.writeAuditLog(c, "merge_sessions", "session", fmt.Sprintf("%d->%d", src.ID, dst.ID), fmt.Sprintf("%s => %s", src.Title, dst.Title))
	c.JSON(http.StatusOK, gin.H{"ok": true, "target_session_id": dst.ID})
}

// POST /api/v1/admin/sessions/auto-merge — 幂等扫描并合并因断播重连、跨零点断流（00~05点场）导致的拆分场次，并自动重算多段官方 offset_sec
func (s *Server) handleAdminAutoMergeSplitSessions(c *gin.Context) {
	mergedCount, offsetUpdated, details, err := s.syncSvc.AutoRepairSplitSessions()
	if writeFailed(c, err) {
		return
	}
	s.writeAuditLog(c, "auto_merge_sessions", "session", "batch", fmt.Sprintf("merged=%d offsets=%d", mergedCount, offsetUpdated))
	c.JSON(http.StatusOK, gin.H{
		"ok":             true,
		"merged_count":   mergedCount,
		"offset_updated": offsetUpdated,
		"details":        details,
	})
}

// PATCH /api/v1/admin/sessions/:id — 管理员编辑直播场次日期与标题（同步旗下视频的 stream_date）
func (s *Server) handleAdminPatchSession(c *gin.Context) {
	sid, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || sid == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的场次 ID"})
		return
	}
	var sess model.StreamSession
	if err := s.db.First(&sess, uint(sid)).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "场次不存在"})
		return
	}
	var req struct {
		StreamDate           *string `json:"stream_date"`
		Title                *string `json:"title"`
		CompletenessOverride *string `json:"completeness_override"`
		CompletenessNote     *string `json:"completeness_note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	dateChanged := false
	if req.StreamDate != nil {
		d := strings.TrimSpace(*req.StreamDate)
		if !reAdminDate.MatchString(d) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "直播日期格式须为 YYYY-MM-DD"})
			return
		}
		if d != sess.StreamDate {
			sess.StreamDate = d
			dateChanged = true
		}
	}
	if req.Title != nil && strings.TrimSpace(*req.Title) != "" {
		sess.Title = strings.TrimSpace(*req.Title)
	}
	if req.CompletenessOverride != nil {
		ov := strings.TrimSpace(*req.CompletenessOverride)
		switch ov {
		case "", "complete", "missing_official", "force_updating":
			sess.CompletenessOverride = ov
		default:
			c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 completeness_override 值"})
			return
		}
	}
	if req.CompletenessNote != nil {
		note := strings.TrimSpace(*req.CompletenessNote)
		if len([]rune(note)) > 200 {
			note = string([]rune(note)[:200])
		}
		sess.CompletenessNote = note
	}
	err = s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&sess).Error; err != nil {
			return err
		}
		if dateChanged {
			if err := tx.Model(&model.Video{}).Where("session_id = ?", sess.ID).Update("stream_date", sess.StreamDate).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if s.consensus != nil {
		s.consensus.InvalidateSession(sess.ID)
	}
	s.invalidateCommitted(c, cacheScopeSessions)
	s.writeAuditLog(c, "patch_session", "session", strconv.FormatUint(sid, 10), fmt.Sprintf("date=%s title=%s", sess.StreamDate, sess.Title))
	c.JSON(http.StatusOK, sess)
}

// POST /api/v1/admin/sessions/:id/recompute-offsets — 单场按第三方分P时钟与尾段时长重算官方回放 offset_sec
func (s *Server) handleAdminRecomputeSessionOffsets(c *gin.Context) {
	sid, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || sid == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的场次 ID"})
		return
	}
	var sess model.StreamSession
	if err := s.db.First(&sess, uint(sid)).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "场次不存在"})
		return
	}
	var vids []model.Video
	if queryFailed(c, s.db.Preload("Parts", service.PreloadTimelineParts).Where("session_id = ?", sess.ID).Find(&vids).Error) {
		return
	}
	updates := service.SessionOffsetChanges(vids)
	updatedList := make([]gin.H, 0, len(updates))
	vidByID := make(map[uint]model.Video, len(vids))
	for _, v := range vids {
		vidByID[v.ID] = v
	}
	for vidID, newOff := range updates {
		res := s.db.Model(&model.Video{}).Where("id = ? AND session_id = ? AND offset_sec = ? AND (sync_status IS NULL OR sync_status <> ?)", vidID, sess.ID, vidByID[vidID].OffsetSec, model.VideoSyncLocked).Update("offset_sec", newOff)
		if queryFailed(c, res.Error) {
			return
		}
		if res.RowsAffected == 1 {
			v := vidByID[vidID]
			updatedList = append(updatedList, gin.H{
				"bvid":       v.BVID,
				"old_offset": v.OffsetSec,
				"new_offset": newOff,
			})
		}
	}
	if len(updatedList) > 0 {
		if s.consensus != nil {
			s.consensus.InvalidateSession(sess.ID)
		}
		s.invalidateCommitted(c, cacheScopeSessions)
		s.writeAuditLog(c, "recompute_offsets", "session", strconv.FormatUint(sid, 10), fmt.Sprintf("updated=%d", len(updatedList)))
	}
	c.JSON(http.StatusOK, gin.H{
		"ok":             true,
		"session_id":     sess.ID,
		"offset_updated": len(updatedList),
		"changes":        updatedList,
	})
}

// POST /api/v1/admin/sessions/:id/bind-video — 将已有 BV 改绑至本场，或由本机后台直接拉取新 BV 并绑定到本场
func (s *Server) handleAdminBindVideoToSession(c *gin.Context) {
	sid, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || sid == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的场次 ID"})
		return
	}
	var targetSess model.StreamSession
	if err := s.db.First(&targetSess, uint(sid)).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "目标场次不存在"})
		return
	}
	var req struct {
		Input      string   `json:"input" binding:"required"`
		SourceType string   `json:"source_type"`
		Variant    string   `json:"variant"`
		OffsetSec  *float64 `json:"offset_sec"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请提供有效的 BV 号或 B站视频链接"})
		return
	}
	bvid, err := bilibili.ExtractBVID(req.Input)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无法解析 BV 号：" + err.Error()})
		return
	}

	var existing model.Video
	if s.db.Where("bvid = ?", bvid).First(&existing).Error == nil {
		oldSessID := existing.SessionID
		existing.SessionID = targetSess.ID
		existing.StreamDate = targetSess.StreamDate
		if req.SourceType == model.SourceOfficial || req.SourceType == model.SourceThirdParty {
			existing.SourceType = req.SourceType
		}
		if req.Variant == model.VariantOfficial || req.Variant == model.VariantClean || req.Variant == model.VariantDanmaku {
			existing.Variant = req.Variant
		}
		if req.OffsetSec != nil {
			existing.OffsetSec = *req.OffsetSec
		}
		if err := s.db.Save(&existing).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if s.consensus != nil {
			s.consensus.InvalidateSession(oldSessID)
			s.consensus.InvalidateSession(targetSess.ID)
		}
		s.invalidateCommitted(c, cacheScopeSessions)
		s.writeAuditLog(c, "bind_video_rebind", "video", bvid, fmt.Sprintf("session %d -> %d offset=%.1f variant=%s", oldSessID, targetSess.ID, existing.OffsetSec, existing.Variant))
		c.JSON(http.StatusOK, gin.H{
			"ok":     true,
			"action": "rebound",
			"video":  existing,
		})
		return
	}

	if s.syncSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "同步服务未初始化，无法拉取未入库的新 BV"})
		return
	}
	opts := service.UpsertVideoOpts{
		SessionID:  targetSess.ID,
		StreamDate: targetSess.StreamDate,
	}
	if req.SourceType == model.SourceOfficial || req.SourceType == model.SourceThirdParty {
		opts.SourceType = req.SourceType
	}
	if req.OffsetSec != nil {
		opts.OffsetSec = *req.OffsetSec
	}
	video, err := s.syncSvc.UpsertVideoByBVID(c.Request.Context(), bvid, opts)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "拉取 B站视频信息失败：" + err.Error()})
		return
	}
	if req.Variant == model.VariantOfficial || req.Variant == model.VariantClean || req.Variant == model.VariantDanmaku {
		video.Variant = req.Variant
		if err := s.db.Model(video).Update("variant", video.Variant).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		s.invalidateCommitted(c, cacheScopeSessions)
	} else {
		// UpsertVideoByBVID 已在提交后通知。
		c.Set(cacheCommittedKey, true)
	}
	s.writeAuditLog(c, "bind_video_import", "video", bvid, fmt.Sprintf("imported into session=%d variant=%s offset=%.1f", targetSess.ID, video.Variant, video.OffsetSec))
	c.JSON(http.StatusOK, gin.H{
		"ok":     true,
		"action": "imported",
		"video":  video,
	})
}

// PATCH /api/v1/admin/videos/:bvid — 管理员修正视频偏移、来源类型、版本形态、标题或归属场次
func (s *Server) handleAdminPatchVideo(c *gin.Context) {
	bvid := strings.TrimSpace(c.Param("bvid"))
	var video model.Video
	if err := s.db.Where("bvid = ?", bvid).First(&video).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "视频不存在"})
		return
	}
	var req struct {
		OffsetSec  *float64 `json:"offset_sec"`
		SourceType *string  `json:"source_type"`
		Variant    *string  `json:"variant"`
		SyncStatus *string  `json:"sync_status"`
		Title      *string  `json:"title"`
		SessionID  *uint    `json:"session_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	oldSess := video.SessionID
	if req.OffsetSec != nil {
		video.OffsetSec = *req.OffsetSec
	}
	if req.SourceType != nil && (*req.SourceType == model.SourceOfficial || *req.SourceType == model.SourceThirdParty) {
		video.SourceType = *req.SourceType
		if video.SourceType == model.SourceOfficial && req.Variant == nil {
			video.Variant = model.VariantOfficial
		}
	}
	if req.Variant != nil && (*req.Variant == model.VariantOfficial || *req.Variant == model.VariantClean || *req.Variant == model.VariantDanmaku) {
		video.Variant = *req.Variant
	}
	if req.SyncStatus != nil {
		st := strings.TrimSpace(*req.SyncStatus)
		if st == model.VideoSyncUpdating || st == model.VideoSyncSettled || st == model.VideoSyncLocked {
			video.SyncStatus = st
		} else {
			c.JSON(http.StatusBadRequest, gin.H{"error": "无效的 sync_status 值（仅支持 updating/settled/locked）"})
			return
		}
	}
	if req.Title != nil && strings.TrimSpace(*req.Title) != "" {
		video.Title = strings.TrimSpace(*req.Title)
	}
	if req.SessionID != nil && *req.SessionID > 0 && *req.SessionID != video.SessionID {
		var targetSess model.StreamSession
		if err := s.db.First(&targetSess, *req.SessionID).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("目标场次 #%d 不存在", *req.SessionID)})
			return
		}
		video.SessionID = targetSess.ID
		video.StreamDate = targetSess.StreamDate
	}
	if err := s.db.Save(&video).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if s.consensus != nil {
		s.consensus.InvalidateSession(oldSess)
		s.consensus.InvalidateSession(video.SessionID)
	}
	s.invalidateCommitted(c, cacheScopeSessions)
	s.writeAuditLog(c, "patch_video", "video", video.BVID, fmt.Sprintf("offset=%.1f source=%s variant=%s sync=%s session=%d", video.OffsetSec, video.SourceType, video.Variant, video.SyncStatus, video.SessionID))
	c.JSON(http.StatusOK, video)
}

// GET /api/v1/admin/sync/policy — 查看后台主动同步状态与热配置策略
func (s *Server) handleAdminGetSyncPolicy(c *gin.Context) {
	if s.syncSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "同步服务未初始化"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"policy": s.syncSvc.GetPolicy(),
		"status": s.syncSvc.GetStatus(),
	})
}

// PATCH /api/v1/admin/sync/policy — 热修改后台同步策略（立即生效无需重启）
func (s *Server) handleAdminPatchSyncPolicy(c *gin.Context) {
	if s.syncSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "同步服务未初始化"})
		return
	}
	cur := s.syncSvc.GetPolicy()
	var req struct {
		AutoSyncEnabled           *bool `json:"auto_sync_enabled"`
		ScanIntervalMinutes       *int  `json:"scan_interval_minutes"`
		UpdatingRefreshMinutes    *int  `json:"updating_refresh_minutes"`
		SettleQuietHours          *int  `json:"settle_quiet_hours"`
		MissingGraceHours         *int  `json:"missing_grace_hours"`
		DurationMismatchMinutes   *int  `json:"duration_mismatch_minutes"`
		RecentReconcileDays       *int  `json:"recent_reconcile_days"`
		FullReconcileEnabled      *bool `json:"full_reconcile_enabled"`
		FullReconcileIntervalDays *int  `json:"full_reconcile_interval_days"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.AutoSyncEnabled != nil {
		cur.AutoSyncEnabled = *req.AutoSyncEnabled
	}
	if req.ScanIntervalMinutes != nil {
		cur.ScanIntervalMinutes = *req.ScanIntervalMinutes
	}
	if req.UpdatingRefreshMinutes != nil {
		cur.UpdatingRefreshMinutes = *req.UpdatingRefreshMinutes
	}
	if req.SettleQuietHours != nil {
		cur.SettleQuietHours = *req.SettleQuietHours
	}
	if req.MissingGraceHours != nil {
		cur.MissingGraceHours = *req.MissingGraceHours
	}
	if req.DurationMismatchMinutes != nil {
		cur.DurationMismatchMinutes = *req.DurationMismatchMinutes
	}
	if req.RecentReconcileDays != nil {
		cur.RecentReconcileDays = *req.RecentReconcileDays
	}
	if req.FullReconcileEnabled != nil {
		cur.FullReconcileEnabled = *req.FullReconcileEnabled
	}
	if req.FullReconcileIntervalDays != nil {
		cur.FullReconcileIntervalDays = *req.FullReconcileIntervalDays
	}
	saved, err := s.syncSvc.UpdatePolicy(cur)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.invalidateCommitted(c, cacheScopeSessions)
	s.writeAuditLog(c, "patch_sync_policy", "sync", "policy", fmt.Sprintf("auto=%v scan=%dm upd=%dm quiet=%dh grace=%dh mismatch=%dm recent=%dd full=%v(%dd)",
		saved.AutoSyncEnabled, saved.ScanIntervalMinutes, saved.UpdatingRefreshMinutes, saved.SettleQuietHours, saved.MissingGraceHours, saved.DurationMismatchMinutes,
		saved.RecentReconcileDays, saved.FullReconcileEnabled, saved.FullReconcileIntervalDays))
	c.JSON(http.StatusOK, gin.H{
		"ok":     true,
		"policy": saved,
		"status": s.syncSvc.GetStatus(),
	})
}

// POST /api/v1/admin/sync/trigger — 管理员手动触发同步（latest | older | catchup_backup | refresh_updating | reconcile_recent | reconcile_full）
func (s *Server) handleAdminTriggerSync(c *gin.Context) {
	if s.syncSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "同步服务未初始化"})
		return
	}
	var req struct {
		Mode            string `json:"mode"`
		Count           int    `json:"count"`
		Days            int    `json:"days"`
		IncludeArchived bool   `json:"include_archived"`
	}
	_ = c.ShouldBindJSON(&req)
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "latest"
	}

	if mode == "reconcile_recent" || mode == "reconcile_full" {
		scope := "recent"
		if mode == "reconcile_full" {
			scope = "full"
		}
		res, err := s.syncSvc.ReconcileStreams(c.Request.Context(), service.ReconcileOpts{
			Scope:           scope,
			Days:            req.Days,
			IncludeArchived: req.IncludeArchived,
			FixAnomalies:    true,
			Trigger:         "admin_manual",
		})
		if err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": err.Error(), "status": s.syncSvc.GetStatus()})
			return
		}
		s.writeAuditLog(c, "reconcile_streams", "sync", mode,
			fmt.Sprintf("pages=%d scanned=%d imported=+%d updated_parts=%d anomaly_fixed=%d locked=%d risk_abort=%v dur=%ds",
				res.PagesFetched, res.ScannedItems, res.ImportedVideos, res.UpdatedParts, res.AnomalyFixed, res.SkippedLocked, res.AbortedByRisk, res.DurationSec))
		c.JSON(http.StatusOK, gin.H{
			"ok":        true,
			"mode":      mode,
			"reconcile": res,
			"status":    s.syncSvc.GetStatus(),
		})
		return
	}

	if mode == "refresh_updating" {
		res, err := s.syncSvc.RefreshUpdatingVideos(c.Request.Context())
		if err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
			return
		}
		s.writeAuditLog(c, "trigger_sync", "sync", "refresh_updating", fmt.Sprintf("checked=%d updated=%d settled=%d", res.Checked, res.Updated, res.Settled))
		c.JSON(http.StatusOK, gin.H{
			"ok":      true,
			"mode":    "refresh_updating",
			"refresh": res,
			"status":  s.syncSvc.GetStatus(),
		})
		return
	}

	if req.Count <= 0 {
		req.Count = 12
	}
	res, err := s.syncSvc.SyncStreams(c.Request.Context(), service.SyncRequest{
		Mode:         mode,
		Count:        req.Count,
		SyncOfficial: mode != "catchup_backup",
		SyncBackup:   true,
	}, "admin_manual")
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error(), "status": s.syncSvc.GetStatus()})
		return
	}
	s.writeAuditLog(c, "trigger_sync", "sync", mode, fmt.Sprintf("official=+%d backup=+%d new_sessions=%d", res.ImportedOfficial, res.ImportedBackup, res.NewSessions))
	c.JSON(http.StatusOK, gin.H{
		"ok":     true,
		"mode":   mode,
		"result": res,
		"status": s.syncSvc.GetStatus(),
	})
}

// POST /api/v1/admin/sessions/:id/refresh — 强制复查某场次下所有视频的最新分P与时长（不预热雪碧图）
func (s *Server) handleAdminRefreshSession(c *gin.Context) {
	if s.syncSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "同步服务未初始化"})
		return
	}
	sid, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || sid == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的场次 ID"})
		return
	}
	res, err := s.syncSvc.RefreshSessionVideos(c.Request.Context(), uint(sid))
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	s.writeAuditLog(c, "refresh_session", "session", strconv.FormatUint(sid, 10), fmt.Sprintf("checked=%d updated=%d failed=%d", res.Checked, res.Updated, res.Failed))
	c.JSON(http.StatusOK, gin.H{
		"ok":         true,
		"session_id": sid,
		"refresh":    res,
	})
}

// POST /api/v1/admin/videos/:bvid/refresh — 强制复查单个 BV 的最新分P与时长（不预热雪碧图）
func (s *Server) handleAdminRefreshVideo(c *gin.Context) {
	if s.syncSvc == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "同步服务未初始化"})
		return
	}
	bvid := strings.TrimSpace(c.Param("bvid"))
	video, oldParts, newParts, err := s.syncSvc.RefreshVideoByBVID(c.Request.Context(), bvid)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}
	s.writeAuditLog(c, "refresh_video", "video", bvid, fmt.Sprintf("parts %d->%d dur=%d sync=%s", oldParts, newParts, video.Duration, video.SyncStatus))
	c.JSON(http.StatusOK, gin.H{
		"ok":        true,
		"old_parts": oldParts,
		"new_parts": newParts,
		"video":     video,
	})
}

// 游戏库管理接口（列表体检、新建、编辑、封面上传、删除、重复检测、合并、批量治理、元数据补全）已统一拆分至 handler_admin_games.go

// GET /api/v1/admin/audit-logs — 查看管理员操作审计记录
func (s *Server) handleAdminAuditLogs(c *gin.Context) {
	var logs []model.AuditLog
	s.db.Order("created_at DESC").Limit(100).Find(&logs)
	c.JSON(http.StatusOK, gin.H{"items": logs})
}

// GET /api/v1/admin/export — 导出完整数据库 JSON 快照（便于迁移/备份/生成静态只读站）
func (s *Server) handleAdminExportSnapshot(c *gin.Context) {
	var sessions []model.StreamSession
	var games []model.Game
	var segments []model.Segment
	var contributors []model.Contributor
	s.db.Preload("Videos.Parts").Order("stream_date DESC, id DESC").Find(&sessions)
	s.db.Order("id ASC").Find(&games)
	s.db.Order("created_at DESC").Find(&segments)
	s.db.Order("total_segments DESC").Find(&contributors)

	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="biliup-clip-backup-%s.json"`, time.Now().Format("20060102-150405")))
	c.JSON(http.StatusOK, gin.H{
		"exported_at":  time.Now().Format(time.RFC3339),
		"sessions":     sessions,
		"games":        games,
		"segments":     segments,
		"contributors": contributors,
	})
}
