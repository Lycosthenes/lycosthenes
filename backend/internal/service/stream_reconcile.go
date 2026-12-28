package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/bilibili"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ReconcileOpts 控制 L2（近 N 天中窗口对账）与 L3（全量列表与分P对账）行为
type ReconcileOpts struct {
	Scope           string // "recent" | "full"
	Days            int    // Scope="recent" 时生效，默认使用 SyncPolicy.RecentReconcileDays（30天）
	IncludeArchived bool   // 是否顺带扫描已停更历史归档备份源（默认 false 以节省请求配额）
	FixAnomalies    bool   // 扫描结束后是否自动复查近期「同场多源时长差超阈值」的可疑视频
	MaxAnomalyFixes int    // 单轮异常自愈上限（默认 20）
	PageDelay       time.Duration
	Trigger         string // "daily_launchd" | "periodic_weekly" | "admin_manual"
}

// ReconcileResult 记录一次列表与分P对账的完整审计摘要
type ReconcileResult struct {
	Scope          string   `json:"scope"`
	Trigger        string   `json:"trigger"`
	Days           int      `json:"days,omitempty"`
	PagesFetched   int      `json:"pages_fetched"`
	ScannedItems   int      `json:"scanned_items"`
	ImportedVideos int      `json:"imported_videos"`
	UpdatedParts   int      `json:"updated_parts"`
	SkippedLocked  int      `json:"skipped_locked"`
	AnomalyChecked int      `json:"anomaly_checked"`
	AnomalyFixed   int      `json:"anomaly_fixed"`
	AbortedByRisk  bool     `json:"aborted_by_risk,omitempty"`
	DurationSec    int      `json:"duration_sec"`
	Errors         []string `json:"errors,omitempty"`
	Details        []string `json:"details,omitempty"`
}

func isBiliRiskControlErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "-352") ||
		strings.Contains(msg, "412") ||
		strings.Contains(msg, "risk") ||
		strings.Contains(msg, "风控") ||
		strings.Contains(msg, "too many requests")
}

// videoNeedsSyncFromItem 判断 medialist 返回的单条视频元数据与数据库当前记录是否存在分P/CID/时长/标题差异
func videoNeedsSyncFromItem(existing *model.Video, existingParts []model.VideoPart, item *bilibili.VideoViewData) (need bool, reason string) {
	if len(item.Pages) > 0 {
		if len(item.Pages) != len(existingParts) {
			return true, fmt.Sprintf("分P数 %d→%d", len(existingParts), len(item.Pages))
		}
		for i, p := range item.Pages {
			ep := existingParts[i]
			if p.CID > 0 && ep.CID != p.CID {
				return true, fmt.Sprintf("P%d CID变化", p.Page)
			}
			if ep.Page != p.Page {
				return true, fmt.Sprintf("分P序号变化")
			}
			diffDur := p.Duration - ep.Duration
			if diffDur < 0 {
				diffDur = -diffDur
			}
			if p.Duration > 0 && diffDur > 5 {
				return true, fmt.Sprintf("P%d 时长 %ds→%ds", p.Page, ep.Duration, p.Duration)
			}
			if strings.TrimSpace(p.Part) != "" && strings.TrimSpace(p.Part) != strings.TrimSpace(ep.PartTitle) {
				return true, fmt.Sprintf("P%d 标题更新", p.Page)
			}
		}
	}

	if item.Duration > 0 {
		diff := item.Duration - existing.Duration
		if diff < 0 {
			diff = -diff
		}
		if diff > 5 {
			return true, fmt.Sprintf("总时长 %ds→%ds", existing.Duration, item.Duration)
		}
	}

	if strings.TrimSpace(item.Title) != "" && strings.TrimSpace(item.Title) != strings.TrimSpace(existing.Title) {
		return true, "标题更新"
	}

	// 连载中视频借列表扫描顺带推进静默封口判定（零额外 HTTP 请求）
	if existing.SyncStatus == model.VideoSyncUpdating {
		return true, "连载状态巡检"
	}

	return false, ""
}

type listSyncResult struct {
	imported, updated, locked bool
	reason                    string
}

