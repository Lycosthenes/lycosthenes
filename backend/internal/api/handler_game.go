package api

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/steam"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
)

type gameChildBrief struct {
	ID               uint    `json:"id"`
	Name             string  `json:"name"`
	NameEN           string  `json:"name_en,omitempty"`
	SubKind          string  `json:"sub_kind,omitempty"`
	HeaderImage      string  `json:"header_image,omitempty"`
	Color            string  `json:"color"`
	TotalDurationSec float64 `json:"total_duration_sec"`
	SessionCount     int     `json:"session_count"`
	SegmentCount     int     `json:"segment_count"`
	LastStreamDate   string  `json:"last_stream_date,omitempty"`
}

type gameMonthStat struct {
	Month        string  `json:"month"`
	DurationSec  float64 `json:"duration_sec"`
	SessionCount int     `json:"session_count"`
	SegmentCount int     `json:"segment_count"`
	LastDate     string  `json:"last_date,omitempty"`
}

type gameGalleryCard struct {
	model.Game
	TotalDurationSec float64           `json:"total_duration_sec"`
	SessionCount     int               `json:"session_count"`
	SegmentCount     int               `json:"segment_count"`
	LastStreamDate   string            `json:"last_stream_date,omitempty"`
	MonthlyStats     []gameMonthStat   `json:"monthly_stats,omitempty"`
	ChildrenCount    int               `json:"children_count"`
	Children         []gameChildBrief  `json:"children,omitempty"`
	SubTags          []string          `json:"sub_tags,omitempty"`
	HasAITags        bool              `json:"has_ai_tags,omitempty"`
	AIDraftCount     int               `json:"ai_draft_count,omitempty"`
}

type galleryAIDraftEntry struct {
	SessionID uint
	BVID      string
	JobCreated time.Time
	Draft     model.AIDraftSegment
	GameID    uint
}

// aiDraftOverlapsHuman 判断某条 AI 草稿时段是否已被同场已采纳人工切片覆盖（合并重叠后累计覆盖草稿时长 ≥ 35%）。
// 采用区间级去重而非整场一刀切，避免人工只打了半场标签就把同场其他已识别游戏的 AI 草稿隐藏；
// 同时也避免一条极短的人工切片（如 5 分钟杂谈）误杀一条长达数小时的游戏 AI 草稿。
func aiDraftOverlapsHuman(draftStart, draftEnd float64, adopted []model.Segment) bool {
	if len(adopted) == 0 {
		return false
	}
	draftDur := draftEnd - draftStart
	if draftDur <= 0 {
		return true
	}
	type interval struct{ s, e float64 }
	var overlaps []interval
	for _, seg := range adopted {
		if seg.EndTime <= seg.StartTime {
			continue
		}
		ovStart := math.Max(draftStart, seg.StartTime)
		ovEnd := math.Min(draftEnd, seg.EndTime)
		if ovEnd > ovStart {
			overlaps = append(overlaps, interval{ovStart, ovEnd})
		}
	}
	if len(overlaps) == 0 {
		return false
	}
	sort.Slice(overlaps, func(i, j int) bool { return overlaps[i].s < overlaps[j].s })
	curS, curE := overlaps[0].s, overlaps[0].e
	var totalCovered float64
	for _, iv := range overlaps[1:] {
		if iv.s <= curE {
			if iv.e > curE {
				curE = iv.e
			}
		} else {
			totalCovered += curE - curS
			curS, curE = iv.s, iv.e
		}
	}
	totalCovered += curE - curS
	return totalCovered/draftDur >= 0.35
}

// loadGalleryAIDrafts 提取每个场次最新完成的 AI 分析任务中待采纳的草稿及已采纳片段 UUID 集合，
// 使 AI 打标内容（无论是否手动采纳）均能直接呈现在主页游戏陈列馆与空降列表中。
func (s *Server) loadGalleryAIDrafts(allGames []model.Game) ([]galleryAIDraftEntry, map[string]bool) {
	adoptedUUIDs := make(map[string]bool)
	var jobs []model.AIAnalysisJob
	if err := s.db.Where("status = ?", "done").Order("id DESC").Find(&jobs).Error; err != nil || len(jobs) == 0 {
		return nil, adoptedUUIDs
	}

	steamToGameID := make(map[int64]uint, len(allGames))
	bgmToGameID := make(map[int]uint, len(allGames))
	nameToGameID := make(map[string]uint, len(allGames))
	for _, g := range allGames {
		if g.SteamAppID != nil && *g.SteamAppID > 0 {
			steamToGameID[*g.SteamAppID] = g.ID
		}
		if g.BangumiID != nil && *g.BangumiID > 0 {
			bgmToGameID[*g.BangumiID] = g.ID
		}
		if n := strings.ToLower(strings.TrimSpace(g.Name)); n != "" {
			nameToGameID[n] = g.ID
		}
		if n := strings.ToLower(strings.TrimSpace(g.NameEN)); n != "" {
			nameToGameID[n] = g.ID
		}
	}
	for _, g := range allGames {
		if strings.TrimSpace(g.Aliases) == "" {
			continue
		}
		for _, part := range strings.Split(g.Aliases, ",") {
			if n := strings.ToLower(strings.TrimSpace(part)); n != "" {
				if _, exists := nameToGameID[n]; !exists {
					nameToGameID[n] = g.ID
				}
			}
		}
	}

	seenSession := make(map[uint]bool)
	var pending []galleryAIDraftEntry
	for _, job := range jobs {
		var drafts []model.AIDraftSegment
		if err := json.Unmarshal([]byte(job.DraftsJSON), &drafts); err != nil {
			continue
		}
		for _, d := range drafts {
			if d.AdoptedSegmentUUID != "" {
				adoptedUUIDs[d.AdoptedSegmentUUID] = true
			}
		}
		// 每个场次仅取最新一次完成的 AI 任务用于未采纳草稿展示
		if seenSession[job.SessionID] {
			continue
		}
		seenSession[job.SessionID] = true

		for _, d := range drafts {
			if d.Status != "pending" || d.EndTime <= d.StartTime+3 {
				continue
			}
			var gid uint
			if d.MatchedGameID != nil && *d.MatchedGameID > 0 {
				gid = *d.MatchedGameID
			} else if d.SuggestedSteamAppID != nil && *d.SuggestedSteamAppID > 0 {
				gid = steamToGameID[*d.SuggestedSteamAppID]
			} else if d.SuggestedBangumiID != nil && *d.SuggestedBangumiID > 0 {
				gid = bgmToGameID[*d.SuggestedBangumiID]
			}
			if gid == 0 {
				if n := strings.ToLower(strings.TrimSpace(d.SuggestedName)); n != "" {
					gid = nameToGameID[n]
				}
			}
			if gid == 0 {
				if n := strings.ToLower(strings.TrimSpace(d.GameName)); n != "" {
					gid = nameToGameID[n]
				}
			}
			if gid == 0 {
				continue
			}
			pending = append(pending, galleryAIDraftEntry{
				SessionID:  job.SessionID,
				BVID:       job.BVID,
				JobCreated: job.CreatedAt,
				Draft:      d,
				GameID:     gid,
			})
		}
	}
	return pending, adoptedUUIDs
}

