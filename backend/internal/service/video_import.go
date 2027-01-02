package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/bilibili"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type UpsertVideoOpts struct {
	SourceType      string
	StreamDate      string
	SessionID       uint
	ForceNewStream  bool
	PreserveSession bool // 已存在视频在对账/补分P时保留原有 SessionID 与 OffsetSec，不重新归并场次
	OffsetSec       float64
	VariantMode     string
}

type RefreshResult struct {
	Checked int      `json:"checked"`
	Updated int      `json:"updated"`
	Settled int      `json:"settled"`
	Failed  int      `json:"failed"`
	Details []string `json:"details,omitempty"`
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

func (s *StreamSyncService) refreshExistingVideo(ctx context.Context, v model.Video) (*model.Video, int, error) {
	var count int64
	if err := s.db.WithContext(ctx).Model(&model.VideoPart{}).Where("video_id = ?", v.ID).Count(&count).Error; err != nil {
		return nil, 0, fmt.Errorf("查询原分 P 数量: %w", err)
	}
	updated, err := s.UpsertVideoByBVID(ctx, v.BVID, UpsertVideoOpts{
		SourceType: v.SourceType, SessionID: v.SessionID, PreserveSession: true,
	})
	return updated, int(count), err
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
	if err := s.db.WithContext(ctx).Where("(sync_status = ? OR (sync_status != ? AND stream_date >= ?))",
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
		updatedVideo, prevParts, err := s.refreshExistingVideo(ctx, v)
		if err != nil {
			res.Failed++
			detail := fmt.Sprintf("%s 失败: %v", v.BVID, err)
			failures = append(failures, detail)
			res.Details = append(res.Details, detail)
			continue
		}
		newParts := len(updatedVideo.Parts)
		if newParts > prevParts || updatedVideo.Duration > v.Duration+30 {
			res.Updated++
			res.Details = append(res.Details, fmt.Sprintf("%s 分P %d→%d / 时长 %ds→%ds", v.BVID, prevParts, newParts, v.Duration, updatedVideo.Duration))
		} else if v.SyncStatus == model.VideoSyncUpdating && updatedVideo.SyncStatus == model.VideoSyncSettled {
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
	return res, s.finishSyncTaskRun(taskRun, st, sumText, 0, res.Updated, res.Checked, errStr)
}

// RefreshVideoByBVID 强制复查单个 BV 的最新分P与时长（不预热雪碧图，由打开工作台按需懒缓存）
func (s *StreamSyncService) RefreshVideoByBVID(ctx context.Context, bvid string) (*model.Video, int, int, error) {
	s.runMu.Lock()
	defer s.runMu.Unlock()

	var existing model.Video
	if err := s.db.WithContext(ctx).Where("bvid = ?", bvid).First(&existing).Error; err != nil {
		return nil, 0, 0, err
	}
	updated, prevParts, err := s.refreshExistingVideo(ctx, existing)
	if err != nil {
		return nil, prevParts, 0, err
	}
	return updated, prevParts, len(updated.Parts), nil
}

// RefreshSessionVideos 刷新指定场次下的全部未锁定视频分P与时长
func (s *StreamSyncService) RefreshSessionVideos(ctx context.Context, sessionID uint) (*RefreshResult, error) {
	s.runMu.Lock()
	defer s.runMu.Unlock()

	var vids []model.Video
	if err := s.db.WithContext(ctx).Where("session_id = ?", sessionID).Order("id ASC").Find(&vids).Error; err != nil {
		return nil, err
	}
	res := &RefreshResult{}
	for _, v := range vids {
		if ctx.Err() != nil {
			break
		}
		res.Checked++
		updated, prevParts, err := s.refreshExistingVideo(ctx, v)
		if err != nil {
			res.Failed++
			res.Details = append(res.Details, fmt.Sprintf("%s 失败: %v", v.BVID, err))
			continue
		}
		if len(updated.Parts) != prevParts || updated.Duration != v.Duration {
			res.Updated++
			res.Details = append(res.Details, fmt.Sprintf("%s 分P %d→%d / 时长 %ds→%ds", v.BVID, prevParts, len(updated.Parts), v.Duration, updated.Duration))
		}
	}
	return res, ctx.Err()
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
		if recT, rt, ok := firstRecordingClock(view.Pages[0].Part, baseYear); ok {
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
		incoming := model.Video{Title: view.Title, PubDate: pubTime, OffsetSec: opts.OffsetSec}
		if hasPartClock {
			incoming.RecordingStart = &firstPartClock
		}
		status, partsChanged := EvaluateVideoSyncStatus(previous, int(prevPartsCount), len(view.Pages),
			view.Duration, sess.StreamDate, pubTime, now, policy, incoming)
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
		if !exists || partsChanged {
			if err := tx.Model(&model.StreamSession{}).Where("id = ?", video.SessionID).
				UpdateColumn("last_recording_growth_at", now.UTC()).Error; err != nil {
				return err
			}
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
