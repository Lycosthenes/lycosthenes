<script setup lang="ts">
import AdminTaskDiagnostics from './AdminTaskDiagnostics.vue'
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  Activity,
  AlertTriangle,
  Bell,
  Bot,
  Check,
  CheckCheck,
  ChevronDown,
  ChevronUp,
  ExternalLink,
  History,
  ListChecks,
  Loader2,
  Pause,
  Play,
  Plus,
  Radio,
  RefreshCw,
  RotateCcw,
  Search,
  Settings,
  ShieldAlert,
  Square,
  Trash2,
} from 'lucide-vue-next'
import {
  api,
  type AIDraftSegment,
  type AdminTaskAIJobRow,
  type AdminTasksOverview,
  type SyncTaskRunItem,
  type SystemAlertItem,
} from '../../api/client'
import { formatTimestamp } from '../../utils/format'

const props = defineProps<{
  initialSubTab?: 'ai_queue' | 'sync_runs' | 'alerts'
}>()

const emit = defineEmits<{
  (e: 'toast', payload: { type: 'ok' | 'err'; text: string }): void
  (e: 'refresh-overview'): void
  (e: 'jump-config', sub: 'ai' | 'overview'): void
}>()

const subTab = ref<'ai_queue' | 'sync_runs' | 'alerts'>(props.initialSubTab || 'ai_queue')
const loading = ref(false)
const overview = ref<AdminTasksOverview | null>(null)
const aiJobs = ref<AdminTaskAIJobRow[]>([])
const syncRuns = ref<SyncTaskRunItem[]>([])
const alerts = ref<SystemAlertItem[]>([])
const unackedAlerts = ref(0)

const aiStatusFilter = ref<'all' | 'active' | 'running' | 'queued' | 'done' | 'failed' | 'canceled'>('all')
const aiGroupMode = ref<'session' | 'flat'>('session')
const aiQuery = ref('')

// 按 session_id 记住“历史尝试”折叠展开状态（重试换了新 job.id 也不会意外折叠）
const expandedHistorySessionIds = ref<Record<number, boolean>>({})
function toggleSessionHistory(sessionId: number) {
  expandedHistorySessionIds.value[sessionId] = !expandedHistorySessionIds.value[sessionId]
}
function countFailedAttempts(history?: { status: string }[]): number {
  if (!history || history.length === 0) return 0
  return history.filter((h) => h.status === 'failed').length
}

// 批量入队面板
const showEnqueuePanel = ref(false)
const enqueueMode = ref<'recent' | 'ids'>('recent')
const enqueueRecentCount = ref(10)
const enqueueSessionIdsText = ref('')
const enqueueOnlySettled = ref(true)
const enqueueSkipAIDrafts = ref(true)
const enqueueIgnoreBudget = ref(false)
const enqueueBusy = ref(false)

const syncBusyMode = ref('')
const actionBusy = ref('')

// 展开查看 AI 任务草稿明细与内部识别日志 (evidence)
const expandedJobIds = ref<Record<number, boolean>>({})
const jobDraftsMap = ref<Record<number, AIDraftSegment[]>>({})
const jobDraftsLoading = ref<Record<number, boolean>>({})

async function toggleJobDrafts(jobId: number) {
  if (expandedJobIds.value[jobId]) {
    expandedJobIds.value[jobId] = false
    return
  }
  expandedJobIds.value[jobId] = true
  if (jobDraftsMap.value[jobId]) return
  jobDraftsLoading.value[jobId] = true
  try {
    const res = await api.admin.getAIJobDrafts(jobId)
    jobDraftsMap.value[jobId] = res.drafts || []
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '加载草稿日志失败' })
    expandedJobIds.value[jobId] = false
  } finally {
    jobDraftsLoading.value[jobId] = false
  }
}

function draftStatusLabel(status?: string): { text: string; cls: string } {
  switch (status) {
    case 'adopted':
      return { text: '已采纳', cls: 'bg-emerald-500/15 text-emerald-300 border-emerald-500/30' }
    case 'dismissed':
      return { text: '已跳过', cls: 'bg-slate-800 text-slate-400 border-slate-700' }
    default:
      return { text: '草稿', cls: 'bg-sky-500/15 text-sky-300 border-sky-500/30' }
  }
}

let pollTimer: number | null = null

watch(
  () => props.initialSubTab,
  (v) => {
    if (v) subTab.value = v
  }
)

const hasActiveTasks = computed(() => {
  const q = overview.value?.ai_queue
  const s = overview.value?.sync_status
  return Boolean((q && (q.running_count > 0 || q.queued_count > 0)) || s?.running)
})

function fmtDuration(ms?: number, start?: string, end?: string): string {
  let sec = 0
  if (ms && ms > 0) {
    sec = Math.round(ms / 1000)
  } else if (start) {
    const s = new Date(start).getTime()
    const e = end ? new Date(end).getTime() : Date.now()
    if (!Number.isNaN(s) && !Number.isNaN(e) && e >= s) {
      sec = Math.round((e - s) / 1000)
    }
  }
  if (sec < 60) return `${sec}s`
  const m = Math.floor(sec / 60)
  const r = sec % 60
  return `${m}m${r}s`
}

