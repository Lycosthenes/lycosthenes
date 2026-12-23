package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"math/bits"
	"sort"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/bilibili"
)

// dhash256 用 4 个 uint64 表示一帧下半区（16x16 水平梯度）的 256-bit 感知差分哈希
type dhash256 [4]uint64

func (a dhash256) hamming(b dhash256) int {
	return bits.OnesCount64(a[0]^b[0]) +
		bits.OnesCount64(a[1]^b[1]) +
		bits.OnesCount64(a[2]^b[2]) +
		bits.OnesCount64(a[3]^b[3])
}

func (a dhash256) popcount() int {
	return bits.OnesCount64(a[0]) +
		bits.OnesCount64(a[1]) +
		bits.OnesCount64(a[2]) +
		bits.OnesCount64(a[3])
}

type hashedFrame struct {
	videoTS  float64 // 在该视频时间轴上的秒数
	streamTS float64 // 在场次基准时间轴上的秒数 (videoTS + video.OffsetSec)
	page     int
	localTS  int
	hash     dhash256
}

type VisualAlignMatchPair struct {
	TargetPage    int     `json:"target_page"`
	TargetLocalTS int     `json:"target_local_ts"`
	TargetVideoTS float64 `json:"target_video_ts"`
	RefPage       int     `json:"ref_page"`
	RefLocalTS    int     `json:"ref_local_ts"`
	RefStreamTS   float64 `json:"ref_stream_ts"`
	SimilarityPct float64 `json:"similarity_pct"`
}

type VisualAlignResult struct {
	SuggestedOffsetSec float64                `json:"suggested_offset_sec"`
	ConfidencePct      float64                `json:"confidence_pct"`       // 相比背景噪声的分离置信度
	AvgSimilarityPct   float64                `json:"avg_similarity_pct"`   // 匹配帧平均比特相似度
	MatchedFrameCount  int                    `json:"matched_frame_count"`  // 参与对齐的有效特征帧数
	RefBVID            string                 `json:"ref_bvid"`             // 参考基准 BV 号
	TargetBVID         string                 `json:"target_bvid"`          // 待对齐目标 BV 号
	BestPairs          []VisualAlignMatchPair `json:"best_pairs,omitempty"` // 最相似的代表性画面时间点供肉眼复核
}

