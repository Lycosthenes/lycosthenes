package api

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// CollabTaskItem 统一协作广场任务卡片（聚合：AI 未知游戏 + 社区帮认求助 + 按切片去重的公开纠错反馈）
type CollabTaskItem struct {
	TaskKey             string                        `json:"task_key"`
	TaskType            string                        `json:"task_type"`             // identify | wrong_game | time_fix | source_issue
	SourceKind          string                        `json:"source_kind,omitempty"` // ai | community | returned | feedback
	SessionID           uint                          `json:"session_id"`
	StreamDate          string                        `json:"stream_date"`
	SessionTitle        string                        `json:"session_title"`
	StartTime           float64                       `json:"start_time"`
	EndTime             float64                       `json:"end_time"`
	DurationSec         float64                       `json:"duration_sec"`
	PrimaryBVID         string                        `json:"primary_bvid"`
	Sources             []service.VideoJumpProjection `json:"sources"`
	ThumbURL            string                        `json:"thumb_url,omitempty"`
	DraftID             string                        `json:"draft_id,omitempty"`
	DraftJobID          uint                          `json:"draft_job_id,omitempty"`
	RequestID           uint                          `json:"request_id,omitempty"`
	SegmentUUID         string                        `json:"segment_uuid,omitempty"`
	GameID              uint                          `json:"game_id,omitempty"`
	GameName            string                        `json:"game_name,omitempty"`
	GameHeaderImage     string                        `json:"game_header_image,omitempty"`
	Locked              bool                          `json:"locked,omitempty"`
	ClueNote            string                        `json:"clue_note,omitempty"`
	Nickname            string                        `json:"nickname,omitempty"`
	HeatScore           int                           `json:"heat_score"`
	FeedbackCount       int                           `json:"feedback_count,omitempty"`
	TotalAgreeCount     int                           `json:"total_agree_count,omitempty"`
	PrimaryFeedbackID   uint                          `json:"primary_feedback_id,omitempty"`
	FeedbackIDs         []uint                        `json:"feedback_ids,omitempty"`
	Categories          []string                      `json:"categories,omitempty"`
	Messages            []string                      `json:"messages,omitempty"`
	ProposedSegmentUUID string                        `json:"proposed_segment_uuid,omitempty"`
	ProposedGameName    string                        `json:"proposed_game_name,omitempty"`
	CanConfirmResolved  bool                          `json:"can_confirm_resolved,omitempty"`
	CreatedAt           time.Time                     `json:"created_at"`
}

func feedbackCategoryToTaskType(cat string) string {
	switch cat {
	case "wrong_game":
		return "wrong_game"
	case "too_early", "too_late", "wrong_end", "wrong_time":
		return "time_fix"
	default:
		return "source_issue"
	}
}

type collabPoolCounts struct {
	All         int `json:"all"`
	Identify    int `json:"identify"`
	WrongGame   int `json:"wrong_game"`
	TimeFix     int `json:"time_fix"`
	SourceIssue int `json:"source_issue"`
}

type collabFeedbackGroup struct {
	key      string
	taskType string
	sessID   uint
	segUUID  string
	rows     []model.FeedbackReport
}

type collabPoolLookups struct {
	sessMap       map[uint]model.StreamSession
	gameMap       map[uint]model.Game
	aiDraftLookup map[string]model.AIDraftSegment
}

// loadCollabManualState 加载有效人工切片索引与有效场次集合，供帮认求助覆盖过滤和纠错关联复用
func (s *Server) loadCollabManualState() (map[uint][]service.ManualInterval, map[string]model.Segment, map[uint]bool, error) {
	var manualSegs []model.Segment
	if err := s.db.Select("uuid, session_id, start_time, end_time, game_id, locked").
		Where("shadow_hidden = ? AND score > ?", false, service.HideScoreThreshold).
		Find(&manualSegs).Error; err != nil {
		return nil, nil, nil, err
	}
	manualBySess := make(map[uint][]service.ManualInterval)
	segByUUID := make(map[string]model.Segment, len(manualSegs))
	for _, seg := range manualSegs {
		segByUUID[seg.UUID] = seg
		if seg.SessionID == 0 || seg.EndTime <= seg.StartTime {
			continue
		}
		manualBySess[seg.SessionID] = append(manualBySess[seg.SessionID], service.ManualInterval{
			Start:  seg.StartTime,
			End:    seg.EndTime,
			UUID:   seg.UUID,
			GameID: seg.GameID,
		})
	}

	var existingSessionIDs []uint
	if err := s.db.Model(&model.StreamSession{}).Pluck("id", &existingSessionIDs).Error; err != nil {
		return nil, nil, nil, err
	}
	validSess := make(map[uint]bool, len(existingSessionIDs))
	for _, id := range existingSessionIDs {
		validSess[id] = true
	}
	return manualBySess, segByUUID, validSess, nil
}

