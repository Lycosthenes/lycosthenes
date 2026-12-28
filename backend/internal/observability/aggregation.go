package observability

import "time"

const (
	minuteSeconds int64 = 60
	hourSeconds   int64 = 3600
	slowUS        int64 = 1_000_000

	slowRetention   = 7 * 24 * time.Hour
	errorRetention  = 30 * 24 * time.Hour
	minuteRetention = 7 * 24 * time.Hour
	hourRetention   = 90 * 24 * time.Hour
)

// 同一进程只写自己的累计快照，读取时按以下维度合并所有进程的数据。
type bucketKey struct {
	period, start     int64
	stream            Stream
	traffic           Traffic
	method, operation string
	client            Client
	provider          Provider
}

func (k bucketKey) bucket(bootID string) HTTPBucket {
	return HTTPBucket{
		PeriodSec: k.period, StartUnix: k.start, BootID: bootID, Stream: k.stream, Traffic: k.traffic,
		Method: k.method, Operation: k.operation, Client: k.client, Provider: k.provider,
	}
}

func (b *HTTPBucket) key() bucketKey {
	return bucketKey{b.PeriodSec, b.StartUnix, b.Stream, b.Traffic, b.Method, b.Operation, b.Client, b.Provider}
}

func statusNumber(code *int) int {
	if code == nil || *code < 100 || *code >= 600 {
		return 0
	}
	return *code
}

// observe 用同一条记录更新分钟和小时累计值。服务失败、冲突等与状态码独立统计。
func (b *HTTPBucket) observe(e *HTTPException) {
	b.Revision++
	b.Count++
	code := statusNumber(e.StatusCode)
	switch code / 100 {
	case 1:
		b.Status1xx++
	case 2:
		b.Status2xx++
	case 3:
		b.Status3xx++
	case 4:
		b.Status4xx++
	case 5:
		b.Status5xx++
	default:
		b.NoResponse++
	}
	if code >= 500 || e.ErrorKind == ErrorTimeout || e.ErrorKind == ErrorTransport || e.ErrorKind == ErrorProvider {
		b.Failures++
	}
	if code == 409 || e.ErrorKind == ErrorConflict {
		b.Conflicts++
	}
	if code == 429 || e.ErrorKind == ErrorRateLimit {
		b.RateLimited++
	}
	if e.ErrorKind == ErrorCanceled {
		b.Canceled++
	}
	if e.Slow {
		b.Slow++
	}
	if e.Attempt > 1 {
		b.Retries++
	}
	if e.ResponseBytes != nil && *e.ResponseBytes >= 0 {
		b.MeasuredSizes++
		b.ResponseBytes += *e.ResponseBytes
	}
	switch e.ResponseCache {
	case CacheHit:
		b.CacheHits++
	case CacheMiss:
		b.CacheMisses++
	}
	switch e.SnapshotCache {
	case CacheHit:
		b.SnapshotHits++
	case CacheMiss:
		b.SnapshotMisses++
	}
	b.TotalUS += e.DurationUS
	b.MaxUS = max(b.MaxUS, e.DurationUS)
	b.Latency.Observe(e.DurationUS)
}

// Merge 仅合并统计字段。百分位数在最终的直方图上计算，不能平均多个桶的百分位数。
func (b *HTTPBucket) Merge(other HTTPBucket) {
	b.Count += other.Count
	b.Status1xx += other.Status1xx
	b.Status2xx += other.Status2xx
	b.Status3xx += other.Status3xx
	b.Status4xx += other.Status4xx
	b.Status5xx += other.Status5xx
	b.NoResponse += other.NoResponse
	b.Failures += other.Failures
	b.Conflicts += other.Conflicts
	b.RateLimited += other.RateLimited
	b.Canceled += other.Canceled
	b.Slow += other.Slow
	b.Retries += other.Retries
	b.ResponseBytes += other.ResponseBytes
	b.MeasuredSizes += other.MeasuredSizes
	b.CacheHits += other.CacheHits
	b.CacheMisses += other.CacheMisses
	b.SnapshotHits += other.SnapshotHits
	b.SnapshotMisses += other.SnapshotMisses
	b.TotalUS += other.TotalUS
	b.MaxUS = max(b.MaxUS, other.MaxUS)
	b.Latency.Merge(other.Latency)
}

func idOrNil(id uint) *uint {
	if id == 0 {
		return nil
	}
	return &id
}

// AddRequest 与 AddCall 只接受采集器完成脱敏的事件。先做固定字段投影，避免持久化匿名标签和非必要参数。
func (s *Store) AddRequest(r RequestRecord) {
	e := HTTPException{
		EventID: r.RequestID, RequestID: r.RequestID, Stream: Inbound,
		Traffic: r.Traffic, Listener: r.Listener, Method: r.Method, Operation: r.Route, Client: r.Client,
		ResponseCache: r.ResponseCache, SnapshotCache: r.SnapshotCache, SerializeUS: r.SerializeUS,
	}
	if r.Target != nil {
		e.SessionID = idOrNil(r.Target.SessionID)
		e.GameID = idOrNil(r.Target.GameID)
		e.BVID = r.Target.BVID
	}
	if r.Database != nil {
		e.QueryCount = &r.Database.Count
		e.QueryTotalUS = &r.Database.TotalUS
	}
	s.add(e, r.Result)
}

func (s *Store) AddCall(c OutboundCall) {
	s.add(HTTPException{
		EventID: c.CallID, RequestID: c.ParentRequestID, Stream: Outbound, Traffic: c.Traffic,
		Method: c.Method, Operation: c.Operation, OperationID: c.OperationID, Provider: c.Provider,
		Attempt: c.Attempt, AIJobID: idOrNil(c.AIJobID), SyncRunID: idOrNil(c.SyncRunID),
	}, c.Result)
}
