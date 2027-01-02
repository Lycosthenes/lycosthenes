package service

import (
	"math"
	"sort"
	"time"

	"biliup-clip/backend/internal/model"
)

type recorderBlock struct {
	startOffset int
	duration    int
	wallTime    time.Time
	hasWall     bool
}

// extractThirdPartyRecordingBlocks 从第三方录播分P中提取按断流/休息切开的连续录制块（含精确物理起点与块时长）
func extractThirdPartyRecordingBlocks(videos []model.Video) []recorderBlock {
	var bestVideo *model.Video
	for i := range videos {
		v := &videos[i]
		if v.SourceType != model.SourceThirdParty || len(v.Parts) == 0 || IsCrossDayCompilation(*v, v.StreamDate) {
			continue
		}
		if bestVideo == nil || len(v.Parts) > len(bestVideo.Parts) {
			bestVideo = v
		}
	}
	if bestVideo == nil {
		return nil
	}

	cp := *bestVideo
	EnrichVideoTimeline(&cp)

	baseYear := inferBaseYearForVideo(cp.StreamDate, cp.PubDate)
	var blocks []recorderBlock
	curIdx := -1
	for i, p := range cp.Parts {
		recT, _, hasT := recorderClock(p, baseYear)
		if i == 0 || p.GapBeforeSec >= 20 {
			blocks = append(blocks, recorderBlock{
				startOffset: p.StartOffset,
				duration:    p.Duration,
				wallTime:    recT,
				hasWall:     hasT,
			})
			curIdx = len(blocks) - 1
		} else if curIdx >= 0 {
			blocks[curIdx].duration = (p.StartOffset + p.Duration) - blocks[curIdx].startOffset
		}
	}
	return blocks
}

// findSingleLateOfficialOffset 当一场直播只有 1 段官方回放，但官方缺失前半场（例如官方只留存 22点场/0点场/1点场/2点场，
// 而第三方录播从 17~19 点完整录制），通过比对第三方分P的真实挂钟时间与剩余尾段时长，精确推算该官方回放的 offset_sec。
func findSingleLateOfficialOffset(off model.Video, videos []model.Video) (float64, bool) {
	offT, hasOffT := ParseOfficialTitleApproxStart(off.Title)
	if !hasOffT || off.Duration <= 0 {
		return 0, false
	}
	var bestTP *model.Video
	for i := range videos {
		v := &videos[i]
		if v.SourceType != model.SourceThirdParty || len(v.Parts) == 0 || IsCrossDayCompilation(*v, v.StreamDate) {
			continue
		}
		if bestTP == nil || v.Duration > bestTP.Duration || (v.Duration == bestTP.Duration && len(v.Parts) > len(bestTP.Parts)) {
			bestTP = v
		}
	}
	if bestTP == nil {
		return 0, false
	}

	cp := *bestTP
	firstWall := EnrichVideoTimeline(&cp)
	if firstWall == nil || firstWall.IsZero() || len(cp.Parts) == 0 {
		return 0, false
	}
	// 仅在官方标题小时明确晚于第三方开播 >= 30 分钟，且第三方总时长明显长于官方 >= 30 分钟时介入
	if offT.Sub(*firstWall) < 30*time.Minute {
		return 0, false
	}
	lastP := cp.Parts[len(cp.Parts)-1]
	tpEnd := lastP.StartOffset + lastP.Duration
	if tpEnd-off.Duration < 1800 {
		return 0, false
	}

	baseYear := inferBaseYearForVideo(cp.StreamDate, cp.PubDate)
	durTol := math.Max(180, float64(off.Duration)*0.10)
	bestOffset := 0
	bestErr := math.MaxFloat64
	found := false

	for _, p := range cp.Parts {
		recT, _, ok := recorderClock(p, baseYear)
		if !ok {
			continue
		}
		// 官方 “H点场” 对应 [H:00, H:59] 开播，允许前后 10 分钟时钟误差
		if recT.Before(offT.Add(-10*time.Minute)) || recT.After(offT.Add(70*time.Minute)) {
			continue
		}
		tailDur := tpEnd - p.StartOffset
		durErr := math.Abs(float64(tailDur - off.Duration))
		if durErr <= durTol && durErr < bestErr {
			bestErr = durErr
			bestOffset = p.StartOffset
			found = true
		}
	}
	if !found || bestOffset <= 60 {
		return 0, false
	}
	return float64(bestOffset), true
}

