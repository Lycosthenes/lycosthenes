package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"strings"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/observability"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

func (a *AIAutoTagService) recognizeLLM(
	ctx context.Context,
	sess *model.StreamSession,
	analysisVideos []model.Video,
	aiCfg AIConfig,
	opts AnalysisOptions,
	routeTag string,
	report analysisProgress,
) (analysisResult, error) {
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

	// 2. 拉取雪碧图并计算每帧 256-bit dHash
	report("Stage 1/4：解码雪碧图并执行本地视觉突变点检测...", 18)
	allFrames, err := a.extractAllRawFramesMulti(ctx, analysisVideos)
	if err != nil {
		return analysisResult{}, err
	}
	if len(allFrames) < 3 {
		return analysisResult{}, errors.New("无法提取足够的雪碧图缩略帧")
	}

	minStreamTS := allFrames[0].streamTS
	maxStreamTS := allFrames[len(allFrames)-1].streamTS
	if vMin, vMax := analysisVideosBounds(analysisVideos); vMax > maxStreamTS {
		maxStreamTS = vMax
		if vMin < minStreamTS {
			minStreamTS = vMin
		}
	}

	// 本地视觉突变检测 + 智能粗采样（最多 100 帧 = 4 张 5x5 拼图）
	changeIndices := detectVisualChangePoints(allFrames, 18)
	sampled := sampleCoarseFrames(allFrames, changeIndices, 100)

	report(fmt.Sprintf("Stage 2/4：生成 %d 帧带时间戳网格拼图，准备发送给视觉大模型...", len(sampled)), 34)
	coarseSheets, err := a.renderContactSheets(ctx, sampled, 5, 5)
	if err != nil || len(coarseSheets) == 0 {
		return analysisResult{}, fmt.Errorf("生成缩略图拼图失败: %v", err)
	}

	// 3. 构建本地已知游戏库上下文（动态注入目标主播名与后台自定义 Prompt 补充）
	localGames := a.loadLocalGamesCatalog()
	upName := ""
	if a.cfg != nil {
		upName = strings.TrimSpace(a.cfg.TargetUPNameSnapshot())
	}
	systemPrompt := buildAutoTagSystemPrompt(upName, aiCfg.CustomPrompt, localGames)
	userPrompt := buildCoarseUserPrompt(sess, analysisVideos, siblingTitles, titleHints, sampled, changeIndices, allFrames, minStreamTS, maxStreamTS)

	report(fmt.Sprintf("Stage 3/4：%s (%s) 正在视觉识别 %d 张拼图（%d 帧）...", aiCfg.Model, aiCfg.Provider, len(coarseSheets), len(sampled)), 50)

	coarseJSON, inTok1, outTok1, err := a.callVisionLLMJSON(ctx, aiCfg, systemPrompt, userPrompt, coarseSheets, coarseOutputSchema())
	if err != nil {
		return analysisResult{}, err
	}

	var coarseResp aiCoarseResponse
	if err := unmarshalLooseJSON(coarseJSON, &coarseResp); err != nil {
		return analysisResult{}, fmt.Errorf("解析 AI 返回的结构化片段失败: %v", err)
	}
	if len(coarseResp.Segments) == 0 {
		return analysisResult{}, errors.New("AI 未能从缩略图中识别出有效分段，请稍后重试")
	}

	// 规整化粗筛分段
	segments := normalizeRawSegments(coarseResp.Segments, minStreamTS, maxStreamTS)

	totalIn := inTok1
	totalOut := outTok1
	totalSheets := len(coarseSheets)

	// 4. Stage 3b：对游戏切换边界做高密度逐帧精修（若 Stage 1 已耗尽剩余预算则自动跳过精修保留粗结果）
	if len(segments) >= 2 && a.canAffordRefine(aiCfg, totalIn, totalOut, opts.IgnoreBudget) {
		report(fmt.Sprintf("Stage 3.5/4：对 %d 个切换边界生成高密度逐帧图进行精准卡点...", len(segments)-1), 72)
		refined, inTok2, outTok2, extraSheets := a.refineSegmentBoundaries(ctx, aiCfg, systemPrompt, segments, allFrames)
		totalIn += inTok2
		totalOut += outTok2
		totalSheets += extraSheets
		if len(refined) > 0 {
			segments = normalizeRawSegments(refined, minStreamTS, maxStreamTS)
		}
	}

	// 5. Stage 4：四库联动自动实体匹配（本地库 → Steam → Bangumi 多平台 → Modrinth）
	report(fmt.Sprintf("Stage 4/4：正在为 %d 个草稿匹配 Steam / 主机 / 整合包游戏库...", len(segments)), 88)
	drafts := make([]model.AIDraftSegment, 0, len(segments))
	for _, seg := range segments {
		d := a.matchDraftToLibraries(ctx, seg, localGames)
		drafts = append(drafts, d)
	}

	estCost := aiCfg.EstimateCost(totalIn, totalOut)
	summary := strings.TrimSpace(coarseResp.Summary)
	if summary == "" {
		summary = fmt.Sprintf("已完成全场 %s 视觉分析，共识别出 %d 个建议片段。", formatSecHMS(maxStreamTS-minStreamTS), len(drafts))
	}
	modelLabel := aiCfg.Model
	providerLabel := aiCfg.Provider
	if routeTag != "" {
		summary = "[引擎+LLM协同·160x90低清直连] " + summary
		modelLabel = routeTag + "/" + aiCfg.Model
		providerLabel = AIProviderExternal
	}

	return analysisResult{
		Provider: providerLabel, Model: modelLabel, Summary: summary, Drafts: drafts,
		FramesAnalyzed: len(sampled), SheetsCount: totalSheets,
		InputTokens: totalIn, OutputTokens: totalOut, EstimatedCost: estCost,
	}, nil
}

