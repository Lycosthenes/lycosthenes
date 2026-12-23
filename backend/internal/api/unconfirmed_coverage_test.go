package api

import (
	"math"
	"testing"
)

func TestDraftCoveredByManual(t *testing.T) {
	cases := []struct {
		name        string
		start, end  float64
		segs        []timeInterval
		wantCovered bool
		wantRatio   float64
	}{
		{
			name:        "完全被单条人工切片覆盖",
			start:       9181,
			end:         14215,
			segs:        []timeInterval{{start: 9000, end: 14500, uuid: "u1", gameID: 10}},
			wantCovered: true,
			wantRatio:   1.0,
		},
		{
			name:  "被两条相邻人工切片分段覆盖（人工把一段拆成两款游戏）",
			start: 1000,
			end:   5000,
			segs: []timeInterval{
				{start: 1000, end: 3000, uuid: "u1", gameID: 10},
				{start: 3000, end: 5000, uuid: "u2", gameID: 11},
			},
			wantCovered: true,
			wantRatio:   1.0,
		},
		{
			name:        "覆盖率达到 55% 即判定已标",
			start:       0,
			end:         1000,
			segs:        []timeInterval{{start: 0, end: 550, uuid: "u1", gameID: 10}},
			wantCovered: true,
			wantRatio:   0.55,
		},
		{
			name:        "短切片剩余不足 60 秒即判定已标",
			start:       0,
			end:         100,
			segs:        []timeInterval{{start: 0, end: 45, uuid: "u1", gameID: 10}},
			wantCovered: true,
			wantRatio:   0.45,
		},
		{
			name:        "仅覆盖 20% 且剩余 800 秒仍保留在帮认列表",
			start:       0,
			end:         1000,
			segs:        []timeInterval{{start: 0, end: 200, uuid: "u1", gameID: 10}},
			wantCovered: false,
			wantRatio:   0.20,
		},
		{
			name:  "多条重叠人工切片不得重复叠加覆盖率",
			start: 0,
			end:   1000,
			segs: []timeInterval{
				{start: 0, end: 300, uuid: "u1", gameID: 10},
				{start: 0, end: 300, uuid: "u2", gameID: 12},
				{start: 50, end: 250, uuid: "u3", gameID: 13},
			},
			wantCovered: false,
			wantRatio:   0.30,
		},
		{
			name:        "无任何人工切片不覆盖",
			start:       0,
			end:         1000,
			segs:        nil,
			wantCovered: false,
			wantRatio:   0.0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, ratio, covered, _ := draftCoveredByManual(tc.start, tc.end, tc.segs)
			if covered != tc.wantCovered {
				t.Fatalf("covered=%v, want %v (ratio=%.4f)", covered, tc.wantCovered, ratio)
			}
			if math.Abs(ratio-tc.wantRatio) > 0.001 {
				t.Fatalf("ratio=%.4f, want %.4f", ratio, tc.wantRatio)
			}
		})
	}
}
