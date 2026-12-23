package api

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"

	"github.com/gin-gonic/gin"
)

const (
	randomClipPoolTTL  = 60 * time.Second
	randomDeckCacheTTL = 120 * time.Second
	randomDeckBuckets  = 32
	randomDeckSize     = 16
)

type randomClipCandidate struct {
	uuid      string
	sessionID uint
	bvid      string
	gameID    uint
	startTime float64
	endTime   float64
	subTag    string
	note      string
	isAI      bool
	isAIDraft bool
	createdAt time.Time
}

type weightedGameGroup struct {
	gameID uint
	weight float64
	clips  []randomClipCandidate
}

type randomModePool struct {
	groups     []weightedGameGroup
	totalClips int
}

type randomClipPoolSnapshot struct {
	builtAt time.Time
	games   map[uint]gameGalleryCard
	modes   map[string]*randomModePool
}

type randomClipPoolCache struct {
	mu      sync.RWMutex
	buildMu sync.Mutex
	snap    *randomClipPoolSnapshot
}

func newRandomClipPoolCache() *randomClipPoolCache {
	return &randomClipPoolCache{}
}

func (c *randomClipPoolCache) Invalidate() {
	c.mu.Lock()
	c.snap = nil
	c.mu.Unlock()
}

func normalizeRandomMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "rare":
		return "rare"
	case "classic":
		return "classic"
	default:
		return "all"
	}
}

func (s *Server) getRandomClipPool() (*randomClipPoolSnapshot, error) {
	if s.randomPool != nil {
		s.randomPool.mu.RLock()
		snap := s.randomPool.snap
		s.randomPool.mu.RUnlock()
		if snap != nil && time.Since(snap.builtAt) < randomClipPoolTTL {
			return snap, nil
		}
		// 单飞构建：并发冷启动时仅允许 1 个协程重建奖池，其余协程直接复用结果
		s.randomPool.buildMu.Lock()
		defer s.randomPool.buildMu.Unlock()

		s.randomPool.mu.RLock()
		snap = s.randomPool.snap
		s.randomPool.mu.RUnlock()
		if snap != nil && time.Since(snap.builtAt) < randomClipPoolTTL {
			return snap, nil
		}
	}

	snap, err := s.buildRandomClipPool()
	if err != nil {
		return nil, err
	}

	if s.randomPool != nil {
		s.randomPool.mu.Lock()
		s.randomPool.snap = snap
		s.randomPool.mu.Unlock()
	}
	return snap, nil
}