func (a *AIAutoTagService) canAffordRefine(aiCfg AIConfig, curIn, curOut int64, ignoreBudget bool) bool {
	if ignoreBudget || aiCfg.Provider == AIProviderExternal {
		return true
	}
	snap := a.GetQuotaSnapshot()
	curTok := curIn + curOut
	curCost := aiCfg.EstimateCost(curIn, curOut)
	if aiCfg.DailyMaxTokens > 0 && snap.Today.TotalTokens+curTok >= aiCfg.DailyMaxTokens {
		return false
	}
	if aiCfg.MonthlyMaxTokens > 0 && snap.Month.TotalTokens+curTok >= aiCfg.MonthlyMaxTokens {
		return false
	}
	if aiCfg.DailyBudget > 0 && snap.Today.Cost+curCost >= aiCfg.DailyBudget {
		return false
	}
	if aiCfg.MonthlyBudget > 0 && snap.Month.Cost+curCost >= aiCfg.MonthlyBudget {
		return false
	}
	return true
}

func (a *AIAutoTagService) refineSegmentBoundaries(
	ctx context.Context,
	aiCfg AIConfig,
	systemPrompt string,
	segments []aiRawSegment,
	allFrames []rawSpriteFrame,
) ([]aiRawSegment, int64, int64, int) {
	maxTransitions := len(segments) - 1
	if maxTransitions <= 0 {
		return segments, 0, 0, 0
	}
	if maxTransitions > 6 {
		maxTransitions = 6
	}

	var refineFrames []rawSpriteFrame
	var descLines []string
	for tIdx := 0; tIdx < maxTransitions; tIdx++ {
		boundaryTS := segments[tIdx].EndTime
		// 在 [boundaryTS-130s, boundaryTS+130s] 内抽取最多 8 帧连续原始画面
		var local []rawSpriteFrame
		for _, f := range allFrames {
			if f.streamTS >= boundaryTS-130 && f.streamTS <= boundaryTS+130 {
				local = append(local, f)
			}
		}
		if len(local) == 0 {
			continue
		}
		picked := sampleUniformSubset(local, 8)
		startNum := len(refineFrames) + 1
		refineFrames = append(refineFrames, picked...)
		endNum := len(refineFrames)

		var pairs []string
		for k, pf := range picked {
			pairs = append(pairs, fmt.Sprintf("#%02d=%.0fs(%s)", startNum+k, pf.streamTS, formatSecHMS(pf.streamTS)))
		}
		descLines = append(descLines, fmt.Sprintf(
			"切换点 T%d：从「%s」切到「%s」（粗估时刻 %.0fs / %s），对应拼图 #%02d~#%02d：%s",
			tIdx, segments[tIdx].GameName, segments[tIdx+1].GameName,
			boundaryTS, formatSecHMS(boundaryTS), startNum, endNum, strings.Join(pairs, ", "),
		))
	}

	if len(refineFrames) == 0 {
		return segments, 0, 0, 0
	}

	sheets, err := a.renderContactSheets(ctx, refineFrames, 5, 5)
	if err != nil || len(sheets) == 0 {
		return segments, 0, 0, 0
	}

	userPrompt := "下面是每个游戏切换边界前后 ±2 分钟的连续高密度逐帧截图，请按以下三态裁切原则为每个切换点选出【新游戏/新环节正式开始的第一帧】精确秒数（refined_ts）：\n" +
		"- 跳过两段之间夹杂的纯黑加载帧与桌面/OBS/浏览器切换过渡帧，不要把前一段的桌面或黑屏算入新段；\n" +
		"- 新游戏起点选首次出现新游戏画面（含启动 Logo、标题主菜单、选人或客户端大厅）的第一帧；\n" +
		"- 若后段是「杂谈 / 读评论」或「待机 / 中场休息」，则选首次进入桌面/浏览器或黑屏挂机的第一帧。\n\n" +
		strings.Join(descLines, "\n") +
		"\n\n请只返回 JSON：{\"boundaries\":[{\"transition_index\":0,\"refined_ts\":1230,\"reason\":\"跳过#03-#04黑屏与桌面切换，#05首次出现新游戏主界面\"}]}"

	rawJSON, inTok, outTok, err := a.callVisionLLMJSON(ctx, aiCfg, systemPrompt, userPrompt, sheets, refineOutputSchema())
	if err != nil {
		log.Printf("⚠️ [AIAutoTag] boundary refine skipped: %v", err)
		return segments, inTok, outTok, len(sheets)
	}

	var refResp aiRefineResponse
	if err := unmarshalLooseJSON(rawJSON, &refResp); err != nil {
		return segments, inTok, outTok, len(sheets)
	}

	out := make([]aiRawSegment, len(segments))
	copy(out, segments)
	for _, b := range refResp.Boundaries {
		ti := b.TransitionIndex
		if ti < 0 || ti >= len(out)-1 {
			continue
		}
		// 仅接受落在合理窗口内（±180s 且不倒挂相邻段）的精修值
		orig := segments[ti].EndTime
		if math.Abs(b.RefinedTS-orig) <= 180 &&
			b.RefinedTS > out[ti].StartTime+20 &&
			b.RefinedTS < out[ti+1].EndTime-20 {
			out[ti].EndTime = b.RefinedTS
			out[ti+1].StartTime = b.RefinedTS
		}
	}
	return out, inTok, outTok, len(sheets)
}