// collectCollabFeedbackGroups 加载活跃公开纠错反馈（过滤 Shadowban），按 (session_id, segment_uuid, task_type) 去重聚合
func (s *Server) collectCollabFeedbackGroups(
	validSess map[uint]bool,
	segByUUID map[string]model.Segment,
	sidSet map[uint]bool,
) ([]string, map[string]*collabFeedbackGroup, map[uint]bool, error) {
	var openFbs []model.FeedbackReport
	if err := s.db.Where("status = ?", "open").
		Order("agree_count DESC, id DESC").
		Limit(300).
		Find(&openFbs).Error; err != nil {
		return nil, nil, nil, err
	}

	bannedFbUsers := make(map[string]bool)
	if len(openFbs) > 0 {
		uSet := make(map[string]bool)
		uList := make([]string, 0, len(openFbs))
		for _, f := range openFbs {
			if f.SubmitterID != "" && !uSet[f.SubmitterID] {
				uSet[f.SubmitterID] = true
				uList = append(uList, f.SubmitterID)
			}
		}
		if len(uList) > 0 {
			var banned []string
			if err := s.db.Model(&model.Contributor{}).Where("user_id IN ? AND shadowbanned = ?", uList, true).Pluck("user_id", &banned).Error; err != nil {
				return nil, nil, nil, err
			}
			for _, u := range banned {
				bannedFbUsers[u] = true
			}
		}
	}

	fbGroupOrder := make([]string, 0)
	fbGroups := make(map[string]*collabFeedbackGroup)
	needDraftLookup := make(map[uint]bool)
	missingSegUUIDs := make([]string, 0)

	for _, f := range openFbs {
		if f.SessionID == 0 || !validSess[f.SessionID] {
			continue
		}
		if f.SubmitterID != "" && bannedFbUsers[f.SubmitterID] {
			continue
		}
		tt := feedbackCategoryToTaskType(f.Category)
		gk := fmt.Sprintf("%d|%s|%s", f.SessionID, f.SegmentUUID, tt)
		g, ok := fbGroups[gk]
		if !ok {
			g = &collabFeedbackGroup{key: gk, taskType: tt, sessID: f.SessionID, segUUID: f.SegmentUUID}
			fbGroups[gk] = g
			fbGroupOrder = append(fbGroupOrder, gk)
		}
		g.rows = append(g.rows, f)
		sidSet[f.SessionID] = true
		if f.SegmentUUID != "" {
			if strings.HasPrefix(f.SegmentUUID, "ai-draft-") {
				needDraftLookup[f.SessionID] = true
			} else if _, exists := segByUUID[f.SegmentUUID]; !exists {
				missingSegUUIDs = append(missingSegUUIDs, f.SegmentUUID)
			}
		}
	}

	if len(missingSegUUIDs) > 0 {
		var extraSegs []model.Segment
		if err := s.db.Unscoped().Select("uuid, session_id, start_time, end_time, game_id, locked").Where("uuid IN ?", missingSegUUIDs).Find(&extraSegs).Error; err != nil {
			return nil, nil, nil, err
		}
		for _, sg := range extraSegs {
			segByUUID[sg.UUID] = sg
		}
	}
	return fbGroupOrder, fbGroups, needDraftLookup, nil
}

