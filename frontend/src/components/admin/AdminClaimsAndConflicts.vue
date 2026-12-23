<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import {
  AlertTriangle,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  ExternalLink,
  GitCompare,
  HelpCircle,
  Loader2,
  Lock,
  RefreshCw,
  RotateCcw,
  ShieldBan,
  Sparkles,
  Trash2,
} from 'lucide-vue-next'
import {
  api,
  type AIDraftSegment,
  type AdminAIJobSummary,
  type AdminClaimItem,
  type AdminConflictGroup,
  type UnconfirmedDraftItem,
} from '../../api/client'
import { formatTimestamp } from '../../utils/format'

const props = defineProps<{
  mode: 'conflicts' | 'claims'
}>()

const emit = defineEmits<{
  (e: 'toast', payload: { type: 'ok' | 'err'; text: string }): void
  (e: 'refresh-overview'): void
}>()

const loading = ref(false)
// Conflicts
const conflicts = ref<AdminConflictGroup[]>([])
// Claims & AI Jobs
const claimSubTab = ref<'claims' | 'unconfirmed' | 'jobs'>('claims')
const claimStatus = ref<'active' | 'reverted' | 'all'>('active')
const claims = ref<AdminClaimItem[]>([])
const unconfirmedList = ref<UnconfirmedDraftItem[]>([])
const aiJobs = ref<AdminAIJobSummary[]>([])
const jobQuery = ref('')
const jobOnlyUnconfirmed = ref(true)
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

async function loadData() {
  loading.value = true
  try {
    if (props.mode === 'conflicts') {
      const res = await api.admin.listConflicts()
      conflicts.value = res.items || []
    } else if (claimSubTab.value === 'claims') {
      const res = await api.admin.listClaims(claimStatus.value, 150)
      claims.value = res.items || []
    } else if (claimSubTab.value === 'unconfirmed') {
      const res = await api.listUnconfirmedDrafts(undefined, { force: true })
      unconfirmedList.value = res.items || []
    } else {
      const res = await api.admin.listAIJobs({
        only_unconfirmed: jobOnlyUnconfirmed.value,
        q: jobQuery.value.trim(),
        limit: 150,
      })
      aiJobs.value = res.items || []
    }
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '加载数据失败' })
  } finally {
    loading.value = false
  }
}

async function resolveKeepSegment(group: AdminConflictGroup, keepUuid: string, lockKept: boolean) {
  const deleteUuids = group.segments.filter((s) => s.uuid !== keepUuid).map((s) => s.uuid)
  if (!confirm(`确认采纳该条${lockKept ? '并锁定' : ''}，同时将本组其余 ${deleteUuids.length} 条冲突切片移入回收站？`)) return
  try {
    const res = await api.admin.resolveConflict({
      keep_uuid: keepUuid,
      lock_kept: lockKept,
      delete_uuids: deleteUuids,
    })
    emit('toast', { type: 'ok', text: `冲突已裁决：已移入回收站 ${res.deleted_count} 条` })
    await loadData()
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '裁决失败' })
  }
}

async function revertClaim(item: AdminClaimItem, shadowban: boolean) {
  const msg = shadowban
    ? `确认撤回「${item.game_name}」认领，恢复为待确认未知游戏，并同时 Shadowban 提交者 (${item.nickname || item.submitter_id.slice(0, 8)})？`
    : `确认撤回「${item.game_name}」认领并恢复为「未知游戏（待确认）」？`
  if (!confirm(msg)) return
  try {
    await api.admin.revertClaim(item.id, shadowban)
    emit('toast', { type: 'ok', text: shadowban ? '已撤回认领并影封提交者' : '已撤回认领并退回待确认队列' })
    await loadData()
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '撤回失败' })
  }
}

async function dismissUnconfirmed(item: UnconfirmedDraftItem) {
  if (!confirm(`确认将 ${item.stream_date} (${formatTimestamp(item.start_time)}~${formatTimestamp(item.end_time)}) 标记为非游戏/跳过？`)) return
  try {
    await api.admin.dismissUnconfirmedDraft(item.session_id, item.draft_id)
    unconfirmedList.value = unconfirmedList.value.filter(
      (x) => !(x.session_id === item.session_id && x.draft_id === item.draft_id)
    )
    emit('toast', { type: 'ok', text: '已跳过该待确认片段' })
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '操作失败' })
  }
}

