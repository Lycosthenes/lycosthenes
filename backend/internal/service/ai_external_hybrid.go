package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"

	"biliup-clip/backend/internal/model"

	"github.com/google/uuid"
)

func (a *AIAutoTagService) canAffordAssistLLM(aiCfg AIConfig, ignoreBudget bool) bool {
	if ignoreBudget {
		return true
	}
	snap := a.GetQuotaSnapshot()
	if aiCfg.DailyMaxTokens > 0 && snap.Today.TotalTokens >= aiCfg.DailyMaxTokens {
		return false
	}
	if aiCfg.MonthlyMaxTokens > 0 && snap.Month.TotalTokens >= aiCfg.MonthlyMaxTokens {
		return false
	}
	if aiCfg.DailyBudget > 0 && snap.Today.Cost >= aiCfg.DailyBudget {
		return false
	}
	if aiCfg.MonthlyBudget > 0 && snap.Month.Cost >= aiCfg.MonthlyBudget {
		return false
	}
	return true
}

// recognizeExternal 外部识别引擎 + 可选辅助视觉 LLM 三路级联协同通道：
// - 通道 C：检测到 160x90 低清雪碧图且开启 assist_on_low_res 时，自动直连辅助视觉 LLM（防跨分辨率域偏移）；
// - 通道 A：480x270 且本地引擎全高置信 → $0 费用直接出稿；
// - 通道 B：480x270 但含未知段/低置信段 → 保留引擎高置信段与 ±5s 精切边界，仅抽取未知段 4~6 帧交辅助 LLM 定向补盲。
func (a *AIAutoTagService) recognizeExternal(
	ctx context.Context,
	sess *model.StreamSession,
	analysisVideos []model.Video,
	aiCfg AIConfig,
	opts AnalysisOptions,
	report analysisProgress,
) (analysisResult, error) {
	report("Stage 1/3：准备全分P雪碧图目录并检测画质规格...", 16)

	allTitles := make([]string, 0, len(sess.Videos)+1)
	seenTitle := map[string]bool{}
	for _, v := range sess.Videos {
		t := strings.TrimSpace(v.Title)
		if t != "" && !seenTitle[t] {
			seenTitle[t] = true
			allTitles = append(allTitles, t)
		}
	}
	if t := strings.TrimSpace(sess.Title); t != "" && !seenTitle[t] {
		allTitles = append(allTitles, t)
	}

	primary := analysisVideos[0]
	minOffset, maxEnd := analysisVideosBounds(analysisVideos)
	totalParts := 0
	for i := range analysisVideos {
		totalParts += len(analysisVideos[i].Parts)
	}
	parts := make([]ExternalAnalyzePart, 0, totalParts)
	lowResParts := 0
	hiResParts := 0
	seqPage := 1
	for i := range analysisVideos {
		v := &analysisVideos[i]
		shiftSec := int(math.Round(v.OffsetSec - minOffset))
		for j := range v.Parts {
			p := &v.Parts[j]
			shot, _ := a.loadShot(ctx, p)
			if shot != nil && shot.ImgXSize > 0 {
				if shot.ImgXSize <= 200 {
					lowResParts++
				} else {
					hiResParts++
				}
			}
			pageNum := p.Page
			if len(analysisVideos) > 1 {
				pageNum = seqPage
				seqPage++
			}
			parts = append(parts, ExternalAnalyzePart{
				BVID:        v.BVID,
				Page:        pageNum,
				CID:         p.CID,
				Duration:    p.Duration,
				StartOffset: shiftSec + p.StartOffset,
				PartTitle:   p.PartTitle,
				Videoshot:   shot,
			})
		}
	}

	assistCfg, hasAssist := aiCfg.AssistLLMConfig()
	assistAffordable := hasAssist && a.canAffordAssistLLM(aiCfg, opts.IgnoreBudget)

	// 通道 C：160x90 低清雪碧图域偏移保护（自动转辅助视觉 LLM 整场识别）
	isLowRes := lowResParts > 0 && lowResParts >= hiResParts
	if isLowRes && aiCfg.AssistOnLowRes && assistAffordable {
		log.Printf("🔀 [AIAutoTag:hybrid] session=%d (%s) detected 160x90 low-res sprites (%d/%d parts), routing to assist LLM %s/%s",
			sess.ID, sess.StreamDate, lowResParts, lowResParts+hiResParts, assistCfg.Provider, assistCfg.Model)
		report(fmt.Sprintf("检测到 160x90 低清雪碧图 (%d/%d 分P)，自动切换辅助视觉 LLM (%s) 防域偏移...",
			lowResParts, lowResParts+hiResParts, assistCfg.Model), 22)
		return a.recognizeLLM(ctx, sess, analysisVideos, assistCfg, opts, "external+assist:160x90", report)
	}

	reqDuration := primary.Duration
	if span := int(math.Round(maxEnd - minOffset)); len(analysisVideos) > 1 && span > reqDuration {
		reqDuration = span
	}
	reqBody := ExternalAnalyzeRequest{
		SessionID:  sess.ID,
		StreamDate: sess.StreamDate,
		Title:      sess.Title,
		AllTitles:  allTitles,
		BVID:       primary.BVID,
		SourceType: primary.SourceType,
		Variant:    primary.Variant,
		Duration:   reqDuration,
		OffsetSec:  minOffset,
		Parts:      parts,
	}

	report(fmt.Sprintf("Stage 2/3：正在调用本地视觉引擎 (%s) 分析 %d 个分P...", aiCfg.BaseURL, len(parts)), 42)
	extResp, err := a.callExternalAnalyze(ctx, aiCfg, reqBody)
	if err != nil {
		var uErr *upstreamAIError
		if !errors.As(err, &uErr) {
			err = &upstreamAIError{Kind: AIErrorProviderDown, Message: err.Error()}
		}
		return analysisResult{}, err
	}
	if len(extResp.Segments) == 0 {
		return analysisResult{}, errors.New("外部识别引擎未返回任何有效分段")
	}

	localGames := a.loadLocalGamesCatalog()
	segments := extResp.Segments

	// 通道 B：未知段 / 低置信段定向交辅助视觉 LLM 补盲（保留本地引擎高置信段及 ±5s 精切边界）
	var assistInTok, assistOutTok int64
	var assistSheets int
	patchedCount := 0
	targetIndices := findAssistPatchTargets(segments, aiCfg.AssistMinConfidence)
	if len(targetIndices) > 0 && assistAffordable {
		report(fmt.Sprintf("Stage 2.5/3：本地引擎检出 %d 个未知/低置信段，正抽取代表帧交辅助 LLM (%s) 定向补盲...",
			len(targetIndices), assistCfg.Model), 66)
		patchedSegs, patched, inTok, outTok, sheets, pErr := a.patchExternalSegmentsWithAssistLLM(
			ctx, sess, analysisVideos, parts, minOffset, segments, targetIndices, assistCfg, localGames,
		)
		assistInTok += inTok
		assistOutTok += outTok
		assistSheets += sheets
		if pErr != nil {
			log.Printf("⚠️ [AIAutoTag:hybrid] session=%d assist LLM patch failed (keeping engine segments): %v", sess.ID, pErr)
		} else if patched > 0 {
			segments = mergeAdjacentExternalSegments(patchedSegs)
			patchedCount = patched
		}
	}

	report(fmt.Sprintf("Stage 3/3：正在将 %d 个识别结果对齐到本地与游戏字典...", len(segments)), 86)
	gameByID := make(map[uint]model.Game, len(localGames))
	for _, g := range localGames {
		gameByID[g.ID] = g
	}

	drafts := make([]model.AIDraftSegment, 0, len(segments))
	for _, seg := range segments {
		if seg.EndTime <= seg.StartTime+5 {
			continue
		}
		if seg.GameID > 0 {
			if g, ok := gameByID[seg.GameID]; ok {
				gid := g.ID
				kind := seg.Kind
				if kind == "" {
					if g.Type == model.GameTypeCategory {
						kind = "category"
					} else {
						kind = "game"
					}
				}
				conf := seg.Confidence
				if conf <= 0 {
					conf = 85
				}
				drafts = append(drafts, model.AIDraftSegment{
					ID:            uuid.NewString(),
					StartTime:     math.Round(seg.StartTime),
					EndTime:       math.Round(seg.EndTime),
					Kind:          kind,
					GameName:      g.Name,
					Platform:      seg.Platform,
					SubTag:        strings.TrimSpace(seg.SubTag),
					Note:          strings.TrimSpace(seg.Note),
					Confidence:    conf,
					Evidence:      strings.TrimSpace(seg.Evidence),
					MatchSource:   "local",
					MatchedGameID: &gid,
					SuggestedName: g.Name,
					Status:        AIDraftStatusPending,
				})
				continue
			}
		}
		rawSeg := aiRawSegment{
			StartTime:  math.Round(seg.StartTime),
			EndTime:    math.Round(seg.EndTime),
			Kind:       seg.Kind,
			GameName:   seg.GameName,
			Platform:   seg.Platform,
			SubTag:     seg.SubTag,
			Note:       seg.Note,
			Confidence: seg.Confidence,
			Evidence:   seg.Evidence,
		}
		drafts = append(drafts, a.matchDraftToLibraries(ctx, rawSeg, localGames))
	}

	if len(drafts) == 0 {
		return analysisResult{}, errors.New("外部识别引擎分段过滤后为空")
	}

	modelName := strings.TrimSpace(extResp.Model)
	if modelName == "" {
		modelName = aiCfg.Model
	}
	summary := strings.TrimSpace(extResp.Summary)
	if summary == "" {
		summary = fmt.Sprintf("外部识别引擎完成分析，共生成 %d 个建议分段。", len(drafts))
	}
	if patchedCount > 0 {
		modelName = fmt.Sprintf("%s+%s", modelName, assistCfg.Model)
		summary = fmt.Sprintf("[引擎+LLM协同·补盲 %d 段] %s", patchedCount, summary)
	}
	estCost := aiCfg.EstimateCost(assistInTok, assistOutTok)
	return analysisResult{
		Provider: AIProviderExternal, Model: modelName, Summary: summary, Drafts: drafts,
		FramesAnalyzed: extResp.FramesAnalyzed, SheetsCount: assistSheets,
		InputTokens: assistInTok, OutputTokens: assistOutTok, EstimatedCost: estCost,
	}, nil
}

