<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  Bot,
  Edit3,
  Link2,
  Loader2,
  Merge,
  Plus,
  RefreshCw,
  Scissors,
  Sparkles,
  X,
} from 'lucide-vue-next'
import { api, type StreamSession, type VideoItem } from '../../api/client'
import { formatTimestamp, proxiedBiliImage } from '../../utils/format'

const props = defineProps<{
  reloadNonce: number
}>()

const emit = defineEmits<{
  (e: 'toast', payload: { type: 'ok' | 'err'; text: string }): void
  (e: 'refresh-overview'): void
}>()

const sessions = ref<StreamSession[]>([])
const sessionQuery = ref('')
const sessionFilter = ref<
  'all' | 'live_updating' | 'official_only' | 'third_party_only' | 'historical_archive' | 'dur_diff' | 'has_offset'
>('all')
const sessionPage = ref(1)
const SESSION_PAGE_SIZE = 30
const mergeSourceSessionId = ref<number | ''>('')
const mergeTargetSessionId = ref<number | ''>('')
const refreshingSessionId = ref<number | null>(null)
const refreshingVideoBVID = ref('')
const enqueuingSessionId = ref<number | null>(null)

const editingSession = ref<StreamSession | null>(null)
const sessionEditForm = ref({
  stream_date: '',
  title: '',
  completeness_override: '' as '' | 'complete' | 'missing_official' | 'force_updating',
  completeness_note: '',
})

const bindingSession = ref<StreamSession | null>(null)
const bindVideoForm = ref({
  input: '',
  source_type: '',
  variant: '',
  offset_sec: '' as number | '',
})
const bindVideoSaving = ref(false)

const editingVideo = ref<VideoItem | null>(null)
const videoEditForm = ref({
  offset_sec: 0,
  source_type: 'official',
  variant: 'official',
  sync_status: 'settled' as 'updating' | 'settled' | 'locked',
  session_id: 0,
  title: '',
})

watch([sessionQuery, sessionFilter], () => {
  sessionPage.value = 1
})

async function loadSessions() {
  try {
    const res = await api.listSessions({ mode: 'all' }, { force: true })
    sessions.value = res.items || []
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '加载场次列表失败' })
  }
}

watch(() => props.reloadNonce, () => {
  void loadSessions()
})

onMounted(() => {
  void loadSessions()
})

function sessionDurationDiffSec(s: StreamSession): number {
  const durs = (s.videos || []).map((v) => v.duration || 0).filter((d) => d > 0)
  if (durs.length < 2) return 0
  return Math.max(...durs) - Math.min(...durs)
}

function sessionIsOfficial9hCap(s: StreamSession): boolean {
  return (s.videos || []).some(
    (v) => v.source_type === 'official' && v.duration >= 32000 && v.duration <= 32600
  )
}

function sessionHasUnalignedDiff(s: StreamSession): boolean {
  if ((s.videos || []).length < 2) return false
  if (sessionDurationDiffSec(s) <= 600) return false
  if (sessionIsOfficial9hCap(s)) return false
  return (s.videos || []).every((v) => Math.abs(v.offset_sec || 0) <= 1)
}

function formatVariantLabel(v: VideoItem): string {
  if (v.source_type === 'official' || v.variant === 'official') return '官方原流'
  return v.variant === 'clean' ? '纯净流' : '弹幕版'
}

function formatCompletenessBadge(status?: string): { text: string; cls: string } {
  switch (status) {
    case 'live_updating':
      return { text: '连载追更中', cls: 'bg-sky-500/20 border-sky-500/40 text-sky-200' }
    case 'waiting_official':
      return { text: '待官方发布', cls: 'bg-amber-500/20 border-amber-500/40 text-amber-200' }
    case 'historical_archive':
      return { text: '历史录播归档', cls: 'bg-slate-700/50 border-slate-500/40 text-slate-200' }
    case 'missing_official':
      return { text: '无官方回放', cls: 'bg-orange-500/20 border-orange-500/40 text-orange-200' }
    case 'missing_third_party':
      return { text: '缺第三方源', cls: 'bg-rose-500/15 border-rose-500/35 text-rose-200' }
    case 'duration_mismatch':
      return { text: '时长差异/疑缺P', cls: 'bg-amber-500/20 border-amber-500/45 text-amber-200' }
    default:
      return { text: '多源齐全', cls: 'bg-emerald-500/15 border-emerald-500/35 text-emerald-300' }
  }
}

