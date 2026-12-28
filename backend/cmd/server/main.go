package main

import (
	"context"
	"errors"
	"log"
	"net"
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

	rootCtx, stopSignals := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stopSignals()

	// 停止调度与取消在途工作分开，避免收到信号时直接中断已计费的请求。
	workCtx, cancelWork := context.WithCancel(context.Background())
	defer cancelWork()
	type namedHTTPServer struct {
		name     string
		srv      *http.Server
		listener net.Listener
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

	// 全部端口绑定成功后再恢复队列，启动失败的实例不能领走任务。
	for i := range servers {
		listener, err := net.Listen("tcp", servers[i].srv.Addr)
		if err != nil {
			log.Fatalf("绑定 %s 服务端口失败: %v", servers[i].name, err)
		}
		servers[i].listener = listener
	}
	changesDone := srv.WatchChanges(rootCtx)
	schedulerDone := aiSvc.StartScheduler(rootCtx)
	var syncDone <-chan struct{}
	if !cfg.PureDataMode {
		syncDone = syncSvc.StartBackgroundLoop(workCtx)
	} else {
		log.Println("🛡️  [PureDataMode] 已开启纯数据中心模式：服务端 0 主动请求 B站，全部场次/雪碧图由油猴客户端直连拉取")
	}

	errCh := make(chan error, len(servers))
	for _, entry := range servers {
		entry := entry
		entry.srv.BaseContext = func(net.Listener) context.Context { return workCtx }
		go func() {
			if err := entry.srv.Serve(entry.listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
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

	stopSignals()
	syncSvc.StopBackgroundLoop()
	workersDone := aiSvc.StopDispatch()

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
	httpDone := make(chan struct{})
	go func() { wg.Wait(); close(httpDone) }()
	// 最后一秒只用于清理超时任务的持久化状态。
	drainCtx, stopDrain := context.WithTimeout(shutdownCtx, 14*time.Second)
	defer stopDrain()
	drained := waitForShutdown(drainCtx, 10*time.Second, func() {
		log.Println("[Shutdown] 等待超时，取消仍在执行的识别和同步任务")
		cancelWork()
		aiSvc.CancelWorkers()
	}, httpDone, schedulerDone, syncDone, workersDone, changesDone)
	if !drained {
		log.Println("[Shutdown] 仍有任务未退出，记录本进程的中断任务")
		for _, entry := range servers {
			_ = entry.srv.Close()
		}
		if err := service.InterruptUnfinishedTasks(shutdownCtx, aiSvc, syncSvc); err != nil {
			log.Printf("[Shutdown] 写入中断状态失败，将在租约到期后恢复: %v", err)
		}
		// 避免在仍有执行者写入时主动关闭底层连接池。
		if fatalErr != nil {
			log.Fatal(fatalErr)
		}
		return
	}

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

// 等待 HTTP、后台巡检和识别执行者，宽限期结束后给取消和写回留出时间。
func waitForShutdown(ctx context.Context, grace time.Duration, interrupt func(), tasks ...<-chan struct{}) bool {
	timer := time.NewTimer(grace)
	defer timer.Stop()
	for _, task := range tasks {
		if task == nil {
			continue
		}
		for task != nil {
			select {
			case <-task:
				task = nil
			case <-timer.C:
				interrupt()
			case <-ctx.Done():
				return false
			}
		}
	}
	return ctx.Err() == nil
}