// callClaudeVisionJSON 使用官方 Anthropic Go SDK v2 流式调用视觉模型（支持 Adaptive Thinking + Structured Outputs + Prompt Caching）
func (a *AIAutoTagService) callClaudeVisionJSON(
	ctx context.Context,
	systemPrompt string,
	userPrompt string,
	jpegBase64List []string,
	jsonSchema map[string]any,
) (string, int64, int64, error) {
	ctx = observability.WithOperation(ctx, observability.ProviderAI, "anthropic_messages")
	client, usingCustomBase := a.buildAnthropicClient(AIConfig{}, "anthropic_messages")
	modelID := anthropic.Model(a.activeModel())

	// 1. 直连官方 Claude API 时使用 Beta Messages + Server-side Refusal Fallback + Structured Output + Adaptive Thinking
	if !usingCustomBase {
		text, inTok, outTok, err := a.streamBetaVision(ctx, &client, modelID, systemPrompt, userPrompt, jpegBase64List, jsonSchema)
		if err == nil {
			return text, inTok, outTok, nil
		}
		var apiErr *anthropic.Error
		if !errors.As(err, &apiErr) || apiErr.StatusCode != 400 {
			return "", inTok, outTok, formatAnthropicErr(err)
		}
		log.Printf("⚠️ [AIAutoTag] Beta structured request returned 400, falling back to standard streaming: %v", err)
	}

	// 2. 标准 Messages 流式调用（兼容官方 API 及自定义中转代理）
	text, inTok, outTok, err := a.streamStandardVision(ctx, &client, modelID, systemPrompt, userPrompt, jpegBase64List, jsonSchema, true)
	if err == nil {
		return text, inTok, outTok, nil
	}
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) && apiErr.StatusCode == 400 {
		// 某些代理暂不支持 output_config.format 或 adaptive thinking，自动降级为纯文本 JSON 流式调用
		log.Printf("⚠️ [AIAutoTag] Proxy returned 400 on structured/thinking config, retrying plain streaming JSON")
		text2, in2, out2, err2 := a.streamStandardVision(ctx, &client, modelID, systemPrompt, userPrompt, jpegBase64List, nil, false)
		if err2 != nil {
			return "", in2, out2, formatAnthropicErr(err2)
		}
		return text2, in2, out2, nil
	}
	return "", inTok, outTok, formatAnthropicErr(err)
}

