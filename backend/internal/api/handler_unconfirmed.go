package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

var safeThumbFilenameRe = regexp.MustCompile(`^[0-9]+_[a-zA-Z0-9_-]+\.jpg$`)

type rawUnconfirmedDraft struct {
	jobID uint
	sid   uint
	bvid  string
	draft model.AIDraftSegment
}

// collectActiveUnconfirmedDrafts 让独立帮认列表与协作广场共享同一批有效草稿。
func (s *Server) collectActiveUnconfirmedDrafts() ([]rawUnconfirmedDraft, map[uint]bool, error) {
	manual, _, valid, err := s.loadCollabManualState()
	if err != nil {
		return nil, nil, err
	}
	return s.activeUnconfirmedDrafts(manual, valid)
}

func (s *Server) activeUnconfirmedDrafts(manualBySess map[uint][]service.ManualInterval, validSess map[uint]bool) ([]rawUnconfirmedDraft, map[uint]bool, error) {
	var jobs []model.AIAnalysisJob
	if err := s.db.Scopes(service.LatestSuccessfulAIJobs).Select("id", "session_id", "bvid", "drafts_json").Order("id DESC").Find(&jobs).Error; err != nil {
		return nil, nil, err
	}
	var rawList []rawUnconfirmedDraft
	sidSet := make(map[uint]bool)
	for _, job := range jobs {
		if !validSess[job.SessionID] || job.DraftsJSON == "" {
			continue
		}
		var drafts []model.AIDraftSegment
		if err := json.Unmarshal([]byte(job.DraftsJSON), &drafts); err != nil {
			return nil, nil, fmt.Errorf("解析任务 #%d 草稿失败: %w", job.ID, err)
		}
		for _, d := range drafts {
			if !service.IsUnconfirmedAIDraft(d) || !service.VisiblePendingDraft(d, manualBySess[job.SessionID]) {
				continue
			}
			rawList = append(rawList, rawUnconfirmedDraft{jobID: job.ID, sid: job.SessionID, bvid: job.BVID, draft: d})
			sidSet[job.SessionID] = true
		}
	}
	return rawList, sidSet, nil
}

// syncManualCoveredDraftsForSession 在人工提交/修改切片后，自动把同场次被人工切片覆盖的「未知游戏」AI 草稿标记为已覆盖，
// 既让「帮认游戏」待认领数立刻减少，也避免工作台右侧同时堆叠人工切片与过期 AI 待认条。
func (s *Server) syncManualCoveredDraftsForSession(sessionID uint) int {
	if sessionID == 0 {
		return 0
	}
	var manualSegs []model.Segment
	s.db.Preload("Game").
		Where("session_id = ? AND shadow_hidden = ? AND score > ?", sessionID, false, service.HideScoreThreshold).
		Find(&manualSegs)
	if len(manualSegs) == 0 {
		return 0
	}

	intervals := make([]service.ManualInterval, 0, len(manualSegs))
	gameBySegUUID := make(map[string]*model.Game, len(manualSegs))
	for i := range manualSegs {
		seg := manualSegs[i]
		if seg.EndTime <= seg.StartTime {
			continue
		}
		intervals = append(intervals, service.ManualInterval{
			Start:  seg.StartTime,
			End:    seg.EndTime,
			UUID:   seg.UUID,
			GameID: seg.GameID,
		})
		if seg.Game != nil {
			gameBySegUUID[seg.UUID] = seg.Game
		}
	}

	resolved := s.syncManualCoveredCommunityRequestsForSession(sessionID, intervals)

	var job model.AIAnalysisJob
	if err := s.db.Where("session_id = ? AND status = ?", sessionID, "done").Order("id DESC").First(&job).Error; err != nil {
		return resolved
	}
	var drafts []model.AIDraftSegment
	if err := json.Unmarshal([]byte(job.DraftsJSON), &drafts); err != nil || len(drafts) == 0 {
		return resolved
	}

	aiResolved := 0
	for i := range drafts {
		if !service.IsUnconfirmedAIDraft(drafts[i]) {
			continue
		}
		_, _, covered, bestSeg := service.DraftCoveredByManual(drafts[i].StartTime, drafts[i].EndTime, intervals)
		if !covered || bestSeg == nil {
			continue
		}
		gid := bestSeg.GameID
		drafts[i].Status = "adopted"
		drafts[i].AdoptedSegmentUUID = bestSeg.UUID
		drafts[i].MatchedGameID = &gid
		drafts[i].MatchSource = "local"
		if g := gameBySegUUID[bestSeg.UUID]; g != nil {
			drafts[i].GameName = g.Name
			drafts[i].SuggestedName = g.Name
			drafts[i].SuggestedNameEN = g.NameEN
			drafts[i].SuggestedHeaderImg = g.HeaderImage
		}
		drafts[i].Evidence = "已由人工切片覆盖确认"
		aiResolved++
	}
	if aiResolved > 0 {
		if err := s.collabSvc.UpdateDrafts(job, drafts); err != nil {
			return resolved
		}
	}
	return resolved + aiResolved
}

