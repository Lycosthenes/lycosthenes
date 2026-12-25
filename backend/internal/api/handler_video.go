package api

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/bilibili"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func enrichVideoPartsOffset(v *model.Video) {
	service.EnrichVideoTimeline(v)
}

func enrichSessionSummary(sess *model.StreamSession, segCnt int64) {
	sess.SegmentCnt = segCnt
	maxEnd := 0
	// 官方源排在前面（多段官方回放严格按播放时间先后升序排列：offset_sec -> 开播时刻 -> pub_date，避免晚开播的场次排到早开播前面）；
	// 第三方源按源优先级（Cyan_Rose_Sea > 少年Pi的奇妙录播 > 其它）排序，同 UP 内优先纯净流、其次时长更长者
	sort.Slice(sess.Videos, func(i, j int) bool {
		if sess.Videos[i].SourceType != sess.Videos[j].SourceType {
			return sess.Videos[i].SourceType == model.SourceOfficial
		}
		if sess.Videos[i].SourceType == model.SourceOfficial {
			return service.CompareOfficialVideosChronological(sess.Videos[i], sess.Videos[j])
		} else {
			pi := config.BackupSourcePriorityByMID(sess.Videos[i].OwnerMID)
			pj := config.BackupSourcePriorityByMID(sess.Videos[j].OwnerMID)
			if pi != pj {
				return pi < pj
			}
			viClean := sess.Videos[i].Variant == model.VariantClean
			vjClean := sess.Videos[j].Variant == model.VariantClean
			if viClean != vjClean {
				return viClean
			}
			// 同 UP 主、同版本形态的顺延串接视频（如 2018 同日按游戏拆稿）严格按 offset_sec 升序排列
			if math.Abs(sess.Videos[i].OffsetSec-sess.Videos[j].OffsetSec) > 0.5 {
				return sess.Videos[i].OffsetSec < sess.Videos[j].OffsetSec
			}
			if sess.Videos[i].Duration != sess.Videos[j].Duration {
				return sess.Videos[i].Duration > sess.Videos[j].Duration
			}
		}
		return sess.Videos[i].ID < sess.Videos[j].ID
	})
	for i := range sess.Videos {
		enrichVideoPartsOffset(&sess.Videos[i])
		if sess.Videos[i].PartsCount == 0 && len(sess.Videos[i].Parts) > 0 {
			sess.Videos[i].PartsCount = len(sess.Videos[i].Parts)
		}
		if sess.Videos[i].SourceType == model.SourceOfficial {
			sess.HasOfficial = true
		} else {
			sess.HasThirdParty = true
		}
		end := int(sess.Videos[i].OffsetSec) + sess.Videos[i].Duration
		if end > maxEnd {
			maxEnd = end
		}
	}
	sess.MaxDuration = maxEnd
}

