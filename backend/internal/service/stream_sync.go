package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/bilibili"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	reFullDateSync        = regexp.MustCompile(`(20[12][0-9])[-./年\s]?(0[1-9]|1[0-2])[-./月\s]?(0[1-9]|[12][0-9]|3[01])`)
	reFlexDateSync        = regexp.MustCompile(`(20[12][0-9])[-./年](\d{1,2})[-./月](\d{1,2})(?:日|[^\d]|$)`)
	reShortDateSync       = regexp.MustCompile(`(?:^|[^\dA-Za-z])(1[6-9]|2[0-9])(0[1-9]|1[0-2])(0[1-9]|[12][0-9]|3[01])(?:$|[^\dA-Za-z])`)
	reBracketMonthDaySync = regexp.MustCompile(`(?:【|\[)\s*(1[0-2]|0?[1-9])\s*(?:\.|月)\s*(3[01]|[12][0-9]|0?[1-9])(?:日)?`)
	reLeadingMonthDaySync = regexp.MustCompile(`^\s*(1[0-2]|0?[1-9])\s*(?:\.|月)\s*(3[01]|[12][0-9]|0?[1-9])(?:日)?`)
	reCnMonthDaySync      = regexp.MustCompile(`(1[0-2]|0?[1-9])月(3[01]|[12][0-9]|0?[1-9])日`)
	reFlashbackYearSync   = regexp.MustCompile(`梦回\s*(201[4-9]|202[0-9])`)
)

