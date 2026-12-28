package service

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"biliup-clip/backend/internal/model"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Change 表示已提交的业务变更。每类只保留一个版本号，多个连续写入可以合并通知。
type Change string

const (
	SessionsChanged Change = "sessions"
	DraftsChanged   Change = "drafts"
	AIStatusChanged Change = "ai_status"
	GamesChanged    Change = "games"
	changePrefix           = "cache_revision:"
)

type ChangeFeed struct {
	db    *gorm.DB
	local func(Change)
	mu    sync.Mutex
	seen  map[Change]string
}

func NewChangeFeed(db *gorm.DB, local func(Change)) *ChangeFeed {
	return &ChangeFeed{db: db, local: local, seen: make(map[Change]string)}
}

// Publish 仅在业务事务提交后调用。失败时本机仍立即失效，其他进程由 TTL 兜底。
func (f *ChangeFeed) Publish(kind Change) {
	if f == nil {
		return
	}
	if f.local != nil {
		f.local(kind)
	}
	f.Record(kind)
}

func (f *ChangeFeed) Record(kind Change) {
	if f == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rev := uuid.NewString()
	err := f.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "key"}}, DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"}),
	}).Create(&model.AppSetting{Key: changePrefix + string(kind), Value: rev}).Error
	if err != nil {
		log.Printf("[cache] 保存 %s 变更版本失败: %v", kind, err)
		return
	}
	f.mu.Lock()
	f.seen[kind] = rev
	f.mu.Unlock()
}

// Poll 在请求路径之外读取其他进程（包括 CLI 同步）的变更。
func (f *ChangeFeed) Poll(ctx context.Context) error {
	var rows []model.AppSetting
	if err := f.db.WithContext(ctx).Select("key", "value").Where("key LIKE ?", changePrefix+"%").Find(&rows).Error; err != nil {
		return err
	}
	for _, r := range rows {
		key, ok := strings.CutPrefix(r.Key, changePrefix)
		if !ok {
			continue
		}
		kind := Change(key)
		f.mu.Lock()
		changed := f.seen[kind] != r.Value
		f.seen[kind] = r.Value
		f.mu.Unlock()
		if changed && f.local != nil {
			f.local(kind)
		}
	}
	return nil
}

func (f *ChangeFeed) Watch(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for ctx.Err() == nil {
			if err := f.Poll(ctx); err != nil && ctx.Err() == nil {
				log.Printf("[cache] 读取变更失败: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return done
}