// CompareOfficialVideosChronological 按真实播放时间先后比较同场次的多段官方回放：
// 1. 优先按已对齐的时间轴偏移 offset_sec 升序（早开播的排在前面，兼容管理员手动微调偏移）；
// 2. 偏移相同时按官方标题解析出的精确开播年月日+小时升序（如 16点场 < 17点场，19点场 < 23点场 < 次日02点场）；
// 3. 其次按发布时间 pub_date 升序；最后按主键 ID 升序。
func CompareOfficialVideosChronological(a, b model.Video) bool {
	if math.Abs(a.OffsetSec-b.OffsetSec) > 0.5 {
		return a.OffsetSec < b.OffsetSec
	}
	ti, oki := ParseOfficialTitleApproxStart(a.Title)
	tj, okj := ParseOfficialTitleApproxStart(b.Title)
	if oki && okj && !ti.Equal(tj) {
		return ti.Before(tj)
	}
	if !a.PubDate.IsZero() && !b.PubDate.IsZero() && !a.PubDate.Equal(b.PubDate) {
		return a.PubDate.Before(b.PubDate)
	}
	return a.ID < b.ID
}

// RecomputeMultiOfficialOffsets 当同一场直播存在多个官方分段 BV（网络断流重连、跨零点断播或上下午分播），
// 或单段官方回放缺失前半场（仅存晚间/跨零点续播场）时，按时间顺序自动推算官方 BV 在场次统一时间轴上的精确 offset_sec：
// 1. 优先对齐第三方录播姬（如 Cyan_Rose_Sea）分P中记录的真实断流物理空档起点（精确到秒）；
// 2. 无第三方录播时，按前段官方结尾或标题小时差平滑顺延，避免多段官方回放叠在 0 秒冲突。
func RecomputeMultiOfficialOffsets(videos []model.Video) map[uint]float64 {
	var officials []model.Video
	for _, v := range videos {
		if v.SourceType == model.SourceOfficial {
			officials = append(officials, v)
		}
	}
	if len(officials) == 0 {
		return nil
	}
	if len(officials) == 1 {
		if computed, ok := findSingleLateOfficialOffset(officials[0], videos); ok {
			if math.Abs(officials[0].OffsetSec-computed) > 1 {
				return map[uint]float64{officials[0].ID: computed}
			}
		}
		return nil
	}

	// 按真实播出的先后顺序排序：优先官方标题的精确年月日+小时，其次发布时间（前段断流更早投稿），最后 ID
	sort.Slice(officials, func(i, j int) bool {
		ti, oki := ParseOfficialTitleApproxStart(officials[i].Title)
		tj, okj := ParseOfficialTitleApproxStart(officials[j].Title)
		if oki && okj && !ti.Equal(tj) {
			return ti.Before(tj)
		}
		if !officials[i].PubDate.IsZero() && !officials[j].PubDate.IsZero() && !officials[i].PubDate.Equal(officials[j].PubDate) {
			return officials[i].PubDate.Before(officials[j].PubDate)
		}
		return officials[i].ID < officials[j].ID
	})

	blocks := extractThirdPartyRecordingBlocks(videos)
	updates := make(map[uint]float64)

	var firstApprox time.Time
	hasFirstApprox := false
	if t0, ok := ParseOfficialTitleApproxStart(officials[0].Title); ok {
		firstApprox = t0
		hasFirstApprox = true
	}

	assignedOffsets := make([]float64, len(officials))
	lastBlockIdx := -1

	for k, off := range officials {
		offT, hasOffT := ParseOfficialTitleApproxStart(off.Title)
		var computed float64

		if k == 0 {
			computed = 0
			if len(blocks) > 0 {
				// 绝大多数情况下第一段官方对齐 Block 0；若官方缺失上半场、首段直接是晚间场（与 Block 0 相差 >3h），自动匹配对应块
				bestIdx := 0
				if hasOffT && blocks[0].hasWall && offT.Sub(blocks[0].wallTime) > 3*time.Hour {
					for bi, blk := range blocks {
						if blk.hasWall && math.Abs(blk.wallTime.Sub(offT).Minutes()) <= 90 {
							bestIdx = bi
							break
						}
					}
				}
				computed = float64(blocks[bestIdx].startOffset)
				lastBlockIdx = bestIdx
			}
		} else {
			prev := officials[k-1]
			cumPrev := assignedOffsets[k-1] + float64(prev.Duration)
			computed = cumPrev

			// 在第三方录播物理分块中寻找匹配当前官方续段的起播点
			bestIdx := -1
			bestScore := 0.0
			for bi := lastBlockIdx + 1; bi < len(blocks); bi++ {
				blk := blocks[bi]
				// 同一时段内可能有多次小断流。续段不能回到上一段中间。
				if float64(blk.startOffset) < assignedOffsets[k-1]+60 || float64(blk.startOffset) < cumPrev-120 {
					continue
				}
				score := 0.0
				durDiff := math.Abs(float64(blk.duration - off.Duration))
				durTol := math.Max(180, float64(off.Duration)*0.15)
				if durDiff <= durTol {
					score += 200 - (durDiff/durTol)*50
				}
				if hasOffT && blk.hasWall {
					// 官方“17点场”代表 17:00~17:59 开播，因此取与 [offT, offT+59m] 的距离
					wallDiffMin := math.Abs(blk.wallTime.Sub(offT.Add(30 * time.Minute)).Minutes())
					if wallDiffMin <= 90 {
						score += 150 - wallDiffMin
					}
				}
				gapFromPrev := float64(blk.startOffset) - cumPrev
				if gapFromPrev >= -120 && gapFromPrev <= 600 {
					score += 100
				}
				if score > bestScore {
					bestScore = score
					bestIdx = bi
				}
			}

			if bestIdx >= 0 && bestScore >= 120 {
				computed = float64(blocks[bestIdx].startOffset)
				lastBlockIdx = bestIdx
			} else if hasOffT && hasFirstApprox {
				computed = estimateContinuation(off, offT, firstApprox, cumPrev, blocks, k == len(officials)-1)
			}
		}

		if off.SyncStatus == model.VideoSyncLocked {
			assignedOffsets[k] = off.OffsetSec
			continue
		}
		assignedOffsets[k] = computed
		if math.Abs(off.OffsetSec-computed) > 1 {
			updates[off.ID] = computed
		}
	}

	return updates
}

