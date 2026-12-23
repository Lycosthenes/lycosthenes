package service

import (
	"testing"
	"time"

	"biliup-clip/backend/internal/model"
)

func TestEvaluateVideoSyncStatus(t *testing.T) {
	policy := DefaultSyncPolicy(30)
	now := time.Date(2026, 12, 22, 22, 0, 0, 0, cstLocation)

	// 1. 当天新入库视频应为 updating
	st, changed := EvaluateVideoSyncStatus(nil, 0, 3, 5400, "2026-12-22", now.Add(-2*time.Hour), now, policy)
	if st != model.VideoSyncUpdating || !changed {
		t.Fatalf("expected new recent video updating/changed=true, got %s/%v", st, changed)
	}

	// 2. 历史老场次首次入库直接 settled
	st, changed = EvaluateVideoSyncStatus(nil, 0, 15, 26000, "2026-12-10", now.Add(-12*24*time.Hour), now, policy)
	if st != model.VideoSyncSettled || changed {
		t.Fatalf("expected historical video settled/changed=false, got %s/%v", st, changed)
	}

	// 3. 分P增长时重新进入 updating
	oldTime := now.Add(-10 * time.Hour)
	existing := &model.Video{
		Duration:           9000,
		SyncStatus:         model.VideoSyncUpdating,
		LastPartsChangedAt: &oldTime,
	}
	st, changed = EvaluateVideoSyncStatus(existing, 5, 6, 10800, "2026-12-20", now.Add(-40*time.Hour), now, policy)
	if st != model.VideoSyncUpdating || !changed {
		t.Fatalf("expected growing video updating/changed=true, got %s/%v", st, changed)
	}

	// 4. 超过 24h 且超过静默期 8h 未增长 -> 自动封口 settled
	st, changed = EvaluateVideoSyncStatus(existing, 5, 5, 9000, "2026-12-20", now.Add(-50*time.Hour), now, policy)
	if st != model.VideoSyncSettled || changed {
		t.Fatalf("expected quiet old updating video to settle, got %s/%v", st, changed)
	}

	// 5. locked 状态永不被自动改写
	existingLocked := &model.Video{
		Duration:   9000,
		SyncStatus: model.VideoSyncLocked,
	}
	st, changed = EvaluateVideoSyncStatus(existingLocked, 5, 9, 16000, "2026-12-22", now, now, policy)
	if st != model.VideoSyncLocked || changed {
		t.Fatalf("expected locked video to remain locked, got %s/%v", st, changed)
	}
}

func TestComputeSessionCompleteness(t *testing.T) {
	policy := DefaultSyncPolicy(30)
	now := time.Date(2026, 12, 22, 22, 0, 0, 0, cstLocation)

	// 1. 存在 updating 视频 -> live_updating
	sessUpdating := &model.StreamSession{
		StreamDate: "2026-12-22",
		Videos: []model.Video{
			{SourceType: model.SourceThirdParty, Variant: model.VariantClean, Duration: 3600, PartsCount: 2, SyncStatus: model.VideoSyncUpdating},
		},
	}
	if st, _ := ComputeSessionCompleteness(sessUpdating, now, policy); st != model.SessionCompletenessLiveUpdating {
		t.Fatalf("expected live_updating, got %s", st)
	}

	// 2. 30 小时前（在 48h 宽限期内）仅有第三方 -> waiting_official
	sessWaitOff := &model.StreamSession{
		StreamDate: "2026-12-21",
		Videos: []model.Video{
			{SourceType: model.SourceThirdParty, Variant: model.VariantClean, Duration: 26000, SyncStatus: model.VideoSyncSettled},
			{SourceType: model.SourceThirdParty, Variant: model.VariantDanmaku, Duration: 26000, SyncStatus: model.VideoSyncSettled},
		},
	}
	if st, _ := ComputeSessionCompleteness(sessWaitOff, now, policy); st != model.SessionCompletenessWaitingOfficial {
		t.Fatalf("expected waiting_official, got %s", st)
	}

	// 3. 72 小时前（超 48h 宽限期）仅有第三方 -> missing_official
	sessMissingOff := &model.StreamSession{
		StreamDate: "2026-12-19",
		Videos: []model.Video{
			{SourceType: model.SourceThirdParty, Variant: model.VariantClean, Duration: 26000, SyncStatus: model.VideoSyncSettled},
		},
	}
	if st, _ := ComputeSessionCompleteness(sessMissingOff, now, policy); st != model.SessionCompletenessMissingOfficial {
		t.Fatalf("expected missing_official, got %s", st)
	}

	// 4. 官方与第三方总时长差超过 25 分钟 -> duration_mismatch
	sessMismatch := &model.StreamSession{
		StreamDate: "2026-12-18",
		Videos: []model.Video{
			{SourceType: model.SourceOfficial, Variant: model.VariantOfficial, Duration: 30000, SyncStatus: model.VideoSyncSettled},
			{SourceType: model.SourceThirdParty, Variant: model.VariantClean, Duration: 9000, SyncStatus: model.VideoSyncSettled},
		},
	}
	if st, _ := ComputeSessionCompleteness(sessMismatch, now, policy); st != model.SessionCompletenessDurationMismatch {
		t.Fatalf("expected duration_mismatch, got %s", st)
	}

	// 5. 三源齐全且时长接近 -> complete
	sessComplete := &model.StreamSession{
		StreamDate: "2026-12-20",
		Videos: []model.Video{
			{SourceType: model.SourceOfficial, Variant: model.VariantOfficial, Duration: 26229, SyncStatus: model.VideoSyncSettled},
			{SourceType: model.SourceThirdParty, Variant: model.VariantClean, Duration: 26176, SyncStatus: model.VideoSyncSettled},
			{SourceType: model.SourceThirdParty, Variant: model.VariantDanmaku, Duration: 26176, SyncStatus: model.VideoSyncSettled},
		},
	}
	if st, _ := ComputeSessionCompleteness(sessComplete, now, policy); st != model.SessionCompletenessComplete {
		t.Fatalf("expected complete, got %s", st)
	}

	// 6. 管理员手工覆写优先级最高
	sessOverride := &model.StreamSession{
		StreamDate:           "2026-12-18",
		CompletenessOverride: "complete",
		Videos:               sessMismatch.Videos,
	}
	if st, _ := ComputeSessionCompleteness(sessOverride, now, policy); st != model.SessionCompletenessComplete {
		t.Fatalf("expected override complete, got %s", st)
	}
}