// syncListedVideo 供增量巡检和全量对账共用。区分无变化和同步失败，避免失败被记为成功。
func (s *StreamSyncService) syncListedVideo(ctx context.Context, item *bilibili.VideoViewData, sourceType, variantMode string) (listSyncResult, error) {
	var existing model.Video
	opts := UpsertVideoOpts{SourceType: sourceType, VariantMode: variantMode}
	db := s.db.WithContext(ctx)
	err := db.Where("bvid = ?", item.BVID).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		_, err = s.UpsertVideoFromView(ctx, item, opts)
		return listSyncResult{imported: err == nil}, err
	}
	if err != nil {
		return listSyncResult{}, err
	}
	if existing.SyncStatus == model.VideoSyncLocked {
		return listSyncResult{locked: true}, nil
	}

	var parts []model.VideoPart
	if err := db.Select("cid", "page", "duration", "part_title").Where("video_id = ?", existing.ID).
		Order("page ASC").Find(&parts).Error; err != nil {
		return listSyncResult{}, err
	}
	need, why := videoNeedsSyncFromItem(&existing, parts, item)
	if !need {
		return listSyncResult{}, nil
	}

	opts.SessionID = existing.SessionID
	opts.PreserveSession = true
	up, err := s.UpsertVideoFromView(ctx, item, opts)
	if err != nil {
		return listSyncResult{}, err
	}
	// 仅推进连载封口状态时，不计入分 P 变动数。
	if why == "连载状态巡检" && len(up.Parts) == len(parts) && up.Duration == existing.Duration {
		return listSyncResult{}, nil
	}
	return listSyncResult{updated: true, reason: why}, nil
}

