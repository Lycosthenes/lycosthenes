// Package observability 采集脱敏的服务端请求、外呼和历史统计。
package observability

import "time"

// 流量用途、监听入口和客户端来源分别记录。专用管理端口的业务请求归入管理流量。
type Traffic string
type Listener string
type Client string
type Provider string
type CacheState string
type Device string
type ErrorKind string

const (
	TrafficViewer     Traffic = "viewer"
	TrafficTelemetry  Traffic = "telemetry"
	TrafficAdmin      Traffic = "admin"
	TrafficHealth     Traffic = "health"
	TrafficAsset      Traffic = "asset"
	TrafficPreflight  Traffic = "preflight"
	TrafficUnmatched  Traffic = "unmatched"
	TrafficBackground Traffic = "background"

	ListenerPublic Listener = "public"
	ListenerAdmin  Listener = "admin"
	ListenerShared Listener = "shared"

	ClientWeb        Client = "web"
	ClientUserscript Client = "userscript"
	ClientAdmin      Client = "admin"
	ClientUnknown    Client = "unknown"

	DeviceDesktop Device = "desktop"
	DeviceMobile  Device = "mobile"

	ProviderBilibili Provider = "bilibili"
	ProviderSteam    Provider = "steam"
	ProviderAI       Provider = "ai"
	ProviderCDN      Provider = "cdn"
	ProviderNotify   Provider = "notify"

	CacheHit     CacheState = "hit"
	CacheMiss    CacheState = "miss"
	CacheBypass  CacheState = "bypass"
	CacheUnknown CacheState = "unknown"

	// 分类只用于定位原因，与 HTTP 状态码和是否计入服务失败分开记录。
	ErrorInvalid   ErrorKind = "invalid"
	ErrorConflict  ErrorKind = "conflict"
	ErrorRateLimit ErrorKind = "rate_limit"
	ErrorCanceled  ErrorKind = "canceled"
	ErrorTimeout   ErrorKind = "timeout"
	ErrorTransport ErrorKind = "transport"
	ErrorProvider  ErrorKind = "provider"
	ErrorStorage   ErrorKind = "storage"
	ErrorInternal  ErrorKind = "internal"
	ErrorOther     ErrorKind = "other"
)

// RequestTarget 只接收业务处理器已校验的字段。批量 BV 查询只记录数量。
type RequestTarget struct {
	SessionID uint   `json:"session_id,omitempty"`
	GameID    uint   `json:"game_id,omitempty"`
	BVID      string `json:"bvid,omitempty"`
	Page      int    `json:"page,omitempty"`
	PageSize  int    `json:"page_size,omitempty"`
	BatchSize *int   `json:"batch_size,omitempty"`
}

// InFlight 在开始时生成 request_id。Route 只允许路由模板或固定的 unmatched。
// ClientTag 仅在进程内短期关联，不能使用原始身份或已有的贡献者 ID。
type InFlight struct {
	Purpose   string    `json:"purpose,omitempty"`
	RequestID string    `json:"request_id"`
	StartedAt time.Time `json:"started_at"`
	Listener  Listener  `json:"listener"`
	Traffic   Traffic   `json:"traffic"`
	Method    string    `json:"method"`
	Route     string    `json:"route"`
	Client    Client    `json:"client"`
	Device    Device    `json:"device,omitempty"`
	ClientTag string    `json:"client_tag,omitempty"`
}

// Result 使用单调时钟测量耗时。无 HTTP 响应、字节数未知分别用 null 表示。
// ErrorKind 为固定分类码，禁止放入驱动错误、上游响应或堆栈。
type Result struct {
	FinishedAt    time.Time `json:"finished_at"`
	DurationUS    int64     `json:"duration_us"`
	StatusCode    *int      `json:"status_code"`
	ResponseBytes *int64    `json:"response_bytes"`
	ErrorKind     ErrorKind `json:"error_kind,omitempty"`
}

func (r Result) IsSlow() bool { return r.DurationUS >= slowUS }

type QueryCost struct {
	Count   int   `json:"count"`
	TotalUS int64 `json:"total_us"`
}

// RequestRecord 在请求完成后入队。未采集的分项为 null，有计时但未查询时 count 为 0。
type RequestRecord struct {
	TargetName string `json:"target_name,omitempty"`
	InFlight
	Result
	Target        *RequestTarget `json:"target,omitempty"`
	ResponseCache CacheState     `json:"response_cache"`
	SnapshotCache CacheState     `json:"snapshot_cache"`
	Database      *QueryCost     `json:"database"`
	SerializeUS   *int64         `json:"serialize_us"`
}

// OutboundCall 表示一次实际发出的尝试。重试共用 OperationID，每次有独立 CallID。
// 后台任务可没有父请求。任务 ID 对应 AIAnalysisJob.ID 和 SyncTaskRun.ID。
type OutboundCall struct {
	CallID          string    `json:"call_id"`
	OperationID     string    `json:"operation_id"`
	Attempt         int       `json:"attempt"`
	ParentRequestID string    `json:"parent_request_id,omitempty"`
	AIJobID         uint      `json:"ai_job_id,omitempty"`
	SyncRunID       uint      `json:"sync_run_id,omitempty"`
	StartedAt       time.Time `json:"started_at"`
	Traffic         Traffic   `json:"traffic"`
	Provider        Provider  `json:"provider"`
	Method          string    `json:"method"`
	Operation       string    `json:"operation"` // 注册的操作名，如 video_view，禁止使用 URL
	Result
}

type Stream string

const (
	Inbound  Stream = "inbound"
	Outbound Stream = "outbound"
)

// Cursor 按完成入队顺序推进。序号用十进制字符串传输，避免 JavaScript 丢失整数精度。
type Cursor struct {
	BootID   string `json:"boot_id"`
	Stream   Stream `json:"stream"`
	Sequence uint64 `json:"sequence,string"`
}

// Page 的游标指向已扫描位置，筛选后即使没有匹配项也要推进。
// Reset 表示旧游标作废。Overwritten 是读取前已被环形缓冲覆盖的条数。
// DroppedTotal 是本次启动后该流因采集过载主动丢弃的累计数。
type Page[T RequestRecord | OutboundCall] struct {
	ProxyHealth  *ProxyHealth `json:"proxy_health,omitempty"`
	Items        []T          `json:"items"`
	NextCursor   Cursor       `json:"next_cursor"`
	HasMore      bool         `json:"has_more"`
	Reset        bool         `json:"reset"`
	Overwritten  uint64       `json:"overwritten"`
	DroppedTotal uint64       `json:"dropped_total"`
}