// normalizeFullWidthDigits 将标题中偶发的全角数字与全角点转为半角（如【６.8公主连结】->【6.8公主连结】）
func normalizeFullWidthDigits(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r >= '０' && r <= '９':
			b.WriteRune('0' + (r - '０'))
		case r == '．':
			b.WriteRune('.')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// isNonDateUnitSuffix 过滤【1.12.2】【1.5倍速】【2.0版本】等紧跟版本号或量词后缀的伪日期；
// 注意不可裁剪前导空格，也不能把常见游戏首字（如「星」露谷物语、「集」合吧！动物森友会）加入黑名单。
func isNonDateUnitSuffix(tail string) bool {
	if tail == "" {
		return false
	}
	if tail[0] == '.' || (tail[0] >= '0' && tail[0] <= '9') {
		return true
	}
	lower := strings.ToLower(tail)
	for _, bad := range []string{"倍", "版", "小时", "分钟", "gb", "mb", "kb", "hz", "fps"} {
		if strings.HasPrefix(lower, bad) {
			return true
		}
	}
	return false
}

// resolveYearlessMonthDay 结合发稿时间（以及标题中如「梦回2016」的显式年份）推导无年份月日对应的真实年份
func resolveYearlessMonthDay(normTitle, mm, dd string, pubTime time.Time) (string, bool) {
	if fm := reFlashbackYearSync.FindStringSubmatch(normTitle); len(fm) == 2 {
		cand := fmt.Sprintf("%s-%s-%s", fm[1], mm, dd)
		if _, err := time.Parse("2006-01-02", cand); err == nil {
			return cand, true
		}
	}
	if pubTime.IsZero() {
		return "", false
	}
	pubDay := time.Date(pubTime.Year(), pubTime.Month(), pubTime.Day(), 0, 0, 0, 0, time.UTC)
	for _, year := range []int{pubTime.Year(), pubTime.Year() - 1} {
		cand := fmt.Sprintf("%04d-%s-%s", year, mm, dd)
		t, err := time.Parse("2006-01-02", cand)
		if err != nil {
			continue
		}
		if !t.After(pubDay.AddDate(0, 0, 7)) {
			return cand, true
		}
	}
	return "", false
}

// InferStreamDateFromTitle 从标题智能提取直播日期（支持：
// "261218" -> "2026-12-18"、"2021年9月2日" -> "2021-09-02"、
// 以及早期 7026006 无年份格式 "【12.25 EBF5】"/"【6.25 梦回2016】"/"3.24，..." 结合 pubTime 自动跨年回推）
func InferStreamDateFromTitle(title string, pubTime time.Time) string {
	normTitle := normalizeFullWidthDigits(title)
	notFuture := func(t time.Time) bool {
		if pubTime.IsZero() {
			return true
		}
		pubDay := time.Date(pubTime.Year(), pubTime.Month(), pubTime.Day(), 0, 0, 0, 0, time.UTC)
		return !t.After(pubDay.AddDate(0, 0, 14))
	}

	if m := reFullDateSync.FindStringSubmatch(normTitle); len(m) == 4 {
		candidate := fmt.Sprintf("%s-%s-%s", m[1], m[2], m[3])
		if t, err := time.Parse("2006-01-02", candidate); err == nil && notFuture(t) {
			return candidate
		}
	}
	if m := reFlexDateSync.FindStringSubmatch(normTitle); len(m) == 4 {
		candidate := fmt.Sprintf("%s-%s-%s", m[1], pad2(m[2]), pad2(m[3]))
		if t, err := time.Parse("2006-01-02", candidate); err == nil && notFuture(t) {
			return candidate
		}
	}
	if m := reShortDateSync.FindStringSubmatch(normTitle); len(m) == 4 {
		candidate := fmt.Sprintf("20%s-%s-%s", m[1], m[2], m[3])
		if t, err := time.Parse("2006-01-02", candidate); err == nil && notFuture(t) {
			return candidate
		}
	}
	// 无年份括号月日格式：【1.10 Stick Fight】、【12.25 EBF5 ...】、【６.8公主连结】、【6.25 梦回2016】
	for _, re := range []*regexp.Regexp{reBracketMonthDaySync, reLeadingMonthDaySync} {
		if idx := re.FindStringSubmatchIndex(normTitle); len(idx) == 6 {
			tail := normTitle[idx[1]:]
			if !isNonDateUnitSuffix(tail) {
				if cand, ok := resolveYearlessMonthDay(normTitle, pad2(normTitle[idx[2]:idx[3]]), pad2(normTitle[idx[4]:idx[5]]), pubTime); ok {
					return cand
				}
			}
		}
	}
	// 标题任意位置的显式中文月日（如 "pi和小伙伴们的日常3月6日"）
	if m := reCnMonthDaySync.FindStringSubmatch(normTitle); len(m) == 3 {
		if cand, ok := resolveYearlessMonthDay(normTitle, pad2(m[1]), pad2(m[2]), pubTime); ok {
			return cand
		}
	}
	return pubTime.Format("2006-01-02")
}

type UpsertVideoOpts struct {
	SourceType      string
	StreamDate      string
	SessionID       uint
	ForceNewStream  bool
	PreserveSession bool // 已存在视频在对账/补分P时保留原有 SessionID 与 OffsetSec，不重新归并场次
	OffsetSec       float64
	VariantMode     string
}

const (
	settingOfficialCursorOID   = "sync_official_cursor_oid"
	settingBackupCursorOID     = "sync_backup_cursor_oid"
	settingLastFullReconcileAt = "sync_last_full_reconcile_at"
)

type SyncRequest struct {
	Mode         string `json:"mode"`          // "latest" (拉取最新) | "older" (向后拉取更早历史直播) | "catchup_backup" (专门按日期补齐缺失第三方录播)
	Count        int    `json:"count"`         // 目标新增直播场次规模 (默认 12, 最大 40)
	SyncOfficial bool   `json:"sync_official"` // 是否拉取 13046 官方直播回放系列
	SyncBackup   bool   `json:"sync_backup"`   // 是否拉取 1957464 第三方备份空间投稿
}

type SyncResult struct {
	Mode             string `json:"mode"`
	ImportedOfficial int    `json:"imported_official"`
	ImportedBackup   int    `json:"imported_backup"`
	UpdatedParts     int    `json:"updated_parts"` // L1 列表扫描中免费 Diff 补全/更新分P的已有视频数
	SkippedShort     int    `json:"skipped_short"`
	ScannedOfficial  int    `json:"scanned_official"`
	ScannedBackup    int    `json:"scanned_backup"`
	NewSessions      int    `json:"new_sessions"`
	TargetDate       string `json:"target_date,omitempty"` // 本轮第三方备份对齐到的目标日期
	Trigger          string `json:"trigger"`               // "startup" | "periodic" | "manual"
}

type SyncStatus struct {
	Running               bool             `json:"running"`
	CurrentTaskKind       string           `json:"current_task_kind,omitempty"`
	CurrentTaskTrigger    string           `json:"current_task_trigger,omitempty"`
	AutoSyncEnabled       bool             `json:"auto_sync_enabled"`
	IntervalMinutes       int              `json:"interval_minutes"`
	Policy                SyncPolicy       `json:"policy"`
	UpdatingVideos        int64            `json:"updating_videos"`
	LastSyncAt            *time.Time       `json:"last_sync_at,omitempty"`
	LastRefreshAt         *time.Time       `json:"last_refresh_at,omitempty"`
	LastFullReconcileAt   *time.Time       `json:"last_full_reconcile_at,omitempty"`
	LastReconcileResult   *ReconcileResult `json:"last_reconcile_result,omitempty"`
	LastError             string           `json:"last_error,omitempty"`
	LastResult            *SyncResult      `json:"last_result,omitempty"`
	OfficialHasMore       bool             `json:"official_has_more"`
	BackupHasMore         bool             `json:"backup_has_more"`
	TotalSessions         int64            `json:"total_sessions"`
	UntaggedSessions      int64            `json:"untagged_sessions"`
	TaggedSessions        int64            `json:"tagged_sessions"`
	MissingBackupSessions int64            `json:"missing_backup_sessions"`
	TotalVideos           int64            `json:"total_videos"`
}

type RefreshResult struct {
	Checked int      `json:"checked"`
	Updated int      `json:"updated"`
	Settled int      `json:"settled"`
	Failed  int      `json:"failed"`
	Details []string `json:"details,omitempty"`
}

type StreamSyncService struct {
	changes   *ChangeFeed
	cfg       *config.Config
	db        *gorm.DB
	bili      *bilibili.Client
	consensus *ConsensusService
	alerts    *AlertService
	aiAuto    *AIAutoTagService

	workerID string
	stopLoop chan struct{}
	stopOnce sync.Once
	runMu    sync.Mutex // 保证同一时刻只有一个同步任务在执行

	stateMu             sync.RWMutex
	running             bool
	currentTaskKind     string
	currentTaskTrigger  string
	lastSyncAt          *time.Time
	lastRefreshAt       *time.Time
	lastFullReconcileAt *time.Time
	lastReconcileResult *ReconcileResult
	lastError           string
	lastResult          *SyncResult
	officialCursorOID   int64
	officialHasMore     bool
	backupCursorOID     int64
	backupHasMore       bool
	backupCursors       map[int64]int64
	backupHasMoreMap    map[int64]bool
}

func (s *StreamSyncService) SetChangeFeed(feed *ChangeFeed) { s.changes = feed }

func NewStreamSyncService(
	cfg *config.Config,
	db *gorm.DB,
	bili *bilibili.Client,
	consensus *ConsensusService,
) *StreamSyncService {
	svc := &StreamSyncService{
		workerID:         uuid.NewString(),
		stopLoop:         make(chan struct{}),
		cfg:              cfg,
		db:               db,
		bili:             bili,
		consensus:        consensus,
		officialHasMore:  true,
		backupHasMore:    true,
		backupCursors:    make(map[int64]int64),
		backupHasMoreMap: make(map[int64]bool),
	}
	for _, src := range svc.effectiveBackupSources() {
		svc.backupHasMoreMap[src.MID] = true
	}
	svc.loadPersistedCursors()
	return svc
}

func (s *StreamSyncService) startSyncTaskRun(ctx context.Context, kind, trigger string) (*model.SyncTaskRun, error) {
	select {
	case <-s.stopLoop:
		return nil, ErrServiceStopping
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}
	now := time.Now().UTC()
	expires := now.Add(taskLease)
	if trigger == "" {
		trigger = "manual"
	}
	run := &model.SyncTaskRun{
		Kind:      kind,
		Trigger:   trigger,
		Status:    "running",
		Summary:   "正在执行...",
		StartedAt: now, WorkerID: s.workerID, HeartbeatAt: &now, LeaseUntil: &expires,
	}
	if err := s.db.WithContext(ctx).Create(run).Error; err != nil {
		return nil, err
	}
	s.stateMu.Lock()
	s.running = true
	s.currentTaskKind = kind
	s.currentTaskTrigger = trigger
	s.stateMu.Unlock()
	return run, nil
}

func (s *StreamSyncService) finishSyncTaskRun(run *model.SyncTaskRun, status, summary string, imported, updated, scanned int, errMsg string) {
	now := time.Now()
	s.stateMu.Lock()
	s.running = false
	s.currentTaskKind = ""
	s.currentTaskTrigger = ""
	s.stateMu.Unlock()
	if run == nil || run.ID == 0 {
		return
	}
	durMs := now.Sub(run.StartedAt).Milliseconds()
	result := ownedTask(s.db, &model.SyncTaskRun{}, run.ID, s.workerID).Updates(map[string]any{
		"status":      status,
		"summary":     summary,
		"imported":    imported,
		"updated":     updated,
		"scanned":     scanned,
		"error_msg":   errMsg,
		"finished_at": &now,
		"duration_ms": durMs,
	})
	if result.Error != nil {
		log.Printf("[Sync] 更新任务 #%d 失败: %v", run.ID, result.Error)
	}
}

// ListSyncTaskRuns 返回最近的同步与对账任务执行历史
func (s *StreamSyncService) ListSyncTaskRuns(limit int) []model.SyncTaskRun {
	if limit <= 0 || limit > 100 {
		limit = 40
	}
	var runs []model.SyncTaskRun
	s.db.Order("id DESC").Limit(limit).Find(&runs)
	return runs
}

func (s *StreamSyncService) SetAlertService(alerts *AlertService) {
	s.alerts = alerts
}

func (s *StreamSyncService) SetAIAutoTagService(ai *AIAutoTagService) {
	s.aiAuto = ai
}

func (s *StreamSyncService) effectiveBackupSources() []config.BackupSourceConfig {
	if s.cfg == nil {
		return nil
	}
	return s.cfg.EffectiveBackupSources()
}

func (s *StreamSyncService) loadPersistedCursors() {
	keys := []string{settingOfficialCursorOID, settingBackupCursorOID, settingLastFullReconcileAt}
	sourceByKey := make(map[string]int64)
	for _, src := range s.effectiveBackupSources() {
		k := src.CursorSettingKey()
		keys = append(keys, k)
		sourceByKey[k] = src.MID
	}
	var rows []model.AppSetting
	s.db.Where("key IN ?", keys).Find(&rows)
	for _, r := range rows {
		if r.Key == settingLastFullReconcileAt {
			if ts, err := time.Parse(time.RFC3339, strings.TrimSpace(r.Value)); err == nil {
				tCopy := ts
				s.lastFullReconcileAt = &tCopy
			}
			continue
		}
		val, err := strconv.ParseInt(strings.TrimSpace(r.Value), 10, 64)
		if err != nil || val <= 0 {
			continue
		}
		if r.Key == settingOfficialCursorOID {
			s.officialCursorOID = val
		} else if r.Key == settingBackupCursorOID {
			s.backupCursorOID = val
		}
		if mid, ok := sourceByKey[r.Key]; ok {
			s.backupCursors[mid] = val
		}
	}
}

func (s *StreamSyncService) saveCursor(key string, oid int64) {
	if oid <= 0 {
		return
	}
	_ = s.db.Save(&model.AppSetting{
		Key:   key,
		Value: strconv.FormatInt(oid, 10),
	}).Error
}

// findContiguousOldestOfficialDate 计算当前已收录官方回放连续时间窗口内最早的一天日期
// 自动忽略跨度超过 60 天的孤立早期测试场次（如去年手动导入的一条视频），确保第三方补齐范围精准且不浪费翻页
func (s *StreamSyncService) findContiguousOldestOfficialDate() string {
	var dates []string
	s.db.Model(&model.Video{}).
		Where("source_type = ? AND stream_date != ''", model.SourceOfficial).
		Distinct("stream_date").
		Pluck("stream_date", &dates)
	if len(dates) == 0 {
		return ""
	}
	sort.Slice(dates, func(i, j int) bool { return dates[i] > dates[j] })

	oldest := dates[0]
	prevT, err := time.Parse("2006-01-02", oldest)
	if err != nil {
		return oldest
	}
	for i := 1; i < len(dates); i++ {
		curT, err := time.Parse("2006-01-02", dates[i])
		if err != nil {
			continue
		}
		if prevT.Sub(curT) > 60*24*time.Hour {
			break
		}
		oldest = dates[i]
		prevT = curT
	}
	return oldest
}

// inferViewItemDate 从 medialist 列表项推断真实直播日期（优先用分P录制时钟，其次用标题日期，兜底 pubdate）
func inferViewItemDate(item *bilibili.VideoViewData) string {
	if item == nil {
		return ""
	}
	pubTime := time.Unix(item.PubDate, 0)
	titleDate := InferStreamDateFromTitle(item.Title, pubTime)
	if len(item.Pages) > 0 {
		baseYear := inferBaseYearForVideo(titleDate, pubTime)
		if recT, _, ok := ParseRecorderPartMetaWithBaseYear(item.Pages[0].Part, baseYear); ok {
			return recT.Format("2006-01-02")
		}
	}
	return titleDate
}

func dateMinusDays(dateStr string, days int) string {
	t, err := time.Parse("2006-01-02", dateStr)
	if err != nil {
		return dateStr
	}
	return t.AddDate(0, 0, -days).Format("2006-01-02")
}

func (s *StreamSyncService) GetPolicy() SyncPolicy {
	defaultInterval := 30
	if s.cfg != nil && s.cfg.AutoSyncMinutes > 0 {
		defaultInterval = s.cfg.AutoSyncMinutes
	}
	return LoadSyncPolicy(s.db, defaultInterval)
}

func (s *StreamSyncService) UpdatePolicy(p SyncPolicy) (SyncPolicy, error) {
	return SaveSyncPolicy(s.db, p)
}

// IsTrustedOwnerMID 校验视频作者是否属于当前配置的官方主播或第三方录播白名单
func (s *StreamSyncService) IsTrustedOwnerMID(mid int64) bool {
	if mid <= 0 || s.cfg == nil {
		return false
	}
	snap := s.cfg.SnapshotRuntimeSources()
	if snap.TargetUPMID > 0 && mid == snap.TargetUPMID {
		return true
	}
	if snap.BackupUPMID > 0 && mid == snap.BackupUPMID {
		return true
	}
	for _, src := range s.effectiveBackupSources() {
		if src.MID == mid {
			return true
		}
	}
	return false
}

// StartBackgroundLoop 启动动态热配置后台循环：
// 1) 按 scan_interval_minutes 自动拉取官方/第三方最新场次；
// 2) 按 updating_refresh_minutes 自动复查连载中（sync_status = updating）视频的分P增量（不预热雪碧图）；
// 3) 管理员在后台调整 SyncPolicy 后 1 分钟内自动热生效，无需重启进程。
func (s *StreamSyncService) StartBackgroundLoop(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		policy := s.GetPolicy()
		var lastScanAt time.Time
		var lastUpdatingAt time.Time

		if policy.AutoSyncEnabled {
			snap := s.cfg.SnapshotRuntimeSources()
			hasSources := (snap.TargetUPMID > 0 && snap.OfficialSeriesID > 0) || len(s.effectiveBackupSources()) > 0
			if !hasSources {
				log.Println("ℹ️  [AutoSync] 尚未配置目标主播或第三方录播源，跳过启动拉取（请在管理后台「概览与配置」中添加数据源）")
				lastScanAt = time.Now()
				lastUpdatingAt = time.Now()
			} else {
				initCnt := s.cfg.InitialSyncCount
				if initCnt <= 0 {
					initCnt = 15
				}
				log.Printf("🔄 [AutoSync] 启动自动同步：正在拉取 %s(%d) 及已配置第三方录播源最近 %d 场直播回放...",
					snap.TargetUPName, snap.TargetUPMID, initCnt)

				syncCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
				res, err := s.SyncStreams(syncCtx, SyncRequest{
					Mode:         "latest",
					Count:        initCnt,
					SyncOfficial: true,
					SyncBackup:   true,
				}, "startup")
				cancel()
				lastScanAt = time.Now()
				if err != nil {
					log.Printf("⚠️ [AutoSync] 启动同步部分失败: %v", err)
				} else {
					log.Printf("✅ [AutoSync] 启动同步完成: 官方 +%d, 第三方 +%d (新建 %d 场直播)",
						res.ImportedOfficial, res.ImportedBackup, res.NewSessions)
				}

				rCtx, rCancel := context.WithTimeout(ctx, 60*time.Second)
				if rr, rErr := s.RefreshUpdatingVideos(rCtx); rErr == nil && (rr.Updated > 0 || rr.Settled > 0) {
					log.Printf("🔁 [AutoSync] 启动连载复查: 检查 %d 条, 追更 +%d 条, 封口 %d 条", rr.Checked, rr.Updated, rr.Settled)
				}
				rCancel()
				lastUpdatingAt = time.Now()
			}
		} else {
			log.Println("⏸️  [AutoSync] 后台自动同步已在策略中暂停（仍可通过管理后台手动触发）")
		}

		ticker := time.NewTicker(1 * time.Minute)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-s.stopLoop:
				return
			case <-ticker.C:
				p := s.GetPolicy()
				if !p.AutoSyncEnabled {
					continue
				}
				tickSnap := s.cfg.SnapshotRuntimeSources()
				if (tickSnap.TargetUPMID <= 0 || tickSnap.OfficialSeriesID <= 0) && len(s.effectiveBackupSources()) == 0 {
					continue
				}
				now := time.Now()
				if lastScanAt.IsZero() || now.Sub(lastScanAt) >= time.Duration(p.ScanIntervalMinutes)*time.Minute {
					tCtx, tCancel := context.WithTimeout(ctx, 75*time.Second)
					r, tErr := s.SyncStreams(tCtx, SyncRequest{
						Mode:         "latest",
						Count:        10,
						SyncOfficial: true,
						SyncBackup:   true,
					}, "periodic")
					tCancel()
					lastScanAt = time.Now()
					if tErr != nil {
						log.Printf("⚠️ [AutoSync] 定时巡检异常: %v", tErr)
					} else if r.ImportedOfficial > 0 || r.ImportedBackup > 0 {
						log.Printf("✨ [AutoSync] 定时巡检发现新直播: 官方 +%d, 备份 +%d", r.ImportedOfficial, r.ImportedBackup)
					}
				}

				if lastUpdatingAt.IsZero() || now.Sub(lastUpdatingAt) >= time.Duration(p.UpdatingRefreshMinutes)*time.Minute {
					uCtx, uCancel := context.WithTimeout(ctx, 60*time.Second)
					rr, uErr := s.RefreshUpdatingVideos(uCtx)
					uCancel()
					lastUpdatingAt = time.Now()
					if uErr != nil {
						log.Printf("⚠️ [AutoSync] 连载分P复查异常: %v", uErr)
					} else if rr.Updated > 0 || rr.Settled > 0 {
						log.Printf("🔁 [AutoSync] 连载分P复查完成: 检查 %d 条, 追更 %d 条, 封口 %d 条", rr.Checked, rr.Updated, rr.Settled)
					}
				}

				// 可选：同步后自动分析最新已封口且未打标的场次（默认关闭，需在管理后台主动启用，并严格受预算与熔断器约束）
				if s.aiAuto != nil {
					if started := s.aiAuto.RunAutoTagPendingSessions(ctx); started > 0 {
						log.Printf("🤖 [AutoSync] 已自动触发 %d 场新直播的 AI 视觉分段分析", started)
					}
				}

				// L3: 低频全量列表与分P自动对账（默认每 7 天一次，仅在到期后执行，避免每次重启空刷）
				if p.FullReconcileEnabled {
					s.stateMu.RLock()
					lastFull := s.lastFullReconcileAt
					s.stateMu.RUnlock()
					interval := time.Duration(p.FullReconcileIntervalDays) * 24 * time.Hour
					// 若从未跑过全量对账，且当前处于凌晨低峰（02:00-06:00），或在已过 interval 后自动执行
					shouldRunFull := false
					if lastFull != nil && now.Sub(*lastFull) >= interval {
						shouldRunFull = true
					} else if lastFull == nil {
						hour := now.In(cstLocation).Hour()
						if hour >= 2 && hour < 6 {
							shouldRunFull = true
						}
					}
					if shouldRunFull {
						fCtx, fCancel := context.WithTimeout(ctx, 15*time.Minute)
						fr, fErr := s.ReconcileStreams(fCtx, ReconcileOpts{
							Scope:        "full",
							FixAnomalies: true,
							Trigger:      "periodic_weekly",
						})
						fCancel()
						if fErr != nil {
							log.Printf("⚠️ [AutoSync] L3 每周全量对账异常: %v", fErr)
						} else if fr != nil {
							log.Printf("✅ [AutoSync] L3 全量列表与分P对账完成: 扫描 %d 条, 新增 +%d, 补全分P %d, 自愈异常 %d, 耗时 %ds",
								fr.ScannedItems, fr.ImportedVideos, fr.UpdatedParts, fr.AnomalyFixed, fr.DurationSec)
						}
					}
				}
			}
		}
	}()
	return done
}

