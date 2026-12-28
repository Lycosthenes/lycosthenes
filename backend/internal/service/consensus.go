package service

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"

	"gorm.io/gorm"
)

const HideScoreThreshold = -4

type cachedSegments struct {
	all     []model.Segment
	adopted []model.Segment
	exp     time.Time
}

type ConsensusService struct {
	db       *gorm.DB
	cacheMu  sync.RWMutex
	revision uint64
	cache    sync.Map // map[uint]cachedSegments (按 StreamSession ID 高速内存缓存)
}

func NewConsensusService(db *gorm.DB) *ConsensusService {
	return &ConsensusService{db: db}
}

func HashPrivateUserID(privateID string) string {
	privateID = strings.TrimSpace(privateID)
	if privateID == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("biliup-sb-v1:" + privateID))
	return hex.EncodeToString(sum[:])
}

func (s *ConsensusService) InvalidateSession(sessionID uint) {
	s.cacheMu.Lock()
	s.revision++
	s.cache.Delete(sessionID)
	s.cacheMu.Unlock()
}

func (s *ConsensusService) InvalidateAll() {
	s.cacheMu.Lock()
	s.revision++
	s.cache.Clear()
	s.cacheMu.Unlock()
}

// GetSegmentsForSession 返回某场直播统一时间轴 (T_stream) 下的众包片段
func (s *ConsensusService) GetSegmentsForSession(sessionID uint, adoptedOnly bool) ([]model.Segment, error) {
	if val, ok := s.cache.Load(sessionID); ok {
		entry := val.(cachedSegments)
		if time.Now().Before(entry.exp) {
			if adoptedOnly {
				return cloneSegments(entry.adopted), nil
			}
			return cloneSegments(entry.all), nil
		}
	}

	s.cacheMu.RLock()
	rev := s.revision
	s.cacheMu.RUnlock()
	var list []model.Segment
	if err := s.db.Preload("Game.Parent").
		Where("session_id = ? AND shadow_hidden = ?", sessionID, false).
		Find(&list).Error; err != nil {
		return nil, err
	}

	all, adopted := ResolveOverlappingSegments(list)
	s.cacheMu.RLock()
	if s.revision == rev {
		s.cache.Store(sessionID, cachedSegments{
			all:     all,
			adopted: adopted,
			exp:     time.Now().Add(5 * time.Minute),
		})
	}
	s.cacheMu.RUnlock()

	if adoptedOnly {
		return cloneSegments(adopted), nil
	}
	return cloneSegments(all), nil
}

// GetSegmentsForCID 将场次统一时间轴片段结合视频 OffsetSec 自动投影到具体单个分P (CID) 的本地秒数上
// 供 B站油猴插件进度条渲染或单P查询无缝调用
func (s *ConsensusService) GetSegmentsForCID(cid int64, adoptedOnly bool) ([]model.Segment, error) {
	var targetPart model.VideoPart
	if err := s.db.Where("cid = ?", cid).First(&targetPart).Error; err != nil {
		return nil, nil
	}

	var video model.Video
	if err := s.db.Preload("Parts", func(db *gorm.DB) *gorm.DB {
		return db.Order("page ASC")
	}).First(&video, targetPart.VideoID).Error; err != nil {
		return nil, err
	}

	EnrichVideoTimeline(&video)

	var targetPartStart float64
	for _, p := range video.Parts {
		if p.CID == cid {
			targetPartStart = float64(p.StartOffset)
			break
		}
	}
	partGlobalStart := targetPartStart
	partGlobalEnd := partGlobalStart + float64(targetPart.Duration)

	sessionSegs, err := s.GetSegmentsForSession(video.SessionID, adoptedOnly)
	if err != nil {
		return nil, err
	}

	projected := make([]model.Segment, 0)
	for _, seg := range sessionSegs {
		// T_video_global = T_stream - video.OffsetSec
		vStart := seg.StartTime - video.OffsetSec
		vEnd := seg.EndTime - video.OffsetSec

		interStart := math.Max(vStart, partGlobalStart)
		interEnd := math.Min(vEnd, partGlobalEnd)
		if interEnd-interStart < 1 {
			continue
		}

		cp := seg
		cp.BVID = video.BVID
		cp.CID = cid
		cp.StartTime = interStart - partGlobalStart
		cp.EndTime = interEnd - partGlobalStart
		projected = append(projected, cp)
	}
	return projected, nil
}

// VideoJumpProjection 描述某个场次片段投影到某一个具体视频源（官方或第三方）上的分P与本地秒数
type VideoJumpProjection struct {
	BVID        string  `json:"bvid"`
	AID         int64   `json:"aid"`
	SourceType  string  `json:"source_type"`
	Variant     string  `json:"variant"`
	OwnerMID    int64   `json:"owner_mid"`
	OwnerName   string  `json:"owner_name"`
	VideoTitle  string  `json:"video_title"`
	OffsetSec   float64 `json:"offset_sec"`
	CID         int64   `json:"cid"`
	Page        int     `json:"page"`
	PartTitle   string  `json:"part_title"`
	LocalStart  int     `json:"local_start"`
	ClippedHead bool    `json:"clipped_head"` // 若该录播晚开录，切入点被截断对齐到该录播开头
	JumpURL     string  `json:"jump_url"`
}

