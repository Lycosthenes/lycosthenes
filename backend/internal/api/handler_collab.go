package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

const maxUnconfirmedThumbBytes = 320 * 1024 // 320KB

// saveUnconfirmedThumbDataURL 校验前端 Canvas 拼接的 4 帧预览图并安全落盘至 unconfirmed_thumbs/
func (s *Server) saveUnconfirmedThumbDataURL(sessionID uint, draftID, dataURL string) string {
	rawURL := strings.TrimSpace(dataURL)
	if rawURL == "" {
		return ""
	}
	comma := strings.Index(rawURL, ",")
	if comma < 0 || !strings.HasPrefix(rawURL[:comma], "data:image/") || !strings.Contains(rawURL[:comma], ";base64") {
		return ""
	}
	b64 := strings.TrimSpace(rawURL[comma+1:])
	if len(b64) == 0 || len(b64) > maxUnconfirmedThumbBytes*2 {
		return ""
	}
	decoded, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(decoded) < 32 || len(decoded) > maxUnconfirmedThumbBytes {
		return ""
	}
	// 严格校验图片魔数（JPEG / PNG / WebP），杜绝任意文件写入
	isJPEG := len(decoded) >= 3 && decoded[0] == 0xFF && decoded[1] == 0xD8 && decoded[2] == 0xFF
	isPNG := len(decoded) >= 8 && bytes.Equal(decoded[:8], []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A})
	isWebP := len(decoded) >= 12 && string(decoded[:4]) == "RIFF" && string(decoded[8:12]) == "WEBP"
	if !isJPEG && !isPNG && !isWebP {
		return ""
	}

	safeID := sanitizeDraftIDForFile(draftID)
	if safeID == "" {
		return ""
	}
	fileName := fmt.Sprintf("%d_%s.jpg", sessionID, safeID)
	if !safeThumbFilenameRe.MatchString(fileName) {
		return ""
	}
	dir := s.unconfirmedThumbsDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	if err := os.WriteFile(filepath.Join(dir, fileName), decoded, 0o644); err != nil {
		return ""
	}
	return fileName
}