// handleListGamesGallery 公开查询站首页：
// - 支持两级父子游戏聚合（如 Minecraft 卡片自动聚合旗下所有整合包时长与场次；搜索整合包名也可直接直达该整合包）
// - 按 StreamSession 聚合，同一场同时有官方+第三方不会重复计入时长，无官方仅第三方的场次同样完整统计
func (s *Server) handleListGamesGallery(c *gin.Context) {
	setPublicEdgeCache(c, 30)
	cacheKey := "gallery:" + c.Request.URL.RawQuery
	if s.respCache.ServeJSON(c, cacheKey) {
		return
	}

	q := strings.TrimSpace(c.Query("q"))
	genre := strings.TrimSpace(c.Query("genre"))
	platform := strings.TrimSpace(c.Query("platform"))
	includeCategories := c.Query("include_categories") == "true"
	onlyPlayed := c.DefaultQuery("only_played", "false") == "true"

	var allGames []model.Game
	if err := s.db.Preload("Parent").Find(&allGames).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	gameByID := make(map[uint]model.Game, len(allGames))
	childrenByParent := make(map[uint][]model.Game)
	for _, g := range allGames {
		gameByID[g.ID] = g
		if g.ParentID != nil && *g.ParentID > 0 {
			childrenByParent[*g.ParentID] = append(childrenByParent[*g.ParentID], g)
		}
	}

	var sessions []model.StreamSession
	s.db.Find(&sessions)
	sessMap := make(map[uint]model.StreamSession, len(sessions))
	for _, sess := range sessions {
		sessMap[sess.ID] = sess
	}

	var sessionIDs []uint
	s.db.Model(&model.Segment{}).Distinct("session_id").Pluck("session_id", &sessionIDs)

	type monthAgg struct {
		totalSec   float64
		sessionSet map[uint]struct{}
		segCnt     int
		lastDate   string
	}
	type aggStat struct {
		totalSec     float64
		sessionSet   map[uint]struct{}
		segCnt       int
		lastDate     string
		months       map[string]*monthAgg
		subTagSet    map[string]struct{}
		hasAI        bool
		aiDraftCount int
	}
	ensureStat := func(m map[uint]*aggStat, id uint) *aggStat {
		st, ok := m[id]
		if !ok {
			st = &aggStat{
				sessionSet: make(map[uint]struct{}),
				months:     make(map[string]*monthAgg),
				subTagSet:  make(map[string]struct{}),
			}
			m[id] = st
		}
		return st
	}
	recordMonth := func(st *aggStat, sid uint, sessDate string, dur float64) {
		if len(sessDate) < 7 {
			return
		}
		ym := sessDate[:7]
		ma, ok := st.months[ym]
		if !ok {
			ma = &monthAgg{sessionSet: make(map[uint]struct{})}
			st.months[ym] = ma
		}
		ma.totalSec += dur
		ma.segCnt++
		ma.sessionSet[sid] = struct{}{}
		if sessDate > ma.lastDate {
			ma.lastDate = sessDate
		}
	}

	// directStats 统计直接挂在该 gameID 下的片段；rolledStats 额外将子整合包/衍生模式向上汇总到父游戏
	directStats := make(map[uint]*aggStat)
	rolledStats := make(map[uint]*aggStat)

	pendingAIDrafts, adoptedAISegUUIDs := s.loadGalleryAIDrafts(allGames)
	sessionHumanSegs := make(map[uint][]model.Segment)

	for _, sid := range sessionIDs {
		adopted, err := s.consensus.GetSegmentsForSession(sid, true)
		if err != nil {
			continue
		}
		if len(adopted) > 0 {
			sessionHumanSegs[sid] = adopted
		}
		sessDate := sessMap[sid].StreamDate
		for _, seg := range adopted {
			dur := seg.EndTime - seg.StartTime
			if dur < 0 {
				dur = 0
			}
			isAISeg := adoptedAISegUUIDs[seg.UUID] || strings.Contains(seg.Note, "AI")
			apply := func(st *aggStat) {
				st.totalSec += dur
				st.segCnt++
				st.sessionSet[sid] = struct{}{}
				if sessDate > st.lastDate {
					st.lastDate = sessDate
				}
				recordMonth(st, sid, sessDate, dur)
				if seg.SubTag != "" {
					st.subTagSet[seg.SubTag] = struct{}{}
				}
				if isAISeg {
					st.hasAI = true
				}
			}
			apply(ensureStat(directStats, seg.GameID))
			apply(ensureStat(rolledStats, seg.GameID))
			if g, ok := gameByID[seg.GameID]; ok && g.ParentID != nil && *g.ParentID > 0 {
				apply(ensureStat(rolledStats, *g.ParentID))
			}
		}
	}

	// 将尚未手动采纳的 AI 草稿也纳入主页展示（仅隐藏与同场已采纳人工片段时间重叠 ≥ 35% 的草稿，避免半场人工打标吞掉同场其它游戏）
	for _, entry := range pendingAIDrafts {
		if aiDraftOverlapsHuman(entry.Draft.StartTime, entry.Draft.EndTime, sessionHumanSegs[entry.SessionID]) {
			continue
		}
		dur := entry.Draft.EndTime - entry.Draft.StartTime
		if dur < 0 {
			dur = 0
		}
		sessDate := sessMap[entry.SessionID].StreamDate
		applyDraft := func(st *aggStat) {
			st.totalSec += dur
			st.segCnt++
			st.aiDraftCount++
			st.hasAI = true
			st.sessionSet[entry.SessionID] = struct{}{}
			if sessDate > st.lastDate {
				st.lastDate = sessDate
			}
			recordMonth(st, entry.SessionID, sessDate, dur)
			if entry.Draft.SubTag != "" {
				st.subTagSet[entry.Draft.SubTag] = struct{}{}
			}
		}
		applyDraft(ensureStat(directStats, entry.GameID))
		applyDraft(ensureStat(rolledStats, entry.GameID))
		if g, ok := gameByID[entry.GameID]; ok && g.ParentID != nil && *g.ParentID > 0 {
			applyDraft(ensureStat(rolledStats, *g.ParentID))
		}
	}

	qLower := strings.ToLower(q)
	genreLower := strings.ToLower(genre)
	platformLower := strings.ToLower(platform)
	matchesPlatform := func(g model.Game) bool {
		if platformLower == "" || platformLower == "all" {
			return true
		}
		if platformLower == "steam" {
			return g.SteamAppID != nil || gameHasPlatform(g.Platforms, "steam")
		}
		if gameHasPlatform(g.Platforms, platformLower) {
			return true
		}
		for _, ch := range childrenByParent[g.ID] {
			if gameHasPlatform(ch.Platforms, platformLower) {
				return true
			}
		}
		return false
	}
	matchesQuery := func(g model.Game) bool {
		if !includeCategories && g.Type == model.GameTypeCategory {
			return false
		}
		if !matchesPlatform(g) {
			return false
		}
		if genreLower != "" && !strings.Contains(strings.ToLower(g.Genres), genreLower) {
			return false
		}
		if qLower == "" {
			return true
		}
		if matchLocalGameScore(g, q, extractSteamAppID(q)) > 0 {
			return true
		}
		// 若搜到了该父游戏下的某个子整合包/子模式名称，父游戏卡片也能被搜到
		for _, ch := range childrenByParent[g.ID] {
			if matchLocalGameScore(ch, q, 0) > 0 {
				return true
			}
		}
		return false
	}

	cards := make([]gameGalleryCard, 0, len(allGames))
	for _, g := range allGames {
		// 未输入搜索词时，默认把子整合包/衍生模式收纳进父游戏卡片，保持海报墙清爽有序；
		// 输入搜索词时，匹配到的子整合包也可以独立展示直达！
		if qLower == "" && g.ParentID != nil && *g.ParentID > 0 {
			continue
		}
		if !matchesQuery(g) {
			continue
		}

		isParent := g.ParentID == nil || *g.ParentID == 0
		var st *aggStat
		if isParent {
			st = rolledStats[g.ID]
		} else {
			st = directStats[g.ID]
		}

		card := gameGalleryCard{Game: g}
		if st != nil {
			card.TotalDurationSec = st.totalSec
			card.SessionCount = len(st.sessionSet)
			card.SegmentCount = st.segCnt
			card.LastStreamDate = st.lastDate
			card.HasAITags = st.hasAI
			card.AIDraftCount = st.aiDraftCount
			if len(st.subTagSet) > 0 {
				tags := make([]string, 0, len(st.subTagSet))
				for t := range st.subTagSet {
					tags = append(tags, t)
				}
				sort.Strings(tags)
				card.SubTags = tags
			}
			if len(st.months) > 0 {
				ms := make([]gameMonthStat, 0, len(st.months))
				for ym, ma := range st.months {
					ms = append(ms, gameMonthStat{
						Month:        ym,
						DurationSec:  ma.totalSec,
						SessionCount: len(ma.sessionSet),
						SegmentCount: ma.segCnt,
						LastDate:     ma.lastDate,
					})
				}
				sort.Slice(ms, func(i, j int) bool {
					return ms[i].Month > ms[j].Month
				})
				card.MonthlyStats = ms
			}
		}

		if kids := childrenByParent[g.ID]; len(kids) > 0 {
			briefs := make([]gameChildBrief, 0, len(kids))
			for _, ch := range kids {
				cst := directStats[ch.ID]
				b := gameChildBrief{
					ID:          ch.ID,
					Name:        ch.Name,
					NameEN:      ch.NameEN,
					SubKind:     ch.SubKind,
					HeaderImage: ch.HeaderImage,
					Color:       ch.Color,
				}
				if cst != nil {
					b.TotalDurationSec = cst.totalSec
					b.SessionCount = len(cst.sessionSet)
					b.SegmentCount = cst.segCnt
					b.LastStreamDate = cst.lastDate
				}
				briefs = append(briefs, b)
			}
			sort.Slice(briefs, func(i, j int) bool {
				if briefs[i].SegmentCount != briefs[j].SegmentCount {
					return briefs[i].SegmentCount > briefs[j].SegmentCount
				}
				return briefs[i].TotalDurationSec > briefs[j].TotalDurationSec
			})
			card.Children = briefs
			card.ChildrenCount = len(briefs)
		}

		if onlyPlayed && card.SegmentCount == 0 {
			continue
		}
		cards = append(cards, card)
	}

	sort.Slice(cards, func(i, j int) bool {
		if q != "" {
			si := matchLocalGameScore(cards[i].Game, q, 0)
			sj := matchLocalGameScore(cards[j].Game, q, 0)
			if si != sj {
				return si > sj
			}
		}
		if cards[i].LastStreamDate != cards[j].LastStreamDate {
			return cards[i].LastStreamDate > cards[j].LastStreamDate
		}
		if cards[i].TotalDurationSec != cards[j].TotalDurationSec {
			return cards[i].TotalDurationSec > cards[j].TotalDurationSec
		}
		return cards[i].ID < cards[j].ID
	})

	payload, err := json.Marshal(gin.H{"items": cards})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.respCache.SetAndServeJSON(c, cacheKey, payload, 30*time.Second)
}