// StopBackgroundLoop 停止新的巡检，已开始的同步继续使用其执行上下文。
func (s *StreamSyncService) StopBackgroundLoop() {
	s.stopOnce.Do(func() { close(s.stopLoop) })
}

// RefreshUpdatingVideos 扫描所有处于 updating 状态（以及近 48h 内未锁定）的视频，复查分P与时长变化，并在过静默期后自动封口
func (s *StreamSyncService) RefreshUpdatingVideos(ctx context.Context) (*RefreshResult, error) {
	s.runMu.Lock()
	defer s.runMu.Unlock()

	taskRun, err := s.startSyncTaskRun(ctx, "refresh_updating", "auto_or_manual")
	if err != nil {
		return nil, err
	}
	ctx, stopHeartbeat := withTaskHeartbeat(ctx, s.db, &model.SyncTaskRun{}, taskRun.ID, s.workerID)
	defer stopHeartbeat()
	cutoffDate := time.Now().In(cstLocation).AddDate(0, 0, -2).Format("2006-01-02")
	var targets []model.Video
	if err := s.db.Where("(sync_status = ? OR (sync_status != ? AND stream_date >= ?))",
		model.VideoSyncUpdating, model.VideoSyncLocked, cutoffDate).
		Order("stream_date DESC, id DESC").
		Limit(30).
		Find(&targets).Error; err != nil {
		s.finishSyncTaskRun(taskRun, "failed", "查询连载视频失败", 0, 0, 0, err.Error())
		return nil, err
	}

	res := &RefreshResult{}
	var failures []string
	for _, v := range targets {
		if ctx.Err() != nil {
			break
		}
		if v.SyncStatus == model.VideoSyncLocked {
			continue
		}
		res.Checked++
		var prevParts int64
		s.db.Model(&model.VideoPart{}).Where("video_id = ?", v.ID).Count(&prevParts)
		prevDur := v.Duration
		prevStatus := v.SyncStatus

		updatedVideo, err := s.UpsertVideoByBVID(ctx, v.BVID, UpsertVideoOpts{
			SourceType:      v.SourceType,
			SessionID:       v.SessionID,
			PreserveSession: true,
		})
		if err != nil {
			res.Failed++
			detail := fmt.Sprintf("%s 失败: %v", v.BVID, err)
			failures = append(failures, detail)
			res.Details = append(res.Details, detail)
			continue
		}
		newParts := len(updatedVideo.Parts)
		if newParts > int(prevParts) || updatedVideo.Duration > prevDur+30 {
			res.Updated++
			res.Details = append(res.Details, fmt.Sprintf("%s 分P %d→%d / 时长 %ds→%ds", v.BVID, prevParts, newParts, prevDur, updatedVideo.Duration))
		} else if prevStatus == model.VideoSyncUpdating && updatedVideo.SyncStatus == model.VideoSyncSettled {
			res.Settled++
			res.Details = append(res.Details, fmt.Sprintf("%s 已过静默期自动封口 (%dP)", v.BVID, newParts))
		}
	}

	now := time.Now()
	s.stateMu.Lock()
	s.lastRefreshAt = &now
	s.stateMu.Unlock()
	sumText := fmt.Sprintf("检查 %d 条连载源，分P增长 %d 条，自动封口 %d 条", res.Checked, res.Updated, res.Settled)
	st := "done"
	errStr := strings.Join(failures, "; ")
	if res.Failed > 0 && res.Checked == res.Failed {
		st = "failed"
	}
	if err := ctx.Err(); err != nil {
		s.finishSyncTaskRun(taskRun, "failed", "刷新中断", 0, res.Updated, res.Checked, err.Error())
		return res, err
	}
	s.finishSyncTaskRun(taskRun, st, sumText, 0, res.Updated, res.Checked, errStr)
	return res, nil
}