// collectActiveCommunityUnconfirmedRequests 读取所有活跃的社区/打回「帮认游戏」求助（自动过滤 Shadowban 与已被人工切片覆盖的时段）
func (s *Server) collectActiveCommunityUnconfirmedRequests(manualBySess map[uint][]service.ManualInterval, validSess map[uint]bool) ([]model.UnconfirmedRequest, error) {
	var rows []model.UnconfirmedRequest
	if err := s.db.Where("status = ? AND shadow_hidden = ?", "open", false).Order("id DESC").Find(&rows).Error; err != nil || len(rows) == 0 {
		return nil, err
	}

	// 批量排除 Shadowban 用户
	subIDs := make([]string, 0, len(rows))
	seen := make(map[string]bool)
	for _, r := range rows {
		if r.SubmitterID != "" && !seen[r.SubmitterID] {
			seen[r.SubmitterID] = true
			subIDs = append(subIDs, r.SubmitterID)
		}
	}
	bannedSet := make(map[string]bool)
	if len(subIDs) > 0 {
		var banned []string
		if err := s.db.Model(&model.Contributor{}).
			Where("user_id IN ? AND shadowbanned = ?", subIDs, true).
			Pluck("user_id", &banned).Error; err != nil {
			return nil, err
		}
		for _, uid := range banned {
			bannedSet[uid] = true
		}
	}

	out := make([]model.UnconfirmedRequest, 0, len(rows))
	for _, r := range rows {
		if !validSess[r.SessionID] {
			continue
		}
		if r.SubmitterID != "" && bannedSet[r.SubmitterID] {
			continue
		}
		if r.EndTime-r.StartTime < 30 {
			continue
		}
		if _, _, covered, _ := service.DraftCoveredByManual(r.StartTime, r.EndTime, manualBySess[r.SessionID]); covered {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

// syncManualCoveredCommunityRequestsForSession 在人工提交切片后，把被覆盖的社区帮认求助同步标记为 covered
func (s *Server) syncManualCoveredCommunityRequestsForSession(sessionID uint, intervals []service.ManualInterval) int {
	if sessionID == 0 || len(intervals) == 0 {
		return 0
	}
	var reqs []model.UnconfirmedRequest
	if err := s.db.Where("session_id = ? AND status = ?", sessionID, "open").Find(&reqs).Error; err != nil || len(reqs) == 0 {
		return 0
	}
	resolved := 0
	for _, r := range reqs {
		_, _, covered, bestSeg := service.DraftCoveredByManual(r.StartTime, r.EndTime, intervals)
		if !covered || bestSeg == nil {
			continue
		}
		if changed, err := s.collabSvc.CoverRequest(r.ID, bestSeg.GameID, bestSeg.UUID); err == nil && changed {
			resolved++
		}
	}
	return resolved
}

// POST /api/v1/unconfirmed-requests — Lv.0+ 观众在工作台发布「帮认游戏」片段（受全局写门槛/新手配额/防重护栏保护）
func (s *Server) handleCreateUnconfirmedRequest(c *gin.Context) {
	pubUserID := s.extractPublicUserID(c)
	if pubUserID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "缺少客户端匿名身份密钥 X-Private-User-ID"})
		return
	}
	admin := s.isAdmin(c)
	ipHash := s.hashClientIP(c)

	var req struct {
		SessionID    uint    `json:"session_id"`
		BVID         string  `json:"bvid"`
		StartTime    float64 `json:"start_time"`
		EndTime      float64 `json:"end_time"`
		ClueNote     string  `json:"clue_note"`
		Nickname     string  `json:"nickname"`
		ThumbDataURL string  `json:"thumb_data_url"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数格式有误"})
		return
	}
	if req.StartTime < 0 || req.EndTime <= req.StartTime {
		c.JSON(http.StatusBadRequest, gin.H{"error": "结束时间必须大于开始时间"})
		return
	}
	if req.EndTime-req.StartTime < 30 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "帮认片段时长至少需要 30 秒"})
		return
	}

	contrib, err := s.getOrInitContributor(s.db, pubUserID, req.Nickname, ipHash)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !s.checkPublicWriteGate(c, contrib.TrustLevel, admin) {
		return
	}

	sessionID, resolvedBVID, err := s.resolveAuthoritativeSession(c.Request.Context(), req.BVID, req.SessionID)
	if err != nil || sessionID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "未找到对应的权威直播场次"})
		return
	}
	if resolvedBVID == "" {
		var v model.Video
		if err := s.db.Where("session_id = ?", sessionID).Order("CASE WHEN source_type = 'official' THEN 0 ELSE 1 END, id ASC").First(&v).Error; err == nil {
			resolvedBVID = v.BVID
		}
	}

	// 非管理员防刷配额与单场上限
	if !admin && !contrib.Shadowbanned {
		if contrib.TrustLevel == model.TrustNewbie {
			if qErr := s.checkNewbieQuota(pubUserID, true); qErr != nil {
				c.JSON(http.StatusTooManyRequests, gin.H{"error": qErr.Error()})
				return
			}
		}
		maxPerSession := int64(3)
		if contrib.TrustLevel >= model.TrustRegular {
			maxPerSession = 6
		}
		var openCnt int64
		s.db.Model(&model.UnconfirmedRequest{}).
			Where("session_id = ? AND status = ? AND shadow_hidden = ?", sessionID, "open", false).
			Count(&openCnt)
		if openCnt >= maxPerSession {
			c.JSON(http.StatusTooManyRequests, gin.H{"error": fmt.Sprintf("本场待认领求助已达上限（%d 条），请先等待认领或直接打标", maxPerSession)})
			return
		}
	}

	// 反重复重叠检测：避免与已有有效人工切片 / 已有社区求助 / AI 待认草稿重叠 >= 50%
	var manualSegs []model.Segment
	s.db.Select("uuid, start_time, end_time, game_id").
		Where("session_id = ? AND shadow_hidden = ? AND score > ?", sessionID, false, service.HideScoreThreshold).
		Find(&manualSegs)
	manualIntervals := make([]service.ManualInterval, 0, len(manualSegs))
	for _, seg := range manualSegs {
		manualIntervals = append(manualIntervals, service.ManualInterval{Start: seg.StartTime, End: seg.EndTime, UUID: seg.UUID, GameID: seg.GameID})
	}
	if _, _, covered, _ := service.DraftCoveredByManual(req.StartTime, req.EndTime, manualIntervals); covered {
		c.JSON(http.StatusConflict, gin.H{"error": "该时间段已有生效的游戏切片；若认为游戏认错了，请点击纠错反馈"})
		return
	}

	var existingReqs []model.UnconfirmedRequest
	s.db.Where("session_id = ? AND status = ? AND shadow_hidden = ?", sessionID, "open", false).Find(&existingReqs)
	for _, ex := range existingReqs {
		if segmentIntervalOverlapRatio(req.StartTime, req.EndTime, ex.StartTime, ex.EndTime) >= 0.50 {
			c.JSON(http.StatusConflict, gin.H{"error": "该时间段已在协作广场等待认领，无需重复发布"})
			return
		}
	}

	var latestJob model.AIAnalysisJob
	if err := s.db.Where("session_id = ? AND status = ?", sessionID, "done").Order("id DESC").First(&latestJob).Error; err == nil {
		var aiDrafts []model.AIDraftSegment
		if json.Unmarshal([]byte(latestJob.DraftsJSON), &aiDrafts) == nil {
			for _, d := range aiDrafts {
				if service.IsUnconfirmedAIDraft(d) && service.VisiblePendingDraft(d, manualIntervals) && segmentIntervalOverlapRatio(req.StartTime, req.EndTime, d.StartTime, d.EndTime) >= 0.50 {
					c.JSON(http.StatusConflict, gin.H{"error": "该时间段已存在 AI 待认领草稿，可直接在协作广场认领"})
					return
				}
			}
		}
	}

	clue := strings.TrimSpace(req.ClueNote)
	if len([]rune(clue)) > 240 {
		clue = string([]rune(clue)[:240])
	}
	nick := strings.TrimSpace(req.Nickname)
	if nick == "" {
		nick = strings.TrimSpace(contrib.Nickname)
	}
	if len([]rune(nick)) > 24 {
		nick = string([]rune(nick)[:24])
	}

	draftID := "u-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:10]
	// 被影封用户静默假成功，不写入可见数据也不落盘缩略图
	if contrib.Shadowbanned && !admin {
		c.JSON(http.StatusCreated, gin.H{
			"ok":       true,
			"draft_id": draftID,
		})
		return
	}

	thumbFile := s.saveUnconfirmedThumbDataURL(sessionID, draftID, req.ThumbDataURL)

	item := model.UnconfirmedRequest{
		DraftID:     draftID,
		SessionID:   sessionID,
		BVID:        resolvedBVID,
		StartTime:   req.StartTime,
		EndTime:     req.EndTime,
		ClueNote:    clue,
		ThumbFile:   thumbFile,
		SourceKind:  "community",
		SubmitterID: pubUserID,
		Nickname:    nick,
		IPHash:      ipHash,
		Status:      "open",
	}
	if err := s.collabSvc.CreateRequest(&item); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "发布帮认片段失败: " + err.Error()})
		return
	}

	thumbURL := ""
	if thumbFile != "" {
		thumbURL = "/api/v1/unconfirmed-thumbs/" + thumbFile
	}
	c.JSON(http.StatusCreated, gin.H{
		"ok":        true,
		"request":   item,
		"draft_id":  item.DraftID,
		"thumb_url": thumbURL,
	})
}

// POST /api/v1/segments/:uuid/return-to-identify — 仅管理员或原提交者本人可将未锁定误标切片「打回帮认池」
func (s *Server) handleReturnSegmentToIdentify(c *gin.Context) {
	pubUserID := s.extractPublicUserID(c)
	if pubUserID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "缺少客户端匿名身份密钥 X-Private-User-ID"})
		return
	}
	admin := s.isAdmin(c)
	ipHash := s.hashClientIP(c)

	segUUID := strings.TrimSpace(c.Param("uuid"))
	if segUUID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid segment uuid"})
		return
	}

	var seg model.Segment
	if err := s.db.Preload("Game").Where("uuid = ?", segUUID).First(&seg).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "片段不存在"})
		return
	}

	isOriginalAuthor := seg.SubmitterID != "" && seg.SubmitterID == pubUserID
	if !admin && (!isOriginalAuthor || seg.Locked) {
		c.JSON(http.StatusForbidden, gin.H{"error": "仅管理员或原提交者本人可将未锁定片段打回帮认池；其他观众请提交「游戏认错了」纠错反馈"})
		return
	}

	var req struct {
		ClueNote     string `json:"clue_note"`
		Nickname     string `json:"nickname"`
		ThumbDataURL string `json:"thumb_data_url"`
	}
	_ = c.ShouldBindJSON(&req)

	contrib, err := s.getOrInitContributor(s.db, pubUserID, req.Nickname, ipHash)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !s.checkPublicWriteGate(c, contrib.TrustLevel, admin) {
		return
	}

	clue := strings.TrimSpace(req.ClueNote)
	if clue == "" && seg.Game != nil {
		clue = fmt.Sprintf("原标《%s》疑似有误，已打回协作广场重新帮认", seg.Game.Name)
	}
	if len([]rune(clue)) > 240 {
		clue = string([]rune(clue)[:240])
	}
	nick := strings.TrimSpace(req.Nickname)
	if nick == "" {
		nick = strings.TrimSpace(contrib.Nickname)
	}
	if admin && nick == "" {
		nick = "站长"
	}

	draftID := "u-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:10]
	thumbFile := s.saveUnconfirmedThumbDataURL(seg.SessionID, draftID, req.ThumbDataURL)

	created := model.UnconfirmedRequest{
		DraftID:           draftID,
		SessionID:         seg.SessionID,
		BVID:              seg.BVID,
		StartTime:         seg.StartTime,
		EndTime:           seg.EndTime,
		ClueNote:          clue,
		ThumbFile:         thumbFile,
		SourceKind:        "returned",
		OriginSegmentUUID: seg.UUID,
		SubmitterID:       pubUserID,
		Nickname:          nick,
		IPHash:            ipHash,
		Status:            "open",
	}

	err = s.collabSvc.ReturnSegment(&created, admin)
	if errors.Is(err, service.ErrSegmentChanged) {
		c.JSON(http.StatusConflict, gin.H{"error": "片段已被修改或打回，请刷新后重试"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "打回帮认池失败: " + err.Error()})
		return
	}

	s.consensus.InvalidateSession(seg.SessionID)
	if admin {
		s.writeAuditLog(c, "return_segment_to_identify", "segment", seg.UUID, clue)
	}

	c.JSON(http.StatusOK, gin.H{
		"ok":       true,
		"request":  created,
		"draft_id": created.DraftID,
	})
}

// identifyCommunityUnconfirmedRequest 处理社区发布/打回的 u-xxxx 帮认请求认领（直接落库正式 Segment 并双边加分）
func (s *Server) identifyCommunityUnconfirmedRequest(c *gin.Context, claim service.DraftClaim) {
	newSegUUID, err := s.collabSvc.ClaimRequest(claim)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "未找到对应的社区帮认求助"})
		return
	}
	if errors.Is(err, service.ErrRequestClosed) {
		c.JSON(http.StatusConflict, gin.H{"error": "该片段刚被其他观众认领或已关闭！"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "认领保存失败: " + err.Error()})
		return
	}

	s.consensus.InvalidateSession(claim.SessionID)
	s.syncManualCoveredDraftsForSession(claim.SessionID)

	c.JSON(http.StatusOK, gin.H{
		"ok":           true,
		"session_id":   claim.SessionID,
		"draft_id":     claim.DraftID,
		"game_id":      claim.Game.ID,
		"game_name":    claim.Game.Name,
		"segment_uuid": newSegUUID,
	})
}

// POST /api/v1/feedback/:id/propose-fix — 在协作广场一键提议正确游戏（创建竞争修正切片；高权重/原提交者/管理员直接胜出结单）
func (s *Server) handleProposeFeedbackFix(c *gin.Context) {
	pubUserID := s.extractPublicUserID(c)
	if pubUserID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "缺少客户端匿名身份密钥 X-Private-User-ID"})
		return
	}
	admin := s.isAdmin(c)
	ipHash := s.hashClientIP(c)

	fbID64, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || fbID64 == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的反馈 ID"})
		return
	}

	var req struct {
		GameID    uint     `json:"game_id" binding:"required"`
		SubTag    string   `json:"sub_tag"`
		Note      string   `json:"note"`
		Nickname  string   `json:"nickname"`
		StartTime *float64 `json:"start_time,omitempty"`
		EndTime   *float64 `json:"end_time,omitempty"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.GameID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择要修正的目标游戏"})
		return
	}

	var fb model.FeedbackReport
	if err := s.db.First(&fb, uint(fbID64)).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "纠错反馈不存在"})
		return
	}
	if fb.Status != "open" {
		c.JSON(http.StatusConflict, gin.H{"error": "该纠错任务已处理完成"})
		return
	}

	contrib, err := s.getOrInitContributor(s.db, pubUserID, req.Nickname, ipHash)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !s.checkPublicWriteGate(c, contrib.TrustLevel, admin) {
		return
	}
	if !admin && !contrib.Shadowbanned && contrib.TrustLevel == model.TrustNewbie {
		if qErr := s.checkNewbieQuota(pubUserID, true); qErr != nil {
			c.JSON(http.StatusTooManyRequests, gin.H{"error": qErr.Error()})
			return
		}
	}

	var game model.Game
	if err := s.db.First(&game, req.GameID).Error; err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "所选游戏不存在"})
		return
	}

	if contrib.Shadowbanned && !admin {
		c.JSON(http.StatusOK, gin.H{"ok": true, "auto_resolved": false, "status": "proposed", "game_name": game.Name})
		return
	}

	result, err := s.feedbackSvc.ProposeFix(fb.ID, service.FeedbackFix{
		Game: game, Contributor: *contrib, Admin: admin, IPHash: ipHash,
		StartTime: req.StartTime, EndTime: req.EndTime, SubTag: req.SubTag, Note: req.Note,
	})
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "纠错反馈不存在"})
		return
	case errors.Is(err, service.ErrFeedbackChanged):
		c.JSON(http.StatusConflict, gin.H{"error": "该纠错任务已处理完成"})
		return
	case errors.Is(err, service.ErrFeedbackLocked):
		c.JSON(http.StatusForbidden, gin.H{"error": "该切片已被管理员锁定，普通用户无法修改；你可以点「同感」加速站长复核"})
		return
	case errors.Is(err, service.ErrFeedbackRange):
		c.JSON(http.StatusBadRequest, gin.H{"error": "未能获取有效的片段时间范围，请前往工作台操作"})
		return
	case err != nil:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "提交修正失败: " + err.Error()})
		return
	}
	s.consensus.InvalidateSession(result.SessionID)
	s.syncManualCoveredDraftsForSession(result.SessionID)
	c.JSON(http.StatusOK, gin.H{
		"ok":            true,
		"segment_uuid":  result.SegmentUUID,
		"game_id":       game.ID,
		"game_name":     game.Name,
		"auto_resolved": result.Status == "resolved",
		"status":        result.Status,
	})
}