// handleLookupSessionsByBVIDs 供油猴先从 B站按页拉取一批 BV 号后，按需批量查询服务端纯打标数据（每次仅返回 ~2-4 KB）
func (s *Server) handleLookupSessionsByBVIDs(c *gin.Context) {
	var req struct {
		BVIDs []string `json:"bvids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}

	seen := make(map[string]bool, len(req.BVIDs))
	bvids := make([]string, 0, len(req.BVIDs))
	for _, raw := range req.BVIDs {
		bv := strings.TrimSpace(raw)
		if bv == "" || seen[bv] {
			continue
		}
		seen[bv] = true
		bvids = append(bvids, bv)
		if len(bvids) >= 150 {
			break
		}
	}

	type gameBadge struct {
		ID    uint   `json:"id"`
		Name  string `json:"name"`
		Color string `json:"color"`
	}
	type lookupEntry struct {
		SessionID    uint        `json:"session_id"`
		OffsetSec    float64     `json:"offset_sec"`
		SourceType   string      `json:"source_type"`
		SegmentCount int64       `json:"segment_count"`
		AIDraftCount int         `json:"ai_draft_count,omitempty"`
		Games        []gameBadge `json:"games,omitempty"`
	}

	byBVID := make(map[string]lookupEntry)
	if len(bvids) == 0 {
		c.JSON(http.StatusOK, gin.H{"pure_data_mode": s.cfg.PureDataMode, "by_bvid": byBVID})
		return
	}

	var videos []model.Video
	s.db.Select("bvid, session_id, offset_sec, source_type").Where("bvid IN ?", bvids).Find(&videos)
	if len(videos) == 0 {
		c.JSON(http.StatusOK, gin.H{"pure_data_mode": s.cfg.PureDataMode, "by_bvid": byBVID})
		return
	}

	sessIDSet := make(map[uint]bool, len(videos))
	sessIDs := make([]uint, 0, len(videos))
	for _, v := range videos {
		if v.SessionID > 0 && !sessIDSet[v.SessionID] {
			sessIDSet[v.SessionID] = true
			sessIDs = append(sessIDs, v.SessionID)
		}
	}

	// 1) 查询命中场次的已发布人工切片及关联游戏
	var segs []model.Segment
	if len(sessIDs) > 0 {
		s.db.Preload("Game").
			Where("session_id IN ? AND score > ? AND shadow_hidden = ?", sessIDs, service.HideScoreThreshold, false).
			Order("start_time ASC").
			Find(&segs)
	}
	segCountMap := make(map[uint]int64, len(sessIDs))
	sessGamesMap := make(map[uint][]gameBadge, len(sessIDs))
	sessSeenGame := make(map[uint]map[string]bool, len(sessIDs))
	addGame := func(sid uint, g gameBadge) {
		if g.Name == "" || strings.HasPrefix(g.Name, "未知游戏") || strings.Contains(g.Name, "待确认") {
			return
		}
		if sessSeenGame[sid] == nil {
			sessSeenGame[sid] = make(map[string]bool)
		}
		key := strings.ToLower(g.Name)
		if sessSeenGame[sid][key] || len(sessGamesMap[sid]) >= 6 {
			return
		}
		sessSeenGame[sid][key] = true
		sessGamesMap[sid] = append(sessGamesMap[sid], g)
	}
	manualIntervalsBySess := make(map[uint][]timeInterval, len(sessIDs))
	for _, seg := range segs {
		segCountMap[seg.SessionID]++
		manualIntervalsBySess[seg.SessionID] = append(manualIntervalsBySess[seg.SessionID], timeInterval{
			start:  seg.StartTime,
			end:    seg.EndTime,
			uuid:   seg.UUID,
			gameID: seg.GameID,
		})
		if seg.Game != nil && seg.Game.Type != model.GameTypeCategory {
			color := seg.Game.Color
			if color == "" {
				color = "#3b82f6"
			}
			addGame(seg.SessionID, gameBadge{ID: seg.Game.ID, Name: seg.Game.Name, Color: color})
		}
	}

	// 2) 查询命中场次的最新已完成视觉/AI分段草稿
	aiDraftCountMap := make(map[uint]int, len(sessIDs))
	if len(sessIDs) > 0 {
		var jobs []model.AIAnalysisJob
		s.db.Select("id, session_id, drafts_json").
			Where("session_id IN ? AND status = ?", sessIDs, "done").
			Order("id DESC").
			Find(&jobs)

		seenJob := make(map[uint]bool, len(sessIDs))
		draftsBySess := make(map[uint][]model.AIDraftSegment)
		neededGameIDs := make([]uint, 0)
		seenGID := make(map[uint]bool)

		for _, j := range jobs {
			if seenJob[j.SessionID] || j.DraftsJSON == "" {
				continue
			}
			seenJob[j.SessionID] = true
			var drafts []model.AIDraftSegment
			if json.Unmarshal([]byte(j.DraftsJSON), &drafts) != nil {
				continue
			}
			draftsBySess[j.SessionID] = drafts
			for _, d := range drafts {
				if d.Status == service.AIDraftStatusPending {
					aiDraftCountMap[j.SessionID]++
				}
				if d.Status != "dismissed" && d.MatchedGameID != nil && *d.MatchedGameID > 0 && !seenGID[*d.MatchedGameID] {
					seenGID[*d.MatchedGameID] = true
					neededGameIDs = append(neededGameIDs, *d.MatchedGameID)
				}
			}
		}

		gameByID := make(map[uint]model.Game)
		if len(neededGameIDs) > 0 {
			var gs []model.Game
			s.db.Select("id, name, color, type").Where("id IN ?", neededGameIDs).Find(&gs)
			for _, g := range gs {
				gameByID[g.ID] = g
			}
		}

		for sid, drafts := range draftsBySess {
			intervals := manualIntervalsBySess[sid]
			for _, d := range drafts {
				if d.Status == "dismissed" || d.Kind == "category" {
					continue
				}
				if len(intervals) > 0 {
					if d.Status == service.AIDraftStatusAdopted {
						continue
					}
					if _, _, covered, _ := draftCoveredByManual(d.StartTime, d.EndTime, intervals); covered {
						continue
					}
				}
				if d.MatchedGameID != nil && *d.MatchedGameID > 0 {
					if g, ok := gameByID[*d.MatchedGameID]; ok && g.Type != model.GameTypeCategory {
						color := g.Color
						if color == "" {
							color = "#8b5cf6"
						}
						addGame(sid, gameBadge{ID: g.ID, Name: g.Name, Color: color})
					}
				}
			}
		}
	}

	for _, v := range videos {
		byBVID[v.BVID] = lookupEntry{
			SessionID:    v.SessionID,
			OffsetSec:    v.OffsetSec,
			SourceType:   v.SourceType,
			SegmentCount: segCountMap[v.SessionID],
			AIDraftCount: aiDraftCountMap[v.SessionID],
			Games:        sessGamesMap[v.SessionID],
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"pure_data_mode": s.cfg.PureDataMode,
		"by_bvid":        byBVID,
	})
}

// handleTaggedSessionsIndex 返回纯已打标场次与 BV 极简索引（供油猴本地直拉全量 B 站直播列表时做前端合并，单次仅几 KB）
func (s *Server) handleTaggedSessionsIndex(c *gin.Context) {
	setPublicEdgeCache(c, 30)
	cacheKey := "tagged_index"
	if s.respCache.ServeJSON(c, cacheKey) {
		return
	}

	type segCountRow struct {
		SessionID uint
		Cnt       int64
	}
	var segRows []segCountRow
	s.db.Model(&model.Segment{}).
		Select("session_id, count(*) as cnt").
		Where("score > ? AND shadow_hidden = ?", service.HideScoreThreshold, false).
		Group("session_id").
		Scan(&segRows)

	segMap := make(map[uint]int64, len(segRows))
	for _, r := range segRows {
		segMap[r.SessionID] = r.Cnt
	}

	// 统计每场最新 AI 草稿待审数
	var jobs []model.AIAnalysisJob
	s.db.Order("id DESC").Find(&jobs)
	aiDraftMap := make(map[uint]int)
	seenJob := make(map[uint]bool)
	for _, j := range jobs {
		if seenJob[j.SessionID] {
			continue
		}
		seenJob[j.SessionID] = true
		if j.DraftsJSON != "" {
			var drafts []model.AIDraftSegment
			if json.Unmarshal([]byte(j.DraftsJSON), &drafts) == nil {
				for _, d := range drafts {
					if d.Status == service.AIDraftStatusPending {
						aiDraftMap[j.SessionID]++
					}
				}
			}
		}
	}

	var videos []model.Video
	s.db.Select("bvid, session_id, offset_sec, source_type").Find(&videos)

	type bvidIndexItem struct {
		SessionID    uint    `json:"session_id"`
		SegmentCount int64   `json:"segment_count"`
		AIDraftCount int     `json:"ai_draft_count,omitempty"`
		OffsetSec    float64 `json:"offset_sec"`
		SourceType   string  `json:"source_type"`
	}
	byBVID := make(map[string]bvidIndexItem)
	for _, v := range videos {
		sc := segMap[v.SessionID]
		ac := aiDraftMap[v.SessionID]
		if sc == 0 && ac == 0 {
			continue
		}
		byBVID[v.BVID] = bvidIndexItem{
			SessionID:    v.SessionID,
			SegmentCount: sc,
			AIDraftCount: ac,
			OffsetSec:    v.OffsetSec,
			SourceType:   v.SourceType,
		}
	}
	resp := gin.H{
		"pure_data_mode": s.cfg.PureDataMode,
		"by_bvid":        byBVID,
	}
	if raw, err := json.Marshal(resp); err == nil {
		s.respCache.SetAndServeJSON(c, cacheKey, raw, 30*time.Second)
		return
	}
	c.JSON(http.StatusOK, resp)
}

func normalizeDirectBiliCDN(raw string) string {
	u := strings.TrimSpace(raw)
	if strings.HasPrefix(u, "//") {
		return "https:" + u
	}
	if strings.HasPrefix(u, "http://") {
		return "https://" + strings.TrimPrefix(u, "http://")
	}
	return u
}

const sessionsSnapshotTTL = 60 * time.Second

type cachedSessionItem struct {
	sess           model.StreamSession
	searchHaystack string
}

type sessionsSnapshot struct {
	builtAt time.Time
	items   []cachedSessionItem
}

type sessionsSnapshotCache struct {
	mu      sync.RWMutex
	buildMu sync.Mutex
	snap    *sessionsSnapshot
}

func newSessionsSnapshotCache() *sessionsSnapshotCache {
	return &sessionsSnapshotCache{}
}

func (c *sessionsSnapshotCache) Invalidate() {
	c.mu.Lock()
	c.snap = nil
	c.mu.Unlock()
}

func (s *Server) getSessionsSnapshot() (*sessionsSnapshot, error) {
	if s.sessionsCache != nil {
		s.sessionsCache.mu.RLock()
		snap := s.sessionsCache.snap
		s.sessionsCache.mu.RUnlock()
		if snap != nil && time.Since(snap.builtAt) < sessionsSnapshotTTL {
			return snap, nil
		}
		s.sessionsCache.buildMu.Lock()
		defer s.sessionsCache.buildMu.Unlock()

		s.sessionsCache.mu.RLock()
		snap = s.sessionsCache.snap
		s.sessionsCache.mu.RUnlock()
		if snap != nil && time.Since(snap.builtAt) < sessionsSnapshotTTL {
			return snap, nil
		}
	}

	snap, err := s.buildSessionsSnapshot()
	if err != nil {
		return nil, err
	}
	if s.sessionsCache != nil {
		s.sessionsCache.mu.Lock()
		s.sessionsCache.snap = snap
		s.sessionsCache.mu.Unlock()
	}
	return snap, nil
}

func (s *Server) buildSessionsSnapshot() (*sessionsSnapshot, error) {
	now := time.Now()
	policy := service.DefaultSyncPolicy(30)
	if s.syncSvc != nil {
		policy = s.syncSvc.GetPolicy()
	}

	// 列表页无需序列化全量 VideoPart 对象，改为只加载 Videos + 聚合 parts_count；
	// 全量聚合结果缓存在内存中间快照中，翻页与关键字检索直接走 O(N) 内存切片（~1ms）
	var sessions []model.StreamSession
	if err := s.db.Preload("Videos").Order("stream_date DESC, id DESC").Find(&sessions).Error; err != nil {
		return nil, err
	}

	type partCountRow struct {
		VideoID uint
		Cnt     int
	}
	var partRows []partCountRow
	s.db.Model(&model.VideoPart{}).Select("video_id, count(*) as cnt").Group("video_id").Scan(&partRows)
	partCntMap := make(map[uint]int, len(partRows))
	for _, r := range partRows {
		partCntMap[r.VideoID] = r.Cnt
	}
	for i := range sessions {
		for j := range sessions[i].Videos {
			if pc := partCntMap[sessions[i].Videos[j].ID]; pc > 0 {
				sessions[i].Videos[j].PartsCount = pc
			} else {
				sessions[i].Videos[j].PartsCount = 1
			}
		}
	}

	type segGameRow struct {
		SessionID uint
		GameID    uint
		StartTime float64
		EndTime   float64
	}
	var segGameRows []segGameRow
	s.db.Model(&model.Segment{}).
		Select("session_id, game_id, start_time, end_time").
		Where("score > ? AND shadow_hidden = ?", service.HideScoreThreshold, false).
		Order("start_time ASC").
		Scan(&segGameRows)

	cntMap := make(map[uint]int64, len(segGameRows))
	sessGameIDs := make(map[uint][]uint)
	sessGameSeen := make(map[uint]map[uint]bool)
	manualBySess := make(map[uint][]timeInterval)
	addSessGame := func(sid, gid uint) {
		if gid == 0 {
			return
		}
		if sessGameSeen[sid] == nil {
			sessGameSeen[sid] = make(map[uint]bool)
		}
		if !sessGameSeen[sid][gid] {
			sessGameSeen[sid][gid] = true
			sessGameIDs[sid] = append(sessGameIDs[sid], gid)
		}
	}
	for _, r := range segGameRows {
		cntMap[r.SessionID]++
		addSessGame(r.SessionID, r.GameID)
		manualBySess[r.SessionID] = append(manualBySess[r.SessionID], timeInterval{
			start:  r.StartTime,
			end:    r.EndTime,
			gameID: r.GameID,
		})
	}

	var allGames []model.Game
	s.db.Select("id, type, name, name_en, aliases, color").Find(&allGames)
	gameByID := make(map[uint]model.Game, len(allGames))
	gameSearchText := make(map[uint]string, len(allGames))
	for _, g := range allGames {
		gameByID[g.ID] = g
		gameSearchText[g.ID] = strings.ToLower(g.Name + " " + g.NameEN + " " + g.Aliases)
	}

	// 批量查询每场直播最新 AI 分析任务状态、待审核草稿数与已匹配游戏列表
	var aiJobs []model.AIAnalysisJob
	s.db.Select("id, session_id, status, drafts_json").Order("id DESC").Find(&aiJobs)
	aiJobMap := make(map[uint]model.AIAnalysisJob)
	for _, j := range aiJobs {
		if _, exists := aiJobMap[j.SessionID]; !exists {
			aiJobMap[j.SessionID] = j
		}
	}

	items := make([]cachedSessionItem, 0, len(sessions))
	var sb strings.Builder
	for i := range sessions {
		sess := &sessions[i]
		if len(sess.Videos) == 0 {
			continue
		}
		enrichSessionSummary(sess, cntMap[sess.ID])
		sess.CompletenessStatus, sess.CompletenessDetail = service.ComputeSessionCompleteness(sess, now, policy)
		if aj, ok := aiJobMap[sess.ID]; ok {
			sess.AIJobStatus = aj.Status
			if aj.DraftsJSON != "" {
				var ds []model.AIDraftSegment
				if err := json.Unmarshal([]byte(aj.DraftsJSON), &ds); err == nil {
					pending := 0
					intervals := manualBySess[sess.ID]
					for _, d := range ds {
						if d.Status == service.AIDraftStatusPending {
							if len(intervals) > 0 {
								if _, _, covered, _ := draftCoveredByManual(d.StartTime, d.EndTime, intervals); covered {
									continue
								}
							}
							pending++
							if d.MatchedGameID != nil && *d.MatchedGameID > 0 {
								addSessGame(sess.ID, *d.MatchedGameID)
							}
						}
					}
					sess.AIDraftCount = pending
				}
			}
		}

		// 组装本场游戏标签胶囊（排除杂谈/休息等 category 常规环节）
		if gids := sessGameIDs[sess.ID]; len(gids) > 0 {
			chips := make([]model.SessionGameChip, 0, len(gids))
			for _, gid := range gids {
				if g, ok := gameByID[gid]; ok && g.Type != model.GameTypeCategory {
					chips = append(chips, model.SessionGameChip{
						ID:    g.ID,
						Name:  g.Name,
						Color: g.Color,
					})
				}
			}
			sess.Games = chips
		}

		sb.Reset()
		sb.WriteString(strings.ToLower(sess.Title))
		sb.WriteByte('\n')
		sb.WriteString(strings.ToLower(sess.StreamDate))
		for _, v := range sess.Videos {
			sb.WriteByte('\n')
			sb.WriteString(strings.ToLower(v.Title))
			sb.WriteByte('\n')
			sb.WriteString(strings.ToLower(v.BVID))
			sb.WriteByte('\n')
			sb.WriteString(strings.ToLower(v.OwnerName))
		}
		for _, gid := range sessGameIDs[sess.ID] {
			if txt := gameSearchText[gid]; txt != "" {
				sb.WriteByte('\n')
				sb.WriteString(txt)
			}
		}

		items = append(items, cachedSessionItem{
			sess:           *sess,
			searchHaystack: sb.String(),
		})
	}

	return &sessionsSnapshot{
		builtAt: now,
		items:   items,
	}, nil
}

// handleListSessions 按“直播场次”聚合展示（支持：有官方+第三方、仅官方、无官方仅第三方、待打标/已打标）
func (s *Server) handleListSessions(c *gin.Context) {
	setPublicEdgeCache(c, 30)
	cacheKey := "sessions:" + c.Request.URL.RawQuery
	if s.respCache.ServeJSON(c, cacheKey) {
		return
	}

	snap, err := s.getSessionsSnapshot()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	mode := c.Query("mode")                 // all | official | third_party_only | multi_source
	tagStatus := c.Query("tag_status")      // all | untagged | tagged | ai_draft
	completeness := c.Query("completeness") // all | live_updating | waiting_official | complete | missing_official | missing_third_party | duration_mismatch | attention
	qLower := strings.ToLower(strings.TrimSpace(c.Query("q")))

	filtered := make([]model.StreamSession, 0, len(snap.items))
	for i := range snap.items {
		it := &snap.items[i]
		sess := &it.sess

		if mode == "official" && !sess.HasOfficial {
			continue
		}
		if mode == "third_party_only" && (sess.HasOfficial || !sess.HasThirdParty) {
			continue
		}
		if mode == "multi_source" && len(sess.Videos) < 2 {
			continue
		}
		if tagStatus == "untagged" && sess.SegmentCnt > 0 {
			continue
		}
		if tagStatus == "tagged" && sess.SegmentCnt == 0 {
			continue
		}
		if tagStatus == "ai_draft" && sess.AIDraftCount == 0 {
			continue
		}
		if completeness != "" && completeness != "all" {
			if completeness == "attention" {
				if sess.CompletenessStatus == model.SessionCompletenessComplete ||
					sess.CompletenessStatus == model.SessionCompletenessHistoricalArchive {
					continue
				}
			} else if sess.CompletenessStatus != completeness {
				continue
			}
		}
		if qLower != "" && !strings.Contains(it.searchHaystack, qLower) {
			continue
		}

		filtered = append(filtered, *sess)
	}

	total := len(filtered)
	page, _ := strconv.Atoi(c.Query("page"))
	pageSize, _ := strconv.Atoi(c.Query("page_size"))

	outItems := filtered
	hasMore := false
	if pageSize > 0 {
		if pageSize > 100 {
			pageSize = 100
		}
		if page < 1 {
			page = 1
		}
		start := (page - 1) * pageSize
		if start >= total {
			outItems = []model.StreamSession{}
		} else {
			end := start + pageSize
			if end > total {
				end = total
			}
			outItems = filtered[start:end]
			hasMore = end < total
		}
	}

	payload := gin.H{
		"items":     outItems,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
		"has_more":  hasMore,
	}
	if raw, err := json.Marshal(payload); err == nil {
		s.respCache.SetAndServeJSON(c, cacheKey, raw, 30*time.Second)
		return
	}
	c.JSON(http.StatusOK, payload)
}

func (s *Server) handleGetSession(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid session id"})
		return
	}

	var sess model.StreamSession
	if err := s.db.Preload("Videos.Parts").First(&sess, id).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "直播场次不存在"})
		return
	}

	var segCnt int64
	s.db.Model(&model.Segment{}).
		Where("session_id = ? AND score > ? AND shadow_hidden = ?", sess.ID, service.HideScoreThreshold, false).
		Count(&segCnt)
	enrichSessionSummary(&sess, segCnt)
	policy := service.DefaultSyncPolicy(30)
	if s.syncSvc != nil {
		policy = s.syncSvc.GetPolicy()
	}
	sess.CompletenessStatus, sess.CompletenessDetail = service.ComputeSessionCompleteness(&sess, time.Now(), policy)

	c.JSON(http.StatusOK, sess)
}

func (s *Server) handleProxyImage(c *gin.Context) {
	if !c.GetBool(ctxKeyAdminEnabled) {
		c.JSON(http.StatusForbidden, gin.H{"error": "公网端口禁止服务端图片代理，请客户端直连同源封面或 CDN"})
		return
	}
	rawURL := c.Query("url")
	if rawURL == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing url parameter"})
		return
	}

	data, contentType, err := s.mediaCache.GetOrFetchImage(c.Request.Context(), rawURL)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": err.Error()})
		return
	}

	c.Header("Cache-Control", "public, max-age=604800, immutable")
	c.Data(http.StatusOK, contentType, data)
}

func (s *Server) handleListVideos(c *gin.Context) {
	sourceType := c.Query("source_type")
	q := strings.TrimSpace(c.Query("q"))

	tx := s.db.Model(&model.Video{}).Preload("Parts").Order("pub_date DESC")
	if sourceType != "" {
		tx = tx.Where("source_type = ?", sourceType)
	}
	if q != "" {
		like := "%" + q + "%"
		tx = tx.Where("title LIKE ? OR bvid LIKE ? OR owner_name LIKE ?", like, like, like)
	}

	var videos []model.Video
	if err := tx.Limit(100).Find(&videos).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	if len(videos) > 0 {
		sessIDs := make([]uint, 0, len(videos))
		for i := range videos {
			enrichVideoPartsOffset(&videos[i])
			sessIDs = append(sessIDs, videos[i].SessionID)
		}
		type countRow struct {
			SessionID uint
			Cnt       int64
		}
		var counts []countRow
		s.db.Model(&model.Segment{}).
			Select("session_id, count(*) as cnt").
			Where("session_id IN ? AND score > ? AND shadow_hidden = ?", sessIDs, service.HideScoreThreshold, false).
			Group("session_id").
			Scan(&counts)

		cntMap := make(map[uint]int64, len(counts))
		for _, row := range counts {
			cntMap[row.SessionID] = row.Cnt
		}
		for i := range videos {
			videos[i].SegmentCnt = cntMap[videos[i].SessionID]
		}
	}

	c.JSON(http.StatusOK, gin.H{"items": videos})
}

func (s *Server) handleGetVideo(c *gin.Context) {
	bvid, err := bilibili.ExtractBVID(c.Param("bvid"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var video model.Video
	if err := s.db.Preload("Parts").Where("bvid = ?", bvid).First(&video).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "视频未收录，请先导入 BV 号"})
		return
	}
	enrichVideoPartsOffset(&video)

	var sess model.StreamSession
	if video.SessionID > 0 {
		if err := s.db.Preload("Videos.Parts").First(&sess, video.SessionID).Error; err == nil {
			var segCnt int64
			s.db.Model(&model.Segment{}).
				Where("session_id = ? AND score > ? AND shadow_hidden = ?", sess.ID, service.HideScoreThreshold, false).
				Count(&segCnt)
			enrichSessionSummary(&sess, segCnt)
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"video":   video,
		"session": sess,
	})
}

type importVideoReq struct {
	Input          string  `json:"input" binding:"required"`
	SourceType     string  `json:"source_type"`       // official | third_party | "" (自动识别)
	StreamDate     string  `json:"stream_date"`       // 可选：指定直播场次日期 YYYY-MM-DD
	SessionID      uint    `json:"session_id"`        // 可选：直接并入指定直播场次（用于添加同场第三方录播对齐）
	ForceNewStream bool    `json:"force_new_session"` // 可选：强制新建独立直播场次（如同一天播了两场）
	OffsetSec      float64 `json:"offset_sec"`        // 可选：初始时间轴偏移秒数
}

func (s *Server) handleImportVideo(c *gin.Context) {
	if s.cfg.PureDataMode {
		c.JSON(http.StatusForbidden, gin.H{"error": "当前服务端处于纯数据模式（0 请求 B站），请安装油猴插件在本地浏览器拉取新视频"})
		return
	}
	var req importVideoReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请输入有效的 BV 号或视频链接"})
		return
	}

	bvid, err := bilibili.ExtractBVID(req.Input)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	video, err := s.upsertVideoFromBili(c.Request.Context(), bvid, req)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "拉取 B站视频信息失败: " + err.Error()})
		return
	}

	c.JSON(http.StatusOK, video)
}

func (s *Server) upsertVideoFromBili(ctx context.Context, bvid string, req importVideoReq) (*model.Video, error) {
	return s.syncSvc.UpsertVideoByBVID(ctx, bvid, service.UpsertVideoOpts{
		SourceType:     req.SourceType,
		StreamDate:     req.StreamDate,
		SessionID:      req.SessionID,
		ForceNewStream: req.ForceNewStream,
		OffsetSec:      req.OffsetSec,
	})
}

// handleAlignVideo 调整第三方录播与主播直播场次的时间轴偏移 (OffsetSec)、来源类型或合并/拆分场次
func (s *Server) handleAlignVideo(c *gin.Context) {
	bvid, err := bilibili.ExtractBVID(c.Param("bvid"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var req struct {
		OffsetSec       *float64 `json:"offset_sec"`
		SourceType      string   `json:"source_type"`       // 可选切换 official | third_party
		TargetSessionID uint     `json:"target_session_id"` // 可选：并入另一个已存在的直播场次进行对齐
		SplitNewSession bool     `json:"split_new_session"` // 可选：从当前场次拆出为独立场次
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var video model.Video
	if err := s.db.Where("bvid = ?", bvid).First(&video).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "视频不存在"})
		return
	}
	oldSessionID := video.SessionID

	if req.OffsetSec != nil {
		video.OffsetSec = *req.OffsetSec
	}
	if req.SourceType == model.SourceOfficial || req.SourceType == model.SourceThirdParty {
		video.SourceType = req.SourceType
	}

	if req.SplitNewSession {
		newSess := model.StreamSession{
			StreamDate: video.StreamDate,
			Title:      video.Title,
		}
		if err := s.db.Create(&newSess).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		video.SessionID = newSess.ID
	} else if req.TargetSessionID > 0 && req.TargetSessionID != video.SessionID {
		var targetSess model.StreamSession
		if err := s.db.First(&targetSess, req.TargetSessionID).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "目标直播场次不存在"})
			return
		}
		video.SessionID = targetSess.ID
		video.StreamDate = targetSess.StreamDate
	}

	if err := s.db.Save(&video).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	s.consensus.InvalidateSession(oldSessionID)
	s.consensus.InvalidateSession(video.SessionID)

	var sess model.StreamSession
	s.db.Preload("Videos.Parts").First(&sess, video.SessionID)
	var segCnt int64
	s.db.Model(&model.Segment{}).Where("session_id = ?", sess.ID).Count(&segCnt)
	enrichSessionSummary(&sess, segCnt)

	c.JSON(http.StatusOK, gin.H{
		"video":   video,
		"session": sess,
	})
}

// handleAutoVisualAlign 自动拉取当前视频与基准源的雪碧图，通过下半区 256-bit dHash 感知哈希互相关一键精准对齐时间线
func (s *Server) handleAutoVisualAlign(c *gin.Context) {
	bvid, err := bilibili.ExtractBVID(c.Param("bvid"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var req struct {
		RefBVID   string `json:"ref_bvid"`
		AutoApply bool   `json:"auto_apply"`
	}
	_ = c.ShouldBindJSON(&req)

	var targetVideo model.Video
	if err := s.db.Preload("Parts").Where("bvid = ?", bvid).First(&targetVideo).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "待对齐视频不存在"})
		return
	}

	var refVideo model.Video
	if strings.TrimSpace(req.RefBVID) != "" {
		if err := s.db.Preload("Parts").Where("bvid = ?", strings.TrimSpace(req.RefBVID)).First(&refVideo).Error; err != nil {
			c.JSON(http.StatusNotFound, gin.H{"error": "指定的基准参考视频不存在"})
			return
		}
	} else {
		// 自动在同一场次中选取另一个视频源作为基准（优先选带真实分P时钟的录播或官方源）
		var siblings []model.Video
		s.db.Preload("Parts").Where("session_id = ? AND bvid != ?", targetVideo.SessionID, targetVideo.BVID).Find(&siblings)
		if len(siblings) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "当前直播场次下只有一个视频源，请先粘贴导入同场的另一个视频源"})
			return
		}
		refVideo = siblings[0]
		for _, sib := range siblings {
			if len(sib.Parts) > 0 {
				if _, _, hasClock := service.ParseRecorderPartMeta(sib.Parts[0].PartTitle); hasClock {
					refVideo = sib
					break
				}
			}
		}
	}

	result, err := service.AutoAlignBySprites(
		c.Request.Context(),
		s.bili,
		s.mediaCache,
		s.loadOrFetchPartVideoshot,
		targetVideo,
		refVideo,
	)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "缩略图视觉对齐失败: " + err.Error()})
		return
	}

	applied := false
	if req.AutoApply {
		targetVideo.OffsetSec = result.SuggestedOffsetSec
		if err := s.db.Save(&targetVideo).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "保存视觉对齐偏移失败: " + err.Error()})
			return
		}
		s.consensus.InvalidateSession(targetVideo.SessionID)
		applied = true
	}

	c.JSON(http.StatusOK, gin.H{
		"result":  result,
		"applied": applied,
	})
}

// handleSyncStatus 查询后台自动同步任务状态与待打标场次统计
func (s *Server) handleSyncStatus(c *gin.Context) {
	c.JSON(http.StatusOK, s.syncSvc.GetStatus())
}

// handleSyncUPVideos 免 WBI 零风控批量同步「少年Pi (13046) 官方直播回放系列」与「Cyan_Rose_Sea (1957464) 第三方全量投稿」
// 支持 mode="latest" 拉取最新直播，以及 mode="older" 沿游标不断向后翻页获取历史直播回放
func (s *Server) handleSyncUPVideos(c *gin.Context) {
	if s.cfg.PureDataMode {
		c.JSON(http.StatusForbidden, gin.H{"error": "当前服务端处于纯数据模式（0 请求 B站），请安装油猴插件在本地浏览器直拉最新直播场次"})
		return
	}
	req := service.SyncRequest{
		Mode:         "latest",
		Count:        12,
		SyncOfficial: true,
		SyncBackup:   true,
	}
	_ = c.ShouldBindJSON(&req)

	res, err := s.syncSvc.SyncStreams(c.Request.Context(), req, "manual")
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{
			"error":  err.Error(),
			"status": s.syncSvc.GetStatus(),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"mode":              res.Mode,
		"imported_official": res.ImportedOfficial,
		"imported_backup":   res.ImportedBackup,
		"skipped_short":     res.SkippedShort,
		"scanned_official":  res.ScannedOfficial,
		"scanned_backup":    res.ScannedBackup,
		"new_sessions":      res.NewSessions,
		"target_date":       res.TargetDate,
		"trigger":           res.Trigger,
		"status":            s.syncSvc.GetStatus(),
	})
}

// loadOrFetchPartVideoshot 获取单P雪碧图并做数据库持久化缓存
func (s *Server) loadOrFetchPartVideoshot(ctx context.Context, part *model.VideoPart) (*bilibili.VideoshotData, error) {
	var shot bilibili.VideoshotData
	if part.VideoshotJSON != "" {
		if err := json.Unmarshal([]byte(part.VideoshotJSON), &shot); err == nil && len(shot.Images) > 0 {
			return &shot, nil
		}
	}

	if s.cfg.PureDataMode {
		return nil, fmt.Errorf("当前服务端处于纯数据模式（0 请求 B站），请安装油猴插件在本地浏览器直拉雪碧图")
	}

	fetched, err := s.bili.GetVideoshot(ctx, part.BVID, part.CID)
	if err != nil {
		return nil, err
	}
	if raw, mErr := json.Marshal(fetched); mErr == nil {
		s.db.Model(&model.VideoPart{}).Where("id = ?", part.ID).Update("videoshot_json", string(raw))
	}
	return fetched, nil
}

type unifiedTimelineFrameDTO struct {
	GlobalIndex int     `json:"global_index"`
	Page        int     `json:"page"`
	CID         int64   `json:"cid"`
	LocalTS     int     `json:"local_ts"`  // 在当前分P内的秒数
	VideoTS     int     `json:"video_ts"`  // 在本BV全分P贯通时间轴上的累计秒数
	StreamTS    float64 `json:"stream_ts"` // 加上 OffsetSec 对齐后的场次基准时间轴秒数
	SheetIndex  int     `json:"sheet_index"`
	ImgXLen     int     `json:"img_x_len"`
	ImgYLen     int     `json:"img_y_len"`
	OffsetX     int     `json:"offset_x"`
	OffsetY     int     `json:"offset_y"`
	Width       int     `json:"width"`
	Height      int     `json:"height"`
}

// handleGetVideoTimelineShots 一次性并发提取并拼接整个多P视频 (P1..PN) 的完整连续时间轴雪碧图
func (s *Server) handleGetVideoTimelineShots(c *gin.Context) {
	bvid, err := bilibili.ExtractBVID(c.Param("bvid"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var video model.Video
	if err := s.db.Preload("Parts", func(db *gorm.DB) *gorm.DB {
		return db.Order("page ASC")
	}).Where("bvid = ?", bvid).First(&video).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "视频未收录"})
		return
	}
	enrichVideoPartsOffset(&video)

	partsCount := len(video.Parts)
	shotsByIdx := make([]*bilibili.VideoshotData, partsCount)

	// 限制并发度为 4 温和拉取全部分P的雪碧图元数据（命中本地缓存后耗时 < 2ms）
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i := range video.Parts {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			shot, fetchErr := s.loadOrFetchPartVideoshot(c.Request.Context(), &video.Parts[idx])
			if fetchErr == nil {
				shotsByIdx[idx] = shot
			}
		}(i)
	}
	wg.Wait()

	allSheets := make([]string, 0, partsCount*4)
	frames := make([]unifiedTimelineFrameDTO, 0, partsCount*250)
	globalIdx := 0

	for i, part := range video.Parts {
		shot := shotsByIdx[i]
		if shot == nil || len(shot.Images) == 0 {
			continue
		}

		sheetBaseIdx := len(allSheets)
		for _, img := range shot.Images {
			// 直接下发 B站永久静态 CDN URL，前端以 no-referrer 直连，0 图片代理带宽经过服务端！
			allSheets = append(allSheets, normalizeDirectBiliCDN(img))
		}

		perSheet := shot.ImgXLen * shot.ImgYLen
		if perSheet <= 0 {
			perSheet = 100
		}

		for idx, localTS := range shot.Index {
			inPartSheet := idx / perSheet
			if sheetBaseIdx+inPartSheet >= len(allSheets) {
				break
			}
			// 跳过同一分P开头重复的 0 秒帧
			if idx > 0 && localTS == shot.Index[idx-1] {
				continue
			}

			inSheet := idx % perSheet
			col := inSheet % shot.ImgXLen
			row := inSheet / shot.ImgXLen
			videoTS := part.StartOffset + localTS

			frames = append(frames, unifiedTimelineFrameDTO{
				GlobalIndex: globalIdx,
				Page:        part.Page,
				CID:         part.CID,
				LocalTS:     localTS,
				VideoTS:     videoTS,
				StreamTS:    float64(videoTS) + video.OffsetSec,
				SheetIndex:  sheetBaseIdx + inPartSheet,
				ImgXLen:     shot.ImgXLen,
				ImgYLen:     shot.ImgYLen,
				OffsetX:     col * shot.ImgXSize,
				OffsetY:     row * shot.ImgYSize,
				Width:       shot.ImgXSize,
				Height:      shot.ImgYSize,
			})
			globalIdx++
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"bvid":           video.BVID,
		"session_id":     video.SessionID,
		"source_type":    video.SourceType,
		"variant":        video.Variant,
		"title_games":    video.TitleGames,
		"owner_name":     video.OwnerName,
		"offset_sec":     video.OffsetSec,
		"total_duration": video.Duration,
		"parts":          video.Parts,
		"sheets":         allSheets,
		"total_frames":   len(frames),
		"frames":         frames,
	})
}

type cachePartShotItem struct {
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

// handleCacheVideoShots 接收油猴客户端本地直连 B站拉取到的雪碧图元数据并持久化写入 video_parts.videoshot_json（仅补充空缺、不覆盖已有缓存）。
// 一旦某场次被任意油猴用户打开缓存过一次，后续所有访客（含无油猴/手机端）均可直接读库秒开，不再请求 B站 API。
func (s *Server) handleCacheVideoShots(c *gin.Context) {
	bvid, err := bilibili.ExtractBVID(c.Param("bvid"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var req struct {
		Parts []cachePartShotItem `json:"parts"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid payload"})
		return
	}
	if len(req.Parts) == 0 {
		c.JSON(http.StatusOK, gin.H{"cached_parts": 0, "skipped_parts": 0})
		return
	}
	if len(req.Parts) > 120 {
		req.Parts = req.Parts[:120]
	}

	var parts []model.VideoPart
	if err := s.db.Where("bvid = ?", bvid).Find(&parts).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if len(parts) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "视频未收录"})
		return
	}

	byCID := make(map[int64]*model.VideoPart, len(parts))
	for i := range parts {
		byCID[parts[i].CID] = &parts[i]
	}

	cached := 0
	skipped := 0
	for _, item := range req.Parts {
		part, ok := byCID[item.CID]
		if !ok {
			skipped++
			continue
		}
		// 已有有效缓存则不覆盖，避免恶意篡改
		if strings.TrimSpace(part.VideoshotJSON) != "" {
			var existing bilibili.VideoshotData
			if json.Unmarshal([]byte(part.VideoshotJSON), &existing) == nil && len(existing.Images) > 0 {
				skipped++
				continue
			}
		}
		clean, valid := sanitizeVideoshotData(&item.Data)
		if !valid {
			skipped++
			continue
		}
		raw, mErr := json.Marshal(clean)
		if mErr != nil {
			skipped++
			continue
		}
		if err := s.db.Model(&model.VideoPart{}).Where("id = ?", part.ID).Update("videoshot_json", string(raw)).Error; err != nil {
			skipped++
			continue
		}
		part.VideoshotJSON = string(raw)
		cached++
	}

	c.JSON(http.StatusOK, gin.H{
		"bvid":          bvid,
		"cached_parts":  cached,
		"skipped_parts": skipped,
	})
}

