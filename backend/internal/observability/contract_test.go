package observability

import (
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

func TestRequestPageWireFormat(t *testing.T) {
	start := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	code := 204
	page := Page[RequestRecord]{
		Items: []RequestRecord{{
			InFlight:      InFlight{RequestID: "example", StartedAt: start, Route: "/api/v1/sessions/:id", Method: "GET", Traffic: TrafficViewer, Client: ClientUnknown, Listener: ListenerPublic},
			Result:        Result{FinishedAt: start.Add(25 * time.Microsecond), DurationUS: 25, StatusCode: &code, ResponseBytes: new(int64)},
			ResponseCache: CacheBypass, SnapshotCache: CacheUnknown,
		}},
		NextCursor: Cursor{BootID: "boot-1", Stream: Inbound, Sequence: math.MaxUint64},
	}
	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"sequence":"18446744073709551615"`, `"response_bytes":0`, `"status_code":204`, `"database":null`, `"serialize_us":null`, `"route":"/api/v1/sessions/:id"`} {
		if !strings.Contains(string(raw), field) {
			t.Fatalf("missing %s in %s", field, raw)
		}
	}
	var got Page[RequestRecord]
	if err := json.Unmarshal(raw, &got); err != nil || got.NextCursor != page.NextCursor {
		t.Fatalf("lost cursor: %+v %v", got, err)
	}
}

func TestLatencyHistogramMerge(t *testing.T) {
	var fast, slow LatencyHistogram
	if _, ok := fast.PercentileUS(95, 0); ok {
		t.Fatal("empty histogram has a percentile")
	}
	for range 99 {
		fast.Observe(500)
	}
	slow.Observe(61_000_000)
	fast.Merge(slow)
	for p, want := range map[int]int64{50: 500, 95: 500, 99: 500, 100: 61_000_000} {
		if got, ok := fast.PercentileUS(p, 61_000_000); !ok || got != want {
			t.Fatalf("P%d = %d, want %d", p, got, want)
		}
	}
	var exact LatencyHistogram
	exact.Observe(0)
	if n, ok := exact.PercentileUS(95, 0); !ok || n != 0 {
		t.Fatal("zero latency lost")
	}
}

func TestStorageContract(t *testing.T) {
	// 独立验证监控表的主键、序列化和更新行为。
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&HTTPBucket{}, &HTTPException{}); err != nil {
		t.Fatal(err)
	}
	row := HTTPBucket{
		PeriodSec: 60, StartUnix: 1_800_000_000, BootID: "boot-a", Stream: Inbound, Traffic: TrafficViewer,
		Method: "GET", Operation: "/api/v1/sessions/:id", Client: ClientWeb, Revision: 1,
		Count: 1, Status2xx: 1, TotalUS: 15_500, MaxUS: 15_500, CacheMisses: 1,
	}
	row.Latency.Observe(row.TotalUS)
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	var got HTTPBucket
	if err := db.Take(&got).Error; err != nil || got != row {
		t.Fatalf("roundtrip: %+v %v", got, err)
	}
	if err := db.Create(&row).Error; err == nil {
		t.Fatal("duplicate bucket key accepted")
	}
	// 按累计快照发布。同一快照重发、较早快照迟到均不能让计数重复或倒退。
	newer := row
	newer.Revision++
	newer.Count++
	newer.Status2xx++
	newer.CacheHits++
	newer.TotalUS += 800
	newer.Latency.Observe(800)
	for _, snapshot := range []HTTPBucket{newer, newer, row} {
		err := db.Clauses(clause.OnConflict{
			UpdateAll: true,
			Where:     clause.Where{Exprs: []clause.Expression{gorm.Expr("excluded.revision > http_buckets.revision")}},
		}).Create(&snapshot).Error
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Take(&got).Error; err != nil || got != newer {
		t.Fatalf("snapshot changed after retry: %+v %v", got, err)
	}
	for _, modify := range []func(*HTTPBucket){
		func(b *HTTPBucket) { b.BootID = "boot-b" },
		func(b *HTTPBucket) { b.Client = ClientUserscript },
		func(b *HTTPBucket) { b.PeriodSec = 3600 },
	} {
		other := row
		modify(&other)
		if err := db.Create(&other).Error; err != nil {
			t.Fatal(err)
		}
	}
	row.PeriodSec = 42
	if err := db.Create(&row).Error; err == nil {
		t.Fatal("unexpected bucket width")
	}
	sample := HTTPException{EventID: "try-1", Stream: Outbound, Traffic: TrafficBackground, Provider: ProviderAI,
		Operation: "analyze", Method: "POST", OperationID: "op-1", Attempt: 1, DurationUS: 2_000_000, Slow: true,
		ErrorKind: ErrorTimeout, FinishedMS: 1_800_000_000_000, ExpiresMS: 1_802_592_000_000}
	if err := db.Create(&sample).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&sample).Error; err == nil {
		t.Fatal("slow failure stored twice")
	}
	var saved HTTPException
	if err := db.Take(&saved).Error; err != nil || saved != sample {
		t.Fatalf("missing status and size should stay null: %+v %v", saved, err)
	}
	for _, column := range []string{"client_tag", "ip", "user_id", "private_user_id", "headers", "body", "url", "query", "sql", "error_msg"} {
		for _, table := range []any{&HTTPException{}, &HTTPBucket{}} {
			if db.Migrator().HasColumn(table, column) {
				t.Fatalf("unexpected persistent column %T.%s", table, column)
			}
		}
	}
}

func TestDocumentedPageMatchesContract(t *testing.T) {
	data, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, example, ok := strings.Cut(string(data), "```json\n")
	if !ok {
		t.Fatal("missing request example")
	}
	example, _, ok = strings.Cut(example, "\n```")
	if !ok {
		t.Fatal("unfinished request example")
	}
	var page Page[RequestRecord]
	decoder := json.NewDecoder(strings.NewReader(example))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.NextCursor.Stream != Inbound || page.NextCursor.Sequence == 0 {
		t.Fatal("invalid page")
	}
	r := page.Items[0]
	if r.FinishedAt.Sub(r.StartedAt).Microseconds() != r.DurationUS || r.Database == nil || r.Database.Count != 0 || r.SerializeUS != nil {
		t.Fatal("example timings do not match the data contract")
	}
}