// loadCollabPoolLookups 批量预加载任务池所需的 AI 草稿、场次视频分P以及游戏元数据
func (s *Server) loadCollabPoolLookups(
	sidSet map[uint]bool,
	needDraftLookup map[uint]bool,
	fbGroups map[string]*collabFeedbackGroup,
	segByUUID map[string]model.Segment,
) (collabPoolLookups, error) {
	var aiDraftLookup map[string]model.AIDraftSegment
	if len(needDraftLookup) > 0 {
		sids := make([]uint, 0, len(needDraftLookup))
		for sid := range needDraftLookup {
			sids = append(sids, sid)
		}
		var err error
		aiDraftLookup, err = s.feedbackDrafts(sids)
		if err != nil {
			return collabPoolLookups{}, err
		}
	}

	sids := make([]uint, 0, len(sidSet))
	for sid := range sidSet {
		sids = append(sids, sid)
	}
	var sessions []model.StreamSession
	if len(sids) > 0 {
		if err := s.db.Preload("Videos.Parts").Where("id IN ?", sids).Find(&sessions).Error; err != nil {
			return collabPoolLookups{}, err
		}
	}
	sessMap := make(map[uint]model.StreamSession, len(sessions))
	for i := range sessions {
		enrichSessionSummary(&sessions[i], 0)
		sessMap[sessions[i].ID] = sessions[i]
	}

	gameIDSet := make(map[uint]bool)
	for _, g := range fbGroups {
		for _, r := range g.rows {
			if r.GameID > 0 {
				gameIDSet[r.GameID] = true
			}
		}
		if g.segUUID != "" {
			if sg, ok := segByUUID[g.segUUID]; ok && sg.GameID > 0 {
				gameIDSet[sg.GameID] = true
			} else if strings.HasPrefix(g.segUUID, "ai-draft-") {
				if d, ok := aiDraftLookup[fmt.Sprintf("%d:%s", g.sessID, strings.TrimPrefix(g.segUUID, "ai-draft-"))]; ok && d.MatchedGameID != nil && *d.MatchedGameID > 0 {
					gameIDSet[*d.MatchedGameID] = true
				}
			}
		}
	}
	gameMap := make(map[uint]model.Game, len(gameIDSet))
	if len(gameIDSet) > 0 {
		gids := make([]uint, 0, len(gameIDSet))
		for gid := range gameIDSet {
			gids = append(gids, gid)
		}
		var games []model.Game
		if err := s.db.Select("id, name, header_image").Where("id IN ?", gids).Find(&games).Error; err != nil {
			return collabPoolLookups{}, err
		}
		for _, gm := range games {
			gameMap[gm.ID] = gm
		}
	}

	return collabPoolLookups{
		sessMap:       sessMap,
		gameMap:       gameMap,
		aiDraftLookup: aiDraftLookup,
	}, nil
}

func projectCollabVideoSources(sess model.StreamSession, preferredBVID string, previewTS, endTS float64) (string, []service.VideoJumpProjection) {
	pseudoSeg := model.Segment{SessionID: sess.ID, StartTime: previewTS, EndTime: endTS}
	sources := make([]service.VideoJumpProjection, 0, len(sess.Videos))
	primaryBV := preferredBVID
	for _, vid := range sess.Videos {
		if primaryBV == "" || vid.SourceType == "official" {
			primaryBV = vid.BVID
		}
		if proj, ok := service.ProjectSegmentToVideo(pseudoSeg, vid); ok {
			proj.JumpURL = fmt.Sprintf("https://www.bilibili.com/video/%s/?p=%d&t=%d", proj.BVID, proj.Page, proj.LocalStart)
			sources = append(sources, *proj)
		}
	}
	service.SortJumpProjections(sources)
	return primaryBV, sources
}