const filteredSessions = computed(() => {
  const q = sessionQuery.value.trim().toLowerCase()
  const f = sessionFilter.value
  return sessions.value.filter((s) => {
    if (f === 'live_updating' && s.completeness_status !== 'live_updating' && s.completeness_status !== 'waiting_official') return false
    if (f === 'official_only' && !(s.has_official && !s.has_third_party)) return false
    if (f === 'third_party_only' && !(!s.has_official && s.has_third_party && s.completeness_status !== 'historical_archive')) return false
    if (f === 'historical_archive' && s.completeness_status !== 'historical_archive') return false
    if (f === 'dur_diff' && !sessionHasUnalignedDiff(s) && s.completeness_status !== 'duration_mismatch') return false
    if (f === 'has_offset' && !(s.videos || []).some((v) => Math.abs(v.offset_sec || 0) > 1)) return false
    if (!q) return true
    return (
      String(s.id) === q ||
      (s.stream_date || '').includes(q) ||
      (s.title || '').toLowerCase().includes(q) ||
      (s.games || []).some((g) => (g.name || '').toLowerCase().includes(q)) ||
      (s.videos || []).some(
        (v) =>
          v.bvid.toLowerCase().includes(q) ||
          (v.title || '').toLowerCase().includes(q) ||
          (v.owner_name || '').toLowerCase().includes(q)
      )
    )
  })
})

const sessionTotalPages = computed(() =>
  Math.max(1, Math.ceil(filteredSessions.value.length / SESSION_PAGE_SIZE))
)

const pagedSessions = computed(() => {
  const safePage = Math.min(sessionPage.value, sessionTotalPages.value)
  const start = (safePage - 1) * SESSION_PAGE_SIZE
  return filteredSessions.value.slice(start, start + SESSION_PAGE_SIZE)
})

const sessionFilterCounts = computed(() => {
  let liveUpdating = 0
  let officialOnly = 0
  let thirdPartyOnly = 0
  let historicalArchive = 0
  let durDiff = 0
  let hasOffset = 0
  for (const s of sessions.value) {
    if (s.completeness_status === 'live_updating' || s.completeness_status === 'waiting_official') liveUpdating++
    if (s.has_official && !s.has_third_party) officialOnly++
    if (s.completeness_status === 'historical_archive') historicalArchive++
    else if (!s.has_official && s.has_third_party) thirdPartyOnly++
    if (sessionHasUnalignedDiff(s) || s.completeness_status === 'duration_mismatch') durDiff++
    if ((s.videos || []).some((v) => Math.abs(v.offset_sec || 0) > 1)) hasOffset++
  }
  return {
    all: sessions.value.length,
    liveUpdating,
    officialOnly,
    thirdPartyOnly,
    historicalArchive,
    durDiff,
    hasOffset,
  }
})

async function enqueueSessionAI(sessionId: number) {
  enqueuingSessionId.value = sessionId
  try {
    const res = await api.admin.enqueueAITasks({
      session_ids: [sessionId],
      trigger: 'manual',
    })
    if (res.result.enqueued > 0) {
      emit('toast', { type: 'ok', text: `场次 #${sessionId} 已加入 AI 识别队列（任务 #${res.result.job_ids[0]}）` })
    } else {
      emit('toast', { type: 'err', text: res.result.skip_reason || `场次 #${sessionId} 已在队列或运行中` })
    }
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '加入 AI 队列失败' })
  } finally {
    enqueuingSessionId.value = null
  }
}

async function handleMergeSessions() {
  if (!mergeSourceSessionId.value || !mergeTargetSessionId.value || mergeSourceSessionId.value === mergeTargetSessionId.value) {
    emit('toast', { type: 'err', text: '请选择两个不同的场次 ID' })
    return
  }
  if (!window.confirm(`确定将场次 #${mergeSourceSessionId.value} 合并入 #${mergeTargetSessionId.value} 吗？`)) {
    return
  }
  try {
    await api.admin.mergeSessions(Number(mergeSourceSessionId.value), Number(mergeTargetSessionId.value))
    emit('toast', { type: 'ok', text: `已将场次 #${mergeSourceSessionId.value} 合并到 #${mergeTargetSessionId.value}` })
    mergeSourceSessionId.value = ''
    mergeTargetSessionId.value = ''
    emit('refresh-overview')
    await loadSessions()
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '合并场次失败' })
  }
}

async function handleAutoMergeSessions() {
  try {
    const res = await api.admin.autoMergeSessions()
    emit('toast', { type: 'ok', text: `自动扫描完成：合并 ${res.merged_count} 场断播拆分，更新 ${res.offset_updated} 个视频偏移` })
    emit('refresh-overview')
    await loadSessions()
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '自动合并失败' })
  }
}

