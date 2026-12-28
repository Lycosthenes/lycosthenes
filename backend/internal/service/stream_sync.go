package service

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/bilibili"

	"github.com/google/uuid"
	"gorm.io/gorm"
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
	if err := s.db.WithContext(ctx).Model(&model.StreamSession{}).Count(&beforeSessions).Error; err != nil {
		s.finishSyncTaskRun(taskRun, "failed", "读取同步前场次数失败", 0, 0, 0, err.Error())
		return nil, err
	}

	res := &SyncResult{
		Mode:    mode,
		Trigger: trigger,
	}
	var errs []string
	var progressFailed bool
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

		// 失败的条目留给下一轮重试。进度落盘成功后才能更新内存游标。
		if len(errs) == 0 && ctx.Err() == nil {
			if err := s.advanceOfficialCursor(mode, cur, hasMore); err != nil {
				progressFailed = true
				errs = append(errs, err.Error())
			}
		}
	}

	// 计算第三方备份必须对齐覆盖到的目标最早日期，彻底解决固定条数配比导致的官方与第三方日期脱节！
	targetBackupDate := batchOldestOfficialDate
	if mode == "older" || mode == "catchup_backup" {
		if dbOldest, err := s.findContiguousOldestOfficialDate(); err != nil {
			errs = append(errs, err.Error())
			progressFailed = true
			req.SyncBackup = false
		} else if dbOldest != "" {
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
			previousErrors := len(errs)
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
					if wErr != nil {
						errs = append(errs, fmt.Sprintf("备份源 %s(%d) 检索异常: %v", src.Name, src.MID, wErr))
						break
					}
					if len(vlist) == 0 {
						break
					}
					for _, sv := range vlist {
						if !src.MatchesTitle(sv.Title) {
							continue
						}
						var exists int64
						if err := s.db.WithContext(ctx).Model(&model.Video{}).Where("bvid = ?", sv.BVID).Count(&exists).Error; err != nil {
							errs = append(errs, fmt.Sprintf("查询视频 %s: %v", sv.BVID, err))
							continue
						}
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

			if len(errs) == previousErrors && ctx.Err() == nil {
				if err := s.advanceBackupCursor(mode, src, srcSnap.BackupUPMID, cur, hasMore); err != nil {
					errs = append(errs, err.Error())
					progressFailed = true
				}
			}
			if hasMore || len(errs) > previousErrors {
				anyBackupHasMore = true
			}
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
	if err := s.db.WithContext(ctx).Model(&model.StreamSession{}).Count(&afterSessions).Error; err != nil {
		errs = append(errs, fmt.Sprintf("读取同步后场次数失败: %v", err))
		progressFailed = true
	} else if afterSessions > beforeSessions {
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
	if progressFailed || (len(errs) > 0 && totalImported == 0) {
		s.finishSyncTaskRun(taskRun, "failed", sumText, totalImported, res.UpdatedParts, totalScanned, errMsg)
		return res, fmt.Errorf("%s", errMsg)
	}
	return res, s.finishSyncTaskRun(taskRun, "done", sumText, totalImported, res.UpdatedParts, totalScanned, errMsg)
}