// findAssistPatchTargets 找出外部视觉引擎中需要交由辅助 LLM 定向补盲的片段下标
func findAssistPatchTargets(segments []ExternalAnalyzeSegment, minConfidence int) []int {
	if minConfidence < 30 || minConfidence > 95 {
		minConfidence = 65
	}
	var targets []int
	for i, seg := range segments {
		if seg.EndTime-seg.StartTime < 30 {
			continue
		}
		if seg.GameID == 0 || isUnconfirmedPlaceholderName(seg.GameName) || (seg.Confidence > 0 && seg.Confidence < minConfidence) {
			targets = append(targets, i)
		}
	}
	return targets
}

// mergeAdjacentExternalSegments 辅助 LLM 补盲后重新合并相邻同名且间隔 <= 120s 的非占位片段
func mergeAdjacentExternalSegments(in []ExternalAnalyzeSegment) []ExternalAnalyzeSegment {
	out := make([]ExternalAnalyzeSegment, 0, len(in))
	for _, seg := range in {
		if len(out) > 0 {
			prev := &out[len(out)-1]
			sameGame := (prev.GameID > 0 && prev.GameID == seg.GameID) ||
				(strings.EqualFold(strings.TrimSpace(prev.GameName), strings.TrimSpace(seg.GameName)) &&
					!isUnconfirmedPlaceholderName(seg.GameName))
			if sameGame && seg.StartTime-prev.EndTime <= 120 {
				if seg.EndTime > prev.EndTime {
					prev.EndTime = seg.EndTime
				}
				if seg.Confidence > prev.Confidence {
					prev.Confidence = seg.Confidence
				}
				if prev.GameID == 0 && seg.GameID > 0 {
					prev.GameID = seg.GameID
				}
				if prev.SubTag == "" && seg.SubTag != "" {
					prev.SubTag = seg.SubTag
				}
				continue
			}
		}
		out = append(out, seg)
	}
	return out
}