async function splitVideoOut(bvid: string) {
  if (!window.confirm(`确认将视频 ${bvid} 从当前场次拆分为独立新场次？（偏移量会重置为 0）`)) return
  try {
    const res = await api.admin.splitVideoToNewSession(bvid)
    emit('toast', { type: 'ok', text: `已拆出新场次 #${res.new_session.id}` })
    emit('refresh-overview')
    await loadSessions()
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '拆分场次失败' })
  }
}

async function deleteWrongVideo(bvid: string) {
  if (!window.confirm(`确认从档案库删除误收录视频 ${bvid}？（若原场次无其他视频和切片会同步清理）`)) return
  try {
    await api.admin.deleteVideo(bvid)
    emit('toast', { type: 'ok', text: `已删除视频源 ${bvid}` })
    emit('refresh-overview')
    await loadSessions()
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '删除视频失败' })
  }
}

function openSessionEdit(ss: StreamSession) {
  editingSession.value = ss
  sessionEditForm.value = {
    stream_date: ss.stream_date || '',
    title: ss.title || '',
    completeness_override: ss.completeness_override || '',
    completeness_note: ss.completeness_note || '',
  }
}

async function saveSessionEdit() {
  if (!editingSession.value) return
  try {
    await api.admin.patchSession(editingSession.value.id, {
      stream_date: sessionEditForm.value.stream_date.trim(),
      title: sessionEditForm.value.title.trim(),
      completeness_override: sessionEditForm.value.completeness_override,
      completeness_note: sessionEditForm.value.completeness_note.trim(),
    })
    emit('toast', { type: 'ok', text: `已更新场次 #${editingSession.value.id}` })
    editingSession.value = null
    await loadSessions()
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '更新场次失败' })
  }
}

async function refreshSessionParts(sessionId: number) {
  refreshingSessionId.value = sessionId
  try {
    const res = await api.admin.refreshSession(sessionId)
    emit('toast', {
      type: 'ok',
      text: `场次 #${sessionId} 复查完成：检查 ${res.refresh.checked} 源，更新 ${res.refresh.updated} 源${res.refresh.failed ? `（失败 ${res.refresh.failed}）` : ''}`,
    })
    await loadSessions()
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '刷新本场分P失败' })
  } finally {
    refreshingSessionId.value = null
  }
}

async function refreshSingleVideo(bvid: string) {
  refreshingVideoBVID.value = bvid
  try {
    const res = await api.admin.refreshVideo(bvid)
    emit('toast', {
      type: 'ok',
      text: `${bvid} 已复查：${res.old_parts}P → ${res.new_parts}P（状态 ${res.video.sync_status || 'settled'}）`,
    })
    await loadSessions()
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '刷新该 BV 分P失败' })
  } finally {
    refreshingVideoBVID.value = ''
  }
}

function openBindVideoModal(ss: StreamSession) {
  bindingSession.value = ss
  bindVideoForm.value = {
    input: '',
    source_type: '',
    variant: '',
    offset_sec: '',
  }
}

async function submitBindVideo() {
  if (!bindingSession.value || !bindVideoForm.value.input.trim()) {
    emit('toast', { type: 'err', text: '请输入 BV 号或 B站视频链接' })
    return
  }
  bindVideoSaving.value = true
  try {
    const payload: { input: string; source_type?: string; variant?: string; offset_sec?: number } = {
      input: bindVideoForm.value.input.trim(),
    }
    if (bindVideoForm.value.source_type) payload.source_type = bindVideoForm.value.source_type
    if (bindVideoForm.value.variant) payload.variant = bindVideoForm.value.variant
    if (bindVideoForm.value.offset_sec !== '' && !Number.isNaN(Number(bindVideoForm.value.offset_sec))) {
      payload.offset_sec = Number(bindVideoForm.value.offset_sec)
    }
    const res = await api.admin.bindVideoToSession(bindingSession.value.id, payload)
    emit('toast', {
      type: 'ok',
      text:
        res.action === 'rebound'
          ? `已将已有视频 ${res.video.bvid} 改绑至场次 #${bindingSession.value.id}`
          : `已拉取并绑定新视频 ${res.video.bvid} 至场次 #${bindingSession.value.id}`,
    })
    bindingSession.value = null
    emit('refresh-overview')
    await loadSessions()
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '绑定视频失败' })
  } finally {
    bindVideoSaving.value = false
  }
}

async function recomputeSessionOffsets(sessionId: number) {
  try {
    const res = await api.admin.recomputeSessionOffsets(sessionId)
    if (res.offset_updated > 0) {
      const detail = (res.changes || [])
        .map((c) => `${c.bvid}: ${c.old_offset}s→${c.new_offset}s`)
        .join('，')
      emit('toast', { type: 'ok', text: `场次 #${sessionId} 已自动对齐 ${res.offset_updated} 个官方视频（${detail}）` })
      await loadSessions()
    } else {
      emit('toast', { type: 'ok', text: `场次 #${sessionId} 无需调整偏移（当前已对齐或无可用第三方分P挂钟）` })
    }
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '重算偏移失败' })
  }
}

