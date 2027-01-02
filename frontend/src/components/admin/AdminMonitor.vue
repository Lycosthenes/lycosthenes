<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, watch } from 'vue'
import { Activity, ArrowUpRight, ChartColumn, Clock3, Download, MousePointerClick, Pause, Play, RefreshCw, TriangleAlert } from 'lucide-vue-next'
import type { ExceptionRange, MonitorStream, TraceTarget, TrafficFilter, VisitQuery } from '../../api/monitor'
import MonitorRows from './monitoring/MonitorRows.vue'
import MonitorTrace from './monitoring/MonitorTrace.vue'
import MonitorSummary from './monitoring/MonitorSummary.vue'
import VisitExplorer from './monitoring/VisitExplorer.vue'
import { exportRows, localTime, trafficLabels } from './monitoring/records'
import { rowLimit, useMonitor, type MonitorView } from './monitoring/useMonitor'

const props = defineProps<{ reloadNonce: number }>()
const tabs = {
  visits: { title: '访问行为', icon: MousePointerClick },
  requests: { title: '实时请求', icon: Activity },
  active: { title: '在途请求', icon: Clock3 },
  calls: { title: '外部调用', icon: ArrowUpRight },
  exceptions: { title: '慢请求与错误', icon: TriangleAlert },
  overview: { title: '流量与排行', icon: ChartColumn },
}
const ranges = { '5m': '近 5 分钟', '1h': '近 1 小时', '24h': '近 24 小时', '7d': '近 7 天' }
const methods = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD', 'OPTIONS', 'CONNECT', 'TRACE', 'OTHER']
const view = ref<MonitorView>('requests')
const hideAuto = ref(false)
const visitQuery = ref<VisitQuery>({ section: 'overview', range: '24h' })
const traffic = ref<TrafficFilter>('viewer')
const stream = ref<MonitorStream | 'all'>('inbound')
const range = ref<ExceptionRange>('1h')
const bucketRange = computed(() => range.value === '30d' ? '7d' : range.value)
const kind = ref<'' | 'slow' | 'error' | 'write'>('')
const method = ref('')
const status = ref('')
const invalidStatus = computed(() => !!status.value && !/^[1-5](?:[0-9]{2}|xx)$/i.test(status.value))
const keyword = ref('')
const draft = ref('')
const searchID = computed(() => /^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/i.test(draft.value.trim()) ? draft.value.trim() : '')
const traceTarget = ref<TraceTarget>()
let traceTrigger: HTMLElement | undefined

function showTrace(target: TraceTarget, trigger: EventTarget | null) {
  traceTrigger = trigger instanceof HTMLElement ? trigger : undefined
  traceTarget.value = target
}

function closeTrace() {
  traceTarget.value = undefined
  const trigger = traceTrigger
  traceTrigger = undefined
  void nextTick(() => trigger?.focus())
}
const selectedRoute = ref<{ operation: string; provider?: string }>()
const live = computed(() => view.value === 'requests' || view.value === 'calls')
const searchable = computed(() => live.value || view.value === 'exceptions')
const hasDetails = computed(() => view.value !== 'overview' && view.value !== 'visits')
const history = computed(() => view.value === 'overview' || view.value === 'exceptions')

let searchTimer: number | undefined
watch(draft, (value) => {
  window.clearTimeout(searchTimer)
  searchTimer = window.setTimeout(() => { keyword.value = value.trim() }, 350)
})
onUnmounted(() => window.clearTimeout(searchTimer))

const {
  query, rows, proxyHealth, overview, visits, activeTotal, dropped, missed, restarted, updatedAt,
  archivePage, nextArchive, moveArchive,
  paused, loading, error, interval, refresh,
} = useMonitor(() => {
  const base = { traffic: traffic.value }
  function searchFilters() {
    return { ...base, ...selectedRoute.value, method: method.value, status: invalidStatus.value ? '' : status.value, q: keyword.value }
  }
  switch (view.value) {
    case 'visits':
      return { view: 'visits', filters: visitQuery.value }
    case 'active':
      return { view: 'active', filters: base }
    case 'exceptions':
      return {
        view: 'exceptions',
        filters: { ...searchFilters(), stream: stream.value, range: range.value, kind: kind.value === 'write' ? '' : kind.value },
      }
    case 'overview':
      return {
        view: 'overview',
        filters: { ...base, stream: stream.value === 'all' ? 'inbound' : stream.value, range: bucketRange.value },
      }
    default:
      return {
        view: view.value,
        filters: { ...searchFilters(), hide_auto: view.value === 'requests' && hideAuto.value ? '1' : undefined, kind: kind.value },
      }
  }
})
watch(() => props.reloadNonce, refresh)