// RefreshVideoByBVID 强制复查单个 BV 的最新分P与时长（不预热雪碧图，由打开工作台按需懒缓存）
func (s *StreamSyncService) RefreshVideoByBVID(ctx context.Context, bvid string) (*model.Video, int, int, error) {
	s.runMu.Lock()
	defer s.runMu.Unlock()

	var existing model.Video
	if err := s.db.Where("bvid = ?", bvid).First(&existing).Error; err != nil {
		return nil, 0, 0, err
	}
	var prevParts int64
	s.db.Model(&model.VideoPart{}).Where("video_id = ?", existing.ID).Count(&prevParts)

	updated, err := s.UpsertVideoByBVID(ctx, existing.BVID, UpsertVideoOpts{
		SourceType:      existing.SourceType,
		SessionID:       existing.SessionID,
		PreserveSession: true,
	})
	if err != nil {
		return nil, int(prevParts), 0, err
	}
	return updated, int(prevParts), len(updated.Parts), nil
}

// RefreshSessionVideos 刷新指定场次下的全部未锁定视频分P与时长
func (s *StreamSyncService) RefreshSessionVideos(ctx context.Context, sessionID uint) (*RefreshResult, error) {
	s.runMu.Lock()
	defer s.runMu.Unlock()

	var vids []model.Video
	if err := s.db.Where("session_id = ?", sessionID).Order("id ASC").Find(&vids).Error; err != nil {
		return nil, err
	}
	res := &RefreshResult{}
	for _, v := range vids {
		if ctx.Err() != nil {
			break
		}
		res.Checked++
		var prevParts int64
		s.db.Model(&model.VideoPart{}).Where("video_id = ?", v.ID).Count(&prevParts)
		prevDur := v.Duration
		updated, err := s.UpsertVideoByBVID(ctx, v.BVID, UpsertVideoOpts{
			SourceType: v.SourceType,
			SessionID:  v.SessionID,
		})
		if err != nil {
			res.Failed++
			res.Details = append(res.Details, fmt.Sprintf("%s 失败: %v", v.BVID, err))
			continue
		}
		if len(updated.Parts) != int(prevParts) || updated.Duration != prevDur {
			res.Updated++
			res.Details = append(res.Details, fmt.Sprintf("%s 分P %d→%d / 时长 %ds→%ds", v.BVID, prevParts, len(updated.Parts), prevDur, updated.Duration))
		}
	}
	return res, nil
}

func (s *StreamSyncService) GetStatus() SyncStatus {
	policy := s.GetPolicy()
	s.stateMu.RLock()
	st := SyncStatus{
		Running:             s.running,
		CurrentTaskKind:     s.currentTaskKind,
		CurrentTaskTrigger:  s.currentTaskTrigger,
		AutoSyncEnabled:     policy.AutoSyncEnabled,
		IntervalMinutes:     policy.ScanIntervalMinutes,
		Policy:              policy,
		LastSyncAt:          s.lastSyncAt,
		LastRefreshAt:       s.lastRefreshAt,
		LastFullReconcileAt: s.lastFullReconcileAt,
		LastReconcileResult: s.lastReconcileResult,
		LastError:           s.lastError,
		LastResult:          s.lastResult,
		OfficialHasMore:     s.officialHasMore,
		BackupHasMore:       s.backupHasMore,
	}
	s.stateMu.RUnlock()

	var totalVideos int64
	s.db.Model(&model.Video{}).Count(&totalVideos)

	var updatingVideos int64
	s.db.Model(&model.Video{}).Where("sync_status = ?", model.VideoSyncUpdating).Count(&updatingVideos)
	st.UpdatingVideos = updatingVideos

	// 统计拥有至少一个视频的有效直播场次数及已打标/待打标场次数
	var validSessionIDs []uint
	s.db.Model(&model.Video{}).Distinct("session_id").Where("session_id > 0").Pluck("session_id", &validSessionIDs)
	totalSessions := int64(len(validSessionIDs))

	var taggedSessions int64
	if len(validSessionIDs) > 0 {
		s.db.Model(&model.Segment{}).
			Where("session_id IN ? AND score > ? AND shadow_hidden = ?", validSessionIDs, HideScoreThreshold, false).
			Distinct("session_id").
			Count(&taggedSessions)
	}

	// 统计存在官方回放但当天尚无任何第三方录播的日期数（避免把同日跨零点 01/02 点场的拆段官方回放误报为缺失第三方）
	var officialDates []string
	s.db.Model(&model.Video{}).Distinct("stream_date").
		Where("session_id > 0 AND source_type = ? AND stream_date != ''", model.SourceOfficial).
		Pluck("stream_date", &officialDates)
	var backupDates []string
	s.db.Model(&model.Video{}).Distinct("stream_date").
		Where("session_id > 0 AND source_type = ? AND stream_date != ''", model.SourceThirdParty).
		Pluck("stream_date", &backupDates)
	bakDateSet := make(map[string]struct{}, len(backupDates))
	for _, d := range backupDates {
		bakDateSet[d] = struct{}{}
	}
	var missingBackup int64
	for _, d := range officialDates {
		if _, ok := bakDateSet[d]; !ok {
			missingBackup++
		}
	}

	st.TotalVideos = totalVideos
	st.TotalSessions = totalSessions
	st.TaggedSessions = taggedSessions
	st.MissingBackupSessions = missingBackup
	st.UntaggedSessions = totalSessions - taggedSessions
	if st.UntaggedSessions < 0 {
		st.UntaggedSessions = 0
	}
	return st
}