// POST /api/v1/feedback/:id/confirm-resolved — 原报错者（非修正提交者本人）或管理员确认「已修好」结单
func (s *Server) handleConfirmFeedbackResolved(c *gin.Context) {
	pubUserID := s.extractPublicUserID(c)
	if pubUserID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "缺少客户端匿名身份密钥 X-Private-User-ID"})
		return
	}
	admin := s.isAdmin(c)
	fbID64, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || fbID64 == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的反馈 ID"})
		return
	}
	status, note, err := s.feedbackSvc.ConfirmResolved(uint(fbID64), pubUserID, admin)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "反馈不存在"})
	case errors.Is(err, service.ErrNotReporter):
		c.JSON(http.StatusForbidden, gin.H{"error": "仅原报错者本人或管理员可确认结单"})
	case errors.Is(err, service.ErrNoProposal):
		c.JSON(http.StatusBadRequest, gin.H{"error": "尚无新提交的修正方案可确认"})
	case errors.Is(err, service.ErrOwnProposal):
		c.JSON(http.StatusForbidden, gin.H{"error": "不能自己确认自己提交的修正方案，请等待社区投票或管理员复核"})
	case errors.Is(err, service.ErrFeedbackChanged):
		c.JSON(http.StatusConflict, gin.H{"error": "修正方案已变更，请刷新后重新确认"})
	case err != nil:
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
	default:
		response := gin.H{"ok": true, "status": status}
		if note != "" {
			response["admin_note"] = note
		}
		c.JSON(http.StatusOK, response)
	}
}
