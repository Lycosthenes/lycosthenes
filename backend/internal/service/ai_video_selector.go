package service

import (
	"fmt"
	"sort"
	"strings"

	"biliup-clip/backend/internal/model"
)

// pickBestAnalysisVideo 选取最适合视觉分析的视频源：
// 优先使用用户当前在工作台查看的源；否则优先选总时长最长的源（覆盖最完整）
// pickBestAnalysisVideo 为视觉分段/AI 打标挑选最优视频源（详见 docs/VISION_DESIGN_NOTES.md ADR-01）：
//   - B 站每个分 P 固定仅返回 ~100 张 videoshot 缩略图：
//     官方源（~118min/P）约 71s/帧；第三方录播（~28.6min/P）约 17s/帧（4.15× 时间分辨率！）
//   - 因此在覆盖率完整（>=90% 最长源时长）且分 P 已入库的前提下，优先选择单 P 更短（帧更密）的源，
//     同等密度下优先 third_party/clean（无弹幕纯净流，不遮挡 HUD）> third_party/danmaku > official。
//
// PickBestAnalysisVideo 供外部任务导出接口复用的最优视觉分析视频源选择器
func PickBestAnalysisVideo(videos []model.Video, preferredBVID string) model.Video {
	return pickBestAnalysisVideo(videos, preferredBVID)
}

func pickBestAnalysisVideo(videos []model.Video, preferredBVID string) model.Video {
	if len(videos) == 0 {
		return model.Video{}
	}
	pref := strings.TrimSpace(preferredBVID)
	if pref == "" {
		if daily := DailyRecordings(videos, ""); len(daily) > 0 {
			videos = daily
		}
	}
	videos = analysisSources(videos)
	if pref != "" {
		for _, v := range videos {
			if strings.EqualFold(v.BVID, pref) {
				return v
			}
		}
	}

	maxDur := 0
	for _, v := range videos {
		if v.Duration > maxDur {
			maxDur = v.Duration
		}
	}

	// 计算每个候选源的有效平均单 P 时长（越小 = 雪碧图时间分辨率越高）
	avgPartSec := func(v model.Video) float64 {
		if len(v.Parts) > 0 && v.Duration > 0 {
			return float64(v.Duration) / float64(len(v.Parts))
		}
		// 若尚未入库分 P，按大值处理，避免在无分 P 元数据时误选空壳源
		return 1e9
	}

	variantRank := func(v model.Video) int {
		if v.SourceType == model.SourceThirdParty {
			if v.Variant == model.VariantClean {
				return 3 // 无弹幕纯净流最佳：高密分 P + HUD 无遮挡
			}
			return 2 // 第三方弹幕版次之：同样 30min/P 高密分 P
		}
		return 1 // 官方源保底
	}

	best := videos[0]
	for _, v := range videos[1:] {
		bestComplete := maxDur == 0 || float64(best.Duration) >= float64(maxDur)*0.90
		candComplete := maxDur == 0 || float64(v.Duration) >= float64(maxDur)*0.90
		if candComplete != bestComplete {
			if candComplete {
				best = v
			}
			continue
		}

		// 在覆盖率都完整（或都残缺）的源之间，优先选择雪碧图时间密度明显更高的源（平均单 P 时长短 25% 以上）
		bAvg := avgPartSec(best)
		cAvg := avgPartSec(v)
		if cAvg < bAvg*0.75 {
			best = v
			continue
		}
		if bAvg < cAvg*0.75 {
			continue
		}

		// 密度接近时，优先无弹幕纯净流 > 弹幕版 > 官方源，再按总时长降序
		if variantRank(v) != variantRank(best) {
			if variantRank(v) > variantRank(best) {
				best = v
			}
			continue
		}
		if v.Duration > best.Duration {
			best = v
		}
	}
	return best
}

// 用有效分 P 的总秒数比较分析源，避免把平行版本和断流空档当作内容。
func analysisSources(videos []model.Video) []model.Video {
	out := append([]model.Video(nil), videos...)
	for i := range out {
		v := &out[i]
		if len(v.Parts) == 0 {
			continue
		}
		v.Parts = timelinePartsForVideo(v)
		seconds := 0
		for _, p := range v.Parts {
			seconds += max(0, p.Duration)
		}
		if seconds > 0 || len(v.Parts) == 0 {
			v.Duration = seconds
		}
	}
	return out
}

