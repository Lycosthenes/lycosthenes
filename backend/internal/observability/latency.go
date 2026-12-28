package observability

import "sort"

// latency_v1 的上界（微秒，含端点）。最后一格为超出所有上界的样本。
// 已持久化的边界不可修改，调整分桶时要使用新版本列。
var latencyUpperUS = [...]int64{
	100, 250, 500, 1_000, 2_000, 5_000, 10_000, 20_000, 30_000, 50_000,
	75_000, 100_000, 150_000, 200_000, 300_000, 500_000, 750_000, 1_000_000,
	1_500_000, 2_000_000, 3_000_000, 5_000_000, 10_000_000, 30_000_000, 60_000_000,
}

type LatencyHistogram [len(latencyUpperUS) + 1]int64

func (h *LatencyHistogram) Observe(durationUS int64) {
	if durationUS < 0 {
		return
	}
	i := sort.Search(len(latencyUpperUS), func(i int) bool { return durationUS <= latencyUpperUS[i] })
	h[i]++
}

func (h *LatencyHistogram) Merge(other LatencyHistogram) {
	for i, n := range other {
		h[i] += n
	}
}

// PercentileUS 返回最近秩所在桶的上界估计，不超过本次合并范围的最大值。
// 无样本时第二个返回值为 false，展示层应输出 null。
func (h LatencyHistogram) PercentileUS(percent int, maxUS int64) (int64, bool) {
	if percent < 1 || percent > 100 {
		return 0, false
	}
	var count int64
	for _, n := range h {
		count += n
	}
	if count == 0 {
		return 0, false
	}
	rank := (count*int64(percent) + 99) / 100
	for i, n := range h {
		rank -= n
		if rank <= 0 {
			if i == len(latencyUpperUS) {
				return maxUS, true
			}
			return min(maxUS, latencyUpperUS[i]), true
		}
	}
	return 0, false
}
