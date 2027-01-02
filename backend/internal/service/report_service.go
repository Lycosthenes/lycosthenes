package service

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"

	"gorm.io/gorm"
)

// GalleryAIDraftEntry represents a single pending AI draft segment resolved to a local Game ID.
type GalleryAIDraftEntry struct {
	SessionID  uint
	BVID       string
	JobCreated time.Time
	Draft      model.AIDraftSegment
	GameID     uint
}

// AIDraftOverlapsHuman reports whether an AI draft time range is already covered
// by adopted human segments in the same session (merged overlap >= 35% of draft duration).
func AIDraftOverlapsHuman(draftStart, draftEnd float64, adopted []model.Segment) bool {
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

// GalleryDraftSource 只解码任务一次。游戏名和别名由各调用方的目录解析，
// 避免结构化游戏列表与旧版目录互相覆盖匹配结果。
type GalleryDraftSource struct {
	pending []GalleryAIDraftEntry
	Adopted map[string]bool
}

func LoadGalleryDraftSource(db *gorm.DB) (*GalleryDraftSource, error) {
	adoptedUUIDs := make(map[string]bool)
	var jobs []model.AIAnalysisJob
	// 仅最近成功的任务贡献待审草稿，历史任务只需保留已采纳切片的来源标记。
	if err := db.Select("id,session_id,bvid,created_at,drafts_json").Scopes(LatestSuccessfulAIJobs).Order("id DESC").Find(&jobs).Error; err != nil || len(jobs) == 0 {
		return &GalleryDraftSource{Adopted: adoptedUUIDs}, err
	}
	var history []string
	if err := db.Model(&model.AIAnalysisJob{}).Where("status = ? AND drafts_json LIKE ?", AIJobStatusDone, `%"adopted_segment_uuid"%`).
		Where("id NOT IN (?)", db.Model(&model.AIAnalysisJob{}).Select("MAX(id)").Where("status = ?", AIJobStatusDone).Group("session_id")).
		Pluck("drafts_json", &history).Error; err != nil {
		return nil, err
	}
	for _, raw := range history {
		var links []struct {
			UUID string `json:"adopted_segment_uuid"`
		}
		if err := json.Unmarshal([]byte(raw), &links); err != nil {
			return nil, err
		}
		for _, link := range links {
			if link.UUID != "" {
				adoptedUUIDs[link.UUID] = true
			}
		}
	}

	var pending []GalleryAIDraftEntry
	for _, job := range jobs {
		var drafts []model.AIDraftSegment
		if job.DraftsJSON == "" {
			continue
		}
		if err := json.Unmarshal([]byte(job.DraftsJSON), &drafts); err != nil {
			return nil, fmt.Errorf("读取任务 #%d 草稿: %w", job.ID, err)
		}
		for _, d := range drafts {
			if d.AdoptedSegmentUUID != "" {
				adoptedUUIDs[d.AdoptedSegmentUUID] = true
			}
		}
		for _, d := range drafts {
			if !VisiblePendingDraft(d, nil) || d.EndTime <= d.StartTime+3 {
				continue
			}
			pending = append(pending, GalleryAIDraftEntry{
				SessionID: job.SessionID, BVID: job.BVID, JobCreated: job.CreatedAt, Draft: d,
			})
		}
	}
	return &GalleryDraftSource{pending: pending, Adopted: adoptedUUIDs}, nil
}

// Resolve 不修改原始草稿，保留最近任务优先的遍历顺序。
func (source *GalleryDraftSource) Resolve(allGames []model.Game) []GalleryAIDraftEntry {
	if len(source.pending) == 0 {
		return nil
	}
	steamToGameID := make(map[int64]uint, len(allGames))
	bgmToGameID := make(map[int]uint, len(allGames))
	modrinthToGameID := make(map[string]uint)
	nameToGameID := make(map[string]uint, len(allGames))
	for _, g := range allGames {
		if g.SteamAppID != nil && *g.SteamAppID > 0 {
			steamToGameID[*g.SteamAppID] = g.ID
		}
		if g.BangumiID != nil && *g.BangumiID > 0 {
			bgmToGameID[*g.BangumiID] = g.ID
		}
		if g.ModrinthID != nil {
			modrinthToGameID[*g.ModrinthID] = g.ID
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

	pending := make([]GalleryAIDraftEntry, 0, len(source.pending))
	for _, entry := range source.pending {
		d := entry.Draft
		var gid uint
		if d.MatchedGameID != nil && *d.MatchedGameID > 0 {
			gid = *d.MatchedGameID
		} else if d.SuggestedSteamAppID != nil && *d.SuggestedSteamAppID > 0 {
			gid = steamToGameID[*d.SuggestedSteamAppID]
		} else if d.SuggestedBangumiID != nil && *d.SuggestedBangumiID > 0 {
			gid = bgmToGameID[*d.SuggestedBangumiID]
		} else if d.SuggestedModrinthID != "" {
			gid = modrinthToGameID[d.SuggestedModrinthID]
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
		entry.GameID = gid
		pending = append(pending, entry)
	}
	return pending
}

func LoadGalleryAIDrafts(db *gorm.DB, allGames []model.Game) ([]GalleryAIDraftEntry, map[string]bool, error) {
	source, err := LoadGalleryDraftSource(db)
	if err != nil {
		return nil, nil, err
	}
	return source.Resolve(allGames), source.Adopted, nil
}

type ReportBucketDTO struct {
	Dur    int `json:"dur"`
	Sess   int `json:"sess"`
	Segs   int `json:"segs"`
	Months int `json:"months"`
}

type ReportGameDTO struct {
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
	Total         ReportBucketDTO            `json:"total"`
	Last30d       ReportBucketDTO            `json:"30d"`
	Last90d       ReportBucketDTO            `json:"90d"`
	Years         map[string]ReportBucketDTO `json:"years"`
	FirstDate     string                     `json:"first_date,omitempty"`
	LastDate      string                     `json:"last_date,omitempty"`
}

type ReportMarathonDTO struct {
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

type AnnualReportResponse struct {
	GeneratedAt    string              `json:"generated_at"`
	AnchorDate     string              `json:"anchor_date"`
	DefaultYear    string              `json:"default_year"`
	D30Start       string              `json:"d30_start"`
	D90Start       string              `json:"d90_start"`
	TotalSessions  int                 `json:"total_sessions"`
	YearlySessions map[string]int      `json:"yearly_sessions"`
	Years          []string            `json:"years"`
	Games          []ReportGameDTO     `json:"games"`
	Marathons      []ReportMarathonDTO `json:"marathons"`
}

type ContributorLeaderboardItem struct {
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

// ReportService aggregates annual report statistics and contributor leaderboards.
type ReportService struct {
	db        *gorm.DB
	consensus *ConsensusService
	now       func() time.Time
}

func NewReportService(db *gorm.DB, consensus *ConsensusService) *ReportService {
	return &ReportService{
		db:        db,
		consensus: consensus,
		now:       time.Now,
	}
}

// BuildAnnualReport computes the full annual report payload consistent with the home gallery metrics.
func (r *ReportService) BuildAnnualReport() (*AnnualReportResponse, error) {
	now := r.now()

	var allGames []model.Game
	if err := r.db.Find(&allGames).Error; err != nil {
		return nil, err
	}
	if err := model.LoadCatalog(r.db, allGames); err != nil {
		return nil, err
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
	if err := r.db.Preload("Videos.Parts", PreloadTimelineParts).Find(&sessions).Error; err != nil {
		return nil, err
	}
	coverage := make(map[uint]recordingCoverage, len(sessions))
	sessMap := make(map[uint]model.StreamSession, len(sessions))
	yearlySessions := make(map[string]int)
	anchorDate := ""
	for _, sess := range sessions {
		coverage[sess.ID] = coveredIntervals(sess.Videos)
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
		anchorDate = now.Format("2006-01-02")
	}
	anchorTime, err := time.Parse("2006-01-02", anchorDate)
	if err != nil {
		anchorTime = now
	}
	d30Start := anchorTime.AddDate(0, 0, -30).Format("2006-01-02")
	d90Start := anchorTime.AddDate(0, 0, -90).Format("2006-01-02")

	// 1. Collect all adopted human segments grouped by session.
	var segSessionIDs []uint
	if err := r.db.Model(&model.Segment{}).Distinct("session_id").Pluck("session_id", &segSessionIDs).Error; err != nil {
		return nil, err
	}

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
		adopted, err := r.consensus.GetSegmentsForSession(sid, true)
		if err != nil || len(adopted) == 0 {
			continue
		}
		adoptedBySession[sid] = adopted
		for _, seg := range adopted {
			g, exists := gameByID[seg.GameID]
			if !exists || g.Type == model.GameTypeCategory {
				continue
			}
			dur := coverage[sid].duration(seg.StartTime, seg.EndTime)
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

	// 2. Merge non-overlapping AI drafts.
	aiDrafts, _, err := LoadGalleryAIDrafts(r.db, allGames)
	if err != nil {
		return nil, err
	}
	for _, entry := range aiDrafts {
		sess, ok := sessMap[entry.SessionID]
		if !ok || len(sess.StreamDate) < 7 {
			continue
		}
		g, exists := gameByID[entry.GameID]
		if !exists || g.Type == model.GameTypeCategory {
			continue
		}
		if AIDraftOverlapsHuman(entry.Draft.StartTime, entry.Draft.EndTime, adoptedBySession[entry.SessionID]) {
			continue
		}
		dur := coverage[entry.SessionID].duration(entry.Draft.StartTime, entry.Draft.EndTime)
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

	// 3. Aggregate per-game total / 30d / 90d / yearly buckets and collect marathon candidates.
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
	toBucketDTO := func(b *bucketAgg) ReportBucketDTO {
		if b == nil {
			return ReportBucketDTO{}
		}
		return ReportBucketDTO{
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

	for _, rec := range records {
		ga, ok := gameAggs[rec.gameID]
		if !ok {
			ga = &gameAgg{
				total: newBucket(),
				d30:   newBucket(),
				d90:   newBucket(),
				years: make(map[string]*bucketAgg),
			}
			gameAggs[rec.gameID] = ga
		}
		ym := rec.streamDate[:7]
		yr := rec.streamDate[:4]
		addToBucket(ga.total, rec.sessionID, ym, rec.durationSec)
		if rec.streamDate >= d30Start {
			addToBucket(ga.d30, rec.sessionID, ym, rec.durationSec)
		}
		if rec.streamDate >= d90Start {
			addToBucket(ga.d90, rec.sessionID, ym, rec.durationSec)
		}
		yb, exists := ga.years[yr]
		if !exists {
			yb = newBucket()
			ga.years[yr] = yb
		}
		addToBucket(yb, rec.sessionID, ym, rec.durationSec)

		if ga.firstDate == "" || rec.streamDate < ga.firstDate {
			ga.firstDate = rec.streamDate
		}
		if ga.lastDate == "" || rec.streamDate > ga.lastDate {
			ga.lastDate = rec.streamDate
		}

		if rec.durationSec >= 3600 {
			marathonCandidates = append(marathonCandidates, rec)
		}
	}

	// 4. Select representative single-session marathon records and project Bilibili jump URLs.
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
	addMarathon := func(rec rawRecord) {
		k := marathonKey{sid: rec.sessionID, gid: rec.gameID, start: int(rec.startTime)}
		if pickedMap[k] {
			return
		}
		pickedMap[k] = true
		pickedMarathons = append(pickedMarathons, rec)
	}

	for i := 0; i < len(marathonCandidates) && i < 100; i++ {
		addMarathon(marathonCandidates[i])
	}
	byYearCount := make(map[string]int)
	recent90Count := 0
	for _, rec := range marathonCandidates {
		yr := rec.streamDate[:4]
		if byYearCount[yr] < 25 {
			addMarathon(rec)
			byYearCount[yr]++
		}
		if rec.streamDate >= d90Start && recent90Count < 35 {
			addMarathon(rec)
			recent90Count++
		}
	}
	sort.Slice(pickedMarathons, func(i, j int) bool {
		return pickedMarathons[i].durationSec > pickedMarathons[j].durationSec
	})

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
		r.db.Preload("Parts", func(db *gorm.DB) *gorm.DB {
			return db.Order("page ASC")
		}).Where("session_id IN ?", neededSessIDs).Find(&vids)
		for _, v := range vids {
			videosBySession[v.SessionID] = append(videosBySession[v.SessionID], v)
		}
	}

	marathonsOut := make([]ReportMarathonDTO, 0, len(pickedMarathons))
	for _, m := range pickedMarathons {
		g := gameByID[m.gameID]
		dto := ReportMarathonDTO{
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
			var projs []VideoJumpProjection
			for _, v := range vids {
				if proj, ok := ProjectSegmentToVideo(tmpSeg, v); ok {
					proj.JumpURL = fmt.Sprintf("https://www.bilibili.com/video/%s/?p=%d&t=%d", proj.BVID, proj.Page, proj.LocalStart)
					projs = append(projs, *proj)
				}
			}
			SortJumpProjections(projs)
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
			localStart := dto.StartTime
			if localStart < 0 {
				localStart = 0
			}
			dto.JumpURL = fmt.Sprintf("https://www.bilibili.com/video/%s/?p=1&t=%d", dto.BVID, localStart)
			dto.Page = 1
			dto.LocalStart = localStart
		}
		marathonsOut = append(marathonsOut, dto)
	}

	// 5. Build games list.
	gamesOut := make([]ReportGameDTO, 0, len(gameAggs))
	for gid, ga := range gameAggs {
		if ga.total.segs == 0 {
			continue
		}
		g := gameByID[gid]
		platforms := splitReportCSV(g.Platforms)
		if len(platforms) == 0 && g.SteamAppID != nil && *g.SteamAppID > 0 {
			platforms = []string{"PC"}
		}
		var childNames []string
		for _, cid := range childrenByParent[gid] {
			if cga, ok := gameAggs[cid]; ok && cga.total.segs > 0 {
				childNames = append(childNames, gameByID[cid].Name)
			}
		}
		yearsMap := make(map[string]ReportBucketDTO, len(ga.years))
		for yr, yb := range ga.years {
			yearsMap[yr] = toBucketDTO(yb)
		}
		gamesOut = append(gamesOut, ReportGameDTO{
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
			Genres:        splitReportCSV(g.Genres),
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

	currentYear := now.Format("2006")
	defaultYear := currentYear
	if _, ok := yearlySessions[currentYear]; !ok && len(yearsList) > 0 {
		defaultYear = yearsList[0]
	}

	return &AnnualReportResponse{
		GeneratedAt:    now.Format("2006-01-02 15:04"),
		AnchorDate:     anchorDate,
		DefaultYear:    defaultYear,
		D30Start:       d30Start,
		D90Start:       d90Start,
		TotalSessions:  len(sessions),
		YearlySessions: yearlySessions,
		Years:          yearsList,
		Games:          gamesOut,
		Marathons:      marathonsOut,
	}, nil
}

// BuildContributorLeaderboard computes the sanitized public contributor leaderboard (top 100).
func (r *ReportService) BuildContributorLeaderboard() ([]ContributorLeaderboardItem, error) {
	var contribs []model.Contributor
	if err := r.db.Where("shadowbanned = ?", false).Find(&contribs).Error; err != nil {
		return nil, err
	}

	monthCutoff := r.now().AddDate(0, 0, -30)

	type segAggRow struct {
		SubmitterID   string
		ValidSegments int
		ValidSessions int
	}
	var allSegRows []segAggRow
	r.db.Model(&model.Segment{}).
		Select("submitter_id, COUNT(*) AS valid_segments, COUNT(DISTINCT session_id) AS valid_sessions").
		Where("shadow_hidden = ? AND score > 0", false).
		Group("submitter_id").
		Scan(&allSegRows)
	allSegMap := make(map[string]segAggRow, len(allSegRows))
	for _, row := range allSegRows {
		allSegMap[row.SubmitterID] = row
	}

	var monthSegRows []segAggRow
	r.db.Model(&model.Segment{}).
		Select("submitter_id, COUNT(*) AS valid_segments, COUNT(DISTINCT session_id) AS valid_sessions").
		Where("shadow_hidden = ? AND score > 0 AND created_at >= ?", false, monthCutoff).
		Group("submitter_id").
		Scan(&monthSegRows)
	monthSegMap := make(map[string]segAggRow, len(monthSegRows))
	for _, row := range monthSegRows {
		monthSegMap[row.SubmitterID] = row
	}

	type claimAggRow struct {
		SubmitterID string
		Cnt         int
	}
	scanCountMap := func(q *gorm.DB) map[string]int {
		var rows []claimAggRow
		q.Scan(&rows)
		m := make(map[string]int, len(rows))
		for _, row := range rows {
			m[row.SubmitterID] = row.Cnt
		}
		return m
	}

	allClaimMap := scanCountMap(r.db.Model(&model.UnconfirmedClaimLog{}).
		Select("submitter_id, COUNT(*) AS cnt").
		Where("status = ?", "active").
		Group("submitter_id"))
	monthClaimMap := scanCountMap(r.db.Model(&model.UnconfirmedClaimLog{}).
		Select("submitter_id, COUNT(*) AS cnt").
		Where("status = ? AND created_at >= ?", "active", monthCutoff).
		Group("submitter_id"))

	allReqMap := scanCountMap(r.db.Model(&model.UnconfirmedRequest{}).
		Select("submitter_id, COUNT(*) AS cnt").
		Where("status = ? AND shadow_hidden = ?", "claimed", false).
		Group("submitter_id"))
	monthReqMap := scanCountMap(r.db.Model(&model.UnconfirmedRequest{}).
		Select("submitter_id, COUNT(*) AS cnt").
		Where("status = ? AND shadow_hidden = ? AND updated_at >= ?", "claimed", false, monthCutoff).
		Group("submitter_id"))

	allFixMap := scanCountMap(r.db.Model(&model.FeedbackReport{}).
		Select("resolved_by AS submitter_id, COUNT(*) AS cnt").
		Where("status = ? AND resolved_by <> ?", "resolved", "").
		Group("resolved_by"))
	monthFixMap := scanCountMap(r.db.Model(&model.FeedbackReport{}).
		Select("resolved_by AS submitter_id, COUNT(*) AS cnt").
		Where("status = ? AND resolved_by <> ? AND updated_at >= ?", "resolved", "", monthCutoff).
		Group("resolved_by"))

	items := make([]ContributorLeaderboardItem, 0, len(contribs))
	for _, u := range contribs {
		uid := strings.TrimSpace(u.UserID)
		if uid == "" {
			continue
		}
		sa := allSegMap[uid]
		sm := monthSegMap[uid]
		claims := allClaimMap[uid] + allFixMap[uid]
		mClaims := monthClaimMap[uid] + monthFixMap[uid]
		reqClaimed := allReqMap[uid]
		mReqClaimed := monthReqMap[uid]

		validSegs := sa.ValidSegments
		if validSegs == 0 && u.TotalSegments > 0 && u.Reputation > 0 {
			validSegs = u.TotalSegments
		}
		score := u.Reputation + claims*3 + reqClaimed*2
		if score <= 0 && validSegs > 0 {
			score = validSegs
		}
		monthScore := sm.ValidSegments + mClaims*3 + mReqClaimed*2 + sm.ValidSessions

		if score <= 0 && validSegs == 0 && claims == 0 && reqClaimed == 0 {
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

		items = append(items, ContributorLeaderboardItem{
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
	return items, nil
}

func splitReportCSV(raw string) []string {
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
