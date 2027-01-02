package api

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/bilibili"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// handleGetSegments 支持四种查询维度：
// 1. ?session_id=1         -> 返回场次统一时间轴 (T_stream) 上的全部跨P片段（供网页总时间轴使用）
// 2. ?bvid=BVxxx&page=1    -> 自动找到该视频所属场次，返回场次切片 + 投影到当前分P的本地秒数 + 当前用户的投票状态（供油猴播放页伴侣使用；未收录 BV 返回空数组而非 404）
// 3. ?bvid=BVxxx           -> 返回该视频所属场次的全部切片
// 4. ?cid=12345            -> 投影为该单P内的本地秒数
func (s *Server) handleGetSegments(c *gin.Context) {
	db := s.db.WithContext(c.Request.Context())
	setPrivateNoStore(c)
	sessionIDStr := c.Query("session_id")
	cidStr := c.Query("cid")
	bvid := strings.TrimSpace(c.Query("bvid"))
	pageStr := strings.TrimSpace(c.Query("page"))
	adoptedOnly := c.DefaultQuery("all", "false") != "true"
	pubUserID := s.extractPublicUserID(c)

	if sessionIDStr != "" {
		sid, err := strconv.ParseUint(sessionIDStr, 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid session_id"})
			return
		}
		segs, err := s.consensus.GetSegmentsForSession(uint(sid), adoptedOnly)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"segments":       segs,
			"feedbacks":      s.loadPublicFeedbacksForSession(uint(sid)),
			"my_votes":       s.loadMyVotesMap(pubUserID, segs),
			"my_pub_user_id": pubUserID,
		})
		return
	}

	if cidStr != "" {
		cid, err := strconv.ParseInt(cidStr, 10, 64)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid cid"})
			return
		}
		segs, err := s.consensus.GetSegmentsForCID(cid, adoptedOnly)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"segments":       segs,
			"my_votes":       s.loadMyVotesMap(pubUserID, segs),
			"my_pub_user_id": pubUserID,
		})
		return
	}

	if bvid != "" {
		var video model.Video
		if err := db.Preload("Parts", func(db *gorm.DB) *gorm.DB {
			return db.Order("page ASC")
		}).Where("bvid = ?", bvid).First(&video).Error; err != nil {
			// 油猴脚本在尚未有人打标的新回放页面打开时，返回空列表（200 OK）而不是 404
			c.JSON(http.StatusOK, gin.H{
				"registered":       false,
				"session_id":       0,
				"offset_sec":       0,
				"total_pages":      0,
				"total_duration":   0,
				"parts":            []any{},
				"segments":         []model.Segment{},
				"session_segments": []any{},
				"page_segments":    []any{},
				"my_votes":         map[string]int{},
			})
			return
		}

		allSegments, err := s.consensus.GetSegmentsForSession(video.SessionID, false)
		if queryFailed(c, err) {
			return
		}

		// 展示可以只取胜出的切片，草稿覆盖判定始终使用全部有效人工切片。
		manualIntervals := make([]service.ManualInterval, 0, len(allSegments))
		segs := allSegments[:0]
		for _, seg := range allSegments {
			if seg.Score > service.HideScoreThreshold {
				manualIntervals = append(manualIntervals, service.ManualInterval{Start: seg.StartTime, End: seg.EndTime})
			}
			if !adoptedOnly || seg.Adopted {
				segs = append(segs, seg)
			}
		}
		totalPages := len(video.Parts) // B 站真实页数，部分页面可能不在主时间轴上。
		service.EnrichVideoTimeline(&video)
		myVotes := s.loadMyVotesMap(pubUserID, segs)

		type canonicalSeg struct {
			Segment   model.Segment
			GameName  string
			GameColor string
			MyVote    int
			IsAIDraft bool
		}
		canonical := make([]canonicalSeg, 0, len(segs))
		for _, seg := range segs {
			gName := ""
			gColor := "#38bdf8"
			if seg.Game != nil {
				gName = seg.Game.Name
				if seg.Game.Color != "" {
					gColor = seg.Game.Color
				}
			}
			canonical = append(canonical, canonicalSeg{
				Segment:   seg,
				GameName:  gName,
				GameColor: gColor,
				MyVote:    myVotes[seg.UUID],
			})
		}

		// 仅投影最近成功任务中尚未被人工覆盖的待审草稿。
		var latestJob model.AIAnalysisJob
		err = db.Select("drafts_json").Where("session_id = ? AND status = ?", video.SessionID, service.AIJobStatusDone).
			Order("id DESC").Limit(1).Find(&latestJob).Error
		if queryFailed(c, err) {
			return
		}
		if latestJob.DraftsJSON != "" {
			var drafts []model.AIDraftSegment
			if queryFailed(c, json.Unmarshal([]byte(latestJob.DraftsJSON), &drafts)) {
				return
			}
			visible := drafts[:0]
			gameIDs := make([]uint, 0, len(drafts))
			for _, d := range drafts {
				if !service.VisiblePendingDraft(d, manualIntervals) {
					continue
				}
				visible = append(visible, d)
				if d.MatchedGameID != nil && *d.MatchedGameID > 0 {
					gameIDs = append(gameIDs, *d.MatchedGameID)
				}
			}
			gameMap := make(map[uint]model.Game)
			if len(gameIDs) > 0 {
				var games []model.Game
				if queryFailed(c, db.Where("id IN ?", gameIDs).Find(&games).Error) {
					return
				}
				for _, g := range games {
					gameMap[g.ID] = g
				}
			}
			for _, d := range visible {
				gName := d.SuggestedName
				if gName == "" {
					gName = d.GameName
				}
				gColor := "#8b5cf6"
				var gPtr *model.Game
				var gid uint
				if d.MatchedGameID != nil && *d.MatchedGameID > 0 {
					gid = *d.MatchedGameID
					if g, ok := gameMap[gid]; ok {
						gCopy := g
						gPtr = &gCopy
						gName = g.Name
						if g.Color != "" {
							gColor = g.Color
						}
					}
				}
				if gName == "" {
					gName = "未知游戏（待确认）"
				}
				canonical = append(canonical, canonicalSeg{
					Segment: model.Segment{
						UUID:      "ai-" + d.ID,
						SessionID: video.SessionID,
						BVID:      video.BVID,
						StartTime: d.StartTime,
						EndTime:   d.EndTime,
						GameID:    gid,
						Game:      gPtr,
						SubTag:    d.SubTag,
						Note:      "视觉自动分段",
					},
					GameName:  gName,
					GameColor: gColor,
					IsAIDraft: true,
				})
			}
		}

		sort.Slice(canonical, func(i, j int) bool {
			if canonical[i].Segment.StartTime == canonical[j].Segment.StartTime {
				return canonical[i].Segment.EndTime < canonical[j].Segment.EndTime
			}
			return canonical[i].Segment.StartTime < canonical[j].Segment.StartTime
		})

		type sessionSegProjection struct {
			model.Segment
			GameName     string  `json:"game_name"`
			GameColor    string  `json:"game_color"`
			MyVote       int     `json:"my_vote"`
			IsAIDraft    bool    `json:"is_ai_draft,omitempty"`
			DurationSec  float64 `json:"duration_sec"`
			InVideo      bool    `json:"in_video"`
			StartPage    int     `json:"start_page"`
			StartCID     int64   `json:"start_cid,omitempty"`
			StartLocal   float64 `json:"start_local"`
			EndPage      int     `json:"end_page"`
			EndLocal     float64 `json:"end_local"`
			ClippedStart bool    `json:"clipped_start,omitempty"`
		}

		sessionProjected := make([]sessionSegProjection, 0, len(canonical))
		for _, item := range canonical {
			seg := item.Segment
			durSec := math.Max(0, math.Round(seg.EndTime-seg.StartTime))
			inVideo, startPage, startCID, startLocal, endPage, endLocal, clippedStart :=
				projectSegmentToVideoParts(video.Parts, video.OffsetSec, seg.StartTime, seg.EndTime)
			sessionProjected = append(sessionProjected, sessionSegProjection{
				Segment:      seg,
				GameName:     item.GameName,
				GameColor:    item.GameColor,
				MyVote:       item.MyVote,
				IsAIDraft:    item.IsAIDraft,
				DurationSec:  durSec,
				InVideo:      inVideo,
				StartPage:    startPage,
				StartCID:     startCID,
				StartLocal:   startLocal,
				EndPage:      endPage,
				EndLocal:     endLocal,
				ClippedStart: clippedStart,
			})
		}

		totalDuration := float64(video.Duration)
		for _, item := range canonical {
			if item.Segment.EndTime > totalDuration {
				totalDuration = item.Segment.EndTime
			}
		}

		type lightPart struct {
			Page        int   `json:"page"`
			CID         int64 `json:"cid,omitempty"`
			StartOffset int   `json:"start_offset"`
			Duration    int   `json:"duration"`
		}
		lightParts := make([]lightPart, 0, len(video.Parts))
		for _, p := range video.Parts {
			lightParts = append(lightParts, lightPart{
				Page:        p.Page,
				CID:         p.CID,
				StartOffset: p.StartOffset,
				Duration:    p.Duration,
			})
		}

		resp := gin.H{
			"registered":       true,
			"session_id":       video.SessionID,
			"offset_sec":       video.OffsetSec,
			"total_pages":      totalPages,
			"total_duration":   math.Round(totalDuration),
			"parts":            lightParts,
			"segments":         segs,
			"feedbacks":        s.loadPublicFeedbacksForSession(video.SessionID),
			"session_segments": sessionProjected,
			"my_votes":         myVotes,
		}

		// 若传入了 ?page=N，顺便把场次统一时间轴切片投影为当前分P的本地秒数（直接给 B站播放页进度条渲染！）
		if pageStr != "" {
			pageNum, _ := strconv.Atoi(pageStr)
			if pageNum <= 0 {
				pageNum = 1
			}
			var partStart float64
			var partDur float64
			var partCID int64
			foundPart := false
			for _, p := range video.Parts {
				if p.Page == pageNum {
					partStart = float64(p.StartOffset)
					partDur = float64(p.Duration)
					partCID = p.CID
					foundPart = true
					break
				}
			}
			type pageSegProjection struct {
				sessionSegProjection
				LocalStart float64 `json:"local_start"`
				LocalEnd   float64 `json:"local_end"`
			}
			projected := make([]pageSegProjection, 0)
			if foundPart && partDur > 0 {
				partEnd := partStart + partDur
				for _, sp := range sessionProjected {
					vStart := sp.StartTime - video.OffsetSec
					vEnd := sp.EndTime - video.OffsetSec
					iStart := math.Max(vStart, partStart)
					iEnd := math.Min(vEnd, partEnd)
					if iEnd-iStart >= 1 {
						projected = append(projected, pageSegProjection{
							sessionSegProjection: sp,
							LocalStart:           math.Round(iStart - partStart),
							LocalEnd:             math.Round(iEnd - partStart),
						})
					}
				}
			}
			resp["page"] = pageNum
			resp["part_cid"] = partCID
			resp["part_start_offset"] = partStart
			resp["part_duration"] = partDur
			resp["page_segments"] = projected
		}

		c.JSON(http.StatusOK, resp)
		return
	}

	c.JSON(http.StatusBadRequest, gin.H{"error": "需要传入 session_id, cid 或 bvid 参数"})
}