function openView(next: MonitorView) {
  traceTarget.value = undefined
  traceTrigger = undefined
  hideAuto.value = false
  visitQuery.value = { section: 'overview', range: '24h' }
  view.value = next
  traffic.value = next === 'calls' || next === 'exceptions' ? 'all' : 'viewer'
  stream.value = next === 'exceptions' ? 'all' : 'inbound'
  range.value = next === 'visits' ? '24h' : '1h'
  selectedRoute.value = undefined
  method.value = status.value = kind.value = keyword.value = draft.value = ''
}

function changeStream(next: MonitorStream | 'all') {
  selectedRoute.value = undefined
  stream.value = next
  traffic.value = view.value === 'overview' && next === 'inbound' ? 'viewer' : 'all'
}

function lookupArchive(direction: MonitorStream, operation: string, verb: string, provider: string) {
  const previous = { traffic: traffic.value, range: range.value }
  openView('exceptions')
  stream.value = direction
  traffic.value = previous.traffic
  range.value = previous.range
  selectedRoute.value = { operation, provider }
  method.value = verb
}

function lookup(direction: MonitorStream, term: string, verb?: string, provider?: string) {
  const previous = traffic.value
  openView(direction === 'inbound' ? 'requests' : 'calls')
  traffic.value = verb ? previous : 'all'
  if (verb) {
    selectedRoute.value = { operation: term, provider }
    method.value = verb
  } else {
    keyword.value = draft.value = term
  }
}

function download() {
  const blob = new Blob([exportRows(rows.value)], { type: 'application/json' })
  const anchor = document.createElement('a')
  anchor.href = URL.createObjectURL(blob)
  anchor.download = `monitor-${view.value}-${Date.now()}.json`
  anchor.click()
  window.setTimeout(() => URL.revokeObjectURL(anchor.href), 1000)
}
</script>