// SyncStreams 执行最新巡检 ("latest")、按日期对齐的向后翻页 ("older") 或专向补齐第三方录播 ("catchup_backup")
func (s *StreamSyncService) SyncStreams(ctx context.Context, req SyncRequest, trigger string) (*SyncResult, error) {
	s.runMu.Lock()
	defer s.runMu.Unlock()

	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode != "older" && mode != "catchup_backup" {
		mode = "latest"
	}
	if req.Count <= 0 {
		req.Count = 12
	}
	if req.Count > 40 {
		req.Count = 40
	}
	if trigger == "" {
		trigger = "manual"
	}
	if mode == "catchup_backup" {
		req.SyncOfficial = false
		req.SyncBackup = true
	}

	taskRun, err := s.startSyncTaskRun(ctx, mode, trigger)
	if err != nil {
		return nil, err
	}
	ctx, stopHeartbeat := withTaskHeartbeat(ctx, s.db, &model.SyncTaskRun{}, taskRun.ID, s.workerID)
	defer stopHeartbeat()
	s.stateMu.Lock()
	s.lastError = ""
	offCursor := int64(0)
	bakCursor := int64(0)
	if mode == "older" {
		offCursor = s.officialCursorOID
		bakCursor = s.backupCursorOID
	}
	// catchup_backup 始终从最新 (0) 顺扫至最早官方场次日期，彻底填补中途任何漏抓/补传的第三方录播空洞
	s.stateMu.Unlock()

	var beforeSessions int64
	s.db.Model(&model.StreamSession{}).Count(&beforeSessions)

	res := &SyncResult{
		Mode:    mode,
		Trigger: trigger,
	}
	var errs []string
	batchOldestOfficialDate := ""

	srcSnap := s.cfg.SnapshotRuntimeSources()
	// 1. 同步主播官方回放系列 (如 13046 -> Series 266150 "直播回放")
	if req.SyncOfficial && srcSnap.TargetUPMID > 0 && srcSnap.OfficialSeriesID > 0 {
		maxPages := 3
		if mode == "older" {
			maxPages = 16 // 足以跳过已收录的历史页并拿到新一批官方回放
		}
		cur := offCursor
		hasMore := true
		for p := 0; p < maxPages; p++ {
			page, err := s.bili.ListMedialistResources(ctx, bilibili.MedialistTypeSeries, srcSnap.OfficialSeriesID, cur, 20)
			if err != nil {
				errs = append(errs, "官方系列拉取异常: "+err.Error())
				break
			}
			hasMore = page.HasMore
			if len(page.Items) == 0 {
				if page.LastOID > 0 {
					cur = page.LastOID
				}
				hasMore = false
				break
			}

			stopPage := false
			for _, item := range page.Items {
				if item.AID > 0 {
					cur = item.AID
				}
				res.ScannedOfficial++
				if !srcSnap.MatchesOfficialTitle(item.Title) {
					continue
				}
				itemDate := inferViewItemDate(item)
				if itemDate != "" && (batchOldestOfficialDate == "" || itemDate < batchOldestOfficialDate) {
					batchOldestOfficialDate = itemDate
				}
				if item.Duration > 0 && item.Duration < 60 {
					res.SkippedShort++
					continue
				}
				change, syncErr := s.syncListedVideo(ctx, item, model.SourceOfficial, "")
				if syncErr != nil {
					errs = append(errs, fmt.Sprintf("%s: %v", item.BVID, syncErr))
				} else if change.imported {
					res.ImportedOfficial++
				} else if change.updated {
					res.UpdatedParts++
				}
				if res.ImportedOfficial >= req.Count {
					stopPage = true
					break
				}
				if mode == "latest" && res.ScannedOfficial >= req.Count {
					stopPage = true
					break
				}
			}

			if stopPage || !hasMore {
				break
			}
		}

		s.stateMu.Lock()
		if cur > 0 && (mode == "older" || s.officialCursorOID == 0) {
			s.officialCursorOID = cur
			s.saveCursor(settingOfficialCursorOID, cur)
		}
		s.officialHasMore = hasMore
		s.stateMu.Unlock()
	}

	// 计算第三方备份必须对齐覆盖到的目标最早日期，彻底解决固定条数配比导致的官方与第三方日期脱节！
	targetBackupDate := batchOldestOfficialDate
	if mode == "older" || mode == "catchup_backup" {
		if dbOldest := s.findContiguousOldestOfficialDate(); dbOldest != "" {
			if targetBackupDate == "" || dbOldest < targetBackupDate {
				targetBackupDate = dbOldest
			}
		}
	}
	res.TargetDate = targetBackupDate

	// 2. 同步多第三方录播备份源投稿流（如 1957464 Cyan_Rose_Sea、7026006 少年Pi的奇妙录播）
	// 按源配置独立过滤、独立维护翻页游标；已停更历史归档源 (Archived=true) 在 latest 模式下自动跳过以零浪费配额。
	backupSources := s.effectiveBackupSources()
	if req.SyncBackup && len(backupSources) > 0 {
		maxPages := 5
		if mode == "older" {
			maxPages = 25
		} else if mode == "catchup_backup" {
			maxPages = 35
		}
		targetBackupCount := req.Count * 2
		stopBeforeDate := ""
		if targetBackupDate != "" {
			stopBeforeDate = dateMinusDays(targetBackupDate, 1)
		}

		anyBackupHasMore := false
		for _, src := range backupSources {
			if src.MID <= 0 {
				continue
			}
			// 已停更历史归档源在日常 latest 增量同步中直接跳过；若目标日期比停更日还新也无需空翻
			if src.Archived {
				if mode == "latest" {
					continue
				}
				if src.ArchivedUntil != "" && stopBeforeDate != "" && stopBeforeDate > src.ArchivedUntil {
					continue
				}
			}

			s.stateMu.RLock()
			srcCursor := s.backupCursors[src.MID]
			if src.MID == srcSnap.BackupUPMID && srcCursor == 0 {
				srcCursor = bakCursor
			}
			s.stateMu.RUnlock()
			if mode == "latest" {
				srcCursor = 0
			}

			cur := srcCursor
			hasMore := true
			matchedCandidates := 0
			importedForSrc := 0
			medialistFailed := false
			minDur := src.EffectiveMinDuration()

			for p := 0; p < maxPages; p++ {
				page, err := s.bili.ListMedialistResources(ctx, src.EffectiveListType(), src.EffectiveBizID(), cur, 20)
				if err != nil {
					errs = append(errs, fmt.Sprintf("备份源 %s(%d) 拉取异常: %v", src.Name, src.MID, err))
					medialistFailed = true
					break
				}
				hasMore = page.HasMore
				if len(page.Items) == 0 {
					if page.LastOID > 0 {
						cur = page.LastOID
					}
					hasMore = false
					break
				}

				stopPage := false
				pageOldestPubDate := ""
				for _, item := range page.Items {
					if item.AID > 0 {
						cur = item.AID
					}
					res.ScannedBackup++
					pubDay := time.Unix(item.PubDate, 0).Format("2006-01-02")
					if pubDay != "" && (pageOldestPubDate == "" || pubDay < pageOldestPubDate) {
						pageOldestPubDate = pubDay
					}

					if !src.MatchesTitle(item.Title) {
						continue
					}
					if item.Duration > 0 && item.Duration < minDur {
						res.SkippedShort++
						continue
					}
					matchedCandidates++
					itemDate := inferViewItemDate(item)

					change, syncErr := s.syncListedVideo(ctx, item, model.SourceThirdParty, src.VariantMode)
					if syncErr != nil {
						errs = append(errs, fmt.Sprintf("%s: %v", item.BVID, syncErr))
					} else if change.imported {
						res.ImportedBackup++
						importedForSrc++
					} else if change.updated {
						res.UpdatedParts++
					}

					// 日期已覆盖到目标最早官方直播日期之前（含 1 天缓冲），安全停止
					if stopBeforeDate != "" && itemDate != "" && itemDate < stopBeforeDate {
						if mode == "catchup_backup" || mode == "latest" || importedForSrc >= targetBackupCount || matchedCandidates >= targetBackupCount {
							stopPage = true
							break
						}
					}
					// 若无官方目标日期参考，回退到条数停止条件
					if stopBeforeDate == "" {
						if mode == "latest" && matchedCandidates >= targetBackupCount {
							stopPage = true
							break
						}
						if mode == "older" && importedForSrc >= targetBackupCount {
							stopPage = true
							break
						}
					}
				}

				// 即使该页全是其他主播录像，只要整体投稿日期已早于目标日期 3 天以上，也自动停止避免无效空翻
				if !stopPage && stopBeforeDate != "" && pageOldestPubDate != "" && pageOldestPubDate < dateMinusDays(stopBeforeDate, 2) {
					stopPage = true
				}

				if stopPage || !hasMore {
					break
				}
			}

			// 若已配置 B站登录 Cookie 且 medialist 异常，自动回退使用已认证 WBI 空间关键字检索兜底
			if medialistFailed && s.bili.HasCookie() {
				filterKw := strings.TrimSpace(src.TitleInclude)
				for pn := 1; pn <= 4; pn++ {
					vlist, wErr := s.bili.ListUPVideos(ctx, src.MID, filterKw, pn)
					if wErr != nil || len(vlist) == 0 {
						break
					}
					for _, sv := range vlist {
						if !src.MatchesTitle(sv.Title) {
							continue
						}
						var exists int64
						s.db.Model(&model.Video{}).Where("bvid = ?", sv.BVID).Count(&exists)
						if exists > 0 {
							continue
						}
						if _, uErr := s.UpsertVideoByBVID(ctx, sv.BVID, UpsertVideoOpts{
							SourceType:  model.SourceThirdParty,
							VariantMode: src.VariantMode,
						}); uErr != nil {
							errs = append(errs, fmt.Sprintf("%s: %v", sv.BVID, uErr))
						} else {
							res.ImportedBackup++
						}
					}
				}
			}

			s.stateMu.Lock()
			prevCur := s.backupCursors[src.MID]
			if cur > 0 && (mode == "older" || prevCur == 0 || cur < prevCur) {
				s.backupCursors[src.MID] = cur
				s.saveCursor(src.CursorSettingKey(), cur)
				if src.MID == srcSnap.BackupUPMID {
					s.backupCursorOID = cur
				}
			}
			s.backupHasMoreMap[src.MID] = hasMore
			if hasMore {
				anyBackupHasMore = true
			}
			s.stateMu.Unlock()
		}

		s.stateMu.Lock()
		s.backupHasMore = anyBackupHasMore
		s.stateMu.Unlock()
	}

	if err := ctx.Err(); err != nil {
		s.finishSyncTaskRun(taskRun, "failed", "同步中断", res.ImportedOfficial+res.ImportedBackup, res.UpdatedParts, res.ScannedOfficial+res.ScannedBackup, err.Error())
		return res, err
	}
	var afterSessions int64
	s.db.Model(&model.StreamSession{}).Count(&afterSessions)
	if afterSessions > beforeSessions {
		res.NewSessions = int(afterSessions - beforeSessions)
	}

	now := time.Now()
	errMsg := strings.Join(errs, "; ")
	s.stateMu.Lock()
	s.lastSyncAt = &now
	s.lastError = errMsg
	s.lastResult = res
	s.stateMu.Unlock()

	sumText := fmt.Sprintf("官方 +%d · 第三方 +%d · 新建 %d 场 · 更新分P %d 条", res.ImportedOfficial, res.ImportedBackup, res.NewSessions, res.UpdatedParts)
	totalImported := res.ImportedOfficial + res.ImportedBackup
	totalScanned := res.ScannedOfficial + res.ScannedBackup
	if len(errs) > 0 && res.ImportedOfficial == 0 && res.ImportedBackup == 0 {
		s.finishSyncTaskRun(taskRun, "failed", sumText, totalImported, res.UpdatedParts, totalScanned, errMsg)
		return res, fmt.Errorf("%s", errMsg)
	}
	s.finishSyncTaskRun(taskRun, "done", sumText, totalImported, res.UpdatedParts, totalScanned, errMsg)
	return res, nil
}

