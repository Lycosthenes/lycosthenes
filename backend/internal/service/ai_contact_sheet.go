package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"sort"

	"biliup-clip/backend/internal/model"
)

type rawSpriteFrame struct {
	idx       int
	page      int
	localTS   int
	videoTS   float64
	streamTS  float64
	sheetURL  string
	x0, y0    int
	w, h      int
	hash      dhash256
	partTitle string
	roomTitle string
	titleChg  bool
}

func (a *AIAutoTagService) extractAllRawFramesMulti(ctx context.Context, videos []model.Video) ([]rawSpriteFrame, error) {
	var out []rawSpriteFrame
	for i := range videos {
		frames, err := a.extractAllRawFrames(ctx, &videos[i])
		if err != nil {
			continue
		}
		out = append(out, frames...)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].streamTS < out[j].streamTS
	})
	// 多段合并时对极近时间戳去重（<=0.5s），保持时间严格递增
	dedup := make([]rawSpriteFrame, 0, len(out))
	for _, f := range out {
		if len(dedup) > 0 && math.Abs(f.streamTS-dedup[len(dedup)-1].streamTS) < 0.5 {
			continue
		}
		f.idx = len(dedup)
		dedup = append(dedup, f)
	}
	return dedup, nil
}

func (a *AIAutoTagService) extractAllRawFrames(ctx context.Context, video *model.Video) ([]rawSpriteFrame, error) {
	var out []rawSpriteFrame
	for i := range video.Parts {
		part := &video.Parts[i]
		shot, err := a.loadShot(ctx, part)
		if err != nil || shot == nil || len(shot.Images) == 0 || shot.ImgXSize <= 0 || shot.ImgYSize <= 0 {
			continue
		}
		perSheet := shot.ImgXLen * shot.ImgYLen
		if perSheet <= 0 {
			perSheet = 100
		}
		// 逐张流式解码雪碧图：同时只在内存中驻留当前 1 张大图，算完 dHash 立刻丢弃，避免长直播 OOM
		curSheetIdx := -1
		var curImg image.Image
		pStart := float64(part.StartOffset)

		for idx, localTS := range shot.Index {
			if idx > 0 && localTS == shot.Index[idx-1] {
				continue
			}
			sheetIdx := idx / perSheet
			if sheetIdx >= len(shot.Images) {
				break
			}
			if sheetIdx != curSheetIdx {
				rawBytes, _, fErr := a.mediaCache.GetOrFetchImage(ctx, shot.Images[sheetIdx])
				if fErr != nil {
					break
				}
				decoded, _, dErr := image.Decode(bytes.NewReader(rawBytes))
				if dErr != nil {
					break
				}
				curImg = decoded
				curSheetIdx = sheetIdx
			}

			inSheet := idx % perSheet
			col := inSheet % shot.ImgXLen
			row := inSheet / shot.ImgXLen
			x0 := col * shot.ImgXSize
			y0 := row * shot.ImgYSize

			vTS := pStart + float64(localTS)
			h := computeBottomDHash256(curImg, x0, y0, shot.ImgXSize, shot.ImgYSize)

			out = append(out, rawSpriteFrame{
				idx:       len(out),
				page:      part.Page,
				localTS:   localTS,
				videoTS:   vTS,
				streamTS:  vTS + video.OffsetSec,
				sheetURL:  shot.Images[sheetIdx],
				x0:        x0,
				y0:        y0,
				w:         shot.ImgXSize,
				h:         shot.ImgYSize,
				hash:      h,
				partTitle: part.PartTitle,
				roomTitle: part.RoomTitle,
				titleChg:  part.RoomTitleChange && idx == 0,
			})
		}
		curImg = nil
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].streamTS < out[j].streamTS
	})
	for i := range out {
		out[i].idx = i
	}
	return out, nil
}

