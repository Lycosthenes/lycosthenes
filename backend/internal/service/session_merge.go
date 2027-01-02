package service

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/bilibili"

	"gorm.io/gorm"
)

// SessionOffsetChanges 同步、合并和手动重算共用同一套偏移与锁定规则。
func SessionOffsetChanges(vids []model.Video) map[uint]float64 {
	updates := RecomputeMultiOfficialOffsets(vids)
	if updates == nil {
		updates = make(map[uint]float64)
	}
	for id, offset := range RecomputeMultiThirdPartyOffsets(vids) {
		updates[id] = offset
	}
	for _, v := range vids {
		if v.SyncStatus == model.VideoSyncLocked {
			delete(updates, v.ID)
		}
	}
	return updates
}

// recomputeSessionOfficialOffsets 重算多段官方回放场次（或无官方单日多稿第三方场次）下每个视频的 offset_sec。
func recomputeSessionOfficialOffsets(tx *gorm.DB, sessionID uint) (int, error) {
	var vids []model.Video
	if err := tx.Preload("Parts", timelineParts).Where("session_id = ?", sessionID).Find(&vids).Error; err != nil {
		return 0, err
	}
	updates := SessionOffsetChanges(vids)
	for vidID, offset := range updates {
		res := tx.Model(&model.Video{}).Where("id = ? AND session_id = ? AND (sync_status IS NULL OR sync_status <> ?)", vidID, sessionID, model.VideoSyncLocked).Update("offset_sec", offset)
		if res.Error != nil {
			return 0, fmt.Errorf("重算视频 %d 偏移: %w", vidID, res.Error)
		}
		if res.RowsAffected != 1 {
			return 0, fmt.Errorf("视频 #%d 偏移未写入", vidID)
		}
	}
	return len(updates), nil
}

func timelineParts(q *gorm.DB) *gorm.DB {
	return q.Omit("videoshot_json").Order("page ASC")
}

// 日期和偏移必须一起提交。日期变更时同步修正主场次下保留的视频，避免跨日合并后日期不一致。
func updateSessionDate(tx *gorm.DB, sess *model.StreamSession, date string) error {
	if sess.StreamDate == date {
		return nil
	}
	result := tx.Model(&model.StreamSession{}).Where("id = ? AND stream_date = ?", sess.ID, sess.StreamDate).Update("stream_date", date)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("场次 #%d 直播日更新失败", sess.ID)
	}
	result = tx.Model(&model.Video{}).Where("session_id = ? AND (sync_status IS NULL OR sync_status <> ?)", sess.ID, model.VideoSyncLocked).Update("stream_date", date)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != int64(len(sess.Videos)) {
		return fmt.Errorf("场次 #%d 视频直播日更新不完整", sess.ID)
	}
	return nil
}