type gameUsageStat struct {
	LastUsedMs int64
	UseCount   int64
}

func parseSQLTimestampMs(raw string) int64 {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999+00:00",
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05-07:00",
		"2006-01-02 15:04:05+00:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UnixMilli()
		}
	}
	return 0
}

func normalizeSearchKey(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case ' ', '\t', '\n', '\r', ':', '：', '-', '_', '·', '—', '–', '/', '\\',
			'(', ')', '（', '）', '[', ']', '【', '】', '\'', '’', '"', '“', '”',
			'.', '。', ',', '，', '、', '!', '！', '?', '？', '&', '+', '~':
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func matchLocalGamePlatform(g model.Game, platformLower string) bool {
	if platformLower == "" || platformLower == "all" {
		return true
	}
	pLow := strings.ToLower(g.Platforms)
	switch platformLower {
	case "steam":
		return g.SteamAppID != nil || strings.Contains(pLow, "steam")
	case "minecraft":
		if strings.Contains(strings.ToLower(g.Name), "minecraft") ||
			strings.Contains(strings.ToLower(g.Aliases), "minecraft") ||
			strings.Contains(strings.ToLower(g.Genres), "minecraft") {
			return true
		}
		if g.Parent != nil && strings.Contains(strings.ToLower(g.Parent.Name), "minecraft") {
			return true
		}
		return false
	case "nintendo_handheld":
		return strings.Contains(pLow, "3ds") || strings.Contains(pLow, "nds") || strings.Contains(pLow, "gba")
	case "playstation":
		return strings.Contains(pLow, "ps5") || strings.Contains(pLow, "ps4") || strings.Contains(pLow, "ps3")
	default:
		return strings.Contains(pLow, platformLower)
	}
}

// matchLocalGameScore 计算本地游戏与关键词的相关度分档（0=不匹配，100~400 越高越精准）
func matchLocalGameScore(g model.Game, q string, appID int64) int {
	q = strings.TrimSpace(q)
	if q == "" {
		return 1
	}
	if appID > 0 && g.SteamAppID != nil && *g.SteamAppID == appID {
		return 450
	}

	qLow := strings.ToLower(q)
	qNorm := normalizeSearchKey(q)

	nameLow := strings.ToLower(strings.TrimSpace(g.Name))
	nameENLow := strings.ToLower(strings.TrimSpace(g.NameEN))
	nameNorm := normalizeSearchKey(g.Name)
	nameENNorm := normalizeSearchKey(g.NameEN)

	// Tier 4: 精确匹配名称 / 英文名 / 任一别名
	if nameLow == qLow || (nameENLow != "" && nameENLow == qLow) ||
		(qNorm != "" && (nameNorm == qNorm || (nameENNorm != "" && nameENNorm == qNorm))) {
		return 400
	}
	aliasParts := strings.Split(g.Aliases, ",")
	for _, a := range aliasParts {
		aLow := strings.ToLower(strings.TrimSpace(a))
		if aLow == "" {
			continue
		}
		if aLow == qLow || (qNorm != "" && normalizeSearchKey(aLow) == qNorm) {
			return 380
		}
	}

	// Tier 3: 前缀匹配名称 / 英文名 / 任一别名
	if strings.HasPrefix(nameLow, qLow) || (nameENLow != "" && strings.HasPrefix(nameENLow, qLow)) ||
		(qNorm != "" && (strings.HasPrefix(nameNorm, qNorm) || (nameENNorm != "" && strings.HasPrefix(nameENNorm, qNorm)))) {
		return 300
	}
	for _, a := range aliasParts {
		aLow := strings.ToLower(strings.TrimSpace(a))
		if aLow == "" {
			continue
		}
		if strings.HasPrefix(aLow, qLow) || (qNorm != "" && strings.HasPrefix(normalizeSearchKey(aLow), qNorm)) {
			return 280
		}
	}

	// Tier 2: 子串匹配名称 / 英文名 / 别名（含去空格去符号模糊匹配）
	if strings.Contains(nameLow, qLow) || (nameENLow != "" && strings.Contains(nameENLow, qLow)) ||
		(qNorm != "" && (strings.Contains(nameNorm, qNorm) || (nameENNorm != "" && strings.Contains(nameENNorm, qNorm)))) {
		return 220
	}
	aliasesLow := strings.ToLower(g.Aliases)
	if strings.Contains(aliasesLow, qLow) || (qNorm != "" && strings.Contains(normalizeSearchKey(aliasesLow), qNorm)) {
		return 190
	}

	// Tier 1: 快捷标签 / 平台 / 父游戏名 / 多词 AND 匹配
	quickLow := strings.ToLower(g.QuickTags)
	platLow := strings.ToLower(g.Platforms)
	parentLow := ""
	if g.Parent != nil {
		parentLow = strings.ToLower(g.Parent.Name + " " + g.Parent.NameEN + " " + g.Parent.Aliases)
	}
	if strings.Contains(quickLow, qLow) || strings.Contains(platLow, qLow) || strings.Contains(parentLow, qLow) {
		return 130
	}

	tokens := strings.Fields(qLow)
	if len(tokens) > 1 {
		haystack := nameLow + " " + nameENLow + " " + aliasesLow + " " + quickLow + " " + platLow + " " + parentLow
		haystackNorm := normalizeSearchKey(haystack)
		allHit := true
		for _, tok := range tokens {
			tNorm := normalizeSearchKey(tok)
			if !strings.Contains(haystack, tok) && (tNorm == "" || !strings.Contains(haystackNorm, tNorm)) {
				allHit = false
				break
			}
		}
		if allHit {
			return 150
		}
	}

	return 0
}

func (s *Server) loadGameUsageRecency(pubUserID string) (map[uint]gameUsageStat, map[uint]gameUsageStat) {
	type usageRow struct {
		GameID   uint   `gorm:"column:game_id"`
		LastUsed string `gorm:"column:last_used"`
		UseCount int64  `gorm:"column:use_count"`
	}

	globalStats := make(map[uint]gameUsageStat)
	var rows []usageRow
	s.db.Model(&model.Segment{}).
		Select("game_id, MAX(created_at) AS last_used, COUNT(*) AS use_count").
		Where("shadow_hidden = ?", false).
		Group("game_id").
		Scan(&rows)
	for _, r := range rows {
		globalStats[r.GameID] = gameUsageStat{
			LastUsedMs: parseSQLTimestampMs(r.LastUsed),
			UseCount:   r.UseCount,
		}
	}

	userStats := make(map[uint]gameUsageStat)
	if pubUserID != "" {
		var urows []usageRow
		s.db.Model(&model.Segment{}).
			Select("game_id, MAX(created_at) AS last_used, COUNT(*) AS use_count").
			Where("shadow_hidden = ? AND submitter_id = ?", false, pubUserID).
			Group("game_id").
			Scan(&urows)
		for _, r := range urows {
			userStats[r.GameID] = gameUsageStat{
				LastUsedMs: parseSQLTimestampMs(r.LastUsed),
				UseCount:   r.UseCount,
			}
		}
	}
	return globalStats, userStats
}

func (s *Server) handleSearchGames(c *gin.Context) {
	q := strings.TrimSpace(c.Query("q"))
	platform := strings.TrimSpace(c.Query("platform"))
	platformLower := strings.ToLower(platform)
	if platformLower == "all" {
		platform = ""
		platformLower = ""
	}
	includeSteam := c.DefaultQuery("steam", "true") == "true"
	includeExternal := c.DefaultQuery("external", "true") == "true"
	shouldQuerySteam := includeSteam && q != "" && (platformLower == "" || platformLower == "steam")
	shouldQueryModrinth := includeExternal && ((platformLower == "minecraft") || (q != "" && platformLower == ""))
	shouldQueryBangumi := includeExternal && platformLower != "steam" && platformLower != "minecraft" && (q != "" || platformLower != "")
	localOnlySearch := !shouldQuerySteam && !shouldQueryModrinth && !shouldQueryBangumi

	pubUserID := s.extractPublicUserID(c)
	searchCacheKey := ""
	if localOnlySearch {
		setPublicEdgeCache(c, 30)
		searchCacheKey = "games_search:" + pubUserID + ":" + c.Request.URL.RawQuery
		if s.respCache.ServeJSON(c, searchCacheKey) {
			return
		}
	}

	parentIDStr := strings.TrimSpace(c.Query("parent_id"))
	var filterParentID uint64
	if parentIDStr != "" {
		if pid, err := strconv.ParseUint(parentIDStr, 10, 64); err == nil && pid > 0 {
			filterParentID = pid
		}
	}

	limit := 60
	if q == "" {
		limit = 80
	}
	if limStr := strings.TrimSpace(c.Query("limit")); limStr != "" {
		if v, err := strconv.Atoi(limStr); err == nil && v > 0 {
			if v > 500 {
				v = 500
			}
			limit = v
		}
	}

	var allGames []model.Game
	s.db.Model(&model.Game{}).Preload("Parent").Find(&allGames)

	globalUsage, userUsage := s.loadGameUsageRecency(pubUserID)

	appID := extractSteamAppID(q)

	type scoredLocal struct {
		game      model.Game
		score     int
		myLast    int64
		glLast    int64
		glCount   int64
		updatedMs int64
	}

	scored := make([]scoredLocal, 0, len(allGames))
	existingAppIDs := make(map[int64]bool, len(allGames))
	existingBgmIDs := make(map[int]bool, len(allGames))
	existingNames := make(map[string]bool, len(allGames))
	parentCatalog := make([]model.Game, 0, 20)

	for _, g := range allGames {
		if g.SteamAppID != nil {
			existingAppIDs[*g.SteamAppID] = true
		}
		if g.BangumiID != nil {
			existingBgmIDs[*g.BangumiID] = true
		}
		existingNames[strings.ToLower(strings.TrimSpace(g.Name))] = true

		if g.ParentID == nil && g.Type != model.GameTypeCategory {
			parentCatalog = append(parentCatalog, g)
		}

		if filterParentID > 0 && (g.ParentID == nil || uint64(*g.ParentID) != filterParentID) {
			continue
		}
		if !matchLocalGamePlatform(g, platformLower) {
			continue
		}
		sc := matchLocalGameScore(g, q, appID)
		if sc <= 0 {
			continue
		}
		gl := globalUsage[g.ID]
		us := userUsage[g.ID]
		scored = append(scored, scoredLocal{
			game:      g,
			score:     sc,
			myLast:    us.LastUsedMs,
			glLast:    gl.LastUsedMs,
			glCount:   gl.UseCount,
			updatedMs: g.UpdatedAt.UnixMilli(),
		})
	}

	// 本地结果排序：搜索相关度 > 当前用户最近使用 > 全站最近使用 > 使用频次 > 新入库时间 > 父级优先 > ID
	sort.Slice(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		if scored[i].myLast != scored[j].myLast {
			return scored[i].myLast > scored[j].myLast
		}
		if scored[i].glLast != scored[j].glLast {
			return scored[i].glLast > scored[j].glLast
		}
		if scored[i].glCount != scored[j].glCount {
			return scored[i].glCount > scored[j].glCount
		}
		if scored[i].updatedMs != scored[j].updatedMs {
			return scored[i].updatedMs > scored[j].updatedMs
		}
		iParent := scored[i].game.ParentID == nil
		jParent := scored[j].game.ParentID == nil
		if iParent != jParent {
			return iParent
		}
		return scored[i].game.ID < scored[j].game.ID
	})

	localCount := len(scored)
	if localCount > limit {
		localCount = limit
	}
	local := make([]model.Game, 0, localCount)
	for i := 0; i < localCount; i++ {
		local = append(local, scored[i].game)
	}

	// 同时返回按最近使用排序的 recent_ids（用户个人最近使用优先，其次全站最近使用）
	type recentCandidate struct {
		id     uint
		myLast int64
		glLast int64
	}
	recentPool := make([]recentCandidate, 0, len(globalUsage))
	for _, g := range allGames {
		us := userUsage[g.ID]
		gl := globalUsage[g.ID]
		if us.LastUsedMs > 0 || gl.LastUsedMs > 0 {
			recentPool = append(recentPool, recentCandidate{
				id:     g.ID,
				myLast: us.LastUsedMs,
				glLast: gl.LastUsedMs,
			})
		}
	}
	sort.Slice(recentPool, func(i, j int) bool {
		if recentPool[i].myLast != recentPool[j].myLast {
			return recentPool[i].myLast > recentPool[j].myLast
		}
		if recentPool[i].glLast != recentPool[j].glLast {
			return recentPool[i].glLast > recentPool[j].glLast
		}
		return recentPool[i].id < recentPool[j].id
	})
	recentLimit := len(recentPool)
	if recentLimit > 24 {
		recentLimit = 24
	}
	recentIDs := make([]uint, 0, recentLimit)
	for i := 0; i < recentLimit; i++ {
		recentIDs = append(recentIDs, recentPool[i].id)
	}

	// 顶级父游戏目录排序（非 Steam 优先如 Minecraft / 英雄联盟，再按使用频次与 ID）
	sort.Slice(parentCatalog, func(i, j int) bool {
		iNonSteam := parentCatalog[i].Type == model.GameTypeNonSteam
		jNonSteam := parentCatalog[j].Type == model.GameTypeNonSteam
		if iNonSteam != jNonSteam {
			return iNonSteam
		}
		if globalUsage[parentCatalog[i].ID].UseCount != globalUsage[parentCatalog[j].ID].UseCount {
			return globalUsage[parentCatalog[i].ID].UseCount > globalUsage[parentCatalog[j].ID].UseCount
		}
		return parentCatalog[i].ID < parentCatalog[j].ID
	})
	if len(parentCatalog) > 20 {
		parentCatalog = parentCatalog[:20]
	}

	var (
		steamCandidates    []steam.SearchResultItem
		bangumiCandidates  []steam.BangumiGameCandidate
		modrinthCandidates []steam.ModrinthModpackCandidate
		wg                 sync.WaitGroup
	)

	if shouldQuerySteam {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if appID > 0 && !existingAppIDs[appID] {
				if details, err := s.steam.GetAppDetails(c.Request.Context(), appID); err == nil {
					steamCandidates = append(steamCandidates, steam.SearchResultItem{
						AppID:       details.AppID,
						Name:        details.Name,
						HeaderImage: details.HeaderImage,
					})
				}
			} else if items, err := s.steam.SearchStore(c.Request.Context(), q); err == nil {
				for _, it := range items {
					if !existingAppIDs[it.AppID] {
						steamCandidates = append(steamCandidates, it)
					}
				}
			}
		}()
	}

	if shouldQueryBangumi {
		wg.Add(1)
		go func() {
			defer wg.Done()
			items := s.steam.SearchBangumiGames(c.Request.Context(), q, platform)
			for _, it := range items {
				if existingBgmIDs[it.BangumiID] {
					continue
				}
				if platformLower == "" && existingNames[strings.ToLower(strings.TrimSpace(it.Name))] {
					continue
				}
				bangumiCandidates = append(bangumiCandidates, it)
			}
		}()
	}

	if shouldQueryModrinth {
		wg.Add(1)
		go func() {
			defer wg.Done()
			modrinthCandidates = s.steam.SearchModrinthModpacks(c.Request.Context(), q, platformLower == "minecraft")
		}()
	}

	wg.Wait()

	resp := gin.H{
		"local":      local,
		"parents":    parentCatalog,
		"recent_ids": recentIDs,
		"steam":      steamCandidates,
		"bangumi":    bangumiCandidates,
		"modrinth":   modrinthCandidates,
	}
	if localOnlySearch && searchCacheKey != "" {
		if raw, err := json.Marshal(resp); err == nil {
			s.respCache.SetAndServeJSON(c, searchCacheKey, raw, 30*time.Second)
			return
		}
	}
	c.JSON(http.StatusOK, resp)
}