async function deleteSessionJobs(job: AdminAIJobSummary) {
  if (!confirm(`确认删除场次 #${job.session_id} (${job.stream_date}) 的全部 AI 视觉分段草稿？（不影响已入库的人工切片）`)) return
  try {
    await api.admin.deleteSessionAIJobs(job.session_id)
    aiJobs.value = aiJobs.value.filter((x) => x.session_id !== job.session_id)
    emit('toast', { type: 'ok', text: `已清除场次 #${job.session_id} 的视觉草稿` })
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '删除失败' })
  }
}

watch(() => props.mode, loadData)
watch([claimSubTab, claimStatus, jobOnlyUnconfirmed], loadData)
onMounted(loadData)
</script>

<template>
  <!-- 模式一：重叠冲突裁决队列 -->
  <div v-if="mode === 'conflicts'" class="space-y-4">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div>
        <h3 class="text-sm font-bold text-white flex items-center gap-2">
          <GitCompare class="w-4 h-4 text-rose-400" />
          重叠切片冲突裁决队列
          <span class="px-2 py-0.5 rounded-full text-[11px] bg-rose-500/20 text-rose-300 border border-rose-500/35">
            {{ conflicts.length }} 组待裁决
          </span>
        </h3>
        <p class="text-[11px] text-slate-400 mt-0.5">
          自动发现同一场次内时间重叠 ≥30s 的多版本竞争切片；一键选定胜出者并锁定，落选条目自动移入软删除回收站（可随时还原）。
        </p>
      </div>
      <button
        @click="loadData"
        :disabled="loading"
        class="px-3 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-200 inline-flex items-center gap-1.5 cursor-pointer"
      >
        <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
        重新扫描
      </button>
    </div>

    <div v-if="loading && conflicts.length === 0" class="py-12 text-center text-slate-400 text-sm">
      <Loader2 class="w-5 h-5 animate-spin inline mr-2" />正在扫描全库重叠冲突...
    </div>

    <div
      v-else-if="conflicts.length === 0"
      class="rounded-2xl bg-slate-900 border border-emerald-500/25 p-10 text-center space-y-2"
    >
      <CheckCircle2 class="w-8 h-8 text-emerald-400 mx-auto" />
      <div class="text-sm font-semibold text-white">全库无重叠切片冲突</div>
      <div class="text-xs text-slate-400">所有人工切片的时间轴均干净一致。</div>
    </div>

    <div v-else class="space-y-4">
      <div
        v-for="(grp, gIdx) in conflicts"
        :key="`${grp.session_id}-${gIdx}`"
        class="rounded-2xl bg-slate-900 border border-slate-800 overflow-hidden"
      >
        <div class="px-4 py-3 bg-slate-950/70 border-b border-slate-800 flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-2 min-w-0">
            <span class="px-2 py-0.5 rounded bg-rose-500/20 text-rose-300 text-[11px] font-semibold shrink-0">
              {{ grp.reason === 'diff_game' ? '游戏不同冲突' : grp.reason === 'diff_subtag' ? '子标签冲突' : '区间重复' }}
            </span>
            <span class="font-mono text-xs text-sky-300 shrink-0">{{ grp.stream_date }}</span>
            <span class="text-xs text-slate-200 truncate">{{ grp.session_title }}</span>
            <span class="text-[11px] text-slate-500 shrink-0">重叠 {{ Math.round(grp.overlap_sec) }}s</span>
          </div>
          <a
            v-if="grp.primary_bvid"
            :href="`/workbench/${grp.primary_bvid}?t=${Math.floor(grp.segments[0]?.start_time || 0)}`"
            target="_blank"
            class="text-xs text-sky-400 hover:underline inline-flex items-center gap-1 shrink-0"
          >
            去工作台核对 <ExternalLink class="w-3 h-3" />
          </a>
        </div>

        <div class="grid grid-cols-1 md:grid-cols-2 divide-y md:divide-y-0 md:divide-x divide-slate-800">
          <div v-for="seg in grp.segments" :key="seg.uuid" class="p-4 flex flex-col justify-between gap-3">
            <div class="space-y-1.5">
              <div class="flex items-center justify-between gap-2">
                <span class="inline-flex items-center gap-1.5 font-semibold text-sm text-white">
                  <span class="w-2.5 h-2.5 rounded-full shrink-0" :style="{ backgroundColor: seg.game_color }"></span>
                  {{ seg.game_name }}
                  <span v-if="seg.sub_tag" class="px-1.5 py-0.5 rounded bg-slate-800 text-[10px] text-sky-300">{{ seg.sub_tag }}</span>
                </span>
                <span class="text-xs font-mono" :class="seg.score > 0 ? 'text-emerald-400' : 'text-rose-400'">
                  赞 {{ seg.upvotes }} / 踩 {{ seg.downvotes }} ({{ seg.score > 0 ? '+' : '' }}{{ seg.score }})
                </span>
              </div>
              <div class="text-xs font-mono text-slate-300">
                {{ formatTimestamp(seg.start_time) }} → {{ formatTimestamp(seg.end_time) }}
                <span class="text-slate-500 ml-1.5">({{ Math.round((seg.end_time - seg.start_time) / 60) }} 分钟)</span>
              </div>
              <div class="text-[11px] text-slate-400 flex flex-wrap items-center gap-2">
                <span>提交者：{{ seg.submitter_nickname || seg.submitter_id.slice(0, 10) }} (Lv.{{ seg.submitter_trust_level }})</span>
                <span v-if="seg.locked" class="text-amber-300 inline-flex items-center gap-0.5">
                  <Lock class="w-3 h-3" /> 已锁
                </span>
                <span v-if="seg.note" class="text-slate-500">备注：{{ seg.note }}</span>
              </div>
            </div>

            <div class="flex items-center gap-2 pt-1">
              <button
                @click="resolveKeepSegment(grp, seg.uuid, true)"
                class="flex-1 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-xs font-semibold text-white cursor-pointer"
              >
                采纳此条并锁定（删除其余）
              </button>
              <button
                @click="resolveKeepSegment(grp, seg.uuid, false)"
                class="px-2.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-200 cursor-pointer"
              >
                仅保留
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>

  <!-- 模式二：众包认领审核 & 视觉分段管理 -->
  <div v-else class="space-y-4">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="inline-flex rounded-xl bg-slate-900 border border-slate-800 p-1 text-xs">
        <button
          @click="claimSubTab = 'claims'"
          class="px-3 py-1.5 rounded-lg font-medium transition cursor-pointer"
          :class="claimSubTab === 'claims' ? 'bg-violet-500/20 text-violet-200 border border-violet-500/40' : 'text-slate-400 hover:text-white'"
        >
          众包认领审核流水
        </button>
        <button
          @click="claimSubTab = 'unconfirmed'"
          class="px-3 py-1.5 rounded-lg font-medium transition cursor-pointer"
          :class="claimSubTab === 'unconfirmed' ? 'bg-amber-500/20 text-amber-200 border border-amber-500/40' : 'text-slate-400 hover:text-white'"
        >
          待认领队列快速跳过
        </button>
        <button
          @click="claimSubTab = 'jobs'"
          class="px-3 py-1.5 rounded-lg font-medium transition cursor-pointer"
          :class="claimSubTab === 'jobs' ? 'bg-sky-500/20 text-sky-200 border border-sky-500/40' : 'text-slate-400 hover:text-white'"
        >
          视觉分段 Job 管理
        </button>
      </div>

      <div class="flex items-center gap-2">
        <select
          v-if="claimSubTab === 'claims'"
          v-model="claimStatus"
          class="px-2.5 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-xs text-slate-200"
        >
          <option value="active">仅看生效认领</option>
          <option value="reverted">仅看已撤回</option>
          <option value="all">全部流水</option>
        </select>
        <label v-if="claimSubTab === 'jobs'" class="text-xs text-slate-300 inline-flex items-center gap-1.5">
          <input v-model="jobOnlyUnconfirmed" type="checkbox" class="accent-sky-500" />
          仅看有待认项
        </label>
        <input
          v-if="claimSubTab === 'jobs'"
          v-model="jobQuery"
          @keyup.enter="loadData"
          placeholder="搜索日期 / 标题 / BV..."
          class="px-2.5 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-xs text-white w-44"
        />
        <button
          @click="loadData"
          class="px-3 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-200 inline-flex items-center gap-1 cursor-pointer"
        >
          <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
          刷新
        </button>
      </div>
    </div>

    <!-- 子视图 A：众包认领审核流水 -->
    <div v-if="claimSubTab === 'claims'" class="space-y-3">
      <div v-if="claims.length === 0" class="rounded-2xl bg-slate-900 border border-slate-800 p-10 text-center text-sm text-slate-400">
        暂无匹配的众包帮认游戏记录（此流水会记录之后所有新产生的众包认领，支持一键精确撤回）。
      </div>
      <div
        v-for="cl in claims"
        :key="cl.id"
        class="rounded-2xl bg-slate-900 border border-slate-800 p-4 flex flex-col md:flex-row gap-4 items-start"
      >
        <img
          v-if="cl.thumb_url"
          :src="cl.thumb_url"
          class="w-full md:w-52 aspect-video object-cover rounded-xl border border-slate-800 shrink-0 bg-slate-950"
          loading="lazy"
        />
        <div class="flex-1 min-w-0 space-y-1.5">
          <div class="flex flex-wrap items-center gap-2">
            <span
              class="px-2 py-0.5 rounded text-[11px] font-semibold"
              :class="cl.status === 'active' ? 'bg-emerald-500/20 text-emerald-300' : 'bg-slate-800 text-slate-400'"
            >
              {{ cl.status === 'active' ? '生效中' : '已撤回' }}
            </span>
            <span class="text-sm font-bold text-white">{{ cl.game_name }}</span>
            <span v-if="cl.sub_tag" class="px-1.5 py-0.5 rounded bg-slate-800 text-[11px] text-sky-300">{{ cl.sub_tag }}</span>
            <span class="text-xs font-mono text-slate-400">{{ cl.session_date }} · {{ formatTimestamp(cl.start_time) }}~{{ formatTimestamp(cl.end_time) }}</span>
          </div>
          <div class="text-xs text-slate-400 truncate">{{ cl.session_title }}</div>
          <div class="text-[11px] text-slate-500 flex flex-wrap items-center gap-3">
            <span>提交者：{{ cl.nickname || cl.submitter_id.slice(0, 10) }} (Lv.{{ cl.submitter_trust_level ?? 0 }})</span>
            <span v-if="cl.submitter_shadowbanned" class="text-rose-400">已影封</span>
            <span>时间：{{ new Date(cl.created_at).toLocaleString() }}</span>
            <a
              v-if="cl.primary_bvid"
              :href="`/workbench/${cl.primary_bvid}?t=${Math.floor(cl.start_time)}`"
              target="_blank"
              class="text-sky-400 hover:underline inline-flex items-center gap-1"
            >
              工作台查看 <ExternalLink class="w-3 h-3" />
            </a>
          </div>
        </div>
        <div v-if="cl.status === 'active'" class="flex md:flex-col gap-2 shrink-0 w-full md:w-auto">
          <button
            @click="revertClaim(cl, false)"
            class="flex-1 px-3 py-1.5 rounded-lg bg-amber-500/20 hover:bg-amber-500/30 border border-amber-500/35 text-xs font-medium text-amber-200 inline-flex items-center justify-center gap-1.5 cursor-pointer"
          >
            <RotateCcw class="w-3.5 h-3.5" />
            撤回认领
          </button>
          <button
            @click="revertClaim(cl, true)"
            class="flex-1 px-3 py-1.5 rounded-lg bg-rose-500/20 hover:bg-rose-500/30 border border-rose-500/35 text-xs font-medium text-rose-200 inline-flex items-center justify-center gap-1.5 cursor-pointer"
          >
            <ShieldBan class="w-3.5 h-3.5" />
            撤回并影封
          </button>
        </div>
      </div>
    </div>

    <!-- 子视图 B：待认领队列后台快速跳过（清理明显黑屏/待机/非游戏误切） -->
    <div v-else-if="claimSubTab === 'unconfirmed'" class="space-y-3">
      <div class="text-xs text-slate-400">
        当前剩余 <strong class="text-white">{{ unconfirmedList.length }}</strong> 条待认领未知片段，可直接把明显非游戏（黑屏/待机/片头）标记跳过，不再打扰前端观众。
      </div>
      <div class="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-3">
        <div
          v-for="it in unconfirmedList.slice(0, 60)"
          :key="`${it.session_id}-${it.draft_id}`"
          class="rounded-xl bg-slate-900 border border-slate-800 overflow-hidden flex flex-col"
        >
          <img v-if="it.thumb_url" :src="it.thumb_url" class="w-full aspect-video object-cover bg-slate-950" loading="lazy" />
          <div v-else class="w-full aspect-video bg-slate-950 flex items-center justify-center text-xs text-slate-500">
            <HelpCircle class="w-4 h-4 mr-1" />无预览图
          </div>
          <div class="p-3 space-y-2 flex-1 flex flex-col justify-between">
            <div class="space-y-1">
              <div class="flex items-center justify-between text-xs">
                <span class="font-mono text-sky-300">{{ it.stream_date }}</span>
                <span class="font-mono text-slate-400">{{ formatTimestamp(it.start_time) }}~{{ formatTimestamp(it.end_time) }} ({{ Math.round(it.duration_sec / 60) }}m)</span>
              </div>
              <div class="text-xs text-slate-300 line-clamp-1">{{ it.session_title }}</div>
            </div>
            <div class="flex items-center justify-between gap-2 pt-1">
              <a
                v-if="it.primary_bvid"
                :href="`/workbench/${it.primary_bvid}?draft=${encodeURIComponent(it.draft_id)}&t=${Math.floor(it.start_time)}`"
                target="_blank"
                class="text-xs text-sky-400 hover:underline inline-flex items-center gap-1"
              >
                去工作台 <ExternalLink class="w-3 h-3" />
              </a>
              <button
                @click="dismissUnconfirmed(it)"
                class="px-2.5 py-1 rounded-lg bg-slate-800 hover:bg-rose-600/80 text-xs text-slate-200 hover:text-white cursor-pointer"
              >
                标为非游戏/跳过
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- 子视图 C：视觉分段 AI Job 列表 -->
    <div v-else class="rounded-2xl bg-slate-900 border border-slate-800 overflow-hidden">
      <div class="overflow-x-auto">
        <table class="w-full text-left text-xs">
          <thead class="bg-slate-950/80 text-slate-400 border-b border-slate-800">
            <tr>
              <th class="px-4 py-2.5">场次</th>
              <th class="px-4 py-2.5">模型 / 引擎</th>
              <th class="px-4 py-2.5">总草稿</th>
              <th class="px-4 py-2.5">已识别</th>
              <th class="px-4 py-2.5">待认领</th>
              <th class="px-4 py-2.5 text-right">操作</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-slate-800/70">
            <template v-for="j in aiJobs" :key="j.job_id">
            <tr class="hover:bg-slate-800/30">
              <td class="px-4 py-2.5">
                <div class="font-mono text-sky-300">{{ j.stream_date }} · #{{ j.session_id }}</div>
                <div class="text-slate-300 truncate max-w-sm">{{ j.session_title }}</div>
              </td>
              <td class="px-4 py-2.5 text-slate-400 font-mono">{{ j.model || '-' }}</td>
              <td class="px-4 py-2.5 text-slate-200">{{ j.total_drafts }}</td>
              <td class="px-4 py-2.5 text-emerald-400">{{ j.confirmed_drafts }}</td>
              <td class="px-4 py-2.5">
                <span
                  class="px-2 py-0.5 rounded-full font-semibold"
                  :class="j.unconfirmed_count > 0 ? 'bg-amber-500/20 text-amber-300' : 'bg-slate-800 text-slate-500'"
                >
                  {{ j.unconfirmed_count }}
                </span>
              </td>
              <td class="px-4 py-2.5 text-right space-x-2">
                <button
                  v-if="j.total_drafts > 0"
                  @click="toggleJobDrafts(j.job_id)"
                  class="px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 text-slate-200 cursor-pointer inline-flex items-center gap-1"
                >
                  <ChevronUp v-if="expandedJobIds[j.job_id]" class="w-3 h-3" />
                  <ChevronDown v-else class="w-3 h-3" />
                  日志
                </button>
                <a
                  v-if="j.primary_bvid"
                  :href="`/workbench/${j.primary_bvid}`"
                  target="_blank"
                  class="text-sky-400 hover:underline"
                >
                  工作台
                </a>
                <button
                  @click="deleteSessionJobs(j)"
                  class="px-2 py-1 rounded bg-rose-500/15 hover:bg-rose-500/30 text-rose-300 cursor-pointer inline-flex items-center gap-1"
                >
                  <Trash2 class="w-3 h-3" /> 清草稿
                </button>
              </td>
            </tr>
            <tr v-if="expandedJobIds[j.job_id]" class="bg-slate-950/75">
              <td colspan="6" class="px-4 py-3">
                <div v-if="jobDraftsLoading[j.job_id]" class="py-2 text-center text-[11px] text-slate-400">
                  <Loader2 class="w-3.5 h-3.5 inline animate-spin mr-1" />加载草稿识别日志...
                </div>
                <div v-else-if="!jobDraftsMap[j.job_id] || jobDraftsMap[j.job_id].length === 0" class="py-2 text-center text-[11px] text-slate-500">
                  暂无草稿明细
                </div>
                <div v-else class="space-y-1.5">
                  <div
                    v-for="d in jobDraftsMap[j.job_id]"
                    :key="d.id"
                    class="px-2.5 py-1.5 rounded-lg bg-slate-900/90 border border-slate-800/80 flex flex-col gap-1"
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
              </td>
            </tr>
            </template>
          </tbody>
        </table>
      </div>
    </div>
  </div>
</template>