func (s *Server) buildRandomClipPool() (*randomClipPoolSnapshot, error) {
	var allGames []model.Game
	if err := s.db.Preload("Parent").Find(&allGames).Error; err != nil {
		return nil, err
	}

	gameCards := make(map[uint]gameGalleryCard, len(allGames))
	parentOf := make(map[uint]uint, len(allGames))
	for _, g := range allGames {
		if g.Type == model.GameTypeCategory {
			continue
		}
		gameCards[g.ID] = gameGalleryCard{Game: g}
		if g.ParentID != nil && *g.ParentID > 0 {
			parentOf[g.ID] = *g.ParentID
		}
	}

	var humanSegs []model.Segment
	if err := s.db.Where("score > ? AND shadow_hidden = ?", service.HideScoreThreshold, false).Find(&humanSegs).Error; err != nil {
		return nil, err
	}

	humanBySession := make(map[uint][]model.Segment)
	for _, seg := range humanSegs {
		humanBySession[seg.SessionID] = append(humanBySession[seg.SessionID], seg)
	}

	// 累计每款游戏的真实总时长 / 场次数 / 切片数（修复盲盒稀有度徽章显示问题）
	sessSeenByGame := make(map[uint]map[uint]struct{})
	addGameDuration := func(gid uint, sessID uint, dur float64) {
		card, ok := gameCards[gid]
		if !ok {
			return
		}
		if dur > 0 {
			card.TotalDurationSec += dur
		}
		card.SegmentCount++
		if sessSeenByGame[gid] == nil {
			sessSeenByGame[gid] = make(map[uint]struct{})
		}
		if _, seen := sessSeenByGame[gid][sessID]; !seen {
			sessSeenByGame[gid][sessID] = struct{}{}
			card.SessionCount++
		}
		gameCards[gid] = card
	}

	byGameAll := make(map[uint][]randomClipCandidate)

	for _, seg := range humanSegs {
		dur := seg.EndTime - seg.StartTime
		if _, ok := gameCards[seg.GameID]; !ok {
			continue
		}
		addGameDuration(seg.GameID, seg.SessionID, dur)
		if pid, hasParent := parentOf[seg.GameID]; hasParent {
			addGameDuration(pid, seg.SessionID, dur)
		}
		if dur < 60 {
			continue
		}
		byGameAll[seg.GameID] = append(byGameAll[seg.GameID], randomClipCandidate{
			uuid:      seg.UUID,
			sessionID: seg.SessionID,
			bvid:      seg.BVID,
			gameID:    seg.GameID,
			startTime: seg.StartTime,
			endTime:   seg.EndTime,
			subTag:    seg.SubTag,
			note:      seg.Note,
			createdAt: seg.CreatedAt,
		})
	}

	pendingAIDrafts, _ := s.loadGalleryAIDrafts(allGames)
	for _, entry := range pendingAIDrafts {
		if aiDraftOverlapsHuman(entry.Draft.StartTime, entry.Draft.EndTime, humanBySession[entry.SessionID]) {
			continue
		}
		if _, ok := gameCards[entry.GameID]; !ok {
			continue
		}
		dur := entry.Draft.EndTime - entry.Draft.StartTime
		addGameDuration(entry.GameID, entry.SessionID, dur)
		if pid, hasParent := parentOf[entry.GameID]; hasParent {
			addGameDuration(pid, entry.SessionID, dur)
		}
		if dur < 120 {
			continue
		}
		noteText := strings.TrimSpace(entry.Draft.Note)
		byGameAll[entry.GameID] = append(byGameAll[entry.GameID], randomClipCandidate{
			uuid:      "ai-draft-" + entry.Draft.ID,
			sessionID: entry.SessionID,
			bvid:      entry.BVID,
			gameID:    entry.GameID,
			startTime: entry.Draft.StartTime,
			endTime:   entry.Draft.EndTime,
			subTag:    entry.Draft.SubTag,
			note:      noteText,
			isAI:      true,
			isAIDraft: true,
			createdAt: entry.JobCreated,
		})
	}

	// 构建三种模式奖池：
	// - all: 全部随机，采用平滑阻尼权重 sqrt(切片数)，兼顾招牌大作与冷门惊喜
	// - rare: 冷门挖宝（游戏总播时长 < 5h），等权 1.0 保证冷门宝藏均等曝光
	// - classic: 下饭长篇（游戏总播时长 ≥ 10h 且单段时长 ≥ 30 分钟），平滑权重 sqrt(长切片数)
	allPool := &randomModePool{}
	rarePool := &randomModePool{}
	classicPool := &randomModePool{}

	for gid, clips := range byGameAll {
		if len(clips) == 0 {
			continue
		}
		card := gameCards[gid]

		// all 模式
		allPool.groups = append(allPool.groups, weightedGameGroup{
			gameID: gid,
			weight: math.Sqrt(float64(len(clips))),
			clips:  clips,
		})
		allPool.totalClips += len(clips)

		// rare 模式：总播时长 < 5 小时
		if card.TotalDurationSec < 5*3600 {
			rarePool.groups = append(rarePool.groups, weightedGameGroup{
				gameID: gid,
				weight: 1.0,
				clips:  clips,
			})
			rarePool.totalClips += len(clips)
		}

		// classic 模式：总播时长 ≥ 10 小时 且 单段时长 ≥ 30 分钟
		if card.TotalDurationSec >= 10*3600 {
			var longClips []randomClipCandidate
			for _, cl := range clips {
				if cl.endTime-cl.startTime >= 1800 {
					longClips = append(longClips, cl)
				}
			}
			if len(longClips) > 0 {
				classicPool.groups = append(classicPool.groups, weightedGameGroup{
					gameID: gid,
					weight: math.Sqrt(float64(len(longClips))),
					clips:  longClips,
				})
				classicPool.totalClips += len(longClips)
			}
		}
	}

	// 小库兜底：若某个子模式为空则自动回退到 all
	if len(rarePool.groups) == 0 {
		rarePool = allPool
	}
	if len(classicPool.groups) == 0 {
		classicPool = allPool
	}

	return &randomClipPoolSnapshot{
		builtAt: time.Now(),
		games:   gameCards,
		modes: map[string]*randomModePool{
			"all":     allPool,
			"rare":    rarePool,
			"classic": classicPool,
		},
	}, nil
}

