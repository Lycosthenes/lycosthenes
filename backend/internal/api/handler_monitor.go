package api

import (
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"biliup-clip/backend/internal/observability"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// 实时流按进程和入队序号翻页，历史留档按完成时间和事件 ID 翻页。
type monitorFilter struct {
	hideAuto        bool
	traffic         observability.Traffic
	stream          observability.Stream
	window          time.Duration
	limit           int
	cursor          *observability.Cursor
	beforeMS        int64
	beforeID        string
	method, kind, q string
	operation       string
	provider        observability.Provider
	status          int
}

func monitorUUID(value string) (string, bool) {
	if len(value) != 36 {
		return "", false
	}
	id, err := uuid.Parse(value)
	if err != nil || id.Version() != 4 || id.Variant() != uuid.RFC4122 {
		return "", false
	}
	return id.String(), true
}

func monitorWindow(value string) (time.Duration, bool) {
	switch value {
	case "5m":
		return 5 * time.Minute, true
	case "1h":
		return time.Hour, true
	case "24h":
		return 24 * time.Hour, true
	case "7d":
		return 7 * 24 * time.Hour, true
	}
	return 0, false
}

func parseMonitorFilter(c *gin.Context, endpoint string) (monitorFilter, bool) {
	var f monitorFilter
	trafficDefault := "viewer"
	if endpoint == "calls" || endpoint == "exceptions" {
		trafficDefault = "all"
	}
	switch t := observability.Traffic(c.DefaultQuery("traffic", trafficDefault)); t {
	case "all":
	case observability.TrafficTelemetry, observability.TrafficViewer, observability.TrafficAdmin, observability.TrafficBackground,
		observability.TrafficAsset, observability.TrafficHealth, observability.TrafficUnmatched, observability.TrafficPreflight:
		f.traffic = t
	default:
		return f, false
	}
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "100"))
	if err != nil || limit < 1 || limit > 200 {
		return f, false
	}
	f.limit = limit
	f.hideAuto = c.Query("hide_auto") == "1"
	if endpoint == "active" {
		return f, true
	}
	f.kind = c.Query("kind")
	switch f.kind {
	case "", "slow", "error":
	case "write":
		if endpoint == "exceptions" {
			return f, false
		}
	default:
		return f, false
	}
	if endpoint == "overview" || endpoint == "exceptions" {
		var ok bool
		window := c.DefaultQuery("range", "1h")
		if endpoint == "exceptions" && window == "30d" {
			f.window = 30 * 24 * time.Hour
		} else if f.window, ok = monitorWindow(window); !ok {
			return f, false
		}
		if endpoint == "overview" {
			f.stream = observability.Inbound
		}
		switch v := observability.Stream(c.DefaultQuery("stream", string(f.stream))); v {
		case observability.Inbound, observability.Outbound:
			f.stream = v
		case "", "all":
			if endpoint != "exceptions" {
				return f, false
			}
		default:
			return f, false
		}
		if endpoint == "overview" {
			return f, true
		}
		before, hasMS := c.GetQuery("before_ms")
		event, hasID := c.GetQuery("before_id")
		if hasMS || hasID {
			f.beforeMS, err = strconv.ParseInt(before, 10, 64)
			f.beforeID, ok = monitorUUID(event)
			if err != nil || f.beforeMS <= 0 || !ok {
				return f, false
			}
		}
	} else {
		f.stream = observability.Inbound
		if endpoint == "calls" {
			f.stream = observability.Outbound
		}
		boot, hasBoot := c.GetQuery("boot_id")
		seq, hasSeq := c.GetQuery("sequence")
		if hasBoot || hasSeq {
			n, err := strconv.ParseUint(seq, 10, 64)
			if err != nil || len(boot) == 0 || len(boot) > 64 || len(seq) > 20 {
				return f, false
			}
			stream := observability.Stream(c.DefaultQuery("stream", string(f.stream)))
			if stream != observability.Inbound && stream != observability.Outbound {
				return f, false
			}
			f.cursor = &observability.Cursor{BootID: boot, Stream: stream, Sequence: n}
		}
	}
	f.operation = c.Query("operation")
	f.provider = observability.Provider(c.Query("provider"))
	if len(f.operation) > 160 || !utf8.ValidString(f.operation) || strings.ContainsRune(f.operation, 0) ||
		(f.provider != "" && (f.stream == observability.Inbound || !observability.ValidOperation(f.provider, f.operation))) {
		return f, false
	}
	q := c.Query("q")
	if len(q) > 512 || !utf8.ValidString(q) || strings.ContainsRune(q, 0) || utf8.RuneCountInString(q) > 128 {
		return f, false
	}
	f.q = strings.ToLower(strings.TrimSpace(q))
	f.method = strings.ToUpper(c.Query("method"))
	if f.method != "" && observability.HTTPMethod(f.method) != f.method {
		return f, false
	}
	switch v := strings.ToLower(c.Query("status")); v {
	case "":
	case "1xx", "2xx", "3xx", "4xx", "5xx":
		f.status = int(v[0] - '0')
	default:
		n, err := strconv.Atoi(v)
		if err != nil || len(v) != 3 || n < 100 || n > 599 {
			return f, false
		}
		f.status = n
	}
	return f, true
}

func (f *monitorFilter) matches(t observability.Traffic, method string, result observability.Result) bool {
	if f.traffic != "" && f.traffic != t || f.method != "" && f.method != method {
		return false
	}
	code := 0
	if result.StatusCode != nil {
		code = *result.StatusCode
	}
	if f.status != 0 && f.status != code && f.status != code/100 {
		return false
	}
	switch f.kind {
	case "slow":
		return result.IsSlow()
	case "error":
		return code == 0 || code >= 400 || result.ErrorKind != ""
	case "write":
		return isWriteMethod(method)
	}
	return true
}