// UpsertVideoByBVID 通过单个 BV 号拉取详情并入库（供手动粘贴 BV 导入使用）
func (s *StreamSyncService) UpsertVideoByBVID(ctx context.Context, bvid string, opts UpsertVideoOpts) (*model.Video, error) {
	view, err := s.bili.GetVideoView(ctx, bvid)
	if err != nil {
		return nil, err
	}
	return s.UpsertVideoFromView(ctx, view, opts)
}

// UpsertVideoFromView 将 B站视频元数据与分P入库，并智能匹配/归并所属直播场次 (StreamSession)
func (s *StreamSyncService) UpsertVideoFromView(
	ctx context.Context,
	view *bilibili.VideoViewData,
	opts UpsertVideoOpts,
) (*model.Video, error) {
	if view == nil || view.BVID == "" {
		return nil, fmt.Errorf("empty video view data")
	}
	// 若列表接口未携带分P详情，自动回退拉取单视频详情补全 Pages
	if len(view.Pages) == 0 {
		if s.bili == nil {
			return nil, fmt.Errorf("%s 缺少分 P 详情", view.BVID)
		}
		fullView, err := s.bili.GetVideoView(ctx, view.BVID)
		if err != nil {
			return nil, err
		}
		if fullView.BVID != view.BVID {
			return nil, fmt.Errorf("分 P 详情与请求的 BV 号不一致")
		}
		view = fullView
	}

	if err := validateVideoParts(view); err != nil {
		return nil, err
	}
	if view.Duration > 0 && view.Duration < 60 {
		return nil, fmt.Errorf("跳过时长仅 %d 秒的断流无效短回放 (%s)", view.Duration, view.BVID)
	}

	sourceType := opts.SourceType
	if sourceType != model.SourceOfficial && sourceType != model.SourceThirdParty {
		targetMID := s.cfg.SnapshotRuntimeSources().TargetUPMID
		if targetMID > 0 && view.Owner.MID == targetMID {
			sourceType = model.SourceOfficial
		} else if targetMID > 0 {
			sourceType = model.SourceThirdParty
		} else {
			sourceType = model.SourceOfficial
		}
	}

	titleRules := s.cfg.TitleRulesForVideo(sourceType, view.Owner.MID)
	pubTime := time.Unix(view.PubDate, 0)
	titleDate := ""
	if d, _, ok := titleRules.ExtractDate(view.Title, pubTime); ok {
		titleDate = d
	} else {
		titleDate = InferStreamDateFromTitle(view.Title, pubTime)
	}
	baseYear := inferBaseYearForVideo(titleDate, pubTime)

	var firstPartClock time.Time
	var firstRoomTitle string
	hasPartClock := false
	if len(view.Pages) > 0 {
		if recT, rt, ok := ParseRecorderPartMetaWithBaseYear(view.Pages[0].Part, baseYear); ok {
			firstPartClock = recT
			firstRoomTitle = rt
			hasPartClock = true
		}
	}

	streamDate := strings.TrimSpace(opts.StreamDate)
	if streamDate == "" {
		if hasPartClock {
			streamDate = firstPartClock.Format("2006-01-02")
		} else {
			streamDate = titleDate
		}
		streamDate = NormalizeBroadcastDate(streamDate, view.Title, firstPartClock, hasPartClock)
	}

	variantMode := strings.TrimSpace(opts.VariantMode)
	if variantMode == "" && s.cfg != nil {
		if src := s.cfg.FindBackupSourceByMID(view.Owner.MID); src != nil {
			variantMode = src.VariantMode
		}
	}
	partTitles := make([]string, 0, len(view.Pages))
	for _, p := range view.Pages {
		partTitles = append(partTitles, p.Part)
	}
	variant := ResolveVideoVariant(sourceType, view.Title, variantMode, titleRules.ExtractVariant(view.Title), partTitles)

	// 策略读取和外部请求放在事务外，事务内只使用 tx。
	policy := s.GetPolicy()
	var video model.Video
	var oldSessionID uint
	var changed bool
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("bvid = ?", view.BVID).First(&video).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		exists := err == nil
		oldSessionID = video.SessionID
		if exists && video.SyncStatus == model.VideoSyncLocked {
			return loadVideoParts(tx, &video)
		}
		var prevPartsCount int64
		if exists {
			if err := tx.Model(&model.VideoPart{}).Where("video_id = ?", video.ID).Count(&prevPartsCount).Error; err != nil {
				return err
			}
		}

		sess, err := resolveTargetSession(tx, view, sourceType, streamDate, firstRoomTitle, video, opts)
		if err != nil {
			return err
		}
		if cleaned := titleRules.CleanTitle(view.Title); cleaned != "" && sess.Title == view.Title && !(opts.PreserveSession && oldSessionID > 0) {
			if err := tx.Model(sess).Update("title", cleaned).Error; err != nil {
				return err
			}
		}

		now := time.Now()
		var previous *model.Video
		if exists {
			previous = &video
		}
		status, partsChanged := EvaluateVideoSyncStatus(previous, int(prevPartsCount), len(view.Pages),
			view.Duration, sess.StreamDate, pubTime, now, policy)
		video.SessionID = sess.ID
		video.BVID = view.BVID
		video.AID = view.AID
		video.Title = view.Title
		video.Cover = view.Pic
		video.Duration = view.Duration
		video.PubDate = pubTime
		video.StreamDate = sess.StreamDate
		video.OwnerMID = view.Owner.MID
		video.OwnerName = view.Owner.Name
		video.SourceType = sourceType
		video.Variant = variant
		video.SyncStatus = status
		video.LastSyncedAt = &now
		if partsChanged || video.LastPartsChangedAt == nil {
			video.LastPartsChangedAt = &now
		}
		if opts.OffsetSec != 0 || !exists {
			video.OffsetSec = opts.OffsetSec
		}
		var write *gorm.DB
		if exists {
			write = tx.Select("*").Omit("Parts").Updates(&video)
		} else {
			write = tx.Create(&video)
		}
		if write.Error != nil {
			return write.Error
		}
		if write.RowsAffected != 1 {
			return errors.New("录像元数据未写入")
		}
		if err := syncVideoParts(tx, video.ID, view); err != nil {
			return err
		}
		if oldSessionID != 0 && oldSessionID != video.SessionID {
			if _, err := recomputeSessionOfficialOffsets(tx, oldSessionID); err != nil {
				return err
			}
		}
		if _, err := recomputeSessionOfficialOffsets(tx, video.SessionID); err != nil {
			return err
		}
		// 读取重算后的偏移和保留的雪碧图，确认旧 CID 已清理。
		if err := loadVideoParts(tx, &video); err != nil {
			return err
		}
		if len(video.Parts) != len(view.Pages) {
			return errors.New("写入后分 P 数量不匹配")
		}
		changed = true
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("同步 %s 失败: %w", view.BVID, err)
	}
	if changed {
		s.changes.Publish(SessionsChanged)
	}
	if changed && s.consensus != nil {
		if oldSessionID != 0 && oldSessionID != video.SessionID {
			s.consensus.InvalidateSession(oldSessionID)
		}
		s.consensus.InvalidateSession(video.SessionID)
	}
	EnrichVideoTimeline(&video)
	return &video, nil
}

