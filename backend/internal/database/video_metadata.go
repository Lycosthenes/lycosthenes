package database

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const videoMetadataKey = "video_metadata_policy"

// 仅记录会影响历史录像来源或版本的设置。升级归属判定算法时递增版本。
type videoPolicy struct {
	Version int
	Target  int64
	Backups map[int64]variantPolicy
}

type variantPolicy struct {
	Mode  string
	Rules config.TitleRulesConfig
}

func newVideoPolicy(sc config.SourcesConfig) (videoPolicy, error) {
	p := videoPolicy{Version: 1, Target: sc.TargetUPMID, Backups: make(map[int64]variantPolicy)}
	if err := sc.OfficialTitleRules.Validate(); err != nil {
		return p, fmt.Errorf("官方标题规则错误: %w", err)
	}
	for _, src := range sc.BackupSources {
		if _, ok := p.Backups[src.MID]; ok || src.MID <= 0 {
			continue
		}
		r := src.TitleRules.Normalize()
		if err := r.Validate(); err != nil {
			return p, fmt.Errorf("录播源 %d 标题规则错误: %w", src.MID, err)
		}
		mode := strings.TrimSpace(src.VariantMode)
		if mode == "" {
			mode = "default_danmaku"
		}
		p.Backups[src.MID] = variantPolicy{Mode: mode, Rules: config.TitleRulesConfig{
			VariantCleanRegex: r.VariantCleanRegex, VariantDanmakuRegex: r.VariantDanmakuRegex,
			CaseInsensitive: r.CaseInsensitive && (r.VariantCleanRegex != "" || r.VariantDanmakuRegex != ""),
		}}
	}
	return p, nil
}

// ApplyVideoMetadata 在同一个事务内串行化配置读写和数据修复，避免 CLI 启动覆盖后台刚保存的规则。
func ApplyVideoMetadata(db *gorm.DB, force bool, sources func(tx *gorm.DB) (config.SourcesConfig, error)) (bool, error) {
	repaired := false
	err := db.Transaction(func(tx *gorm.DB) error {
		// SQLite 在读取配置前取得写锁，PostgreSQL 用策略行作为互斥锁。
		state := model.AppSetting{Key: videoMetadataKey}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&state).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&state).Error; err != nil {
			return err
		}
		sc, err := sources(tx)
		if err != nil {
			return err
		}
		next, err := newVideoPolicy(sc)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(next)
		if err != nil {
			return err
		}
		if !force && state.Value == string(raw) {
			return nil
		}
		var prev videoPolicy
		if state.Value != "" {
			if err := json.Unmarshal([]byte(state.Value), &prev); err != nil && !force {
				return fmt.Errorf("录像归属迁移标记无效: %w", err)
			}
			if prev.Version > next.Version {
				return fmt.Errorf("录像归属规则版本 %d 高于程序支持的版本 %d", prev.Version, next.Version)
			}
		}
		if force || prev.Version != next.Version {
			if err := backfillOrphanVideos(tx); err != nil {
				return err
			}
		}
		if err := fixVideoSourceOwnership(tx, prev, next, force); err != nil {
			return err
		}
		repaired = true
		return requireMetadataUpdate(tx.Model(&state).Update("value", string(raw)), "录像修复版本")
	})
	return repaired && err == nil, err
}

func requireMetadataUpdate(write *gorm.DB, field string) error {
	if write.Error != nil {
		return write.Error
	}
	if write.RowsAffected != 1 {
		return fmt.Errorf("%s 未更新", field)
	}
	return nil
}

// RepairVideoMetadata 显式重跑录像修复，调用前应先加载持久化来源配置。
func RepairVideoMetadata(db *gorm.DB, cfg *config.Config) error {
	_, err := ApplyVideoMetadata(db, true, func(*gorm.DB) (config.SourcesConfig, error) { return cfg.SnapshotSourcesConfig(), nil })
	return err
}

func fixVideoSourceOwnership(db *gorm.DB, prev, next videoPolicy, force bool) error {
	// 未配置官方源时，不能将所有历史视频自动改判为第三方。
	full := force || prev.Version != next.Version || prev.Target != next.Target
	changed := make([]int64, 0, len(next.Backups))
	for mid, cur := range next.Backups {
		if full || cur != prev.Backups[mid] {
			changed = append(changed, mid)
		}
	}
	q := db.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("sync_status IS NULL OR sync_status <> ?", model.VideoSyncLocked)
	if !full || next.Target <= 0 {
		if len(changed) == 0 {
			return nil
		}
		q = q.Where("owner_mid IN ?", changed)
	}
	var videos []model.Video
	return q.Select("id", "owner_mid", "source_type", "variant", "title").
		Preload("Parts", func(t *gorm.DB) *gorm.DB { return t.Select("video_id", "part_title") }).
		FindInBatches(&videos, 200, func(_ *gorm.DB, _ int) error {
			for _, v := range videos {
				source, variant := model.SourceOfficial, model.VariantOfficial
				if v.OwnerMID != next.Target {
					source = model.SourceThirdParty
					policy, known := next.Backups[v.OwnerMID]
					extracted := policy.Rules.ExtractVariant(v.Title)
					// 首次升级保留未命中明确规则的既有第三方版本。移除来源不重写其历史归档。
					valid := v.SourceType == source && (v.Variant == model.VariantClean || v.Variant == model.VariantDanmaku)
					policyChanged := prev.Version > 0 && (policy != prev.Backups[v.OwnerMID] || prev.Version != next.Version)
					if valid && (!known || (!policyChanged && !force && extracted == "")) {
						continue
					}
					titles := make([]string, len(v.Parts))
					for i, p := range v.Parts {
						titles[i] = p.PartTitle
					}
					variant = service.ResolveVideoVariant(source, v.Title, policy.Mode, extracted, titles)
				}
				if source == v.SourceType && variant == v.Variant {
					continue
				}
				write := db.Model(&model.Video{}).Where("id = ? AND (sync_status IS NULL OR sync_status <> ?)", v.ID, model.VideoSyncLocked).
					Updates(map[string]any{"source_type": source, "variant": variant})
				if err := requireMetadataUpdate(write, "录像归属"); err != nil {
					return err
				}
			}
			return nil
		}).Error
}

// backfillOrphanVideos 仅在首次升级、规则版本升级或显式修复时处理无场次的视频。
func backfillOrphanVideos(db *gorm.DB) error {
	var orphans []model.Video
	return db.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id", "stream_date", "pub_date").
		Where("session_id = 0 OR session_id IS NULL").
		Where("sync_status IS NULL OR sync_status <> ?", model.VideoSyncLocked).
		FindInBatches(&orphans, 200, func(_ *gorm.DB, _ int) error {
			for _, v := range orphans {
				dateStr := v.StreamDate
				if dateStr == "" {
					dateStr = v.PubDate.Format("2006-01-02")
				}
				var sess model.StreamSession
				err := db.Where("stream_date = ?", dateStr).First(&sess).Error
				if errors.Is(err, gorm.ErrRecordNotFound) {
					sess = model.StreamSession{StreamDate: dateStr, Title: dateStr + " 直播场次"}
					if err := db.Create(&sess).Error; err != nil {
						return err
					}
				} else if err != nil {
					return err
				}
				write := db.Model(&model.Video{}).Where("id = ? AND (session_id = 0 OR session_id IS NULL) AND (sync_status IS NULL OR sync_status <> ?)", v.ID, model.VideoSyncLocked).Update("session_id", sess.ID)
				if err := requireMetadataUpdate(write, "录像关联场次"); err != nil {
					return err
				}
			}
			return nil
		}).Error
}