func (s *Server) handleEnsureSteamGame(c *gin.Context) {
	var req struct {
		AppID        int64  `json:"appid" binding:"required"`
		FallbackName string `json:"fallback_name"`
		NameEN       string `json:"name_en"`
		HeaderImage  string `json:"header_image"`
		Genres       string `json:"genres"`
		ReleaseDate  string `json:"release_date"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.AppID <= 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid steam appid"})
		return
	}

	var existing model.Game
	if err := s.db.Preload("Parent").Where("steam_app_id = ?", req.AppID).First(&existing).Error; err == nil {
		c.JSON(http.StatusOK, existing)
		return
	}

	fallback := strings.TrimSpace(req.FallbackName)
	headerImg := strings.TrimSpace(req.HeaderImage)
	if headerImg == "" {
		headerImg = steam.HeaderURL(req.AppID)
	}
	game := model.Game{
		Type:        model.GameTypeSteam,
		SteamAppID:  &req.AppID,
		Platforms:   "Steam",
		Name:        fallback,
		NameEN:      strings.TrimSpace(req.NameEN),
		Aliases:     strings.TrimSpace(req.NameEN),
		HeaderImage: headerImg,
		Genres:      strings.TrimSpace(req.Genres),
		ReleaseDate: strings.TrimSpace(req.ReleaseDate),
		Color:       pickColorByID(req.AppID),
	}

	if details, err := s.steam.GetAppDetails(c.Request.Context(), req.AppID); err == nil {
		if details.Name != "" {
			if fallback != "" && fallback != details.Name && hasHan(fallback) && !hasHan(details.Name) {
				cnClean := strings.TrimSpace(strings.Split(fallback, "(")[0])
				game.Name = cnClean
				game.NameEN = details.Name
				game.Aliases = details.Name
			} else {
				game.Name = details.Name
				if details.NameEN != "" && details.NameEN != details.Name {
					game.NameEN = details.NameEN
					game.Aliases = details.NameEN
				}
			}
		}
		if details.HeaderImage != "" {
			game.HeaderImage = details.HeaderImage
		}
		if len(details.Genres) > 0 {
			game.Genres = strings.Join(details.Genres, ",")
		}
		if details.ReleaseDate != "" {
			game.ReleaseDate = details.ReleaseDate
		}
	}

	if game.Name == "" {
		game.Name = fmt.Sprintf("Steam App %d", req.AppID)
	}

	if err := s.db.Create(&game).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if localPath := s.localizeGameCover(c.Request.Context(), game.ID, game.HeaderImage); localPath != "" && localPath != game.HeaderImage {
		game.HeaderImage = localPath
		_ = s.db.Model(&game).Update("header_image", localPath).Error
	}
	c.JSON(http.StatusOK, game)
}

func hasHan(str string) bool {
	for _, r := range str {
		if r >= 0x4e00 && r <= 0x9fff {
			return true
		}
	}
	return false
}

func (s *Server) handleCreateCustomGame(c *gin.Context) {
	var req struct {
		Name        string `json:"name" binding:"required"`
		NameEN      string `json:"name_en"`
		Aliases     string `json:"aliases"`
		Genres      string `json:"genres"`
		Platforms   string `json:"platforms"`    // 逗号分隔所属主机/平台（如 Switch,PSV,Xbox,PS5,PS4,PSP,3DS,GBA,PC,手游）
		BangumiID   *int   `json:"bangumi_id"`   // 可选 Bangumi 游戏库 ID（用于防重复入库）
		ReleaseDate string `json:"release_date"` // 可选发售日期
		HeaderImage string `json:"header_image"`
		ParentID    *uint  `json:"parent_id"`
		SubKind     string `json:"sub_kind"`   // modpack | spinoff | event
		QuickTags   string `json:"quick_tags"` // 逗号分隔快捷模式标签
		Color       string `json:"color"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "游戏名称不能为空"})
		return
	}

	// 第 5 层防捣乱：Lv.0 新手允许从 Steam / Bangumi / Modrinth 权威库入库（带 bangumi_id 或 parent_id 整合包），
	// 但禁止随意自建无来源的自定义游戏名（绑定漫游账号升 Lv.1 或管理员后即可放开）
	if !s.isAdmin(c) && (req.BangumiID == nil || *req.BangumiID == 0) && req.ParentID == nil {
		pubUserID := s.extractPublicUserID(c)
		if pubUserID != "" {
			var contrib model.Contributor
			if s.db.Where("user_id = ?", pubUserID).First(&contrib).Error != nil || contrib.TrustLevel < model.TrustRegular {
				c.JSON(http.StatusForbidden, gin.H{
					"error": "新手身份（Lv.0）请优先从 Steam / 主机库 / MC 整合包权威检索选择游戏；在右上角「贡献者身份」绑定跨设备账号晋升 Lv.1 后即可自由新建自定义游戏",
				})
				return
			}
		}
	}

	name := strings.TrimSpace(req.Name)
	platformsClean := normalizePlatformsCSV(req.Platforms)

	var existing model.Game
	found := false
	if req.BangumiID != nil && *req.BangumiID > 0 {
		if err := s.db.Preload("Parent").Where("bangumi_id = ?", *req.BangumiID).First(&existing).Error; err == nil {
			found = true
		}
	}
	if !found {
		q := s.db.Preload("Parent").Where("name = ?", name)
		if req.ParentID != nil && *req.ParentID > 0 {
			q = q.Where("parent_id = ?", *req.ParentID)
		}
		if err := q.First(&existing).Error; err == nil {
			found = true
		}
	}
	if found {
		// 若已存在但本次补充了新的主机平台或封面/发售日，自动合并补齐
		updates := map[string]any{}
		if platformsClean != "" {
			merged := mergePlatformsCSV(existing.Platforms, platformsClean)
			if merged != existing.Platforms {
				updates["platforms"] = merged
				existing.Platforms = merged
			}
		}
		if existing.HeaderImage == "" && strings.TrimSpace(req.HeaderImage) != "" {
			localized := s.localizeGameCover(c.Request.Context(), existing.ID, strings.TrimSpace(req.HeaderImage))
			updates["header_image"] = localized
			existing.HeaderImage = localized
		}
		if existing.ReleaseDate == "" && strings.TrimSpace(req.ReleaseDate) != "" {
			updates["release_date"] = strings.TrimSpace(req.ReleaseDate)
			existing.ReleaseDate = strings.TrimSpace(req.ReleaseDate)
		}
		if existing.BangumiID == nil && req.BangumiID != nil && *req.BangumiID > 0 {
			updates["bangumi_id"] = req.BangumiID
			existing.BangumiID = req.BangumiID
		}
		if len(updates) > 0 {
			_ = s.db.Model(&existing).Updates(updates).Error
		}
		c.JSON(http.StatusOK, existing)
		return
	}

	var parentGame *model.Game
	if req.ParentID != nil && *req.ParentID > 0 {
		var p model.Game
		if err := s.db.First(&p, *req.ParentID).Error; err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "指定的父游戏不存在"})
			return
		}
		parentGame = &p
	}

	headerImg := strings.TrimSpace(req.HeaderImage)
	if headerImg == "" && parentGame != nil && parentGame.HeaderImage != "" {
		headerImg = parentGame.HeaderImage
	}

	color := strings.TrimSpace(req.Color)
	if color == "" {
		if parentGame != nil && parentGame.Color != "" {
			color = parentGame.Color
		} else {
			color = pickColorByPlatform(platformsClean)
		}
	}

	subKind := strings.TrimSpace(req.SubKind)
	if parentGame != nil && subKind == "" {
		subKind = model.SubKindModpack
	}

	genres := normalizeGenresCSV(req.Genres)
	if genres == "" && parentGame != nil {
		if subKind == model.SubKindModpack {
			genres = parentGame.Name + " 整合包"
		} else {
			genres = parentGame.Genres
		}
	}

	if platformsClean == "" && parentGame != nil {
		platformsClean = parentGame.Platforms
	}

	nameEN := strings.TrimSpace(req.NameEN)
	releaseDate := strings.TrimSpace(req.ReleaseDate)
	bgmID := req.BangumiID

	// 源头防缺封面：非子项目且未传封面时，优先按 bangumi_id 精确拉取，否则仅当标题完全精确命中 Bangumi 时自动补全封面与基础元数据
	if parentGame == nil && (headerImg == "" || (bgmID != nil && *bgmID > 0 && (platformsClean == "" || genres == "" || releaseDate == ""))) {
		var cand *steam.BangumiGameCandidate
		if bgmID != nil && *bgmID > 0 {
			if detailed, err := s.steam.GetBangumiSubject(c.Request.Context(), *bgmID); err == nil {
				cand = detailed
			}
		} else if s.steam != nil {
			if hit := s.findExactBangumiCandidate(c.Request.Context(), name, nameEN); hit != nil {
				cand = hit
				if detailed, err := s.steam.GetBangumiSubject(c.Request.Context(), hit.BangumiID); err == nil && detailed != nil {
					cand = detailed
				}
			}
		}
		if cand != nil {
			if bgmID == nil && cand.BangumiID > 0 {
				idCopy := cand.BangumiID
				bgmID = &idCopy
			}
			if headerImg == "" && cand.HeaderImage != "" {
				headerImg = cand.HeaderImage
			}
			if nameEN == "" && cand.NameEN != "" {
				nameEN = cand.NameEN
			}
			if releaseDate == "" && cand.ReleaseDate != "" {
				releaseDate = cand.ReleaseDate
			}
			if platformsClean == "" && len(cand.Platforms) > 0 {
				platformsClean = normalizePlatformsCSV(strings.Join(cand.Platforms, ","))
			}
			if genres == "" && len(cand.Genres) > 0 {
				genres = normalizeGenresCSV(strings.Join(cand.Genres, ","))
			}
		}
	}

	game := model.Game{
		Type:        model.GameTypeNonSteam,
		ParentID:    req.ParentID,
		SubKind:     subKind,
		QuickTags:   strings.TrimSpace(req.QuickTags),
		Platforms:   platformsClean,
		BangumiID:   bgmID,
		Name:        name,
		NameEN:      nameEN,
		Aliases:     mergeAliasesCSV(req.Aliases),
		Genres:      genres,
		ReleaseDate: releaseDate,
		HeaderImage: headerImg,
		Color:       color,
	}
	if err := s.db.Create(&game).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if localPath := s.localizeGameCover(c.Request.Context(), game.ID, game.HeaderImage); localPath != "" && localPath != game.HeaderImage {
		game.HeaderImage = localPath
		_ = s.db.Model(&game).Update("header_image", localPath).Error
	}
	game.Parent = parentGame
	c.JSON(http.StatusOK, game)
}

