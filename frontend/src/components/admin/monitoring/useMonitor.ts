import { computed, onMounted, onUnmounted, ref, shallowRef, watch } from 'vue'
import {
  monitorApi, type ExceptionCursor, type MonitorCursor, type MonitorFilters, type MonitorOverview, type MonitorRange,
  type MonitorStream, type ProxyHealth, type VisitQuery, type VisitResult, type TrafficFilter,
} from '../../../api/monitor'
import { toRow, type MonitorRow } from './records'
import { pageSize } from './visitDisplay'

export type MonitorView = 'requests' | 'active' | 'calls' | 'exceptions' | 'overview' | 'visits'
export type Query =
  | { view: 'requests' | 'calls'; filters: MonitorFilters }
  | { view: 'visits'; filters: VisitQuery }
  | { view: 'active'; filters: { traffic: TrafficFilter } }
  | { view: 'exceptions'; filters: Parameters<typeof monitorApi.exceptions>[0] }
  | { view: 'overview'; filters: { traffic: TrafficFilter; stream: MonitorStream; range: MonitorRange } }

export const rowLimit = 300

export function useMonitor(getQuery: () => Query) {
  const query = computed(getQuery)
  const rows = shallowRef<MonitorRow[]>([])
  const proxyHealth = shallowRef<ProxyHealth>()
  const overview = shallowRef<MonitorOverview>()
  const visits = shallowRef<VisitResult>()
  const activeTotal = ref(0)
  const dropped = ref(0)
  const missed = ref(0)
  const restarted = ref(false)
  const updatedAt = ref<number>()
  const paused = ref(false)
  const loading = ref(false)
  const error = ref('')
  const interval = computed(() => ['overview', 'exceptions', 'visits'].includes(query.value.view) ? 10 : 2)

  let cursor: MonitorCursor | undefined
  // 只记每页的边界。历史翻页成功才切换页码，读取失败仍可查看原页。
  const archiveStack = shallowRef<ExceptionCursor[]>([])
  const nextArchive = shallowRef<ExceptionCursor>()
  const archivePage = computed(() => query.value.view === 'visits'
    ? 1 + Number(query.value.filters.offset ?? 0) / pageSize : archiveStack.value.length + 1)
  let timer: number | undefined
  let pending: AbortController | undefined

  function stop() {
    window.clearTimeout(timer)
    pending?.abort()
    loading.value = false
  }

  function clear() {
    cursor = undefined
    archiveStack.value = []
    nextArchive.value = undefined
    rows.value = []
    proxyHealth.value = undefined
    overview.value = undefined
    visits.value = undefined
    updatedAt.value = undefined
    missed.value = dropped.value = activeTotal.value = 0
    restarted.value = false
    error.value = ''
  }

  function refresh() {
    return load(archiveStack.value)
  }

  function moveArchive(direction: 'older' | 'newer' | 'latest') {
    if (loading.value || query.value.view !== 'exceptions') return
    const stack = archiveStack.value
    if (direction === 'older') {
      if (nextArchive.value) void load([...stack, nextArchive.value])
    } else {
      void load(direction === 'latest' ? [] : stack.slice(0, -1))
    }
  }

  async function load(stack: ExceptionCursor[]) {
    stop()
    if (document.hidden) return
    pending = new AbortController()
    const { signal } = pending
    const current = query.value
    loading.value = true
    let hasMore = false
    try {
      switch (current.view) {
        case 'requests':
        case 'calls': {
          const page = await monitorApi[current.view](current.filters, cursor, signal)
          if (signal.aborted) return
          const incoming = page.items.map(toRow).reverse()
          if (page.reset) {
            clear()
            restarted.value = true
          }
          if (incoming.length) rows.value = incoming.concat(rows.value).slice(0, rowLimit)
          // 空结果页也可能已扫描过大量不匹配的记录。
          cursor = page.next_cursor
          proxyHealth.value = page.proxy_health
          missed.value += page.overwritten
          dropped.value = page.dropped_total
          hasMore = page.has_more
          break
        }
        case 'active': {
          const data = await monitorApi.active(current.filters.traffic, signal)
          if (signal.aborted) return
          rows.value = data.items.map(toRow)
          activeTotal.value = data.total
          break
        }
        case 'exceptions': {
          const data = await monitorApi.exceptions(current.filters, signal, stack.at(-1))
          if (signal.aborted) return
          rows.value = data.items.map(toRow)
          const last = data.items.at(-1)
          nextArchive.value = data.has_more && last
            ? { before_ms: String(last.finished_ms), before_id: last.event_id } : undefined
          archiveStack.value = stack
          break
        }
        case 'visits': {
          const result = await monitorApi.visits(current.filters, signal)
          if (signal.aborted) return
          if (result.section === 'overview') {
            const { summary, trend, games, sessions } = result.data
            if (!summary || !Array.isArray(trend) || !Array.isArray(games) || !Array.isArray(sessions)) throw new Error('访问统计不可用')
          } else if (result.section === 'history' ? !Array.isArray(result.data.trend) : !Array.isArray(result.data.items)) {
            throw new Error('访问明细不可用')
          }
          visits.value = result
          break
        }
        case 'overview': {
          const data = await monitorApi.overview(current.filters, signal)
          if (signal.aborted) return
          if (!data.summary || !data.trend || !data.routes) throw new Error('统计数据不可用')
          overview.value = data
          dropped.value = data.dropped_total
        }
      }
      updatedAt.value = Date.now()
      error.value = ''
    } catch (e) {
      if (!signal.aborted) error.value = e instanceof Error ? e.message : '监控读取失败'
    } finally {
      if (!signal.aborted) {
        loading.value = false
        if (!paused.value && archivePage.value === 1) timer = window.setTimeout(refresh, hasMore ? 100 : interval.value * 1000)
      }
    }
  }

  function resumeIfVisible() {
    if (paused.value || document.hidden || archivePage.value > 1) stop()
    else void refresh()
  }

  watch(query, () => {
    clear()
    void refresh()
  })
  watch(paused, resumeIfVisible)
  onMounted(() => {
    document.addEventListener('visibilitychange', resumeIfVisible)
    void refresh()
  })
  onUnmounted(() => {
    document.removeEventListener('visibilitychange', resumeIfVisible)
    stop()
  })

  return {
    query, rows, proxyHealth, overview, visits, activeTotal, dropped, missed, restarted, updatedAt,
    archivePage, nextArchive, moveArchive,
    paused, loading, error, interval, refresh,
  }
}