type aiAssistPatchItem struct {
	SegmentIndex int    `json:"segment_index"`
	Evidence     string `json:"evidence"`
	Kind         string `json:"kind"`
	GameName     string `json:"game_name"`
	Platform     string `json:"platform"`
	SubTag       string `json:"sub_tag"`
	Note         string `json:"note"`
	Confidence   int    `json:"confidence"`
}

type aiAssistPatchResponse struct {
	Items []aiAssistPatchItem `json:"items"`
}

func assistPatchOutputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"items"},
		"properties": map[string]any{
			"items": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"required":             []string{"segment_index", "evidence", "kind", "game_name", "platform", "sub_tag", "note", "confidence"},
					"properties": map[string]any{
						"segment_index": map[string]any{"type": "integer"},
						"evidence":      map[string]any{"type": "string"},
						"kind":          map[string]any{"type": "string", "enum": []string{"game", "category"}},
						"game_name":     map[string]any{"type": "string"},
						"platform":      map[string]any{"type": "string"},
						"sub_tag":       map[string]any{"type": "string"},
						"note":          map[string]any{"type": "string"},
						"confidence":    map[string]any{"type": "integer"},
					},
				},
			},
		},
	}
}

// collectSpriteFrameRefsForWindow 从已加载的 ExternalAnalyzePart 元数据中抽取某时间段内最多 maxN 帧的雪碧图坐标（无需提前解码整场图片）
func collectSpriteFrameRefsForWindow(parts []ExternalAnalyzePart, minOffset, startTS, endTS float64, maxN int) []rawSpriteFrame {
	dur := endTS - startTS
	trim := math.Min(15, dur*0.08)
	winStart := startTS + trim
	winEnd := endTS - trim
	if winEnd <= winStart {
		winStart, winEnd = startTS, endTS
	}
	var pool []rawSpriteFrame
	for _, p := range parts {
		shot := p.Videoshot
		if shot == nil || len(shot.Images) == 0 || shot.ImgXSize <= 0 || shot.ImgYSize <= 0 {
			continue
		}
		partStart := minOffset + float64(p.StartOffset)
		partEnd := partStart + float64(p.Duration)
		if partEnd < winStart || partStart > winEnd {
			continue
		}
		perSheet := shot.ImgXLen * shot.ImgYLen
		if perSheet <= 0 {
			perSheet = 100
		}
		for idx, localTS := range shot.Index {
			if idx > 0 && localTS == shot.Index[idx-1] {
				continue
			}
			ts := partStart + float64(localTS)
			if ts < winStart || ts > winEnd {
				continue
			}
			sheetIdx := idx / perSheet
			if sheetIdx >= len(shot.Images) {
				break
			}
			inSheet := idx % perSheet
			col := inSheet % shot.ImgXLen
			row := inSheet / shot.ImgXLen
			pool = append(pool, rawSpriteFrame{
				page:      p.Page,
				localTS:   localTS,
				videoTS:   float64(p.StartOffset) + float64(localTS),
				streamTS:  ts,
				sheetURL:  shot.Images[sheetIdx],
				x0:        col * shot.ImgXSize,
				y0:        row * shot.ImgYSize,
				w:         shot.ImgXSize,
				h:         shot.ImgYSize,
				partTitle: p.PartTitle,
			})
		}
	}
	if len(pool) == 0 {
		return nil
	}
	sort.Slice(pool, func(i, j int) bool { return pool[i].streamTS < pool[j].streamTS })
	return sampleUniformSubset(pool, maxN)
}