type gameAppearanceDTO struct {
	SegmentUUID   string                        `json:"segment_uuid"`
	SessionID     uint                          `json:"session_id"`
	StreamDate    string                        `json:"stream_date"`
	SessionTitle  string                        `json:"session_title"`
	HasOfficial   bool                          `json:"has_official"`
	HasThirdParty bool                          `json:"has_third_party"`
	GameID        uint                          `json:"game_id"`
	GameName      string                        `json:"game_name"`
	SubKind       string                        `json:"sub_kind,omitempty"`
	SubTag        string                        `json:"sub_tag,omitempty"`
	StartTime     float64                       `json:"start_time"` // 场次时间轴秒数
	EndTime       float64                       `json:"end_time"`
	Note          string                        `json:"note"`
	Score         int                           `json:"score"`
	Locked        bool                          `json:"locked"`
	IsAI          bool                          `json:"is_ai,omitempty"`
	IsAIDraft     bool                          `json:"is_ai_draft,omitempty"`
	PrimaryBVID   string                        `json:"primary_bvid"`
	Sources       []service.VideoJumpProjection `json:"sources"` // 自动对齐映射后的全部可用空降源（官方 + 第三方，或仅第三方）
	Feedbacks     []PublicFeedbackDTO           `json:"feedbacks,omitempty"`
	CreatedAt     time.Time                     `json:"created_at"`
}