func (f *monitorFilter) contains(values ...string) bool {
	for _, v := range values {
		if strings.Contains(strings.ToLower(v), f.q) {
			return true
		}
	}
	return false
}

func (f *monitorFilter) matchID(id uint) bool {
	return id != 0 && strings.Contains(strconv.FormatUint(uint64(id), 10), f.q)
}

func (f *monitorFilter) request(r *observability.RequestRecord) bool {
	if f.hideAuto && r.Purpose != "" {
		return false
	}
	if !f.matches(r.Traffic, r.Method, r.Result) || (f.operation != "" && r.Route != f.operation) {
		return false
	}
	if f.q == "" || f.contains(r.RequestID, r.Route, r.ClientTag, string(r.Client), string(r.Device), string(r.ErrorKind), string(r.Listener)) {
		return true
	}
	t := r.Target
	return t != nil && (f.contains(t.BVID) || f.matchID(t.SessionID) || f.matchID(t.GameID))
}

func (f *monitorFilter) call(r *observability.OutboundCall) bool {
	if (f.operation != "" && r.Operation != f.operation) || (f.provider != "" && r.Provider != f.provider) {
		return false
	}
	return f.matches(r.Traffic, r.Method, r.Result) && (f.q == "" ||
		f.contains(r.CallID, r.OperationID, r.ParentRequestID, r.Operation, string(r.Provider), string(r.ErrorKind)) ||
		f.matchID(r.AIJobID) || f.matchID(r.SyncRunID))
}

func (s *Server) registerMonitoring(admin *gin.RouterGroup) {
	if s.monitor == nil {
		return
	}
	admin.GET("/monitor/visits", s.handleVisitOverview)
	admin.GET("/monitor/visits/:section", s.handleVisitDetails)
	admin.GET("/monitor/trace", s.handleMonitorTrace)
	for _, endpoint := range []string{"requests", "calls", "active", "exceptions", "overview"} {
		admin.GET("/monitor/"+endpoint, func(c *gin.Context) {
			f, ok := parseMonitorFilter(c, endpoint)
			if !ok {
				c.JSON(http.StatusBadRequest, gin.H{"error": "无效的监控筛选条件或游标"})
				return
			}
			ctx := c.Request.Context()
			switch endpoint {
			case "requests":
				page := s.monitor.Requests(f.cursor, f.limit, f.request)
				if !queryFailed(c, s.requestNames(c, page.Items)) {
					c.JSON(http.StatusOK, page)
				}
			case "calls":
				c.JSON(http.StatusOK, s.monitor.Calls(f.cursor, f.limit, f.call))
			case "active":
				items, total := s.monitor.Active(f.traffic, f.limit)
				c.JSON(http.StatusOK, gin.H{"items": items, "total": total})
			case "exceptions":
				page, err := s.monitor.ExceptionPage(ctx, time.Now().Add(-f.window), observability.ExceptionFilter{
					Stream: f.stream, Traffic: f.traffic, Kind: f.kind, Method: f.method, Operation: f.operation,
					Provider: string(f.provider), Query: f.q, Status: f.status, Limit: f.limit,
					BeforeMS: f.beforeMS, BeforeID: f.beforeID,
				})
				if !queryFailed(c, err) {
					c.JSON(http.StatusOK, page)
				}
			case "overview":
				stats, err := s.monitor.Overview(ctx, time.Now(), f.window, f.stream, f.traffic)
				if !queryFailed(c, err) {
					c.JSON(http.StatusOK, stats)
				}
			}
		})
	}
}

func (s *Server) handleMonitorTrace(c *gin.Context) {
	query := c.Request.URL.Query()
	requestID, byRequest := monitorUUID(query.Get("request_id"))
	operationID, byOperation := monitorUUID(query.Get("operation_id"))
	if len(query) != 1 || len(query["request_id"])+len(query["operation_id"]) != 1 || byRequest == byOperation {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请提供一个有效的请求 ID 或操作 ID"})
		return
	}
	trace, err := s.monitor.Trace(c.Request.Context(), time.Now(), requestID, operationID)
	if !queryFailed(c, err) {
		c.JSON(http.StatusOK, trace)
	}
}

// 仅在管理员读取时对当前页批量查名，不修改采集器与追踪记录共享的 Target。
func (s *Server) requestNames(c *gin.Context, items []observability.RequestRecord) error {
	games, sessions := map[uint]string{}, map[uint]string{}
	for _, r := range items {
		if t := r.Target; t != nil {
			if t.GameID > 0 {
				games[t.GameID] = ""
			}
			if t.SessionID > 0 {
				sessions[t.SessionID] = ""
			}
		}
	}
	for _, group := range []struct {
		table, column string
		names         map[uint]string
	}{{"games", "name", games}, {"stream_sessions", "title", sessions}} {
		if len(group.names) == 0 {
			continue
		}
		ids := make([]uint, 0, len(group.names))
		for id := range group.names {
			ids = append(ids, id)
		}
		var rows []struct {
			ID   uint
			Name string
		}
		if err := s.db.WithContext(c.Request.Context()).Table(group.table).Select("id,"+group.column+" AS name").Where("id IN ?", ids).Scan(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			group.names[row.ID] = row.Name
		}
	}
	for i, r := range items {
		if t := r.Target; t != nil {
			if t.GameID != 0 {
				items[i].TargetName = games[t.GameID]
			} else {
				items[i].TargetName = sessions[t.SessionID]
			}
		}
	}
	return nil
}