// projectSegmentToVideoParts 把统一场次时间轴上的 [segStart, segEnd] 精确映射到本视频的分P起止位置（用于油猴跨P跳转游戏真正开头）
func projectSegmentToVideoParts(parts []model.VideoPart, offsetSec, segStart, segEnd float64) (
	inVideo bool,
	startPage int,
	startCID int64,
	startLocal float64,
	endPage int,
	endLocal float64,
	clippedStart bool,
) {
	if len(parts) == 0 || segEnd <= segStart {
		return false, 0, 0, 0, 0, 0, false
	}
	vStart := segStart - offsetSec
	vEnd := segEnd - offsetSec

	for _, p := range parts {
		if p.Duration <= 0 {
			continue
		}
		pStart := float64(p.StartOffset)
		pEnd := pStart + float64(p.Duration)
		iStart := math.Max(vStart, pStart)
		iEnd := math.Min(vEnd, pEnd)
		if iEnd-iStart < 1 {
			continue
		}
		if !inVideo {
			inVideo = true
			startPage = p.Page
			startCID = p.CID
			startLocal = math.Max(0, math.Round(iStart-pStart))
			if vStart < pStart-1 {
				clippedStart = true
			}
		}
		endPage = p.Page
		endLocal = math.Min(float64(p.Duration), math.Round(iEnd-pStart))
	}
	return inVideo, startPage, startCID, startLocal, endPage, endLocal, clippedStart
}