func (s *StreamSyncService) repairSessionTimeline(sess *model.StreamSession, date string) (int, error) {
	// 全库扫描已预载分 P，排除无需修复的场次，只有需要写入时才在事务中重读。
	if sess.StreamDate == date && len(SessionOffsetChanges(sess.Videos)) == 0 {
		return 0, nil
	}
	var updated int
	err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := updateSessionDate(tx, sess, date); err != nil {
			return err
		}
		var err error
		updated, err = recomputeSessionOfficialOffsets(tx, sess.ID)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("修复场次 #%d: %w", sess.ID, err)
	}
	if updated > 0 || sess.StreamDate != date {
		s.changes.Publish(SessionsChanged)
		if s.consensus != nil {
			s.consensus.InvalidateSession(sess.ID)
		}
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
// 保留任务历史，遇到锁定录像或多份成功结果时保留原场次供管理员复核。
func (s *StreamSyncService) AutoRepairSplitSessions() (mergedCount int, offsetUpdated int, details []string, err error) {
	var sessions []model.StreamSession
	if err = s.db.Preload("Videos.Parts", timelineParts).Order("stream_date DESC, id ASC").Find(&sessions).Error; err != nil {
		return 0, 0, nil, err
	}

	// 人工切片数仅用于排序。涉及迁移的任务和切片在事务内重新判断。
	type cntRow struct {
		SessionID uint
		Cnt       int64
	}
	segCntMap := make(map[uint]int64)
	var segRows []cntRow
	if err := s.db.Model(&model.Segment{}).Select("session_id, count(*) as cnt").Group("session_id").Scan(&segRows).Error; err != nil {
		return 0, 0, nil, fmt.Errorf("读取场次切片统计: %w", err)
	}
	for _, r := range segRows {
		segCntMap[r.SessionID] = r.Cnt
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

datesLoop:
	for _, bDate := range dates {
		list := groups[bDate]
		if len(list) == 0 {
			continue
		}
		for _, sess := range list {
			for _, video := range sess.Videos {
				if video.SyncStatus == model.VideoSyncLocked && (len(list) > 1 || sess.StreamDate != bDate) {
					details = append(details, fmt.Sprintf("%s: 录像 %s 已锁定，跳过自动合并与日期变更", bDate, video.BVID))
					continue datesLoop
				}
			}
		}
		// 如果只有 1 个场次，仅检查其多段官方 offset_sec 或直播日修正
		if len(list) == 1 {
			n, updateErr := s.repairSessionTimeline(list[0], bDate)
			if updateErr != nil {
				return mergedCount, offsetUpdated, details, updateErr
			}
			offsetUpdated += n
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
		plannedOffsets := SessionOffsetChanges(allVideos)

		var conflictingResults bool
		txErr := s.db.Transaction(func(tx *gorm.DB) error {
			if err := RequireIdleAISessions(tx, groupIDs...); err != nil {
				return err
			}
			// 从多个已识别的场次中自动选一个结果会覆盖仍有效的草稿。
			var successfulSessions int64
			if err := tx.Model(&model.AIAnalysisJob{}).Where("session_id IN ? AND status = ?", groupIDs, AIJobStatusDone).Distinct("session_id").Count(&successfulSessions).Error; err != nil {
				return err
			}
			if successfulSessions > 1 {
				conflictingResults = true
				return nil
			}
			if err := updateSessionDate(tx, dst, bDate); err != nil {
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

				moved := tx.Model(&model.Video{}).Where("session_id = ? AND (sync_status IS NULL OR sync_status <> ?)", src.ID, model.VideoSyncLocked).
					Updates(map[string]any{"session_id": dst.ID, "stream_date": bDate})
				if moved.Error != nil {
					return moved.Error
				}
				if moved.RowsAffected != int64(len(src.Videos)) {
					return fmt.Errorf("场次 #%d 的录像已变化，合并取消", src.ID)
				}

				// 一条语句同步平移可见与软删除的切片，避免恢复切片后仍关联已删除场次。
				fields := map[string]any{"session_id": dst.ID}
				if math.Abs(shiftSec) > 1 {
					fields["start_time"] = gorm.Expr("start_time + ?", shiftSec)
					fields["end_time"] = gorm.Expr("end_time + ?", shiftSec)
				}
				if err := tx.Unscoped().Model(&model.Segment{}).Where("session_id = ?", src.ID).Updates(fields).Error; err != nil {
					return err
				}
				// 迁移归属不应改变最近一次任务执行时间或删除失败记录。
				if err := tx.Model(&model.AIAnalysisJob{}).Where("session_id = ?", src.ID).UpdateColumn("session_id", dst.ID).Error; err != nil {
					return err
				}
				removed := tx.Delete(&model.StreamSession{}, src.ID)
				if removed.Error != nil {
					return removed.Error
				}
				if removed.RowsAffected != 1 {
					return fmt.Errorf("场次 #%d 已变化，合并取消", src.ID)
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
			if err := tx.Model(&model.StreamSession{}).Where("id = ?", dst.ID).Update("title", bestTitle).Error; err != nil {
				return err
			}
			for vidID, newOff := range plannedOffsets {
				write := tx.Model(&model.Video{}).Where("id = ? AND session_id = ? AND (sync_status IS NULL OR sync_status <> ?)", vidID, dst.ID, model.VideoSyncLocked).Update("offset_sec", newOff)
				if write.Error != nil {
					return write.Error
				}
				if write.RowsAffected != 1 {
					return fmt.Errorf("合并时视频 #%d 偏移未更新", vidID)
				}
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

		if conflictingResults {
			details = append(details, fmt.Sprintf("%s: 场次 %v 中有多场成功的 AI 结果，跳过自动合并", bDate, groupIDs))
			continue
		}
		s.changes.Publish(SessionsChanged)
		mergedCount += len(mergedIDs)
		offsetUpdated += len(plannedOffsets)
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
