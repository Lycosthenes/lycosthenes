package observability

import (
	"context"
	"sync/atomic"
	"time"
)

// CallSink 通过请求和后台任务的 context 传递，避免使用全局 HTTP 客户端或全局队列。
type CallSink interface {
	RecordCall(OutboundCall)
}

type sinkKey struct{}
type requestKey struct{}

func WithSink(ctx context.Context, sink CallSink) context.Context {
	if sink == nil {
		return ctx
	}
	return context.WithValue(ctx, sinkKey{}, sink)
}

func SinkFromContext(ctx context.Context) CallSink {
	sink, _ := ctx.Value(sinkKey{}).(CallSink)
	return sink
}

type Trace struct {
	id      string
	traffic Traffic
	queries atomic.Int64
	queryNS atomic.Int64
}

func WithRequest(ctx context.Context, id string, traffic Traffic) (context.Context, *Trace) {
	t := &Trace{id: id, traffic: traffic}
	return context.WithValue(ctx, requestKey{}, t), t
}

func RequestFromContext(ctx context.Context) (string, Traffic) {
	t, _ := ctx.Value(requestKey{}).(*Trace)
	if t == nil {
		return "", TrafficBackground
	}
	return t.id, t.traffic
}

// RecordQuery 只计入传递了该请求上下文的查询，允许并行查询。
func RecordQuery(ctx context.Context, d time.Duration) {
	if t, _ := ctx.Value(requestKey{}).(*Trace); t != nil {
		t.queryNS.Add(int64(d))
		t.queries.Add(1)
	}
}

func (t *Trace) Queries() *QueryCost {
	return &QueryCost{Count: int(t.queries.Load()), TotalUS: t.queryNS.Load() / int64(time.Microsecond)}
}