// buildCollabTaskPool 构建全站统一协作广场任务池（被 GET /api/v1/collab/tasks 和 GET /api/v1/site/info 共用，保证数字 100% 一致）
func (s *Server) buildCollabTaskPool(viewerPubUserID string) ([]CollabTaskItem, collabPoolCounts, []string, error) {
	// 1) 加载全部 AI 未知草稿与社区/打回帮认求助（复用统一人工覆盖过滤）
	manualBySess, segByUUID, validSess, err := s.loadCollabManualState()
	if err != nil {
		return nil, collabPoolCounts{}, nil, err
	}
	aiRawList, sidSet, err := s.activeUnconfirmedDrafts(manualBySess, validSess)
	if err != nil {
		return nil, collabPoolCounts{}, nil, err
	}

	commReqs, err := s.collectActiveCommunityUnconfirmedRequests(manualBySess, validSess)
	if err != nil {
		return nil, collabPoolCounts{}, nil, err
	}
	for _, r := range commReqs {
		sidSet[r.SessionID] = true
	}

	// 2) 加载并聚合所有活跃公开纠错反馈
	fbGroupOrder, fbGroups, needDraftLookup, err := s.collectCollabFeedbackGroups(validSess, segByUUID, sidSet)
	if err != nil {
		return nil, collabPoolCounts{}, nil, err
	}

	// 3) 批量预加载关联的 AI 草稿、场次视频分P、游戏信息
	lookups, err := s.loadCollabPoolLookups(sidSet, needDraftLookup, fbGroups, segByUUID)
	if err != nil {
		return nil, collabPoolCounts{}, nil, err
	}
	thumbDir := s.unconfirmedThumbsDir()

	items := make([]CollabTaskItem, 0, len(aiRawList)+len(commReqs)+len(fbGroups))
	counts := collabPoolCounts{}
	monthSet := make(map[string]bool)

	// 组装 ①：社区发布 / 打回的帮认求助（优先排在帮认池靠前）
	for _, r := range commReqs {
		sess, ok := lookups.sessMap[r.SessionID]
		if !ok {
			continue
		}
		if len(sess.StreamDate) >= 7 {
			monthSet[sess.StreamDate[:7]] = true
		}
		dur := r.EndTime - r.StartTime
		thumbURL := ""
		if r.ThumbFile != "" && safeThumbFilenameRe.MatchString(r.ThumbFile) {
			if info, err := os.Stat(filepath.Join(thumbDir, r.ThumbFile)); err == nil && !info.IsDir() {
				thumbURL = "/api/v1/unconfirmed-thumbs/" + r.ThumbFile
			}
		}
		primaryBV, sources := projectCollabVideoSources(sess, r.BVID, r.StartTime+dur*0.20, r.EndTime)
		heat := 12
		if thumbURL != "" {
			heat += 8
		}
		if r.SourceKind == "returned" {
			heat += 4
		}
		items = append(items, CollabTaskItem{
			TaskKey:      fmt.Sprintf("id:%d:%s", r.SessionID, r.DraftID),
			TaskType:     "identify",
			SourceKind:   r.SourceKind,
			SessionID:    r.SessionID,
			StreamDate:   sess.StreamDate,
			SessionTitle: sess.Title,
			StartTime:    r.StartTime,
			EndTime:      r.EndTime,
			DurationSec:  dur,
			PrimaryBVID:  primaryBV,
			Sources:      sources,
			ThumbURL:     thumbURL,
			DraftID:      r.DraftID,
			RequestID:    r.ID,
			ClueNote:     r.ClueNote,
			Nickname:     r.Nickname,
			HeatScore:    heat,
			CreatedAt:    r.CreatedAt,
		})
		counts.Identify++
	}

	// 组装 ②：AI 视觉待认草稿
	for _, r := range aiRawList {
		sess, ok := lookups.sessMap[r.sid]
		if !ok {
			continue
		}
		if len(sess.StreamDate) >= 7 {
			monthSet[sess.StreamDate[:7]] = true
		}
		dur := r.draft.EndTime - r.draft.StartTime
		safeID := sanitizeDraftIDForFile(r.draft.ID)
		thumbName := strconv.FormatUint(uint64(r.sid), 10) + "_" + safeID + ".jpg"
		thumbURL := ""
		if safeThumbFilenameRe.MatchString(thumbName) {
			if info, err := os.Stat(filepath.Join(thumbDir, thumbName)); err == nil && !info.IsDir() {
				thumbURL = "/api/v1/unconfirmed-thumbs/" + thumbName
			}
		}
		primaryBV, sources := projectCollabVideoSources(sess, r.bvid, r.draft.StartTime+dur*0.20, r.draft.EndTime)
		heat := 5
		if thumbURL != "" {
			heat += 8
		}
		items = append(items, CollabTaskItem{
			TaskKey:      fmt.Sprintf("id:%d:%s", r.sid, r.draft.ID),
			TaskType:     "identify",
			SourceKind:   "ai",
			SessionID:    r.sid,
			StreamDate:   sess.StreamDate,
			SessionTitle: sess.Title,
			StartTime:    r.draft.StartTime,
			EndTime:      r.draft.EndTime,
			DurationSec:  dur,
			PrimaryBVID:  primaryBV,
			Sources:      sources,
			ThumbURL:     thumbURL,
			DraftID:      r.draft.ID,
			DraftJobID:   r.jobID,
			ClueNote:     r.draft.SuggestedName,
			HeatScore:    heat,
			CreatedAt:    sess.CreatedAt,
		})
		counts.Identify++
	}

	// 组装 ③：按切片去重聚合的观众纠错反馈任务
	for _, gk := range fbGroupOrder {
		g := fbGroups[gk]
		sess, ok := lookups.sessMap[g.sessID]
		if !ok || len(g.rows) == 0 {
			continue
		}
		if len(sess.StreamDate) >= 7 {
			monthSet[sess.StreamDate[:7]] = true
		}

		var startT, endT float64
		var gameID uint
		var gameName, gameImg string
		var locked bool

		if g.segUUID != "" {
			if strings.HasPrefix(g.segUUID, "ai-draft-") {
				if d, ok := lookups.aiDraftLookup[fmt.Sprintf("%d:%s", g.sessID, strings.TrimPrefix(g.segUUID, "ai-draft-"))]; ok {
					startT, endT = d.StartTime, d.EndTime
					if d.MatchedGameID != nil && *d.MatchedGameID > 0 {
						gameID = *d.MatchedGameID
					} else {
						gameName = strings.TrimSpace(d.SuggestedName)
						if gameName == "" {
							gameName = strings.TrimSpace(d.GameName)
						}
					}
				}
			} else if sg, ok := segByUUID[g.segUUID]; ok {
				startT, endT = sg.StartTime, sg.EndTime
				gameID = sg.GameID
				locked = sg.Locked
			}
		}
		if gameID == 0 {
			for _, r := range g.rows {
				if r.GameID > 0 {
					gameID = r.GameID
					break
				}
			}
		}
		if gm, ok := lookups.gameMap[gameID]; ok {
			gameName = gm.Name
			gameImg = gm.HeaderImage
		}

		primaryFb := g.rows[0]
		totalAgree := 0
		catSeen := make(map[string]bool)
		cats := make([]string, 0, 4)
		msgs := make([]string, 0, 3)
		fbIDs := make([]uint, 0, len(g.rows))
		var proposedUUID, proposedGameName string
		canConfirm := false
		latestAt := primaryFb.CreatedAt

		for _, r := range g.rows {
			totalAgree += r.AgreeCount
			fbIDs = append(fbIDs, r.ID)
			if !catSeen[r.Category] {
				catSeen[r.Category] = true
				cats = append(cats, r.Category)
			}
			if len(msgs) < 3 && strings.TrimSpace(r.Message) != "" {
				msgs = append(msgs, strings.TrimSpace(r.Message))
			}
			if proposedUUID == "" && r.ProposedSegmentUUID != "" {
				proposedUUID = r.ProposedSegmentUUID
				proposedGameName = r.ProposedGameName
			}
			if viewerPubUserID != "" && r.SubmitterID == viewerPubUserID && r.ProposedSegmentUUID != "" && r.ProposedBy != viewerPubUserID {
				canConfirm = true
			}
			if r.CreatedAt.After(latestAt) {
				latestAt = r.CreatedAt
			}
		}

		previewTS := startT
		if primaryFb.Category == "wrong_end" && endT > 15 {
			previewTS = endT - 15
		}
		primaryBV, sources := projectCollabVideoSources(sess, primaryFb.BVID, previewTS, endT)
		heat := 15 + len(g.rows)*4 + totalAgree*3
		switch g.taskType {
		case "wrong_game":
			counts.WrongGame++
		case "time_fix":
			counts.TimeFix++
		default:
			counts.SourceIssue++
		}

		items = append(items, CollabTaskItem{
			TaskKey:             "fb:" + g.key,
			TaskType:            g.taskType,
			SourceKind:          "feedback",
			SessionID:           g.sessID,
			StreamDate:          sess.StreamDate,
			SessionTitle:        sess.Title,
			StartTime:           startT,
			EndTime:             endT,
			DurationSec:         endT - startT,
			PrimaryBVID:         primaryBV,
			Sources:             sources,
			SegmentUUID:         g.segUUID,
			GameID:              gameID,
			GameName:            gameName,
			GameHeaderImage:     gameImg,
			Locked:              locked,
			Nickname:            primaryFb.Nickname,
			HeatScore:           heat,
			FeedbackCount:       len(g.rows),
			TotalAgreeCount:     totalAgree,
			PrimaryFeedbackID:   primaryFb.ID,
			FeedbackIDs:         fbIDs,
			Categories:          cats,
			Messages:            msgs,
			ProposedSegmentUUID: proposedUUID,
			ProposedGameName:    proposedGameName,
			CanConfirmResolved:  canConfirm,
			CreatedAt:           latestAt,
		})
	}

	counts.All = len(items)

	sort.Slice(items, func(i, j int) bool {
		if items[i].HeatScore != items[j].HeatScore {
			return items[i].HeatScore > items[j].HeatScore
		}
		if items[i].StreamDate != items[j].StreamDate {
			return items[i].StreamDate > items[j].StreamDate
		}
		return items[i].DurationSec > items[j].DurationSec
	})

	months := make([]string, 0, len(monthSet))
	for m := range monthSet {
		months = append(months, m)
	}
	sort.Slice(months, func(i, j int) bool { return months[i] > months[j] })

	return items, counts, months, nil
}