// AutoAlignBySprites 通过对比两边雪碧图下半区（避开顶部滚动弹幕）的 256-bit dHash 序列互相关，
// 自动算出 targetVideo 相对于 refVideo 所在场次时间轴的最优偏移秒数 OffsetSec（精度 ±2 秒）
func AutoAlignBySprites(
	ctx context.Context,
	bili *bilibili.Client,
	mediaCache *MediaCacheService,
	loadShot func(ctx context.Context, part *model.VideoPart) (*bilibili.VideoshotData, error),
	targetVideo model.Video,
	refVideo model.Video,
) (*VisualAlignResult, error) {
	targetFirstClock := EnrichVideoTimeline(&targetVideo)
	refFirstClock := EnrichVideoTimeline(&refVideo)

	if len(targetVideo.Parts) == 0 || len(refVideo.Parts) == 0 {
		return nil, errors.New("视频分P数据为空，无法进行缩略图对齐")
	}

	// 1. 提取目标视频前 30~40 分钟的特征帧（取前 1~2 个分P的最多 140 帧即可提供极高信噪比，速度快至 < 500ms）
	targetFrames, err := extractVideoHashes(ctx, mediaCache, loadShot, &targetVideo, 0, 2200, 140)
	if err != nil || len(targetFrames) < 12 {
		return nil, fmt.Errorf("提取待对齐视频缩略图特征失败 (有效帧=%d)", len(targetFrames))
	}

	// 2. 智能估算搜索中心窗口（兼容“一天两播：官方19点场 对齐 第三方全天28P中的P14”）
	centerDelta := estimatePriorOffset(&targetVideo, targetFirstClock, &refVideo, refFirstClock)
	searchRadius := 2700.0 // 默认在先验中心前后 ±45 分钟内搜索

	// 如果无法从标题获知几点场，则全量覆盖整个参考视频时间轴
	refWindowStart := math.Max(0, (centerDelta-refVideo.OffsetSec)-searchRadius)
	refWindowEnd := (centerDelta - refVideo.OffsetSec) + 2200 + searchRadius
	if centerDelta == refVideo.OffsetSec && refVideo.Duration > 7200 {
		// 全范围扫描（最多取 8 张雪碧图）
		refWindowStart = 0
		refWindowEnd = float64(refVideo.Duration)
		searchRadius = float64(refVideo.Duration)
	}

	refFrames, err := extractVideoHashes(ctx, mediaCache, loadShot, &refVideo, refWindowStart, refWindowEnd, 800)
	if err != nil || len(refFrames) < 12 {
		return nil, fmt.Errorf("提取参考视频缩略图特征失败 (有效帧=%d)", len(refFrames))
	}

	// 3. 在候选偏移区间内以 2 秒步长做滑动互相关匹配
	minDelta := int(math.Floor((refFrames[0].streamTS - targetFrames[len(targetFrames)-1].videoTS) / 2.0)) * 2
	maxDelta := int(math.Ceil((refFrames[len(refFrames)-1].streamTS - targetFrames[0].videoTS) / 2.0)) * 2

	type candScore struct {
		delta   int
		avgDist float64
		matched int
	}
	scores := make([]candScore, 0, (maxDelta-minDelta)/2+1)

	for delta := minDelta; delta <= maxDelta; delta += 2 {
		totalDist := 0
		cnt := 0
		dFloat := float64(delta)

		for _, tf := range targetFrames {
			expectedStreamTS := tf.videoTS + dFloat
			idx := nearestRefFrame(refFrames, expectedStreamTS)
			rf := refFrames[idx]
			if math.Abs(rf.streamTS-expectedStreamTS) <= 5.5 {
				totalDist += tf.hash.hamming(rf.hash)
				cnt++
			}
		}

		if cnt >= 12 {
			scores = append(scores, candScore{
				delta:   delta,
				avgDist: float64(totalDist) / float64(cnt),
				matched: cnt,
			})
		}
	}

	if len(scores) == 0 {
		return nil, errors.New("两段视频在时间窗口内未找到重叠区间")
	}

	sort.Slice(scores, func(i, j int) bool {
		return scores[i].avgDist < scores[j].avgDist
	})

	best := scores[0]
	medianDist := scores[len(scores)/2].avgDist

	// 4. 在最优 delta ±3 秒内按 1 秒步长做精细微调
	bestExactOffset := float64(best.delta)
	bestExactDist := best.avgDist
	for fine := float64(best.delta) - 3; fine <= float64(best.delta)+3; fine += 1.0 {
		totalDist, cnt := 0, 0
		for _, tf := range targetFrames {
			expected := tf.videoTS + fine
			rf := refFrames[nearestRefFrame(refFrames, expected)]
			if math.Abs(rf.streamTS-expected) <= 5.0 {
				totalDist += tf.hash.hamming(rf.hash)
				cnt++
			}
		}
		if cnt >= 12 {
			avg := float64(totalDist) / float64(cnt)
			if avg < bestExactDist {
				bestExactDist = avg
				bestExactOffset = fine
			}
		}
	}

	// 计算匹配置信度：衡量最优峰值显著低于随机不相关画面中位数的程度
	avgSimPct := math.Max(0, math.Min(100, (1.0-bestExactDist/256.0)*100.0))
	separation := math.Max(0, medianDist-bestExactDist)
	// 通常真实匹配的 separation 在 25~65 bits 之间；低于 10 bits 说明两段视频可能根本不是同一场画面
	confidence := math.Max(0, math.Min(99.5, (separation/42.0)*100.0))

	// 收集相似度最高的前 4 对代表帧供前端展示验证
	var pairs []VisualAlignMatchPair
	for _, tf := range targetFrames {
		expected := tf.videoTS + bestExactOffset
		rf := refFrames[nearestRefFrame(refFrames, expected)]
		if math.Abs(rf.streamTS-expected) <= 5.0 {
			dist := tf.hash.hamming(rf.hash)
			pairs = append(pairs, VisualAlignMatchPair{
				TargetPage:    tf.page,
				TargetLocalTS: tf.localTS,
				TargetVideoTS: tf.videoTS,
				RefPage:       rf.page,
				RefLocalTS:    rf.localTS,
				RefStreamTS:   rf.streamTS,
				SimilarityPct: math.Round((1.0-float64(dist)/256.0)*1000) / 10,
			})
		}
	}
	sort.Slice(pairs, func(i, j int) bool {
		return pairs[i].SimilarityPct > pairs[j].SimilarityPct
	})
	if len(pairs) > 4 {
		pairs = pairs[:4]
	}

	return &VisualAlignResult{
		SuggestedOffsetSec: bestExactOffset,
		ConfidencePct:      math.Round(confidence*10) / 10,
		AvgSimilarityPct:   math.Round(avgSimPct*10) / 10,
		MatchedFrameCount:  best.matched,
		RefBVID:            refVideo.BVID,
		TargetBVID:         targetVideo.BVID,
		BestPairs:          pairs,
	}, nil
}