// 官方标题只精确到小时。前段结束已经落在该小时内时，不能再按两个
// 整点之差硬插空档。没有断流证据时保留能由前段或录制终点印证的旧偏移。
func estimateContinuation(off model.Video, hour, firstHour time.Time, prevEnd float64, blocks []recorderBlock, final bool) float64 {
	if len(blocks) > 0 && blocks[0].hasWall {
		last := blocks[len(blocks)-1]
		tail := float64(last.startOffset + last.duration - off.Duration)
		if off.OffsetSec > 0 && off.OffsetSec >= prevEnd-120 &&
			(math.Abs(off.OffsetSec-prevEnd) <= 120 || (final && math.Abs(off.OffsetSec-tail) <= 120)) {
			return off.OffsetSec
		}
		at := blocks[0].wallTime.Add(time.Duration(prevEnd) * time.Second)
		if !at.Before(hour) && at.Before(hour.Add(time.Hour)) {
			// 末段原起点也在该小时内，且更贴近独立录制的终点，保留这段间隔。
			original := blocks[0].wallTime.Add(time.Duration(off.OffsetSec) * time.Second)
			if final && off.OffsetSec > prevEnd && original.Before(hour.Add(time.Hour)) && math.Abs(off.OffsetSec-tail) < math.Abs(prevEnd-tail) {
				return off.OffsetSec
			}
			return prevEnd
		}
	}
	if delta := hour.Sub(firstHour).Seconds(); delta > prevEnd+1800 {
		return delta
	}
	return prevEnd
}