func loadVideoParts(tx *gorm.DB, video *model.Video) error {
	return tx.Preload("Parts", func(q *gorm.DB) *gorm.DB {
		return q.Order("page ASC")
	}).First(video, video.ID).Error
}

// 只有完整且顺序明确的分 P 列表才能用于删除旧 CID。
func validateVideoParts(view *bilibili.VideoViewData) error {
	n := len(view.Pages)
	if n == 0 || (view.Videos > 0 && view.Videos != n) {
		return fmt.Errorf("%s 分 P 不完整，声明 %d 条，收到 %d 条", view.BVID, view.Videos, n)
	}
	seen := make(map[int64]bool, n)
	total := 0
	for i, p := range view.Pages {
		if p.Page != i+1 || p.CID <= 0 || seen[p.CID] || p.Duration <= 0 {
			return fmt.Errorf("%s 第 %d 个分 P 数据无效或重复", view.BVID, i+1)
		}
		seen[p.CID] = true
		total += p.Duration
	}
	// 列表接口的数量可能由 pages 长度推算。每 P 容许一秒取整误差。
	if total+n < view.Duration {
		return fmt.Errorf("%s 分 P 总时长 %d 秒，未覆盖视频时长 %d 秒", view.BVID, total, view.Duration)
	}
	return nil
}

func syncVideoParts(tx *gorm.DB, videoID uint, view *bilibili.VideoViewData) error {
	parts := make([]model.VideoPart, len(view.Pages))
	cids := make([]int64, len(view.Pages))
	for i, p := range view.Pages {
		parts[i] = model.VideoPart{VideoID: videoID, BVID: view.BVID, CID: p.CID, Page: p.Page, PartTitle: p.Part, Duration: p.Duration}
		cids[i] = p.CID
	}
	// 只更新上游字段，避免覆盖并发缓存的 videoshot_json 或挪用别的录像的 CID。
	res := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "cid"}},
		DoUpdates: clause.AssignmentColumns([]string{"bvid", "page", "part_title", "duration", "updated_at"}),
		Where: clause.Where{Exprs: []clause.Expression{
			clause.Eq{Column: clause.Column{Table: "video_parts", Name: "video_id"}, Value: videoID},
		}},
	}).CreateInBatches(&parts, 100)
	if res.Error != nil {
		return fmt.Errorf("写入分 P: %w", res.Error)
	}
	if res.RowsAffected != int64(len(parts)) {
		return fmt.Errorf("分 P 写入不完整，部分 CID 可能属于其他录像")
	}
	if err := tx.Where("video_id = ? AND cid NOT IN ?", videoID, cids).Delete(&model.VideoPart{}).Error; err != nil {
		return fmt.Errorf("清理旧分 P: %w", err)
	}
	return nil
}

// recomputeSessionOfficialOffsets 重算多段官方回放场次（或无官方单日多稿第三方场次）下每个视频的 offset_sec。
func recomputeSessionOfficialOffsets(tx *gorm.DB, sessionID uint) (int, error) {
	var vids []model.Video
	if err := tx.Preload("Parts", func(q *gorm.DB) *gorm.DB {
		return q.Omit("videoshot_json").Order("page ASC")
	}).Where("session_id = ?", sessionID).Find(&vids).Error; err != nil {
		return 0, err
	}
	updates := RecomputeMultiOfficialOffsets(vids)
	if len(updates) == 0 {
		updates = RecomputeMultiThirdPartyOffsets(vids)
	}
	updated := 0
	for vidID, offset := range updates {
		res := tx.Model(&model.Video{}).Where("id = ? AND sync_status <> ?", vidID, model.VideoSyncLocked).Update("offset_sec", offset)
		if res.Error != nil {
			return updated, fmt.Errorf("重算视频 %d 偏移: %w", vidID, res.Error)
		}
		updated += int(res.RowsAffected)
	}
	return updated, nil
}

