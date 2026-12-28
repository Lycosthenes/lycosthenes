package observability

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

func filterStream(q *gorm.DB, stream Stream, traffic Traffic) *gorm.DB {
	if stream != "" {
		q = q.Where("stream = ?", stream)
	}
	if traffic != "" {
		q = q.Where("traffic = ?", traffic)
	}
	return q
}

// Buckets 读取已提交且桶起点落在 [startUnix,endUnix) 的单一粒度数据。
// 保留分组维度，合并不同进程的统计值；返回值不带进程 ID 或本地快照版本。
func (s *Store) Buckets(ctx context.Context, startUnix, endUnix, periodSec int64, stream Stream, traffic Traffic) ([]HTTPBucket, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("监控数据库未初始化")
	}
	if periodSec != minuteSeconds && periodSec != hourSeconds || startUnix >= endUnix {
		return nil, errors.New("请求监控时间范围或粒度无效")
	}
	q := s.db.WithContext(ctx).Model(&HTTPBucket{}).
		Where("period_sec = ? AND start_unix >= ? AND start_unix < ?", periodSec, startUnix, endUnix)
	q = filterStream(q, stream, traffic)
	// 同一组的多个实例连续读取，避免同时保留所有进程的原始快照。
	rows, err := q.Order("start_unix, stream, traffic, method, operation, client, provider, boot_id").Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]HTTPBucket, 0)
	for rows.Next() {
		var row HTTPBucket
		if err := q.ScanRows(rows, &row); err != nil {
			return nil, err
		}
		if n := len(out); n > 0 && out[n-1].key() == row.key() {
			out[n-1].Merge(row)
			continue
		}
		if len(out) >= 65_536 {
			return nil, errors.New("请求监控查询结果过多，请缩短时间范围或使用小时粒度")
		}
		row.BootID = ""
		row.Revision = 0
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

type ExceptionFilter struct {
	Stream    Stream
	Traffic   Traffic
	Kind      string
	Method    string
	Operation string
	Provider  string
	Query     string
	Status    int // 1..5 表示状态码分类，100..599 表示精确状态码。
	BeforeMS  int64
	BeforeID  string
	Limit     int
}

type ExceptionPage struct {
	Items   []HTTPException `json:"items"`
	HasMore bool            `json:"has_more"`
}

// ExceptionPage 按上一页最后一条的完成时间和事件编号向前翻页，多取一条判定是否还有更早的记录。
func (c *Collector) ExceptionPage(ctx context.Context, since time.Time, f ExceptionFilter) (ExceptionPage, error) {
	return c.store.exceptionPage(ctx, since.UnixMilli(), f, 200)
}

// Exceptions 保留原有内部调用方的 500 条上限。
func (s *Store) Exceptions(ctx context.Context, sinceMS int64, stream Stream, traffic Traffic, kind string, limit int) ([]HTTPException, error) {
	page, err := s.exceptionPage(ctx, sinceMS, ExceptionFilter{Stream: stream, Traffic: traffic, Kind: kind, Limit: limit}, 500)
	return page.Items, err
}

// 清理任务可能尚未执行，读取时直接排除已过期的明细。慢且异常的事件可以命中两种筛选。
func (s *Store) exceptionPage(ctx context.Context, sinceMS int64, f ExceptionFilter, maxLimit int) (ExceptionPage, error) {
	if s == nil || s.db == nil {
		return ExceptionPage{}, errors.New("监控数据库未初始化")
	}
	q := s.db.WithContext(ctx).Where("finished_ms >= ? AND expires_ms > ?", sinceMS, time.Now().UnixMilli())
	q = filterStream(q, f.Stream, f.Traffic)
	switch f.Kind {
	case "slow":
		q = q.Where("slow = ?", true)
	case "error":
		q = q.Where("(status_code >= 400 OR status_code IS NULL OR error_kind <> '')")
	case "":
	default:
		return ExceptionPage{}, errors.New("请求异常类型无效")
	}
	if f.Method != "" {
		q = q.Where("method = ?", f.Method)
	}
	if f.Operation != "" {
		q = q.Where("operation = ?", f.Operation)
	}
	if f.Provider != "" {
		q = q.Where("provider = ?", f.Provider)
	}
	switch {
	case f.Status == 0:
	case f.Status >= 1 && f.Status <= 5:
		q = q.Where("status_code BETWEEN ? AND ?", f.Status*100, f.Status*100+99)
	case f.Status >= 100 && f.Status <= 599:
		q = q.Where("status_code = ?", f.Status)
	default:
		return ExceptionPage{}, errors.New("请求状态码无效")
	}
	if f.Query != "" {
		q = searchExceptions(q, f.Query)
	}
	if f.BeforeMS != 0 || f.BeforeID != "" {
		if f.BeforeMS <= 0 || f.BeforeID == "" {
			return ExceptionPage{}, errors.New("异常记录游标无效")
		}
		q = q.Where("(finished_ms, event_id) < (?, ?)", f.BeforeMS, f.BeforeID)
	}
	limit := min(f.Limit, maxLimit)
	if limit <= 0 {
		limit = 100
	}
	items := make([]HTTPException, 0)
	err := q.Order("finished_ms DESC, event_id DESC").Limit(limit + 1).Find(&items).Error
	if err != nil {
		return ExceptionPage{}, err
	}
	return ExceptionPage{Items: items[:min(len(items), limit)], HasMore: len(items) > limit}, nil
}

var escapeExceptionQuery = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_")

func searchExceptions(q *gorm.DB, query string) *gorm.DB {
	// 仅搜索已脱敏的列。文本查询按字面值匹配，业务编号按整数精确匹配。
	pattern := "%" + escapeExceptionQuery.Replace(strings.ToLower(query)) + "%"
	var conditions []string
	var args []any
	// HTTPException.BVID 在 v5 的表中按 GORM 默认命名存为 bv_id。
	for _, column := range []string{"operation", "provider", "error_kind", "event_id", "request_id", "operation_id", "bv_id"} {
		conditions = append(conditions, "LOWER("+column+") LIKE ? ESCAPE '!'")
		args = append(args, pattern)
	}
	if id, err := strconv.ParseUint(query, 10, 63); err == nil && id > 0 {
		conditions = append(conditions, "game_id = ?", "session_id = ?", "ai_job_id = ?", "sync_run_id = ?")
		args = append(args, id, id, id, id)
	}
	return q.Where("("+strings.Join(conditions, " OR ")+")", args...)
}