func (a *AIAutoTagService) streamBetaVision(
	ctx context.Context,
	client *anthropic.Client,
	modelID anthropic.Model,
	systemPrompt string,
	userPrompt string,
	jpegBase64List []string,
	jsonSchema map[string]any,
) (string, int64, int64, error) {
	blocks := make([]anthropic.BetaContentBlockParamUnion, 0, len(jpegBase64List)+1)
	for _, b64 := range jpegBase64List {
		blocks = append(blocks, anthropic.NewBetaImageBlock(anthropic.BetaBase64ImageSourceParam{
			Data:      b64,
			MediaType: anthropic.BetaBase64ImageSourceMediaTypeImageJPEG,
		}))
	}
	blocks = append(blocks, anthropic.NewBetaTextBlock(userPrompt))

	adaptive := anthropic.BetaThinkingConfigAdaptiveParam{
		Display: anthropic.BetaThinkingConfigAdaptiveDisplayOmitted,
	}
	params := anthropic.BetaMessageNewParams{
		Model:     modelID,
		MaxTokens: 16000,
		Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
		Fallbacks: anthropic.BetaFallbacksParamOfDefault(),
		Thinking:  anthropic.BetaThinkingConfigParamUnion{OfAdaptive: &adaptive},
		OutputConfig: anthropic.BetaOutputConfigParam{
			Effort: anthropic.BetaOutputConfigEffortHigh,
			Format: anthropic.BetaJSONOutputFormatParam{
				Schema: jsonSchema,
			},
		},
		System: []anthropic.BetaTextBlockParam{{
			Text:         systemPrompt,
			CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
		}},
		Messages: []anthropic.BetaMessageParam{
			anthropic.NewBetaUserMessage(blocks...),
		},
	}

	var resp *http.Response
	stream := client.Beta.Messages.NewStreaming(ctx, params, option.WithResponseInto(&resp))
	defer stream.Close()
	msg := anthropic.BetaMessage{}
	for stream.Next() {
		if err := msg.Accumulate(stream.Current()); err != nil {
			observability.MarkProviderError(resp)
			return "", 0, 0, err
		}
	}
	if err := stream.Err(); err != nil {
		observability.MarkProviderError(resp)
		return "", 0, 0, err
	}
	if msg.StopReason == anthropic.BetaStopReasonRefusal {
		observability.MarkProviderError(resp)
		return "", msg.Usage.InputTokens, msg.Usage.OutputTokens, fmt.Errorf("模型拒绝了该视觉请求 (%s)", msg.StopDetails.Category)
	}
	var out strings.Builder
	for _, blk := range msg.Content {
		if tb, ok := blk.AsAny().(anthropic.BetaTextBlock); ok {
			out.WriteString(tb.Text)
		}
	}
	return strings.TrimSpace(out.String()), msg.Usage.InputTokens, msg.Usage.OutputTokens, nil
}