type spriteFrameDTO struct {
	Index      int `json:"index"`
	Timestamp  int `json:"timestamp"`
	SheetIndex int `json:"sheet_index"`
	OffsetX    int `json:"offset_x"`
	OffsetY    int `json:"offset_y"`
	Width      int `json:"width"`
	Height     int `json:"height"`
}

func (s *Server) handleGetVideoshot(c *gin.Context) {
	bvid, err := bilibili.ExtractBVID(c.Param("bvid"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	cid, err := strconv.ParseInt(c.Param("cid"), 10, 64)
	if err != nil || cid <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid cid"})
		return
	}

	var part model.VideoPart
	if err := s.db.Where("bvid = ? AND cid = ?", bvid, cid).First(&part).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "未找到该分P，请先导入视频"})
		return
	}

	shot, err := s.loadOrFetchPartVideoshot(c.Request.Context(), &part)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "获取 B站雪碧图失败: " + err.Error()})
		return
	}

	proxiedSheets := make([]string, len(shot.Images))
	for i, img := range shot.Images {
		proxiedSheets[i] = fmt.Sprintf("/api/v1/proxy/image?url=%s", url.QueryEscape(img))
	}

	perSheet := shot.ImgXLen * shot.ImgYLen
	if perSheet <= 0 {
		perSheet = 100
	}

	frames := make([]spriteFrameDTO, 0, len(shot.Index))
	for idx, ts := range shot.Index {
		sheetIdx := idx / perSheet
		if sheetIdx >= len(proxiedSheets) {
			break
		}
		inSheet := idx % perSheet
		col := inSheet % shot.ImgXLen
		row := inSheet / shot.ImgXLen

		frames = append(frames, spriteFrameDTO{
			Index:      idx,
			Timestamp:  ts,
			SheetIndex: sheetIdx,
			OffsetX:    col * shot.ImgXSize,
			OffsetY:    row * shot.ImgYSize,
			Width:      shot.ImgXSize,
			Height:     shot.ImgYSize,
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"bvid":         bvid,
		"cid":          cid,
		"duration":     part.Duration,
		"img_x_len":    shot.ImgXLen,
		"img_y_len":    shot.ImgYLen,
		"img_x_size":   shot.ImgXSize,
		"img_y_size":   shot.ImgYSize,
		"sheets":       proxiedSheets,
		"total_frames": len(frames),
		"frames":       frames,
	})
}
