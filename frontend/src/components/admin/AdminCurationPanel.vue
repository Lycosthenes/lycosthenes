<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  Edit3,
  Eye,
  EyeOff,
  GitCompare,
  Layers,
  Lock,
  RotateCcw,
  Search,
  Sparkles,
  Trash2,
  Unlock,
  X,
} from 'lucide-vue-next'
import { api, type AdminOverview, type AdminTrashSegment, type SegmentItem } from '../../api/client'
import { formatTimestamp } from '../../utils/format'
import AdminClaimsAndConflicts from './AdminClaimsAndConflicts.vue'

export type CurationSubTab = 'conflicts' | 'active' | 'trash' | 'claims'

const props = defineProps<{
  subTab: CurationSubTab
  overview: AdminOverview | null
  reloadNonce: number
}>()

const emit = defineEmits<{
  (e: 'update:subTab', val: CurationSubTab): void
  (e: 'toast', payload: { type: 'ok' | 'err'; text: string }): void
  (e: 'refresh-overview'): void
}>()

const segments = ref<SegmentItem[]>([])
const trashSegments = ref<AdminTrashSegment[]>([])
const segStatus = ref<'all' | 'disputed' | 'locked' | 'shadow'>('all')
const segQuery = ref('')
const selectedSegUUIDs = ref<string[]>([])
const batchTargetGameId = ref<number | ''>('')
const editingSeg = ref<SegmentItem | null>(null)
const segEditForm = ref({ start_time: 0, end_time: 0, sub_tag: '', note: '', game_id: 0 })

const allSelectedOnPage = computed(
  () => segments.value.length > 0 && selectedSegUUIDs.value.length === segments.value.length
)

async function loadData() {
  try {
    if (props.subTab === 'active') {
      selectedSegUUIDs.value = []
      const res = await api.admin.listSegments({
        status: segStatus.value === 'all' ? '' : segStatus.value,
        q: segQuery.value.trim(),
        limit: 200,
      })
      segments.value = res.items || []
    } else if (props.subTab === 'trash') {
      const res = await api.admin.listTrashSegments(150)
      trashSegments.value = res.items || []
    }
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '加载切片数据失败' })
  }
}

function selectSubTab(next: CurationSubTab) {
  if (props.subTab === next) {
    void loadData()
  } else {
    emit('update:subTab', next)
  }
}

watch(() => props.subTab, () => {
  void loadData()
})

watch(() => props.reloadNonce, () => {
  void loadData()
})

onMounted(() => {
  void loadData()
})

function toggleSelectAllSegments() {
  if (allSelectedOnPage.value) {
    selectedSegUUIDs.value = []
  } else {
    selectedSegUUIDs.value = segments.value.map((s) => s.uuid)
  }
}

function toggleSelectSeg(uuid: string) {
  if (selectedSegUUIDs.value.includes(uuid)) {
    selectedSegUUIDs.value = selectedSegUUIDs.value.filter((u) => u !== uuid)
  } else {
    selectedSegUUIDs.value = [...selectedSegUUIDs.value, uuid]
  }
}

async function runBatchSegments(action: 'lock' | 'unlock' | 'shadow_hide' | 'shadow_show' | 'delete' | 'set_game') {
  if (selectedSegUUIDs.value.length === 0) return
  if (action === 'set_game' && !batchTargetGameId.value) {
    emit('toast', { type: 'err', text: '请先填写目标游戏 ID' })
    return
  }
  const labelMap: Record<string, string> = {
    lock: '批量锁定',
    unlock: '批量解锁',
    shadow_hide: '批量暗影隐藏',
    shadow_show: '批量恢复显示',
    delete: '批量移入回收站',
    set_game: `批量修改游戏为 #${batchTargetGameId.value}`,
  }
  if (!window.confirm(`确认对已勾选的 ${selectedSegUUIDs.value.length} 条切片执行「${labelMap[action]}」吗？`)) {
    return
  }
  try {
    const res = await api.admin.batchSegments({
      uuids: selectedSegUUIDs.value,
      action,
      game_id: action === 'set_game' ? Number(batchTargetGameId.value) : undefined,
    })
    emit('toast', { type: 'ok', text: `${labelMap[action]}完成：影响 ${res.affected} 条切片` })
    selectedSegUUIDs.value = []
    emit('refresh-overview')
    await loadData()
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '批量操作失败' })
  }
}

function openEditSegment(seg: SegmentItem) {
  editingSeg.value = seg
  segEditForm.value = {
    start_time: Math.floor(seg.start_time),
    end_time: Math.floor(seg.end_time),
    sub_tag: seg.sub_tag || '',
    note: seg.note || '',
    game_id: seg.game_id,
  }
}