// detectVisualChangePoints 使用 256-bit 下半区 dHash 窗口差分寻找画面风格发生显著跳变的帧下标
func detectVisualChangePoints(frames []rawSpriteFrame, maxPoints int) []int {
	if len(frames) < 6 {
		return nil
	}
	type spike struct {
		idx   int
		score float64
		ts    float64
	}
	var spikes []spike
	for i := 2; i < len(frames)-2; i++ {
		// 对比前2帧均值窗口 vs 后2帧，抵抗单帧黑屏闪烁
		d1 := float64(frames[i-1].hash.hamming(frames[i].hash))
		d2 := float64(frames[i-2].hash.hamming(frames[i+1].hash))
		d3 := float64(frames[i-1].hash.hamming(frames[i+2].hash))
		// 自身内部一致性：前后各自稳定但跨过 i 时剧变，说明大概率是换游戏/切界面！
		preStable := float64(frames[i-2].hash.hamming(frames[i-1].hash))
		postStable := float64(frames[i+1].hash.hamming(frames[i+2].hash))
		score := (d1 + d2 + d3) / 3.0
		if preStable < 65 && postStable < 65 {
			score += 18
		}
		if frames[i].titleChg {
			score += 60
		}
		if score >= 82 {
			spikes = append(spikes, spike{idx: i, score: score, ts: frames[i].streamTS})
		}
	}

	sort.Slice(spikes, func(i, j int) bool {
		return spikes[i].score > spikes[j].score
	})

	var selected []int
	var selectedTS []float64
	for _, sp := range spikes {
		if len(selected) >= maxPoints {
			break
		}
		tooClose := false
		for _, prev := range selectedTS {
			if math.Abs(sp.ts-prev) < 90 {
				tooClose = true
				break
			}
		}
		if !tooClose {
			selected = append(selected, sp.idx)
			selectedTS = append(selectedTS, sp.ts)
		}
	}
	sort.Ints(selected)
	return selected
}

func sampleCoarseFrames(all []rawSpriteFrame, changeIndices []int, maxFrames int) []rawSpriteFrame {
	if len(all) <= maxFrames {
		return all
	}
	picked := make(map[int]bool)
	picked[0] = true
	picked[len(all)-1] = true

	// 1. 优先加入所有改直播间标题帧和视觉突变点前后帧
	for i, f := range all {
		if f.titleChg {
			picked[i] = true
			if i > 0 {
				picked[i-1] = true
			}
		}
	}
	for _, ci := range changeIndices {
		if len(picked) >= maxFrames-35 {
			break
		}
		picked[ci] = true
		if ci > 0 {
			picked[ci-1] = true
		}
	}

	// 2. 剩余配额均匀铺满整场时间轴
	remain := maxFrames - len(picked)
	if remain > 0 {
		step := float64(len(all)-1) / float64(remain+1)
		for k := 1; k <= remain; k++ {
			idx := int(math.Round(float64(k) * step))
			if idx < 0 {
				idx = 0
			}
			if idx >= len(all) {
				idx = len(all) - 1
			}
			picked[idx] = true
		}
	}

	indices := make([]int, 0, len(picked))
	for idx := range picked {
		indices = append(indices, idx)
	}
	sort.Ints(indices)
	if len(indices) > maxFrames {
		// 均匀裁剪至上限
		trimmed := make([]int, 0, maxFrames)
		step := float64(len(indices)-1) / float64(maxFrames-1)
		for k := 0; k < maxFrames; k++ {
			trimmed = append(trimmed, indices[int(math.Round(float64(k)*step))])
		}
		indices = trimmed
	}

	out := make([]rawSpriteFrame, 0, len(indices))
	for _, idx := range indices {
		out = append(out, all[idx])
	}
	return out
}

// renderContactSheets 将帧列表拼成带独立顶部时间戳标签条的 JPEG 拼图（不遮挡游戏画面 HUD！）
// 按需从本地磁盘缓存解码当前帧所属雪碧图，同一时刻内存中仅保留 1 张原图，大幅降低低配容器峰值内存。
func (a *AIAutoTagService) renderContactSheets(ctx context.Context, frames []rawSpriteFrame, cols, rows int) ([]string, error) {
	return a.renderContactSheetsSized(ctx, frames, cols, rows, 160, 90)
}

