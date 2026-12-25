package config

import (
	"sync"
	"testing"
)

func TestConfigSourcesConcurrentAccessAndIsolation(t *testing.T) {
	cfg := &Config{
		TargetUPMID:      13046,
		TargetUPName:     "InitUP",
		OfficialSeriesID: 266150,
		BackupSources: []BackupSourceConfig{
			{
				ID:           "s1",
				MID:          1957464,
				Name:         "SourceA",
				TitleExclude: []string{"合集", "切片"},
				Priority:     10,
			},
		},
	}

	// 验证 FindBackupSourceByMID 与 SnapshotSourcesConfig 返回深拷贝，外部修改不影响内部状态
	found := cfg.FindBackupSourceByMID(1957464)
	if found == nil {
		t.Fatalf("expected to find backup source 1957464")
	}
	found.Name = "MutatedName"
	found.TitleExclude[0] = "MutatedExclude"

	snap := cfg.SnapshotSourcesConfig()
	if len(snap.BackupSources) != 1 || snap.BackupSources[0].Name != "SourceA" {
		t.Fatalf("internal backup source name mutated: %+v", snap.BackupSources)
	}
	if snap.BackupSources[0].TitleExclude[0] != "合集" {
		t.Fatalf("internal TitleExclude mutated: %+v", snap.BackupSources[0].TitleExclude)
	}
	snap.BackupSources[0].Name = "SnapMutated"
	if cfg.FindBackupSourceByMID(1957464).Name != "SourceA" {
		t.Fatalf("snapshot mutation leaked into Config")
	}

	// 高并发交替写/读，配合 -race 验证无数据竞争
	var wg sync.WaitGroup
	const workers = 8
	const iters = 200

	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < iters; i++ {
			if i%2 == 0 {
				cfg.ApplySourcesConfig(SourcesConfig{
					TargetUPMID:      10001,
					TargetUPName:     "StreamerA",
					OfficialSeriesID: 20001,
					BackupSources: []BackupSourceConfig{
						{ID: "a", MID: 30001, Name: "BakA", TitleInclude: "A", TitleExclude: []string{"x"}, Priority: 10},
						{ID: "b", MID: 30002, Name: "BakB", TitleInclude: "B", TitleExclude: []string{"y"}, Priority: 20},
					},
				})
			} else {
				cfg.ApplySourcesConfig(SourcesConfig{
					TargetUPMID:      10002,
					TargetUPName:     "StreamerB",
					OfficialSeriesID: 20002,
					BackupSources:    nil,
				})
			}
		}
	}()

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				_ = cfg.SnapshotSourcesConfig()
				rt := cfg.SnapshotRuntimeSources()
				// 快照内部字段应保持一致：无 BackupSources 时派生字段清零，有 BackupSources 时与首元素一致
				if len(rt.BackupSources) == 0 && rt.BackupUPMID != 0 {
					t.Errorf("inconsistent runtime snapshot: empty BackupSources with BackupUPMID=%d", rt.BackupUPMID)
				}
				if len(rt.BackupSources) > 0 && rt.BackupUPMID != rt.BackupSources[0].MID {
					t.Errorf("inconsistent runtime snapshot: BackupUPMID=%d != first=%d", rt.BackupUPMID, rt.BackupSources[0].MID)
				}
				_ = cfg.EffectiveBackupSources()
				_ = cfg.TargetUPNameSnapshot()
				_ = cfg.FindBackupSourceByMID(30001)
				_ = cfg.SourcePriority(30002)
			}
		}()
	}

	wg.Wait()
}

func TestEffectiveBackupSourcesLegacyFallback(t *testing.T) {
	cfg := &Config{
		BackupUPMID:       1957464,
		BackupUPName:      "LegacyBak",
		BackupTitleFilter: "直播录像",
	}
	sources := cfg.EffectiveBackupSources()
	if len(sources) != 1 {
		t.Fatalf("expected 1 synthesized legacy backup source, got %d", len(sources))
	}
	if sources[0].MID != 1957464 || sources[0].Name != "LegacyBak" || sources[0].TitleInclude != "直播录像" {
		t.Fatalf("unexpected synthesized source: %+v", sources[0])
	}
}