func (s *Server) loadMyVotesMap(pubUserID string, segs []model.Segment) map[string]int {
	res := make(map[string]int)
	if pubUserID == "" || len(segs) == 0 {
		return res
	}
	uuids := make([]string, 0, len(segs))
	for _, seg := range segs {
		uuids = append(uuids, seg.UUID)
	}
	var votes []model.SegmentVote
	s.db.Where("user_id = ? AND segment_uuid IN ?", pubUserID, uuids).Find(&votes)
	for _, v := range votes {
		res[v.SegmentUUID] = v.Direction
	}
	return res
}

// lazyVideoPartMeta 客户端在提交全新未登记 BV 的打标时随请求附带的极简分P元信息（服务端 0 请求 B站）
type lazyVideoPartMeta struct {
	CID       int64  `json:"cid"`
	Page      int    `json:"page"`
	PartTitle string `json:"part_title"`
	Duration  int    `json:"duration"`
}

// flexibleUnixTime 兼容客户端传入 Unix 秒数 (int64) 或 RFC3339/ISO-8601 时间字符串，避免油猴/前端因格式差异触发 400
type flexibleUnixTime int64

func (f *flexibleUnixTime) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" || s == `""` {
		*f = 0
		return nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		*f = flexibleUnixTime(n)
		return nil
	}
	if fv, err := strconv.ParseFloat(s, 64); err == nil {
		*f = flexibleUnixTime(int64(fv))
		return nil
	}
	var str string
	if err := json.Unmarshal(b, &str); err == nil {
		str = strings.TrimSpace(str)
		if str == "" {
			*f = 0
			return nil
		}
		if n, err := strconv.ParseInt(str, 10, 64); err == nil {
			*f = flexibleUnixTime(n)
			return nil
		}
		if t, err := time.Parse(time.RFC3339, str); err == nil {
			*f = flexibleUnixTime(t.Unix())
			return nil
		}
	}
	*f = 0
	return nil
}