function fmtTokens(n: number): string {
  if (!n) return '0'
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}K`
  return String(n)
}

function syncKindLabel(kind?: string): string {
  switch (kind) {
    case 'latest':
      return '拉取最新直播'
    case 'older':
      return '回溯更早历史'
    case 'catchup_backup':
      return '补齐第三方源'
    case 'refresh_updating':
      return '连载追更分P'
    case 'reconcile_recent':
      return '近 30 天对账'
    case 'reconcile_full':
      return '全量对账'
    default:
      return kind || '未知任务'
  }
}

function triggerLabel(t?: string): string {
  switch (t) {
    case 'startup':
      return '启动自动'
    case 'periodic':
      return '定时巡检'
    case 'auto':
      return '同步触发'
    case 'batch':
      return '批量队列'
    case 'retry':
      return '失败重试'
    case 'admin_manual':
    case 'manual':
      return '手动触发'
    case 'auto_or_manual':
      return '定时/手动'
    default:
      return t || '定时/手动'
  }
}

function jobStatusMeta(st: string): { label: string; cls: string } {
  switch (st) {
    case 'running':
      return { label: '分析中', cls: 'bg-sky-500/20 border-sky-400/50 text-sky-200' }
    case 'queued':
      return { label: '排队中', cls: 'bg-indigo-500/20 border-indigo-400/45 text-indigo-200' }
    case 'done':
      return { label: '已完成', cls: 'bg-emerald-500/15 border-emerald-500/40 text-emerald-300' }
    case 'failed':
      return { label: '失败', cls: 'bg-rose-500/20 border-rose-500/45 text-rose-200' }
    case 'canceled':
      return { label: '已取消', cls: 'bg-slate-800 border-slate-700 text-slate-400' }
    default:
      return { label: st, cls: 'bg-slate-800 border-slate-700 text-slate-300' }
  }
}

async function loadAll(silent = false) {
  if (!silent) loading.value = true
  try {
    const [ov, jobsRes, alertsRes] = await Promise.all([
      api.admin.getTasksOverview(),
      api.admin.listTaskAIJobs({
        status: aiStatusFilter.value,
        q: aiQuery.value.trim(),
        group: aiGroupMode.value,
        limit: 80,
      }),
      api.admin.listAlerts(50),
    ])
    overview.value = ov
    syncRuns.value = ov.sync_runs || []
    aiJobs.value = jobsRes.items || []
    alerts.value = alertsRes.alerts || []
    unackedAlerts.value = alertsRes.unacked_count || 0
  } catch (e: any) {
    if (!silent) emit('toast', { type: 'err', text: e?.message || '加载任务中心失败' })
  } finally {
    if (!silent) loading.value = false
  }
}

async function reloadJobsOnly() {
  try {
    const jobsRes = await api.admin.listTaskAIJobs({
      status: aiStatusFilter.value,
      q: aiQuery.value.trim(),
      group: aiGroupMode.value,
      limit: 80,
    })
    aiJobs.value = jobsRes.items || []
    if (overview.value) overview.value.ai_queue = jobsRes.queue
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '加载 AI 任务列表失败' })
  }
}

async function togglePauseQueue() {
  if (!overview.value) return
  const nextPaused = !overview.value.ai_queue.paused
  actionBusy.value = 'pause'
  try {
    const res = await api.admin.setAIQueuePause(nextPaused)
    overview.value.ai_queue = res.queue
    emit('toast', { type: 'ok', text: nextPaused ? '已暂停 AI 队列消费（运行中任务将自然结束）' : '已恢复 AI 队列消费' })
    await loadAll(true)
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '操作失败' })
  } finally {
    actionBusy.value = ''
  }
}

async function submitBatchEnqueue() {
  enqueueBusy.value = true
  try {
    let payload: Parameters<typeof api.admin.enqueueAITasks>[0]
    if (enqueueMode.value === 'ids') {
      const ids = enqueueSessionIdsText.value
        .split(/[\s,，;]+/)
        .map((x) => Number(x.trim()))
        .filter((n) => Number.isInteger(n) && n > 0)
      if (ids.length === 0) {
        emit('toast', { type: 'err', text: '请输入至少一个有效的场次 ID' })
        return
      }
      payload = {
        session_ids: ids,
        ignore_budget: enqueueIgnoreBudget.value,
        trigger: 'batch',
      }
    } else {
      payload = {
        recent_untagged: Math.min(50, Math.max(1, Number(enqueueRecentCount.value) || 10)),
        only_settled: enqueueOnlySettled.value,
        skip_with_ai_drafts: enqueueSkipAIDrafts.value,
        ignore_budget: enqueueIgnoreBudget.value,
        trigger: 'batch',
      }
    }
    const res = await api.admin.enqueueAITasks(payload)
    if (res.result.enqueued === 0) {
      emit('toast', { type: 'err', text: res.result.skip_reason || `未入队任何场次（已跳过 ${res.result.skipped} 场）` })
    } else {
      emit('toast', {
        type: 'ok',
        text: `已将 ${res.result.enqueued} 场加入 AI 识别队列${res.result.skipped > 0 ? `（跳过 ${res.result.skipped} 场）` : ''}`,
      })
      showEnqueuePanel.value = false
      enqueueSessionIdsText.value = ''
    }
    await loadAll(true)
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '批量入队失败' })
  } finally {
    enqueueBusy.value = false
  }
}

async function handleCancelJob(job: AdminTaskAIJobRow) {
  if (!confirm(`确认取消任务 #${job.id}（场次 #${job.session_id} ${job.stream_date || ''}）？`)) return
  actionBusy.value = `cancel-${job.id}`
  try {
    await api.admin.cancelAITask(job.id)
    emit('toast', { type: 'ok', text: `已取消任务 #${job.id}` })
    await loadAll(true)
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '取消任务失败' })
  } finally {
    actionBusy.value = ''
  }
}

async function handleRetryJob(job: AdminTaskAIJobRow) {
  actionBusy.value = `retry-${job.id}`
  try {
    const res = await api.admin.retryAITask(job.id, false)
    const label = job.stream_date || `场次 #${job.session_id}`
    const att = res.job.attempt || (job.attempt ? job.attempt + 1 : 2)
    emit('toast', { type: 'ok', text: `已重新开始 ${label}（第 ${att} 次尝试 · #${res.job.id}）` })
    await loadAll(true)
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '重试任务失败' })
  } finally {
    actionBusy.value = ''
  }
}

async function handleRetryAllFailed() {
  if (!confirm('确认将近期失败的 AI 任务按场次去重后一键重新入队（最多 20 场）？')) return
  actionBusy.value = 'retry-failed'
  try {
    const res = await api.admin.retryFailedAITasks({ limit: 20 })
    if (res.result.enqueued === 0) {
      emit('toast', { type: 'err', text: res.result.skip_reason || '没有需要重试的失败任务' })
    } else {
      emit('toast', { type: 'ok', text: `已将 ${res.result.enqueued} 场失败任务重新入队` })
    }
    await loadAll(true)
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '批量重试失败' })
  } finally {
    actionBusy.value = ''
  }
}

async function handleClearQueued() {
  if (!confirm('确认清空当前全部尚未执行的排队任务？')) return
  actionBusy.value = 'clear-queued'
  try {
    const res = await api.admin.clearQueuedAITasks()
    emit('toast', { type: 'ok', text: `已清空 ${res.canceled} 条排队任务` })
    await loadAll(true)
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '清空队列失败' })
  } finally {
    actionBusy.value = ''
  }
}

async function handleResetBreaker() {
  actionBusy.value = 'reset-breaker'
  try {
    await api.admin.resetAIBreaker()
    emit('toast', { type: 'ok', text: 'AI 熔断器已解除，可恢复队列继续执行' })
    await loadAll(true)
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '解除熔断失败' })
  } finally {
    actionBusy.value = ''
  }
}