// resolveTargetSession 智能匹配或创建直播场次（按「直播日」归并，支持同一场次多段官方 BV 共存）：
//  1. 凌晨 00:00~05:59 断播续播（如 12月16日01点场）已通过 NormalizeBroadcastDate 归一化到前一日直播日；
//  2. 同一直播日内的多段官方回放（网络断流几分钟重连、跨零点续播或上下午分播）与第三方全天录播自动归入同一场次，
//     并保持最长主回放的标题作为场次主标题，避免 5 分钟断流碎片抢占标题与封面。
func resolveTargetSession(
	tx *gorm.DB,
	view *bilibili.VideoViewData,
	sourceType string,
	streamDate string,
	firstRoomTitle string,
	existingVideo model.Video,
	opts UpsertVideoOpts,
) (*model.StreamSession, error) {
	if opts.PreserveSession && existingVideo.SessionID > 0 {
		opts.SessionID = existingVideo.SessionID
	}
	if opts.SessionID > 0 {
		var sess model.StreamSession
		if err := tx.First(&sess, opts.SessionID).Error; err != nil {
			return nil, fmt.Errorf("读取指定直播场次 #%d: %w", opts.SessionID, err)
		}
		return &sess, nil
	}

	if opts.ForceNewStream {
		sess := model.StreamSession{
			StreamDate: streamDate,
			Title:      buildFriendlySessionTitle(view.Title, firstRoomTitle),
		}
		if err := tx.Create(&sess).Error; err != nil {
			return nil, err
		}
		return &sess, nil
	}

	// 若该视频已在库中且未指定强制迁移场次，保持其现有场次归属
	if existingVideo.SessionID > 0 {
		var sess model.StreamSession
		if err := tx.First(&sess, existingVideo.SessionID).Error; err == nil {
			return &sess, nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	}

	var candidates []model.StreamSession
	if err := tx.Preload("Videos").Where("stream_date = ?", streamDate).Order("id ASC").Find(&candidates).Error; err != nil {
		return nil, err
	}

	var chosen *model.StreamSession
	if len(candidates) > 0 {
		bestScore := -1
		for i := range candidates {
			cand := &candidates[i]
			score := 10
			for _, v := range cand.Videos {
				if v.BVID == view.BVID {
					score = 10000
					break
				}
				if v.SourceType == model.SourceThirdParty {
					score += 50
				}
				if firstRoomTitle != "" && strings.Contains(v.Title, firstRoomTitle) {
					score += 30
				}
			}
			if score > bestScore {
				bestScore = score
				chosen = cand
			}
		}
	}

	friendlyTitle := buildFriendlySessionTitle(view.Title, firstRoomTitle)
	if chosen == nil {
		sess := model.StreamSession{
			StreamDate: streamDate,
			Title:      friendlyTitle,
		}
		if err := tx.Create(&sess).Error; err != nil {
			return nil, err
		}
		return &sess, nil
	}

	// 场次主标题升级策略：仅当新入库官方视频比场次内已有所有官方视频都长（或当前只有第三方/占位标题）时才更新主标题
	shouldUpgradeTitle := strings.HasSuffix(chosen.Title, " 直播场次")
	if sourceType == model.SourceOfficial {
		longestExistingOfficial := 0
		for _, v := range chosen.Videos {
			if v.SourceType == model.SourceOfficial && v.Duration > longestExistingOfficial {
				longestExistingOfficial = v.Duration
			}
		}
		if longestExistingOfficial == 0 || view.Duration >= longestExistingOfficial {
			shouldUpgradeTitle = true
		}
	}
	if shouldUpgradeTitle && chosen.Title != friendlyTitle {
		chosen.Title = friendlyTitle
		if err := tx.Model(chosen).Update("title", friendlyTitle).Error; err != nil {
			return nil, err
		}
	}
	return chosen, nil
}

// AutoRepairSplitSessions 扫描并幂等自动合并历史上因断播重连、跨零点断流（00~05点场）或上下午分播产生的拆分场次，
// 同时自动推算多段官方 BV 的精确 offset_sec 并保持人工切片与 AI 草稿零丢失。
func (s *StreamSyncService) AutoRepairSplitSessions() (mergedCount int, offsetUpdated int, details []string, err error) {
	var sessions []model.StreamSession
	if err = s.db.Preload("Videos.Parts").Order("stream_date DESC, id ASC").Find(&sessions).Error; err != nil {
		return 0, 0, nil, err
	}

	// 统计每场的人工切片数和已完成的 AI 作业数，用于选择主保留场次
	type cntRow struct {
		SessionID uint
		Cnt       int64
	}
	segCntMap := make(map[uint]int64)
	var segRows []cntRow
	s.db.Model(&model.Segment{}).Select("session_id, count(*) as cnt").Group("session_id").Scan(&segRows)
	for _, r := range segRows {
		segCntMap[r.SessionID] = r.Cnt
	}
	aiDoneMap := make(map[uint]int64)
	var aiRows []cntRow
	s.db.Model(&model.AIAnalysisJob{}).Select("session_id, count(*) as cnt").Where("status = ?", "done").Group("session_id").Scan(&aiRows)
	for _, r := range aiRows {
		aiDoneMap[r.SessionID] = r.Cnt
	}

	// 计算每个场次的规范「直播日」：若某场次仅包含凌晨 00~05点场 官方回放，则归入前一天直播日
	sessionBroadcastDate := func(sess *model.StreamSession) string {
		if len(sess.Videos) == 0 {
			return sess.StreamDate
		}
		allEarlyMorning := true
		targetDate := ""
		for _, v := range sess.Videos {
			var firstClock time.Time
			hasClock := false
			if len(v.Parts) > 0 {
				if recT, _, ok := ParseRecorderPartMetaWithBaseYear(v.Parts[0].PartTitle, inferBaseYearForVideo(v.StreamDate, v.PubDate)); ok {
					firstClock = recT
					hasClock = true
				}
			}
			norm := NormalizeBroadcastDate(sess.StreamDate, v.Title, firstClock, hasClock)
			if norm == sess.StreamDate {
				allEarlyMorning = false
				break
			}
			targetDate = norm
		}
		if allEarlyMorning && targetDate != "" {
			return targetDate
		}
		return sess.StreamDate
	}

	groups := make(map[string][]*model.StreamSession)
	for i := range sessions {
		sess := &sessions[i]
		if len(sess.Videos) == 0 {
			continue
		}
		bDate := sessionBroadcastDate(sess)
		groups[bDate] = append(groups[bDate], sess)
	}

	// 按日期倒序稳定处理
	dates := make([]string, 0, len(groups))
	for d := range groups {
		dates = append(dates, d)
	}
	sort.Slice(dates, func(i, j int) bool { return dates[i] > dates[j] })

	for _, bDate := range dates {
		list := groups[bDate]
		if len(list) == 0 {
			continue
		}
		// 如果只有 1 个场次，仅检查其多段官方 offset_sec 或直播日修正
		if len(list) == 1 {
			only := list[0]
			dateChanged := only.StreamDate != bDate
			if dateChanged {
				_ = s.db.Model(only).Update("stream_date", bDate).Error
				_ = s.db.Model(&model.Video{}).Where("session_id = ?", only.ID).Update("stream_date", bDate).Error
			}
			n, updateErr := recomputeSessionOfficialOffsets(s.db, only.ID)
			if n > 0 || dateChanged {
				s.changes.Publish(SessionsChanged)
			}
			offsetUpdated += n
			if updateErr != nil {
				return mergedCount, offsetUpdated, details, updateErr
			}
			continue
		}

		// 选择最优主保留场次：优先有第三方全天录播的场次 > 已有人工切片多的 > 总时长长的 > ID 小的
		sort.Slice(list, func(i, j int) bool {
			a, b := list[i], list[j]
			aTP, bTP := false, false
			aMaxDur, bMaxDur := 0, 0
			for _, v := range a.Videos {
				if v.SourceType == model.SourceThirdParty {
					aTP = true
				}
				if v.Duration > aMaxDur {
					aMaxDur = v.Duration
				}
			}
			for _, v := range b.Videos {
				if v.SourceType == model.SourceThirdParty {
					bTP = true
				}
				if v.Duration > bMaxDur {
					bMaxDur = v.Duration
				}
			}
			if aTP != bTP {
				return aTP
			}
			if segCntMap[a.ID] != segCntMap[b.ID] {
				return segCntMap[a.ID] > segCntMap[b.ID]
			}
			if aMaxDur != bMaxDur {
				return aMaxDur > bMaxDur
			}
			return a.ID < b.ID
		})

		dst := list[0]
		mergedIDs := make([]uint, 0, len(list)-1)
		allVideos := append([]model.Video(nil), dst.Videos...)
		groupIDs := []uint{dst.ID}
		for _, src := range list[1:] {
			groupIDs = append(groupIDs, src.ID)
			allVideos = append(allVideos, src.Videos...)
		}
		// 预先算好合并后每个官方视频的 offset_sec，方便如果 src 上有人工切片时做时间平移
		plannedOffsets := RecomputeMultiOfficialOffsets(allVideos)

		txErr := s.db.Transaction(func(tx *gorm.DB) error {
			if err := RequireIdleAISessions(tx, groupIDs...); err != nil {
				return err
			}
			for _, src := range list[1:] {
				// 计算 src 相对 dst 的时间偏移（如果 src 本身只包含后半段官方视频，且其上有人工切片，平移切片时间）
				shiftSec := 0.0
				if len(src.Videos) > 0 {
					// 取 src 中主视频的新 offset 作为平移量
					primary := src.Videos[0]
					for _, v := range src.Videos[1:] {
						if v.Duration > primary.Duration {
							primary = v
						}
					}
					if newOff, ok := plannedOffsets[primary.ID]; ok && newOff > 0 {
						shiftSec = newOff - primary.OffsetSec
					}
				}

				if err := tx.Model(&model.Video{}).Where("session_id = ?", src.ID).Updates(map[string]any{
					"session_id":  dst.ID,
					"stream_date": bDate,
				}).Error; err != nil {
					return err
				}

				if segCntMap[src.ID] > 0 {
					if math.Abs(shiftSec) > 1 {
						var srcSegs []model.Segment
						if err := tx.Where("session_id = ?", src.ID).Find(&srcSegs).Error; err != nil {
							return err
						}
						for _, seg := range srcSegs {
							if err := tx.Model(&model.Segment{}).Where("uuid = ?", seg.UUID).Updates(map[string]any{
								"session_id": dst.ID,
								"start_time": seg.StartTime + shiftSec,
								"end_time":   seg.EndTime + shiftSec,
							}).Error; err != nil {
								return err
							}
						}
					} else {
						if err := tx.Model(&model.Segment{}).Where("session_id = ?", src.ID).Update("session_id", dst.ID).Error; err != nil {
							return err
						}
					}
					segCntMap[dst.ID] += segCntMap[src.ID]
				}

				// 若目标场次已有完整的 done AI 分析作业，则清理碎片场次的冗余 AI 作业，避免新作业覆盖完整场次
				if aiDoneMap[dst.ID] > 0 {
					if err := tx.Where("session_id = ?", src.ID).Delete(&model.AIAnalysisJob{}).Error; err != nil {
						return err
					}
				} else {
					if err := tx.Model(&model.AIAnalysisJob{}).Where("session_id = ?", src.ID).Update("session_id", dst.ID).Error; err != nil {
						return err
					}
					aiDoneMap[dst.ID] += aiDoneMap[src.ID]
				}

				if err := tx.Delete(&model.StreamSession{}, src.ID).Error; err != nil {
					return err
				}
				mergedIDs = append(mergedIDs, src.ID)
			}

			// 将主保留场次的标题更新为最长官方视频标题，并修正直播日
			bestTitle := dst.Title
			longestOfficial := 0
			for _, v := range allVideos {
				if v.SourceType == model.SourceOfficial && v.Duration > longestOfficial {
					longestOfficial = v.Duration
					bestTitle = v.Title
				}
			}
			if err := tx.Model(&model.StreamSession{}).Where("id = ?", dst.ID).Updates(map[string]any{
				"stream_date": bDate,
				"title":       bestTitle,
			}).Error; err != nil {
				return err
			}
			for vidID, newOff := range plannedOffsets {
				if err := tx.Model(&model.Video{}).Where("id = ?", vidID).Update("offset_sec", newOff).Error; err != nil {
					return err
				}
				offsetUpdated++
			}
			return nil
		})
		if errors.Is(txErr, ErrAISessionBusy) {
			details = append(details, fmt.Sprintf("%s: 场次 %v 存在活跃 AI 任务，跳过合并", bDate, groupIDs))
			continue
		}
		if txErr != nil {
			return mergedCount, offsetUpdated, details, txErr
		}

		s.changes.Publish(SessionsChanged)
		mergedCount += len(mergedIDs)
		if s.consensus != nil {
			s.consensus.InvalidateSession(dst.ID)
			for _, sid := range mergedIDs {
				s.consensus.InvalidateSession(sid)
			}
		}
		details = append(details, fmt.Sprintf("%s: 合并场次 %v -> #%d (%d段视频)", bDate, mergedIDs, dst.ID, len(allVideos)))
	}

	return mergedCount, offsetUpdated, details, nil
}

func buildFriendlySessionTitle(videoTitle, firstRoomTitle string) string {
	t := strings.TrimSpace(videoTitle)
	if firstRoomTitle != "" && !strings.Contains(t, firstRoomTitle) {
		return fmt.Sprintf("%s · %s", t, firstRoomTitle)
	}
	return t
}
