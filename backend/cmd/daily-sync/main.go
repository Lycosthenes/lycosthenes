package main

import (
	"context"
	"flag"
	"log"
	"os/signal"
	"syscall"
	"time"

	"biliup-clip/backend/internal/bootstrap"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/observability"
	"biliup-clip/backend/internal/service"
)

// daily-sync 负责同步、对账和缩略图预热。可选的本地视觉补漏只入队，由 Web 进程执行。
func main() {
	count := flag.Int("count", 6, "Number of latest sessions to check per run")
	reconcileDays := flag.Int("reconcile-days", 30, "L2: days to reconcile via medialist diff & anomaly self-heal (0 to disable)")
	fullReconcile := flag.Bool("full-reconcile", false, "L3: run full medialist & parts reconciliation across all active sources")
	cacheShots := flag.Bool("cache-shots", true, "Pre-cache videoshot metadata for newly synced latest sessions")
	visionLimit := flag.Int("enqueue-local-vision", 0, "Queue up to N settled sessions for local vision analysis (0 disables daily backfill)")
	repairOnly := flag.Bool("repair-videos-only", false, "Recheck local video metadata and exit without fetching remote data")
	flag.Parse()

	// 仅本机离线定时同步任务临时允许请求 B站拉取最新录播；线上 Web 服务由自身启动参数控制
	rt, err := bootstrap.InitRuntime(bootstrap.Options{
		ForceDirectBili:  !*repairOnly,
		ForceVideoRepair: *repairOnly,
		LogPrefix:        "[daily-sync]",
	})
	if err != nil {
		log.Fatalf("[daily-sync] init runtime failed: %v", err)
	}
	db := rt.DB
	if conn, err := db.DB(); err == nil {
		defer conn.Close()
	}
	if *repairOnly {
		log.Print("[daily-sync] local video metadata repair complete")
		return
	}
	monitor := observability.NewCollector(db)
	monitor.Start()
	defer monitor.Stop()
	syncSvc := rt.SyncSvc

	timeout := 15 * time.Minute
	if *fullReconcile {
		timeout = 30 * time.Minute
	}
	root, stop := signal.NotifyContext(observability.WithSink(context.Background(), monitor), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(root, timeout)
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

	if ctx.Err() != nil {
		return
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

	if ctx.Err() != nil {
		return
	}
	// Step 3: 为最新同步场次预热 video_parts.videoshot_json 元数据（不下载图片），供公网工作台与离线 vision-tagger 使用
	if *cacheShots && *count > 0 {
		var recentSessions []model.StreamSession
		if err := db.WithContext(ctx).Preload("Videos.Parts").Order("stream_date DESC, id DESC").Limit(*count).Find(&recentSessions).Error; err != nil {
			log.Printf("[daily-sync] load recent sessions: %v", err)
			return
		}
		cachedParts := 0
		for _, sess := range recentSessions {
			for _, v := range sess.Videos {
				for i := range v.Parts {
					part := &v.Parts[i]
					if part.VideoshotJSON != "" {
						continue
					}
					cached, err := rt.Shots.Warm(ctx, part)
					if err != nil {
						log.Printf("[daily-sync] pre-cache part %d failed: %v", part.ID, err)
					} else if cached {
						cachedParts++
					}
					select {
					case <-ctx.Done():
						return
					case <-time.After(200 * time.Millisecond):
					}
				}
			}
		}
		if cachedParts > 0 {
			log.Printf("[daily-sync] Step 3: pre-cached videoshot_json for %d video parts across latest %d sessions", cachedParts, len(recentSessions))
		}
	}

	if *visionLimit > 0 && ctx.Err() == nil {
		ai := service.NewAIAutoTagService(rt.Config, db, nil, nil, rt.ConsensusSvc)
		ai.SetChangeFeed(rt.Changes)
		n, err := ai.EnqueueDailyVision(ctx, *visionLimit)
		if err != nil {
			log.Printf("[daily-sync] local vision warning: %v", err)
		}
		log.Printf("[daily-sync] queued %d sessions for local vision", n)
	}
	log.Print("[daily-sync] finished")
}