func (a *AIAutoTagService) patchExternalSegmentsWithAssistLLM(
	ctx context.Context,
	sess *model.StreamSession,
	analysisVideos []model.Video,
	parts []ExternalAnalyzePart,
	minOffset float64,
	segments []ExternalAnalyzeSegment,
	targetIndices []int,
	assistCfg AIConfig,
	localGames []model.Game,
) ([]ExternalAnalyzeSegment, int, int64, int64, int, error) {
	// 单次最多定向补盲 8 个未知/低置信段，每段抽 4~5 帧，通常 1~2 张拼图即可覆盖全场盲区
	maxTargets := len(targetIndices)
	if maxTargets > 8 {
		maxTargets = 8
	}
	framesPerSeg := 5
	if maxTargets >= 6 {
		framesPerSeg = 4
	}

	var patchFrames []rawSpriteFrame
	var segDescs []string
	validTargets := map[int]bool{}

	for _, segIdx := range targetIndices[:maxTargets] {
		seg := segments[segIdx]
		picked := collectSpriteFrameRefsForWindow(parts, minOffset, seg.StartTime, seg.EndTime, framesPerSeg)
		if len(picked) == 0 {
			continue
		}
		validTargets[segIdx] = true
		startNum := len(patchFrames) + 1
		patchFrames = append(patchFrames, picked...)
		endNum := len(patchFrames)

		var pairs []string
		for k, pf := range picked {
			pairs = append(pairs, fmt.Sprintf("#%02d=%s", startNum+k, formatSecHMS(pf.streamTS)))
		}
		neighborHint := ""
		if segIdx > 0 {
			neighborHint += fmt.Sprintf("前一段=%s(%s~%s)", segments[segIdx-1].GameName, formatSecHMS(segments[segIdx-1].StartTime), formatSecHMS(segments[segIdx-1].EndTime))
		}
		if segIdx+1 < len(segments) {
			if neighborHint != "" {
				neighborHint += "；"
			}
			neighborHint += fmt.Sprintf("后一段=%s(%s~%s)", segments[segIdx+1].GameName, formatSecHMS(segments[segIdx+1].StartTime), formatSecHMS(segments[segIdx+1].EndTime))
		}
		segDescs = append(segDescs, fmt.Sprintf(
			"- segment_index=%d | 时间 %s ~ %s (%.1f分钟) | 本地引擎初判: %q (conf=%d) | 邻接上下文: %s | 对应截图 #%02d~#%02d (%s)",
			segIdx, formatSecHMS(seg.StartTime), formatSecHMS(seg.EndTime), (seg.EndTime-seg.StartTime)/60.0,
			seg.GameName, seg.Confidence, neighborHint, startNum, endNum, strings.Join(pairs, ", "),
		))
	}

	if len(patchFrames) == 0 {
		return segments, 0, 0, 0, 0, nil
	}

	// 未知段数量少，使用 240x135 更高清拼图网格方便辨认游戏 UI 与文字
	sheets, err := a.renderContactSheetsSized(ctx, patchFrames, 5, 4, 240, 135)
	if err != nil || len(sheets) == 0 {
		return segments, 0, 0, 0, 0, fmt.Errorf("生成补盲拼图失败: %w", err)
	}

	var siblingTitles []string
	var titleHints []string
	seenHint := map[string]bool{}
	for _, v := range sess.Videos {
		siblingTitles = append(siblingTitles, fmt.Sprintf("[%s/%s] %s", v.SourceType, v.OwnerName, v.Title))
		for _, h := range ExtractTitleGameHintsWithRules(v.Title, a.cfg.TitleRulesForVideo(v.SourceType, v.OwnerMID)) {
			if !seenHint[h] {
				seenHint[h] = true
				titleHints = append(titleHints, h)
			}
		}
	}

	upName := ""
	if a.cfg != nil {
		upName = strings.TrimSpace(a.cfg.TargetUPNameSnapshot())
	}
	systemPrompt := buildAutoTagSystemPrompt(upName, assistCfg.CustomPrompt, localGames)

	var sb strings.Builder
	sb.WriteString("本地视觉引擎已完成本场直播的时间边界切分（±5秒精度），但以下少量片段为库外游戏或置信度偏低，请你根据对应代表帧截图为这些片段精准定名：\n")
	sb.WriteString(fmt.Sprintf("- 直播日期：%s（请严格遵守发售日防穿越规则）\n", sess.StreamDate))
	if len(siblingTitles) > 0 {
		sb.WriteString("- 同场次视频标题：\n")
		for _, t := range siblingTitles {
			sb.WriteString("  * " + t + "\n")
		}
	}
	if len(titleHints) > 0 {
		sb.WriteString(fmt.Sprintf("- 标题弱参考词：%s\n", strings.Join(titleHints, "、")))
	}
	if partHints := buildPartTitleHints(analysisVideos); len(partHints) > 0 {
		sb.WriteString("- 分P标题弱参考线索（含历史录播人工记录，须以真实画面为准）：\n")
		for _, ph := range partHints {
			sb.WriteString(ph + "\n")
		}
	}
	sb.WriteString("\n待补盲片段列表（每个 segment_index 必须返回一条对应结果；若为某款游戏的选人/大厅/OB/复盘，请直接归入该游戏名；若确实无法辨认则保持 \"未知游戏（待确认）\"）：\n")
	for _, line := range segDescs {
		sb.WriteString(line + "\n")
	}
	sb.WriteString("\n只返回严格 JSON：{\"items\":[{\"segment_index\":2,\"evidence\":\"可见底部血条与左侧卡牌手牌，为杀戮尖塔战斗界面\",\"kind\":\"game\",\"game_name\":\"杀戮尖塔\",\"platform\":\"Steam\",\"sub_tag\":\"\",\"note\":\"\",\"confidence\":92}]}")

	rawJSON, inTok, outTok, err := a.callVisionLLMJSON(ctx, assistCfg, systemPrompt, sb.String(), sheets, assistPatchOutputSchema())
	if err != nil {
		return segments, 0, inTok, outTok, len(sheets), err
	}
	var resp aiAssistPatchResponse
	if err := unmarshalLooseJSON(rawJSON, &resp); err != nil {
		return segments, 0, inTok, outTok, len(sheets), fmt.Errorf("解析辅助 LLM 补盲 JSON 失败: %w", err)
	}

	out := make([]ExternalAnalyzeSegment, len(segments))
	copy(out, segments)
	patched := 0
	for _, item := range resp.Items {
		if !validTargets[item.SegmentIndex] || item.SegmentIndex < 0 || item.SegmentIndex >= len(out) {
			continue
		}
		name := strings.TrimSpace(item.GameName)
		if name == "" {
			continue
		}
		orig := out[item.SegmentIndex]
		conf := item.Confidence
		if conf < 0 {
			conf = 0
		}
		if conf > 100 {
			conf = 100
		}
		// 若辅助 LLM 也无法确认且原引擎已有合理标签，保留原标签；否则更新
		if isUnconfirmedPlaceholderName(name) && orig.GameID > 0 && !isUnconfirmedPlaceholderName(orig.GameName) {
			continue
		}
		// 仅接受有一定把握的补盲命名，或对未知占位段补充画面特征 evidence/note
		if !isUnconfirmedPlaceholderName(name) && conf < 50 {
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(item.Kind))
		if kind != "category" {
			kind = "game"
		}
		out[item.SegmentIndex].GameID = 0 // 交由后续 matchDraftToLibraries 统一对齐本地库/Steam/Bangumi
		out[item.SegmentIndex].Kind = kind
		out[item.SegmentIndex].GameName = name
		out[item.SegmentIndex].Platform = strings.TrimSpace(item.Platform)
		out[item.SegmentIndex].SubTag = strings.TrimSpace(item.SubTag)
		out[item.SegmentIndex].Note = strings.TrimSpace(item.Note)
		if conf > 0 {
			out[item.SegmentIndex].Confidence = conf
		}
		ev := strings.TrimSpace(item.Evidence)
		if ev != "" {
			out[item.SegmentIndex].Evidence = "[LLM补盲] " + ev
		} else {
			out[item.SegmentIndex].Evidence = "[LLM补盲] 由辅助视觉模型识别并保留本地引擎±5s边界"
		}
		patched++
	}
	return out, patched, inTok, outTok, len(sheets), nil
}

