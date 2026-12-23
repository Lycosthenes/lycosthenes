package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"time"

	"biliup-clip/backend/internal/api"
	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/database"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/bilibili"
	"biliup-clip/backend/internal/service"
)

// daily-sync 专注直播录播同步、中窗口列表与分P Diff 对账（L2）以及雪碧图元数据预热（已与离线 vision-tagger 彻底解耦）
func main() {
	count := flag.Int("count", 6, "Number of latest sessions to check per run")
	reconcileDays := flag.Int("reconcile-days", 30, "L2: days to reconcile via medialist diff & anomaly self-heal (0 to disable)")
	fullReconcile := flag.Bool("full-reconcile", false, "L3: run full medialist & parts reconciliation across all active sources")
	cacheShots := flag.Bool("cache-shots", true, "Pre-cache videoshot metadata for newly synced latest sessions")
	flag.Parse()

	cfg := config.Load()
	// 仅本机离线定时同步任务临时允许请求 B站拉取最新录播；线上 Web 服务由自身启动参数控制
	cfg.PureDataMode = false

	db, err := database.Init(cfg)
	if err != nil {
		log.Fatalf("[daily-sync] init db failed: %v", err)
	}
	api.LoadPersistedSourcesConfig(db, cfg)

	savedCookie := database.GetSetting(db, api.SettingKeyBiliCookie)
	initialCookie := cfg.BiliCookie
	if savedCookie != "" {
		initialCookie = savedCookie
		log.Println("[daily-sync] restored Bilibili Cookie from local app_settings")
	}

	biliClient := bilibili.NewClient(initialCookie)
	consensusSvc := service.NewConsensusService(db)
	syncSvc := service.NewStreamSyncService(cfg, db, biliClient, consensusSvc)

	timeout := 15 * time.Minute
	if *fullReconcile {
		timeout = 30 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	// Step 1 (L1): 增量同步最新官方 + 第三方录播（附带免费 medialist 分P Diff）
	log.Printf("[daily-sync] Step 1 (L1): syncing latest streams (count=%d)...", *count)
	res, err := syncSvc.SyncStreams(ctx, service.SyncRequest{
		Mode:         "latest",
		Count:        *count,
		SyncOfficial: true,
		SyncBackup:   true,
	}, "daily_launchd")
	if err != nil {
		log.Printf("[daily-sync] sync warning: %v", err)
	} else {
		log.Printf("[daily-sync] sync done: new_sessions=%d, official=+%d, backup=+%d, updated_parts=%d, skipped_short=%d",
			res.NewSessions, res.ImportedOfficial, res.ImportedBackup, res.UpdatedParts, res.SkippedShort)
	}

	// Step 2 (L2 / L3): 中窗口或全量列表与分P Diff 对账 + 异常时长自愈
	if *fullReconcile {
		log.Printf("[daily-sync] Step 2 (L3): running FULL medialist & video_parts reconciliation...")
		rr, rErr := syncSvc.ReconcileStreams(ctx, service.ReconcileOpts{
			Scope:        "full",
			FixAnomalies: true,
			Trigger:      "daily_launchd_full",
		})
		if rErr != nil {
			log.Printf("[daily-sync] full reconcile warning: %v", rErr)
		} else if rr != nil {
			log.Printf("[daily-sync] full reconcile done: pages=%d, scanned=%d, imported=+%d, updated_parts=%d, anomaly_fixed=%d, locked=%d, risk_abort=%v, dur=%ds",
				rr.PagesFetched, rr.ScannedItems, rr.ImportedVideos, rr.UpdatedParts, rr.AnomalyFixed, rr.SkippedLocked, rr.AbortedByRisk, rr.DurationSec)
		}
	} else if *reconcileDays > 0 {
		log.Printf("[daily-sync] Step 2 (L2): reconciling recent %d days & duration anomalies...", *reconcileDays)
		rr, rErr := syncSvc.ReconcileStreams(ctx, service.ReconcileOpts{
			Scope:        "recent",
			Days:         *reconcileDays,
			FixAnomalies: true,
			Trigger:      "daily_launchd_recent",
		})
		if rErr != nil {
			log.Printf("[daily-sync] recent reconcile warning: %v", rErr)
		} else if rr != nil {
			log.Printf("[daily-sync] recent reconcile done: pages=%d, scanned=%d, imported=+%d, updated_parts=%d, anomaly_fixed=%d, locked=%d, dur=%ds",
				rr.PagesFetched, rr.ScannedItems, rr.ImportedVideos, rr.UpdatedParts, rr.AnomalyFixed, rr.SkippedLocked, rr.DurationSec)
		}
	}

	// Step 3: 为最新同步场次预热 video_parts.videoshot_json 元数据（不下载图片），供公网工作台与离线 vision-tagger 使用
	if *cacheShots && *count > 0 {
		var recentSessions []model.StreamSession
		db.Preload("Videos.Parts").Order("stream_date DESC, id DESC").Limit(*count).Find(&recentSessions)
		cachedParts := 0
		for _, sess := range recentSessions {
			for _, v := range sess.Videos {
				for i := range v.Parts {
					part := &v.Parts[i]
					if part.VideoshotJSON != "" {
						continue
					}
					fetched, fErr := biliClient.GetVideoshot(ctx, part.BVID, part.CID)
					if fErr != nil || fetched == nil || len(fetched.Images) == 0 {
						continue
					}
					if raw, mErr := json.Marshal(fetched); mErr == nil {
						db.Model(&model.VideoPart{}).Where("id = ?", part.ID).Update("videoshot_json", string(raw))
						cachedParts++
					}
					time.Sleep(200 * time.Millisecond)
				}
			}
		}
		if cachedParts > 0 {
			log.Printf("[daily-sync] Step 3: pre-cached videoshot_json for %d video parts across latest %d sessions", cachedParts, len(recentSessions))
		}
	}

	log.Printf("[daily-sync] finished! (visual tagging is handled independently by vision-tagger CLI)")
}
