package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"biliup-clip/backend/internal/bootstrap"
	"biliup-clip/backend/internal/database"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/observability"
	"biliup-clip/backend/internal/pkg/bilibili"
	"biliup-clip/backend/internal/service"

	"gorm.io/gorm"
)

func loadCursor(db *gorm.DB, key string) (int64, error) {
	var setting model.AppSetting
	if err := db.Where("key = ?", key).Limit(1).Find(&setting).Error; err != nil {
		return 0, err
	}
	v := strings.TrimSpace(setting.Value)
	if v == "" {
		return 0, nil
	}
	id, err := strconv.ParseInt(v, 10, 64)
	if err != nil || id < 0 {
		return 0, fmt.Errorf("invalid sync cursor %s", key)
	}
	return id, nil
}

func fetchMedialistWithRetry(
	ctx context.Context,
	client *bilibili.Client,
	listType int,
	bizID int64,
	cursor int64,
	ps int,
) (*bilibili.MedialistPage, error) {
	ctx = observability.WithOperation(ctx, observability.ProviderBilibili, "medialist")
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		page, err := client.ListMedialistResources(ctx, listType, bizID, cursor, ps)
		if err == nil {
			return page, nil
		}
		lastErr = err
		wait := time.Duration(1<<attempt) * time.Second
		log.Printf("[history-sync] retry %d after err: %v (sleep %s)", attempt+1, err, wait)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
	return nil, lastErr
}

func fetchExcludedSeriesBVIDs(ctx context.Context, client *bilibili.Client, seriesIDs []int64, delayMs int) map[string]bool {
	excluded := make(map[string]bool)
	for _, sid := range seriesIDs {
		if sid <= 0 {
			continue
		}
		cur := int64(0)
		for pageNum := 1; pageNum <= 50; pageNum++ {
			page, err := fetchMedialistWithRetry(ctx, client, bilibili.MedialistTypeSeries, sid, cur, 20)
			if err != nil || len(page.Items) == 0 {
				break
			}
			for _, it := range page.Items {
				if it.AID > 0 {
					cur = it.AID
				}
				if it.BVID != "" {
					excluded[it.BVID] = true
				}
			}
			if !page.HasMore {
				break
			}
			time.Sleep(time.Duration(delayMs) * time.Millisecond)
		}
	}
	return excluded
}

func main() {
	if err := run(); err != nil {
		log.Fatalf("[history-sync] %v", err)
	}
}