func (a *AIAutoTagService) streamStandardVision(
	ctx context.Context,
	client *anthropic.Client,
	modelID anthropic.Model,
	systemPrompt string,
	userPrompt string,
	jpegBase64List []string,
	jsonSchema map[string]any,
	withAdaptiveAndSchema bool,
) (string, int64, int64, error) {
	blocks := make([]anthropic.ContentBlockParamUnion, 0, len(jpegBase64List)+1)
	for _, b64 := range jpegBase64List {
		blocks = append(blocks, anthropic.NewImageBlockBase64("image/jpeg", b64))
	}
	blocks = append(blocks, anthropic.NewTextBlock(userPrompt))

	params := anthropic.MessageNewParams{
		Model:     modelID,
		MaxTokens: 16000,
		System: []anthropic.TextBlockParam{{
			Text:         systemPrompt,
			CacheControl: anthropic.NewCacheControlEphemeralParam(),
		}},
		Messages: []anthropic.MessageParam{
			anthropic.NewUserMessage(blocks...),
		},
	}

	if withAdaptiveAndSchema {
		adaptive := anthropic.ThinkingConfigAdaptiveParam{
			Display: anthropic.ThinkingConfigAdaptiveDisplayOmitted,
		}
		params.Thinking = anthropic.ThinkingConfigParamUnion{OfAdaptive: &adaptive}
		params.OutputConfig = anthropic.OutputConfigParam{
			Effort: anthropic.OutputConfigEffortHigh,
		}
		if jsonSchema != nil {
			params.OutputConfig.Format = anthropic.JSONOutputFormatParam{
				Schema: jsonSchema,
			}
		}
	}

	var resp *http.Response
	stream := client.Messages.NewStreaming(ctx, params, option.WithResponseInto(&resp))
	defer stream.Close()
	msg := anthropic.Message{}
	for stream.Next() {
		if err := msg.Accumulate(stream.Current()); err != nil {
			observability.MarkProviderError(resp)
			return "", 0, 0, err
		}
	}
	if err := stream.Err(); err != nil {
		observability.MarkProviderError(resp)
		return "", 0, 0, err
	}
	if msg.StopReason == anthropic.StopReasonRefusal {
		observability.MarkProviderError(resp)
		return "", msg.Usage.InputTokens, msg.Usage.OutputTokens, fmt.Errorf("模型拒绝了该视觉请求 (%s)", msg.StopDetails.Category)
	}
	var out strings.Builder
	for _, blk := range msg.Content {
		if tb, ok := blk.AsAny().(anthropic.TextBlock); ok {
			out.WriteString(tb.Text)
		}
	}
	return strings.TrimSpace(out.String()), msg.Usage.InputTokens, msg.Usage.OutputTokens, nil
}

func formatAnthropicErr(err error) error {
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		switch apiErr.StatusCode {
		case 401:
			return fmt.Errorf("Claude API 认证失败 (401)：请运行 ant auth login 或检查 ANTHROPIC_API_KEY / ANTHROPIC_AUTH_TOKEN")
		case 403:
			if strings.Contains(apiErr.Error(), "client_not_allowed") {
				return fmt.Errorf("当前中转代理限制仅允许 Claude Code 客户端直接调用 (403 client_not_allowed)；请配置直连 ANTHROPIC_API_KEY（或运行 ant auth login），或直接由 Claude Code 视觉助手生成并导入草稿")
			}
			return fmt.Errorf("Claude API 权限不足 (403)：%s", apiErr.Error())
		case 404:
			return fmt.Errorf("Claude 模型或接口不存在 (404)：请检查 AI_MODEL 配置")
		case 429:
			return fmt.Errorf("Claude API 触发速率限制 (429)，请稍后再试")
		default:
			return fmt.Errorf("Claude API 请求失败 (%d): %s", apiErr.StatusCode, apiErr.Error())
		}
	}
	return fmt.Errorf("调用 AI 服务网络失败: %v", err)
}