type lazyVideoMeta struct {
	BVID       string              `json:"bvid"`
	AID        int64               `json:"aid"`
	Title      string              `json:"title"`
	Cover      string              `json:"cover"`
	Duration   int                 `json:"duration"`
	PubDate    flexibleUnixTime    `json:"pub_date"`    // Unix seconds 或 ISO-8601
	StreamDate string              `json:"stream_date"` // YYYY-MM-DD
	OwnerMID   int64               `json:"owner_mid"`
	OwnerName  string              `json:"owner_name"`
	SourceType string              `json:"source_type"` // official | third_party
	Parts      []lazyVideoPartMeta `json:"parts"`
}

type createSegmentReq struct {
	SessionID          uint           `json:"session_id"`
	BVID               string         `json:"bvid"`
	CID                int64          `json:"cid"`
	StartTime          float64        `json:"start_time"` // 场次基准时间轴秒数 T_stream
	EndTime            float64        `json:"end_time" binding:"required"`
	GameID             uint           `json:"game_id" binding:"required"`
	SubTag             string         `json:"sub_tag"` // 结构化模式/活动快捷标签
	Note               string         `json:"note"`
	Nickname           string         `json:"nickname"`
	ReplaceUUID        string         `json:"replace_uuid,omitempty"`         // 若指定且属于本人未锁定片段，原地放行更新游戏/起止时间
	ResolvesFeedbackID uint           `json:"resolves_feedback_id,omitempty"` // 从协作广场/纠错卡片跳转至工作台修正时附带，用于自动联动结单或挂起待核验
	VideoMeta          *lazyVideoMeta `json:"video_meta,omitempty"`           // 客户端直拉全新视频时附带的轻量元数据（Lazy Upsert）
}