func run() error {
	minDate := flag.String("min-date", "2021-01-01", "Earliest broadcast date (YYYY-MM-DD) to pull")
	sourceFilter := flag.String("source", "all", "Source filter: all | official | backup | <mid>")
	syncOfficial := flag.Bool("official", true, "Sync configured official series")
	syncBackup := flag.Bool("backup", true, "Sync configured third-party backup UPs")
	fromTopOfficial := flag.Bool("official-from-top", true, "Scan official series from top to also fill any gaps")
	fromTopBackup := flag.Bool("backup-from-top", false, "Scan backup UPs from top instead of persisted cursor")
	delayMs := flag.Int("delay-ms", 120, "Delay between API pages in milliseconds")
	flag.Parse()

	srcArg := strings.TrimSpace(strings.ToLower(*sourceFilter))
	runOfficial := *syncOfficial && (srcArg == "all" || srcArg == "official")
	runBackup := *syncBackup && (srcArg != "official")

	rt, err := bootstrap.InitRuntime(bootstrap.Options{
		ForceDirectBili: true,
		LogPrefix:       "[history-sync]",
	})
	if err != nil {
		return fmt.Errorf("init runtime: %w", err)
	}
	cfg := rt.Config
	db := rt.DB
	if conn, err := db.DB(); err == nil {
		defer conn.Close()
	}
	biliClient := rt.BiliClient
	monitor := observability.NewCollector(db)
	monitor.Start()
	defer monitor.Stop()
	syncSvc := rt.SyncSvc

	// Preload existing BVIDs for fast O(1) skip
	var existingBVIDs []string
	if err := db.Model(&model.Video{}).Pluck("bvid", &existingBVIDs).Error; err != nil {
		return fmt.Errorf("load existing videos: %w", err)
	}
	existsSet := make(map[string]bool, len(existingBVIDs)+2000)
	for _, bv := range existingBVIDs {
		existsSet[bv] = true
	}
	log.Printf("[history-sync] loaded %d existing videos in DB; target min-date=%s", len(existsSet), *minDate)

	ctx := observability.WithSink(context.Background(), monitor)
	t0 := time.Now()
	var failures []error

	// 1. Official Series (13046 -> Series 266150)
	if runOfficial && cfg.OfficialSeriesID > 0 {
		cur := int64(0)
		if !*fromTopOfficial {
			cur, err = loadCursor(db, "sync_official_cursor_oid")
			if err != nil {
				return err
			}
		}
		log.Printf("[history-sync] === Step 1: Official Series %d (start cursor=%d) ===", cfg.OfficialSeriesID, cur)
		scanned, imported, skippedShort, pageNum := 0, 0, 0, 0
		oldestDate := ""
		canAdvance := true
		for {
			pageNum++
			page, err := fetchMedialistWithRetry(ctx, biliClient, bilibili.MedialistTypeSeries, cfg.OfficialSeriesID, cur, 20)
			if err != nil {
				failures = append(failures, fmt.Errorf("official stopped on error at page %d (cursor=%d): %w", pageNum, cur, err))
				break
			}
			if len(page.Items) == 0 {
				log.Printf("[history-sync] official reached end (0 items) at page %d", pageNum)
				break
			}

			stopReached := false
			for _, item := range page.Items {
				if item.AID > 0 {
					cur = item.AID
				}
				scanned++
				pubDay := time.Unix(item.PubDate, 0).Format("2006-01-02")
				itemDate := service.InferStreamDateFromTitle(item.Title, time.Unix(item.PubDate, 0))
				if itemDate != "" && (oldestDate == "" || itemDate < oldestDate) {
					oldestDate = itemDate
				}
				if item.Duration > 0 && item.Duration < 60 {
					skippedShort++
					continue
				}
				if existsSet[item.BVID] {
					continue
				}
				if _, uErr := syncSvc.UpsertVideoFromView(ctx, item, service.UpsertVideoOpts{
					SourceType: model.SourceOfficial,
				}); uErr != nil {
					canAdvance = false
					failures = append(failures, fmt.Errorf("official upsert warn %s: %w", item.BVID, uErr))
				} else {
					existsSet[item.BVID] = true
					imported++
				}
				if pubDay < *minDate && itemDate < *minDate {
					stopReached = true
				}
			}

			if canAdvance && cur > 0 {
				if err := database.SetSetting(db, "sync_official_cursor_oid", strconv.FormatInt(cur, 10)); err != nil {
					return fmt.Errorf("save sync cursor: %w", err)
				}
			}
			if pageNum%10 == 0 || !page.HasMore || stopReached {
				log.Printf("[history-sync] official page=%d scanned=%d imported=%d skipped_short=%d oldest=%s has_more=%v",
					pageNum, scanned, imported, skippedShort, oldestDate, page.HasMore)
			}
			if stopReached || !page.HasMore {
				break
			}
			time.Sleep(time.Duration(*delayMs) * time.Millisecond)
		}
		log.Printf("[history-sync] Official sync done: scanned=%d imported=%d oldest=%s", scanned, imported, oldestDate)
	}

	// 2. Third-party Backup UPs (1957464 Cyan_Rose_Sea, 7026006 少年Pi的奇妙录播, ...)
	if runBackup {
		for _, src := range cfg.BackupSources {
			if src.MID <= 0 {
				continue
			}
			if srcArg != "all" && srcArg != "backup" && srcArg != strconv.FormatInt(src.MID, 10) && srcArg != strings.ToLower(src.ID) {
				continue
			}

			cursorKey := src.CursorSettingKey()
			cur := int64(0)
			if !*fromTopBackup {
				cur, err = loadCursor(db, cursorKey)
				if err != nil {
					return err
				}
			}
			excludedBVIDs := fetchExcludedSeriesBVIDs(ctx, biliClient, src.ExcludeSeriesIDs, *delayMs)
			if len(excludedBVIDs) > 0 {
				log.Printf("[history-sync] %s(%d): loaded %d excluded BVIDs from %d non-replay series",
					src.Name, src.MID, len(excludedBVIDs), len(src.ExcludeSeriesIDs))
			}

			minDur := src.EffectiveMinDuration()
			log.Printf("[history-sync] === Step 2: Backup UP %s(%d) include=%q variant=%s minDur=%ds (start cursor=%d) ===",
				src.Name, src.MID, src.TitleInclude, src.VariantMode, minDur, cur)
			scanned, matched, imported, skippedShort, skippedSeries, pageNum := 0, 0, 0, 0, 0, 0
			oldestPub := ""
			oldestMatched := ""
			canAdvance := true
			for {
				pageNum++
				page, err := fetchMedialistWithRetry(ctx, biliClient, src.EffectiveListType(), src.EffectiveBizID(), cur, 20)
				if err != nil {
					failures = append(failures, fmt.Errorf("backup %s(%d) stopped on error at page %d (cursor=%d): %w", src.Name, src.MID, pageNum, cur, err))
					break
				}
				if len(page.Items) == 0 {
					log.Printf("[history-sync] backup %s(%d) reached end (0 items) at page %d", src.Name, src.MID, pageNum)
					break
				}

				pageOldestPub := ""
				for _, item := range page.Items {
					if item.AID > 0 {
						cur = item.AID
					}
					scanned++
					pubDay := time.Unix(item.PubDate, 0).Format("2006-01-02")
					if pubDay != "" && (pageOldestPub == "" || pubDay < pageOldestPub) {
						pageOldestPub = pubDay
					}
					if pubDay != "" && (oldestPub == "" || pubDay < oldestPub) {
						oldestPub = pubDay
					}

					if excludedBVIDs[item.BVID] {
						skippedSeries++
						continue
					}
					if !src.MatchesTitle(item.Title) {
						continue
					}
					if item.Duration > 0 && item.Duration < minDur {
						skippedShort++
						continue
					}
					matched++
					itemDate := service.InferStreamDateFromTitle(item.Title, time.Unix(item.PubDate, 0))
					if itemDate != "" && (oldestMatched == "" || itemDate < oldestMatched) {
						oldestMatched = itemDate
					}
					if existsSet[item.BVID] {
						continue
					}
					if _, uErr := syncSvc.UpsertVideoFromView(ctx, item, service.UpsertVideoOpts{
						SourceType:  model.SourceThirdParty,
						VariantMode: src.VariantMode,
					}); uErr != nil {
						canAdvance = false
						failures = append(failures, fmt.Errorf("backup %s upsert warn %s: %w", src.ShortName, item.BVID, uErr))
					} else {
						existsSet[item.BVID] = true
						imported++
					}
				}

				if canAdvance && cur > 0 {
					if err := database.SetSetting(db, cursorKey, strconv.FormatInt(cur, 10)); err != nil {
						return fmt.Errorf("save sync cursor: %w", err)
					}
				}

				stopReached := pageOldestPub != "" && pageOldestPub < *minDate
				if pageNum%15 == 0 || !page.HasMore || stopReached {
					log.Printf("[history-sync] backup %s(%d) page=%d scanned=%d matched=%d imported=%d skipped_short=%d skipped_series=%d oldest_pub=%s oldest_matched=%s has_more=%v",
						src.ShortName, src.MID, pageNum, scanned, matched, imported, skippedShort, skippedSeries, oldestPub, oldestMatched, page.HasMore)
				}
				if stopReached || !page.HasMore {
					break
				}
				time.Sleep(time.Duration(*delayMs) * time.Millisecond)
			}
			log.Printf("[history-sync] Backup %s(%d) done: scanned=%d matched=%d imported=%d oldest_matched=%s",
				src.Name, src.MID, scanned, matched, imported, oldestMatched)
		}
	}

	// 3. Auto-repair split sessions (merge cross-midnight / disconnect fragments & recompute offsets)
	log.Printf("[history-sync] === Step 3: AutoRepairSplitSessions ===")
	merged, offsets, details, err := syncSvc.AutoRepairSplitSessions()
	if err != nil {
		failures = append(failures, fmt.Errorf("repair split sessions: %w", err))
	} else {
		log.Printf("[history-sync] AutoRepairSplitSessions done: merged=%d sessions, offset_updated=%d videos", merged, offsets)
		for i, d := range details {
			if i < 15 {
				fmt.Println("  ", d)
			}
		}
		if len(details) > 15 {
			fmt.Printf("   ... and %d more merged groups\n", len(details)-15)
		}
	}

	if len(failures) > 0 {
		return errors.Join(failures...)
	}
	log.Printf("[history-sync] ALL DONE in %s!", time.Since(t0).Round(100*time.Millisecond))
	return nil
}