async function saveSegmentEdit() {
  if (!editingSeg.value) return
  try {
    const updated = await api.admin.patchSegment(editingSeg.value.uuid, segEditForm.value)
    const idx = segments.value.findIndex((s) => s.uuid === updated.uuid)
    if (idx >= 0) segments.value[idx] = updated
    editingSeg.value = null
    emit('toast', { type: 'ok', text: '切片修改已保存' })
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '保存失败' })
  }
}

async function toggleSegmentLock(seg: SegmentItem) {
  try {
    const updated = await api.admin.patchSegment(seg.uuid, { locked: !seg.locked })
    const idx = segments.value.findIndex((s) => s.uuid === updated.uuid)
    if (idx >= 0) segments.value[idx] = updated
    emit('toast', { type: 'ok', text: updated.locked ? '已锁定切片（免疫普通踩票）' : '已解除切片锁定' })
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '操作失败' })
  }
}

async function toggleSegmentShadow(seg: SegmentItem) {
  try {
    const updated = await api.admin.patchSegment(seg.uuid, { shadow_hidden: !seg.shadow_hidden })
    const idx = segments.value.findIndex((s) => s.uuid === updated.uuid)
    if (idx >= 0) segments.value[idx] = updated
    emit('toast', { type: 'ok', text: updated.shadow_hidden ? '已暗影隐藏切片' : '已恢复切片公开显示' })
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '操作失败' })
  }
}

async function removeSegment(seg: SegmentItem) {
  if (
    !window.confirm(
      `确认将切片 [${seg.game?.name || seg.game_id}] (${formatTimestamp(seg.start_time)}-${formatTimestamp(seg.end_time)}) 移入回收站吗？（可在回收站随时还原）`
    )
  ) {
    return
  }
  try {
    await api.admin.deleteSegment(seg.uuid, false)
    segments.value = segments.value.filter((s) => s.uuid !== seg.uuid)
    selectedSegUUIDs.value = selectedSegUUIDs.value.filter((u) => u !== seg.uuid)
    emit('toast', { type: 'ok', text: '已移入回收站（可随时还原）' })
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '删除失败' })
  }
}

async function restoreTrashSegment(seg: AdminTrashSegment) {
  try {
    await api.admin.restoreSegment(seg.uuid)
    trashSegments.value = trashSegments.value.filter((x) => x.uuid !== seg.uuid)
    emit('toast', { type: 'ok', text: `已从回收站恢复切片 [${seg.game?.name || seg.game_id}]` })
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '恢复失败' })
  }
}

async function hardDeleteTrashSegment(seg: AdminTrashSegment) {
  if (!window.confirm('彻底删除后将无法恢复，确认永久销毁该切片吗？')) return
  try {
    await api.admin.deleteSegment(seg.uuid, true)
    trashSegments.value = trashSegments.value.filter((x) => x.uuid !== seg.uuid)
    emit('toast', { type: 'ok', text: '已永久销毁该切片' })
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '彻底删除失败' })
  }
}

async function purgeAllTrash() {
  if (!window.confirm(`确认清空回收站全部 ${trashSegments.value.length} 条已软删除切片？此操作不可撤销。`)) return
  try {
    const res = await api.admin.purgeTrash(0)
    trashSegments.value = []
    emit('toast', { type: 'ok', text: `回收站已清空，永久移除 ${res.purged} 条切片` })
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '清空回收站失败' })
  }
}
</script>

