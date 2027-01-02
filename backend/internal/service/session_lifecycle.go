package service

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const SettingKeySyncPolicy = "sync_policy_json"

var cstLocation = time.FixedZone("CST", 8*3600)

// SyncPolicy 描述后台主动同步与两级生命周期状态机的热配置参数（持久化在 app_settings，改完即生效）
type SyncPolicy struct {
	AutoSyncEnabled           bool `json:"auto_sync_enabled"`
	ScanIntervalMinutes       int  `json:"scan_interval_minutes"`        // L1: 常规巡检最新官方/第三方场次间隔（分钟）
	UpdatingRefreshMinutes    int  `json:"updating_refresh_minutes"`     // L1: 连载中视频分P复查间隔（分钟）
	SettleQuietHours          int  `json:"settle_quiet_hours"`           // 分P停止增长多少小时后自动封口为 settled
	MissingGraceHours         int  `json:"missing_grace_hours"`          // 直播后多少小时内缺官方视为「待官方发布」，超时后标为「无官方回放」
	DurationMismatchMinutes   int  `json:"duration_mismatch_minutes"`    // 同场不同版本实际录制时长差达到多少分钟视为「时长差异/疑似缺P」
	RecentReconcileDays       int  `json:"recent_reconcile_days"`        // L2: 每日/手动中窗口列表与分P对账回扫天数（默认 30 天）
	FullReconcileEnabled      bool `json:"full_reconcile_enabled"`       // L3: 是否启用低频全量列表与分P定时对账
	FullReconcileIntervalDays int  `json:"full_reconcile_interval_days"` // L3: 全量列表与分P对账周期（默认 7 天）
}

func DefaultSyncPolicy(defaultIntervalMin int) SyncPolicy {
	interval := defaultIntervalMin
	if interval <= 0 {
		interval = 30
	}
	return SyncPolicy{
		AutoSyncEnabled:           true,
		ScanIntervalMinutes:       interval,
		UpdatingRefreshMinutes:    25,
		SettleQuietHours:          8,
		MissingGraceHours:         48,
		DurationMismatchMinutes:   25,
		RecentReconcileDays:       30,
		FullReconcileEnabled:      true,
		FullReconcileIntervalDays: 7,
	}
}

func (p SyncPolicy) Normalized() SyncPolicy {
	if p.ScanIntervalMinutes < 5 {
		p.ScanIntervalMinutes = 5
	}
	if p.ScanIntervalMinutes > 1440 {
		p.ScanIntervalMinutes = 1440
	}
	if p.UpdatingRefreshMinutes < 5 {
		p.UpdatingRefreshMinutes = 5
	}
	if p.UpdatingRefreshMinutes > 720 {
		p.UpdatingRefreshMinutes = 720
	}
	if p.SettleQuietHours < 1 {
		p.SettleQuietHours = 1
	}
	if p.SettleQuietHours > 168 {
		p.SettleQuietHours = 168
	}
	if p.MissingGraceHours < 6 {
		p.MissingGraceHours = 6
	}
	if p.MissingGraceHours > 336 {
		p.MissingGraceHours = 336
	}
	if p.DurationMismatchMinutes < 5 {
		p.DurationMismatchMinutes = 5
	}
	if p.DurationMismatchMinutes > 300 {
		p.DurationMismatchMinutes = 300
	}
	if p.RecentReconcileDays < 3 {
		p.RecentReconcileDays = 3
	}
	if p.RecentReconcileDays > 90 {
		p.RecentReconcileDays = 90
	}
	if p.FullReconcileIntervalDays < 1 {
		p.FullReconcileIntervalDays = 1
	}
	if p.FullReconcileIntervalDays > 30 {
		p.FullReconcileIntervalDays = 30
	}
	return p
}

func LoadSyncPolicy(db *gorm.DB, defaultIntervalMin int) SyncPolicy {
	p := DefaultSyncPolicy(defaultIntervalMin)
	if db == nil {
		return p.Normalized()
	}
	var row model.AppSetting
	if err := db.Where("key = ?", SettingKeySyncPolicy).First(&row).Error; err == nil && strings.TrimSpace(row.Value) != "" {
		_ = json.Unmarshal([]byte(row.Value), &p)
	}
	return p.Normalized()
}

func SaveSyncPolicy(db *gorm.DB, p SyncPolicy) (SyncPolicy, error) {
	p = p.Normalized()
	raw, err := json.Marshal(p)
	if err != nil {
		return p, err
	}
	err = db.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"}),
	}).Create(&model.AppSetting{
		Key:   SettingKeySyncPolicy,
		Value: string(raw),
	}).Error
	return p, err
}

