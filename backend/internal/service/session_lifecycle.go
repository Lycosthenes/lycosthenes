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
	DurationMismatchMinutes   int  `json:"duration_mismatch_minutes"`    // 同场官方与第三方总时长差超过多少分钟视为「时长差异/疑似缺P」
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

// estimateSessionAge 计算距该直播场次常规开播时刻（北京时间当天 18:00）已过去的时间
func estimateSessionAge(streamDate string, fallbackPub time.Time, now time.Time) time.Duration {
	if t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(streamDate), cstLocation); err == nil {
		anchor := t.Add(18 * time.Hour)
		age := now.Sub(anchor)
		if age < 0 {
			return 0
		}
		return age
	}
	if !fallbackPub.IsZero() {
		age := now.Sub(fallbackPub)
		if age < 0 {
			return 0
		}
		return age
	}
	return 365 * 24 * time.Hour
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
) (newStatus string, partsChanged bool) {
	policy = policy.Normalized()

	if existing != nil && existing.SyncStatus == model.VideoSyncLocked {
		return model.VideoSyncLocked, false
	}

	age := estimateSessionAge(streamDate, pubTime, now)

	// 首次入库的新视频：24 小时内的新场次进入 updating 追踪，历史老视频直接 settled
	if existing == nil {
		if age < 24*time.Hour {
			return model.VideoSyncUpdating, true
		}
		return model.VideoSyncSettled, false
	}

	// 已有视频：检测分P数或总时长是否仍在增长（容忍 30 秒以内元数据微调）
	grew := newPartsCount > prevPartsCount || newDuration > existing.Duration+30
	if grew {
		return model.VideoSyncUpdating, true
	}

	// 未增长：仅在当前处于 updating 状态时检查静默封口条件
	if existing.SyncStatus == model.VideoSyncUpdating {
		lastChange := existing.UpdatedAt
		if existing.LastPartsChangedAt != nil && !existing.LastPartsChangedAt.IsZero() {
			lastChange = *existing.LastPartsChangedAt
		} else if !existing.PubDate.IsZero() {
			lastChange = existing.PubDate
		}
		quietDur := time.Duration(policy.SettleQuietHours) * time.Hour
		if age < 24*time.Hour || now.Sub(lastChange) < quietDur {
			return model.VideoSyncUpdating, false
		}
		return model.VideoSyncSettled, false
	}

	// 历史回查兜底：24 小时内的新场次如果被错误标记为空状态，恢复为 updating；其余保持 settled
	if existing.SyncStatus == "" && age < 24*time.Hour {
		return model.VideoSyncUpdating, false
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
		officialDur   int
		cleanDur      int
		danmakuDur    int
		tpMaxDur      int
		latestPub     time.Time
	)

	for _, v := range sess.Videos {
		if v.PubDate.After(latestPub) {
			latestPub = v.PubDate
		}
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
			officialDur += v.Duration
		} else {
			hasThirdParty = true
			tpSpan := int(v.OffsetSec) + v.Duration
			if tpSpan > tpMaxDur {
				tpMaxDur = tpSpan
			}
			if v.Variant == model.VariantClean {
				hasClean = true
				if tpSpan > cleanDur {
					cleanDur = tpSpan
				}
			} else if v.Variant == model.VariantDanmaku {
				hasDanmaku = true
				if tpSpan > danmakuDur {
					danmakuDur = tpSpan
				}
			}
		}
	}

	age := estimateSessionAge(sess.StreamDate, latestPub, now)
	graceDur := time.Duration(policy.MissingGraceHours) * time.Hour
	mismatchSec := policy.DurationMismatchMinutes * 60

	// 1. 存在正在连载追更的视频
	if updatingCount > 0 {
		return model.SessionCompletenessLiveUpdating, fmt.Sprintf("分P连载追更中（%s）", strings.Join(updatingDesc, " / "))
	}

	// 2. 距开播未满 18 小时且未集齐三源，仍视为正常更新窗口
	if age < 18*time.Hour && !(hasOfficial && hasClean && hasDanmaku) {
		return model.SessionCompletenessLiveUpdating, "开播 18 小时内，等待官方回放与第三方双流同步齐备"
	}

	// 3. 有第三方但无官方：
	//    - 早于官方开档日（2021-09-02）的历史录播天然无官方回放，归为「历史录播归档」；
	//    - 2021-09-02 及之后按宽限期区分「待官方发布」与「确认无官方回放」。
	if !hasOfficial && hasThirdParty {
		sd := strings.TrimSpace(sess.StreamDate)
		if sd != "" && sd < model.HistoricalOfficialStartDate {
			return model.SessionCompletenessHistoricalArchive, "早期历史录播归档（官方回放始于 2021-09-02）"
		}
		if age < graceDur {
			return model.SessionCompletenessWaitingOfficial, fmt.Sprintf("已有第三方录播，等待官方回放发布（%dh 宽限期内）", policy.MissingGraceHours)
		}
		return model.SessionCompletenessMissingOfficial, "超过宽限期仍无官方回放，仅第三方留档"
	}

	// 4. 有官方但无第三方
	if hasOfficial && !hasThirdParty {
		if age < graceDur {
			return model.SessionCompletenessLiveUpdating, fmt.Sprintf("已有官方回放，等待第三方录播同步（%dh 宽限期内）", policy.MissingGraceHours)
		}
		return model.SessionCompletenessMissingThirdParty, "仅有官方回放，暂缺第三方录播"
	}

	// 5. 多源并存但时长差异过大（疑似漏录/缺P/断播未合并）
	if hasOfficial && hasThirdParty && officialDur > 0 && tpMaxDur > 0 {
		diff := int(math.Abs(float64(officialDur - tpMaxDur)))
		if diff >= mismatchSec {
			return model.SessionCompletenessDurationMismatch, fmt.Sprintf("官方与第三方总时长差 %d 分钟，建议核查缺P或偏移", diff/60)
		}
	}
	if hasClean && hasDanmaku && cleanDur > 0 && danmakuDur > 0 {
		diff := int(math.Abs(float64(cleanDur - danmakuDur)))
		if diff >= mismatchSec {
			return model.SessionCompletenessDurationMismatch, fmt.Sprintf("第三方纯净版与弹幕版时长差 %d 分钟，疑似某版缺P", diff/60)
		}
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