func computeCoveredDuration(videos []model.Video) float64 {
	total := 0.0
	for _, span := range coveredIntervals(videos) {
		total += span.End - span.Start
	}
	return total
}

// selectAnalysisVideos 为一场直播挑选完整的视觉分析视频列表：
//   - 若本场存在多段按时间串联的官方回放，且当前选中官方源（或第三方单源覆盖率不足多段官方合集总长的 90%），
//     自动返回按时间先后排序的全部官方回放切片，避免漏扫前半场/后半场；
//   - 若当前选中第三方源且同源/同UP/同变体存在多段按 offset_sec 顺延串联的拆稿视频（如 2018 历史录播），
//     自动返回完整顺延链条，避免只扫到其中半场；
//   - 其余情况返回最佳单个高密度源。
func selectAnalysisVideos(videos []model.Video, preferredBVID string) []model.Video {
	if len(videos) == 0 {
		return nil
	}
	primary := pickBestAnalysisVideo(videos, preferredBVID)
	var officials []model.Video
	for _, v := range videos {
		if v.SourceType == model.SourceOfficial {
			officials = append(officials, v)
		}
	}
	if len(officials) > 1 {
		sort.Slice(officials, func(i, j int) bool {
			return CompareOfficialVideosChronological(officials[i], officials[j])
		})
		if primary.SourceType == model.SourceOfficial {
			return officials
		}
		// 未强制指定第三方源时，若第三方源覆盖不足合并后官方总长的 90%，改用完整的多段官方串联源
		if strings.TrimSpace(preferredBVID) == "" {
			officialCovered := computeCoveredDuration(officials)
			if officialCovered > 0 && float64(primary.Duration) < officialCovered*0.90 {
				return officials
			}
		}
	}
	// 检查同源/同UP/同变体的顺延串联第三方多稿（如历史录播按上下半场拆稿并已计算 offset_sec）
	if primary.SourceType != model.SourceOfficial {
		if chain := collectSequentialSiblingChain(DailyRecordings(videos, primary.StreamDate), primary); len(chain) > 1 {
			return chain
		}
	}
	return []model.Video{primary}
}

// collectSequentialSiblingChain 收集与 primary 同源、同 UP、同变体且按 OffsetSec 非重叠顺延串联的视频链
func collectSequentialSiblingChain(videos []model.Video, primary model.Video) []model.Video {
	var siblings []model.Video
	for _, v := range videos {
		if v.SourceType != primary.SourceType || v.Variant != primary.Variant {
			continue
		}
		if primary.OwnerMID > 0 && v.OwnerMID > 0 {
			if v.OwnerMID != primary.OwnerMID {
				continue
			}
		} else if strings.TrimSpace(primary.OwnerName) != "" && strings.TrimSpace(v.OwnerName) != "" {
			if strings.TrimSpace(v.OwnerName) != strings.TrimSpace(primary.OwnerName) {
				continue
			}
		}
		EnrichVideoTimeline(&v)
		siblings = append(siblings, v)
	}
	if len(siblings) <= 1 {
		return nil
	}
	sort.Slice(siblings, func(i, j int) bool {
		if siblings[i].OffsetSec != siblings[j].OffsetSec {
			return siblings[i].OffsetSec < siblings[j].OffsetSec
		}
		return siblings[i].ID < siblings[j].ID
	})
	chain := []model.Video{siblings[0]}
	for _, v := range siblings[1:] {
		prev := chain[len(chain)-1]
		prevEnd := prev.OffsetSec + float64(prev.Duration)
		// 必须严格顺延且与前一段不重叠（允许 60s 误差）
		if v.OffsetSec >= prevEnd-60 && v.OffsetSec > prev.OffsetSec+60 {
			chain = append(chain, v)
		}
	}
	if len(chain) <= 1 {
		return nil
	}
	// 确认 primary 属于该链条，避免误把无关单稿替换掉
	foundPrimary := false
	for _, v := range chain {
		if v.BVID == primary.BVID {
			foundPrimary = true
			break
		}
	}
	if !foundPrimary {
		return nil
	}
	return chain
}