// 优先使用分 P 录制时钟并扣除该源在场次中的偏移，其次使用官方标题的场次小时。
// 只接受本直播日的时钟，避免错标日期、断播续传或历史合稿改变等待期限。
func estimateSessionAge(sess *model.StreamSession, now time.Time) time.Duration {
	day, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(sess.StreamDate), cstLocation)
	var recorded, official, published time.Time
	earliest := func(dst *time.Time, t time.Time) {
		if t.IsZero() || t.After(now) {
			return
		}
		if err == nil && (t.Before(day) || !t.Before(day.Add(30*time.Hour))) {
			return
		}
		if dst.IsZero() || t.Before(*dst) {
			*dst = t
		}
	}
	for i := range sess.Videos {
		v := &sess.Videos[i]
		if v.PubDate.After(published) {
			published = v.PubDate
		}
		if t, ok := ParseOfficialTitleApproxStart(v.Title); ok {
			earliest(&official, t)
		}
		start := v.RecordingStart
		if start == nil && len(v.Parts) > 0 {
			copyVideo := *v
			if copyVideo.StreamDate == "" {
				copyVideo.StreamDate = sess.StreamDate
			}
			start = EnrichVideoTimeline(&copyVideo)
		}
		if start != nil {
			t := start.Add(-time.Duration(v.OffsetSec * float64(time.Second)))
			earliest(&recorded, t)
		}
	}
	if t, ok := ParseOfficialTitleApproxStart(sess.Title); ok {
		earliest(&official, t)
	}
	anchor := recorded
	if anchor.IsZero() {
		anchor = official
	}
	if anchor.IsZero() && err == nil {
		anchor = day.Add(18 * time.Hour)
	}
	if anchor.IsZero() {
		anchor = published
	}
	return max(0, now.Sub(anchor))
}

// EvaluateVideoSyncStatus 根据分P/时长变化与静默窗口判定单个视频的新同步状态（updating | settled | locked）
func EvaluateVideoSyncStatus(
	existing *model.Video,
	prevPartsCount int,
	newPartsCount int,
	newDuration int,
	streamDate string,
	pubTime time.Time,
	now time.Time,
	policy SyncPolicy,
	sources ...model.Video,
) (newStatus string, partsChanged bool) {
	policy = policy.Normalized()

	if existing != nil && existing.SyncStatus == model.VideoSyncLocked {
		return model.VideoSyncLocked, false
	}

	// 补传总会重新追更，容忍 30 秒以内的元数据微调。
	if existing != nil && (newPartsCount > prevPartsCount || newDuration > existing.Duration+30) {
		return model.VideoSyncUpdating, true
	}

	// 只有首次入库和修复空状态需要参考开播时间。
	if existing == nil || existing.SyncStatus == "" {
		if len(sources) == 0 {
			sources = []model.Video{{PubDate: pubTime}}
		}
		age := estimateSessionAge(&model.StreamSession{StreamDate: streamDate, Videos: sources}, now)
		if age < 24*time.Hour {
			return model.VideoSyncUpdating, existing == nil
		}
		return model.VideoSyncSettled, false
	}

	// 已在追更的视频只按最后一次增长后的静默时间封口，不受场次年龄限制。
	if existing.SyncStatus == model.VideoSyncUpdating {
		lastChange := existing.UpdatedAt
		if existing.LastPartsChangedAt != nil && !existing.LastPartsChangedAt.IsZero() {
			lastChange = *existing.LastPartsChangedAt
		} else if !existing.PubDate.IsZero() {
			lastChange = existing.PubDate
		}
		quietDur := time.Duration(policy.SettleQuietHours) * time.Hour
		if now.Sub(lastChange) < quietDur {
			return model.VideoSyncUpdating, false
		}
		return model.VideoSyncSettled, false
	}

	return model.VideoSyncSettled, false
}