async function triggerSync(
  mode: 'latest' | 'older' | 'catchup_backup' | 'refresh_updating' | 'reconcile_recent' | 'reconcile_full'
) {
  if (mode === 'reconcile_full' && !confirm('全量对账将分页扫描主播及第三方全部历史视频（约需数分钟），确认发起？')) {
    return
  }
  syncBusyMode.value = mode
  try {
    await api.admin.triggerSync(mode, mode === 'older' ? 20 : 12)
    emit('toast', { type: 'ok', text: `${syncKindLabel(mode)} 执行完成` })
    await loadAll(true)
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || `${syncKindLabel(mode)} 失败` })
    await loadAll(true)
  } finally {
    syncBusyMode.value = ''
  }
}

async function ackAlert(id: number) {
  try {
    await api.admin.ackAlert(id)
    const row = alerts.value.find((a) => a.id === id)
    if (row && !row.acknowledged) {
      row.acknowledged = true
      unackedAlerts.value = Math.max(0, unackedAlerts.value - 1)
    }
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '确认告警失败' })
  }
}

async function ackAllAlerts() {
  try {
    await api.admin.ackAllAlerts()
    alerts.value.forEach((a) => (a.acknowledged = true))
    unackedAlerts.value = 0
    emit('toast', { type: 'ok', text: '已将全部未读告警标记为已读' })
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '操作失败' })
  }
}

onMounted(() => {
  loadAll()
  pollTimer = window.setInterval(() => {
    if (hasActiveTasks.value || syncBusyMode.value) {
      loadAll(true)
    }
  }, 4000)
})

onUnmounted(() => {
  if (pollTimer !== null) {
    window.clearInterval(pollTimer)
    pollTimer = null
  }
})
</script>