// estimatePriorOffset 利用官方标题“19点场”与第三方录播分P“YYMMDD_190036”的时间戳估算初始搜索中心
func estimatePriorOffset(
	target *model.Video, targetClock *time.Time,
	ref *model.Video, refClock *time.Time,
) float64 {
	// 情况 A: 两边都是录播姬带精确时钟（如纯净流 vs 弹幕内压版）
	if targetClock != nil && refClock != nil {
		return ref.OffsetSec + targetClock.Sub(*refClock).Seconds()
	}
	// 情况 B: target 是官方回放 ("2025年12月25日19点场")，ref 是带分P时钟的第三方全天录播
	if approx, ok := ParseOfficialTitleApproxStart(target.Title); ok && refClock != nil {
		return ref.OffsetSec + approx.Sub(*refClock).Seconds()
	}
	// 情况 C: target 是带分P时钟的第三方录播，ref 是官方回放 ("19点场")
	if targetClock != nil {
		if approx, ok := ParseOfficialTitleApproxStart(ref.Title); ok {
			return ref.OffsetSec + targetClock.Sub(approx).Seconds()
		}
	}
	return ref.OffsetSec
}

func nearestRefFrame(frames []hashedFrame, streamTS float64) int {
	lo, hi := 0, len(frames)-1
	for lo < hi {
		mid := (lo + hi) >> 1
		if frames[mid].streamTS < streamTS {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo > 0 && math.Abs(frames[lo-1].streamTS-streamTS) < math.Abs(frames[lo].streamTS-streamTS) {
		return lo - 1
	}
	return lo
}

func extractVideoHashes(
	ctx context.Context,
	mediaCache *MediaCacheService,
	loadShot func(ctx context.Context, part *model.VideoPart) (*bilibili.VideoshotData, error),
	video *model.Video,
	minVideoTS, maxVideoTS float64,
	maxFrames int,
) ([]hashedFrame, error) {
	out := make([]hashedFrame, 0, maxFrames)

	for i := range video.Parts {
		if len(out) >= maxFrames {
			break
		}
		part := &video.Parts[i]
		pStart := float64(part.StartOffset)
		pEnd := pStart + float64(part.Duration)
		if pEnd < minVideoTS || pStart > maxVideoTS {
			continue
		}

		shot, err := loadShot(ctx, part)
		if err != nil || shot == nil || len(shot.Images) == 0 || shot.ImgXSize <= 0 || shot.ImgYSize <= 0 {
			continue
		}

		perSheet := shot.ImgXLen * shot.ImgYLen
		if perSheet <= 0 {
			perSheet = 100
		}

		decodedSheets := make(map[int]image.Image)

		for idx, localTS := range shot.Index {
			if len(out) >= maxFrames {
				break
			}
			if idx > 0 && localTS == shot.Index[idx-1] {
				continue
			}
			vTS := pStart + float64(localTS)
			if vTS < minVideoTS || vTS > maxVideoTS {
				continue
			}

			sheetIdx := idx / perSheet
			if sheetIdx >= len(shot.Images) {
				break
			}
			img, ok := decodedSheets[sheetIdx]
			if !ok {
				rawBytes, _, fErr := mediaCache.GetOrFetchImage(ctx, shot.Images[sheetIdx])
				if fErr != nil {
					break
				}
				decoded, _, dErr := image.Decode(bytes.NewReader(rawBytes))
				if dErr != nil {
					break
				}
				img = decoded
				decodedSheets[sheetIdx] = img
			}

			inSheet := idx % perSheet
			col := inSheet % shot.ImgXLen
			row := inSheet / shot.ImgXLen
			x0 := col * shot.ImgXSize
			y0 := row * shot.ImgYSize

			h := computeBottomDHash256(img, x0, y0, shot.ImgXSize, shot.ImgYSize)
			// 跳过纯黑待机屏或纯白过曝无纹理帧，防止黑屏对黑屏产生假阳性
			ones := h.popcount()
			if ones < 28 || ones > 228 {
				continue
			}

			out = append(out, hashedFrame{
				videoTS:  vTS,
				streamTS: vTS + video.OffsetSec,
				page:     part.Page,
				localTS:  localTS,
				hash:     h,
			})
		}
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].videoTS < out[j].videoTS
	})
	return out, nil
}

