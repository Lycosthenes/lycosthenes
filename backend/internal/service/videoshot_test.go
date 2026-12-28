package service

import (
	"context"
	"errors"
	"testing"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/pkg/bilibili"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func videoshotFixture(t *testing.T) (*VideoshotLoader, model.VideoPart) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.AutoMigrate(&model.VideoPart{}); err != nil {
		t.Fatal(err)
	}
	part := model.VideoPart{BVID: "BVtest", CID: 101}
	if err := db.Create(&part).Error; err != nil {
		t.Fatal(err)
	}
	loader := NewVideoshotLoader(db, nil, false)
	loader.fetch = func(context.Context, string, int64) (*bilibili.VideoshotData, error) {
		return testVideoshot("https://i.hdslb.com/upstream.jpg"), nil
	}
	return loader, part
}

func testVideoshot(url string) *bilibili.VideoshotData {
	return &bilibili.VideoshotData{
		ImgXLen: 10, ImgYLen: 10, ImgXSize: 160, ImgYSize: 90,
		Images: []string{url}, Index: []int{0, 10},
	}
}

func TestVideoshotPureModeAndCancellationNeverFetch(t *testing.T) {
	loader := NewVideoshotLoader(nil, nil, true)
	loader.fetch = func(context.Context, string, int64) (*bilibili.VideoshotData, error) {
		t.Fatal("unexpected upstream request")
		return nil, nil
	}
	part := &model.VideoPart{ID: 1, CID: 101, BVID: "BVtest"}
	for _, raw := range []string{"", "broken", `{"image":[]}`} {
		part.VideoshotJSON = raw
		if shot, err := loader.Load(t.Context(), part); err == nil || shot != nil {
			t.Fatalf("expected pure-mode miss for %q, got %+v, %v", raw, shot, err)
		}
		if written, err := loader.Warm(t.Context(), part); err == nil || written {
			t.Fatalf("unexpected warm: %v, %v", written, err)
		}
	}
	part.VideoshotJSON = `{"image":["https://i.hdslb.com/legacy.jpg"],"index":[0]}`
	shot, err := loader.Load(t.Context(), part)
	if err != nil || shot.ImgXLen != 10 || shot.ImgYLen != 10 {
		t.Fatalf("legacy cache: %+v, %v", shot, err)
	}
	loader.pureDataMode = false
	part.VideoshotJSON = ""
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := loader.Load(ctx, part); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestVideoshotWarmRepairsInvalidAndNullOnce(t *testing.T) {
	for _, raw := range []any{nil, "broken"} {
		loader, part := videoshotFixture(t)
		if err := loader.db.Model(&part).Update("videoshot_json", raw).Error; err != nil {
			t.Fatal(err)
		}
		if err := loader.db.First(&part, part.ID).Error; err != nil {
			t.Fatal(err)
		}
		if written, err := loader.Warm(t.Context(), &part); err != nil || !written {
			t.Fatalf("warm %v: %v, %v", raw, written, err)
		}
		if written, err := loader.Warm(t.Context(), &part); err != nil || written {
			t.Fatalf("stale snapshot counted as write: %v, %v", written, err)
		}
		if err := loader.db.First(&part, part.ID).Error; err != nil {
			t.Fatal(err)
		}
		loader.fetch = nil
		if written, err := loader.Warm(t.Context(), &part); err != nil || written {
			t.Fatalf("cache hit counted as write: %v, %v", written, err)
		}
	}
}

func TestVideoshotLoadKeepsUploadDuringFetch(t *testing.T) {
	loader, part := videoshotFixture(t)
	loader.fetch = func(ctx context.Context, bvid string, cid int64) (*bilibili.VideoshotData, error) {
		item := VideoshotUpload{CID: cid, Data: *testVideoshot("//i.hdslb.com/client.jpg?ignore=1#fragment")}
		cached, skipped, err := loader.StoreUploaded(ctx, bvid, []VideoshotUpload{
			{CID: cid, Data: *testVideoshot("https://example.com/bad.jpg")},
			item, item, {CID: cid + 1, Data: item.Data},
		})
		if err != nil || cached != 1 || skipped != 3 {
			t.Fatalf("upload counts: %d, %d, %v", cached, skipped, err)
		}
		return testVideoshot("https://i.hdslb.com/late.jpg"), nil
	}
	shot, err := loader.Load(t.Context(), &part)
	if err != nil || shot.Images[0] != "https://i.hdslb.com/client.jpg" {
		t.Fatalf("late fetch overwrote client: %+v, %v", shot, err)
	}
	if part.VideoshotJSON != "" {
		t.Fatal("loader mutated caller's snapshot")
	}
}

func TestVideoshotLoadRejectsReplacedPart(t *testing.T) {
	for column, value := range map[string]any{"id": 10, "cid": 103, "bvid": "BVchanged", "videoshot_json": "changed"} {
		t.Run(column, func(t *testing.T) {
			loader, part := videoshotFixture(t)
			if err := loader.db.Model(&model.VideoPart{}).Where("id = ?", part.ID).Update(column, value).Error; err != nil {
				t.Fatal(err)
			}
			if shot, err := loader.Load(t.Context(), &part); err == nil || shot != nil {
				t.Fatalf("stale request returned a shot: %+v, %v", shot, err)
			}
			var current model.VideoPart
			if err := loader.db.First(&current).Error; err != nil {
				t.Fatal(err)
			}
			if current.VideoshotJSON != "" && current.VideoshotJSON != "changed" {
				t.Fatalf("replaced part overwritten: %q", current.VideoshotJSON)
			}
		})
	}
}

func TestVideoshotUploadSkipsConcurrentWrites(t *testing.T) {
	loader, part := videoshotFixture(t)
	// 查询完成、上传事务开始前，模拟另一个请求已经成功写入。
	const concurrent = `{"image":["https://i.hdslb.com/winner.jpg"]}`
	if err := loader.db.Callback().Query().After("gorm:query").Register("test:concurrent_upload", func(tx *gorm.DB) {
		if err := loader.db.Exec("UPDATE video_parts SET videoshot_json = ? WHERE id = ?", concurrent, part.ID).Error; err != nil {
			t.Fatal(err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	items := []VideoshotUpload{{CID: part.CID, Data: *testVideoshot("https://i.hdslb.com/late.jpg")}}
	cached, skipped, err := loader.StoreUploaded(t.Context(), part.BVID, items)
	if err != nil || cached != 0 || skipped != 1 {
		t.Fatalf("stale upload: cached=%d skipped=%d err=%v", cached, skipped, err)
	}
	var got string
	if err := loader.db.Raw("SELECT videoshot_json FROM video_parts WHERE id = ?", part.ID).Scan(&got).Error; err != nil || got != concurrent {
		t.Fatalf("unexpected cache: %q, %v", got, err)
	}
}

func TestVideoshotUploadFailureRollsBackBatch(t *testing.T) {
	loader, part := videoshotFixture(t)
	other := model.VideoPart{BVID: part.BVID, CID: 102}
	if err := loader.db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	if err := loader.db.Exec("CREATE TRIGGER fail_update BEFORE UPDATE ON video_parts WHEN OLD.cid=102 BEGIN SELECT RAISE(ABORT, 'write error'); END").Error; err != nil {
		t.Fatal(err)
	}
	shot := *testVideoshot("https://i.hdslb.com/client.jpg")
	items := []VideoshotUpload{{CID: part.CID, Data: shot}, {CID: other.CID, Data: shot}}
	if _, _, err := loader.StoreUploaded(t.Context(), "BVmissing", items); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("expected missing video, got %v", err)
	}
	if count, _, err := loader.StoreUploaded(t.Context(), part.BVID, items); err == nil || count != 0 {
		t.Fatalf("expected upload error, got count=%d, %v", count, err)
	}
	if written, err := loader.Warm(t.Context(), &other); err == nil || written {
		t.Fatalf("expected warm error, got %v, %v", written, err)
	}
	var count int64
	if err := loader.db.Model(&model.VideoPart{}).Where("videoshot_json <> ''").Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("rolled back cache count: %d, %v", count, err)
	}
}