function openVideoEdit(v: VideoItem) {
  editingVideo.value = v
  videoEditForm.value = {
    offset_sec: v.offset_sec || 0,
    source_type: v.source_type || 'official',
    variant: v.variant || (v.source_type === 'official' ? 'official' : 'danmaku'),
    sync_status: v.sync_status || 'settled',
    session_id: v.session_id,
    title: v.title || '',
  }
}

async function saveVideoEdit() {
  if (!editingVideo.value) return
  try {
    await api.admin.patchVideo(editingVideo.value.bvid, {
      offset_sec: Number(videoEditForm.value.offset_sec) || 0,
      source_type: videoEditForm.value.source_type,
      variant: videoEditForm.value.variant,
      sync_status: videoEditForm.value.sync_status,
      session_id: Number(videoEditForm.value.session_id) || editingVideo.value.session_id,
      title: videoEditForm.value.title.trim() || undefined,
    })
    emit('toast', { type: 'ok', text: `已更新视频 ${editingVideo.value.bvid}` })
    editingVideo.value = null
    emit('refresh-overview')
    await loadSessions()
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '更新视频失败' })
  }
}
</script>

<template>
  <div class="space-y-4">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex flex-wrap items-center gap-2 text-xs">
        <input v-model.number="mergeSourceSessionId" type="number" placeholder="源场次 ID" class="w-28 px-2.5 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-white" />
        <span class="text-slate-500">→</span>
        <input v-model.number="mergeTargetSessionId" type="number" placeholder="目标场次 ID" class="w-28 px-2.5 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-white" />
        <button @click="handleMergeSessions" class="px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white inline-flex items-center gap-1 cursor-pointer">
          <Merge class="w-3.5 h-3.5" /> 手动合并场次
        </button>
        <button @click="handleAutoMergeSessions" class="px-3 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-indigo-300 inline-flex items-center gap-1 cursor-pointer">
          <Sparkles class="w-3.5 h-3.5" /> 一键自动合并断播
        </button>
      </div>
      <input
        v-model="sessionQuery"
        placeholder="搜日期 / #ID / 标题 / 游戏 / UP / BV..."
        class="px-3 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-xs text-white w-72"
      />
    </div>

    <!-- 快捷筛选 + 分页栏 -->
    <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
      <div class="flex flex-wrap items-center gap-1.5">
        <button
          v-for="pill in [
            { id: 'all', label: `全部 (${sessionFilterCounts.all})` },
            { id: 'live_updating', label: `更新中/待官方 (${sessionFilterCounts.liveUpdating})` },
            { id: 'official_only', label: `仅官方·缺第三方 (${sessionFilterCounts.officialOnly})` },
            { id: 'third_party_only', label: `仅第三方·无官方 (${sessionFilterCounts.thirdPartyOnly})` },
            { id: 'historical_archive', label: `历史录播归档 (${sessionFilterCounts.historicalArchive})` },
            { id: 'dur_diff', label: `多源时长差较大 (${sessionFilterCounts.durDiff})` },
            { id: 'has_offset', label: `已设偏移 (${sessionFilterCounts.hasOffset})` },
          ] as const"
          :key="pill.id"
          @click="sessionFilter = pill.id"
          class="px-2.5 py-1 rounded-lg border transition cursor-pointer"
          :class="
            sessionFilter === pill.id
              ? 'bg-sky-500/20 border-sky-500/50 text-sky-200 font-semibold'
              : 'bg-slate-900 border-slate-800 text-slate-400 hover:text-slate-200'
          "
        >
          {{ pill.label }}
        </button>
      </div>

      <div class="flex items-center gap-2 text-slate-400">
        <span>匹配 <strong class="text-slate-200">{{ filteredSessions.length }}</strong> 场</span>
        <button
          @click="sessionPage = Math.max(1, sessionPage - 1)"
          :disabled="sessionPage <= 1"
          class="px-2 py-1 rounded bg-slate-900 border border-slate-800 disabled:opacity-40 hover:bg-slate-800 text-slate-200 cursor-pointer"
        >
          上一页
        </button>
        <span class="font-mono text-slate-300">{{ sessionPage }} / {{ sessionTotalPages }}</span>
        <button
          @click="sessionPage = Math.min(sessionTotalPages, sessionPage + 1)"
          :disabled="sessionPage >= sessionTotalPages"
          class="px-2 py-1 rounded bg-slate-900 border border-slate-800 disabled:opacity-40 hover:bg-slate-800 text-slate-200 cursor-pointer"
        >
          下一页
        </button>
      </div>
    </div>

    <div class="space-y-3">
      <div
        v-for="ss in pagedSessions"
        :key="ss.id"
        class="rounded-2xl bg-slate-900 border p-4 space-y-2.5"
        :class="sessionHasUnalignedDiff(ss) ? 'border-amber-500/40' : 'border-slate-800'"
      >
        <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
          <div class="flex flex-wrap items-center gap-2 min-w-0">
            <span class="px-2 py-0.5 rounded bg-indigo-500/20 text-indigo-300 font-mono font-bold">#{{ ss.id }}</span>
            <span class="font-mono text-sky-300">{{ ss.stream_date }}</span>
            <span
              v-if="ss.completeness_status"
              class="px-1.5 py-0.5 rounded border text-[10px] font-semibold"
              :class="formatCompletenessBadge(ss.completeness_status).cls"
              :title="ss.completeness_detail || ''"
            >
              {{ formatCompletenessBadge(ss.completeness_status).text }}
            </span>
            <span class="text-slate-200 font-medium truncate max-w-lg">{{ ss.title }}</span>
            <span
              v-if="sessionHasUnalignedDiff(ss)"
              class="px-1.5 py-0.5 rounded bg-amber-500/20 border border-amber-500/40 text-amber-200 text-[10px] font-medium"
              title="本场多源总时长差异超过 10 分钟且 offset 均为 0，建议检查是否存在晚开播/断播缺失"
            >
              时长差 {{ formatTimestamp(sessionDurationDiffSec(ss)) }} · 建议检查对齐
            </span>
            <span
              v-else-if="sessionIsOfficial9hCap(ss) && sessionDurationDiffSec(ss) > 600"
              class="px-1.5 py-0.5 rounded bg-slate-800 text-slate-400 text-[10px]"
            >
              官方满9h截断
            </span>
          </div>
          <div class="flex flex-wrap items-center gap-1.5 shrink-0">
            <span class="text-slate-400 mr-1">
              人工 {{ ss.segment_count || 0 }} · AI {{ ss.ai_draft_count || 0 }} · {{ ss.videos?.length || 0 }} 源
            </span>
            <button
              @click="mergeSourceSessionId = ss.id"
              class="px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 text-[11px] text-slate-300 cursor-pointer"
              title="填入上方「源场次 ID」以便合并"
            >
              设源
            </button>
            <button
              @click="mergeTargetSessionId = ss.id"
              class="px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 text-[11px] text-slate-300 cursor-pointer"
              title="填入上方「目标场次 ID」以便合并"
            >
              设目标
            </button>
            <button
              @click="enqueueSessionAI(ss.id)"
              :disabled="enqueuingSessionId === ss.id"
              class="px-2 py-1 rounded bg-violet-500/20 hover:bg-violet-500/35 border border-violet-500/35 text-[11px] text-violet-200 disabled:opacity-50 inline-flex items-center gap-1 cursor-pointer"
              title="将本场加入后台 AI 视觉识别任务队列"
            >
              <Loader2 v-if="enqueuingSessionId === ss.id" class="w-3 h-3 animate-spin" />
              <Bot v-else class="w-3 h-3" />
              AI 队列
            </button>
            <button
              @click="refreshSessionParts(ss.id)"
              :disabled="refreshingSessionId === ss.id"
              class="px-2 py-1 rounded bg-sky-500/15 hover:bg-sky-500/30 border border-sky-500/30 text-[11px] text-sky-200 disabled:opacity-50 inline-flex items-center gap-1 cursor-pointer"
              title="向 B站重新拉取本场所有源的最新分P与时长（不预热雪碧图）"
            >
              <RefreshCw class="w-3 h-3" :class="refreshingSessionId === ss.id ? 'animate-spin' : ''" /> 刷新分P
            </button>
            <button
              @click="openSessionEdit(ss)"
              class="px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 text-[11px] text-sky-300 inline-flex items-center gap-1 cursor-pointer"
            >
              <Edit3 class="w-3 h-3" /> 编辑场次
            </button>
            <button
              @click="openBindVideoModal(ss)"
              class="px-2 py-1 rounded bg-emerald-600/20 hover:bg-emerald-600/35 border border-emerald-500/30 text-[11px] text-emerald-200 inline-flex items-center gap-1 cursor-pointer"
            >
              <Plus class="w-3 h-3" /> 绑定 BV
            </button>
            <button
              v-if="(ss.videos?.length || 0) >= 2 && ss.has_official"
              @click="recomputeSessionOffsets(ss.id)"
              class="px-2 py-1 rounded bg-indigo-500/20 hover:bg-indigo-500/35 text-[11px] text-indigo-200 inline-flex items-center gap-1 cursor-pointer"
              title="按第三方分P挂钟自动重算本场官方视频偏移"
            >
              <Sparkles class="w-3 h-3" /> 重算偏移
            </button>
          </div>
        </div>

        <!-- 本场游戏标签胶囊 -->
        <div v-if="ss.games && ss.games.length > 0" class="flex flex-wrap gap-1.5">
          <span
            v-for="g in ss.games.slice(0, 8)"
            :key="g.id"
            class="px-2 py-0.5 rounded-md text-[10px] bg-slate-950/90 border border-slate-800 text-slate-300 inline-flex items-center gap-1"
          >
            <span class="w-1.5 h-1.5 rounded-full shrink-0" :style="{ backgroundColor: g.color || '#3b82f6' }" />
            <span>{{ g.name }}</span>
          </span>
        </div>

        <div v-if="ss.videos?.length" class="divide-y divide-slate-800/70 rounded-xl bg-slate-950/70 border border-slate-800/80">
          <div
            v-for="v in ss.videos"
            :key="v.bvid"
            class="px-3 py-2 flex flex-wrap items-center justify-between gap-2 text-xs"
          >
            <div class="flex flex-wrap items-center gap-2 min-w-0">
              <img v-if="v.cover" :src="proxiedBiliImage(v.cover)" class="w-12 h-7 object-cover rounded shrink-0" loading="lazy" />
              <span
                class="px-1.5 py-0.5 rounded text-[10px] font-semibold shrink-0"
                :class="v.source_type === 'official' ? 'bg-emerald-500/20 text-emerald-300' : 'bg-amber-500/20 text-amber-300'"
              >
                {{ v.source_type === 'official' ? '官方' : '第三方' }}
              </span>
              <span class="text-slate-200 font-medium shrink-0">{{ v.owner_name || '-' }}</span>
              <span
                class="px-1.5 py-0.5 rounded text-[10px] shrink-0"
                :class="
                  v.variant === 'official'
                    ? 'bg-emerald-950/80 text-emerald-300 border border-emerald-500/30'
                    : v.variant === 'clean'
                      ? 'bg-sky-950/80 text-sky-300 border border-sky-500/30'
                      : 'bg-amber-950/80 text-amber-300 border border-amber-500/30'
                "
              >
                {{ formatVariantLabel(v) }}
              </span>
              <span class="font-mono text-[11px] text-slate-300 shrink-0">
                {{ formatTimestamp(v.duration || 0) }} · {{ v.parts_count || v.parts?.length || 1 }}P
              </span>
              <span
                v-if="v.sync_status === 'updating'"
                class="px-1.5 py-0.5 rounded bg-sky-500/20 border border-sky-500/40 text-sky-200 text-[10px] font-medium shrink-0"
                title="正在定时追更分P增长"
              >
                追更中
              </span>
              <span
                v-else-if="v.sync_status === 'locked'"
                class="px-1.5 py-0.5 rounded bg-purple-500/20 border border-purple-500/40 text-purple-200 text-[10px] font-medium shrink-0"
                title="已人工锁定，跳过自动刷新"
              >
                已锁定
              </span>
              <a :href="`/workbench/${v.bvid}`" target="_blank" class="font-mono text-sky-400 hover:underline shrink-0">{{ v.bvid }}</a>
              <span class="text-slate-400 truncate max-w-sm">{{ v.title }}</span>
            </div>
            <div class="flex items-center gap-1.5 shrink-0">
              <button
                @click="refreshSingleVideo(v.bvid)"
                :disabled="refreshingVideoBVID === v.bvid"
                class="px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 text-[11px] text-sky-300 disabled:opacity-50 inline-flex items-center gap-1 cursor-pointer"
                title="单独复查此 BV 的最新分P数与总时长"
              >
                <RefreshCw class="w-3 h-3" :class="refreshingVideoBVID === v.bvid ? 'animate-spin' : ''" />
              </button>
              <button
                @click="openVideoEdit(v)"
                class="px-2 py-1 rounded font-mono text-[11px] inline-flex items-center gap-1 cursor-pointer"
                :class="
                  Math.abs(v.offset_sec || 0) > 1
                    ? 'bg-sky-500/20 hover:bg-sky-500/30 text-sky-200 border border-sky-500/40'
                    : 'bg-slate-800 hover:bg-slate-700 text-slate-200'
                "
                title="编辑偏移秒数、版本（纯净/弹幕）、来源类型或换绑目标场次"
              >
                <Edit3 class="w-3 h-3" />
                <span>offset: {{ v.offset_sec || 0 }}s</span>
              </button>
              <button
                v-if="(ss.videos?.length || 0) > 1"
                @click="splitVideoOut(v.bvid)"
                class="px-2 py-1 rounded bg-indigo-500/20 hover:bg-indigo-500/35 text-[11px] text-indigo-200 inline-flex items-center gap-1 cursor-pointer"
                title="拆分为独立场次"
              >
                <Scissors class="w-3 h-3" /> 拆分
              </button>
              <button
                @click="deleteWrongVideo(v.bvid)"
                class="px-2 py-1 rounded bg-rose-500/15 hover:bg-rose-500/30 text-[11px] text-rose-300 cursor-pointer"
                title="删除误收录视频"
              >
                删源
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- 底部分页 -->
    <div v-if="sessionTotalPages > 1" class="flex items-center justify-center gap-3 pt-2 text-xs text-slate-400">
      <button
        @click="sessionPage = Math.max(1, sessionPage - 1)"
        :disabled="sessionPage <= 1"
        class="px-3 py-1.5 rounded-lg bg-slate-900 border border-slate-800 disabled:opacity-40 hover:bg-slate-800 text-slate-200 cursor-pointer"
      >
        上一页
      </button>
      <span class="font-mono text-slate-300">第 {{ sessionPage }} / {{ sessionTotalPages }} 页（共 {{ filteredSessions.length }} 场）</span>
      <button
        @click="sessionPage = Math.min(sessionTotalPages, sessionPage + 1)"
        :disabled="sessionPage >= sessionTotalPages"
        class="px-3 py-1.5 rounded-lg bg-slate-900 border border-slate-800 disabled:opacity-40 hover:bg-slate-800 text-slate-200 cursor-pointer"
      >
        下一页
      </button>
    </div>

    <!-- 场次编辑弹窗 -->
    <div v-if="editingSession" class="fixed inset-0 z-50 bg-black/75 flex items-center justify-center p-4" @click.self="editingSession = null">
      <div class="w-full max-w-md rounded-2xl bg-slate-900 border border-slate-700 p-5 space-y-4">
        <div class="flex items-center justify-between">
          <h3 class="text-sm font-bold text-white">编辑场次 #{{ editingSession.id }}</h3>
          <button @click="editingSession = null" class="text-slate-400 hover:text-white cursor-pointer"><X class="w-4 h-4" /></button>
        </div>
        <div class="space-y-3 text-xs">
          <label class="block space-y-1">
            <span class="text-slate-400">直播日期（YYYY-MM-DD，将同步更新本场所有视频日期）</span>
            <input v-model="sessionEditForm.stream_date" placeholder="2026-12-20" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white font-mono" />
          </label>
          <label class="block space-y-1">
            <span class="text-slate-400">场次主标题</span>
            <input v-model="sessionEditForm.title" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
          <label class="block space-y-1">
            <span class="text-slate-400">场次完整度状态覆写（用于人工干预自动判定）</span>
            <select v-model="sessionEditForm.completeness_override" class="w-full px-2.5 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white">
              <option value="">自动判定（遵循后台宽限期与静默封口策略）</option>
              <option value="complete">人工标为：多源齐全 (complete)</option>
              <option value="missing_official">人工标为：确认无官方回放 (missing_official)</option>
              <option value="force_updating">人工标为：强制连载追踪中 (force_updating)</option>
            </select>
          </label>
          <label class="block space-y-1">
            <span class="text-slate-400">状态备注（可选，展示在鼠标悬浮提示中）</span>
            <input v-model="sessionEditForm.completeness_note" placeholder="例如：当场官方未开录，仅第三方纯净/弹幕双流留档" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
        </div>
        <div class="flex justify-end gap-2">
          <button @click="editingSession = null" class="px-3 py-1.5 rounded-lg bg-slate-800 text-xs text-slate-300 cursor-pointer">取消</button>
          <button @click="saveSessionEdit" class="px-4 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-xs font-semibold text-white cursor-pointer">保存修改</button>
        </div>
      </div>
    </div>

    <!-- 绑定/补录 BV 到指定场次弹窗 -->
    <div v-if="bindingSession" class="fixed inset-0 z-50 bg-black/75 flex items-center justify-center p-4" @click.self="bindingSession = null">
      <div class="w-full max-w-md rounded-2xl bg-slate-900 border border-slate-700 p-5 space-y-4">
        <div class="flex items-center justify-between">
          <h3 class="text-sm font-bold text-white inline-flex items-center gap-1.5">
            <Link2 class="w-4 h-4 text-emerald-400" />
            <span>绑定 BV 到场次 #{{ bindingSession.id }} ({{ bindingSession.stream_date }})</span>
          </h3>
          <button @click="bindingSession = null" class="text-slate-400 hover:text-white cursor-pointer"><X class="w-4 h-4" /></button>
        </div>
        <p class="text-[11px] text-slate-400 leading-relaxed">
          粘贴任意 BV 号或 B站链接：若该 BV 已在库中，将直接改绑到本场；若尚未入库，本机后台会直接拉取该 BV 信息并绑定到本场。
        </p>
        <div class="grid grid-cols-2 gap-3 text-xs">
          <label class="col-span-2 space-y-1">
            <span class="text-slate-400">BV 号或视频链接</span>
            <input v-model="bindVideoForm.input" placeholder="BV1xxxxxxxxxx 或 https://www.bilibili.com/video/BV..." class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white font-mono" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">来源类型（可选覆盖）</span>
            <select v-model="bindVideoForm.source_type" class="w-full px-2.5 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white">
              <option value="">自动识别</option>
              <option value="official">official（官方回放）</option>
              <option value="third_party">third_party（第三方录播）</option>
            </select>
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">版本形态（可选覆盖）</span>
            <select v-model="bindVideoForm.variant" class="w-full px-2.5 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white">
              <option value="">自动识别</option>
              <option value="official">官方原流</option>
              <option value="clean">纯净流</option>
              <option value="danmaku">弹幕版</option>
            </select>
          </label>
          <label class="col-span-2 space-y-1">
            <span class="text-slate-400">初始偏移 offset_sec（秒，留空保持自动/原值）</span>
            <input v-model="bindVideoForm.offset_sec" type="number" placeholder="0" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white font-mono" />
          </label>
        </div>
        <div class="flex justify-end gap-2">
          <button @click="bindingSession = null" class="px-3 py-1.5 rounded-lg bg-slate-800 text-xs text-slate-300 cursor-pointer">取消</button>
          <button @click="submitBindVideo" :disabled="bindVideoSaving" class="px-4 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-xs font-semibold text-white cursor-pointer">
            {{ bindVideoSaving ? '绑定中...' : '确认绑定' }}
          </button>
        </div>
      </div>
    </div>

    <!-- 视频精细编辑弹窗（偏移 / 来源 / 版本 / 换绑目标场次 / 标题） -->
    <div v-if="editingVideo" class="fixed inset-0 z-50 bg-black/75 flex items-center justify-center p-4" @click.self="editingVideo = null">
      <div class="w-full max-w-md rounded-2xl bg-slate-900 border border-slate-700 p-5 space-y-4">
        <div class="flex items-center justify-between">
          <h3 class="text-sm font-bold text-white">编辑视频 {{ editingVideo.bvid }}</h3>
          <button @click="editingVideo = null" class="text-slate-400 hover:text-white cursor-pointer"><X class="w-4 h-4" /></button>
        </div>
        <div class="grid grid-cols-2 gap-3 text-xs">
          <label class="space-y-1">
            <span class="text-slate-400">时间偏移 offset_sec（秒）</span>
            <input v-model.number="videoEditForm.offset_sec" type="number" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white font-mono" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">归属场次 ID（改数字即换绑）</span>
            <input v-model.number="videoEditForm.session_id" type="number" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white font-mono" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">来源类型</span>
            <select v-model="videoEditForm.source_type" class="w-full px-2.5 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white">
              <option value="official">official（官方回放）</option>
              <option value="third_party">third_party（第三方录播）</option>
            </select>
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">版本形态</span>
            <select v-model="videoEditForm.variant" class="w-full px-2.5 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white">
              <option value="official">官方原流</option>
              <option value="clean">纯净流</option>
              <option value="danmaku">弹幕版</option>
            </select>
          </label>
          <label class="col-span-2 space-y-1">
            <span class="text-slate-400">分P连载同步状态（sync_status）</span>
            <select v-model="videoEditForm.sync_status" class="w-full px-2.5 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white">
              <option value="updating">updating（连载追更中 · 定时复查分P增长）</option>
              <option value="settled">settled（已封口稳态 · 停止自动轮询）</option>
              <option value="locked">locked（人工锁定 · 跳过自动复查与状态改写）</option>
            </select>
          </label>
          <label class="col-span-2 space-y-1">
            <span class="text-slate-400">视频标题</span>
            <input v-model="videoEditForm.title" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
        </div>
        <div class="flex justify-end gap-2">
          <button @click="editingVideo = null" class="px-3 py-1.5 rounded-lg bg-slate-800 text-xs text-slate-300 cursor-pointer">取消</button>
          <button @click="saveVideoEdit" class="px-4 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-xs font-semibold text-white cursor-pointer">保存修改</button>
        </div>
      </div>
    </div>
  </div>
</template>
