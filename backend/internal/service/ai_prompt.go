package service

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"

	"biliup-clip/backend/internal/model"
)

type aiRawSegment struct {
	StartTime  float64 `json:"start_time"`
	EndTime    float64 `json:"end_time"`
	Kind       string  `json:"kind"` // game | category
	GameName   string  `json:"game_name"`
	Platform   string  `json:"platform"`
	SubTag     string  `json:"sub_tag"`
	Note       string  `json:"note"`
	Confidence int     `json:"confidence"`
	Evidence   string  `json:"evidence"`
}

type aiCoarseResponse struct {
	Summary  string         `json:"summary"`
	Segments []aiRawSegment `json:"segments"`
}

type aiRefineResponse struct {
	Boundaries []struct {
		TransitionIndex int     `json:"transition_index"`
		RefinedTS       float64 `json:"refined_ts"`
		Reason          string  `json:"reason"`
	} `json:"boundaries"`
}

func (a *AIAutoTagService) loadLocalGamesCatalog() []model.Game {
	var games []model.Game
	a.db.Preload("Parent").Order("type ASC, id ASC").Find(&games)
	return games
}

func buildAutoTagSystemPrompt(upName string, customPrompt string, localGames []model.Game) string {
	var sb strings.Builder
	header := "你是 B站游戏直播回放的专业视觉分段打标专家"
	if strings.TrimSpace(upName) != "" {
		header += fmt.Sprintf("（目标主播：%s）", strings.TrimSpace(upName))
	}
	sb.WriteString(header + `。
你的任务是观察按时间顺序排列的直播缩略图拼图（每格顶部有黄色时间戳水印，格式 #序号 HH:MM:SS P分P号，单位是场次统一基准时间轴），以画面视觉证据为核心，将整场直播切分为连续、准确的游戏/环节时间段。

严格规则：
1. 【视觉证据第一，标题仅作弱参考】：必须优先依据真实画面特征（HUD 布局、血条/技能栏、地图、角色、UI 配色与美术风格）判断游戏与切换点，再参考录播标题和直播间房名作为候选词表。主播标题/房名经常滞后更新、遗漏游戏或玩梗简称（例如把某款方块/整合包游戏简称作 mc），严禁仅凭标题强行贴标签，也严禁在画面未切换处按改标题时间硬切。
2. 【开局前置界面向后归并，防过切】：观察任意一段（尤其是开播前 15 分钟）时，必须向后对照紧邻的实机游玩段。凡属于客户端大厅、选人/选英雄、天赋/符文/配装、图鉴/商店、Mod 配置、建房等游戏前置界面，若中间未切回桌面浏览器长时间闲聊而是直接（或经短暂黑屏加载）进入后段实机，必须整体归入后段同一款游戏，严禁拆成独立的“未知游戏”或“杂谈”。
3. 【待机与过渡】：仅持续较长（通常 >= 2 分钟）的纯黑屏/片头/等开播/挂机休息，标为 kind="category", game_name="待机 / 中场休息"；游戏内部的短暂黑屏加载、选图、过场动画必须合并进所属游戏，不得切碎。
4. 【杂谈 / 看视频 vs 游戏 OB/复盘】：
   - 浏览普通网页、聊天读弹幕、桌面闲聊、看游戏预告片或非同款游戏视频，标为 kind="category", game_name="杂谈 / 读评论" 或 "看视频 / 鉴赏"。
   - 若画面主体仍是同一款游戏的实机/比赛画面——包括观看队友或他人直播间 OB 观战（即使右上角多出对方摄像头或直播间弹幕框）、赛后录像复盘、或短暂切战术地图网页讲解——仍归入该款游戏，并在 sub_tag 中标注 "OB/复盘"。
5. 【玩法模式与子项目】：若同一游戏游玩不同玩法模式（如英雄联盟的极地大乱斗 / 斗魂竞技场 / 峡谷排位 / 训练赛），在 sub_tag 中标明；若字典中存在更具体的子项目/整合包（如隶属某父游戏的 modpack / mod / minigame / event / spinoff），画面特征吻合时优先对齐最具体的子项名称。
6. 【发售日防穿越与易混区分】：请核对本场直播日期与字典中的游戏发售日，原则上禁止匹配发售日晚于直播日期超过 45 天的游戏（明确为试玩 Demo/测试版除外，需在 evidence 中说明）。对画风相近的游戏（如暗黑俯视角 ARPG、像素方块风、同系列续作），务必先在 evidence 中对照 HUD/UI 细节再定名。
7. 【平台规范】：所属平台 platform 从以下值中选择最主要的一个：Steam、Switch、PSV、Xbox、PS5、PS4、PSP、3DS、NDS、GBA、PC、手游（category 常规环节填 ""）。
8. 【严禁瞎编 + 统一未知占位名】：如果缩略图确实无法辨认具体冷门/未收录游戏，严禁猜测或编造，必须将 game_name 统一设为 "未知游戏（待确认）"（以便进入人工认领队列），confidence 设为 35~55，并在 note 与 evidence 中如实写明简短画面特征（如 "像素风俯视角肉鸽，底部三格血条"）。
9. 【先观察后命名 & 输出格式】：每段必须先在 evidence 中客观描述看到的画面/HUD 特征，再给出 game_name 与 confidence；起止时间 start_time / end_time 单位为秒（整数），按时间递增覆盖整场有效直播。只输出合法 JSON，不要输出任何 Markdown 代码块包裹或多余解释文字。
`)
	if cp := strings.TrimSpace(customPrompt); cp != "" {
		sb.WriteString("\n管理员补充识别规则 / 主播常用黑话：\n" + cp + "\n")
	}
	sb.WriteString("\n本地已收录的游戏与标准环节字典（命名与别名优先对齐此表）：\n")
	for _, g := range localGames {
		line := fmt.Sprintf("- [%s] %s", g.Type, g.Name)
		if g.Parent != nil {
			line += fmt.Sprintf(" (隶属 %s，类型 %s)", g.Parent.Name, g.SubKind)
		}
		if g.ReleaseDate != "" {
			line += fmt.Sprintf(" | 发售:%s", g.ReleaseDate)
		}
		if g.Platforms != "" {
			line += fmt.Sprintf(" | 平台:%s", g.Platforms)
		}
		if g.QuickTags != "" {
			line += fmt.Sprintf(" | 快捷模式:%s", g.QuickTags)
		}
		if g.Aliases != "" {
			line += fmt.Sprintf(" | 别名:%s", g.Aliases)
		}
		sb.WriteString(line + "\n")
	}
	return sb.String()
}

