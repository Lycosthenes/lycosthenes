package database

import (
	"fmt"
	"slices"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/observability"
	"biliup-clip/backend/internal/service"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type schemaMigration struct {
	Version   int       `gorm:"primaryKey;autoIncrement:false"`
	Name      string    `gorm:"not null"`
	AppliedAt time.Time `gorm:"not null"`
}

// 顺序即版本。模型新增表、字段或索引时，在末尾追加升级步骤。
// 现有安装没有迁移记录，由 v1 统一升级存量表。
var migrations = []struct {
	name  string
	apply func(*gorm.DB) error
}{
	{"initial_schema_and_queue", migrateSchema},
	{"initial_game_catalog", initializeGameCatalog},
	{"claim_draft_job_id", addClaimDraftJobID},
	{"task_finished_at_indexes", indexFinishedTasks},
	{"http_observability", migrateHTTPObservability},
	{"anonymous_visit_events", migrateVisitEvents},
	{"http_exception_operation_index", indexExceptionOperation},
	{"video_part_timeline_corrections", addTimelineCorrections},
	{"visit_context_and_daily_counts", observability.MigrateVisitAnalytics},
	{"game_catalog_identity", migrateGameCatalogIdentity},
	{"game_sources", migrateGameSources},
	{"game_metadata", migrateGameMetadata},
	{"moderation_roles", migrateModerationRoles},
	{"session_recording_growth", addRecordingGrowth},
}

// 旧数据的 last_parts_changed_at 也可能是历史导入时间，不能作为重分析信号回填。
func addRecordingGrowth(tx *gorm.DB) error {
	const field = "LastRecordingGrowthAt"
	sess := &model.StreamSession{}
	if !tx.Migrator().HasColumn(sess, field) {
		if err := tx.Migrator().AddColumn(sess, field); err != nil {
			return err
		}
	}
	if !tx.Migrator().HasIndex(sess, field) {
		return tx.Migrator().CreateIndex(sess, field)
	}
	return nil
}

// 由版本记录保证只执行一次。后续手动授予的 Lv.3 不可在重启时再次晋升。
func migrateModerationRoles(tx *gorm.DB) error {
	report := &model.FeedbackReport{}
	for _, field := range []string{"ModeratorID", "AssignedUntil", "Escalation"} {
		if !tx.Migrator().HasColumn(report, field) {
			if err := tx.Migrator().AddColumn(report, field); err != nil {
				return err
			}
		}
	}
	return tx.Model(&model.Contributor{}).Where("trust_level = ?", 3).UpdateColumn("trust_level", 4).Error
}

func schemaVersion(db *gorm.DB) (int, error) {
	var rows []schemaMigration
	if err := db.Select("version", "name").Order("version").Find(&rows).Error; err != nil {
		return 0, err
	}
	for i, row := range rows {
		if row.Version > len(migrations) {
			return 0, fmt.Errorf("数据库版本 %d 高于程序支持的版本 %d", row.Version, len(migrations))
		}
		if row.Version != i+1 || row.Name != migrations[i].name {
			return 0, fmt.Errorf("数据库迁移记录不匹配，期望 v%d，实际为 v%d (%s)", i+1, row.Version, row.Name)
		}
	}
	return len(rows), nil
}

func migrate(db *gorm.DB) error {
	if db.Migrator().HasTable(&schemaMigration{}) {
		current, err := schemaVersion(db)
		if err != nil || current == len(migrations) {
			return err
		}
	}
	return db.Transaction(func(tx *gorm.DB) error {
		// PostgreSQL 的首次建表也要互斥。SQLite 必须先获得写锁再读取版本，避免并发升级读到旧快照。
		if tx.Dialector.Name() == "postgres" {
			if err := tx.Exec("SELECT pg_advisory_xact_lock(?, ?)", 0x4c59434f, 1).Error; err != nil {
				return err
			}
		}
		if err := tx.Exec("CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TIMESTAMP NOT NULL)").Error; err != nil {
			return err
		}
		if tx.Dialector.Name() == "sqlite" {
			if err := tx.Exec("UPDATE schema_migrations SET version=version WHERE 1=0").Error; err != nil {
				return err
			}
		}
		current, err := schemaVersion(tx)
		if err != nil {
			return err
		}
		for _, m := range migrations[current:] {
			current++
			if err := m.apply(tx); err != nil {
				return fmt.Errorf("迁移 v%d (%s): %w", current, m.name, err)
			}
			if err := tx.Create(&schemaMigration{Version: current, Name: m.name, AppliedAt: time.Now().UTC()}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// RunDataMigration 用于依赖应用服务的版本化回填。调用方须使用 tx 完成所有读写。
// 标记和变更一起提交。两个进程同时启动时，只有插入标记成功的一方会运行回填。
func RunDataMigration(db *gorm.DB, name string, migrate func(tx *gorm.DB) error) error {
	marker := model.AppSetting{Key: "data_migration_" + name, Value: "applied"}
	var exists int64
	if err := db.Model(&model.AppSetting{}).Where("key = ?", marker.Key).Count(&exists).Error; err != nil || exists != 0 {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		inserted := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&marker)
		if inserted.Error != nil || inserted.RowsAffected == 0 {
			return inserted.Error
		}
		if err := migrate(tx); err != nil {
			return fmt.Errorf("回填 %s: %w", name, err)
		}
		return nil
	})
}

func migrateSchema(db *gorm.DB) error {
	if err := prepareActiveJobIndex(db); err != nil {
		return err
	}
	return db.AutoMigrate(
		&model.AppSetting{},
		&model.StreamSession{},
		&model.Video{},
		&model.VideoPart{},
		&model.Game{},
		&model.Segment{},
		&model.SegmentVote{},
		&model.Contributor{},
		&model.AIAnalysisJob{},
		&model.AuditLog{},
		&model.FeedbackReport{},
		&model.FeedbackAgreement{},
		&model.GuestbookMessage{},
		&model.UnconfirmedClaimLog{},
		&model.GameIDRedirect{},
		&model.SystemAlert{},
		&model.SyncTaskRun{},
		&model.UIPreferenceStat{},
		&model.UnconfirmedRequest{},
	)
}

// 从较早版本升级时保留未知的历史来源。新库已在 v1 通过当前模型建好该列。
func addClaimDraftJobID(tx *gorm.DB) error {
	claims := &model.UnconfirmedClaimLog{}
	if tx.Migrator().HasColumn(claims, "DraftJobID") {
		return nil
	}
	return tx.Migrator().AddColumn(claims, "DraftJobID")
}

// 旧版允许同场同时存在多条排队任务。保留运行中的任务，否则保留最早入队的任务。
// 不猜测并行中的任务是否已经向上游计费。
func prepareActiveJobIndex(db *gorm.DB) error {
	const index = "idx_ai_active_session"
	jobs := &model.AIAnalysisJob{}
	if !db.Migrator().HasTable(jobs) || db.Migrator().HasIndex(jobs, index) {
		return nil
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var rows []model.AIAnalysisJob
		if err := tx.Select("id", "session_id", "status").Where("status IN ?", []string{"running", "queued"}).
			Order("session_id, CASE WHEN status = 'running' THEN 0 ELSE 1 END, id").Find(&rows).Error; err != nil {
			return err
		}
		var cancel []uint
		for i, row := range rows {
			if i == 0 || row.SessionID != rows[i-1].SessionID {
				continue
			}
			if row.Status == "running" {
				return fmt.Errorf("场次 #%d 存在多个运行中的 AI 任务，请核对任务状态后重试迁移", row.SessionID)
			}
			cancel = append(cancel, row.ID)
		}
		if len(cancel) > 0 {
			// 历史队列表可能尚无取消原因等字段，建唯一索引前就需要它们。
			for _, field := range []string{"ErrorKind", "Stage", "FinishedAt", "UpdatedAt"} {
				if !tx.Migrator().HasColumn(jobs, field) {
					if err := tx.Migrator().AddColumn(jobs, field); err != nil {
						return err
					}
				}
			}
		}
		for ids := range slices.Chunk(cancel, 200) {
			if err := tx.Model(jobs).Where("id IN ? AND status = ?", ids, "queued").Updates(map[string]any{
				"status": "canceled", "error_kind": service.AIErrorDuplicate, "stage": "升级时合并同场重复排队任务", "finished_at": time.Now(),
			}).Error; err != nil {
				return err
			}
		}
		return tx.Migrator().CreateIndex(jobs, index)
	})
}

func indexFinishedTasks(tx *gorm.DB) error {
	for _, task := range []any{&model.SyncTaskRun{}, &model.AIAnalysisJob{}} {
		if !tx.Migrator().HasIndex(task, "FinishedAt") {
			if err := tx.Migrator().CreateIndex(task, "FinishedAt"); err != nil {
				return err
			}
		}
	}
	return nil
}

func migrateHTTPObservability(tx *gorm.DB) error {
	return tx.AutoMigrate(&observability.HTTPBucket{}, &observability.HTTPException{})
}

func migrateVisitEvents(tx *gorm.DB) error {
	return tx.AutoMigrate(&observability.VisitEvent{})
}

func indexExceptionOperation(tx *gorm.DB) error {
	const name = "idx_http_exc_operation"
	if tx.Migrator().HasIndex(&observability.HTTPException{}, name) {
		return nil
	}
	return tx.Migrator().CreateIndex(&observability.HTTPException{}, name)
}

func addTimelineCorrections(tx *gorm.DB) error {
	part := &model.VideoPart{}
	for _, field := range []string{"TimelineOrder", "ClockTitle"} {
		if !tx.Migrator().HasColumn(part, field) {
			if err := tx.Migrator().AddColumn(part, field); err != nil {
				return err
			}
		}
	}
	return nil
}
