package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"biliup-clip/backend/internal/api"
	"biliup-clip/backend/internal/bootstrap"
	"biliup-clip/backend/internal/pkg/steam"
	"biliup-clip/backend/internal/service"
)

func main() {
	rt, err := bootstrap.InitRuntime(bootstrap.Options{
		DotEnvPaths: []string{"../.env", ".env"},
	})
	if err != nil {
		log.Fatalf("Failed to initialize runtime: %v", err)
	}
	cfg := rt.Config
	db := rt.DB
	biliClient := rt.BiliClient
	consensusSvc := rt.ConsensusSvc
	syncSvc := rt.SyncSvc
	if rt.CookieFromDB {
		log.Println("🔐 [BiliAuth] 已从本地数据库恢复已保存的 B站登录 Cookie")
	}

	steamClient := steam.NewClient()

	mediaCache, err := service.NewMediaCacheService(cfg.CacheDir, biliClient)
	if err != nil {
		log.Fatalf("Failed to initialize media cache: %v", err)
	}

	aiSvc := service.NewAIAutoTagService(cfg, db, steamClient, mediaCache, consensusSvc)

	srv := api.NewServer(cfg, db, biliClient, steamClient, mediaCache, consensusSvc, syncSvc, aiSvc)
	aiSvc.ResumePendingQueue()

	rootCtx, stopSignals := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stopSignals()

	if !cfg.PureDataMode {
		syncSvc.StartBackgroundLoop(rootCtx)
	} else {
		log.Println("🛡️  [PureDataMode] 已开启纯数据中心模式：服务端 0 主动请求 B站，全部场次/雪碧图由油猴客户端直连拉取")
	}

	type namedHTTPServer struct {
		name string
		srv  *http.Server
	}

	var servers []namedHTTPServer
	srcSnap := cfg.SnapshotRuntimeSources()
	addr := ":" + cfg.Port
	adminPort := strings.TrimSpace(cfg.AdminPort)
	if adminPort != "" {
		bindHost := strings.TrimSpace(cfg.AdminBindHost)
		if bindHost == "" {
			bindHost = "127.0.0.1"
		}
		adminAddr := bindHost + ":" + adminPort
		log.Printf("🔒 [AdminIsolation] 管理后台已物理隔离至端口 http://%s （公网端口 %s 上 /admin 与 /api/v1/admin/* 全部返回 404）", adminAddr, addr)
		log.Printf("🚀 BiliUPVideoClip Public Backend listening on http://localhost%s (Target UP: %s [%d], AdminIsolated=true)", addr, srcSnap.TargetUPName, srcSnap.TargetUPMID)
		servers = append(servers,
			namedHTTPServer{
				name: "admin",
				srv: &http.Server{
					Addr:              adminAddr,
					Handler:           srv.RouterWithMode(true),
					ReadHeaderTimeout: 10 * time.Second,
				},
			},
			namedHTTPServer{
				name: "public",
				srv: &http.Server{
					Addr:              addr,
					Handler:           srv.RouterWithMode(false),
					ReadHeaderTimeout: 10 * time.Second,
				},
			},
		)
	} else {
		log.Printf("🚀 BiliUPVideoClip Backend listening on http://localhost%s (Target UP: %s [%d], AutoSync: every %dm)", addr, srcSnap.TargetUPName, srcSnap.TargetUPMID, cfg.AutoSyncMinutes)
		servers = append(servers, namedHTTPServer{
			name: "main",
			srv: &http.Server{
				Addr:              addr,
				Handler:           srv.Router(),
				ReadHeaderTimeout: 10 * time.Second,
			},
		})
	}

	errCh := make(chan error, len(servers))
	for _, entry := range servers {
		entry := entry
		go func() {
			if err := entry.srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- errors.New(entry.name + " server exited: " + err.Error())
			}
		}()
	}

	var fatalErr error
	select {
	case <-rootCtx.Done():
		log.Println("🛑 [Shutdown] 收到退出信号，开始优雅停止服务...")
	case fatalErr = <-errCh:
		log.Printf("❌ [Shutdown] 服务异常退出，触发清理流程: %v", fatalErr)
	}

	// 停止信号监听并暂停 AI 队列新任务出队
	stopSignals()
	aiSvc.SetQueuePaused(true)

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	for _, entry := range servers {
		entry := entry
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := entry.srv.Shutdown(shutdownCtx); err != nil {
				log.Printf("⚠️  [Shutdown] %s HTTP 服务关闭异常: %v", entry.name, err)
			}
		}()
	}
	wg.Wait()

	if sqlDB, err := db.DB(); err == nil {
		if err := sqlDB.Close(); err != nil {
			log.Printf("⚠️  [Shutdown] 关闭数据库连接异常: %v", err)
		}
	}

	if fatalErr != nil {
		log.Fatal(fatalErr)
	}
	log.Println("👋 [Shutdown] 服务已安全退出")
}
