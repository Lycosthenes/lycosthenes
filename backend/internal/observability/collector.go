package observability

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

var errFlush = errors.New("监控汇总未写入")

const (
	requestCapacity = 5000
	callCapacity    = 2000
	activeCapacity  = 2048
)

type observation struct {
	request *RequestRecord
	call    *OutboundCall
}

// Collector 由两个监听端口共享。明细立即可见，汇总和异常交给单独的写入协程。
type Collector struct {
	bootID       string
	tagKey       [32]byte
	requests     ring[RequestRecord]
	calls        ring[OutboundCall]
	activeMu     sync.Mutex
	active       map[string]InFlight
	activeCounts map[Traffic]int

	store        *Store
	queue        chan observation
	lifecycle    sync.RWMutex
	running      bool
	closed       bool
	done         chan struct{}
	requestDrops atomic.Uint64
	callDrops    atomic.Uint64
	flushFailed  atomic.Bool
	proxyHealth  atomic.Pointer[ProxyHealth]
}

func NewCollector(db *gorm.DB) *Collector {
	c := &Collector{bootID: uuid.NewString(), active: make(map[string]InFlight), activeCounts: make(map[Traffic]int), done: make(chan struct{})}
	rand.Read(c.tagKey[:])
	c.requests.items = make([]*RequestRecord, requestCapacity)
	c.calls.items = make([]*OutboundCall, callCapacity)
	c.store = NewStore(db, c.bootID)
	if db != nil {
		c.queue = make(chan observation, 2048)
	}
	return c
}

func (c *Collector) BootID() string { return c.bootID }

// ClientTag 不落库。进程重启或 UTC 换日后同一客户端的展示标签也会变化。
func (c *Collector) ClientTag(id string, now time.Time) string {
	if len(id) < 8 || len(id) > 256 {
		return ""
	}
	mac := hmac.New(sha256.New, c.tagKey[:])
	mac.Write([]byte(now.UTC().Format("2006-01-02")))
	mac.Write([]byte(id))
	return hex.EncodeToString(mac.Sum(nil)[:8])
}

func (c *Collector) Begin(r InFlight) {
	c.activeMu.Lock()
	if len(c.active) < activeCapacity {
		c.active[r.RequestID] = r
	}
	c.activeCounts[r.Traffic]++
	c.activeCounts[""]++
	c.activeMu.Unlock()
}

func (c *Collector) Active(traffic Traffic, limit int) ([]InFlight, int) {
	c.activeMu.Lock()
	total := c.activeCounts[traffic]
	items := make([]InFlight, 0, min(total, len(c.active)))
	for _, r := range c.active {
		if traffic == "" || r.Traffic == traffic {
			items = append(items, r)
		}
	}
	c.activeMu.Unlock()
	slices.SortFunc(items, func(a, b InFlight) int { return a.StartedAt.Compare(b.StartedAt) })
	return items[:min(max(limit, 0), len(items))], total
}

func (c *Collector) Finish(r RequestRecord) {
	c.activeMu.Lock()
	delete(c.active, r.RequestID)
	c.activeCounts[r.Traffic]--
	c.activeCounts[""]--
	c.activeMu.Unlock()
	c.requests.append(&r, r.Traffic, time.Now())
	c.enqueue(observation{request: &r}, &c.requestDrops)
}

// HTTPMethod 只保留已知方法，其他值合并，避免把访客可控字符串放入统计主键。
func HTTPMethod(m string) string {
	// HTTP/1 请求方法可能与整行 URL 共用底层字符串，只返回固定常量。
	for _, known := range [...]string{"GET", "HEAD", "OPTIONS", "POST", "DELETE", "PUT", "PATCH", "CONNECT", "TRACE"} {
		if m == known {
			return known
		}
	}
	return "OTHER"
}

func (c *Collector) RecordCall(r OutboundCall) {
	if !ValidOperation(r.Provider, r.Operation) {
		c.callDrops.Add(1)
		return
	}
	r.Method = HTTPMethod(r.Method)
	c.calls.append(&r, r.Traffic, time.Now())
	c.enqueue(observation{call: &r}, &c.callDrops)
}

func (c *Collector) Requests(cursor *Cursor, limit int, match func(*RequestRecord) bool) Page[RequestRecord] {
	page := c.requests.read(c.bootID, Inbound, cursor, limit, match)
	page.DroppedTotal = c.requestDrops.Load()
	page.ProxyHealth = c.proxyHealth.Load()
	return page
}

func (c *Collector) Calls(cursor *Cursor, limit int, match func(*OutboundCall) bool) Page[OutboundCall] {
	page := c.calls.read(c.bootID, Outbound, cursor, limit, match)
	page.DroppedTotal = c.callDrops.Load()
	page.ProxyHealth = c.proxyHealth.Load()
	return page
}

func (c *Collector) Start() {
	c.lifecycle.Lock()
	defer c.lifecycle.Unlock()
	if c.queue == nil || c.running || c.closed {
		return
	}
	c.running = true
	go c.consume()
}

// Close 在停止接收新请求和后台任务之后、关闭数据库之前调用。
func (c *Collector) Close(ctx context.Context) error {
	c.lifecycle.Lock()
	if !c.running {
		c.lifecycle.Unlock()
		return nil
	}
	if !c.closed {
		c.closed = true
		close(c.queue)
	}
	c.lifecycle.Unlock()
	select {
	case <-c.done:
		if c.flushFailed.Load() {
			return errFlush
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Collector) Stop() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Close(ctx); err != nil {
		log.Printf("[monitor] 最后一次写入未完成: %v", err)
	}
}

func (c *Collector) enqueue(event observation, drops *atomic.Uint64) {
	c.lifecycle.RLock()
	defer c.lifecycle.RUnlock()
	if c.running && !c.closed {
		select {
		case c.queue <- event:
		default:
			drops.Add(1)
		}
	}
}

func (c *Collector) consume() {
	defer close(c.done)
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	flush := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		err := c.store.Flush(ctx, time.Now().UTC())
		wasFailing := c.flushFailed.Swap(err != nil)
		if err != nil && !wasFailing {
			log.Printf("[monitor] 汇总写入失败，将在下一周期重试 (%T)", err)
		}
	}
	for {
		select {
		case event, ok := <-c.queue:
			if !ok {
				flush()
				return
			}
			if event.request != nil {
				c.store.AddRequest(*event.request)
			} else {
				c.store.AddCall(*event.call)
			}
		case <-ticker.C:
			flush()
		}
	}
}

func (c *Collector) Exceptions(ctx context.Context, since time.Time, stream Stream, traffic Traffic, kind string, limit int) ([]HTTPException, error) {
	return c.store.Exceptions(ctx, since.UnixMilli(), stream, traffic, kind, limit)
}