// ComputeSessionCompleteness 计算场次级完整度状态（区分「正在更新/等待官方」与「确实缺源/时长异常」）
func ComputeSessionCompleteness(sess *model.StreamSession, now time.Time, policy SyncPolicy) (string, string) {
	if sess == nil {
		return model.SessionCompletenessComplete, ""
	}
	policy = policy.Normalized()

	override := strings.TrimSpace(sess.CompletenessOverride)
	customNote := strings.TrimSpace(sess.CompletenessNote)
	switch override {
	case "force_updating":
		if customNote != "" {
			return model.SessionCompletenessLiveUpdating, customNote
		}
		return model.SessionCompletenessLiveUpdating, "管理员已强制设为连载追踪中"
	case "complete":
		if customNote != "" {
			return model.SessionCompletenessComplete, customNote
		}
		return model.SessionCompletenessComplete, "管理员已确认为多源齐全"
	case "missing_official":
		if customNote != "" {
			return model.SessionCompletenessMissingOfficial, customNote
		}
		return model.SessionCompletenessMissingOfficial, "管理员已确认本场无官方回放（仅第三方留档）"
	}

	var (
		hasOfficial   bool
		hasThirdParty bool
		hasClean      bool
		hasDanmaku    bool
		updatingCount int
		updatingDesc  []string
	)

	// 合集中的其他直播日不参与本场的追更、缺源宽限和时长比较。
	daily := *sess
	daily.Videos = DailyRecordings(sess.Videos, sess.StreamDate)
	for _, v := range daily.Videos {
		partsCnt := v.PartsCount
		if partsCnt <= 0 && len(v.Parts) > 0 {
			partsCnt = len(v.Parts)
		}
		if v.SyncStatus == model.VideoSyncUpdating {
			updatingCount++
			role := "第三方"
			if v.SourceType == model.SourceOfficial {
				role = "官方"
			} else if v.Variant == model.VariantClean {
				role = "纯净版"
			} else if v.Variant == model.VariantDanmaku {
				role = "弹幕版"
			}
			if partsCnt > 0 {
				updatingDesc = append(updatingDesc, fmt.Sprintf("%s %dP", role, partsCnt))
			} else {
				updatingDesc = append(updatingDesc, role)
			}
		}

		if v.SourceType == model.SourceOfficial {
			hasOfficial = true
		} else {
			hasThirdParty = true
			if v.Variant == model.VariantClean {
				hasClean = true
			} else if v.Variant == model.VariantDanmaku {
				hasDanmaku = true
			}
		}
	}

	graceDur := time.Duration(policy.MissingGraceHours) * time.Hour
	mismatchSec := policy.DurationMismatchMinutes * 60

	// 1. 存在正在连载追更的视频
	if updatingCount > 0 {
		return model.SessionCompletenessLiveUpdating, fmt.Sprintf("分P连载追更中（%s）", strings.Join(updatingDesc, " / "))
	}

	// 2. 三源已齐可立即核对时长。缺源只使用配置的宽限期，不叠加固定等待。
	if hasOfficial && !(hasClean && hasDanmaku) && estimateSessionAge(&daily, now) < graceDur {
		return model.SessionCompletenessLiveUpdating, fmt.Sprintf("已有官方回放，等待第三方录播同步齐备（%dh 宽限期内）", policy.MissingGraceHours)
	}

	// 3. 有第三方但无官方：
	//    - 早于官方开档日（2021-09-02）的历史录播天然无官方回放，归为「历史录播归档」；
	//    - 2021-09-02 及之后按宽限期区分「待官方发布」与「确认无官方回放」。
	if !hasOfficial && hasThirdParty {
		sd := strings.TrimSpace(sess.StreamDate)
		if sd != "" && sd < model.HistoricalOfficialStartDate {
			return model.SessionCompletenessHistoricalArchive, "早期历史录播归档（官方回放始于 2021-09-02）"
		}
		if estimateSessionAge(&daily, now) < graceDur {
			return model.SessionCompletenessWaitingOfficial, fmt.Sprintf("已有第三方录播，等待官方回放发布（%dh 宽限期内）", policy.MissingGraceHours)
		}
		return model.SessionCompletenessMissingOfficial, "超过宽限期仍无官方回放，仅第三方留档"
	}

	// 4. 有官方但无第三方
	if hasOfficial && !hasThirdParty {
		return model.SessionCompletenessMissingThirdParty, "仅有官方回放，暂缺第三方录播"
	}

	// 5. 各版本取实际覆盖时长的极差，避免只对照最长的第三方而漏掉较短版本。
	durations := variantDurations(daily.Videos)
	shortest, longest := math.MaxInt, 0
	for _, seconds := range durations {
		shortest = min(shortest, seconds)
		longest = max(longest, seconds)
	}
	if diff := longest - shortest; diff >= mismatchSec {
		clean, danmaku := durations[model.VariantClean], durations[model.VariantDanmaku]
		if min(clean, danmaku) == shortest && max(clean, danmaku) == longest {
			return model.SessionCompletenessDurationMismatch, fmt.Sprintf("第三方纯净版与弹幕版录制时长差 %d 分钟，疑似某版缺P", diff/60)
		}
		return model.SessionCompletenessDurationMismatch, fmt.Sprintf("官方与第三方录制时长差 %d 分钟，建议核查缺P或偏移", diff/60)
	}

	// 6. 稳态齐备
	if hasOfficial && hasClean && hasDanmaku {
		return model.SessionCompletenessComplete, "官方 + 第三方纯净/弹幕三源齐全"
	}
	if hasOfficial && hasThirdParty {
		return model.SessionCompletenessComplete, "官方 + 第三方双源齐备"
	}
	return model.SessionCompletenessComplete, ""
}
