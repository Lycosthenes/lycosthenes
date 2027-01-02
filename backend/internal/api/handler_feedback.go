package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// PublicFeedbackDTO 脱敏后的公开纠错反馈，用于游戏详情页所有观众共同查看避坑与互动
type PublicFeedbackDTO struct {
	ID          uint      `json:"id"`
	SessionID   uint      `json:"session_id"`
	BVID        string    `json:"bvid,omitempty"`
	SegmentUUID string    `json:"segment_uuid,omitempty"`
	Category    string    `json:"category"`
	Message     string    `json:"message"`
	Nickname    string    `json:"nickname"`
	AgreeCount  int       `json:"agree_count"`
	Status      string    `json:"status"` // open | resolved
	AdminNote   string    `json:"admin_note,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func defaultFeedbackMessageForCategory(cat string) string {
	switch cat {
	case "too_early":
		return "标记偏早，空降过去还没开始玩这款游戏"
	case "too_late":
		return "标记偏晚，开头漏了一段游玩过程"
	case "wrong_end":
		return "结束时间不准确"
	case "wrong_game":
		return "游戏名称认错了"
	case "source_issue":
		return "跳转时间/片源偏移有误"
	case "wrong_time":
		return "起止时间不准确"
	case "split_session":
		return "同场断播或场次需要合并"
	default:
		return ""
	}
}

func toPublicFeedbackDTO(r model.FeedbackReport) PublicFeedbackDTO {
	nick := strings.TrimSpace(r.Nickname)
	if nick == "" {
		nick = "热心观众"
	}
	return PublicFeedbackDTO{
		ID:          r.ID,
		SessionID:   r.SessionID,
		BVID:        r.BVID,
		SegmentUUID: r.SegmentUUID,
		Category:    r.Category,
		Message:     r.Message,
		Nickname:    nick,
		AgreeCount:  r.AgreeCount,
		Status:      r.Status,
		AdminNote:   strings.TrimSpace(r.AdminNote),
		CreatedAt:   r.CreatedAt,
		UpdatedAt:   r.UpdatedAt,
	}
}

// loadPublicFeedbacksBySegments 批量读取多条切片对应的公开反馈（自动排除 ignored 与已被 Shadowban 用户的记录）
func loadPublicFeedbacksBySegments(db *gorm.DB, segUUIDs []string) (map[string][]PublicFeedbackDTO, error) {
	res := make(map[string][]PublicFeedbackDTO)
	if len(segUUIDs) == 0 {
		return res, nil
	}
	uniq := make([]string, 0, len(segUUIDs))
	seen := make(map[string]bool, len(segUUIDs))
	for _, u := range segUUIDs {
		u = strings.TrimSpace(u)
		if u != "" && !seen[u] {
			seen[u] = true
			uniq = append(uniq, u)
		}
	}
	if len(uniq) == 0 {
		return res, nil
	}

	var rows []model.FeedbackReport
	if err := db.Where("segment_uuid IN ? AND status IN ?", uniq, []string{"open", "resolved"}).
		Order("CASE WHEN status = 'open' THEN 0 ELSE 1 END, agree_count DESC, id DESC").
		Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return res, nil
	}

	// 批量排查被 Shadowban 的提交者，被影封用户的反馈立即从公网隐身
	subIDs := make([]string, 0, len(rows))
	subSeen := make(map[string]bool)
	for _, r := range rows {
		if r.SubmitterID != "" && !subSeen[r.SubmitterID] {
			subSeen[r.SubmitterID] = true
			subIDs = append(subIDs, r.SubmitterID)
		}
	}
	bannedSet := make(map[string]bool)
	if len(subIDs) > 0 {
		var banned []string
		if err := db.Model(&model.Contributor{}).
			Where("user_id IN ? AND shadowbanned = ?", subIDs, true).
			Pluck("user_id", &banned).Error; err != nil {
			return nil, err
		}
		for _, uid := range banned {
			bannedSet[uid] = true
		}
	}

	const maxPerSegment = 20
	for _, r := range rows {
		if r.SubmitterID != "" && bannedSet[r.SubmitterID] {
			continue
		}
		list := res[r.SegmentUUID]
		if len(list) >= maxPerSegment {
			continue
		}
		res[r.SegmentUUID] = append(list, toPublicFeedbackDTO(r))
	}
	return res, nil
}

// loadPublicFeedbacksForSession 读取单场直播下的全部公开纠错反馈（含人工切片、AI 草稿与场次级反馈，排除 ignored 与 Shadowban）
func (s *Server) loadPublicFeedbacksForSession(sessionID uint) []PublicFeedbackDTO {
	if sessionID == 0 {
		return []PublicFeedbackDTO{}
	}
	var rows []model.FeedbackReport
	s.db.Where("session_id = ? AND status IN ?", sessionID, []string{"open", "resolved"}).
		Order("CASE WHEN status = 'open' THEN 0 ELSE 1 END, agree_count DESC, id DESC").
		Limit(100).
		Find(&rows)
	if len(rows) == 0 {
		return []PublicFeedbackDTO{}
	}

	subIDs := make([]string, 0, len(rows))
	subSeen := make(map[string]bool)
	for _, r := range rows {
		if r.SubmitterID != "" && !subSeen[r.SubmitterID] {
			subSeen[r.SubmitterID] = true
			subIDs = append(subIDs, r.SubmitterID)
		}
	}
	bannedSet := make(map[string]bool)
	if len(subIDs) > 0 {
		var banned []string
		s.db.Model(&model.Contributor{}).
			Where("user_id IN ? AND shadowbanned = ?", subIDs, true).
			Pluck("user_id", &banned)
		for _, uid := range banned {
			bannedSet[uid] = true
		}
	}

	out := make([]PublicFeedbackDTO, 0, len(rows))
	for _, r := range rows {
		if r.SubmitterID != "" && bannedSet[r.SubmitterID] {
			continue
		}
		out = append(out, toPublicFeedbackDTO(r))
	}
	return out
}

// POST /api/v1/feedback — 普通观众或贡献者提交公开纠错/异常反馈（仅追加写入，不含任何删除权限）
func (s *Server) handleCreateFeedback(c *gin.Context) {
	if !s.checkPublicWriteGate(c, 0, s.isAdmin(c)) {
		return
	}
	var req struct {
		SessionID   uint   `json:"session_id"`
		GameID      uint   `json:"game_id"`
		BVID        string `json:"bvid"`
		SegmentUUID string `json:"segment_uuid"`
		Category    string `json:"category"`
		Message     string `json:"message"`
		Nickname    string `json:"nickname"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数格式有误"})
		return
	}

	cat := strings.TrimSpace(req.Category)
	switch cat {
	case "too_early", "too_late", "wrong_end", "wrong_game", "source_issue", "wrong_time", "split_session", "other":
	default:
		cat = "other"
	}

	msg := strings.TrimSpace(req.Message)
	if msg == "" {
		msg = defaultFeedbackMessageForCategory(cat)
	}
	if len([]rune(msg)) < 2 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请填写至少 2 个字的反馈说明"})
		return
	}
	if len([]rune(msg)) > 600 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "反馈内容不能超过 600 字"})
		return
	}

	pubUserID := s.extractPublicUserID(c)
	ipHash := s.hashClientIP(c)

	// 防刷频控：非管理员同一 IP 15 秒内限 1 条、1 小时内限 15 条
	if !s.isAdmin(c) && ipHash != "" {
		now := time.Now()
		var recentCnt int64
		s.db.Model(&model.FeedbackReport{}).
			Where("ip_hash = ? AND created_at > ?", ipHash, now.Add(-15*time.Second)).
			Count(&recentCnt)
		if recentCnt > 0 {
			c.JSON(http.StatusTooManyRequests, gin.H{"error": "提交太频繁啦，请稍等 15 秒后再试"})
			return
		}
		var hourCnt int64
		s.db.Model(&model.FeedbackReport{}).
			Where("ip_hash = ? AND created_at > ?", ipHash, now.Add(-1*time.Hour)).
			Count(&hourCnt)
		if hourCnt >= 15 {
			c.JSON(http.StatusTooManyRequests, gin.H{"error": "每小时最多提交 15 条纠错反馈，请稍后再试"})
			return
		}
	}

	bvid := strings.TrimSpace(req.BVID)
	segUUID := strings.TrimSpace(req.SegmentUUID)
	sessID := req.SessionID
	gameID := req.GameID

	if sessID == 0 && bvid != "" {
		var v model.Video
		if err := s.db.Select("session_id").Where("bvid = ?", bvid).First(&v).Error; err == nil {
			sessID = v.SessionID
		}
	}
	if segUUID != "" && !strings.HasPrefix(segUUID, "ai-draft-") && (sessID == 0 || gameID == 0 || bvid == "") {
		var seg model.Segment
		if err := s.db.Select("session_id, bvid, game_id").Where("uuid = ?", segUUID).First(&seg).Error; err == nil {
			if sessID == 0 {
				sessID = seg.SessionID
			}
			if bvid == "" {
				bvid = seg.BVID
			}
			if gameID == 0 {
				gameID = seg.GameID
			}
		}
	}

	nick := strings.TrimSpace(req.Nickname)
	if len([]rune(nick)) > 24 {
		nick = string([]rune(nick)[:24])
	}

	report := model.FeedbackReport{
		SessionID:   sessID,
		GameID:      gameID,
		BVID:        bvid,
		SegmentUUID: segUUID,
		Category:    cat,
		Message:     msg,
		SubmitterID: pubUserID,
		Nickname:    nick,
		IPHash:      ipHash,
		AgreeCount:  0,
		Status:      "open",
	}
	if err := s.feedbackSvc.Create(&report); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "保存反馈失败: " + err.Error()})
		return
	}

	c.JSON(http.StatusCreated, gin.H{
		"ok":              true,
		"feedback":        report,
		"public_feedback": toPublicFeedbackDTO(report),
	})
}