// handleGetGameDetail 游戏详情页：
// - 若当前是父游戏（如 Minecraft / 英雄联盟），聚合自身 + 旗下全部子整合包/衍生模式的直播记录，并返回 children 与 sub_tags 供详情页二次筛选！
// - 将场次片段结合每个视频源的 OffsetSec 与多P时长自动换算为精准空降链接（规范 /?p=&t= 格式）
func (s *Server) handleGetGameDetail(c *gin.Context) {
	gameID, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid game id"})
		return
	}

	setPublicEdgeCache(c, 30)
	cacheKey := "game_detail:" + strconv.FormatUint(gameID, 10)
	if s.respCache.ServeJSON(c, cacheKey) {
		return
	}

	var game model.Game
	if err := s.db.Preload("Parent").First(&game, gameID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "未找到该游戏"})
		return
	}

	var childGames []model.Game
	s.db.Where("parent_id = ?", game.ID).Order("id ASC").Find(&childGames)

	targetGameIDs := make([]uint, 0, 1+len(childGames))
	targetSet := make(map[uint]model.Game, 1+len(childGames))
	targetGameIDs = append(targetGameIDs, game.ID)
	targetSet[game.ID] = game
	for _, ch := range childGames {
		targetGameIDs = append(targetGameIDs, ch.ID)
		targetSet[ch.ID] = ch
	}

	var allGamesForAI []model.Game
	s.db.Find(&allGamesForAI)
	pendingAIDrafts, adoptedAISegUUIDs := s.loadGalleryAIDrafts(allGamesForAI)

	var sessionIDs []uint
	s.db.Model(&model.Segment{}).Where("game_id IN ?", targetGameIDs).Distinct("session_id").Pluck("session_id", &sessionIDs)

	sidSeen := make(map[uint]bool, len(sessionIDs))
	for _, sid := range sessionIDs {
		sidSeen[sid] = true
	}
	var matchingDrafts []galleryAIDraftEntry
	for _, entry := range pendingAIDrafts {
		if _, ok := targetSet[entry.GameID]; ok {
			matchingDrafts = append(matchingDrafts, entry)
			if !sidSeen[entry.SessionID] {
				sidSeen[entry.SessionID] = true
				sessionIDs = append(sessionIDs, entry.SessionID)
			}
		}
	}

	var sessions []model.StreamSession
	if len(sessionIDs) > 0 {
		s.db.Preload("Videos.Parts").Where("id IN ?", sessionIDs).Find(&sessions)
	}
	sessMap := make(map[uint]model.StreamSession, len(sessions))
	for i := range sessions {
		enrichSessionSummary(&sessions[i], 0)
		sessMap[sessions[i].ID] = sessions[i]
	}

	type childAgg struct {
		totalSec   float64
		sessionSet map[uint]struct{}
		segCnt     int
		lastDate   string
	}
	childStats := make(map[uint]*childAgg)
	subTagCounts := make(map[string]int)
	sessionHumanSegs := make(map[uint][]model.Segment)

	appearances := make([]gameAppearanceDTO, 0)
	for _, sid := range sessionIDs {
		sess, exists := sessMap[sid]
		if !exists {
			continue
		}
		adopted, err := s.consensus.GetSegmentsForSession(sid, true)
		if err != nil {
			continue
		}
		if len(adopted) > 0 {
			sessionHumanSegs[sid] = adopted
		}
		for _, seg := range adopted {
			matchedGame, ok := targetSet[seg.GameID]
			if !ok {
				continue
			}

			if seg.SubTag != "" {
				subTagCounts[seg.SubTag]++
			}
			if seg.GameID != game.ID {
				st, exists := childStats[seg.GameID]
				if !exists {
					st = &childAgg{sessionSet: make(map[uint]struct{})}
					childStats[seg.GameID] = st
				}
				if dur := seg.EndTime - seg.StartTime; dur > 0 {
					st.totalSec += dur
				}
				st.segCnt++
				st.sessionSet[sid] = struct{}{}
				if sess.StreamDate > st.lastDate {
					st.lastDate = sess.StreamDate
				}
			}

			sources := make([]service.VideoJumpProjection, 0, len(sess.Videos))
			primaryBV := seg.BVID
			for _, vid := range sess.Videos {
				if primaryBV == "" {
					primaryBV = vid.BVID
				}
				if proj, ok := service.ProjectSegmentToVideo(seg, vid); ok {
					// 使用规范的 /video/BVxxx/?p=N&t=S 路径格式，配合前端 no-referrer 彻底杜绝 B站 selfDef.errorpage 跳转拦截
					proj.JumpURL = fmt.Sprintf("https://www.bilibili.com/video/%s/?p=%d&t=%d", proj.BVID, proj.Page, proj.LocalStart)
					sources = append(sources, *proj)
				}
			}
			service.SortJumpProjections(sources)
			if len(sources) > 0 {
				primaryBV = sources[0].BVID
			}

			appearances = append(appearances, gameAppearanceDTO{
				SegmentUUID:   seg.UUID,
				SessionID:     sess.ID,
				StreamDate:    sess.StreamDate,
				SessionTitle:  sess.Title,
				HasOfficial:   sess.HasOfficial,
				HasThirdParty: sess.HasThirdParty,
				GameID:        matchedGame.ID,
				GameName:      matchedGame.Name,
				SubKind:       matchedGame.SubKind,
				SubTag:        seg.SubTag,
				StartTime:     seg.StartTime,
				EndTime:       seg.EndTime,
				Note:          seg.Note,
				Score:         seg.Score,
				Locked:        seg.Locked,
				IsAI:          adoptedAISegUUIDs[seg.UUID] || strings.Contains(seg.Note, "AI"),
				PrimaryBVID:   primaryBV,
				Sources:       sources,
				CreatedAt:     seg.CreatedAt,
			})
		}
	}

	// 将尚未手动采纳的 AI 草稿同样投影为可点击空降的多源条目（仅隐藏与同场已采纳人工片段重叠 ≥ 35% 的时段）
	for _, entry := range matchingDrafts {
		if aiDraftOverlapsHuman(entry.Draft.StartTime, entry.Draft.EndTime, sessionHumanSegs[entry.SessionID]) {
			continue
		}
		sess, exists := sessMap[entry.SessionID]
		if !exists {
			continue
		}
		matchedGame, ok := targetSet[entry.GameID]
		if !ok {
			continue
		}
		if entry.Draft.SubTag != "" {
			subTagCounts[entry.Draft.SubTag]++
		}
		if entry.GameID != game.ID {
			st, exists := childStats[entry.GameID]
			if !exists {
				st = &childAgg{sessionSet: make(map[uint]struct{})}
				childStats[entry.GameID] = st
			}
			if dur := entry.Draft.EndTime - entry.Draft.StartTime; dur > 0 {
				st.totalSec += dur
			}
			st.segCnt++
			st.sessionSet[entry.SessionID] = struct{}{}
			if sess.StreamDate > st.lastDate {
				st.lastDate = sess.StreamDate
			}
		}

		pseudoSeg := model.Segment{
			SessionID: entry.SessionID,
			BVID:      entry.BVID,
			StartTime: entry.Draft.StartTime,
			EndTime:   entry.Draft.EndTime,
			GameID:    entry.GameID,
			SubTag:    entry.Draft.SubTag,
			Note:      entry.Draft.Note,
		}
		sources := make([]service.VideoJumpProjection, 0, len(sess.Videos))
		primaryBV := entry.BVID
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
		if len(sources) > 0 {
			primaryBV = sources[0].BVID
		}

		noteText := strings.TrimSpace(entry.Draft.Note)
		appearances = append(appearances, gameAppearanceDTO{
			SegmentUUID:   "ai-draft-" + entry.Draft.ID,
			SessionID:     sess.ID,
			StreamDate:    sess.StreamDate,
			SessionTitle:  sess.Title,
			HasOfficial:   sess.HasOfficial,
			HasThirdParty: sess.HasThirdParty,
			GameID:        matchedGame.ID,
			GameName:      matchedGame.Name,
			SubKind:       matchedGame.SubKind,
			SubTag:        entry.Draft.SubTag,
			StartTime:     entry.Draft.StartTime,
			EndTime:       entry.Draft.EndTime,
			Note:          noteText,
			Score:         0,
			Locked:        false,
			IsAI:          true,
			IsAIDraft:     true,
			PrimaryBVID:   primaryBV,
			Sources:       sources,
			CreatedAt:     entry.JobCreated,
		})
	}

	sort.Slice(appearances, func(i, j int) bool {
		if appearances[i].StreamDate != appearances[j].StreamDate {
			return appearances[i].StreamDate > appearances[j].StreamDate
		}
		return appearances[i].StartTime < appearances[j].StartTime
	})

	// 批量挂载每条场次切片的公开纠错反馈（零 N+1 查询，人工切片与 AI 识别草稿统一支持）
	if len(appearances) > 0 {
		uuids := make([]string, 0, len(appearances))
		for _, ap := range appearances {
			if ap.SegmentUUID != "" {
				uuids = append(uuids, ap.SegmentUUID)
			}
		}
		fbMap := s.loadPublicFeedbacksBySegments(uuids)
		for i := range appearances {
			if list := fbMap[appearances[i].SegmentUUID]; len(list) > 0 {
				appearances[i].Feedbacks = list
			}
		}
	}

	childrenBriefs := make([]gameChildBrief, 0, len(childGames))
	for _, ch := range childGames {
		b := gameChildBrief{
			ID:          ch.ID,
			Name:        ch.Name,
			NameEN:      ch.NameEN,
			SubKind:     ch.SubKind,
			HeaderImage: ch.HeaderImage,
			Color:       ch.Color,
		}
		if st := childStats[ch.ID]; st != nil {
			b.TotalDurationSec = st.totalSec
			b.SessionCount = len(st.sessionSet)
			b.SegmentCount = st.segCnt
			b.LastStreamDate = st.lastDate
		}
		childrenBriefs = append(childrenBriefs, b)
	}

	type subTagStat struct {
		Tag   string `json:"tag"`
		Count int    `json:"count"`
	}
	subTags := make([]subTagStat, 0, len(subTagCounts))
	for tag, cnt := range subTagCounts {
		subTags = append(subTags, subTagStat{Tag: tag, Count: cnt})
	}
	sort.Slice(subTags, func(i, j int) bool {
		if subTags[i].Count != subTags[j].Count {
			return subTags[i].Count > subTags[j].Count
		}
		return subTags[i].Tag < subTags[j].Tag
	})

	resp := gin.H{
		"game":        game,
		"children":    childrenBriefs,
		"sub_tags":    subTags,
		"appearances": appearances,
	}
	if raw, err := json.Marshal(resp); err == nil {
		s.respCache.SetAndServeJSON(c, cacheKey, raw, 30*time.Second)
		return
	}
	c.JSON(http.StatusOK, resp)
}