// ReconcileStreams 执行 L2（近 N 天中窗口）或 L3（全量）视频列表与分P低风控 Diff 对账。
// 通过 medialist 20条/页（自带全量 pages[]）实现：全库 ~5,400 视频仅需 ~275 次请求，99.5% 无变化老视频零写库。
func (s *StreamSyncService) ReconcileStreams(ctx context.Context, opts ReconcileOpts) (*ReconcileResult, error) {
	s.runMu.Lock()
	defer s.runMu.Unlock()

	startedAt := time.Now()
	policy := s.GetPolicy()

	scope := strings.ToLower(strings.TrimSpace(opts.Scope))
	if scope != "full" {
		scope = "recent"
	}
	days := opts.Days
	if scope == "recent" && days <= 0 {
		days = policy.RecentReconcileDays
		if days <= 0 {
			days = 30
		}
	}
	pageDelay := opts.PageDelay
	if pageDelay <= 0 {
		pageDelay = 320 * time.Millisecond
	}
	maxAnom := opts.MaxAnomalyFixes
	if maxAnom <= 0 {
		maxAnom = 20
	}
	trigger := strings.TrimSpace(opts.Trigger)
	if trigger == "" {
		trigger = "manual"
	}

	runKind := "reconcile_recent"
	if scope == "full" {
		runKind = "reconcile_full"
	}
	taskRun, err := s.startSyncTaskRun(ctx, runKind, trigger)
	if err != nil {
		return nil, err
	}
	ctx, stopHeartbeat := withTaskHeartbeat(ctx, s.db, &model.SyncTaskRun{}, taskRun.ID, s.workerID)
	defer stopHeartbeat()
	s.stateMu.Lock()
	s.lastError = ""
	s.stateMu.Unlock()

	res := &ReconcileResult{
		Scope:   scope,
		Trigger: trigger,
		Days:    days,
	}

	cutoffDate := ""
	if scope == "recent" {
		cutoffDate = time.Now().In(cstLocation).AddDate(0, 0, -days).Format("2006-01-02")
	}

	appendDetail := func(msg string) {
		if len(res.Details) < 80 {
			res.Details = append(res.Details, msg)
		}
	}

	sleepDelay := func() bool {
		if pageDelay <= 0 {
			return true
		}
		t := time.NewTimer(pageDelay)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
			return true
		}
	}

	// 公共分页扫描函数（官方系列与备份号复用）
	scanSource := func(
		label string,
		listType int,
		bizID int64,
		sourceType string,
		variantMode string,
		minDuration int,
		titleMatcher func(string) bool,
	) {
		if res.AbortedByRisk || ctx.Err() != nil {
			return
		}
		cur := int64(0)
		maxPages := 400
		if scope == "recent" {
			maxPages = 60
		}
		for p := 0; p < maxPages; p++ {
			if ctx.Err() != nil {
				break
			}
			if p > 0 && !sleepDelay() {
				break
			}
			page, err := s.bili.ListMedialistResources(ctx, listType, bizID, cur, 20)
			res.PagesFetched++
			if err != nil {
				errMsg := fmt.Sprintf("%s 第%d页拉取失败: %v", label, p+1, err)
				res.Errors = append(res.Errors, errMsg)
				if isBiliRiskControlErr(err) {
					res.AbortedByRisk = true
					log.Printf("🛑 [Reconcile] 触发 B站风控信号，立即中止对账保护账号: %v", err)
				}
				break
			}
			if len(page.Items) == 0 {
				break
			}

			pageOldestDate := ""
			for _, item := range page.Items {
				if item.AID > 0 {
					cur = item.AID
				}
				res.ScannedItems++

				itemDate := inferViewItemDate(item)
				pubDate := ""
				if item.PubDate > 0 {
					pubDate = time.Unix(item.PubDate, 0).In(cstLocation).Format("2006-01-02")
				}
				refDate := itemDate
				if refDate == "" {
					refDate = pubDate
				}
				if refDate != "" && (pageOldestDate == "" || refDate < pageOldestDate) {
					pageOldestDate = refDate
				}

				if titleMatcher != nil && !titleMatcher(item.Title) {
					continue
				}
				if item.Duration > 0 && item.Duration < minDuration {
					continue
				}

				change, syncErr := s.syncListedVideo(ctx, item, sourceType, variantMode)
				switch {
				case syncErr != nil:
					res.Errors = append(res.Errors, fmt.Sprintf("%s %s: %v", label, item.BVID, syncErr))
				case change.imported:
					res.ImportedVideos++
					appendDetail(fmt.Sprintf("+新增 %s (%s, %dP, %s)", item.BVID, label, len(item.Pages), refDate))
				case change.locked:
					res.SkippedLocked++
				case change.updated:
					res.UpdatedParts++
					appendDetail(fmt.Sprintf("↻补全 %s (%s: %s)", item.BVID, label, change.reason))
				}
			}

			if !page.HasMore {
				break
			}
			if cutoffDate != "" && pageOldestDate != "" && pageOldestDate < dateMinusDays(cutoffDate, 2) {
				break
			}
		}
	}

	// 1. 扫描官方回放系列
	srcSnap := s.cfg.SnapshotRuntimeSources()
	if srcSnap.TargetUPMID > 0 && srcSnap.OfficialSeriesID > 0 {
		scanSource(
			"官方回放",
			bilibili.MedialistTypeSeries,
			srcSnap.OfficialSeriesID,
			model.SourceOfficial,
			"",
			60,
			srcSnap.MatchesOfficialTitle,
		)
	}

	// 2. 扫描第三方备份源
	for _, src := range s.effectiveBackupSources() {
		if src.MID <= 0 {
			continue
		}
		if src.Archived && !opts.IncludeArchived {
			continue
		}
		srcCopy := src
		scanSource(
			src.Name,
			src.EffectiveListType(),
			src.EffectiveBizID(),
			model.SourceThirdParty,
			src.VariantMode,
			src.EffectiveMinDuration(),
			srcCopy.MatchesTitle,
		)
	}

	// 3. 异常时长自愈：定位同场官方与第三方总时长差超过阈值的近期未锁定最短源，定向调 view 接口核对补齐
	if opts.FixAnomalies && !res.AbortedByRisk && ctx.Err() == nil {
		lookbackDays := 60
		if scope == "full" {
			lookbackDays = 180
		}
		s.fixDurationMismatchAnomalies(ctx, lookbackDays, policy.DurationMismatchMinutes, maxAnom, pageDelay, res, appendDetail)
	}

	if err := ctx.Err(); err != nil {
		s.finishSyncTaskRun(taskRun, "failed", "对账中断", res.ImportedVideos, res.UpdatedParts+res.AnomalyFixed, res.ScannedItems, err.Error())
		return res, err
	}
	res.DurationSec = int(time.Since(startedAt).Seconds())
	now := time.Now()

	s.stateMu.Lock()
	s.lastReconcileResult = res
	if scope == "full" && !res.AbortedByRisk && len(res.Errors) == 0 {
		s.lastFullReconcileAt = &now
	}
	if len(res.Errors) > 0 {
		s.lastError = strings.Join(res.Errors, "; ")
	}
	s.stateMu.Unlock()

	recSummary := fmt.Sprintf("扫描 %d 页/%d 条 · 新收录 +%d · 补分P %d · 异常自愈 %d",
		res.PagesFetched, res.ScannedItems, res.ImportedVideos, res.UpdatedParts, res.AnomalyFixed)
	recStatus := "done"
	recErr := strings.Join(res.Errors, "; ")
	if res.AbortedByRisk || len(res.Errors) > 0 {
		recStatus = "failed"
		if recErr == "" {
			recErr = "触发 B站风控提前退避 (-352/412)"
		}
	}
	s.finishSyncTaskRun(taskRun, recStatus, recSummary, res.ImportedVideos, res.UpdatedParts+res.AnomalyFixed, res.ScannedItems, recErr)

	if scope == "full" && !res.AbortedByRisk && len(res.Errors) == 0 {
		_ = s.db.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "key"}},
			DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"}),
		}).Create(&model.AppSetting{
			Key:   settingLastFullReconcileAt,
			Value: now.UTC().Format(time.RFC3339),
		}).Error
	}

	if res.AbortedByRisk && s.alerts != nil {
		s.alerts.EmitAlert(context.Background(), AlertInput{
			DedupKey: "bili_risk:" + now.In(cstLocation).Format("2006-01-02"),
			Cooldown: 6 * time.Hour,
			Category: AlertCatBiliRisk,
			Severity: AlertSevWarning,
			Title:    "B 站同步对账触发风控退避 (-352/412)",
			Message:  fmt.Sprintf("范围 %s 对账已扫描 %d 条后提前中止，建议在管理后台检查或刷新 B 站登录 Cookie。", scope, res.ScannedItems),
		})
	}

	return res, nil
}