<template>
  <div class="space-y-4">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="inline-flex flex-wrap rounded-xl bg-slate-900 border border-slate-800 p-1 text-xs gap-0.5">
        <button
          @click="selectSubTab('conflicts')"
          class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1.5 cursor-pointer"
          :class="subTab === 'conflicts' ? 'bg-rose-500/20 text-rose-200' : 'text-slate-400 hover:text-white'"
        >
          <GitCompare class="w-3.5 h-3.5" />
          冲突裁决
          <span
            v-if="overview?.stats?.overlap_conflicts"
            class="px-1.5 py-0.5 rounded-full text-[10px] font-bold bg-rose-500 text-white leading-none"
          >
            {{ overview.stats.overlap_conflicts }}
          </span>
        </button>
        <button
          @click="selectSubTab('active')"
          class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1.5 cursor-pointer"
          :class="subTab === 'active' ? 'bg-sky-500/20 text-sky-300' : 'text-slate-400 hover:text-white'"
        >
          <Layers class="w-3.5 h-3.5" />
          线上切片
        </button>
        <button
          @click="selectSubTab('trash')"
          class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1.5 cursor-pointer"
          :class="subTab === 'trash' ? 'bg-rose-500/20 text-rose-200' : 'text-slate-400 hover:text-white'"
        >
          <Trash2 class="w-3.5 h-3.5" />
          回收站 ({{ overview?.stats?.trash_segments || trashSegments.length }})
        </button>
        <button
          @click="selectSubTab('claims')"
          class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1.5 cursor-pointer"
          :class="subTab === 'claims' ? 'bg-violet-500/20 text-violet-200' : 'text-slate-400 hover:text-white'"
        >
          <Sparkles class="w-3.5 h-3.5" />
          帮认审核 & 历史草稿
          <span
            v-if="overview?.stats?.active_unconfirmed"
            class="px-1.5 py-0.5 rounded-full text-[10px] bg-violet-500/25 text-violet-200 leading-none"
          >
            {{ overview.stats.active_unconfirmed }}
          </span>
        </button>
      </div>

      <div v-if="subTab === 'active'" class="flex flex-wrap items-center gap-2">
        <select
          v-model="segStatus"
          @change="loadData"
          class="px-2.5 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-xs text-slate-200"
        >
          <option value="all">全部切片</option>
          <option value="disputed">争议低分</option>
          <option value="locked">已锁定</option>
          <option value="shadow">暗影隐藏</option>
        </select>
        <div class="relative">
          <Search class="w-3.5 h-3.5 text-slate-500 absolute left-2.5 top-1/2 -translate-y-1/2" />
          <input
            v-model="segQuery"
            @keyup.enter="loadData"
            placeholder="搜游戏 / BV / 提交者 / 备注..."
            class="pl-8 pr-3 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-xs text-white w-56"
          />
        </div>
        <button @click="loadData" class="px-3 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-xs text-white cursor-pointer">
          筛选
        </button>
      </div>

      <div v-else-if="subTab === 'trash'" class="flex items-center gap-2">
        <button
          v-if="trashSegments.length > 0"
          @click="purgeAllTrash"
          class="px-3 py-1.5 rounded-lg bg-rose-600 hover:bg-rose-500 text-xs font-semibold text-white cursor-pointer"
        >
          清空回收站（永久销毁）
        </button>
      </div>
    </div>

    <!-- 子视图 1：重叠冲突裁决 -->
    <AdminClaimsAndConflicts
      v-if="subTab === 'conflicts'"
      mode="conflicts"
      @toast="(p) => emit('toast', p)"
      @refresh-overview="emit('refresh-overview')"
    />

    <!-- 子视图 2：帮认审核 & 视觉分段管理 -->
    <AdminClaimsAndConflicts
      v-else-if="subTab === 'claims'"
      mode="claims"
      @toast="(p) => emit('toast', p)"
      @refresh-overview="emit('refresh-overview')"
    />

    <!-- 批量操作浮条 -->
    <div
      v-if="subTab === 'active' && selectedSegUUIDs.length > 0"
      class="p-3 rounded-xl bg-sky-950/70 border border-sky-500/40 flex flex-wrap items-center gap-2 text-xs"
    >
      <span class="font-semibold text-sky-200 mr-1">已勾选 {{ selectedSegUUIDs.length }} 条：</span>
      <button @click="runBatchSegments('lock')" class="px-2.5 py-1 rounded bg-amber-500/20 text-amber-200 hover:bg-amber-500/30 cursor-pointer">批量锁定</button>
      <button @click="runBatchSegments('unlock')" class="px-2.5 py-1 rounded bg-slate-800 text-slate-200 hover:bg-slate-700 cursor-pointer">批量解锁</button>
      <button @click="runBatchSegments('shadow_hide')" class="px-2.5 py-1 rounded bg-slate-800 text-slate-200 hover:bg-slate-700 cursor-pointer">批量影藏</button>
      <button @click="runBatchSegments('shadow_show')" class="px-2.5 py-1 rounded bg-emerald-500/20 text-emerald-200 hover:bg-emerald-500/30 cursor-pointer">批量恢复显示</button>
      <div class="inline-flex items-center gap-1 ml-1">
        <input
          v-model.number="batchTargetGameId"
          type="number"
          placeholder="目标游戏ID"
          class="w-24 px-2 py-1 rounded bg-slate-950 border border-slate-700 text-xs text-white"
        />
        <button @click="runBatchSegments('set_game')" class="px-2.5 py-1 rounded bg-indigo-600 hover:bg-indigo-500 text-white cursor-pointer">批量改游戏</button>
      </div>
      <button @click="runBatchSegments('delete')" class="ml-auto px-2.5 py-1 rounded bg-rose-600 hover:bg-rose-500 text-white cursor-pointer">
        批量移入回收站
      </button>
    </div>

    <!-- 线上切片表格 -->
    <div v-if="subTab === 'active'" class="rounded-2xl bg-slate-900 border border-slate-800 overflow-hidden">
      <div class="overflow-x-auto">
        <table class="w-full text-left text-xs">
          <thead class="bg-slate-950/80 text-slate-400 border-b border-slate-800">
            <tr>
              <th class="px-3 py-2.5 w-8">
                <input type="checkbox" :checked="allSelectedOnPage" @change="toggleSelectAllSegments" class="accent-sky-500" />
              </th>
              <th class="px-3 py-2.5">游戏 / 标签</th>
              <th class="px-3 py-2.5">场次 / 时间区间</th>
              <th class="px-3 py-2.5">票数 / 状态</th>
              <th class="px-3 py-2.5">提交者</th>
              <th class="px-3 py-2.5 text-right">操作</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-slate-800/70">
            <tr v-for="seg in segments" :key="seg.uuid" class="hover:bg-slate-800/30">
              <td class="px-3 py-2.5">
                <input
                  type="checkbox"
                  :checked="selectedSegUUIDs.includes(seg.uuid)"
                  @change="toggleSelectSeg(seg.uuid)"
                  class="accent-sky-500"
                />
              </td>
              <td class="px-3 py-2.5">
                <div class="font-semibold text-white flex items-center gap-1.5">
                  <span class="w-2 h-2 rounded-full" :style="{ backgroundColor: seg.game?.color || '#38bdf8' }"></span>
                  <span>{{ seg.game?.name || `#${seg.game_id}` }}</span>
                  <span v-if="seg.sub_tag" class="px-1.5 py-0.5 rounded bg-slate-800 text-[10px] text-sky-300">{{ seg.sub_tag }}</span>
                </div>
                <div v-if="seg.note" class="text-[11px] text-slate-500 truncate max-w-xs">{{ seg.note }}</div>
              </td>
              <td class="px-3 py-2.5 font-mono">
                <div class="text-slate-200">{{ formatTimestamp(seg.start_time) }} → {{ formatTimestamp(seg.end_time) }}</div>
                <div class="text-[11px] text-slate-500">
                  {{ (seg as any).session_date || `Session #${seg.session_id}` }} ·
                  <a v-if="seg.bvid" :href="`/workbench/${seg.bvid}?t=${Math.floor(seg.start_time)}`" target="_blank" class="text-sky-400 hover:underline">
                    {{ seg.bvid }}
                  </a>
                </div>
              </td>
              <td class="px-3 py-2.5">
                <div class="font-mono" :class="seg.score > 0 ? 'text-emerald-400' : 'text-rose-400'">
                  +{{ seg.upvotes }} / -{{ seg.downvotes }} ({{ seg.score }})
                </div>
                <div class="flex items-center gap-1 mt-0.5">
                  <span v-if="seg.locked" class="px-1.5 py-0.5 rounded bg-amber-500/20 text-amber-300 text-[10px]">已锁</span>
                  <span v-if="seg.shadow_hidden" class="px-1.5 py-0.5 rounded bg-rose-500/20 text-rose-300 text-[10px]">影藏</span>
                </div>
              </td>
              <td class="px-3 py-2.5 text-slate-300">
                <div>{{ (seg as any).submitter_nickname || seg.submitter_id.slice(0, 10) }}</div>
                <div class="text-[10px] text-slate-500 font-mono">Lv.{{ (seg as any).submitter_trust_level ?? 0 }}</div>
              </td>
              <td class="px-3 py-2.5 text-right whitespace-nowrap space-x-1">
                <button @click="openEditSegment(seg)" class="p-1.5 rounded bg-slate-800 hover:bg-slate-700 text-sky-300 cursor-pointer" title="编辑">
                  <Edit3 class="w-3.5 h-3.5" />
                </button>
                <button @click="toggleSegmentLock(seg)" class="p-1.5 rounded bg-slate-800 hover:bg-slate-700 text-amber-300 cursor-pointer" title="锁定/解锁">
                  <Unlock v-if="seg.locked" class="w-3.5 h-3.5" />
                  <Lock v-else class="w-3.5 h-3.5" />
                </button>
                <button @click="toggleSegmentShadow(seg)" class="p-1.5 rounded bg-slate-800 hover:bg-slate-700 text-slate-300 cursor-pointer" title="暗影隐藏/恢复">
                  <Eye v-if="seg.shadow_hidden" class="w-3.5 h-3.5" />
                  <EyeOff v-else class="w-3.5 h-3.5" />
                </button>
                <button @click="removeSegment(seg)" class="p-1.5 rounded bg-rose-500/15 hover:bg-rose-500/30 text-rose-300 cursor-pointer" title="移入回收站">
                  <Trash2 class="w-3.5 h-3.5" />
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- 软删除回收站表格 -->
    <div v-else-if="subTab === 'trash'" class="rounded-2xl bg-slate-900 border border-slate-800 overflow-hidden">
      <div v-if="trashSegments.length === 0" class="p-10 text-center text-sm text-slate-400">
        回收站为空，无已删除切片。
      </div>
      <div v-else class="overflow-x-auto">
        <table class="w-full text-left text-xs">
          <thead class="bg-slate-950/80 text-slate-400 border-b border-slate-800">
            <tr>
              <th class="px-4 py-2.5">游戏</th>
              <th class="px-4 py-2.5">场次 / 时间区间</th>
              <th class="px-4 py-2.5">原提交者</th>
              <th class="px-4 py-2.5">删除时间</th>
              <th class="px-4 py-2.5 text-right">操作</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-slate-800/70">
            <tr v-for="sg in trashSegments" :key="sg.uuid" class="hover:bg-slate-800/30">
              <td class="px-4 py-2.5 font-semibold text-white">{{ sg.game?.name || `#${sg.game_id}` }}</td>
              <td class="px-4 py-2.5 font-mono text-slate-300">
                {{ sg.session_date || `#${sg.session_id}` }} · {{ formatTimestamp(sg.start_time) }}~{{ formatTimestamp(sg.end_time) }}
              </td>
              <td class="px-4 py-2.5 text-slate-400">{{ sg.submitter_nickname || sg.submitter_id.slice(0, 10) }}</td>
              <td class="px-4 py-2.5 text-slate-500">{{ sg.deleted_at_iso ? new Date(sg.deleted_at_iso).toLocaleString() : '-' }}</td>
              <td class="px-4 py-2.5 text-right space-x-2">
                <button
                  @click="restoreTrashSegment(sg)"
                  class="px-2.5 py-1 rounded bg-emerald-600/80 hover:bg-emerald-500 text-white inline-flex items-center gap-1 cursor-pointer"
                >
                  <RotateCcw class="w-3 h-3" /> 还原
                </button>
                <button
                  @click="hardDeleteTrashSegment(sg)"
                  class="px-2.5 py-1 rounded bg-rose-500/20 hover:bg-rose-500/40 text-rose-300 cursor-pointer"
                >
                  彻底删除
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>

    <!-- 切片编辑弹窗 -->
    <div v-if="editingSeg" class="fixed inset-0 z-50 bg-black/75 flex items-center justify-center p-4" @click.self="editingSeg = null">
      <div class="w-full max-w-md rounded-2xl bg-slate-900 border border-slate-700 p-5 space-y-4">
        <div class="flex items-center justify-between">
          <h3 class="text-sm font-bold text-white">编辑切片 #{{ editingSeg.uuid.slice(0, 8) }}</h3>
          <button @click="editingSeg = null" class="text-slate-400 hover:text-white cursor-pointer"><X class="w-4 h-4" /></button>
        </div>
        <div class="grid grid-cols-2 gap-3 text-xs">
          <label class="space-y-1">
            <span class="text-slate-400">开始秒数 (T_stream)</span>
            <input v-model.number="segEditForm.start_time" type="number" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">结束秒数 (T_stream)</span>
            <input v-model.number="segEditForm.end_time" type="number" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">游戏 ID</span>
            <input v-model.number="segEditForm.game_id" type="number" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">子标签</span>
            <input v-model="segEditForm.sub_tag" type="text" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
          <label class="col-span-2 space-y-1">
            <span class="text-slate-400">备注</span>
            <input v-model="segEditForm.note" type="text" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
        </div>
        <div class="flex justify-end gap-2">
          <button @click="editingSeg = null" class="px-3 py-1.5 rounded-lg bg-slate-800 text-xs text-slate-300 cursor-pointer">取消</button>
          <button @click="saveSegmentEdit" class="px-4 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-xs font-semibold text-white cursor-pointer">保存</button>
        </div>
      </div>
    </div>
  </div>
</template>
