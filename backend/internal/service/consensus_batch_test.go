package service

import (
	"context"
	"errors"
	"testing"

	"biliup-clip/backend/internal/model"
	"biliup-clip/backend/internal/observability"
	"gorm.io/gorm"
)

func TestBatchConsensusSharesCacheAndResolvesPerSession(t *testing.T) {
	db := openReportTestDB(t)
	parent := uint(1)
	games := []model.Game{{ID: parent, Name: "Parent"}, {ID: 2, Name: "Child", ParentID: &parent}}
	if err := db.Create(&games).Error; err != nil {
		t.Fatal(err)
	}
	segments := []model.Segment{
		{UUID: "child", SessionID: 11, GameID: 2, EndTime: 20, Score: 2},
		{UUID: "other", SessionID: 11, GameID: 1, EndTime: 20, Score: 1},
		{UUID: "hidden", SessionID: 11, GameID: 1, EndTime: 20, Score: 30, ShadowHidden: true},
		{UUID: "second", SessionID: 12, GameID: 1, EndTime: 20, Score: 4},
		{UUID: "third", SessionID: 13, GameID: 1, EndTime: 20, Score: HideScoreThreshold},
	}
	if err := db.Create(&segments).Error; err != nil {
		t.Fatal(err)
	}
	s := NewConsensusService(db)
	ctx, _ := observability.WithRequest(t.Context(), "batch", observability.TrafficViewer)
	queries := 0
	if err := db.Callback().Query().Before("gorm:query").Register("test:count", func(tx *gorm.DB) {
		queries++
		if id, _ := observability.RequestFromContext(tx.Statement.Context); id != "batch" {
			t.Errorf("query missing request context")
		}
	}); err != nil {
		t.Fatal(err)
	}

	got, err := s.GetAdoptedSegmentsForSessions(ctx, []uint{11, 12, 13, 14, 11})
	if err != nil {
		t.Fatal(err)
	}
	if queries != 3 || len(got) != 4 || len(got[11]) != 1 || len(got[12]) != 1 || len(got[13])+len(got[14]) != 0 {
		t.Fatalf("queries=%d sessions=%+v", queries, got)
	}
	a, b := got[11][0], got[12][0]
	if a.UUID != "child" || !a.Adopted || a.Game == nil || a.Game.Parent == nil || a.Game.Parent.Name != "Parent" || b.UUID != "second" {
		t.Fatalf("incorrect adoption or preload: %+v", got)
	}
	got[11][0].UUID = "mutated"
	all, err := s.GetSegmentsForSession(11, false)
	if err != nil || len(all) != 2 || all[0].UUID != "child" || all[1].Adopted {
		t.Fatalf("single-session cache: %+v, %v", all, err)
	}
	again, err := s.GetAdoptedSegmentsForSessions(ctx, []uint{11, 12, 13, 14})
	if err != nil || queries != 3 || again[11][0].UUID != "child" {
		t.Fatalf("cached lookup: queries=%d sessions=%+v err=%v", queries, again, err)
	}
	s.InvalidateSession(12)
	if _, err := s.GetAdoptedSegmentsForSessions(ctx, []uint{11, 12}); err != nil || queries != 5 {
		t.Fatalf("expected only session 12 to reload, queries=%d err=%v", queries, err)
	}
}

func TestBatchConsensusInvalidationDuringLoad(t *testing.T) {
	db := openReportTestDB(t)
	s := NewConsensusService(db)
	if err := db.Callback().Query().After("gorm:query").Register("test:invalidate", func(_ *gorm.DB) {
		s.InvalidateSession(12)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetAdoptedSegmentsForSessions(t.Context(), []uint{11, 12}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.lookupSegments(12); ok {
		t.Fatal("stale load repopulated invalidated cache")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.GetAdoptedSegmentsForSessions(ctx, []uint{12}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestBatchConsensusChunking(t *testing.T) {
	var s *ConsensusService
	if got, err := s.GetAdoptedSegmentsForSessions(t.Context(), nil); err != nil || len(got) != 0 {
		t.Fatalf("empty request: %v, %v", got, err)
	}
	db := openReportTestDB(t)
	s = NewConsensusService(db)
	queries := 0
	if err := db.Callback().Query().Before("gorm:query").Register("test:batch", func(_ *gorm.DB) {
		queries++
	}); err != nil {
		t.Fatal(err)
	}
	ids := make([]uint, 1000)
	for i := range ids {
		ids[i] = uint(i + 1)
	}
	got, err := s.GetAdoptedSegmentsForSessions(t.Context(), append(ids, 1, 500, 1000))
	if err != nil || len(got) != 1000 || queries != 2 {
		t.Fatalf("sessions=%d queries=%d err=%v", len(got), queries, err)
	}
}