<template>
  <div class="space-y-4">
    <!-- 顶部两张实时引擎调度卡：AI 识别队列 + B站同步对账引擎 -->
    <div class="grid grid-cols-1 lg:grid-cols-2 gap-4">
      <!-- 卡 1：AI 识别队列调度 -->
      <div class="rounded-2xl bg-slate-900 border border-slate-800 p-4 space-y-3">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-2">
            <Bot class="w-4 h-4 text-violet-400" />
            <h3 class="text-sm font-bold text-white">AI 视觉识别队列</h3>
            <span
              v-if="overview?.ai_status?.circuit_broken"
              class="px-2 py-0.5 rounded-full text-[10px] font-bold bg-rose-500/20 border border-rose-500/40 text-rose-200"
            >
              已熔断
            </span>
            <span
              v-else-if="overview?.ai_queue?.paused"
              class="px-2 py-0.5 rounded-full text-[10px] font-bold bg-amber-500/20 border border-amber-500/40 text-amber-200"
            >
              队列已暂停
            </span>
            <span
              v-else-if="(overview?.ai_queue?.running_count || 0) > 0"
              class="px-2 py-0.5 rounded-full text-[10px] font-bold bg-emerald-500/20 border border-emerald-500/40 text-emerald-300 inline-flex items-center gap-1"
            >
              <span class="w-1.5 h-1.5 rounded-full bg-emerald-400 animate-pulse" />
              运行中 {{ overview?.ai_queue?.running_count }}
            </span>
            <span
              v-else
              class="px-2 py-0.5 rounded-full text-[10px] bg-slate-800 border border-slate-700 text-slate-400"
            >
              {{ overview?.ai_status?.configured ? '空闲待命' : '未配置引擎' }}
            </span>
          </div>

          <button
            @click="emit('jump-config', 'ai')"
            class="text-[11px] text-sky-400 hover:text-sky-300 inline-flex items-center gap-1 cursor-pointer"
          >
            <Settings class="w-3 h-3" /> 引擎与预算设置
          </button>
        </div>

        <div class="grid grid-cols-4 gap-2 text-center">
          <div class="rounded-xl bg-slate-950/80 border border-slate-800/80 p-2">
            <div class="text-[10px] text-slate-500">运行中</div>
            <div class="text-base font-bold text-sky-400 tabular-nums">{{ overview?.ai_queue?.running_count || 0 }}</div>
          </div>
          <div class="rounded-xl bg-slate-950/80 border border-slate-800/80 p-2">
            <div class="text-[10px] text-slate-500">排队中</div>
            <div class="text-base font-bold text-indigo-300 tabular-nums">{{ overview?.ai_queue?.queued_count || 0 }}</div>
          </div>
          <div class="rounded-xl bg-slate-950/80 border border-slate-800/80 p-2">
            <div class="text-[10px] text-slate-500">24h 完成</div>
            <div class="text-base font-bold text-emerald-400 tabular-nums">{{ overview?.ai_queue?.done_24h || 0 }}</div>
          </div>
          <div
            class="rounded-xl bg-slate-950/80 border border-slate-800/80 p-2"
            :title="`24h 内共记录 ${overview?.ai_queue?.failed_24h || 0} 次失败执行；此处仅统计最新状态仍为失败的场次`"
          >
            <div class="text-[10px] text-slate-500">待处理失败</div>
            <div
              class="text-base font-bold tabular-nums"
              :class="(overview?.ai_queue?.unresolved_failed ?? overview?.ai_queue?.failed_24h ?? 0) > 0 ? 'text-rose-400' : 'text-slate-400'"
            >
              {{ overview?.ai_queue?.unresolved_failed ?? overview?.ai_queue?.failed_24h ?? 0 }}
            </div>
          </div>
        </div>

        <div v-if="overview?.ai_quota" class="text-[11px] text-slate-400 flex flex-wrap items-center justify-between gap-2 bg-slate-950/60 px-3 py-2 rounded-xl border border-slate-800/70">
          <span>
            引擎：<strong class="text-slate-200">{{ overview.ai_status?.provider || 'disabled' }}</strong>
            <span v-if="overview.ai_status?.model" class="text-slate-500"> ({{ overview.ai_status.model }})</span>
          </span>
          <span class="tabular-nums">
            今日 {{ overview.ai_quota.today.jobs }} 次 · {{ fmtTokens(overview.ai_quota.today.total_tokens) }} tok ·
            {{ overview.ai_quota.currency }}{{ overview.ai_quota.today.cost.toFixed(3) }}
          </span>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          <button
            @click="showEnqueuePanel = !showEnqueuePanel; subTab = 'ai_queue'"
            class="px-3 py-1.5 rounded-lg bg-violet-600 hover:bg-violet-500 text-xs font-semibold text-white inline-flex items-center gap-1.5 cursor-pointer"
          >
            <Plus class="w-3.5 h-3.5" /> 批量入队识别
          </button>
          <button
            @click="togglePauseQueue"
            :disabled="actionBusy === 'pause'"
            class="px-2.5 py-1.5 rounded-lg border text-xs font-semibold inline-flex items-center gap-1.5 cursor-pointer disabled:opacity-50"
            :class="
              overview?.ai_queue?.paused
                ? 'bg-emerald-500/20 border-emerald-500/40 text-emerald-200 hover:bg-emerald-500/30'
                : 'bg-slate-800 border-slate-700 text-slate-200 hover:bg-slate-700'
            "
          >
            <Play v-if="overview?.ai_queue?.paused" class="w-3.5 h-3.5" />
            <Pause v-else class="w-3.5 h-3.5" />
            <span>{{ overview?.ai_queue?.paused ? '恢复队列' : '暂停队列' }}</span>
          </button>
          <button
            v-if="overview?.ai_status?.circuit_broken"
            @click="handleResetBreaker"
            :disabled="actionBusy === 'reset-breaker'"
            class="px-2.5 py-1.5 rounded-lg bg-rose-600 hover:bg-rose-500 text-xs font-semibold text-white inline-flex items-center gap-1 cursor-pointer"
          >
            <ShieldAlert class="w-3.5 h-3.5" /> 解除熔断
          </button>
          <button
            @click="handleRetryAllFailed"
            :disabled="actionBusy === 'retry-failed'"
            class="px-2.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700 text-xs text-amber-200 inline-flex items-center gap-1 cursor-pointer disabled:opacity-50"
          >
            <RotateCcw class="w-3.5 h-3.5" /> 重试失败
          </button>
          <button
            v-if="(overview?.ai_queue?.queued_count || 0) > 0"
            @click="handleClearQueued"
            :disabled="actionBusy === 'clear-queued'"
            class="px-2.5 py-1.5 rounded-lg bg-slate-900 hover:bg-rose-950/60 border border-rose-500/30 text-xs text-rose-300 inline-flex items-center gap-1 cursor-pointer"
          >
            <Trash2 class="w-3.5 h-3.5" /> 清空排队
          </button>
        </div>
      </div>

      <!-- 卡 2：B站同步与对账引擎 -->
      <div class="rounded-2xl bg-slate-900 border border-slate-800 p-4 space-y-3">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-2">
            <Radio class="w-4 h-4 text-sky-400" />
            <h3 class="text-sm font-bold text-white">B站同步与对账调度</h3>
            <span
              v-if="overview?.sync_status?.running || syncBusyMode"
              class="px-2 py-0.5 rounded-full text-[10px] font-bold bg-sky-500/20 border border-sky-400/50 text-sky-200 inline-flex items-center gap-1"
            >
              <Loader2 class="w-3 h-3 animate-spin" />
              {{ syncKindLabel(syncBusyMode || overview?.sync_status?.current_task_kind) }}
            </span>
            <span
              v-else
              class="px-2 py-0.5 rounded-full text-[10px] bg-slate-800 border border-slate-700 text-slate-400"
            >
              {{ overview?.sync_status?.auto_sync_enabled ? `每 ${overview.sync_status.interval_minutes}m 自动巡检` : '自动巡检已暂停' }}
            </span>
          </div>

          <button
            @click="emit('jump-config', 'overview')"
            class="text-[11px] text-sky-400 hover:text-sky-300 inline-flex items-center gap-1 cursor-pointer"
          >
            <Settings class="w-3 h-3" /> 同步策略与源
          </button>
        </div>

        <div class="grid grid-cols-3 gap-2 text-center">
          <div class="rounded-xl bg-slate-950/80 border border-slate-800/80 p-2">
            <div class="text-[10px] text-slate-500">连载追更中</div>
            <div class="text-base font-bold text-sky-300 tabular-nums">{{ overview?.sync_status?.updating_videos || 0 }}</div>
          </div>
          <div class="rounded-xl bg-slate-950/80 border border-slate-800/80 p-2">
            <div class="text-[10px] text-slate-500">待打标场次</div>
            <div class="text-base font-bold text-amber-300 tabular-nums">{{ overview?.sync_status?.untagged_sessions || 0 }}</div>
          </div>
          <div class="rounded-xl bg-slate-950/80 border border-slate-800/80 p-2">
            <div class="text-[10px] text-slate-500">缺第三方源</div>
            <div class="text-base font-bold text-orange-300 tabular-nums">{{ overview?.sync_status?.missing_backup_sessions || 0 }}</div>
          </div>
        </div>

        <div class="flex flex-wrap items-center gap-1.5">
          <button
            @click="triggerSync('latest')"
            :disabled="Boolean(syncBusyMode) || overview?.sync_status?.running"
            class="px-2.5 py-1.5 rounded-lg bg-sky-600/25 hover:bg-sky-600/40 border border-sky-500/40 text-xs font-semibold text-sky-200 disabled:opacity-50 cursor-pointer"
          >
            拉取最新
          </button>
          <button
            @click="triggerSync('older')"
            :disabled="Boolean(syncBusyMode) || overview?.sync_status?.running"
            class="px-2.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700 text-xs text-slate-200 disabled:opacity-50 cursor-pointer"
          >
            回溯历史 (+20场)
          </button>
          <button
            @click="triggerSync('catchup_backup')"
            :disabled="Boolean(syncBusyMode) || overview?.sync_status?.running"
            class="px-2.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700 text-xs text-slate-200 disabled:opacity-50 cursor-pointer"
          >
            补第三方源
          </button>
          <button
            @click="triggerSync('refresh_updating')"
            :disabled="Boolean(syncBusyMode) || overview?.sync_status?.running"
            class="px-2.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700 text-xs text-emerald-200 disabled:opacity-50 cursor-pointer"
          >
            刷新追更分P
          </button>
          <button
            @click="triggerSync('reconcile_recent')"
            :disabled="Boolean(syncBusyMode) || overview?.sync_status?.running"
            class="px-2.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700 text-xs text-indigo-200 disabled:opacity-50 cursor-pointer"
          >
            近 30 天对账
          </button>
          <button
            @click="triggerSync('reconcile_full')"
            :disabled="Boolean(syncBusyMode) || overview?.sync_status?.running"
            class="px-2.5 py-1.5 rounded-lg bg-slate-900 hover:bg-slate-800 border border-slate-700 text-xs text-slate-400 hover:text-slate-200 disabled:opacity-50 cursor-pointer"
          >
            全量对账
          </button>
        </div>
      </div>
    </div>

    <AdminTaskDiagnostics v-if="overview?.diagnostics" :stats="overview.diagnostics" />

    <!-- 批量入队折叠表单 -->
    <div
      v-if="showEnqueuePanel"
      class="rounded-2xl bg-violet-950/25 border border-violet-500/40 p-4 space-y-3 text-xs"
    >
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="font-bold text-violet-200 flex items-center gap-1.5">
          <Plus class="w-4 h-4" /> 批量发起 AI 视觉识别任务（串行有序消费，自动受每日预算护栏约束）
        </div>
        <button @click="showEnqueuePanel = false" class="text-slate-400 hover:text-white cursor-pointer">收起</button>
      </div>

      <div class="flex flex-wrap items-center gap-3">
        <div class="inline-flex rounded-lg bg-slate-950 border border-slate-800 p-0.5">
          <button
            @click="enqueueMode = 'recent'"
            class="px-2.5 py-1 rounded-md font-semibold cursor-pointer"
            :class="enqueueMode === 'recent' ? 'bg-violet-500/25 text-violet-200' : 'text-slate-400'"
          >
            按最新未打标场次自动选取
          </button>
          <button
            @click="enqueueMode = 'ids'"
            class="px-2.5 py-1 rounded-md font-semibold cursor-pointer"
            :class="enqueueMode === 'ids' ? 'bg-violet-500/25 text-violet-200' : 'text-slate-400'"
          >
            指定场次 ID
          </button>
        </div>

        <template v-if="enqueueMode === 'recent'">
          <label class="inline-flex items-center gap-1.5 text-slate-300">
            <span>入队场次数量 (1~50)：</span>
            <input
              v-model.number="enqueueRecentCount"
              type="number"
              min="1"
              max="50"
              class="w-20 px-2 py-1 rounded-lg bg-slate-950 border border-slate-700 text-white"
            />
          </label>
          <label class="inline-flex items-center gap-1.5 text-slate-300 cursor-pointer">
            <input v-model="enqueueOnlySettled" type="checkbox" class="rounded bg-slate-950 border-slate-600" />
            <span>仅已封口（跳过连载中）</span>
          </label>
          <label class="inline-flex items-center gap-1.5 text-slate-300 cursor-pointer">
            <input v-model="enqueueSkipAIDrafts" type="checkbox" class="rounded bg-slate-950 border-slate-600" />
            <span>跳过已有 AI 草稿</span>
          </label>
        </template>

        <template v-else>
          <input
            v-model="enqueueSessionIdsText"
            type="text"
            placeholder="输入场次 ID，空格或逗号分隔，如：1920, 1918, 1915"
            class="flex-1 min-w-[260px] px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-700 text-white font-mono"
          />
        </template>

        <label class="inline-flex items-center gap-1.5 text-amber-300 cursor-pointer">
          <input v-model="enqueueIgnoreBudget" type="checkbox" class="rounded bg-slate-950 border-slate-600" />
          <span>忽略预算上限</span>
        </label>

        <button
          @click="submitBatchEnqueue"
          :disabled="enqueueBusy"
          class="px-4 py-1.5 rounded-lg bg-violet-600 hover:bg-violet-500 disabled:opacity-50 font-semibold text-white cursor-pointer"
        >
          {{ enqueueBusy ? '入队中...' : '确认加入队列' }}
        </button>
      </div>
    </div>

    <!-- 任务中心二级视图切换 -->
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div class="inline-flex rounded-xl bg-slate-900 border border-slate-800 p-1 text-xs">
        <button
          @click="subTab = 'ai_queue'"
          class="px-3 py-1.5 rounded-lg font-semibold inline-flex items-center gap-1.5 cursor-pointer"
          :class="subTab === 'ai_queue' ? 'bg-violet-500/20 text-violet-200' : 'text-slate-400 hover:text-white'"
        >
          <ListChecks class="w-3.5 h-3.5" />
          <span>AI 识别队列 ({{ aiJobs.length }})</span>
        </button>
        <button
          @click="subTab = 'sync_runs'"
          class="px-3 py-1.5 rounded-lg font-semibold inline-flex items-center gap-1.5 cursor-pointer"
          :class="subTab === 'sync_runs' ? 'bg-sky-500/20 text-sky-200' : 'text-slate-400 hover:text-white'"
        >
          <Activity class="w-3.5 h-3.5" />
          <span>同步与对账流水 ({{ syncRuns.length }})</span>
        </button>
        <button
          @click="subTab = 'alerts'"
          class="px-3 py-1.5 rounded-lg font-semibold inline-flex items-center gap-1.5 cursor-pointer"
          :class="subTab === 'alerts' ? 'bg-amber-500/20 text-amber-200' : 'text-slate-400 hover:text-white'"
        >
          <Bell class="w-3.5 h-3.5" />
          <span>系统告警</span>
          <span
            v-if="unackedAlerts > 0"
            class="px-1.5 py-0.5 rounded-full text-[10px] font-bold bg-amber-500 text-slate-950 leading-none"
          >
            {{ unackedAlerts }}
          </span>
        </button>
      </div>

      <button
        @click="loadAll()"
        :disabled="loading"
        class="px-3 py-1.5 rounded-lg bg-slate-900 hover:bg-slate-800 border border-slate-800 text-xs text-slate-300 inline-flex items-center gap-1.5 cursor-pointer"
      >
        <RefreshCw class="w-3.5 h-3.5" :class="loading ? 'animate-spin' : ''" />
        <span>刷新状态</span>
      </button>
    </div>

    <!-- 子视图 1：AI 识别队列 -->
    <div v-if="subTab === 'ai_queue'" class="space-y-3">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex flex-wrap items-center gap-1.5 text-xs">
          <button
            v-for="opt in [
              { k: 'all', label: '全部' },
              { k: 'active', label: '运行+排队' },
              { k: 'running', label: '运行中' },
              { k: 'queued', label: '排队中' },
              { k: 'failed', label: '失败' },
              { k: 'done', label: '已完成' },
              { k: 'canceled', label: '已取消' },
            ]"
            :key="opt.k"
            @click="aiStatusFilter = opt.k as any; reloadJobsOnly()"
            class="px-2.5 py-1 rounded-lg border transition cursor-pointer"
            :class="
              aiStatusFilter === opt.k
                ? 'bg-violet-500/20 border-violet-400/50 text-violet-200 font-semibold'
                : 'bg-slate-900 border-slate-800 text-slate-400 hover:text-white'
            "
          >
            {{ opt.label }}
          </button>
        </div>

        <div class="flex flex-wrap items-center gap-2">
          <div class="inline-flex rounded-lg bg-slate-900 border border-slate-800 p-0.5 text-[11px]">
            <button
              @click="aiGroupMode = 'session'; reloadJobsOnly()"
              class="px-2.5 py-1 rounded-md transition cursor-pointer"
              :class="
                aiGroupMode === 'session'
                  ? 'bg-violet-500/20 text-violet-200 font-semibold'
                  : 'text-slate-400 hover:text-white'
              "
              title="每个场次只展示最新一条状态，之前的失败/重试折叠在卡片内"
            >
              按场次合并
            </button>
            <button
              @click="aiGroupMode = 'flat'; reloadJobsOnly()"
              class="px-2.5 py-1 rounded-md transition cursor-pointer"
              :class="
                aiGroupMode === 'flat'
                  ? 'bg-violet-500/20 text-violet-200 font-semibold'
                  : 'text-slate-400 hover:text-white'
              "
              title="平铺展示每一次历史执行与重试血缘"
            >
              全部流水
            </button>
          </div>

          <div class="relative">
            <Search class="w-3.5 h-3.5 text-slate-500 absolute left-2.5 top-1/2 -translate-y-1/2" />
            <input
              v-model="aiQuery"
              @keyup.enter="reloadJobsOnly"
              type="text"
              placeholder="搜日期 / BV / 标题 / 模型..."
              class="pl-8 pr-3 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-xs text-slate-100 w-56 focus:outline-none focus:border-violet-500"
            />
          </div>
        </div>
      </div>

      <div class="rounded-2xl bg-slate-900 border border-slate-800 overflow-hidden">
        <div v-if="aiJobs.length === 0" class="py-12 text-center text-xs text-slate-500">
          当前筛选下暂无 AI 识别任务记录
        </div>
        <div v-else class="divide-y divide-slate-800/70">
          <div
            v-for="job in aiJobs"
            :key="aiGroupMode === 'session' ? `s-${job.session_id}` : `j-${job.id}`"
            class="p-3.5 space-y-2.5 text-xs hover:bg-slate-800/25 transition"
            :class="job.superseded_by ? 'opacity-70 bg-slate-950/35' : ''"
          >
            <div class="flex flex-col lg:flex-row lg:items-center justify-between gap-3">
            <div class="space-y-1.5 min-w-0 flex-1">
              <div class="flex flex-wrap items-center gap-2">
                <span class="font-mono text-slate-500">#{{ job.id }}</span>
                <span class="px-2 py-0.5 rounded-full text-[10px] font-bold border" :class="jobStatusMeta(job.status).cls">
                  {{ jobStatusMeta(job.status).label }}
                </span>
                <span
                  v-if="job.superseded_by"
                  class="px-2 py-0.5 rounded-full text-[10px] font-semibold bg-slate-800/90 border border-slate-700 text-slate-300"
                >
                  已重试 → #{{ job.superseded_by }}（{{ jobStatusMeta(job.superseded_status || '').label }}）
                </span>
                <span
                  v-if="(job.attempt || 1) > 1 || job.retry_of_job_id"
                  class="px-1.5 py-0.5 rounded bg-amber-500/15 border border-amber-500/35 text-[10px] font-semibold text-amber-200 tabular-nums"
                  :title="job.retry_of_job_id ? `由任务 #${job.retry_of_job_id} 重试而来` : '同一场次的多次尝试'"
                >
                  第 {{ job.attempt || 2 }} 次尝试<template v-if="job.retry_of_job_id"> · 重试自 #{{ job.retry_of_job_id }}</template>
                </span>
                <span class="px-1.5 py-0.5 rounded bg-slate-950 border border-slate-800 text-[10px] text-slate-400">
                  {{ triggerLabel(job.trigger) }}
                </span>
                <span class="font-mono text-sky-300 font-semibold">{{ job.stream_date || `场次 #${job.session_id}` }}</span>
                <span class="text-slate-200 font-medium truncate max-w-md" :title="job.session_title">{{ job.session_title || '-' }}</span>
                <span v-if="job.bvid" class="font-mono text-[11px] text-slate-500">{{ job.bvid }}</span>
              </div>

              <!-- 运行中进度条 -->
              <div v-if="job.status === 'running'" class="space-y-1 max-w-xl">
                <div class="flex items-center justify-between text-[11px] text-sky-300">
                  <span class="truncate">{{ job.stage }}</span>
                  <span class="font-mono shrink-0 ml-2">{{ job.progress }}%</span>
                </div>
                <div class="h-1.5 rounded-full bg-slate-800 overflow-hidden">
                  <div class="h-full bg-gradient-to-r from-sky-500 to-violet-400 transition-all" :style="{ width: `${Math.max(5, job.progress)}%` }" />
                </div>
              </div>

              <div v-else class="text-[11px] text-slate-400">
                <span v-if="job.status === 'failed'" class="text-rose-300">
                  <AlertTriangle class="w-3 h-3 inline mr-1" />{{ job.error_msg || job.stage }}
                </span>
                <span v-else>{{ job.stage || job.summary || '-' }}</span>
              </div>

              <div class="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-slate-500 tabular-nums">
                <span>模型：{{ job.provider || '-' }} / {{ job.model || '-' }}</span>
                <span v-if="job.drafts_count > 0" class="text-emerald-400">草稿 {{ job.drafts_count }} 段</span>
                <span v-if="job.input_tokens + job.output_tokens > 0">
                  Tokens {{ fmtTokens(job.input_tokens + job.output_tokens) }}
                  <span v-if="job.estimated_cost > 0"> ({{ overview?.ai_quota?.currency || '$' }}{{ job.estimated_cost.toFixed(4) }})</span>
                </span>
                <span v-if="job.started_at">耗时 {{ fmtDuration(undefined, job.started_at, job.finished_at) }}</span>
                <span>{{ new Date(job.updated_at).toLocaleString() }}</span>
              </div>
            </div>

            <div class="flex flex-wrap items-center gap-1.5 shrink-0">
              <button
                v-if="aiGroupMode === 'session' && job.history && job.history.length > 0"
                @click="toggleSessionHistory(job.session_id)"
                class="px-2.5 py-1 rounded-lg bg-slate-950 hover:bg-slate-800 border border-slate-800 text-slate-300 inline-flex items-center gap-1 cursor-pointer"
                :title="`展开该场次之前的 ${job.history.length} 次执行历史`"
              >
                <History class="w-3 h-3 text-slate-400" />
                <span>历史尝试 ({{ job.history.length }}<template v-if="countFailedAttempts(job.history) > 0"> · {{ countFailedAttempts(job.history) }} 失败</template>)</span>
                <ChevronUp v-if="expandedHistorySessionIds[job.session_id]" class="w-3 h-3" />
                <ChevronDown v-else class="w-3 h-3" />
              </button>
              <button
                v-if="job.drafts_count > 0"
                @click="toggleJobDrafts(job.id)"
                class="px-2.5 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-200 inline-flex items-center gap-1 cursor-pointer"
              >
                <ChevronUp v-if="expandedJobIds[job.id]" class="w-3 h-3" />
                <ChevronDown v-else class="w-3 h-3" />
                识别日志
              </button>
              <a
                v-if="job.bvid"
                :href="`/workbench/${job.bvid}`"
                target="_blank"
                class="px-2.5 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-sky-300 inline-flex items-center gap-1"
              >
                <ExternalLink class="w-3 h-3" /> 工作台
              </a>
              <button
                v-if="job.status === 'queued' || job.status === 'running'"
                @click="handleCancelJob(job)"
                :disabled="actionBusy === `cancel-${job.id}`"
                class="px-2.5 py-1 rounded-lg bg-rose-500/15 hover:bg-rose-500/30 border border-rose-500/35 text-rose-200 inline-flex items-center gap-1 cursor-pointer"
              >
                <Square class="w-3 h-3" /> {{ job.status === 'running' ? '中止' : '取消' }}
              </button>
              <button
                v-if="(job.status === 'failed' || job.status === 'canceled') && !job.superseded_by"
                @click="handleRetryJob(job)"
                :disabled="actionBusy === `retry-${job.id}`"
                class="px-2.5 py-1 rounded-lg bg-amber-500/15 hover:bg-amber-500/30 border border-amber-500/35 text-amber-200 inline-flex items-center gap-1 cursor-pointer"
              >
                <RotateCcw class="w-3 h-3" /> 重试
              </button>
            </div>
            </div>

            <!-- 折叠的同场次历史尝试时间线 -->
            <div
              v-if="aiGroupMode === 'session' && expandedHistorySessionIds[job.session_id] && job.history && job.history.length > 0"
              class="rounded-xl bg-slate-950/75 border border-slate-800/80 p-2.5 space-y-1.5"
            >
              <div class="text-[10px] font-semibold text-slate-400 px-1 flex items-center justify-between">
                <span>该场次历史尝试（按时间倒序 · 保留原始 Token 与失败现场）</span>
                <span>共 {{ job.history.length + 1 }} 次执行</span>
              </div>
              <div
                v-for="h in job.history"
                :key="h.id"
                class="px-2.5 py-2 rounded-lg bg-slate-900/75 border border-slate-800/70 space-y-1 text-[11px]"
              >
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <div class="flex flex-wrap items-center gap-1.5">
                    <span class="font-mono text-slate-500">#{{ h.id }}</span>
                    <span class="px-1.5 py-0.5 rounded bg-slate-950 border border-slate-800 text-[10px] text-slate-300 tabular-nums">
                      第 {{ h.attempt }} 次
                    </span>
                    <span class="px-2 py-0.5 rounded-full text-[10px] font-bold border" :class="jobStatusMeta(h.status).cls">
                      {{ jobStatusMeta(h.status).label }}
                    </span>
                    <span class="px-1.5 py-0.5 rounded bg-slate-950 border border-slate-800 text-[10px] text-slate-400">
                      {{ triggerLabel(h.trigger) }}
                    </span>
                    <span v-if="h.retry_of_job_id" class="text-[10px] text-slate-500 font-mono">
                      ← #{{ h.retry_of_job_id }}
                    </span>
                    <span class="text-slate-400">{{ h.provider || '-' }} / {{ h.model || '-' }}</span>
                  </div>
                  <div class="flex items-center gap-2 text-[10px] text-slate-500 tabular-nums">
                    <span v-if="h.drafts_count > 0" class="text-emerald-400">草稿 {{ h.drafts_count }} 段</span>
                    <span v-if="h.input_tokens + h.output_tokens > 0">
                      Tokens {{ fmtTokens(h.input_tokens + h.output_tokens) }}
                      <template v-if="h.estimated_cost > 0"> ({{ overview?.ai_quota?.currency || '$' }}{{ h.estimated_cost.toFixed(4) }})</template>
                    </span>
                    <span v-if="h.started_at">耗时 {{ fmtDuration(undefined, h.started_at, h.finished_at) }}</span>
                    <span>{{ new Date(h.updated_at).toLocaleString() }}</span>
                    <button
                      v-if="h.drafts_count > 0"
                      @click="toggleJobDrafts(h.id)"
                      class="px-2 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 inline-flex items-center gap-0.5 cursor-pointer"
                    >
                      <ChevronUp v-if="expandedJobIds[h.id]" class="w-2.5 h-2.5" />
                      <ChevronDown v-else class="w-2.5 h-2.5" />
                      日志
                    </button>
                  </div>
                </div>
                <div class="text-[11px] break-all">
                  <span v-if="h.status === 'failed'" class="text-rose-300/90">
                    <AlertTriangle class="w-3 h-3 inline mr-1" />{{ h.error_msg || h.stage }}
                  </span>
                  <span v-else class="text-slate-400">{{ h.stage || h.summary || '-' }}</span>
                </div>
                <!-- 若展开了某次历史尝试的识别日志 -->
                <div
                  v-if="expandedJobIds[h.id]"
                  class="mt-1.5 rounded-lg bg-slate-950/90 border border-slate-800 p-2 space-y-1"
                >
                  <div v-if="jobDraftsLoading[h.id]" class="py-2 text-center text-[11px] text-slate-400">
                    <Loader2 class="w-3 h-3 inline animate-spin mr-1" />加载草稿识别日志...
                  </div>
                  <div v-else-if="!jobDraftsMap[h.id] || jobDraftsMap[h.id].length === 0" class="py-1 text-center text-[11px] text-slate-500">
                    暂无草稿明细
                  </div>
                  <div
                    v-else
                    v-for="d in jobDraftsMap[h.id]"
                    :key="d.id"
                    class="px-2 py-1 rounded bg-slate-900/80 border border-slate-800/70 space-y-0.5"
                  >
                    <div class="flex flex-wrap items-center gap-2">
                      <span class="font-mono text-sky-300">{{ formatTimestamp(d.start_time) }} ~ {{ formatTimestamp(d.end_time) }}</span>
                      <span class="font-semibold text-white">{{ d.matched_game?.name || d.suggested_name || d.game_name || '未命名' }}</span>
                      <span v-if="d.confidence > 0" class="font-mono text-slate-400">{{ d.confidence }}%</span>
                    </div>
                    <div class="text-slate-400 font-mono break-all">{{ d.evidence || '（无）' }}</div>
                  </div>
                </div>
              </div>
            </div>

            <!-- 展开的草稿明细与内部识别日志 -->
            <div
              v-if="expandedJobIds[job.id]"
              class="rounded-xl bg-slate-950/80 border border-slate-800/90 p-2.5 space-y-1.5"
            >
              <div v-if="jobDraftsLoading[job.id]" class="py-3 text-center text-[11px] text-slate-400">
                <Loader2 class="w-3.5 h-3.5 inline animate-spin mr-1" />加载草稿识别日志...
              </div>
              <div v-else-if="!jobDraftsMap[job.id] || jobDraftsMap[job.id].length === 0" class="py-2 text-center text-[11px] text-slate-500">
                暂无草稿明细
              </div>
              <div
                v-else
                v-for="d in jobDraftsMap[job.id]"
                :key="d.id"
                class="px-2.5 py-1.5 rounded-lg bg-slate-900/80 border border-slate-800/70 flex flex-col gap-1"
              >
                <div class="flex flex-wrap items-center gap-2 text-[11px]">
                  <span class="font-mono text-sky-300">{{ formatTimestamp(d.start_time) }} ~ {{ formatTimestamp(d.end_time) }}</span>
                  <span class="font-semibold text-white">{{ d.matched_game?.name || d.suggested_name || d.game_name || '未命名' }}</span>
                  <span class="px-1.5 py-0.5 rounded border text-[10px]" :class="draftStatusLabel(d.status).cls">
                    {{ draftStatusLabel(d.status).text }}
                  </span>
                  <span v-if="d.confidence > 0" class="font-mono text-slate-400">置信度 {{ d.confidence }}%</span>
                  <span v-if="d.note" class="text-amber-300">备注：{{ d.note }}</span>
                </div>
                <div class="text-[11px] text-slate-400 font-mono break-all">
                  <span class="text-slate-500">识别日志：</span>{{ d.evidence || '（无）' }}
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- 子视图 2：同步与对账流水 -->
    <div v-else-if="subTab === 'sync_runs'" class="rounded-2xl bg-slate-900 border border-slate-800 overflow-hidden">
      <div v-if="syncRuns.length === 0" class="py-12 text-center text-xs text-slate-500">
        暂无持久化同步执行记录（点击上方任意同步按钮或等待后台定时巡检后自动记录）
      </div>
      <div v-else class="divide-y divide-slate-800/70">
        <div
          v-for="r in syncRuns"
          :key="r.id"
          class="p-3.5 flex flex-wrap items-center justify-between gap-3 text-xs hover:bg-slate-800/25"
        >
          <div class="space-y-1 min-w-0">
            <div class="flex flex-wrap items-center gap-2">
              <span class="font-mono text-slate-500">#{{ r.id }}</span>
              <span
                class="px-2 py-0.5 rounded-full text-[10px] font-bold border"
                :class="
                  r.status === 'done'
                    ? 'bg-emerald-500/15 border-emerald-500/40 text-emerald-300'
                    : r.status === 'running'
                      ? 'bg-sky-500/20 border-sky-400/50 text-sky-200'
                      : 'bg-rose-500/20 border-rose-500/45 text-rose-200'
                "
              >
                {{ r.status === 'done' ? '成功' : r.status === 'running' ? '执行中' : '异常' }}
              </span>
              <span class="font-bold text-slate-100">{{ syncKindLabel(r.kind) }}</span>
              <span class="px-1.5 py-0.5 rounded bg-slate-950 border border-slate-800 text-[10px] text-slate-400">
                {{ triggerLabel(r.trigger) }}
              </span>
            </div>
            <div class="text-slate-300">{{ r.summary }}</div>
            <div v-if="r.error_msg" class="text-rose-300 text-[11px]">{{ r.error_msg }}</div>
          </div>

          <div class="text-right text-[11px] text-slate-500 tabular-nums shrink-0 space-y-0.5">
            <div>扫描 {{ r.scanned }} · 新增 +{{ r.imported }} · 更新 {{ r.updated }}</div>
            <div>耗时 {{ fmtDuration(r.duration_ms, r.started_at, r.finished_at) }} · {{ new Date(r.started_at).toLocaleString() }}</div>
          </div>
        </div>
      </div>
    </div>

    <!-- 子视图 3：系统告警 -->
    <div v-else class="rounded-2xl bg-slate-900 border border-slate-800 p-4 space-y-3">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="text-xs text-slate-300">
          涵盖 AI 额度预警、连续失败熔断与 B站同步风控退避告警（共 {{ alerts.length }} 条，未读 {{ unackedAlerts }} 条）
        </div>
        <div class="flex items-center gap-2">
          <button
            @click="emit('jump-config', 'ai')"
            class="px-2.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-sky-300 cursor-pointer"
          >
            配置站外推送渠道
          </button>
          <button
            v-if="unackedAlerts > 0"
            @click="ackAllAlerts"
            class="px-3 py-1.5 rounded-lg bg-amber-500/20 hover:bg-amber-500/30 border border-amber-400/40 text-xs font-semibold text-amber-200 inline-flex items-center gap-1 cursor-pointer"
          >
            <CheckCheck class="w-3.5 h-3.5" /> 全部已读
          </button>
        </div>
      </div>

      <div v-if="alerts.length === 0" class="py-10 text-center text-xs text-slate-500">
        当前无系统告警，所有同步与识别引擎运行平稳
      </div>
      <div v-else class="space-y-2 max-h-[520px] overflow-y-auto pr-1">
        <div
          v-for="a in alerts"
          :key="a.id"
          class="p-3 rounded-xl border text-xs flex flex-wrap items-start justify-between gap-3"
          :class="
            a.acknowledged
              ? 'bg-slate-950/50 border-slate-800/70 opacity-70'
              : a.severity === 'critical'
                ? 'bg-rose-950/35 border-rose-500/45'
                : 'bg-amber-950/25 border-amber-500/35'
          "
        >
          <div class="space-y-1 min-w-0 flex-1">
            <div class="flex flex-wrap items-center gap-2">
              <span
                class="px-1.5 py-0.5 rounded text-[10px] font-bold uppercase"
                :class="a.severity === 'critical' ? 'bg-rose-500 text-white' : 'bg-amber-500 text-slate-950'"
              >
                {{ a.severity }}
              </span>
              <span class="font-bold text-slate-100">{{ a.title }}</span>
              <span class="text-[10px] text-slate-500 font-mono">{{ new Date(a.created_at).toLocaleString() }}</span>
            </div>
            <div class="text-slate-300 leading-relaxed">{{ a.message }}</div>
          </div>
          <button
            v-if="!a.acknowledged"
            @click="ackAlert(a.id)"
            class="px-2.5 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-[11px] text-slate-200 inline-flex items-center gap-1 cursor-pointer shrink-0"
          >
            <Check class="w-3 h-3" /> 确认已读
          </button>
        </div>
      </div>
    </div>
  </div>
</template>