// pickWeightedCandidates 按权重不放回抽取最多 count 款不同游戏，各随机取 1 段切片
func pickWeightedCandidates(pool *randomModePool, count int, excludeUUID string) []randomClipCandidate {
	if pool == nil || len(pool.groups) == 0 || count <= 0 {
		return nil
	}

	// 复制轻量索引切片用于不放回加权抽样
	n := len(pool.groups)
	if count > n {
		count = n
	}
	indices := make([]int, n)
	weights := make([]float64, n)
	totalWeight := 0.0
	for i, g := range pool.groups {
		indices[i] = i
		w := g.weight
		if w <= 0 {
			w = 1
		}
		weights[i] = w
		totalWeight += w
	}

	picked := make([]randomClipCandidate, 0, count)
	remaining := n
	for len(picked) < count && remaining > 0 && totalWeight > 0 {
		r := rand.Float64() * totalWeight
		chosenPos := remaining - 1
		acc := 0.0
		for i := 0; i < remaining; i++ {
			acc += weights[i]
			if r <= acc {
				chosenPos = i
				break
			}
		}

		grp := pool.groups[indices[chosenPos]]
		// swap-remove 避免重复抽到同一款游戏
		totalWeight -= weights[chosenPos]
		remaining--
		indices[chosenPos] = indices[remaining]
		weights[chosenPos] = weights[remaining]

		// 从该游戏切片中随机抽 1 条（尽量避开 excludeUUID）
		clips := grp.clips
		if len(clips) == 0 {
			continue
		}
		cand := clips[rand.Intn(len(clips))]
		if excludeUUID != "" && cand.uuid == excludeUUID && len(clips) > 1 {
			for retry := 0; retry < 4; retry++ {
				alt := clips[rand.Intn(len(clips))]
				if alt.uuid != excludeUUID {
					cand = alt
					break
				}
			}
		}
		picked = append(picked, cand)
	}
	return picked
}

type randomClipItemDTO struct {
	Game       gameGalleryCard   `json:"game"`
	Appearance gameAppearanceDTO `json:"appearance"`
}

// materializeRandomClips 单次批量查询关联场次并完成 B站分P投影，自动过滤无可用片源的条目
func (s *Server) materializeRandomClips(cands []randomClipCandidate, snap *randomClipPoolSnapshot, limit int) []randomClipItemDTO {
	if len(cands) == 0 {
		return nil
	}

	sessIDSet := make(map[uint]struct{}, len(cands))
	sessIDs := make([]uint, 0, len(cands))
	for _, cand := range cands {
		if _, ok := sessIDSet[cand.sessionID]; !ok {
			sessIDSet[cand.sessionID] = struct{}{}
			sessIDs = append(sessIDs, cand.sessionID)
		}
	}

	var sessions []model.StreamSession
	if err := s.db.Preload("Videos.Parts").Where("id IN ?", sessIDs).Find(&sessions).Error; err != nil {
		return nil
	}
	sessMap := make(map[uint]model.StreamSession, len(sessions))
	for i := range sessions {
		enrichSessionSummary(&sessions[i], 0)
		sessMap[sessions[i].ID] = sessions[i]
	}

	items := make([]randomClipItemDTO, 0, limit)
	for _, cand := range cands {
		if limit > 0 && len(items) >= limit {
			break
		}
		sess, ok := sessMap[cand.sessionID]
		if !ok {
			continue
		}
		gameCard, ok := snap.games[cand.gameID]
		if !ok {
			continue
		}

		pseudoSeg := model.Segment{
			SessionID: sess.ID,
			StartTime: cand.startTime,
			EndTime:   cand.endTime,
			GameID:    cand.gameID,
			SubTag:    cand.subTag,
			Note:      cand.note,
		}
		sources := make([]service.VideoJumpProjection, 0, len(sess.Videos))
		primaryBV := cand.bvid
		for _, vid := range sess.Videos {
			if primaryBV == "" {
				primaryBV = vid.BVID
			}
			if proj, ok := service.ProjectSegmentToVideo(pseudoSeg, vid); ok {
				proj.JumpURL = fmt.Sprintf("https://www.bilibili.com/video/%s/?p=%d&t=%d", proj.BVID, proj.Page, proj.LocalStart)
				sources = append(sources, *proj)
			}
		}
		// 严格过滤无可用播放源的切片，保证每张盲盒卡都能一键直达 B站
		if len(sources) == 0 {
			continue
		}
		service.SortJumpProjections(sources)
		primaryBV = sources[0].BVID

		items = append(items, randomClipItemDTO{
			Game: gameCard,
			Appearance: gameAppearanceDTO{
				SegmentUUID:   cand.uuid,
				SessionID:     sess.ID,
				StreamDate:    sess.StreamDate,
				SessionTitle:  sess.Title,
				HasOfficial:   sess.HasOfficial,
				HasThirdParty: sess.HasThirdParty,
				GameID:        gameCard.ID,
				GameName:      gameCard.Name,
				SubKind:       gameCard.SubKind,
				SubTag:        cand.subTag,
				StartTime:     cand.startTime,
				EndTime:       cand.endTime,
				Note:          cand.note,
				IsAI:          cand.isAI,
				IsAIDraft:     cand.isAIDraft,
				PrimaryBVID:   primaryBV,
				Sources:       sources,
				CreatedAt:     cand.createdAt,
			},
		})
	}
	return items
}