// ProjectSegmentToVideo 计算场次片段 [seg.StartTime, seg.EndTime] 在指定视频多P结构（含断流间隔）中的精确落点
func ProjectSegmentToVideo(seg model.Segment, video model.Video) (*VideoJumpProjection, bool) {
	EnrichVideoTimeline(&video)
	parts := video.Parts
	if len(parts) == 0 {
		return nil, false
	}

	lastP := parts[len(parts)-1]
	totalDur := float64(lastP.StartOffset + lastP.Duration)
	if totalDur <= 0 {
		return nil, false
	}

	vStart := seg.StartTime - video.OffsetSec
	vEnd := seg.EndTime - video.OffsetSec

	if vEnd <= 2 || vStart >= totalDur-2 {
		return nil, false
	}

	clipped := false
	if vStart < 0 {
		vStart = 0
		clipped = true
	}

	chosenPage := 1
	var chosenCID int64
	chosenPartTitle := ""
	localSec := 0

	for i, p := range parts {
		pStart := float64(p.StartOffset)
		pEnd := pStart + float64(p.Duration)
		if vStart < pEnd || i == len(parts)-1 {
			chosenPage = p.Page
			chosenCID = p.CID
			chosenPartTitle = p.PartTitle
			if vStart < pStart {
				// 落在了上一P下播到这一P开播的休息空隙中，吸附到这一P开头
				localSec = 0
				clipped = true
			} else {
				localSec = int(math.Min(float64(p.Duration-1), math.Max(0, vStart-pStart)))
			}
			break
		}
	}

	return &VideoJumpProjection{
		BVID:        video.BVID,
		AID:         video.AID,
		SourceType:  video.SourceType,
		Variant:     video.Variant,
		OwnerMID:    video.OwnerMID,
		OwnerName:   video.OwnerName,
		VideoTitle:  video.Title,
		OffsetSec:   video.OffsetSec,
		CID:         chosenCID,
		Page:        chosenPage,
		PartTitle:   chosenPartTitle,
		LocalStart:  localSec,
		ClippedHead: clipped,
	}, true
}

// SortJumpProjections 按「官方优先 -> 第三方源优先级 -> 纯净流优先于弹幕版 -> BVID」统一排序空降片源
func SortJumpProjections(sources []VideoJumpProjection) {
	if len(sources) <= 1 {
		return
	}
	variantRank := func(v string) int {
		if v == model.VariantClean {
			return 0
		}
		if v == model.VariantDanmaku {
			return 1
		}
		return 2
	}
	sort.Slice(sources, func(i, j int) bool {
		if sources[i].SourceType != sources[j].SourceType {
			return sources[i].SourceType == model.SourceOfficial
		}
		if sources[i].SourceType != model.SourceOfficial {
			pi := config.BackupSourcePriorityByMID(sources[i].OwnerMID)
			pj := config.BackupSourcePriorityByMID(sources[j].OwnerMID)
			if pi != pj {
				return pi < pj
			}
		}
		ri := variantRank(sources[i].Variant)
		rj := variantRank(sources[j].Variant)
		if ri != rj {
			return ri < rj
		}
		return sources[i].BVID < sources[j].BVID
	})
}

func ResolveOverlappingSegments(raw []model.Segment) (all []model.Segment, adopted []model.Segment) {
	candidates := make([]model.Segment, 0, len(raw))
	for _, seg := range raw {
		if !seg.Locked && seg.Score <= HideScoreThreshold {
			continue
		}
		candidates = append(candidates, seg)
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Locked != candidates[j].Locked {
			return candidates[i].Locked
		}
		if candidates[i].Score != candidates[j].Score {
			return candidates[i].Score > candidates[j].Score
		}
		return candidates[i].CreatedAt.Before(candidates[j].CreatedAt)
	})

	winners := make([]model.Segment, 0, len(candidates))
	for i := range candidates {
		cand := &candidates[i]
		conflict := false
		for _, w := range winners {
			if overlapRatio(cand.StartTime, cand.EndTime, w.StartTime, w.EndTime) >= 0.35 {
				conflict = true
				break
			}
		}
		if !conflict {
			cand.Adopted = true
			winners = append(winners, *cand)
		} else {
			cand.Adopted = false
		}
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].StartTime != candidates[j].StartTime {
			return candidates[i].StartTime < candidates[j].StartTime
		}
		return candidates[i].Score > candidates[j].Score
	})
	sort.Slice(winners, func(i, j int) bool {
		return winners[i].StartTime < winners[j].StartTime
	})

	return candidates, winners
}

func overlapRatio(s1, e1, s2, e2 float64) float64 {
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

func cloneSegments(in []model.Segment) []model.Segment {
	out := make([]model.Segment, len(in))
	copy(out, in)
	return out
}