// GET /api/v1/collab/tasks — 统一协作广场任务列表（支持 tab / month / q 筛选）
func (s *Server) handleListCollabTasks(c *gin.Context) {
	c.Header("Cache-Control", "no-cache")
	c.Header("CDN-Cache-Control", "no-store")

	viewerPubID := s.extractPublicUserID(c)
	items, counts, months, err := s.buildCollabTaskPool(viewerPubID)
	if queryFailed(c, err) {
		return
	}

	tab := strings.TrimSpace(c.Query("tab"))
	month := strings.TrimSpace(c.Query("month"))
	q := strings.ToLower(strings.TrimSpace(c.Query("q")))
	onlyThumb := c.Query("with_thumb") == "true"

	filtered := make([]CollabTaskItem, 0, len(items))
	for _, it := range items {
		if tab != "" && tab != "all" && it.TaskType != tab {
			continue
		}
		if month != "" && !strings.HasPrefix(it.StreamDate, month) {
			continue
		}
		if onlyThumb && it.ThumbURL == "" && it.GameHeaderImage == "" {
			continue
		}
		if q != "" {
			hay := strings.ToLower(it.StreamDate + " " + it.SessionTitle + " " + it.GameName + " " + it.ClueNote + " " + strings.Join(it.Messages, " "))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		filtered = append(filtered, it)
	}

	c.JSON(http.StatusOK, gin.H{
		"items":  filtered,
		"counts": counts,
		"months": months,
	})
}

// GET /api/v1/admin/unconfirmed-requests — 本机管理员查看社区发布的帮认求助列表
func (s *Server) handleAdminListUnconfirmedRequests(c *gin.Context) {
	status := strings.TrimSpace(c.DefaultQuery("status", "open"))
	tx := s.db.Model(&model.UnconfirmedRequest{})
	if status != "" && status != "all" {
		tx = tx.Where("status = ?", status)
	}
	var rows []model.UnconfirmedRequest
	tx.Order("id DESC").Limit(150).Find(&rows)

	sids := make([]uint, 0, len(rows))
	seen := make(map[uint]bool)
	for _, r := range rows {
		if !seen[r.SessionID] {
			seen[r.SessionID] = true
			sids = append(sids, r.SessionID)
		}
	}
	sessMap := make(map[uint]model.StreamSession)
	if len(sids) > 0 {
		var sessions []model.StreamSession
		s.db.Select("id, stream_date, title").Where("id IN ?", sids).Find(&sessions)
		for _, ss := range sessions {
			sessMap[ss.ID] = ss
		}
	}

	type adminReqDTO struct {
		model.UnconfirmedRequest
		StreamDate   string `json:"stream_date,omitempty"`
		SessionTitle string `json:"session_title,omitempty"`
		ThumbURL     string `json:"thumb_url,omitempty"`
	}
	out := make([]adminReqDTO, 0, len(rows))
	for _, r := range rows {
		dto := adminReqDTO{UnconfirmedRequest: r}
		if ss, ok := sessMap[r.SessionID]; ok {
			dto.StreamDate = ss.StreamDate
			dto.SessionTitle = ss.Title
		}
		if r.ThumbFile != "" {
			dto.ThumbURL = "/api/v1/unconfirmed-thumbs/" + r.ThumbFile
		}
		out = append(out, dto)
	}

	var openCount int64
	s.db.Model(&model.UnconfirmedRequest{}).Where("status = ? AND shadow_hidden = ?", "open", false).Count(&openCount)
	c.JSON(http.StatusOK, gin.H{
		"items":      out,
		"open_count": openCount,
	})
}

// POST /api/v1/admin/unconfirmed-requests/:id/dismiss — 管理员驳回/隐藏社区帮认求助
func (s *Server) handleAdminDismissUnconfirmedRequest(c *gin.Context) {
	id64, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id64 == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request id"})
		return
	}
	ur, err := s.collabSvc.DismissRequest(uint(id64))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "求助记录不存在"})
		return
	}
	if errors.Is(err, service.ErrRequestClosed) {
		c.JSON(http.StatusConflict, gin.H{"error": "该求助已被认领或关闭，请刷新列表"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.writeAuditLog(c, "dismiss_unconfirmed_request", "unconfirmed_request", ur.DraftID, ur.ClueNote)
	c.JSON(http.StatusOK, gin.H{"ok": true, "id": ur.ID, "status": "dismissed"})
}