type ImportDraftInput struct {
	BVID           string         `json:"bvid"`
	Model          string         `json:"model"`
	Summary        string         `json:"summary"`
	FramesAnalyzed int            `json:"frames_analyzed"`
	SheetsCount    int            `json:"sheets_count"`
	Segments       []aiRawSegment `json:"segments"`
}

// ImportAnalysisDrafts 将外部视觉分析（例如 Claude Code 直接读图）产出的结构化分段结果
// 经过 4 库匹配（本地库 -> Steam -> Bangumi 多平台 -> 自定义预览）落库为待审核 AI 草稿，供工作台预览与一键采纳。
func (a *AIAutoTagService) ImportAnalysisDrafts(ctx context.Context, sessionID uint, in ImportDraftInput) (*model.AIAnalysisJob, error) {
	var sess model.StreamSession
	if err := a.db.Preload("Videos.Parts").First(&sess, sessionID).Error; err != nil {
		return nil, fmt.Errorf("直播场次 #%d 不存在", sessionID)
	}
	if len(in.Segments) == 0 {
		return nil, errors.New("至少需要 1 个有效草稿片段")
	}

	analysisVideos := selectAnalysisVideos(sess.Videos, in.BVID)
	for i := range analysisVideos {
		EnrichVideoTimeline(&analysisVideos[i])
	}
	targetVideo := pickBestAnalysisVideo(sess.Videos, in.BVID)
	minTS, maxTS := analysisVideosBounds(analysisVideos)
	if maxTS <= 0 {
		maxTS = 86400
	}
	cleaned := normalizeRawSegments(in.Segments, minTS, maxTS)
	if len(cleaned) == 0 {
		return nil, errors.New("分段时间戳无效或区间过短（需 > 10s）")
	}

	var localGames []model.Game
	a.db.Order("parent_id ASC, id ASC").Find(&localGames)

	drafts := make([]model.AIDraftSegment, 0, len(cleaned))
	for _, seg := range cleaned {
		if isUnconfirmedPlaceholderName(seg.GameName) {
			// 未确认的未知片段严禁触发 Steam/Bangumi 模糊匹配或自动建档，保留 MatchedGameID=nil 等待人工在工作台点「指定游戏」
			drafts = append(drafts, model.AIDraftSegment{
				ID:            uuid.NewString(),
				StartTime:     seg.StartTime,
				EndTime:       seg.EndTime,
				Kind:          seg.Kind,
				GameName:      seg.GameName,
				SuggestedName: seg.GameName,
				Platform:      seg.Platform,
				SubTag:        seg.SubTag,
				Note:          seg.Note,
				Confidence:    seg.Confidence,
				Evidence:      seg.Evidence,
				MatchSource:   "unconfirmed",
				Status:        AIDraftStatusPending,
			})
			continue
		}
		d := a.matchDraftToLibraries(ctx, seg, localGames)
		// 立即确保该草稿对应的游戏实体已入库（含 Steam / Bangumi 精准封面），使 AI 草稿可直接展示在主页游戏陈列馆
		if d.MatchedGameID == nil {
			if g, gErr := a.ensureDraftGame(ctx, &d); gErr == nil && g != nil {
				gid := g.ID
				d.MatchedGameID = &gid
				d.MatchedGame = g
				localGames = append(localGames, *g)
			}
		}
		drafts = append(drafts, d)
	}

	drafts = clipDraftsToRecordings(drafts, sess.Videos)
	if len(drafts) == 0 {
		return nil, errors.New("草稿与已收录的录像没有交集")
	}
	draftsBytes, err := json.Marshal(drafts)
	if err != nil {
		return nil, err
	}

	modelName := strings.TrimSpace(in.Model)
	if modelName == "" {
		modelName = a.activeModel()
	}

	job := model.AIAnalysisJob{
		SessionID:      sessionID,
		BVID:           targetVideo.BVID,
		Status:         AIJobStatusDone,
		Stage:          fmt.Sprintf("分析完成：生成 %d 个草稿片段，待人工预览采纳", len(drafts)),
		Progress:       100,
		Model:          modelName,
		Summary:        strings.TrimSpace(in.Summary),
		DraftsJSON:     string(draftsBytes),
		FramesAnalyzed: in.FramesAnalyzed,
		SheetsCount:    in.SheetsCount,
	}
	if err := a.db.Create(&job).Error; err != nil {
		return nil, err
	}
	a.hydrateJobDrafts(&job)
	return &job, nil
}
