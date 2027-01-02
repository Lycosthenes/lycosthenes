package api

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/observability"
	"biliup-clip/backend/internal/service"
	"github.com/gin-gonic/gin"
)

func TestGalleryDraftSharedCache(t *testing.T) {
	s, sess, first, second := setupCollabTestServer(t)
	job := model.AIAnalysisJob{
		SessionID: sess.ID, Status: "done",
		DraftsJSON: fmt.Sprintf(`[{"id":"d1","status":"pending","game_name":%q,"start_time":30,"end_time":400}]`, first.Name),
	}
	if err := s.db.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	var observed observability.RequestRecord
	r.Use(func(c *gin.Context) {
		observed = observability.RequestRecord{}
		c.Set(monitorRecordKey, &observed)
	})
	r.GET("/games/:id", s.handleGetGameDetail)
	r.GET("/games", s.handleListGamesGallery)
	r.GET("/deck", s.handleRandomGameDeck)
	get := func(path string) string {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 || !json.Valid(w.Body.Bytes()) {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	path := fmt.Sprintf("/games/%d", first.ID)
	if raw := get(path); !strings.Contains(raw, "ai-draft-d1") || !strings.Contains(raw, `"cid":10001`) || observed.SnapshotCache != observability.CacheMiss {
		t.Fatalf("first detail: %s", raw)
	}
	get(path)
	if observed.ResponseCache != observability.CacheHit {
		t.Fatal("detail response was not cached")
	}
	get(fmt.Sprintf("/games/%d", second.ID))
	if observed.SnapshotCache != observability.CacheHit {
		t.Fatal("second game rebuilt the draft snapshot")
	}
	get("/games")
	get("/deck")
	if s.galleryDrafts.builds.Load() != 1 {
		t.Fatal("gallery or deck rebuilt drafts")
	}
	snap, _ := s.galleryDrafts.current()
	for _, key := range []string{fmt.Sprintf("game_detail:%d", first.ID), "gallery:", "random-deck:all:0"} {
		entry, _, ok := s.respCache.getEntry(key)
		if !ok || entry.expiresAt.After(snap.expiresAt.Add(time.Millisecond)) {
			t.Fatalf("unexpected TTL for %s", key)
		}
	}
	// 使用不同的别名目录重新匹配，不污染详情已经使用的结果。
	other := snap.source.Resolve([]model.Game{{ID: second.ID, Aliases: first.Name}})
	if len(other) != 1 || other[0].GameID != second.ID || snap.pending[0].GameID != first.ID {
		t.Fatal("draft resolution depends on previous callers")
	}
	s.invalidateScope(cacheScopeFeedback)
	get(path)
	if observed.ResponseCache != observability.CacheMiss || observed.SnapshotCache != observability.CacheHit {
		t.Fatal("feedback should invalidate only the response")
	}
	if err := s.db.Model(&job).Update("drafts_json", "[]").Error; err != nil {
		t.Fatal(err)
	}
	service.NewChangeFeed(s.db, nil).Publish(service.DraftsChanged)
	if err := s.changes.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(get(path), "ai-draft-d1") || observed.SnapshotCache != observability.CacheMiss {
		t.Fatal("old draft survived an external write")
	}
	for _, scope := range []cacheInvalidationScope{cacheScopeGames, cacheScopeSessions, cacheScopeGameCatalog, cacheScopeAll} {
		s.invalidateScope(scope)
		get(path)
		if observed.SnapshotCache != observability.CacheMiss {
			t.Fatalf("scope %d kept stale snapshot", scope)
		}
	}
}

func TestGalleryDraftErrorsDoNotPopulateResponse(t *testing.T) {
	s, sess, game, _ := setupCollabTestServer(t)
	job := model.AIAnalysisJob{SessionID: sess.ID, Status: "done", DraftsJSON: "["}
	if err := s.db.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	r.GET("/games/:id", s.handleGetGameDetail)
	fetch := func(want int) {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", fmt.Sprintf("/games/%d", game.ID), nil))
		if w.Code != want || want == 500 && (w.Header().Get("CDN-Cache-Control") != "no-store" || s.CacheStats().Entries != 0) {
			t.Fatalf("unexpected response %d: %s", w.Code, w.Body.String())
		}
	}
	fetch(500)
	if current, _ := s.galleryDrafts.current(); current != nil {
		t.Fatal("cached broken drafts")
	}
	if err := s.db.Model(&job).Update("drafts_json", fmt.Sprintf(`[{"id":"d","status":"pending","matched_game_id":%d,"start_time":0,"end_time":60}]`, game.ID)).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Migrator().RenameTable(&model.FeedbackReport{}, "unavailable_reports"); err != nil {
		t.Fatal(err)
	}
	fetch(500)
	if err := s.db.Migrator().RenameTable("unavailable_reports", "feedback_reports"); err != nil {
		t.Fatal(err)
	}
	fetch(200)
}

func TestGalleryDraftWaitStats(t *testing.T) {
	c := newGalleryDraftCache()
	s := &Server{galleryDrafts: c}
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{}, 2)
	read := func() {
		defer func() { done <- struct{}{} }()
		_, err := c.get(func() (*galleryDraftSnapshot, error) {
			close(started)
			<-release
			return &galleryDraftSnapshot{expiresAt: time.Now().Add(time.Minute)}, nil
		})
		if err != nil {
			t.Error(err)
		}
	}
	go read()
	<-started
	go read()
	deadline := time.Now().Add(2 * time.Second)
	for s.CacheStats().DraftWaitCount == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(2 * time.Millisecond)
	close(release)
	<-done
	<-done
	if stats := s.CacheStats(); stats.DraftBuilds != 1 || stats.DraftWaitCount != 1 || stats.DraftWaitMS < 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}