// GET /api/v1/games/random-clip?mode=all|rare|classic&exclude_uuid=...
// 单次盲盒抽选（使用内存奖池缓存，兼容历史调用，耗时从 ~120ms 降至 ~1ms）
func (s *Server) handleRandomGameClip(c *gin.Context) {
	setPrivateNoStore(c)
	mode := normalizeRandomMode(c.Query("mode"))
	excludeUUID := strings.TrimSpace(c.Query("exclude_uuid"))

	snap, err := s.getRandomClipPool()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	modePool := snap.modes[mode]
	if modePool == nil || len(modePool.groups) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "暂无可抽选的游戏切片"})
		return
	}

	// 一次抽 4 个候选做批量投影兜底，确保返回的 1 条必然有可用片源
	cands := pickWeightedCandidates(modePool, 4, excludeUUID)
	items := s.materializeRandomClips(cands, snap, 1)
	if len(items) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "暂无可跳转的游戏切片，请重试"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"mode":       mode,
		"game":       items[0].Game,
		"appearance": items[0].Appearance,
		"pool_games": len(modePool.groups),
		"pool_clips": modePool.totalClips,
	})
}

// GET /api/v1/games/random-deck?mode=all|rare|classic&bucket=0..31
// CDN 边缘可缓存的分桶盲盒牌堆：每桶含 16 款不同游戏的已投影切片，s-maxage=120s，前端本地洗牌 0ms 连抽
func (s *Server) handleRandomGameDeck(c *gin.Context) {
	setPublicEdgeCache(c, int(randomDeckCacheTTL.Seconds()))

	mode := normalizeRandomMode(c.Query("mode"))
	bucket := 0
	if rawB := strings.TrimSpace(c.Query("bucket")); rawB != "" {
		if n, err := strconv.Atoi(rawB); err == nil {
			if n < 0 {
				n = -n
			}
			bucket = n % randomDeckBuckets
		}
	}

	cacheKey := fmt.Sprintf("random-deck:%s:%d", mode, bucket)
	if s.respCache.ServeJSON(c, cacheKey) {
		return
	}

	snap, err := s.getRandomClipPool()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	modePool := snap.modes[mode]
	if modePool == nil || len(modePool.groups) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "暂无可抽选的游戏切片"})
		return
	}

	// 多抽 8 条作为投影失败的安全余量，保证最终输出尽量满 16 张且游戏互不重复
	cands := pickWeightedCandidates(modePool, randomDeckSize+8, "")
	items := s.materializeRandomClips(cands, snap, randomDeckSize)
	if len(items) == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "暂无可跳转的游戏切片"})
		return
	}

	payload, err := json.Marshal(gin.H{
		"mode":       mode,
		"bucket":     bucket,
		"pool_games": len(modePool.groups),
		"pool_clips": modePool.totalClips,
		"items":      items,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	s.respCache.SetAndServeJSON(c, cacheKey, payload, randomDeckCacheTTL)
}
