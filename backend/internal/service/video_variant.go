package service

import (
	"regexp"
	"strings"

	"biliup-clip/backend/internal/model"
)

var (
	// 录播姬使用「-弹幕版」「（带弹幕版）」等后缀，早期归档使用「弹幕版P1：」前缀。
	// 房间标题正文中的「没看弹幕」等不表示视频版本。
	reDanmakuPartLabel  = regexp.MustCompile(`^带?弹幕版(?:[Pp]\d+|$)|(?:[-_]\s*带?弹幕版|[（(【\[]\s*带?弹幕版\s*[）)】\]])$`)
	reDanmakuTitleLabel = regexp.MustCompile(`弹幕版|带弹幕|弹幕(?:SC)?内压|弹幕测试`)
)

// DetectVideoVariant 根据视频来源与标题特征识别：官方原流 / 第三方弹幕SC内压版 / 第三方无弹幕纯净流
func DetectVideoVariant(sourceType, title string) string {
	return DetectVideoVariantForVideo(sourceType, title, 0, "")
}

// DetectVideoVariantForVideo 在只有主标题时应用内置版本规则。
func DetectVideoVariantForVideo(sourceType, title string, ownerMID int64, variantMode string) string {
	return DetectVideoVariantWithParts(sourceType, title, ownerMID, variantMode, nil)
}

// DetectVideoVariantWithParts 在没有自定义正则时应用内置版本规则。
func DetectVideoVariantWithParts(sourceType, title string, _ int64, variantMode string, partTitles []string) string {
	return ResolveVideoVariant(sourceType, title, variantMode, "", partTitles)
}

// ResolveVideoVariant 供同步与预览共用。第三方源的正则判定和主标题标记优先于分 P 推断。
func ResolveVideoVariant(sourceType, title, variantMode, extractedVariant string, partTitles []string) string {
	if sourceType == model.SourceOfficial {
		return model.VariantOfficial
	}
	if extractedVariant == model.VariantClean || extractedVariant == model.VariantDanmaku {
		return extractedVariant
	}
	if strings.Contains(title, "纯净") || strings.Contains(title, "无弹幕") {
		return model.VariantClean
	}
	if strings.TrimSpace(variantMode) != "default_clean" || reDanmakuTitleLabel.MatchString(title) {
		return model.VariantDanmaku
	}
	// 默认纯净的录播源有时漏标版本，至少一半分 P 带有明确标记时才纠正。
	danmakuCnt := 0
	for _, pt := range partTitles {
		if reDanmakuPartLabel.MatchString(strings.TrimSpace(pt)) {
			danmakuCnt++
		}
	}
	if danmakuCnt > 0 && danmakuCnt*2 >= len(partTitles) {
		return model.VariantDanmaku
	}
	return model.VariantClean
}