func segmentIntervalOverlapRatio(s1, e1, s2, e2 float64) float64 {
	start := math.Max(s1, s2)
	end := math.Min(e1, e2)
	if end <= start {
		return 0
	}
	inter := end - start
	minLen := math.Min(e1-s1, e2-s2)
	if minLen <= 0 {
		return 1
	}
	return inter / minLen
}

var errUntrustedVideoSource = errors.New("untrusted video source")

// resolveAuthoritativeSession 严格执行客户端信任边界：
// 1) 绝不信任客户端传来的 video_meta 或伪造的 session_id 来创建/改写场次与视频；
// 2) 若客户端提供了 bvid，强制以本地权威 Video 表中该 bvid 的 SessionID 为准；
// 3) 若该 bvid 尚未入库且服务端允许主动请求 B 站，仅由服务端自行向 B 站核验并确认作者属于白名单（主播或授权录播号）后才入库；
// 4) 若未传 bvid 但传了 session_id（如网页工作台），仅校验该 session_id 在库中真实存在。
func (s *Server) resolveAuthoritativeSession(ctx context.Context, rawBVID string, fallbackSessionID uint) (uint, string, error) {
	bvid := strings.TrimSpace(rawBVID)
	if bvid != "" {
		if parsed, err := bilibili.ExtractBVID(bvid); err == nil {
			bvid = parsed
		}
		var video model.Video
		if err := s.db.Where("bvid = ?", bvid).First(&video).Error; err == nil && video.SessionID > 0 {
			return video.SessionID, video.BVID, nil
		}

		// 未在权威库中找到：绝不采用客户端 video_meta；仅当非 PureDataMode 且服务端具备 syncSvc/bili 时，服务端自行查证白名单作者
		if s.cfg != nil && !s.cfg.PureDataMode && s.syncSvc != nil && s.bili != nil {
			view, err := s.bili.GetVideoView(ctx, bvid)
			if err != nil || view == nil {
				return 0, bvid, gorm.ErrRecordNotFound
			}
			if !s.syncSvc.IsTrustedOwnerMID(view.Owner.MID) {
				return 0, bvid, errUntrustedVideoSource
			}
			imported, err := s.syncSvc.UpsertVideoFromView(ctx, view, service.UpsertVideoOpts{})
			if err != nil || imported == nil || imported.SessionID == 0 {
				return 0, bvid, gorm.ErrRecordNotFound
			}
			return imported.SessionID, imported.BVID, nil
		}
		return 0, bvid, gorm.ErrRecordNotFound
	}

	if fallbackSessionID > 0 {
		var sess model.StreamSession
		if err := s.db.Select("id").First(&sess, fallbackSessionID).Error; err == nil {
			return sess.ID, "", nil
		}
	}
	return 0, "", gorm.ErrRecordNotFound
}

func segmentWriteFailed(c *gin.Context, err error) bool {
	if errors.Is(err, service.ErrDraftChanged) || errors.Is(err, service.ErrRequestClosed) {
		c.JSON(http.StatusConflict, gin.H{"error": "待认领片段已更新，请刷新后重试"})
		return true
	}
	return writeFailed(c, err)
}