// fixDurationMismatchAnomalies 定向自愈同场官方与第三方时长差超阈值的可疑未锁定视频（如历史直播中途截断快照）
func (s *StreamSyncService) fixDurationMismatchAnomalies(
	ctx context.Context,
	lookbackDays int,
	mismatchMinutes int,
	maxFixes int,
	delay time.Duration,
	res *ReconcileResult,
	appendDetail func(string),
) {
	if mismatchMinutes <= 0 {
		mismatchMinutes = 25
	}
	cutoff := time.Now().In(cstLocation).AddDate(0, 0, -lookbackDays).Format("2006-01-02")
	var sessions []model.StreamSession
	if err := s.db.Preload("Videos").
		Where("stream_date >= ?", cutoff).
		Order("stream_date DESC, id DESC").
		Find(&sessions).Error; err != nil {
		return
	}

	mismatchSec := mismatchMinutes * 60
	var candidates []model.Video
	for _, sess := range sessions {
		if len(sess.Videos) < 2 {
			continue
		}
		maxDur := 0
		for _, v := range sess.Videos {
			if v.Duration > maxDur {
				maxDur = v.Duration
			}
		}
		if maxDur < mismatchSec {
			continue
		}
		for _, v := range sess.Videos {
			if v.SyncStatus == model.VideoSyncLocked {
				continue
			}
			// 仅对明显短于同场最长源的单个视频触发定向复查
			if maxDur-v.Duration >= mismatchSec {
				candidates = append(candidates, v)
				if len(candidates) >= maxFixes {
					break
				}
			}
		}
		if len(candidates) >= maxFixes {
			break
		}
	}

	for i, v := range candidates {
		if ctx.Err() != nil || res.AbortedByRisk {
			break
		}
		if i > 0 && delay > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
		}
		res.AnomalyChecked++
		var prevParts int64
		s.db.Model(&model.VideoPart{}).Where("video_id = ?", v.ID).Count(&prevParts)
		prevDur := v.Duration

		up, err := s.UpsertVideoByBVID(ctx, v.BVID, UpsertVideoOpts{
			SourceType:      v.SourceType,
			SessionID:       v.SessionID,
			PreserveSession: true,
		})
		if err != nil {
			if isBiliRiskControlErr(err) {
				res.AbortedByRisk = true
				res.Errors = append(res.Errors, fmt.Sprintf("异常自愈触发风控中止 (%s): %v", v.BVID, err))
				break
			}
			continue
		}
		if len(up.Parts) > int(prevParts) || up.Duration > prevDur+30 {
			res.AnomalyFixed++
			appendDetail(fmt.Sprintf("🩺自愈 %s (s%d): %dP→%dP, %ds→%ds", v.BVID, v.SessionID, prevParts, len(up.Parts), prevDur, up.Duration))
		}
	}
}