// computeBottomDHash256 对单张缩略图的下半区 [X: 8%~92%, Y: 42%~94%] 采样 17x16 灰度网格并计算 256-bit 水平梯度哈希
// 避开上方 42% 的滚动弹幕密集区，使「弹幕SC内压版」与「官方纯净原画」依然保持极高图像特征一致性
func computeBottomDHash256(sheet image.Image, x0, y0, w, h int) dhash256 {
	bounds := sheet.Bounds()
	cropX0 := bounds.Min.X + x0 + int(float64(w)*0.08)
	cropX1 := bounds.Min.X + x0 + int(float64(w)*0.92)
	cropY0 := bounds.Min.Y + y0 + int(float64(h)*0.42)
	cropY1 := bounds.Min.Y + y0 + int(float64(h)*0.94)

	cw := float64(cropX1 - cropX0)
	ch := float64(cropY1 - cropY0)
	if cw <= 4 || ch <= 4 {
		return dhash256{}
	}

	var grid [16][17]uint32
	stepX := cw / 17.0
	stepY := ch / 16.0

	for r := 0; r < 16; r++ {
		sy0 := cropY0 + int(float64(r)*stepY)
		sy1 := cropY0 + int(float64(r+1)*stepY)
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		for c := 0; c < 17; c++ {
			sx0 := cropX0 + int(float64(c)*stepX)
			sx1 := cropX0 + int(float64(c+1)*stepX)
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			// 每个网格块均匀取 2x2 个采样点求均值抗锯齿噪点
			var lumSum uint32
			var samples uint32
			dy := (sy1 - sy0) / 2
			if dy < 1 {
				dy = 1
			}
			dx := (sx1 - sx0) / 2
			if dx < 1 {
				dx = 1
			}
			for py := sy0; py < sy1 && samples < 4; py += dy {
				for px := sx0; px < sx1 && samples < 4; px += dx {
					if px >= bounds.Min.X && px < bounds.Max.X && py >= bounds.Min.Y && py < bounds.Max.Y {
						cr, cg, cb, _ := sheet.At(px, py).RGBA()
						lumSum += (299*cr + 587*cg + 114*cb) / 1000
						samples++
					}
				}
			}
			if samples > 0 {
				grid[r][c] = lumSum / samples
			}
		}
	}

	var res dhash256
	bitIdx := 0
	for r := 0; r < 16; r++ {
		for c := 0; c < 16; c++ {
			if grid[r][c] > grid[r][c+1] {
				res[bitIdx/64] |= 1 << (63 - (bitIdx % 64))
			}
			bitIdx++
		}
	}
	return res
}

// Helper prevents unused json import removal if needed elsewhere
var _ = json.Marshal