func extractSteamAppID(q string) int64 {
	trimmed := strings.TrimSpace(q)
	if id, err := strconv.ParseInt(trimmed, 10, 64); err == nil && id > 10 {
		return id
	}
	lower := strings.ToLower(trimmed)
	for _, marker := range []string{"store.steampowered.com/app/", "steamdb.info/app/"} {
		if idx := strings.Index(lower, marker); idx >= 0 {
			rest := trimmed[idx+len(marker):]
			parts := strings.Split(rest, "/")
			numStr := strings.Split(parts[0], "?")[0]
			if id, err := strconv.ParseInt(strings.TrimSpace(numStr), 10, 64); err == nil && id > 0 {
				return id
			}
		}
	}
	// 支持如 "SteamID 2918500" / "appid:2918500" / "Steam 2918500"
	for _, prefix := range []string{"steamid", "steam_id", "appid", "app_id", "steam"} {
		if strings.HasPrefix(lower, prefix) {
			rest := strings.TrimLeft(trimmed[len(prefix):], " :：#=")
			if id, err := strconv.ParseInt(strings.TrimSpace(rest), 10, 64); err == nil && id > 10 {
				return id
			}
		}
	}
	return 0
}

func pickColorByID(id int64) string {
	palette := []string{
		"#3b82f6", "#ec4899", "#8b5cf6", "#06b6d4",
		"#f97316", "#eab308", "#14b8a6", "#ef4444",
	}
	return palette[int(id)%len(palette)]
}