func (a *AIAutoTagService) renderContactSheetsSized(ctx context.Context, frames []rawSpriteFrame, cols, rows, cellW, imgH int) ([]string, error) {
	if len(frames) == 0 {
		return nil, errors.New("no frames to render")
	}
	perSheet := cols * rows
	if cellW <= 0 {
		cellW = 160
	}
	if imgH <= 0 {
		imgH = 90
	}
	labelH := 18
	cellH := labelH + imgH
	pad := 2

	var b64Sheets []string
	var lastURL string
	var lastImg image.Image

	for start := 0; start < len(frames); start += perSheet {
		end := start + perSheet
		if end > len(frames) {
			end = len(frames)
		}
		batch := frames[start:end]
		actualRows := (len(batch) + cols - 1) / cols
		canvasW := cols*cellW + (cols+1)*pad
		canvasH := actualRows*cellH + (actualRows+1)*pad

		canvas := image.NewRGBA(image.Rect(0, 0, canvasW, canvasH))
		draw.Draw(canvas, canvas.Bounds(), &image.Uniform{color.RGBA{15, 23, 42, 255}}, image.Point{}, draw.Src)

		for i, f := range batch {
			r := i / cols
			c := i % cols
			dx := pad + c*(cellW+pad)
			dy := pad + r*(cellH+pad)

			// 顶部 18px 深色时间标签条
			headerRect := image.Rect(dx, dy, dx+cellW, dy+labelH)
			draw.Draw(canvas, headerRect, &image.Uniform{color.RGBA{17, 24, 39, 255}}, image.Point{}, draw.Src)

			label := fmt.Sprintf("#%02d %s P%d", start+i+1, formatSecHMS(f.streamTS), f.page)
			drawPixelText(canvas, dx+4, dy+4, label, color.RGBA{250, 204, 21, 255})

			if f.sheetURL != "" && f.sheetURL != lastURL {
				rawBytes, _, fErr := a.mediaCache.GetOrFetchImage(ctx, f.sheetURL)
				if fErr == nil {
					if decoded, _, dErr := image.Decode(bytes.NewReader(rawBytes)); dErr == nil {
						lastURL = f.sheetURL
						lastImg = decoded
					}
				}
			}
			if lastImg != nil {
				// 下方 160x90 原始雪碧图画面
				dstRect := image.Rect(dx, dy+labelH, dx+cellW, dy+labelH+imgH)
				copyResizedNearest(canvas, dstRect, lastImg, image.Rect(f.x0, f.y0, f.x0+f.w, f.y0+f.h))
			}
		}

		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, canvas, &jpeg.Options{Quality: 84}); err != nil {
			return nil, err
		}
		b64Sheets = append(b64Sheets, base64.StdEncoding.EncodeToString(buf.Bytes()))
	}
	return b64Sheets, nil
}

func copyResizedNearest(dst *image.RGBA, dstRect image.Rectangle, src image.Image, srcRect image.Rectangle) {
	sw := srcRect.Dx()
	sh := srcRect.Dy()
	dw := dstRect.Dx()
	dh := dstRect.Dy()
	if sw <= 0 || sh <= 0 || dw <= 0 || dh <= 0 {
		return
	}
	sb := src.Bounds()
	for y := 0; y < dh; y++ {
		sy := srcRect.Min.Y + (y*sh)/dh
		if sy < sb.Min.Y || sy >= sb.Max.Y {
			continue
		}
		for x := 0; x < dw; x++ {
			sx := srcRect.Min.X + (x*sw)/dw
			if sx < sb.Min.X || sx >= sb.Max.X {
				continue
			}
			dst.Set(dstRect.Min.X+x, dstRect.Min.Y+y, src.At(sx, sy))
		}
	}
}

