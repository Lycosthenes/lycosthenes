package api

import (
	"context"
	"slices"
	"sync"
	"time"

	"biliup-clip/backend/internal/database"
	"biliup-clip/backend/internal/service"
	"github.com/gin-gonic/gin"
)

// 每类保留最近 256 个场次请求，采样路径只覆盖一个槽位。管理员读取时才排序。
type requestTimes struct {
	mu          sync.Mutex
	values      [256]time.Duration
	next, count int
}

func (r *requestTimes) record(d time.Duration) {
	r.mu.Lock()
	r.values[r.next] = d
	r.next = (r.next + 1) % len(r.values)
	r.count = min(r.count+1, len(r.values))
	r.mu.Unlock()
}

type latencyStats struct {
	Samples int      `json:"samples"`
	P95MS   *float64 `json:"p95_ms"`
}

func (r *requestTimes) stats() latencyStats {
	r.mu.Lock()
	values := slices.Clone(r.values[:r.count])
	r.mu.Unlock()
	if len(values) == 0 {
		return latencyStats{}
	}
	slices.Sort(values)
	p95 := float64(values[(95*len(values)-1)/100]) / float64(time.Millisecond)
	return latencyStats{Samples: len(values), P95MS: &p95}
}

func (s *Server) diagnostics(ctx context.Context) (gin.H, error) {
	tasks, err := s.recentTasks.get(func() (*service.RecentTasks, error) {
		return service.LoadRecentTasks(s.db.WithContext(ctx), time.Now())
	})
	if err != nil {
		return nil, err
	}
	pool, err := s.db.DB()
	if err != nil {
		return nil, err
	}
	st := pool.Stats()
	return gin.H{
		"tasks_24h": tasks, "cache": s.CacheStats(),
		"sessions_hit": s.sessionHits.stats(), "sessions_miss": s.sessionMisses.stats(),
		"queries":   database.QueryStats(s.db),
		"db_driver": s.db.Dialector.Name(),
		"pool":      gin.H{"in_use": st.InUse, "idle": st.Idle, "wait_count": st.WaitCount, "wait_ms": st.WaitDuration.Milliseconds()},
	}, nil
}
