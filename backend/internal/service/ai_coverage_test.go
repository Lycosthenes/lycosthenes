package service

import (
	"math"
	"testing"
)

func TestDraftCoveredByManual(t *testing.T) {
	cases := []struct {
		name        string
		Start, End  float64
		segs        []ManualInterval
		wantCovered bool
		wantRatio   float64
	}{
		{
			name:        "完全被单条人工切片覆盖",
			Start:       9181,
			End:         14215,
			segs:        []ManualInterval{{Start: 9000, End: 14500, UUID: "u1", GameID: 10}},
			wantCovered: true,
			wantRatio:   1.0,
		},
		{
			name:  "被两条相邻人工切片分段覆盖（人工把一段拆成两款游戏）",
			Start: 1000,
			End:   5000,
			segs: []ManualInterval{
				{Start: 1000, End: 3000, UUID: "u1", GameID: 10},
				{Start: 3000, End: 5000, UUID: "u2", GameID: 11},
			},
			wantCovered: true,
			wantRatio:   1.0,
		},
		{
			name:        "覆盖率达到 55% 即判定已标",
			Start:       0,
			End:         1000,
			segs:        []ManualInterval{{Start: 0, End: 550, UUID: "u1", GameID: 10}},
			wantCovered: true,
			wantRatio:   0.55,
		},
		{
			name:        "短切片剩余不足 60 秒即判定已标",
			Start:       0,
			End:         100,
			segs:        []ManualInterval{{Start: 0, End: 45, UUID: "u1", GameID: 10}},
			wantCovered: true,
			wantRatio:   0.45,
		},
		{
			name:        "仅覆盖 20% 且剩余 800 秒仍保留在帮认列表",
			Start:       0,
			End:         1000,
			segs:        []ManualInterval{{Start: 0, End: 200, UUID: "u1", GameID: 10}},
			wantCovered: false,
			wantRatio:   0.20,
		},
		{
			name:  "多条重叠人工切片不得重复叠加覆盖率",
			Start: 0,
			End:   1000,
			segs: []ManualInterval{
				{Start: 0, End: 300, UUID: "u1", GameID: 10},
				{Start: 0, End: 300, UUID: "u2", GameID: 12},
				{Start: 50, End: 250, UUID: "u3", GameID: 13},
			},
			wantCovered: false,
			wantRatio:   0.30,
		},
		{
			name:        "无任何人工切片不覆盖",
			Start:       0,
			End:         1000,
			segs:        nil,
			wantCovered: false,
			wantRatio:   0.0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, ratio, covered, _ := DraftCoveredByManual(tc.Start, tc.End, tc.segs)
			if covered != tc.wantCovered {
				t.Fatalf("covered=%v, want %v (ratio=%.4f)", covered, tc.wantCovered, ratio)
			}
			if math.Abs(ratio-tc.wantRatio) > 0.001 {
				t.Fatalf("ratio=%.4f, want %.4f", ratio, tc.wantRatio)
			}
		})
	}
}