func (s *Server) handleCreateSegment(c *gin.Context) {
	pubUserID := s.extractPublicUserID(c)
	if pubUserID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "缺少客户端匿名身份密钥 X-Private-User-ID"})
		return
	}
	admin := s.isAdmin(c)
	ipHash := s.hashClientIP(c)

	var req createSegmentReq
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数不完整: " + err.Error()})
		return
	}

	// 读取或初始化贡献者，检查信任等级与防捣乱限流
	contrib, err := s.getOrInitContributor(s.db, pubUserID, req.Nickname, ipHash)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !s.checkPublicWriteGate(c, contrib.TrustLevel, admin) {
		return
	}

	// 第 5 层：输入合法性硬校验
	minDur := 3.0
	if !admin && contrib.TrustLevel == model.TrustNewbie {
		minDur = 10.0
	}
	if req.EndTime <= req.StartTime+minDur {
		c.JSON(http.StatusBadRequest, gin.H{"error": "结束时间必须大于开始时间至少 " + strconv.Itoa(int(minDur)) + " 秒"})
		return
	}
	if req.StartTime < -3600 || req.EndTime > 86400 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "时间戳超出合理直播时长范围"})
		return
	}
	subTag := strings.TrimSpace(req.SubTag)
	if len([]rune(subTag)) > 40 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "模式/子标签不能超过 40 个字"})
		return
	}
	note := strings.TrimSpace(req.Note)
	if len([]rune(note)) > 200 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "备注说明不能超过 200 个字"})
		return
	}

	// 第 1 层：Lv.0 新手沙盒每小时配额限流
	if !admin && !contrib.Shadowbanned && contrib.TrustLevel == model.TrustNewbie {
		if qErr := s.checkNewbieQuota(pubUserID, true); qErr != nil {
			c.JSON(http.StatusTooManyRequests, gin.H{"error": qErr.Error()})
			return
		}
	}

	var game model.Game
	if err := s.db.Preload("Parent").First(&game, req.GameID).Error; err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "所选游戏不存在"})
		return
	}

	voteWeight := service.VoteWeight(contrib.TrustLevel, admin)
	shadowHidden := contrib.Shadowbanned && !admin

	// 严格在事务外先解析权威 SessionID 与 BVID（避免外部校验占用 SQLite 写锁，且完全忽略客户端伪造的 video_meta / session_id）
	resolvedSessionID, resolvedBVID, resolveErr := s.resolveAuthoritativeSession(c.Request.Context(), req.BVID, req.SessionID)
	if resolveErr != nil {
		if errors.Is(resolveErr, errUntrustedVideoSource) {
			c.JSON(http.StatusForbidden, gin.H{"error": "该 BV 不属于当前收录的主播官方或授权第三方录播号，拒绝入库"})
			return
		}
		c.JSON(http.StatusNotFound, gin.H{"error": "未找到该 BV 对应的权威直播场次，请等待后台同步完成或联系管理员补绑"})
		return
	}

	var seg model.Segment
	var sessionID uint = resolvedSessionID
	updatedInPlace := false

	err = s.db.Transaction(func(tx *gorm.DB) error {
		if sessionID == 0 {
			return gorm.ErrRecordNotFound
		}
		syncCoverage := func() error {
			if shadowHidden {
				return nil
			}
			return service.NewCollaborationService(tx).SyncManualCoveredDrafts(sessionID)
		}

		// 同一提交者修改游戏 ID 或微调起止时间时直接放行原地更新（不产生重复冲突副本，也不依赖前端删除指令）：
		// 1) 若显式传入 replace_uuid 且属于当前提交者本人且未锁定，直接原地更新；
		// 2) 否则检测同场次下属于当前提交者本人的未锁定高度重叠片段（重叠比例 >= 55%），自动原地修正。
		var ownTarget *model.Segment
		replaceUUID := strings.TrimSpace(req.ReplaceUUID)
		if replaceUUID != "" {
			var cand model.Segment
			if err := tx.Where("uuid = ? AND session_id = ? AND submitter_id = ? AND locked = ? AND shadow_hidden = ?",
				replaceUUID, sessionID, pubUserID, false, false).First(&cand).Error; err == nil {
				ownTarget = &cand
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}
		if ownTarget == nil && !shadowHidden {
			var ownSegs []model.Segment
			if err := tx.Where("session_id = ? AND submitter_id = ? AND locked = ? AND shadow_hidden = ?",
				sessionID, pubUserID, false, false).Order("updated_at DESC, created_at DESC").Find(&ownSegs).Error; err != nil {
				return err
			}
			bestRatio := 0.55
			for i := range ownSegs {
				r := segmentIntervalOverlapRatio(req.StartTime, req.EndTime, ownSegs[i].StartTime, ownSegs[i].EndTime)
				if r >= bestRatio {
					bestRatio = r
					ownTarget = &ownSegs[i]
				}
			}
		}

		if ownTarget != nil {
			ownTarget.StartTime = req.StartTime
			ownTarget.EndTime = req.EndTime
			ownTarget.GameID = req.GameID
			ownTarget.SubTag = subTag
			ownTarget.Note = note
			ownTarget.UpdatedAt = time.Now()
			if err := tx.Save(ownTarget).Error; err != nil {
				return err
			}
			seg = *ownTarget
			updatedInPlace = true
			return syncCoverage()
		}

		seg = model.Segment{
			UUID:         uuid.NewString(),
			SessionID:    sessionID,
			BVID:         resolvedBVID,
			CID:          req.CID,
			StartTime:    req.StartTime,
			EndTime:      req.EndTime,
			GameID:       req.GameID,
			SubTag:       subTag,
			Note:         note,
			SubmitterID:  pubUserID,
			Upvotes:      1,
			Downvotes:    0,
			Score:        voteWeight,
			Locked:       admin,
			ShadowHidden: shadowHidden,
		}
		if err := tx.Create(&seg).Error; err != nil {
			return err
		}

		vote := model.SegmentVote{
			SegmentUUID:  seg.UUID,
			UserID:       pubUserID,
			Direction:    1,
			Weight:       voteWeight,
			IPHash:       ipHash,
			ShadowHidden: shadowHidden,
		}
		if err := tx.Create(&vote).Error; err != nil {
			return err
		}

		contrib.TotalSegments++
		if !shadowHidden {
			contrib.Reputation++
		}
		if err := tx.Save(contrib).Error; err != nil {
			return err
		}
		return syncCoverage()
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "未找到关联的直播场次（请携带 video_meta 完成首次登记）"})
		return
	}
	if segmentWriteFailed(c, err) {
		return
	}

	feedbackStatus := ""
	if !shadowHidden {
		s.consensus.InvalidateSession(sessionID)
		if req.ResolvesFeedbackID > 0 {
			_, feedbackStatus = s.feedbackSvc.ApplyFixLink(req.ResolvesFeedbackID, seg, game.Name, pubUserID, contrib.Nickname, updatedInPlace, admin)
		}
		s.feedbackSvc.AutoResolveConsensusFeedbacks(sessionID)
	}
	seg.Game = &game
	// 对 Shadowban 用户同样返回 201 OK（不暴露封禁状态，避免换号重来）
	seg.ShadowHidden = false
	if updatedInPlace {
		c.JSON(http.StatusOK, gin.H{
			"uuid":             seg.UUID,
			"session_id":       seg.SessionID,
			"bvid":             seg.BVID,
			"cid":              seg.CID,
			"start_time":       seg.StartTime,
			"end_time":         seg.EndTime,
			"game_id":          seg.GameID,
			"game":             seg.Game,
			"sub_tag":          seg.SubTag,
			"note":             seg.Note,
			"submitter_id":     seg.SubmitterID,
			"upvotes":          seg.Upvotes,
			"downvotes":        seg.Downvotes,
			"score":            seg.Score,
			"locked":           seg.Locked,
			"updated_in_place": true,
			"feedback_status":  feedbackStatus,
		})
		return
	}
	c.JSON(http.StatusCreated, seg)
}

