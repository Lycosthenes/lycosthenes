package service

import (
	"strings"
	"testing"
	"time"

	"biliup-clip/backend/internal/model"
)

func TestRecordingVariantLabels(t *testing.T) {
	const room = "九十秒延迟比赛没看弹幕不吵架"
	const part = "261227_172424_121_" + room
	for _, tt := range []struct {
		name, title, mode string
		parts             []string
		want              string
	}{
		{"explicit clean", "【直播录像】【少年Pi】（无弹幕纯净流）261227", "default_danmaku", []string{part, part}, model.VariantClean},
		{"explicit clean overrides parts", "录像（纯净版）", "default_clean", []string{part + "-弹幕版"}, model.VariantClean},
		{"negative marker", "录像（无弹幕版）", "default_clean", nil, model.VariantClean},
		{"room title only", room, "default_clean", []string{part, "今天不看弹幕", "回放（无弹幕版）"}, model.VariantClean},
		{"explicit danmaku", "【直播录像】（直播弹幕SC内压）261227", "default_clean", nil, model.VariantDanmaku},
		{"half labeled", "回放", "default_clean", []string{part + "-弹幕版", part}, model.VariantDanmaku},
		{"minority labeled", "回放", "default_clean", []string{part + "-弹幕版", part, part}, model.VariantClean},
		{"archived prefix", "回放", "default_clean", []string{"弹幕版P1：20180224_171902_bilibili", "弹幕版P2:20180224_174902"}, model.VariantDanmaku},
		{"archived split", "回放", "default_clean", []string{"弹幕版P2切割（2/2-1）：20180224_184214_bilibili"}, model.VariantDanmaku},
		{"archived full", "回放", "default_clean", []string{"弹幕版P4全:20180218_013035_bilibili"}, model.VariantDanmaku},
		{"bracket labels", "回放", "default_clean", []string{"标题（带弹幕版）", "标题 (弹幕版) "}, model.VariantDanmaku},
		{"fallback", "回放", "default_danmaku", nil, model.VariantDanmaku},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := DetectVideoVariantWithParts(model.SourceThirdParty, tt.title, 0, tt.mode, tt.parts); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRecordingVariantPrecedence(t *testing.T) {
	if got := ResolveVideoVariant(model.SourceOfficial, "无弹幕", "default_clean", model.VariantClean, nil); got != model.VariantOfficial {
		t.Errorf("official recording classified as %q", got)
	}
	if got := ResolveVideoVariant(model.SourceThirdParty, "无弹幕", "default_clean", model.VariantDanmaku, nil); got != model.VariantDanmaku {
		t.Errorf("custom rule overridden by title: %q", got)
	}
	if got := ResolveVideoVariant(model.SourceThirdParty, "弹幕版", "default_danmaku", model.VariantClean, []string{"回放-弹幕版"}); got != model.VariantClean {
		t.Errorf("custom rule overridden by version labels: %q", got)
	}
}

func TestParallelRecordingsDoNotConcatenate(t *testing.T) {
	const room = "九十秒延迟比赛没看弹幕不吵架"
	for _, tt := range []struct {
		date            string
		count, mentions int
	}{{"261226", 20, 13}, {"261227", 19, 19}} {
		t.Run(tt.date, func(t *testing.T) {
			start, err := time.ParseInLocation("060102_150405", tt.date+"_172424", chinaTZ)
			if err != nil {
				t.Fatal(err)
			}
			var videos []model.Video
			for i, tag := range []string{"（无弹幕纯净流）", "（直播弹幕SC内压）"} {
				v := model.Video{ID: uint(i + 1), SourceType: model.SourceThirdParty, OwnerMID: 1957464, Title: "【直播录像】【少年Pi】" + tag + tt.date, Duration: tt.count * 1800}
				var titles []string
				for p := 0; p < tt.count; p++ {
					name := "派对游戏"
					if p < tt.mentions {
						name = room
					}
					if i == 1 {
						name += "-弹幕版"
					}
					title := start.Add(time.Duration(p)*30*time.Minute).Format("060102_150405") + "_121_" + name
					titles = append(titles, title)
					v.Parts = append(v.Parts, model.VideoPart{Page: p + 1, PartTitle: title})
				}
				v.Variant = DetectVideoVariantWithParts(v.SourceType, v.Title, v.OwnerMID, "default_danmaku", titles)
				videos = append(videos, v)
			}
			if videos[0].Variant != model.VariantClean || videos[1].Variant != model.VariantDanmaku {
				t.Errorf("wrong pair: %s, %s", videos[0].Variant, videos[1].Variant)
			}
			if offsets := RecomputeMultiThirdPartyOffsets(videos); len(offsets) != 0 {
				t.Errorf("parallel pair concatenated: %v", offsets)
			}
			// 已存的错误版本也不能把同一录制起点的两份回放拼接成两段。
			videos[0].Variant = model.VariantDanmaku
			if offsets := RecomputeMultiThirdPartyOffsets(videos); len(offsets) != 0 {
				t.Errorf("same start concatenated: %v", offsets)
			}
			videos[1].Parts[0].PartTitle = strings.Replace(videos[1].Parts[0].PartTitle, "172424", "222424", 1)
			if offsets := RecomputeMultiThirdPartyOffsets(videos); offsets[2] != float64(videos[0].Duration) {
				t.Errorf("distinct starts should concatenate: %v", offsets)
			}
		})
	}
}
