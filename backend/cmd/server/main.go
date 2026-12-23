package main

import (
	"bufio"
	"context"
	"log"
	"os"
	"strings"

	"biliup-clip/backend/internal/api"
	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/database"
	"biliup-clip/backend/internal/pkg/bilibili"
	"biliup-clip/backend/internal/pkg/steam"
	"biliup-clip/backend/internal/service"
)

func main() {
	loadDotEnv("../.env")
	loadDotEnv(".env")

	cfg := config.Load()

	db, err := database.Init(cfg)
	if err != nil {
		log.Fatalf("Failed to initialize database: %v", err)
	}

	// 恢复后台热配置的主播官方源与第三方录播源（若已保存则优先于环境变量默认值）
	api.LoadPersistedSourcesConfig(db, cfg)

	savedCookie := database.GetSetting(db, api.SettingKeyBiliCookie)
	initialCookie := cfg.BiliCookie
	if savedCookie != "" {
		initialCookie = savedCookie
		log.Println("🔐 [BiliAuth] 已从本地数据库恢复已保存的 B站登录 Cookie")
	}
	biliClient := bilibili.NewClient(initialCookie)
	steamClient := steam.NewClient()

	mediaCache, err := service.NewMediaCacheService(cfg.CacheDir, biliClient)
	if err != nil {
		log.Fatalf("Failed to initialize media cache: %v", err)
	}

	consensusSvc := service.NewConsensusService(db)
	syncSvc := service.NewStreamSyncService(cfg, db, biliClient, consensusSvc)
	aiSvc := service.NewAIAutoTagService(cfg, db, steamClient, mediaCache, consensusSvc)

	srv := api.NewServer(cfg, db, biliClient, steamClient, mediaCache, consensusSvc, syncSvc, aiSvc)
	aiSvc.ResumePendingQueue()

	if !cfg.PureDataMode {
		syncSvc.StartBackgroundLoop(context.Background())
	} else {
		log.Println("🛡️  [PureDataMode] 已开启纯数据中心模式：服务端 0 主动请求 B站，全部场次/雪碧图由油猴客户端直连拉取")
	}

	addr := ":" + cfg.Port
	adminPort := strings.TrimSpace(cfg.AdminPort)
	if adminPort != "" {
		bindHost := strings.TrimSpace(cfg.AdminBindHost)
		if bindHost == "" {
			bindHost = "127.0.0.1"
		}
		adminAddr := bindHost + ":" + adminPort
		log.Printf("🔒 [AdminIsolation] 管理后台已物理隔离至端口 http://%s （公网端口 %s 上 /admin 与 /api/v1/admin/* 全部返回 404）", adminAddr, addr)
		go func() {
			if err := srv.RouterWithMode(true).Run(adminAddr); err != nil {
				log.Fatalf("Local admin server exited: %v", err)
			}
		}()
		log.Printf("🚀 BiliUPVideoClip Public Backend listening on http://localhost%s (Target UP: %s [%d], AdminIsolated=true)", addr, cfg.TargetUPName, cfg.TargetUPMID)
		if err := srv.RouterWithMode(false).Run(addr); err != nil {
			log.Fatalf("Public server exited: %v", err)
		}
		return
	}

	log.Printf("🚀 BiliUPVideoClip Backend listening on http://localhost%s (Target UP: %s [%d], AutoSync: every %dm)", addr, cfg.TargetUPName, cfg.TargetUPMID, cfg.AutoSyncMinutes)
	if err := srv.Router().Run(addr); err != nil {
		log.Fatalf("Server exited: %v", err)
	}
}

// loadDotEnv 轻量读取本地 .env 文件，无需额外第三方依赖
func loadDotEnv(path string) {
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