func (s *Server) handleVoteSegment(c *gin.Context) {
	pubUserID := s.extractPublicUserID(c)
	if pubUserID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "缺少客户端匿名身份密钥 X-Private-User-ID"})
		return
	}
	admin := s.isAdmin(c)
	ipHash := s.hashClientIP(c)

	segUUID := c.Param("uuid")
	var req struct {
		Direction int `json:"direction"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || (req.Direction != 1 && req.Direction != -1 && req.Direction != 0) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "direction 必须为 1, -1 或 0"})
		return
	}

	var seg model.Segment
	if err := s.db.Where("uuid = ?", segUUID).First(&seg).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "片段不存在"})
		return
	}

	contrib, err := s.getOrInitContributor(s.db, pubUserID, "", ipHash)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !s.checkPublicWriteGate(c, contrib.TrustLevel, admin) {
		return
	}

	// Lv.0 新手投票频率限制
	if !admin && !contrib.Shadowbanned && contrib.TrustLevel == model.TrustNewbie && req.Direction != 0 {
		if qErr := s.checkNewbieQuota(pubUserID, false); qErr != nil {
			c.JSON(http.StatusTooManyRequests, gin.H{"error": qErr.Error()})
			return
		}
	}

	shadowVote := contrib.Shadowbanned && !admin
	weight := service.VoteWeight(contrib.TrustLevel, admin)

	err = s.db.Transaction(func(tx *gorm.DB) error {
		var prevDir int
		var existing model.SegmentVote
		hasExisting := tx.Where("segment_uuid = ? AND user_id = ?", seg.UUID, pubUserID).First(&existing).Error == nil
		if hasExisting {
			prevDir = existing.Direction
		}

		if req.Direction == 0 {
			if hasExisting {
				tx.Delete(&existing)
			}
		} else {
			if !hasExisting {
				vote := model.SegmentVote{
					SegmentUUID:  seg.UUID,
					UserID:       pubUserID,
					Direction:    req.Direction,
					Weight:       weight,
					IPHash:       ipHash,
					ShadowHidden: shadowVote,
				}
				if err := tx.Create(&vote).Error; err != nil {
					return err
				}
				contrib.TotalVotes++
				_ = tx.Save(contrib).Error
			} else {
				existing.Direction = req.Direction
				existing.Weight = weight
				existing.IPHash = ipHash
				existing.ShadowHidden = shadowVote
				if err := tx.Save(&existing).Error; err != nil {
					return err
				}
			}
		}

		// 若非 Shadowban 且非自赞，联动更新原提交者的信誉分并触发自动晋升 Lv.1
		if !shadowVote && seg.SubmitterID != pubUserID && req.Direction != prevDir {
			delta := req.Direction - prevDir
			var submitter model.Contributor
			if tx.Where("user_id = ?", seg.SubmitterID).First(&submitter).Error == nil {
				submitter.Reputation += delta
				if submitter.TrustLevel == model.TrustNewbie && submitter.Reputation >= 3 {
					submitter.TrustLevel = model.TrustRegular
				}
				_ = tx.Save(&submitter).Error
			}
		}

		return recalcSegmentVotes(tx, &seg)
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	s.consensus.InvalidateSession(seg.SessionID)
	s.feedbackSvc.AutoResolveConsensusFeedbacks(seg.SessionID)
	c.JSON(http.StatusOK, seg)
}

func (s *Server) handleLockSegment(c *gin.Context) {
	if !s.isAdmin(c) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "需要管理员密钥 X-Admin-Token"})
		return
	}

	segUUID := c.Param("uuid")
	var req struct {
		Locked bool `json:"locked"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	var seg model.Segment
	if err := s.db.Where("uuid = ?", segUUID).First(&seg).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "片段不存在"})
		return
	}
	seg.Locked = req.Locked
	s.db.Save(&seg)
	s.consensus.InvalidateSession(seg.SessionID)
	s.writeAuditLog(c, "lock_segment", "segment", seg.UUID, "locked="+strconv.FormatBool(req.Locked))
	c.JSON(http.StatusOK, seg)
}

