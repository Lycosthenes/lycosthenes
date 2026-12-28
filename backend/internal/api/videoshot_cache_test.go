package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"biliup-clip/backend/internal/config"
	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/service"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestHandleCacheVideoShotsValidationAndPersistence(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.StreamSession{}, &model.Video{}, &model.VideoPart{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	sess := model.StreamSession{StreamDate: "2026-04-23", Title: "test session"}
	db.Create(&sess)
	vid := model.Video{SessionID: sess.ID, BVID: "BV12TogBmEEZ", Title: "test video", Duration: 7200}
	db.Create(&vid)
	part1 := model.VideoPart{VideoID: vid.ID, BVID: vid.BVID, CID: 10001, Page: 1, Duration: 3600}
	part2 := model.VideoPart{VideoID: vid.ID, BVID: vid.BVID, CID: 10002, Page: 2, Duration: 3600}
	db.Create(&part1)
	db.Create(&part2)

	srv := &Server{
		cfg:       &config.Config{PureDataMode: true},
		db:        db,
		shots:     service.NewVideoshotLoader(db, nil, true),
		limiter:   newIPRateLimiter(60, time.Minute),
		respCache: newResponseCache(),
	}
	router := srv.RouterWithMode(false)

	// 1. Submit 1 valid hdslb part + 1 malicious non-hdslb part
	payload := map[string]any{
		"parts": []map[string]any{
			{
				"cid": 10001,
				"data": map[string]any{
					"img_x_len":  10,
					"img_y_len":  10,
					"img_x_size": 480,
					"img_y_size": 270,
					"image":      []string{"//bimp.hdslb.com/videoshotpvhdboss/10001_abc-0001.jpg?evil=1"},
					"index":      []int{0, 8, 16},
				},
			},
			{
				"cid": 10002,
				"data": map[string]any{
					"img_x_len":  10,
					"img_y_len":  10,
					"img_x_size": 480,
					"img_y_size": 270,
					"image":      []string{"https://evil.example.com/shot.jpg"},
					"index":      []int{0, 8},
				},
			},
		},
	}
	rawBody, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/videos/BV12TogBmEEZ/videoshot-cache", bytes.NewReader(rawBody))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		CachedParts  int `json:"cached_parts"`
		SkippedParts int `json:"skipped_parts"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode resp: %v", err)
	}
	if resp.CachedParts != 1 || resp.SkippedParts != 1 {
		t.Fatalf("expected cached=1 skipped=1, got cached=%d skipped=%d", resp.CachedParts, resp.SkippedParts)
	}

	// 2. Verify timeline-shots now returns frames directly from DB in PureDataMode (with clean query-stripped URL)
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/videos/BV12TogBmEEZ/timeline-shots", nil)
	w2 := httptest.NewRecorder()
	router.ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("expected 200 timeline-shots, got %d", w2.Code)
	}
	var tl struct {
		Sheets []string `json:"sheets"`
		Frames []any    `json:"frames"`
	}
	if err := json.Unmarshal(w2.Body.Bytes(), &tl); err != nil {
		t.Fatalf("decode timeline: %v", err)
	}
	if len(tl.Sheets) != 1 || tl.Sheets[0] != "https://bimp.hdslb.com/videoshotpvhdboss/10001_abc-0001.jpg" {
		t.Fatalf("unexpected sheets: %+v", tl.Sheets)
	}
	if len(tl.Frames) != 3 {
		t.Fatalf("expected 3 frames, got %d", len(tl.Frames))
	}

	// 3. Re-submitting cid 10001 must NOT overwrite existing cached videoshot_json
	overwriteBody, _ := json.Marshal(map[string]any{
		"parts": []map[string]any{
			{
				"cid": 10001,
				"data": map[string]any{
					"img_x_len":  10,
					"img_y_len":  10,
					"img_x_size": 160,
					"img_y_size": 90,
					"image":      []string{"https://bimp.hdslb.com/videoshotpvhdboss/other-0001.jpg"},
					"index":      []int{0},
				},
			},
		},
	})
	req3 := httptest.NewRequest(http.MethodPost, "/api/v1/videos/BV12TogBmEEZ/videoshot-cache", bytes.NewReader(overwriteBody))
	req3.Header.Set("Content-Type", "application/json")
	w3 := httptest.NewRecorder()
	router.ServeHTTP(w3, req3)
	var resp3 struct {
		CachedParts  int `json:"cached_parts"`
		SkippedParts int `json:"skipped_parts"`
	}
	_ = json.Unmarshal(w3.Body.Bytes(), &resp3)
	if resp3.CachedParts != 0 || resp3.SkippedParts != 1 {
		t.Fatalf("expected write-once skip, got cached=%d skipped=%d", resp3.CachedParts, resp3.SkippedParts)
	}
}
