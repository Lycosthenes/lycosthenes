package api

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type reportBucketDTO struct {
	Dur    int `json:"dur"`
	Sess   int `json:"sess"`
	Segs   int `json:"segs"`
	Months int `json:"months"`
}

type reportGameDTO struct {
	ID            uint                       `json:"id"`
	Name          string                     `json:"name"`
	NameEN        string                     `json:"name_en,omitempty"`
	Type          string                     `json:"type"`
	ParentID      *uint                      `json:"parent_id,omitempty"`
	SubKind       string                     `json:"sub_kind,omitempty"`
	ChildrenCount int                        `json:"children_count,omitempty"`
	ChildrenNames []string                   `json:"children_names,omitempty"`
	HeaderImage   string                     `json:"header_image,omitempty"`
	Platforms     []string                   `json:"platforms,omitempty"`
	Genres        []string                   `json:"genres,omitempty"`
	Total         reportBucketDTO            `json:"total"`
	Last30d       reportBucketDTO            `json:"30d"`
	Last90d       reportBucketDTO            `json:"90d"`
	Years         map[string]reportBucketDTO `json:"years"`
	FirstDate     string                     `json:"first_date,omitempty"`
	LastDate      string                     `json:"last_date,omitempty"`
}

type reportMarathonDTO struct {
	GameID       uint   `json:"game_id"`
	ParentID     *uint  `json:"parent_id,omitempty"`
	GameName     string `json:"game_name"`
	HeaderImage  string `json:"header_image,omitempty"`
	SessionID    uint   `json:"session_id"`
	StreamDate   string `json:"stream_date"`
	SessionTitle string `json:"session_title"`
	BVID         string `json:"bvid,omitempty"`
	AID          int64  `json:"aid,omitempty"`
	CID          int64  `json:"cid,omitempty"`
	Page         int    `json:"page,omitempty"`
	LocalStart   int    `json:"local_start,omitempty"`
	JumpURL      string `json:"jump_url,omitempty"`
	StartTime    int    `json:"start_time"`
	EndTime      int    `json:"end_time"`
	DurationSec  int    `json:"duration_sec"`
	SubTag       string `json:"sub_tag,omitempty"`
}

type annualReportResponse struct {
	GeneratedAt    string              `json:"generated_at"`
	AnchorDate     string              `json:"anchor_date"`
	DefaultYear    string              `json:"default_year"`
	D30Start       string              `json:"d30_start"`
	D90Start       string              `json:"d90_start"`
	TotalSessions  int                 `json:"total_sessions"`
	YearlySessions map[string]int      `json:"yearly_sessions"`
	Years          []string            `json:"years"`
	Games          []reportGameDTO     `json:"games"`
	Marathons      []reportMarathonDTO `json:"marathons"`
}