// POST /api/v1/feedback/:id/agree — 观众对某条公开纠错反馈点击「同感 +1」（同用户/IP 去重，防重复刷票）
func (s *Server) handleAgreeFeedback(c *gin.Context) {
	if !s.checkPublicWriteGate(c, 0, s.isAdmin(c)) {
		return
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的反馈 ID"})
		return
	}

	voterKey := strings.TrimSpace(s.extractPublicUserID(c))
	if voterKey != "" {
		voterKey = "u:" + voterKey
	} else {
		voterKey = "ip:" + s.hashClientIP(c)
	}

	count, alreadyAgreed, err := s.feedbackSvc.Agree(uint(id), voterKey)
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "反馈记录不存在"})
		return
	case errors.Is(err, service.ErrFeedbackIgnored):
		c.JSON(http.StatusNotFound, gin.H{"error": "该反馈不可操作"})
		return
	case err != nil:
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"ok":             true,
		"id":             id,
		"agree_count":    count,
		"already_agreed": alreadyAgreed,
	})
}

// MyFeedbackDTO 返回给提交者本人的反馈进度回执，支持 A 游戏改 B 游戏后的新落点追踪
type MyFeedbackDTO struct {
	ID               uint      `json:"id"`
	SessionID        uint      `json:"session_id"`
	SessionDate      string    `json:"session_date,omitempty"`
	SessionTitle     string    `json:"session_title,omitempty"`
	BVID             string    `json:"bvid,omitempty"`
	SegmentUUID      string    `json:"segment_uuid,omitempty"`
	Category         string    `json:"category"`
	Message          string    `json:"message"`
	Status           string    `json:"status"` // open | resolved | ignored
	AdminNote        string    `json:"admin_note,omitempty"`
	AgreeCount       int       `json:"agree_count"`
	OriginalGameID   uint      `json:"original_game_id,omitempty"`
	OriginalGameName string    `json:"original_game_name,omitempty"`
	CurrentGameID    uint      `json:"current_game_id,omitempty"`
	CurrentGameName  string    `json:"current_game_name,omitempty"`
	TargetGameID     uint      `json:"target_game_id,omitempty"`
	TargetGameName   string    `json:"target_game_name,omitempty"`
	GameChanged      bool      `json:"game_changed"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

func bestOverlappingSegment(start, end float64, segs []model.Segment) *model.Segment {
	dur := end - start
	if dur <= 0 || len(segs) == 0 {
		return nil
	}
	var best *model.Segment
	bestOv := 0.0
	for i := range segs {
		seg := &segs[i]
		if seg.EndTime <= seg.StartTime {
			continue
		}
		ovStart := math.Max(start, seg.StartTime)
		ovEnd := math.Min(end, seg.EndTime)
		if ovEnd > ovStart {
			ov := ovEnd - ovStart
			if ov > bestOv {
				bestOv = ov
				best = seg
			}
		}
	}
	if best != nil && bestOv/dur >= 0.35 {
		return best
	}
	return nil
}

// feedbackDrafts 反馈需要保留已采纳的引用，但不应重新显示更早版本的草稿。
func (s *Server) feedbackDrafts(sessionIDs []uint) (map[string]model.AIDraftSegment, error) {
	var jobs []model.AIAnalysisJob
	if err := s.db.Scopes(service.LatestSuccessfulAIJobs).Select("session_id", "drafts_json").
		Where("session_id IN ?", sessionIDs).Find(&jobs).Error; err != nil {
		return nil, err
	}
	out := make(map[string]model.AIDraftSegment)
	for _, job := range jobs {
		if job.DraftsJSON == "" {
			continue
		}
		var drafts []model.AIDraftSegment
		if err := json.Unmarshal([]byte(job.DraftsJSON), &drafts); err != nil {
			return nil, err
		}
		for _, d := range drafts {
			out[fmt.Sprintf("%d:%s", job.SessionID, d.ID)] = d
		}
	}
	return out, nil
}

// GET /api/v1/feedback/mine — 获取当前浏览器身份（X-Private-User-ID）提交过的反馈及处理进度回执
func (s *Server) handleListMyFeedback(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	pubUserID := s.extractPublicUserID(c)
	if pubUserID == "" {
		c.JSON(http.StatusOK, gin.H{"items": []MyFeedbackDTO{}})
		return
	}

	var rows []model.FeedbackReport
	s.db.Where("submitter_id = ?", pubUserID).
		Order("updated_at DESC, id DESC").
		Limit(50).
		Find(&rows)
	if len(rows) == 0 {
		c.JSON(http.StatusOK, gin.H{"items": []MyFeedbackDTO{}})
		return
	}

	// 批量收集场次 ID、切片 UUID 与游戏合并重定向映射
	sessIDSet := make(map[uint]bool)
	sessIDs := make([]uint, 0, len(rows))
	segUUIDs := make([]string, 0, len(rows))
	needAIDraft := false
	for _, r := range rows {
		if r.SessionID > 0 && !sessIDSet[r.SessionID] {
			sessIDSet[r.SessionID] = true
			sessIDs = append(sessIDs, r.SessionID)
		}
		if r.SegmentUUID != "" {
			if strings.HasPrefix(r.SegmentUUID, "ai-draft-") {
				needAIDraft = true
			} else {
				segUUIDs = append(segUUIDs, r.SegmentUUID)
			}
		}
	}

	sessMap := make(map[uint]model.StreamSession)
	sessPrimaryBV := make(map[uint]string)
	if len(sessIDs) > 0 {
		var sessions []model.StreamSession
		s.db.Select("id, stream_date, title").Where("id IN ?", sessIDs).Find(&sessions)
		for _, ss := range sessions {
			sessMap[ss.ID] = ss
		}
		var vids []model.Video
		s.db.Select("session_id, bvid, source_type").Where("session_id IN ?", sessIDs).Find(&vids)
		for _, v := range vids {
			if v.SessionID == 0 || v.BVID == "" {
				continue
			}
			sid := v.SessionID
			if _, ok := sessPrimaryBV[sid]; !ok || v.SourceType == "official" {
				sessPrimaryBV[sid] = v.BVID
			}
		}
	}

	// 加载涉及场次的全部活跃人工切片，用于判断 AI 草稿被覆盖或切片迁移后的最新游戏归属
	activeSegsBySession := make(map[uint][]model.Segment)
	activeSegByUUID := make(map[string]model.Segment)
	if len(sessIDs) > 0 {
		var activeSegs []model.Segment
		s.db.Where("session_id IN ? AND shadow_hidden = ?", sessIDs, false).Find(&activeSegs)
		for _, seg := range activeSegs {
			activeSegsBySession[seg.SessionID] = append(activeSegsBySession[seg.SessionID], seg)
			activeSegByUUID[seg.UUID] = seg
		}
	}

	// 兼容被软删除的旧切片（查原始 game_id 与时间段）
	anySegByUUID := make(map[string]model.Segment)
	if len(segUUIDs) > 0 {
		var allSegs []model.Segment
		s.db.Unscoped().Where("uuid IN ?", segUUIDs).Find(&allSegs)
		for _, seg := range allSegs {
			anySegByUUID[seg.UUID] = seg
		}
	}

	// 如存在绑定到 ai-draft-... 的历史反馈，加载对应场次的最新完成 AI 草稿
	var draftByKey map[string]model.AIDraftSegment
	if needAIDraft && len(sessIDs) > 0 {
		var err error
		draftByKey, err = s.feedbackDrafts(sessIDs)
		if queryFailed(c, err) {
			return
		}
	}

	// 加载游戏合并重定向，避免旧游戏被合并后跳 404
	redirectMap := make(map[uint]uint)
	var redirects []model.GameIDRedirect
	s.db.Find(&redirects)
	for _, rd := range redirects {
		redirectMap[rd.OldGameID] = rd.NewGameID
	}
	resolveGameID := func(gid uint) uint {
		for depth := 0; depth < 8; depth++ {
			next, ok := redirectMap[gid]
			if !ok || next == 0 || next == gid {
				break
			}
			gid = next
		}
		return gid
	}

	// 收集所有涉及到的 game_id 并批量查表
	type resolvedPair struct {
		origID   uint
		origName string
		currID   uint
		currName string
	}
	pairs := make([]resolvedPair, len(rows))
	gameIDSet := make(map[uint]bool)
	addGID := func(gid uint) uint {
		gid = resolveGameID(gid)
		if gid > 0 {
			gameIDSet[gid] = true
		}
		return gid
	}

	for i, r := range rows {
		var p resolvedPair
		if r.GameID > 0 {
			p.origID = addGID(r.GameID)
		}

		if strings.HasPrefix(r.SegmentUUID, "ai-draft-") {
			draftID := strings.TrimPrefix(r.SegmentUUID, "ai-draft-")
			if d, ok := draftByKey[fmt.Sprintf("%d:%s", r.SessionID, draftID)]; ok {
				if p.origID == 0 && d.MatchedGameID != nil && *d.MatchedGameID > 0 {
					p.origID = addGID(*d.MatchedGameID)
				}
				if p.origName == "" {
					p.origName = strings.TrimSpace(d.GameName)
				}
				if d.AdoptedSegmentUUID != "" {
					if seg, ok := activeSegByUUID[d.AdoptedSegmentUUID]; ok {
						p.currID = addGID(seg.GameID)
					}
				}
				if p.currID == 0 {
					if best := bestOverlappingSegment(d.StartTime, d.EndTime, activeSegsBySession[r.SessionID]); best != nil {
						p.currID = addGID(best.GameID)
					}
				}
				if p.currID == 0 && d.MatchedGameID != nil && *d.MatchedGameID > 0 {
					p.currID = addGID(*d.MatchedGameID)
				}
			}
		} else if r.SegmentUUID != "" {
			if seg, ok := activeSegByUUID[r.SegmentUUID]; ok {
				if p.origID == 0 {
					p.origID = addGID(seg.GameID)
				}
				p.currID = addGID(seg.GameID)
			} else if oldSeg, ok := anySegByUUID[r.SegmentUUID]; ok {
				if p.origID == 0 {
					p.origID = addGID(oldSeg.GameID)
				}
				if best := bestOverlappingSegment(oldSeg.StartTime, oldSeg.EndTime, activeSegsBySession[r.SessionID]); best != nil {
					p.currID = addGID(best.GameID)
				}
			}
		}
		pairs[i] = p
	}

	gameNameMap := make(map[uint]string)
	if len(gameIDSet) > 0 {
		gids := make([]uint, 0, len(gameIDSet))
		for gid := range gameIDSet {
			gids = append(gids, gid)
		}
		var games []model.Game
		s.db.Select("id, name").Where("id IN ?", gids).Find(&games)
		for _, g := range games {
			gameNameMap[g.ID] = g.Name
		}
	}

	out := make([]MyFeedbackDTO, 0, len(rows))
	for i, r := range rows {
		p := pairs[i]
		if p.origID > 0 {
			if name := gameNameMap[p.origID]; name != "" {
				p.origName = name
			}
		}
		if p.currID > 0 {
			if name := gameNameMap[p.currID]; name != "" {
				p.currName = name
			}
		}

		gameChanged := false
		if p.origID > 0 && p.currID > 0 && p.origID != p.currID {
			gameChanged = true
		} else if p.origName != "" && p.currName != "" && p.origName != p.currName {
			gameChanged = true
		}

		targetID := p.currID
		targetName := p.currName
		if targetID == 0 {
			targetID = p.origID
			targetName = p.origName
		}

		bvid := r.BVID
		if bvid == "" {
			bvid = sessPrimaryBV[r.SessionID]
		}
		item := MyFeedbackDTO{
			ID:               r.ID,
			SessionID:        r.SessionID,
			BVID:             bvid,
			SegmentUUID:      r.SegmentUUID,
			Category:         r.Category,
			Message:          r.Message,
			Status:           r.Status,
			AdminNote:        strings.TrimSpace(r.AdminNote),
			AgreeCount:       r.AgreeCount,
			OriginalGameID:   p.origID,
			OriginalGameName: p.origName,
			CurrentGameID:    p.currID,
			CurrentGameName:  p.currName,
			TargetGameID:     targetID,
			TargetGameName:   targetName,
			GameChanged:      gameChanged,
			CreatedAt:        r.CreatedAt,
			UpdatedAt:        r.UpdatedAt,
		}
		if ss, ok := sessMap[r.SessionID]; ok {
			item.SessionDate = ss.StreamDate
			item.SessionTitle = ss.Title
		}
		out = append(out, item)
	}

	c.JSON(http.StatusOK, gin.H{"items": out})
}

// GET /api/v1/admin/feedback?status=open|resolved|ignored|all — 管理员后台查看用户纠错反馈收件箱
func (s *Server) handleAdminListFeedback(c *gin.Context) {
	status := strings.TrimSpace(c.DefaultQuery("status", "open"))
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "100"))
	if limit <= 0 || limit > 300 {
		limit = 100
	}

	tx := s.db.Model(&model.FeedbackReport{})
	if status != "" && status != "all" {
		tx = tx.Where("status = ?", status)
	}

	var items []model.FeedbackReport
	tx.Order("CASE WHEN status = 'open' AND COALESCE(escalation, '') <> '' THEN 0 WHEN status = 'open' THEN 1 ELSE 2 END, agree_count DESC, id DESC").Limit(limit).Find(&items)

	// 附带关联场次日期/标题、原切片游戏名与起止时间，便于管理员一键精准定位到工作台对应片段
	sessIDs := make([]uint, 0, len(items))
	seen := make(map[uint]bool)
	segUUIDs := make([]string, 0, len(items))
	gameIDSet := make(map[uint]bool)
	needAIDraft := false
	for _, it := range items {
		if it.SessionID > 0 && !seen[it.SessionID] {
			seen[it.SessionID] = true
			sessIDs = append(sessIDs, it.SessionID)
		}
		if it.GameID > 0 {
			gameIDSet[it.GameID] = true
		}
		if it.SegmentUUID != "" {
			if strings.HasPrefix(it.SegmentUUID, "ai-draft-") {
				needAIDraft = true
			} else {
				segUUIDs = append(segUUIDs, it.SegmentUUID)
			}
		}
	}
	sessMap := make(map[uint]model.StreamSession)
	sessPrimaryBV := make(map[uint]string)
	if len(sessIDs) > 0 {
		var sessions []model.StreamSession
		s.db.Select("id, stream_date, title").Where("id IN ?", sessIDs).Find(&sessions)
		for _, sess := range sessions {
			sessMap[sess.ID] = sess
		}
		var vids []model.Video
		s.db.Select("session_id, bvid, source_type").Where("session_id IN ?", sessIDs).Find(&vids)
		for _, v := range vids {
			if v.SessionID == 0 || v.BVID == "" {
				continue
			}
			if _, ok := sessPrimaryBV[v.SessionID]; !ok || v.SourceType == "official" {
				sessPrimaryBV[v.SessionID] = v.BVID
			}
		}
	}

	segByUUID := make(map[string]model.Segment)
	if len(segUUIDs) > 0 {
		var segs []model.Segment
		s.db.Unscoped().Select("uuid, game_id, start_time, end_time").Where("uuid IN ?", segUUIDs).Find(&segs)
		for _, sg := range segs {
			segByUUID[sg.UUID] = sg
			if sg.GameID > 0 {
				gameIDSet[sg.GameID] = true
			}
		}
	}

	var draftByKey map[string]model.AIDraftSegment
	if needAIDraft && len(sessIDs) > 0 {
		var err error
		draftByKey, err = s.feedbackDrafts(sessIDs)
		if queryFailed(c, err) {
			return
		}
		for _, d := range draftByKey {
			if d.MatchedGameID != nil && *d.MatchedGameID > 0 {
				gameIDSet[*d.MatchedGameID] = true
			}
		}
	}

	gameNameMap := make(map[uint]string)
	if len(gameIDSet) > 0 {
		gids := make([]uint, 0, len(gameIDSet))
		for gid := range gameIDSet {
			gids = append(gids, gid)
		}
		var games []model.Game
		s.db.Select("id, name").Where("id IN ?", gids).Find(&games)
		for _, g := range games {
			gameNameMap[g.ID] = g.Name
		}
	}

	type feedbackDTO struct {
		model.FeedbackReport
		EscalationNote string   `json:"escalation_note,omitempty"`
		SessionDate    string   `json:"session_date,omitempty"`
		SessionTitle   string   `json:"session_title,omitempty"`
		GameName       string   `json:"game_name,omitempty"`
		StartTime      *float64 `json:"start_time,omitempty"`
		EndTime        *float64 `json:"end_time,omitempty"`
	}
	out := make([]feedbackDTO, 0, len(items))
	for _, it := range items {
		if it.BVID == "" {
			it.BVID = sessPrimaryBV[it.SessionID]
		}
		row := feedbackDTO{FeedbackReport: it, EscalationNote: it.Escalation}
		if sess, ok := sessMap[it.SessionID]; ok {
			row.SessionDate = sess.StreamDate
			row.SessionTitle = sess.Title
		}
		if it.SegmentUUID != "" {
			if strings.HasPrefix(it.SegmentUUID, "ai-draft-") {
				did := strings.TrimPrefix(it.SegmentUUID, "ai-draft-")
				if d, ok := draftByKey[fmt.Sprintf("%d:%s", it.SessionID, did)]; ok {
					st, et := d.StartTime, d.EndTime
					row.StartTime = &st
					row.EndTime = &et
					if d.MatchedGameID != nil && *d.MatchedGameID > 0 {
						row.GameName = gameNameMap[*d.MatchedGameID]
					}
					if row.GameName == "" {
						row.GameName = strings.TrimSpace(d.SuggestedName)
						if row.GameName == "" {
							row.GameName = strings.TrimSpace(d.GameName)
						}
					}
				}
			} else if sg, ok := segByUUID[it.SegmentUUID]; ok {
				st, et := sg.StartTime, sg.EndTime
				row.StartTime = &st
				row.EndTime = &et
				if sg.GameID > 0 {
					row.GameName = gameNameMap[sg.GameID]
				}
			}
		}
		if row.GameName == "" && it.GameID > 0 {
			row.GameName = gameNameMap[it.GameID]
		}
		out = append(out, row)
	}

	var openCount int64
	s.db.Model(&model.FeedbackReport{}).Where("status = ?", "open").Count(&openCount)

	c.JSON(http.StatusOK, gin.H{
		"items":      out,
		"open_count": openCount,
	})
}

// PATCH /api/v1/admin/feedback/:id — 管理员标记反馈为已处理/忽略并记录公开处理说明
func (s *Server) handleAdminPatchFeedback(c *gin.Context) {
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "无效的反馈 ID"})
		return
	}
	var req struct {
		Status    *string `json:"status"`
		AdminNote *string `json:"admin_note"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	report, err := s.feedbackSvc.Patch(uint(id), req.Status, req.AdminNote)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "反馈记录不存在"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.writeAuditLog(c, "patch_feedback", "feedback", fmt.Sprintf("%d", report.ID), fmt.Sprintf("status=%s note=%s", report.Status, report.AdminNote))
	c.JSON(http.StatusOK, report)
}
