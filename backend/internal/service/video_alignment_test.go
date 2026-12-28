package service

import (
	"errors"
	"testing"

	"biliup-clip/backend/internal/model"
	"gorm.io/gorm"
)

func TestAlignmentSplitIsAtomicAndRejectsStaleResults(t *testing.T) {
	a, _, _, _ := schedulerFixture(t)
	var video model.Video
	if err := a.db.First(&video).Error; err != nil {
		t.Fatal(err)
	}
	stale := video
	align := func(v *model.Video, req VideoAlignment) error {
		return a.db.Transaction(func(tx *gorm.DB) error { return ApplyVideoAlignment(tx, v, req) })
	}
	if err := a.db.Exec("CREATE TRIGGER skip_move BEFORE UPDATE ON videos BEGIN SELECT RAISE(IGNORE); END").Error; err != nil {
		t.Fatal(err)
	}
	if err := align(&video, VideoAlignment{SplitNewSession: true}); !errors.Is(err, ErrAlignmentChanged) {
		t.Fatal(err)
	}
	var count int64
	if err := a.db.Model(&model.StreamSession{}).Count(&count).Error; err != nil || count != 4 {
		t.Fatal("orphaned session", count, err)
	}
	if err := a.db.Exec("DROP TRIGGER skip_move").Error; err != nil {
		t.Fatal(err)
	}
	if err := align(&video, VideoAlignment{SplitNewSession: true}); err != nil || video.SessionID == stale.SessionID {
		t.Fatal(err)
	}
	offset := 50.0
	if err := align(&stale, VideoAlignment{OffsetSec: &offset}); !errors.Is(err, ErrAlignmentChanged) {
		t.Fatal(err)
	}
	if err := a.db.Create(&model.AIAnalysisJob{SessionID: video.SessionID, Status: AIJobStatusQueued}).Error; err != nil {
		t.Fatal(err)
	}
	if err := align(&video, VideoAlignment{TargetSessionID: stale.SessionID}); !errors.Is(err, ErrAISessionBusy) {
		t.Fatal(err)
	}
}