func buildCoarseUserPrompt(
	sess *model.StreamSession,
	analysisVideos []model.Video,
	siblingTitles []string,
	titleHints []string,
	sampled []rawSpriteFrame,
	changeIndices []int,
	allFrames []rawSpriteFrame,
	minTS, maxTS float64,
) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("请分析以下直播场次并输出完整分段 JSON：\n"))
	sb.WriteString(fmt.Sprintf("- 直播日期：%s\n", sess.StreamDate))
	if len(analysisVideos) > 1 {
		sb.WriteString(fmt.Sprintf("- 当前分析源：串联 %d 段回放（总跨度 %s，时间轴范围 %.0fs ~ %.0fs）：\n",
			len(analysisVideos), formatSecHMS(maxTS-minTS), minTS, maxTS))
		for idx, v := range analysisVideos {
			sb.WriteString(fmt.Sprintf("  %d) %s（%s，场次轴 %s ~ %s）\n",
				idx+1, v.BVID, v.Title, formatSecHMS(v.OffsetSec), formatSecHMS(v.OffsetSec+float64(v.Duration))))
		}
	} else if len(analysisVideos) == 1 {
		video := &analysisVideos[0]
		sb.WriteString(fmt.Sprintf("- 当前分析源：%s（%s，总长 %s，时间轴范围 %.0fs ~ %.0fs）\n",
			video.BVID, video.Title, formatSecHMS(maxTS-minTS), minTS, maxTS))
	}

	if len(siblingTitles) > 0 {
		sb.WriteString("- 同场次所有关联视频源标题：\n")
		for _, t := range siblingTitles {
			sb.WriteString("  * " + t + "\n")
		}
	}

	if len(titleHints) > 0 {
		sb.WriteString(fmt.Sprintf("- 弱参考候选词（从录播标题提取，可能不完整或滞后，须以真实画面为准）：%s\n", strings.Join(titleHints, "、")))
	}

	// 列出分P与直播间标题变更信号（跨多段官方回放汇总）
	var partNotes []string
	for _, v := range analysisVideos {
		for _, p := range v.Parts {
			if p.RoomTitleChange || p.RoomTitle != "" {
				flag := ""
				if p.RoomTitleChange {
					flag = " [房名变更，时间可能滞后于实际切游]"
				}
				prefix := ""
				if len(analysisVideos) > 1 {
					prefix = v.BVID + " "
				}
				partNotes = append(partNotes, fmt.Sprintf("  * %sP%d (%s, 场次轴 %s): 房名=%q%s",
					prefix, p.Page, p.RecordedClock, formatSecHMS(float64(p.StartOffset)+v.OffsetSec), p.RoomTitle, flag))
			}
		}
	}
	if len(partNotes) > 0 {
		sb.WriteString("- 分P与直播间房名记录（仅作弱辅助参考，切勿按房名时间机械切段）：\n")
		for _, pn := range partNotes {
			sb.WriteString(pn + "\n")
		}
	}

	// 历史录播等无录播姬房名的分P标题线索（如 7026006 的 "Slay the Spire 20分Chrono Ark"），压缩相邻同名分P防冗余
	if partHints := buildPartTitleHints(analysisVideos); len(partHints) > 0 {
		sb.WriteString("- 分P标题弱参考线索（录播UP手工命名，可能含 \"X分\" 切换提示，仅作弱参考，仍须以真实画面为准）：\n")
		for _, ph := range partHints {
			sb.WriteString(ph + "\n")
		}
	}

	// 本地视觉突变点提示
	if len(changeIndices) > 0 {
		var chList []string
		for _, ci := range changeIndices {
			if ci >= 0 && ci < len(allFrames) {
				chList = append(chList, fmt.Sprintf("%s (%.0fs)", formatSecHMS(allFrames[ci].streamTS), allFrames[ci].streamTS))
			}
		}
		sb.WriteString("- 本地感知哈希检测到的候选画面突变时刻：" + strings.Join(chList, ", ") + "\n")
	}

	// 附上每帧索引与精确秒数对照表，消除 OCR 误读秒数的可能！
	sb.WriteString("\n拼图每格精确秒数对照表（#编号 -> 场次秒数 / HH:MM:SS）：\n")
	for i, f := range sampled {
		sb.WriteString(fmt.Sprintf("#%02d=%.0fs(%s) ", i+1, f.streamTS, formatSecHMS(f.streamTS)))
		if (i+1)%6 == 0 {
			sb.WriteString("\n")
		}
	}
	sb.WriteString("\n\n请先描述每段真实看到的画面/HUD 证据（evidence），再给出 game_name 与 confidence，严格返回以下 JSON 结构：\n")
	sb.WriteString(`{"summary":"一句话总结本场直播玩了哪些游戏与大致节奏","segments":[{"start_time":0,"end_time":1200,"evidence":"开播前20分钟为浏览器网页与桌面弹幕窗口，无游戏实机画面","kind":"category","game_name":"杂谈 / 读评论","platform":"","sub_tag":"","note":"","confidence":90}]}`)
	return sb.String()
}

func coarseOutputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"summary", "segments"},
		"properties": map[string]any{
			"summary": map[string]any{"type": "string"},
			"segments": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"required":             []string{"start_time", "end_time", "evidence", "kind", "game_name", "platform", "sub_tag", "note", "confidence"},
					"properties": map[string]any{
						"start_time": map[string]any{"type": "number"},
						"end_time":   map[string]any{"type": "number"},
						"evidence":   map[string]any{"type": "string"},
						"kind":       map[string]any{"type": "string", "enum": []string{"game", "category"}},
						"game_name":  map[string]any{"type": "string"},
						"platform":   map[string]any{"type": "string"},
						"sub_tag":    map[string]any{"type": "string"},
						"note":       map[string]any{"type": "string"},
						"confidence": map[string]any{"type": "integer"},
					},
				},
			},
		},
	}
}

func refineOutputSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"boundaries"},
		"properties": map[string]any{
			"boundaries": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"required":             []string{"transition_index", "refined_ts", "reason"},
					"properties": map[string]any{
						"transition_index": map[string]any{"type": "integer"},
						"refined_ts":       map[string]any{"type": "number"},
						"reason":           map[string]any{"type": "string"},
					},
				},
			},
		},
	}
}

func unmarshalLooseJSON(raw string, dst any) error {
	s := strings.TrimSpace(raw)
	// 去除可能的 ```json ... ``` 围栏
	if strings.HasPrefix(s, "```") {
		if idx := strings.Index(s, "\n"); idx != -1 {
			s = s[idx+1:]
		}
		if end := strings.LastIndex(s, "```"); end != -1 {
			s = s[:end]
		}
		s = strings.TrimSpace(s)
	}
	// 提取最外层 {...}
	start := strings.Index(s, "{")
	end := strings.LastIndex(s, "}")
	if start >= 0 && end > start {
		s = s[start : end+1]
	}
	return json.Unmarshal([]byte(s), dst)
}

func normalizeRawSegments(in []aiRawSegment, minTS, maxTS float64) []aiRawSegment {
	var cleaned []aiRawSegment
	for _, s := range in {
		if strings.TrimSpace(s.GameName) == "" {
			continue
		}
		st := math.Max(minTS, math.Round(s.StartTime))
		et := math.Min(maxTS, math.Round(s.EndTime))
		if et <= st+10 {
			continue
		}
		conf := s.Confidence
		if conf < 0 {
			conf = 0
		}
		if conf > 100 {
			conf = 100
		}
		kind := strings.TrimSpace(strings.ToLower(s.Kind))
		if kind != "category" {
			kind = "game"
		}
		cleaned = append(cleaned, aiRawSegment{
			StartTime:  st,
			EndTime:    et,
			Kind:       kind,
			GameName:   strings.TrimSpace(s.GameName),
			Platform:   strings.TrimSpace(s.Platform),
			SubTag:     strings.TrimSpace(s.SubTag),
			Note:       strings.TrimSpace(s.Note),
			Confidence: conf,
			Evidence:   strings.TrimSpace(s.Evidence),
		})
	}
	sort.Slice(cleaned, func(i, j int) bool {
		return cleaned[i].StartTime < cleaned[j].StartTime
	})
	// 消除相邻重叠
	for i := 1; i < len(cleaned); i++ {
		if cleaned[i].StartTime < cleaned[i-1].EndTime {
			cleaned[i].StartTime = cleaned[i-1].EndTime
		}
	}
	var final []aiRawSegment
	for _, s := range cleaned {
		if s.EndTime > s.StartTime+10 {
			final = append(final, s)
		}
	}
	return final
}