<template>
  <section class="space-y-4 rounded-2xl border border-slate-800 bg-slate-900 p-3 text-xs text-slate-400 sm:p-4">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <nav class="flex max-w-full items-center gap-1 overflow-auto rounded-xl bg-slate-950/70 p-1" aria-label="运行监控">
        <template v-for="(tab, id) in tabs" :key="id">
          <span v-if="id === 'visits' || id === 'requests'" class="shrink-0 px-2 text-[11px] text-slate-500" :class="{ 'border-l border-slate-700 ml-1': id === 'requests' }">{{ id === 'visits' ? '访问分析' : '技术监控' }}</span>
        <button @click="view !== id && openView(id)" :aria-pressed="view === id"
          class="inline-flex shrink-0 cursor-pointer items-center gap-1.5 rounded-lg px-3 py-2 font-medium"
          :class="view === id ? 'bg-teal-500/15 text-teal-200' : 'hover:text-white'"
        >
          <component :is="tab.icon" class="size-3.5" /> {{ tab.title }}
        </button>
        </template>
      </nav>
      <div class="flex flex-wrap items-center gap-3">
        <button v-if="archivePage === 1" class="inline-flex items-center gap-1 cursor-pointer text-slate-300 hover:text-white" @click="paused = !paused">
          <component :is="paused ? Play : Pause" class="size-3.5" /> {{ paused ? '继续' : '暂停' }}
        </button>
        <button class="inline-flex items-center gap-1 cursor-pointer text-slate-300 hover:text-white" :disabled="loading" @click="refresh">
          <RefreshCw class="size-3.5" :class="{ 'animate-spin': loading }" /> 刷新
        </button>
        <button
          v-if="hasDetails" :disabled="!rows.length" @click="download"
          class="inline-flex items-center gap-1 cursor-pointer text-slate-300 hover:text-white disabled:opacity-40"
        >
          <Download class="size-3.5" /> 导出脱敏 JSON
        </button>
      </div>
    </div>

    <div v-if="view !== 'visits'" class="flex flex-wrap items-center gap-2 text-slate-200 [&_select]:cursor-pointer [&_select]:rounded-lg [&_select]:border [&_select]:border-slate-700 [&_select]:bg-slate-950 [&_select]:px-2 [&_select]:py-2">
      <select
        v-if="history" :value="stream" aria-label="流向"
        @change="changeStream(($event.target as HTMLSelectElement).value as MonitorStream | 'all')"
      >
        <option v-if="view === 'exceptions'" value="all">全部流向</option>
        <option value="inbound">入站请求</option>
        <option value="outbound">外部调用</option>
      </select>
      <select v-model="traffic" aria-label="流量类型">
        <option v-for="(name, id) in trafficLabels" :key="id" :value="id">{{ name }}</option>
      </select>
      <select v-if="history" v-model="range" aria-label="时间范围">
        <option v-for="(name, id) in ranges" :key="id" :value="id">{{ name }}</option>
        <option v-if="view === 'exceptions'" value="30d">近 30 天</option>
      </select>
      <select v-if="live || view === 'exceptions'" v-model="kind" aria-label="记录类型">
        <option value="">全部类型</option>
        <option value="slow">慢请求 ≥ 1 秒</option>
        <option value="error">错误</option>
        <option v-if="live" value="write">写请求</option>
      </select>
      <label v-if="view === 'requests'" class="inline-flex cursor-pointer items-center gap-1.5 p-1">
        <input v-model="hideAuto" type="checkbox" class="accent-teal-400" /> 隐藏初始化、预取和轮询
      </label>
      <template v-if="searchable">
        <button
          v-if="selectedRoute" class="cursor-pointer rounded-lg bg-teal-500/15 px-2 py-2 font-mono text-teal-200 break-all"
          aria-label="清除精确接口筛选" @click="selectedRoute = undefined"
        >
          {{ selectedRoute.provider }} {{ selectedRoute.operation }} ×
        </button>
        <select v-model="method" aria-label="请求方法">
          <option value="">全部方法</option>
          <option v-for="verb in methods" :key="verb">{{ verb }}</option>
        </select>
        <input
          v-model.trim="status" list="monitor-status" maxlength="3" aria-label="状态码" placeholder="状态码" :aria-invalid="invalidStatus"
          class="w-24 rounded-lg border border-slate-700 bg-slate-950 px-2.5 py-2"
        />
        <datalist id="monitor-status">
          <option v-for="code in ['1xx', '2xx', '3xx', '4xx', '5xx', '200', '404', '409', '429', '500']" :key="code" :value="code" />
        </datalist>
        <input
          v-model="draft" type="search" maxlength="128" aria-label="搜索监控记录"
          :placeholder="view === 'exceptions' ? '路由、错误、请求或操作 ID、BV 号、任务 ID' : view === 'calls' ? '搜索服务商、操作、请求 ID、任务 ID' : '路由、请求 ID、BV 号、web、mobile 等'"
          class="min-w-0 grow basis-64 rounded-lg border border-slate-700 bg-slate-950 px-3 py-2"
          @keydown.enter="keyword = draft.trim()"
        />
        <template v-if="searchID">
          <button class="cursor-pointer py-2 text-teal-300 hover:underline" @click="showTrace({ request_id: searchID }, $event.currentTarget)">按请求 ID 查链路</button>
          <button class="cursor-pointer py-2 text-teal-300 hover:underline" @click="showTrace({ operation_id: searchID }, $event.currentTarget)">按操作 ID 查重试</button>
        </template>
      </template>
      <button class="cursor-pointer px-2 py-1 text-slate-400 hover:text-white" @click="openView(view)">重置筛选</button>
    </div>

    <div class="flex flex-wrap justify-between gap-2">
      <div class="flex items-center gap-1.5 tabular-nums">
        <span class="size-1.5 rounded-full" :class="error ? 'bg-rose-400' : paused || archivePage > 1 ? 'bg-amber-400' : 'bg-teal-400'" />
        {{ archivePage > 1 ? '历史翻页中，自动刷新已暂停' : paused ? '已暂停' : '每 ' + interval + ' 秒刷新' }}
        <span v-if="updatedAt">· 更新于 {{ localTime(updatedAt) }}</span>
      </div>
      <div v-if="live && proxyHealth" class="flex flex-wrap items-center gap-x-2 gap-y-1 tabular-nums">
        <span
          :role="proxyHealth.state === 'down' ? 'alert' : 'status'"
          class="inline-flex items-center gap-1 rounded-md px-2 py-1"
          :class="proxyHealth.state === 'down' ? 'bg-rose-500/15 text-rose-200'
            : proxyHealth.state === 'suspect' ? 'bg-amber-500/10 text-amber-200' : 'bg-teal-500/10 text-teal-200'"
        >
          <TriangleAlert v-if="proxyHealth.state !== 'up'" class="size-3.5" aria-hidden="true" />
          本机出站代理 TCP 端口{{ proxyHealth.state === 'down' ? '不可用' : proxyHealth.state === 'suspect' ? '复检中' : '可连接' }}
        </span>
        <span v-if="proxyHealth.state !== 'up'">
          <template v-if="proxyHealth.failed_since">自 {{ localTime(proxyHealth.failed_since) }} 起</template>
          连续失败 {{ proxyHealth.consecutive_failures }} 次
        </span>
        <span v-else-if="proxyHealth.recovered_at">最近恢复 {{ localTime(proxyHealth.recovered_at) }}</span>
        <span>检测于 {{ localTime(proxyHealth.checked_at) }}</span>
      </div>
      <span v-if="visits?.section === 'overview' && visits.data.trend.length">
        统计时段 {{ localTime(visits.data.trend[0].start_unix * 1000) }} 至 {{ localTime(visits.data.as_of) }}
      </span>
      <span v-if="live">当前进程 · 已显示 {{ rows.length }} 条，最多保留 {{ rowLimit }} 条</span>
      <span v-if="view === 'active'">当前进程 · 共 {{ activeTotal }} 条在途，显示 {{ rows.length }} 条</span>
      <div v-if="view === 'exceptions'" class="flex flex-wrap items-center gap-3 [&_button]:cursor-pointer [&_button]:text-teal-300 [&_button:disabled]:cursor-default [&_button:disabled]:text-slate-600">
        <span>第 {{ archivePage }} 页 · 本页 {{ rows.length }} 条</span>
        <button v-if="archivePage > 1" :disabled="loading" @click="moveArchive('latest')">回到最新</button>
        <button :disabled="loading || archivePage === 1" @click="moveArchive('newer')">上一页</button>
        <button :disabled="loading || !nextArchive" @click="moveArchive('older')">下一页</button>
      </div>
    </div>

    <p v-if="searchable && invalidStatus" role="status" class="text-amber-300">
      状态码筛选暂未生效，请输入 100 到 599 或 1xx 到 5xx。
    </p>
    <div v-if="error" role="alert" class="rounded-lg bg-rose-500/10 px-3 py-2 text-rose-300">
      读取失败 · {{ error }} <span v-if="updatedAt">（保留上次成功结果）</span>
    </div>
    <div v-if="restarted || missed || dropped || overview?.flush_failed || overview?.archive_dropped" role="status" class="space-y-1 rounded-lg bg-amber-500/10 px-3 py-2 text-amber-200">
      <p v-if="restarted">实时游标已失效，已清空旧记录并重新读取。</p>
      <p v-if="missed">缓冲区已覆盖 {{ missed }} 条未读记录，其中符合筛选条件的数量未知。</p>
      <p v-if="dropped">本次启动以来监控累计丢弃 {{ dropped }} 条记录，统计可能不完整。</p>
      <p v-if="overview?.archive_dropped">汇总或异常留档累计丢弃 {{ overview.archive_dropped }} 条。</p>
      <p v-if="overview?.flush_failed">最近一次监控写入失败，汇总数据可能有延迟。</p>
    </div>

    <MonitorTrace v-if="traceTarget" :target="traceTarget" @close="closeTrace" />
    <MonitorSummary v-if="query.view === 'overview' && overview" :data="overview" :stream="query.filters.stream" @lookup="lookup" @exceptions="lookupArchive" />
    <VisitExplorer v-else-if="view === 'visits'" v-model="visitQuery" :result="visits" :loading="loading" />
    <MonitorRows v-else-if="rows.length" :key="archivePage" :rows="rows" :active="view === 'active'" :archived="view === 'exceptions'" :updated-at="updatedAt" @lookup="lookup" @trace="showTrace" />
    <div v-else-if="!error" class="rounded-xl border border-dashed border-slate-700 py-12 text-center">
      {{ !updatedAt && loading ? '正在读取…' : view === 'active' ? '当前没有在途请求' : '暂无符合条件的记录' }}
    </div>

    <p class="leading-5 text-[11px]">
      <span v-if="view === 'visits'">仅统计观众网页匿名上报的操作，已排除管理端口和本机直连。无法据此判断观看人数或是否播放成功。明细时间及自然日按 UTC+8 显示，小时趋势按浏览器本地时间显示。</span>
      <span v-else-if="view === 'calls'">每次外部调用及重试单独记录。关联查询仅覆盖当前进程还保留的明细。</span>
      <span v-else-if="view === 'exceptions'">慢请求保留 7 天，错误保留 30 天。4xx 明细每进程每分钟最多留存 20 条。每页最多 100 条，导出仅包含本页。</span>
      <span v-else>管理端口和本机直连的业务请求归入「管理」。观众请求数仅统计到达服务端的请求，不代表观看人数或播放次数。</span>
      <span v-if="hasDetails">点击行查看脱敏详情。时间为本地时间，「—」表示未采集或不适用。</span>
    </p>
  </section>
</template>
