package observability

// HTTPException 只保留慢请求或异常的字段投影。EventID 取 RequestID 或 CallID，
// 同一次事件同时慢且报错也只有一行。ClientTag 和自由文本不进入持久层。
type HTTPException struct {
	EventID       string     `gorm:"primaryKey;not null;size:36" json:"event_id"`
	FinishedMS    int64      `gorm:"not null;index:idx_http_exc_time" json:"finished_ms"`
	ExpiresMS     int64      `gorm:"not null;index:idx_http_exc_expiry" json:"expires_ms"`
	Stream        Stream     `gorm:"size:8;not null" json:"stream"`
	Traffic       Traffic    `gorm:"size:16;not null" json:"traffic"`
	Listener      Listener   `gorm:"size:8" json:"listener,omitempty"`
	Method        string     `gorm:"size:12;not null" json:"method"`
	Operation     string     `gorm:"size:160;not null" json:"operation"`
	Client        Client     `gorm:"size:16;not null" json:"client,omitempty"`
	Provider      Provider   `gorm:"size:16;not null" json:"provider,omitempty"`
	RequestID     string     `gorm:"size:36;index:idx_http_exc_request" json:"request_id,omitempty"`
	OperationID   string     `gorm:"size:36;index:idx_http_exc_operation" json:"operation_id,omitempty"`
	Attempt       int        `json:"attempt,omitempty"`
	AIJobID       *uint      `gorm:"index:idx_http_exc_ai" json:"ai_job_id,omitempty"`
	SyncRunID     *uint      `gorm:"index:idx_http_exc_sync" json:"sync_run_id,omitempty"`
	SessionID     *uint      `json:"session_id,omitempty"`
	GameID        *uint      `json:"game_id,omitempty"`
	BVID          string     `gorm:"size:32" json:"bvid,omitempty"`
	StatusCode    *int       `json:"status_code"`
	ErrorKind     ErrorKind  `gorm:"size:32;not null" json:"error_kind,omitempty"`
	Slow          bool       `gorm:"not null" json:"slow"`
	DurationUS    int64      `gorm:"not null" json:"duration_us"`
	ResponseBytes *int64     `json:"response_bytes"`
	ResponseCache CacheState `gorm:"size:8" json:"response_cache,omitempty"`
	SnapshotCache CacheState `gorm:"size:8" json:"snapshot_cache,omitempty"`
	QueryCount    *int       `json:"query_count"`
	QueryTotalUS  *int64     `json:"query_total_us"`
	SerializeUS   *int64     `json:"serialize_us"`
}

func (HTTPException) TableName() string { return "http_exceptions" }

// HTTPBucket 存每个进程对每个时间桶的累计快照，重试时覆盖同一主键。
// 入站 Operation 为路由模板，出站为注册操作名。无关的 Client 或 Provider 用空串。
// 维度不能包含实际路径、业务 ID、匿名标识或外部域名。
type HTTPBucket struct {
	PeriodSec int64    `gorm:"primaryKey;not null;autoIncrement:false;check:chk_http_period,period_sec IN (60,3600)"`
	StartUnix int64    `gorm:"primaryKey;not null;autoIncrement:false;index:idx_http_bucket_time"`
	BootID    string   `gorm:"primaryKey;not null;size:36"`
	Stream    Stream   `gorm:"primaryKey;not null;size:8"`
	Traffic   Traffic  `gorm:"primaryKey;not null;size:16"`
	Method    string   `gorm:"primaryKey;not null;size:12"`
	Operation string   `gorm:"primaryKey;not null;size:160"`
	Client    Client   `gorm:"primaryKey;not null;size:16"`
	Provider  Provider `gorm:"primaryKey;not null;size:16"`

	// 同一键内严格递增，用于阻止迟到的重试覆盖更新的累计值。
	Revision       int64            `gorm:"not null"`
	Count          int64            `gorm:"not null"`
	Status1xx      int64            `gorm:"column:status_1xx;not null"`
	Status2xx      int64            `gorm:"column:status_2xx;not null"`
	Status3xx      int64            `gorm:"column:status_3xx;not null"`
	Status4xx      int64            `gorm:"column:status_4xx;not null"`
	Status5xx      int64            `gorm:"column:status_5xx;not null"`
	NoResponse     int64            `gorm:"not null"`
	Failures       int64            `gorm:"not null"`
	Conflicts      int64            `gorm:"not null"`
	RateLimited    int64            `gorm:"not null"`
	Canceled       int64            `gorm:"not null"`
	Slow           int64            `gorm:"not null"`
	Retries        int64            `gorm:"not null"`
	ResponseBytes  int64            `gorm:"not null"`
	MeasuredSizes  int64            `gorm:"not null"`
	CacheHits      int64            `gorm:"not null"`
	CacheMisses    int64            `gorm:"not null"`
	SnapshotHits   int64            `gorm:"not null"`
	SnapshotMisses int64            `gorm:"not null"`
	TotalUS        int64            `gorm:"not null"`
	MaxUS          int64            `gorm:"not null"`
	Latency        LatencyHistogram `gorm:"column:latency_v1;serializer:json;type:text;not null"`
}

func (HTTPBucket) TableName() string { return "http_buckets" }