func gameHasPlatform(csv, targetLower string) bool {
	if csv == "" || targetLower == "" {
		return false
	}
	for _, p := range strings.Split(csv, ",") {
		pLow := strings.ToLower(strings.TrimSpace(p))
		if pLow == targetLower {
			return true
		}
		if targetLower == "playstation" && (pLow == "ps5" || pLow == "ps4" || pLow == "ps3" || pLow == "ps2" || pLow == "psv" || pLow == "psp") {
			return true
		}
		if targetLower == "nintendo_handheld" && (pLow == "3ds" || pLow == "nds" || pLow == "gba") {
			return true
		}
	}
	return false
}

func normalizePlatformsCSV(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	seen := make(map[string]bool)
	out := make([]string, 0, 6)
	for _, p := range strings.Split(raw, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		key := strings.ToLower(p)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, p)
	}
	return strings.Join(out, ",")
}

func mergePlatformsCSV(existing, incoming string) string {
	if existing == "" {
		return normalizePlatformsCSV(incoming)
	}
	if incoming == "" {
		return normalizePlatformsCSV(existing)
	}
	return normalizePlatformsCSV(existing + "," + incoming)
}

func pickColorByPlatform(platformsCSV string) string {
	low := strings.ToLower(platformsCSV)
	switch {
	case strings.Contains(low, "switch"):
		return "#e60012"
	case strings.Contains(low, "xbox"):
		return "#107c10"
	case strings.Contains(low, "psv") || strings.Contains(low, "ps5") || strings.Contains(low, "ps4") || strings.Contains(low, "psp"):
		return "#0070d1"
	case strings.Contains(low, "3ds") || strings.Contains(low, "nds") || strings.Contains(low, "gba"):
		return "#f97316"
	case strings.Contains(low, "手游"):
		return "#ec4899"
	default:
		return "#8b5cf6"
	}
}
