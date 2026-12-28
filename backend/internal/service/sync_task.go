package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	settingOfficialCursorOID   = "sync_official_cursor_oid"
	settingBackupCursorOID     = "sync_backup_cursor_oid"
	settingLastFullReconcileAt = "sync_last_full_reconcile_at"
)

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

func (s *StreamSyncService) finishSyncTaskRun(run *model.SyncTaskRun, status, summary string, imported, updated, scanned int, errMsg string) error {
	now := time.Now()
	if run == nil || run.ID == 0 {
		return fmt.Errorf("同步任务记录不存在")
	}
	writeResult := func(tx *gorm.DB) error {
		result := ownedTask(tx, &model.SyncTaskRun{}, run.ID, s.workerID).Updates(map[string]any{
			"status": status, "summary": summary, "imported": imported, "updated": updated, "scanned": scanned,
			"error_msg": errMsg, "finished_at": &now, "duration_ms": now.Sub(run.StartedAt).Milliseconds(),
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return fmt.Errorf("同步任务 #%d 已结束或执行者已变更", run.ID)
		}
		return nil
	}
	var err error
	full := run.Kind == "reconcile_full" && status == "done"
	if full {
		// 任务结果与下次调度依据必须一起提交，丢失租约的执行者不能推迟下一轮对账。
		err = s.db.Transaction(func(tx *gorm.DB) error {
			if err := writeResult(tx); err != nil {
				return err
			}
			return saveSyncSetting(tx, settingLastFullReconcileAt, now.UTC().Format(time.RFC3339))
		})
	} else {
		err = writeResult(s.db)
	}
	if err != nil && status == "done" {
		status = "failed"
		errMsg = err.Error()
		err = errors.Join(err, writeResult(s.db))
	}
	s.stateMu.Lock()
	s.running = false
	s.currentTaskKind = ""
	s.currentTaskTrigger = ""
	if full && err == nil {
		s.lastFullReconcileAt = &now
	}
	s.stateMu.Unlock()
	if err != nil {
		log.Printf("[Sync] 更新任务 #%d 失败: %v", run.ID, err)
		return fmt.Errorf("更新同步任务 #%d: %w", run.ID, err)
	}
	return nil
}

// ListSyncTaskRuns 返回最近的同步与对账任务执行历史
func (s *StreamSyncService) ListSyncTaskRuns(limit int) ([]model.SyncTaskRun, error) {
	if limit <= 0 || limit > 100 {
		limit = 40
	}
	var runs []model.SyncTaskRun
	err := s.db.Order("id DESC").Limit(limit).Find(&runs).Error
	return runs, err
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
	if err := s.db.Where("key IN ?", keys).Find(&rows).Error; err != nil {
		log.Printf("[Sync] 加载同步游标失败: %v", err)
		return
	}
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

func saveSyncSetting(tx *gorm.DB, key, value string) error {
	write := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "key"}},
		DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"}),
	}).Create(&model.AppSetting{Key: key, Value: value})
	if write.Error != nil {
		return fmt.Errorf("写入同步设置 %s: %w", key, write.Error)
	}
	if write.RowsAffected != 1 {
		return fmt.Errorf("同步设置 %s 未写入", key)
	}
	return nil
}

func (s *StreamSyncService) saveCursor(key string, oid int64) error {
	if oid <= 0 {
		return nil
	}
	return saveSyncSetting(s.db, key, strconv.FormatInt(oid, 10))
}

// 游标仅由持有 runMu 的同步任务推进。数据库写入期间仍允许读状态。
func (s *StreamSyncService) advanceOfficialCursor(mode string, oid int64, hasMore bool) error {
	advance := oid > 0 && (mode == "older" || s.officialCursorOID == 0)
	if advance {
		if err := s.saveCursor(settingOfficialCursorOID, oid); err != nil {
			return err
		}
	}
	s.stateMu.Lock()
	if advance {
		s.officialCursorOID = oid
	}
	s.officialHasMore = hasMore
	s.stateMu.Unlock()
	return nil
}

func (s *StreamSyncService) advanceBackupCursor(mode string, src config.BackupSourceConfig, primaryMID, oid int64, hasMore bool) error {
	prev := s.backupCursors[src.MID]
	advance := oid > 0 && (mode == "older" || prev == 0 || oid < prev)
	if advance {
		if err := s.saveCursor(src.CursorSettingKey(), oid); err != nil {
			return err
		}
	}
	s.stateMu.Lock()
	if advance {
		s.backupCursors[src.MID] = oid
		if src.MID == primaryMID {
			s.backupCursorOID = oid
		}
	}
	s.backupHasMoreMap[src.MID] = hasMore
	s.stateMu.Unlock()
	return nil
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

	// 在同一条查询中计算各计数，避免把全库场次 ID 和日期加载到内存再拼接 IN 列表。
	tagged := s.db.Model(&model.Segment{}).Select("session_id").
		Where("session_id > 0 AND score > ? AND shadow_hidden = ?", HideScoreThreshold, false)
	backedUp := s.db.Model(&model.Video{}).Select("stream_date").
		Where("session_id > 0 AND source_type = ? AND stream_date != ''", model.SourceThirdParty)
	var counts struct {
		TotalVideos, UpdatingVideos, TotalSessions, TaggedSessions, MissingBackupSessions int64
	}
	err := s.db.Model(&model.Video{}).Select(`COUNT(*) AS total_videos,
		COUNT(CASE WHEN sync_status = ? THEN 1 END) AS updating_videos,
		COUNT(DISTINCT CASE WHEN session_id > 0 THEN session_id END) AS total_sessions,
		COUNT(DISTINCT CASE WHEN session_id IN (?) THEN session_id END) AS tagged_sessions,
		COUNT(DISTINCT CASE WHEN session_id > 0 AND source_type = ? AND stream_date != ''
			AND stream_date NOT IN (?) THEN stream_date END) AS missing_backup_sessions`,
		model.VideoSyncUpdating, tagged, model.SourceOfficial, backedUp).Scan(&counts).Error
	if err != nil {
		log.Printf("[Sync] 查询同步统计失败: %v", err)
		if st.LastError == "" {
			st.LastError = "查询同步统计失败"
		}
		return st
	}
	st.TotalVideos = counts.TotalVideos
	st.UpdatingVideos = counts.UpdatingVideos
	st.TotalSessions = counts.TotalSessions
	st.TaggedSessions = counts.TaggedSessions
	st.UntaggedSessions = counts.TotalSessions - counts.TaggedSessions
	st.MissingBackupSessions = counts.MissingBackupSessions
	return st
}