// GET /api/v1/annual-report — 公开只读年度直播报告（与首页游戏陈列馆保持同一全量统计口径，接入内存缓存）
func (s *Server) handleGetAnnualReport(c *gin.Context) {
	setPublicEdgeCache(c, 30)
	const cacheKey = "annual_report:v1"
	if s.respCache.ServeJSON(c, cacheKey) {
		return
	}

	var allGames []model.Game
	if err := s.db.Find(&allGames).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	gameByID := make(map[uint]model.Game, len(allGames))
	childrenByParent := make(map[uint][]uint)
	for _, g := range allGames {
		gameByID[g.ID] = g
		if g.ParentID != nil && *g.ParentID > 0 {
			childrenByParent[*g.ParentID] = append(childrenByParent[*g.ParentID], g.ID)
		}
	}

	var sessions []model.StreamSession
	if err := s.db.Find(&sessions).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	sessMap := make(map[uint]model.StreamSession, len(sessions))
	yearlySessions := make(map[string]int)
	anchorDate := ""
	for _, sess := range sessions {
		sessMap[sess.ID] = sess
		if len(sess.StreamDate) >= 4 {
			yr := sess.StreamDate[:4]
			yearlySessions[yr]++
		}
		if len(sess.StreamDate) == 10 && sess.StreamDate > anchorDate {
			anchorDate = sess.StreamDate
		}
	}
	if anchorDate == "" {
		anchorDate = time.Now().Format("2006-01-02")
	}
	anchorTime, err := time.Parse("2006-01-02", anchorDate)
	if err != nil {
		anchorTime = time.Now()
	}
	d30Start := anchorTime.AddDate(0, 0, -30).Format("2006-01-02")
	d90Start := anchorTime.AddDate(0, 0, -90).Format("2006-01-02")

	// 1. 收集所有已采纳人工片段（按场次分组以供 AI 草稿重叠去重）
	var segSessionIDs []uint
	s.db.Model(&model.Segment{}).Distinct("session_id").Pluck("session_id", &segSessionIDs)

	adoptedBySession := make(map[uint][]model.Segment, len(segSessionIDs))
	type rawRecord struct {
		gameID       uint
		sessionID    uint
		streamDate   string
		sessionTitle string
		startTime    float64
		endTime      float64
		durationSec  float64
		bvid         string
		subTag       string
	}
	var records []rawRecord

	for _, sid := range segSessionIDs {
		sess, ok := sessMap[sid]
		if !ok || len(sess.StreamDate) < 7 {
			continue
		}
		adopted, err := s.consensus.GetSegmentsForSession(sid, true)
		if err != nil || len(adopted) == 0 {
			continue
		}
		adoptedBySession[sid] = adopted
		for _, seg := range adopted {
			g, exists := gameByID[seg.GameID]
			if !exists || g.Type == model.GameTypeCategory {
				continue
			}
			dur := seg.EndTime - seg.StartTime
			if dur <= 3 || dur > 86400 {
				continue
			}
			records = append(records, rawRecord{
				gameID:       seg.GameID,
				sessionID:    sid,
				streamDate:   sess.StreamDate,
				sessionTitle: sess.Title,
				startTime:    seg.StartTime,
				endTime:      seg.EndTime,
				durationSec:  dur,
				bvid:         seg.BVID,
				subTag:       seg.SubTag,
			})
		}
	}

	// 2. 合并未与人工切片重叠的 AI 识别草稿（与首页游戏陈列馆完全同口径）
	aiDrafts, _ := s.loadGalleryAIDrafts(allGames)
	for _, entry := range aiDrafts {
		sess, ok := sessMap[entry.SessionID]
		if !ok || len(sess.StreamDate) < 7 {
			continue
		}
		g, exists := gameByID[entry.GameID]
		if !exists || g.Type == model.GameTypeCategory {
			continue
		}
		if aiDraftOverlapsHuman(entry.Draft.StartTime, entry.Draft.EndTime, adoptedBySession[entry.SessionID]) {
			continue
		}
		dur := entry.Draft.EndTime - entry.Draft.StartTime
		if dur <= 3 || dur > 86400 {
			continue
		}
		records = append(records, rawRecord{
			gameID:       entry.GameID,
			sessionID:    entry.SessionID,
			streamDate:   sess.StreamDate,
			sessionTitle: sess.Title,
			startTime:    entry.Draft.StartTime,
			endTime:      entry.Draft.EndTime,
			durationSec:  dur,
			bvid:         entry.BVID,
			subTag:       entry.Draft.SubTag,
		})
	}

	// 3. 按游戏聚合 total / 30d / 90d / years 统计 + 单场坐牢纪录候选
	type bucketAgg struct {
		dur      float64
		sessions map[uint]struct{}
		segs     int
		months   map[string]struct{}
	}
	newBucket := func() *bucketAgg {
		return &bucketAgg{
			sessions: make(map[uint]struct{}),
			months:   make(map[string]struct{}),
		}
	}
	addToBucket := func(b *bucketAgg, sid uint, ym string, dur float64) {
		b.dur += dur
		b.sessions[sid] = struct{}{}
		b.segs++
		b.months[ym] = struct{}{}
	}
	toBucketDTO := func(b *bucketAgg) reportBucketDTO {
		if b == nil {
			return reportBucketDTO{}
		}
		return reportBucketDTO{
			Dur:    int(math.Round(b.dur)),
			Sess:   len(b.sessions),
			Segs:   b.segs,
			Months: len(b.months),
		}
	}

	type gameAgg struct {
		total     *bucketAgg
		d30       *bucketAgg
		d90       *bucketAgg
		years     map[string]*bucketAgg
		firstDate string
		lastDate  string
	}
	gameAggs := make(map[uint]*gameAgg)

	var marathonCandidates []rawRecord

	for _, r := range records {
		ga, ok := gameAggs[r.gameID]
		if !ok {
			ga = &gameAgg{
				total: newBucket(),
				d30:   newBucket(),
				d90:   newBucket(),
				years: make(map[string]*bucketAgg),
			}
			gameAggs[r.gameID] = ga
		}
		ym := r.streamDate[:7]
		yr := r.streamDate[:4]
		addToBucket(ga.total, r.sessionID, ym, r.durationSec)
		if r.streamDate >= d30Start {
			addToBucket(ga.d30, r.sessionID, ym, r.durationSec)
		}
		if r.streamDate >= d90Start {
			addToBucket(ga.d90, r.sessionID, ym, r.durationSec)
		}
		yb, exists := ga.years[yr]
		if !exists {
			yb = newBucket()
			ga.years[yr] = yb
		}
		addToBucket(yb, r.sessionID, ym, r.durationSec)

		if ga.firstDate == "" || r.streamDate < ga.firstDate {
			ga.firstDate = r.streamDate
		}
		if ga.lastDate == "" || r.streamDate > ga.lastDate {
			ga.lastDate = r.streamDate
		}

		if r.durationSec >= 3600 {
			marathonCandidates = append(marathonCandidates, r)
		}
	}

	// 4. 筛选代表性单场坐牢纪录（全期 Top 100 + 每年 Top 25 + 近90天 Top 35）并投影精准分P空降链接
	sort.Slice(marathonCandidates, func(i, j int) bool {
		return marathonCandidates[i].durationSec > marathonCandidates[j].durationSec
	})

	type marathonKey struct {
		sid   uint
		gid   uint
		start int
	}
	pickedMap := make(map[marathonKey]bool)
	var pickedMarathons []rawRecord
	addMarathon := func(r rawRecord) {
		k := marathonKey{sid: r.sessionID, gid: r.gameID, start: int(r.startTime)}
		if pickedMap[k] {
			return
		}
		pickedMap[k] = true
		pickedMarathons = append(pickedMarathons, r)
	}

	for i := 0; i < len(marathonCandidates) && i < 100; i++ {
		addMarathon(marathonCandidates[i])
	}
	byYearCount := make(map[string]int)
	recent90Count := 0
	for _, r := range marathonCandidates {
		yr := r.streamDate[:4]
		if byYearCount[yr] < 25 {
			addMarathon(r)
			byYearCount[yr]++
		}
		if r.streamDate >= d90Start && recent90Count < 35 {
			addMarathon(r)
			recent90Count++
		}
	}
	sort.Slice(pickedMarathons, func(i, j int) bool {
		return pickedMarathons[i].durationSec > pickedMarathons[j].durationSec
	})

	// 批量加载这些坐牢纪录对应场次的视频与分P，用于生成精准 B站 /video/BV/?p=N&t=S 跳转
	neededSessIDs := make([]uint, 0, len(pickedMarathons))
	seenSess := make(map[uint]bool)
	for _, m := range pickedMarathons {
		if !seenSess[m.sessionID] {
			seenSess[m.sessionID] = true
			neededSessIDs = append(neededSessIDs, m.sessionID)
		}
	}
	videosBySession := make(map[uint][]model.Video)
	if len(neededSessIDs) > 0 {
		var vids []model.Video
		s.db.Preload("Parts", func(db *gorm.DB) *gorm.DB {
			return db.Order("page ASC")
		}).Where("session_id IN ?", neededSessIDs).Find(&vids)
		for _, v := range vids {
			videosBySession[v.SessionID] = append(videosBySession[v.SessionID], v)
		}
	}

	marathonsOut := make([]reportMarathonDTO, 0, len(pickedMarathons))
	for _, m := range pickedMarathons {
		g := gameByID[m.gameID]
		dto := reportMarathonDTO{
			GameID:       m.gameID,
			ParentID:     g.ParentID,
			GameName:     g.Name,
			HeaderImage:  g.HeaderImage,
			SessionID:    m.sessionID,
			StreamDate:   m.streamDate,
			SessionTitle: m.sessionTitle,
			BVID:         m.bvid,
			StartTime:    int(math.Round(m.startTime)),
			EndTime:      int(math.Round(m.endTime)),
			DurationSec:  int(math.Round(m.durationSec)),
			SubTag:       m.subTag,
		}
		vids := videosBySession[m.sessionID]
		if len(vids) > 0 {
			tmpSeg := model.Segment{
				SessionID: m.sessionID,
				BVID:      m.bvid,
				StartTime: m.startTime,
				EndTime:   m.endTime,
			}
			var projs []service.VideoJumpProjection
			for _, v := range vids {
				if proj, ok := service.ProjectSegmentToVideo(tmpSeg, v); ok {
					proj.JumpURL = fmt.Sprintf("https://www.bilibili.com/video/%s/?p=%d&t=%d", proj.BVID, proj.Page, proj.LocalStart)
					projs = append(projs, *proj)
				}
			}
			service.SortJumpProjections(projs)
			if len(projs) > 0 {
				best := projs[0]
				dto.BVID = best.BVID
				dto.AID = best.AID
				dto.CID = best.CID
				dto.Page = best.Page
				dto.LocalStart = best.LocalStart
				dto.JumpURL = best.JumpURL
			}
		}
		if dto.JumpURL == "" && dto.BVID != "" {
			dto.JumpURL = fmt.Sprintf("https://www.bilibili.com/video/%s/?p=1&t=%d", dto.BVID, maxInt(0, dto.StartTime))
			dto.Page = 1
			dto.LocalStart = maxInt(0, dto.StartTime)
		}
		marathonsOut = append(marathonsOut, dto)
	}

	// 5. 构建游戏列表
	splitCSV := func(raw string) []string {
		if strings.TrimSpace(raw) == "" {
			return nil
		}
		parts := strings.Split(raw, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			if t := strings.TrimSpace(p); t != "" {
				out = append(out, t)
			}
		}
		return out
	}

	gamesOut := make([]reportGameDTO, 0, len(gameAggs))
	for gid, ga := range gameAggs {
		if ga.total.segs == 0 {
			continue
		}
		g := gameByID[gid]
		platforms := splitCSV(g.Platforms)
		if len(platforms) == 0 && g.SteamAppID != nil && *g.SteamAppID > 0 {
			platforms = []string{"Steam"}
		}
		var childNames []string
		for _, cid := range childrenByParent[gid] {
			if cga, ok := gameAggs[cid]; ok && cga.total.segs > 0 {
				childNames = append(childNames, gameByID[cid].Name)
			}
		}
		yearsMap := make(map[string]reportBucketDTO, len(ga.years))
		for yr, yb := range ga.years {
			yearsMap[yr] = toBucketDTO(yb)
		}
		gamesOut = append(gamesOut, reportGameDTO{
			ID:            g.ID,
			Name:          g.Name,
			NameEN:        g.NameEN,
			Type:          g.Type,
			ParentID:      g.ParentID,
			SubKind:       g.SubKind,
			ChildrenCount: len(childNames),
			ChildrenNames: childNames,
			HeaderImage:   g.HeaderImage,
			Platforms:     platforms,
			Genres:        splitCSV(g.Genres),
			Total:         toBucketDTO(ga.total),
			Last30d:       toBucketDTO(ga.d30),
			Last90d:       toBucketDTO(ga.d90),
			Years:         yearsMap,
			FirstDate:     ga.firstDate,
			LastDate:      ga.lastDate,
		})
	}
	sort.Slice(gamesOut, func(i, j int) bool {
		return gamesOut[i].Total.Dur > gamesOut[j].Total.Dur
	})

	yearsList := make([]string, 0, len(yearlySessions))
	for yr := range yearlySessions {
		yearsList = append(yearsList, yr)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(yearsList)))

	currentYear := time.Now().Format("2006")
	defaultYear := currentYear
	if _, ok := yearlySessions[currentYear]; !ok && len(yearsList) > 0 {
		defaultYear = yearsList[0]
	}

	payload := annualReportResponse{
		GeneratedAt:    time.Now().Format("2006-01-02 15:04"),
		AnchorDate:     anchorDate,
		DefaultYear:    defaultYear,
		D30Start:       d30Start,
		D90Start:       d90Start,
		TotalSessions:  len(sessions),
		YearlySessions: yearlySessions,
		Years:          yearsList,
		Games:          gamesOut,
		Marathons:      marathonsOut,
	}

	rawJSON, err := json.Marshal(payload)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.respCache.SetAndServeJSON(c, cacheKey, rawJSON, 30*time.Second)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