func analysisVideosBounds(videos []model.Video) (minTS float64, maxTS float64) {
	if len(videos) == 0 {
		return 0, 0
	}
	minTS = videos[0].OffsetSec
	maxTS = videos[0].OffsetSec + float64(videos[0].Duration)
	for _, v := range videos {
		if v.OffsetSec < minTS {
			minTS = v.OffsetSec
		}
		if end := v.OffsetSec + float64(v.Duration); end > maxTS {
			maxTS = end
		}
		for _, p := range v.Parts {
			if pEnd := v.OffsetSec + float64(p.StartOffset) + float64(p.Duration); pEnd > maxTS {
				maxTS = pEnd
			}
		}
	}
	return minTS, maxTS
}

// buildPartTitleHints 从无录播姬 RoomTitle 的分P中提取压缩后的分P标题弱参考线索（适配 7026006 等历史录播）
func buildPartTitleHints(analysisVideos []model.Video) []string {
	type partRun struct {
		prefix   string
		firstP   int
		lastP    int
		startSec float64
		endSec   float64
		title    string
		hasMin   bool
	}
	isGenericPartTitle := func(pt, videoTitle string) bool {
		t := strings.TrimSpace(pt)
		if t == "" || strings.EqualFold(t, strings.TrimSpace(videoTitle)) {
			return true
		}
		low := strings.ToLower(t)
		// 跳过纯数字、p1/part1、纯日期/时间戳等无游戏名信息的默认分P名
		trimmed := strings.TrimLeft(low, "p")
		trimmed = strings.TrimPrefix(trimmed, "art")
		trimmed = strings.TrimSpace(trimmed)
		allDigitsOrPunct := true
		for _, r := range trimmed {
			if (r < '0' || r > '9') && r != '-' && r != '_' && r != '.' && r != ':' && r != ' ' {
				allDigitsOrPunct = false
				break
			}
		}
		return allDigitsOrPunct
	}
	hasMinuteMarker := func(s string) bool {
		for i := 0; i < len(s); i++ {
			if s[i] >= '0' && s[i] <= '9' {
				j := i
				for j < len(s) && s[j] >= '0' && s[j] <= '9' {
					j++
				}
				if strings.HasPrefix(s[j:], "分") {
					return true
				}
			}
		}
		return false
	}

	var runs []partRun
	for _, v := range analysisVideos {
		prefix := ""
		if len(analysisVideos) > 1 {
			prefix = v.BVID + " "
		}
		for _, p := range v.Parts {
			if strings.TrimSpace(p.RoomTitle) != "" {
				continue
			}
			pt := strings.TrimSpace(p.PartTitle)
			if isGenericPartTitle(pt, v.Title) {
				continue
			}
			st := v.OffsetSec + float64(p.StartOffset)
			et := st + float64(p.Duration)
			hasMin := hasMinuteMarker(pt)
			if len(runs) > 0 {
				last := &runs[len(runs)-1]
				if !hasMin && !last.hasMin && last.prefix == prefix && strings.EqualFold(last.title, pt) && p.Page == last.lastP+1 {
					last.lastP = p.Page
					if et > last.endSec {
						last.endSec = et
					}
					continue
				}
			}
			runs = append(runs, partRun{
				prefix:   prefix,
				firstP:   p.Page,
				lastP:    p.Page,
				startSec: st,
				endSec:   et,
				title:    pt,
				hasMin:   hasMin,
			})
		}
	}
	if len(runs) == 0 {
		return nil
	}
	if len(runs) > 36 {
		runs = runs[:36]
	}
	out := make([]string, 0, len(runs))
	for _, r := range runs {
		pLabel := fmt.Sprintf("P%d", r.firstP)
		if r.lastP > r.firstP {
			pLabel = fmt.Sprintf("P%d-P%d", r.firstP, r.lastP)
		}
		out = append(out, fmt.Sprintf("  * %s%s (%s ~ %s): %q",
			r.prefix, pLabel, formatSecHMS(r.startSec), formatSecHMS(r.endSec), r.title))
	}
	return out
}