// 轻量 5x7 像素点阵字体（零外部依赖，绘制高对比度时间戳水印）
var pixelFont5x7 = map[rune][7]uint8{
	'0': {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E},
	'1': {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2': {0x0E, 0x11, 0x01, 0x06, 0x08, 0x10, 0x1F},
	'3': {0x1E, 0x01, 0x01, 0x0E, 0x01, 0x01, 0x1E},
	'4': {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02},
	'5': {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E},
	'6': {0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E},
	'7': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8': {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E},
	'9': {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C},
	':': {0x00, 0x04, 0x04, 0x00, 0x04, 0x04, 0x00},
	'#': {0x0A, 0x1F, 0x0A, 0x0A, 0x1F, 0x0A, 0x00},
	'P': {0x1E, 0x11, 0x11, 0x1E, 0x10, 0x10, 0x10},
	'T': {0x1F, 0x04, 0x04, 0x04, 0x04, 0x04, 0x04},
	'-': {0x00, 0x00, 0x00, 0x1F, 0x00, 0x00, 0x00},
	' ': {0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
}

func drawPixelText(img *image.RGBA, x, y int, text string, col color.RGBA) {
	cx := x
	for _, ch := range text {
		glyph, ok := pixelFont5x7[ch]
		if !ok {
			cx += 6
			continue
		}
		for row := 0; row < 7; row++ {
			bits := glyph[row]
			for colIdx := 0; colIdx < 5; colIdx++ {
				if (bits>>(4-colIdx))&1 == 1 {
					// 1x1 清晰像素 + 稍微加粗 1px 高度提升可读性
					px := cx + colIdx
					py := y + row
					if image.Pt(px, py).In(img.Bounds()) {
						img.SetRGBA(px, py, col)
					}
					if image.Pt(px, py+1).In(img.Bounds()) {
						img.SetRGBA(px, py+1, col)
					}
				}
			}
		}
		cx += 7
	}
}

func sampleUniformSubset(in []rawSpriteFrame, maxN int) []rawSpriteFrame {
	if len(in) <= maxN {
		return in
	}
	out := make([]rawSpriteFrame, 0, maxN)
	step := float64(len(in)-1) / float64(maxN-1)
	for k := 0; k < maxN; k++ {
		out = append(out, in[int(math.Round(float64(k)*step))])
	}
	return out
}

type PreparedFrameInfo struct {
	Index       int     `json:"index"`
	Page        int     `json:"page"`
	LocalTS     float64 `json:"local_ts"`
	StreamTS    float64 `json:"stream_ts"`
	HMS         string  `json:"hms"`
	RoomTitle   string  `json:"room_title,omitempty"`
	TitleChange bool    `json:"title_change,omitempty"`
}

type PreparedContactSheets struct {
	SessionID      uint                `json:"session_id"`
	StreamDate     string              `json:"stream_date"`
	Title          string              `json:"title"`
	BVID           string              `json:"bvid"`
	Duration       int                 `json:"duration"`
	MinStreamTS    float64             `json:"min_stream_ts"`
	MaxStreamTS    float64             `json:"max_stream_ts"`
	TotalRawFrames int                 `json:"total_raw_frames"`
	SampledFrames  int                 `json:"sampled_frames"`
	SiblingTitles  []string            `json:"sibling_titles"`
	TitleHints     []string            `json:"title_hints"`
	ChangePoints   []string            `json:"change_points"`
	SheetPaths     []string            `json:"sheet_paths"`
	Frames         []PreparedFrameInfo `json:"frames"`
}

// PrepareContactSheets 仅执行纯 Go 的 Stage 1+2（雪碧图解码 + dHash 视觉突变检测 + 5x5 带时间戳拼图落盘），
// 支持全片粗采（rangeEnd<=0）或指定时间区间 [rangeStart, rangeEnd] 的高密度精修切片，便于外部视觉客户端或 Claude Code 协作打标。
func (a *AIAutoTagService) PrepareContactSheets(
	ctx context.Context,
	sessionID uint,
	preferredBVID string,
	rangeStart float64,
	rangeEnd float64,
	maxFrames int,
) (*PreparedContactSheets, error) {
	if a.loadShot == nil {
		return nil, errors.New("雪碧图加载器未初始化")
	}
	var sess model.StreamSession
	if err := a.db.Preload("Videos.Parts").First(&sess, sessionID).Error; err != nil {
		return nil, fmt.Errorf("直播场次 #%d 不存在", sessionID)
	}
	if len(sess.Videos) == 0 {
		return nil, errors.New("该直播场次下没有任何视频源")
	}

	analysisVideos := selectAnalysisVideos(sess.Videos, preferredBVID)
	if len(analysisVideos) == 0 {
		return nil, errors.New("该直播场次下没有任何可用视频源")
	}
	for i := range analysisVideos {
		EnrichVideoTimeline(&analysisVideos[i])
		sort.Slice(analysisVideos[i].Parts, func(aIdx, bIdx int) bool {
			return analysisVideos[i].Parts[aIdx].Page < analysisVideos[i].Parts[bIdx].Page
		})
	}
	targetVideo := analysisVideos[0]

	titleHintsSet := make(map[string]bool)
	var titleHints []string
	var siblingTitles []string
	for i := range sess.Videos {
		v := &sess.Videos[i]
		siblingTitles = append(siblingTitles, fmt.Sprintf("[%s/%s] %s", v.SourceType, v.OwnerName, v.Title))
		for _, g := range ExtractTitleGameHintsWithRules(v.Title, a.cfg.TitleRulesForVideo(v.SourceType, v.OwnerMID)) {
			if !titleHintsSet[g] {
				titleHintsSet[g] = true
				titleHints = append(titleHints, g)
			}
		}
	}

	allFrames, err := a.extractAllRawFramesMulti(ctx, analysisVideos)
	if err != nil || len(allFrames) < 3 {
		if err != nil {
			return nil, err
		}
		return nil, errors.New("无法提取足够的雪碧图缩略帧")
	}

	minStreamTS := allFrames[0].streamTS
	maxStreamTS := allFrames[len(allFrames)-1].streamTS
	if vMin, vMax := analysisVideosBounds(analysisVideos); vMax > maxStreamTS {
		maxStreamTS = vMax
		if vMin < minStreamTS {
			minStreamTS = vMin
		}
	}

	if maxFrames <= 0 || maxFrames > 150 {
		maxFrames = 100
	}

	var sampled []rawSpriteFrame
	var changePoints []string
	subDir := fmt.Sprintf("session_%d", sessionID)
	if rangeEnd > rangeStart && rangeEnd > 0 {
		var window []rawSpriteFrame
		for _, f := range allFrames {
			if f.streamTS >= rangeStart && f.streamTS <= rangeEnd {
				window = append(window, f)
			}
		}
		if len(window) == 0 {
			return nil, fmt.Errorf("区间 [%.0f, %.0f] 内没有可用缩略帧", rangeStart, rangeEnd)
		}
		sampled = sampleUniformSubset(window, maxFrames)
		subDir = fmt.Sprintf("session_%d_win_%d_%d", sessionID, int(rangeStart), int(rangeEnd))
	} else {
		changeIndices := detectVisualChangePoints(allFrames, 18)
		for _, ci := range changeIndices {
			if ci >= 0 && ci < len(allFrames) {
				changePoints = append(changePoints, fmt.Sprintf("%s (%.0fs, P%d)", formatSecHMS(allFrames[ci].streamTS), allFrames[ci].streamTS, allFrames[ci].page))
			}
		}
		sampled = sampleCoarseFrames(allFrames, changeIndices, maxFrames)
	}

	sheetsB64, err := a.renderContactSheets(ctx, sampled, 5, 5)
	if err != nil || len(sheetsB64) == 0 {
		return nil, fmt.Errorf("生成缩略图拼图失败: %v", err)
	}

	outDir := filepath.Join(a.cfg.CacheDir, "ai_sheets", subDir)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, err
	}
	absDir, err := filepath.Abs(outDir)
	if err != nil {
		absDir = outDir
	}

	sheetPaths := make([]string, 0, len(sheetsB64))
	for i, b64 := range sheetsB64 {
		rawBytes, decErr := base64.StdEncoding.DecodeString(b64)
		if decErr != nil {
			continue
		}
		p := filepath.Join(absDir, fmt.Sprintf("sheet_%02d.jpg", i+1))
		if err := os.WriteFile(p, rawBytes, 0o644); err != nil {
			return nil, err
		}
		sheetPaths = append(sheetPaths, p)
	}

	frameInfos := make([]PreparedFrameInfo, 0, len(sampled))
	for i, f := range sampled {
		frameInfos = append(frameInfos, PreparedFrameInfo{
			Index:       i + 1,
			Page:        f.page,
			LocalTS:     float64(f.localTS),
			StreamTS:    f.streamTS,
			HMS:         formatSecHMS(f.streamTS),
			RoomTitle:   f.roomTitle,
			TitleChange: f.titleChg,
		})
	}

	return &PreparedContactSheets{
		SessionID:      sess.ID,
		StreamDate:     sess.StreamDate,
		Title:          sess.Title,
		BVID:           targetVideo.BVID,
		Duration:       targetVideo.Duration,
		MinStreamTS:    minStreamTS,
		MaxStreamTS:    maxStreamTS,
		TotalRawFrames: len(allFrames),
		SampledFrames:  len(sampled),
		SiblingTitles:  siblingTitles,
		TitleHints:     titleHints,
		ChangePoints:   changePoints,
		SheetPaths:     sheetPaths,
		Frames:         frameInfos,
	}, nil
}

func formatSecHMS(sec float64) string {
	s := int(math.Round(sec))
	if s < 0 {
		s = 0
	}
	h := s / 3600
	m := (s % 3600) / 60
	rem := s % 60
	return fmt.Sprintf("%02d:%02d:%02d", h, m, rem)
}