type contributorLeaderboardItem struct {
	ShortID       string `json:"short_id"`
	Nickname      string `json:"nickname"`
	TrustLevel    int    `json:"trust_level"`
	Reputation    int    `json:"reputation"`
	ValidSegments int    `json:"valid_segments"`
	ValidSessions int    `json:"valid_sessions"`
	Claims        int    `json:"claims"`
	TotalVotes    int    `json:"total_votes"`
	Score         int    `json:"score"`
	MonthSegments int    `json:"month_segments"`
	MonthSessions int    `json:"month_sessions"`
	MonthClaims   int    `json:"month_claims"`
	MonthScore    int    `json:"month_score"`
	JoinedAt      string `json:"joined_at"`
}

// GET /api/v1/contributors/leaderboard — 公开只读社区协作者荣誉榜（严格脱敏、防刷分过滤）
func (s *Server) handleGetContributorLeaderboard(c *gin.Context) {
	setPublicEdgeCache(c, 30)
	const cacheKey = "contrib_leaderboard:v1"
	if s.respCache.ServeJSON(c, cacheKey) {
		return
	}

	var contribs []model.Contributor
	if err := s.db.Where("shadowbanned = ?", false).Find(&contribs).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	monthCutoff := time.Now().AddDate(0, 0, -30)

	type segAggRow struct {
		SubmitterID   string
		ValidSegments int
		ValidSessions int
	}
	var allSegRows []segAggRow
	s.db.Model(&model.Segment{}).
		Select("submitter_id, COUNT(*) AS valid_segments, COUNT(DISTINCT session_id) AS valid_sessions").
		Where("shadow_hidden = ? AND score > 0", false).
		Group("submitter_id").
		Scan(&allSegRows)
	allSegMap := make(map[string]segAggRow, len(allSegRows))
	for _, r := range allSegRows {
		allSegMap[r.SubmitterID] = r
	}

	var monthSegRows []segAggRow
	s.db.Model(&model.Segment{}).
		Select("submitter_id, COUNT(*) AS valid_segments, COUNT(DISTINCT session_id) AS valid_sessions").
		Where("shadow_hidden = ? AND score > 0 AND created_at >= ?", false, monthCutoff).
		Group("submitter_id").
		Scan(&monthSegRows)
	monthSegMap := make(map[string]segAggRow, len(monthSegRows))
	for _, r := range monthSegRows {
		monthSegMap[r.SubmitterID] = r
	}

	type claimAggRow struct {
		SubmitterID string
		Cnt         int
	}
	var allClaimRows []claimAggRow
	s.db.Model(&model.UnconfirmedClaimLog{}).
		Select("submitter_id, COUNT(*) AS cnt").
		Where("status = ?", "active").
		Group("submitter_id").
		Scan(&allClaimRows)
	allClaimMap := make(map[string]int, len(allClaimRows))
	for _, r := range allClaimRows {
		allClaimMap[r.SubmitterID] = r.Cnt
	}

	var monthClaimRows []claimAggRow
	s.db.Model(&model.UnconfirmedClaimLog{}).
		Select("submitter_id, COUNT(*) AS cnt").
		Where("status = ? AND created_at >= ?", "active", monthCutoff).
		Group("submitter_id").
		Scan(&monthClaimRows)
	monthClaimMap := make(map[string]int, len(monthClaimRows))
	for _, r := range monthClaimRows {
		monthClaimMap[r.SubmitterID] = r.Cnt
	}

	items := make([]contributorLeaderboardItem, 0, len(contribs))
	for _, u := range contribs {
		uid := strings.TrimSpace(u.UserID)
		if uid == "" {
			continue
		}
		sa := allSegMap[uid]
		sm := monthSegMap[uid]
		claims := allClaimMap[uid]
		mClaims := monthClaimMap[uid]

		validSegs := sa.ValidSegments
		if validSegs == 0 && u.TotalSegments > 0 && u.Reputation > 0 {
			validSegs = u.TotalSegments
		}
		score := u.Reputation + claims*3
		if score <= 0 && validSegs > 0 {
			score = validSegs
		}
		monthScore := sm.ValidSegments + mClaims*3 + sm.ValidSessions

		if score <= 0 && validSegs == 0 && claims == 0 {
			continue
		}

		shortID := uid
		if len(shortID) > 6 {
			shortID = shortID[:6]
		}
		nick := strings.TrimSpace(u.Nickname)
		if nick == "" {
			prefix := shortID
			if len(prefix) > 4 {
				prefix = prefix[:4]
			}
			nick = "协作者 #" + prefix
		}

		items = append(items, contributorLeaderboardItem{
			ShortID:       shortID,
			Nickname:      nick,
			TrustLevel:    u.TrustLevel,
			Reputation:    u.Reputation,
			ValidSegments: validSegs,
			ValidSessions: sa.ValidSessions,
			Claims:        claims,
			TotalVotes:    u.TotalVotes,
			Score:         score,
			MonthSegments: sm.ValidSegments,
			MonthSessions: sm.ValidSessions,
			MonthClaims:   mClaims,
			MonthScore:    monthScore,
			JoinedAt:      u.CreatedAt.Format("2006-01-02"),
		})
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].Score != items[j].Score {
			return items[i].Score > items[j].Score
		}
		if items[i].ValidSegments != items[j].ValidSegments {
			return items[i].ValidSegments > items[j].ValidSegments
		}
		return items[i].Claims > items[j].Claims
	})
	if len(items) > 100 {
		items = items[:100]
	}

	rawJSON, err := json.Marshal(gin.H{
		"total": len(items),
		"items": items,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.respCache.SetAndServeJSON(c, cacheKey, rawJSON, 30*time.Second)
}
