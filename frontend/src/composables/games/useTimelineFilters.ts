import { computed, ref, watch, type ComputedRef } from 'vue'
import type { SessionTimelineNode } from './gameTimeline'

export interface TimelineFilters {
  year: string
  child: number | 'all' | 'base' | `kind:${string}`
  subTag: string
  onlyUnwatched: boolean
  keyword: string
}

export type TimelineSort = 'asc' | 'desc' | 'duration'

const batchSize = 40
export function defaultFilters(): TimelineFilters {
  return { year: 'all', child: 'all', subTag: '', onlyUnwatched: false, keyword: '' }
}

export function useTimelineFilters(
  gameId: () => number,
  allNodes: ComputedRef<SessionTimelineNode[]>,
  watchedNodeKeys: ComputedRef<Set<string>>,
  lastWatchedNode: ComputedRef<SessionTimelineNode | null>,
) {
  const filters = ref(defaultFilters())
  const sortBy = ref<TimelineSort>('desc')
  const visibleCount = ref(batchSize)

  function updateFilters(patch: Partial<TimelineFilters>) {
    Object.assign(filters.value, patch)
    if (patch.keyword === undefined) visibleCount.value = batchSize
  }

  function setSort(order: TimelineSort) {
    sortBy.value = order
    visibleCount.value = batchSize
  }

  watch(gameId, () => {
    filters.value = defaultFilters()
    visibleCount.value = batchSize
  })

  const yearStats = computed(() => {
    const counts: Record<string, number> = {}
    for (const n of allNodes.value) {
      if (/^\d{4}$/.test(n.year)) {
        counts[n.year] = (counts[n.year] || 0) + 1
      }
    }
    const descYears = Object.keys(counts).sort((a, b) => b.localeCompare(a))
    const ascYears = [...descYears].reverse()
    const span =
      ascYears.length > 1 ? `${ascYears[0]}–${ascYears[ascYears.length - 1]}` : ascYears[0] || ''
    return { counts, descYears, span }
  })

  const filteredNodes = computed(() => {
    const { year, child, subTag, onlyUnwatched, keyword } = filters.value
    const kw = keyword.trim().toLowerCase()
    const targetGame = child === 'base' ? gameId() : child
    const list = allNodes.value.filter((n) => {
      if (year !== 'all' && n.year !== year) return false
      if (targetGame !== 'all' || subTag) {
        const hit = n.segments.some((s) =>
          (targetGame === 'all' || s.game_id === targetGame || targetGame === `kind:${s.sub_kind}`) &&
          (!subTag || s.sub_tag === subTag)
        )
        if (!hit) return false
      }
      if (onlyUnwatched && watchedNodeKeys.value.has(n.key) && lastWatchedNode.value?.key !== n.key) {
        return false
      }
      if (kw) {
        const hay = `${n.stream_date} #${n.epNo} ${n.session_title || ''} ${n.segments
          .map((s) => `${s.note || ''} ${s.game_name || ''} ${s.sub_tag || ''}`)
          .join(' ')}`.toLowerCase()
        if (!hay.includes(kw)) return false
      }
      return true
    })

    if (sortBy.value === 'desc') {
      list.sort((a, b) => b.epNo - a.epNo)
    } else if (sortBy.value === 'asc') {
      list.sort((a, b) => a.epNo - b.epNo)
    } else {
      list.sort((a, b) => b.totalDuration - a.totalDuration || b.epNo - a.epNo)
    }
    return list
  })

  const visibleNodes = computed(() => filteredNodes.value.slice(0, visibleCount.value))
  const remainingCount = computed(() => Math.max(0, filteredNodes.value.length - visibleNodes.value.length))

  // 供光轨按年份插入荧光分隔线
  const visibleYearMap = computed(() => {
    const map: Record<string, { count: number; duration: number }> = {}
    for (const n of filteredNodes.value) {
      if (!map[n.year]) map[n.year] = { count: 0, duration: 0 }
      map[n.year].count++
      map[n.year].duration += n.totalDuration
    }
    return map
  })

  function shouldShowYearDivider(idx: number): boolean {
    if (sortBy.value === 'duration') return false
    const cur = visibleNodes.value[idx]
    if (!cur?.year) return false
    if (idx === 0) return true
    return visibleNodes.value[idx - 1]?.year !== cur.year
  }

  function loadMore() {
    visibleCount.value += batchSize
  }

  // 跨筛选跳转时，先放开筛选，再把目标场次纳入渲染范围。
  function revealNode(key: string) {
    let idx = filteredNodes.value.findIndex((n) => n.key === key)
    if (idx === -1) {
      filters.value = defaultFilters()
      idx = filteredNodes.value.findIndex((n) => n.key === key)
    }
    if (idx >= visibleCount.value) visibleCount.value = idx + 15
  }

  return {
    filters, updateFilters, sortBy, setSort, yearStats, filteredNodes, visibleNodes,
    remainingCount, visibleYearMap, shouldShowYearDivider, loadMore, revealNode,
  }
}
