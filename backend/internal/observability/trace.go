package observability

import (
	"context"
	"errors"
	"slices"
	"time"
)

const traceCallLimit = 200

// TraceSnapshot 只包含仍可查到的记录。父请求可能缺失，历史部分只保留慢请求与异常。
type TraceSnapshot struct {
	AsOf      time.Time       `json:"as_of"`
	Active    *InFlight       `json:"active,omitempty"`
	Request   *RequestRecord  `json:"request,omitempty"`
	Calls     []OutboundCall  `json:"calls"`
	Archive   []HTTPException `json:"archive"`
	Truncated bool            `json:"truncated"`
}

// Trace 按请求关联父请求与外呼，或单独查一次操作的所有尝试。
// 两种查法均只用精确 ID，不通过时间、客户端或业务对象猜测关联。
func (c *Collector) Trace(ctx context.Context, now time.Time, requestID, operationID string) (TraceSnapshot, error) {
	if (requestID == "") == (operationID == "") {
		return TraceSnapshot{}, errors.New("请指定唯一的请求或操作 ID")
	}
	if c.store == nil || c.store.db == nil {
		return TraceSnapshot{}, errors.New("监控数据库未初始化")
	}
	t := TraceSnapshot{AsOf: now.UTC(), Archive: []HTTPException{}}
	q := c.store.db.WithContext(ctx).Where("expires_ms > ?", now.UnixMilli())
	if requestID != "" {
		q = q.Where("request_id = ?", requestID)
		t.Active, t.Request = c.traceParent(requestID)
	} else {
		q = q.Where("operation_id = ? AND stream = ?", operationID, Outbound)
	}
	seen := make(map[string]bool)
	t.Calls, t.Truncated = c.traceCalls(requestID, operationID, seen)
	// 入站在前，始终为父请求留一行。归档主键就是事件 ID，读取 201 条外呼
	// 足以在与实时记录去重后判断是否超限。这里只查询已提交的归档。
	var archived []HTTPException
	if err := q.Order("stream ASC, finished_ms DESC, event_id DESC").Limit(traceCallLimit + 2).Find(&archived).Error; err != nil {
		return TraceSnapshot{}, err
	}
	for _, e := range archived {
		if e.Stream == Inbound {
			if t.Request == nil && t.Active == nil && e.EventID == requestID {
				t.Archive = append(t.Archive, e)
			}
			continue
		}
		if seen[e.EventID] {
			continue
		}
		if len(seen) == traceCallLimit {
			t.Truncated = true
			break
		}
		seen[e.EventID] = true
		t.Archive = append(t.Archive, e)
	}
	return t, nil
}

func (c *Collector) traceParent(requestID string) (*InFlight, *RequestRecord) {
	c.activeMu.Lock()
	active, ok := c.active[requestID]
	c.activeMu.Unlock()
	// 先查在途，再查已完成的请求。状态同时可见时优先展示完成结果。
	page := c.Requests(nil, 1, func(r *RequestRecord) bool { return r.RequestID == requestID })
	if len(page.Items) > 0 {
		page.Items[0].ClientTag = ""
		return nil, &page.Items[0]
	}
	if ok {
		active.ClientTag = ""
		return &active, nil
	}
	return nil, nil
}

func (c *Collector) traceCalls(requestID, operationID string, seen map[string]bool) ([]OutboundCall, bool) {
	// 分页读取无法区分恰好 200 条与更多匹配项。一次复制环形缓冲内的只读指针，
	// 在锁外从最新记录开始查到第 201 个不同的调用就停止。
	c.calls.mu.RLock()
	last := c.calls.last
	capacity := uint64(len(c.calls.items))
	calls := slices.Clone(c.calls.items[:min(last, capacity)])
	c.calls.mu.RUnlock()
	matches := []OutboundCall{}
	truncated := false
	for i := range calls {
		call := calls[(last-1-uint64(i))%capacity]
		if (requestID != "" && call.ParentRequestID != requestID) || (operationID != "" && call.OperationID != operationID) {
			continue
		}
		if seen[call.CallID] {
			continue
		}
		if len(matches) == traceCallLimit {
			truncated = true
			break
		}
		seen[call.CallID] = true
		matches = append(matches, *call)
	}
	slices.Reverse(matches)
	return matches, truncated
}