func (s *Server) handleDeleteSegment(c *gin.Context) {
	if !s.isAdmin(c) {
		c.JSON(http.StatusForbidden, gin.H{"error": "仅本机管理员后台可执行删除操作"})
		return
	}

	hard := c.Query("hard") == "true"
	var seg model.Segment
	q := s.db
	if hard {
		q = q.Unscoped()
	}
	if err := q.Where("uuid = ?", c.Param("uuid")).First(&seg).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "片段不存在"})
		return
	}

	if hard {
		s.db.Where("segment_uuid = ?", seg.UUID).Delete(&model.SegmentVote{})
		s.db.Unscoped().Delete(&seg)
		s.writeAuditLog(c, "hard_delete_segment", "segment", seg.UUID, seg.BVID)
	} else {
		// 默认进入软删除回收站（保留投票记录以便一键还原）
		s.db.Delete(&seg)
		s.writeAuditLog(c, "soft_delete_segment", "segment", seg.UUID, seg.BVID)
	}
	s.consensus.InvalidateSession(seg.SessionID)
	c.JSON(http.StatusOK, gin.H{"deleted": true, "hard": hard})
}

func (s *Server) handleListContributors(c *gin.Context) {
	var list []model.Contributor
	s.db.Where("shadowbanned = ?", false).Order("total_segments DESC, reputation DESC").Limit(50).Find(&list)
	c.JSON(http.StatusOK, gin.H{"items": list})
}
