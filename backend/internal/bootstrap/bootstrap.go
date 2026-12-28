package bootstrap

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/database"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/bilibili"
	"biliup-clip/backend/internal/service"

	"gorm.io/gorm"
)

const (
	SettingKeySourcesConfig = "sources_config_json"
	SettingKeyBiliCookie    = "bili_cookie"
)

// Options controls shared runtime assembly for cmd/server, cmd/daily-sync, and cmd/history-sync.
type Options struct {
	DotEnvPaths      []string
	ForceVideoRepair bool   // Explicitly recheck video source metadata and unbound recordings
	ForceDirectBili  bool   // Disable PureDataMode for local CLI sync tasks
	LogPrefix        string // Optional prefix for cookie restoration log
}

// Runtime bundles core initialized backend dependencies shared across server and CLI entrypoints.
type Runtime struct {
	Config       *config.Config
	DB           *gorm.DB
	BiliClient   *bilibili.Client
	ConsensusSvc *service.ConsensusService
	SyncSvc      *service.StreamSyncService
	CookieFromDB bool
	Changes      *service.ChangeFeed
	Shots        *service.VideoshotLoader
}

// InitRuntime loads configuration, opens the database, restores persisted hot-configured
// sources and Bilibili cookie, and constructs core sync/consensus services.
func InitRuntime(opts Options) (*Runtime, error) {
	for _, p := range opts.DotEnvPaths {
		LoadDotEnv(p)
	}

	cfg := config.Load()
	if opts.ForceDirectBili {
		cfg.PureDataMode = false
	}

	db, err := database.Init(cfg)
	if err != nil {
		return nil, err
	}

	repaired, err := database.ApplyVideoMetadata(db, opts.ForceVideoRepair, func(tx *gorm.DB) (config.SourcesConfig, error) {
		if err := LoadPersistedSourcesConfig(tx, cfg); err != nil {
			return config.SourcesConfig{}, err
		}
		return cfg.SnapshotSourcesConfig(), nil
	})
	if err != nil {
		if conn, connErr := db.DB(); connErr == nil {
			_ = conn.Close()
		}
		return nil, fmt.Errorf("初始化录像来源: %w", err)
	}

	cookie, fromDB := ResolveBiliCookie(db, cfg)
	if fromDB && opts.LogPrefix != "" {
		log.Printf("%s restored Bilibili Cookie from local app_settings", opts.LogPrefix)
	}

	biliClient := bilibili.NewClient(cookie)
	consensusSvc := service.NewConsensusService(db)
	syncSvc := service.NewStreamSyncService(cfg, db, biliClient, consensusSvc)

	changes := service.NewChangeFeed(db, nil)
	syncSvc.SetChangeFeed(changes)
	if repaired {
		changes.Publish(service.SessionsChanged)
	}
	return &Runtime{
		Changes:      changes,
		Shots:        service.NewVideoshotLoader(db, biliClient, cfg.PureDataMode),
		Config:       cfg,
		DB:           db,
		BiliClient:   biliClient,
		ConsensusSvc: consensusSvc,
		SyncSvc:      syncSvc,
		CookieFromDB: fromDB,
	}, nil
}

// LoadPersistedSourcesConfig restores admin-configured target UP and backup sources from app_settings.
func LoadPersistedSourcesConfig(db *gorm.DB, cfg *config.Config) error {
	if db == nil || cfg == nil {
		return nil
	}
	var row model.AppSetting
	err := db.Where("key = ?", SettingKeySourcesConfig).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	// 读取失败时禁止用环境变量覆盖录像归属。后台显式清空数据源同样有效。
	var sc *config.SourcesConfig
	if err := json.Unmarshal([]byte(row.Value), &sc); err != nil {
		return fmt.Errorf("解析持久化数据源配置: %w", err)
	}
	if sc == nil {
		return errors.New("持久化数据源配置为空")
	}
	cfg.ApplySourcesConfig(*sc)
	return nil
}

// 串行化同一进程内提交和发布配置，避免较早的请求在较晚的请求之后才发布。
var sourceSaveMu sync.Mutex

// SaveSourcesConfig 在配置与录像修复一同提交后才更新内存，失败时保留原配置。
func SaveSourcesConfig(db *gorm.DB, cfg *config.Config, sc config.SourcesConfig) error {
	raw, err := json.Marshal(sc)
	if err != nil {
		return err
	}
	sourceSaveMu.Lock()
	defer sourceSaveMu.Unlock()
	if _, err := database.ApplyVideoMetadata(db, false, func(tx *gorm.DB) (config.SourcesConfig, error) {
		return sc, database.SetSetting(tx, SettingKeySourcesConfig, string(raw))
	}); err != nil {
		return err
	}
	cfg.ApplySourcesConfig(sc)
	return nil
}

// ResolveBiliCookie prefers the persisted DB cookie over the environment fallback.
func ResolveBiliCookie(db *gorm.DB, cfg *config.Config) (cookie string, fromDB bool) {
	if db != nil {
		if saved := database.GetSetting(db, SettingKeyBiliCookie); saved != "" {
			return saved, true
		}
	}
	if cfg != nil {
		return cfg.BiliCookie, false
	}
	return "", false
}

// LoadDotEnv loads KEY=VALUE pairs from a local .env file without overriding already-set env vars.
func LoadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if k != "" && os.Getenv(k) == "" {
			_ = os.Setenv(k, v)
		}
	}
}