// backfillManualCoveredDrafts 在服务启动时将历史已被人工切片覆盖的未知游戏草稿一次性同步消解。
func (s *Server) backfillManualCoveredDrafts() int {
	var sids []uint
	s.db.Model(&model.Segment{}).
		Where("shadow_hidden = ? AND score > ?", false, service.HideScoreThreshold).
		Distinct("session_id").
		Pluck("session_id", &sids)
	total := 0
	for _, sid := range sids {
		total += s.syncManualCoveredDraftsForSession(sid)
	}
	return total
}

type unconfirmedDraftItem struct {
	DraftJobID   uint                          `json:"draft_job_id"`
	SessionID    uint                          `json:"session_id"`
	DraftID      string                        `json:"draft_id"`
	StreamDate   string                        `json:"stream_date"`
	SessionTitle string                        `json:"session_title"`
	StartTime    float64                       `json:"start_time"`
	EndTime      float64                       `json:"end_time"`
	DurationSec  float64                       `json:"duration_sec"`
	Label        string                        `json:"label"`
	ThumbURL     string                        `json:"thumb_url,omitempty"`
	PrimaryBVID  string                        `json:"primary_bvid"`
	Sources      []service.VideoJumpProjection `json:"sources"`
}

func sanitizeDraftIDForFile(id string) string {
	var b strings.Builder
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (s *Server) unconfirmedThumbsDir() string {
	return filepath.Join(s.cfg.EffectiveDataDir(), "unconfirmed_thumbs")
}

// GET /api/v1/unconfirmed-thumbs/:filename — 返回本地生成的 4 帧预览拼图
func (s *Server) handleGetUnconfirmedThumb(c *gin.Context) {
	name := strings.TrimSpace(c.Param("filename"))
	if !safeThumbFilenameRe.MatchString(name) {
		c.Status(http.StatusNotFound)
		return
	}
	full := filepath.Join(s.unconfirmedThumbsDir(), name)
	if info, err := os.Stat(full); err != nil || info.IsDir() {
		c.Status(http.StatusNotFound)
		return
	}
	c.Header("Cache-Control", "public, max-age=604800, immutable")
	c.File(full)
}

// GET /api/v1/unconfirmed-drafts — 列出所有已精确切好边界、仅差游戏命名的「未知游戏（待确认）」片段，供众包认领
func (s *Server) handleListUnconfirmedDrafts(c *gin.Context) {
	// 禁止 CDN 边缘缓存，依靠进程内 respCache（写操作后立刻清空）避免公网认领/打标后刷新列表回弹旧数据
	c.Header("Cache-Control", "no-cache")
	c.Header("CDN-Cache-Control", "no-store")
	cacheKey := "unconfirmed:" + c.Request.URL.RawQuery
	if s.respCache.ServeJSON(c, cacheKey) {
		return
	}

	onlyWithThumb := c.Query("with_thumb") == "true"
	filterMonth := strings.TrimSpace(c.Query("month"))
	minDur, _ := strconv.ParseFloat(strings.TrimSpace(c.Query("min_dur")), 64)
	sortBy := strings.TrimSpace(c.DefaultQuery("sort", "thumb_first"))

	rawList, sidSet, err := s.collectActiveUnconfirmedDrafts()
	if queryFailed(c, err) {
		return
	}

	sids := make([]uint, 0, len(sidSet))
	for sid := range sidSet {
		sids = append(sids, sid)
	}
	var sessions []model.StreamSession
	if len(sids) > 0 {
		if queryFailed(c, s.db.Preload("Videos.Parts").Where("id IN ?", sids).Find(&sessions).Error) {
			return
		}
	}
	sessMap := make(map[uint]model.StreamSession, len(sessions))
	for i := range sessions {
		enrichSessionSummary(&sessions[i], 0)
		sessMap[sessions[i].ID] = sessions[i]
	}

	thumbDir := s.unconfirmedThumbsDir()
	items := make([]unconfirmedDraftItem, 0, len(rawList))
	withThumbCount := 0
	monthSet := make(map[string]bool)

	for _, r := range rawList {
		sess, ok := sessMap[r.sid]
		if !ok {
			continue
		}
		if len(sess.StreamDate) >= 7 {
			monthSet[sess.StreamDate[:7]] = true
		}
		dur := r.draft.EndTime - r.draft.StartTime
		if filterMonth != "" && !strings.HasPrefix(sess.StreamDate, filterMonth) {
			continue
		}
		if minDur > 0 && dur < minDur {
			continue
		}

		safeID := sanitizeDraftIDForFile(r.draft.ID)
		thumbName := strconv.FormatUint(uint64(r.sid), 10) + "_" + safeID + ".jpg"
		thumbURL := ""
		if safeThumbFilenameRe.MatchString(thumbName) {
			if info, err := os.Stat(filepath.Join(thumbDir, thumbName)); err == nil && !info.IsDir() {
				thumbURL = "/api/v1/unconfirmed-thumbs/" + thumbName
				withThumbCount++
			}
		}
		if onlyWithThumb && thumbURL == "" {
			continue
		}

		// 空降点指向片段前 20% 处，方便打开 B站一眼看到游戏画面
		previewTS := r.draft.StartTime + dur*0.20
		pseudoSeg := model.Segment{
			SessionID: sess.ID,
			StartTime: previewTS,
			EndTime:   r.draft.EndTime,
		}
		sources := make([]service.VideoJumpProjection, 0, len(sess.Videos))
		primaryBV := r.bvid
		for _, vid := range sess.Videos {
			if primaryBV == "" {
				primaryBV = vid.BVID
			}
			if proj, ok := service.ProjectSegmentToVideo(pseudoSeg, vid); ok {
				proj.JumpURL = fmt.Sprintf("https://www.bilibili.com/video/%s/?p=%d&t=%d", proj.BVID, proj.Page, proj.LocalStart)
				sources = append(sources, *proj)
			}
		}
		service.SortJumpProjections(sources)

		items = append(items, unconfirmedDraftItem{
			SessionID:    r.sid,
			DraftJobID:   r.jobID,
			DraftID:      r.draft.ID,
			StreamDate:   sess.StreamDate,
			SessionTitle: sess.Title,
			StartTime:    r.draft.StartTime,
			EndTime:      r.draft.EndTime,
			DurationSec:  dur,
			Label:        r.draft.SuggestedName,
			ThumbURL:     thumbURL,
			PrimaryBVID:  primaryBV,
			Sources:      sources,
		})
	}

	sort.Slice(items, func(i, j int) bool {
		switch sortBy {
		case "recent":
			if items[i].StreamDate != items[j].StreamDate {
				return items[i].StreamDate > items[j].StreamDate
			}
			return items[i].DurationSec > items[j].DurationSec
		case "duration":
			return items[i].DurationSec > items[j].DurationSec
		default: // thumb_first: 有 4 帧截图的排前面，按时长降序
			hi := items[i].ThumbURL != ""
			hj := items[j].ThumbURL != ""
			if hi != hj {
				return hi
			}
			if items[i].DurationSec != items[j].DurationSec {
				return items[i].DurationSec > items[j].DurationSec
			}
			return items[i].StreamDate > items[j].StreamDate
		}
	})

	months := make([]string, 0, len(monthSet))
	for m := range monthSet {
		months = append(months, m)
	}
	sort.Slice(months, func(i, j int) bool { return months[i] > months[j] })

	resp := gin.H{
		"items":            items,
		"total":            len(items),
		"with_thumb_count": withThumbCount,
		"months":           months,
	}
	raw, err := json.Marshal(resp)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.respCache.SetAndServeJSON(c, cacheKey, raw, 30*time.Second)
}

// POST /api/v1/unconfirmed-drafts/:sessionId/:draftId/identify — 众包帮认未知游戏（受沙盒限流与防捣乱机制保护）
func (s *Server) handleIdentifyUnconfirmedDraft(c *gin.Context) {
	pubUserID := s.extractPublicUserID(c)
	if pubUserID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "缺少客户端匿名身份密钥 X-Private-User-ID"})
		return
	}
	admin := s.isAdmin(c)
	ipHash := s.hashClientIP(c)

	sid64, err := strconv.ParseUint(c.Param("sessionId"), 10, 64)
	if err != nil || sid64 == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid sessionId"})
		return
	}
	draftID := strings.TrimSpace(c.Param("draftId"))
	if draftID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid draftId"})
		return
	}

	var req struct {
		GameID     uint   `json:"game_id" binding:"required"`
		DraftJobID uint   `json:"draft_job_id"`
		SubTag     string `json:"sub_tag"`
		Nickname   string `json:"nickname"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.GameID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请选择有效的游戏"})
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

	// 被影封的捣乱者：静默返回成功但不修改真实数据
	if contrib.Shadowbanned && !admin {
		c.JSON(http.StatusOK, gin.H{"ok": true, "game_name": game.Name})
		return
	}

	claim := service.DraftClaim{
		SessionID: uint(sid64), DraftJobID: req.DraftJobID, DraftID: draftID, Game: game, SubTag: strings.TrimSpace(req.SubTag),
		Contributor: *contrib, IPHash: ipHash, Admin: admin,
	}
	if strings.HasPrefix(draftID, "u-") {
		if len([]rune(claim.SubTag)) > 40 {
			claim.SubTag = string([]rune(claim.SubTag)[:40])
		}
		s.identifyCommunityUnconfirmedRequest(c, claim)
		return
	}

	created, err := s.collabSvc.ClaimAIDraft(claim)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "未找到该场次的分析记录"})
		return
	case errors.Is(err, service.ErrDraftMissing):
		c.JSON(http.StatusNotFound, gin.H{"error": "未找到对应待确认片段"})
		return
	case errors.Is(err, service.ErrDraftChanged):
		c.JSON(http.StatusConflict, gin.H{"error": "该场次的待确认片段已更新，请刷新后重试"})
		return
	case err != nil:
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if created {
		s.consensus.InvalidateSession(claim.SessionID)
	}

	c.JSON(http.StatusOK, gin.H{
		"ok":         true,
		"session_id": uint(sid64),
		"draft_id":   draftID,
		"game_id":    game.ID,
		"game_name":  game.Name,
	})
}
