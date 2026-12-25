<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Loader2, Sparkles } from 'lucide-vue-next'
import {
  api,
  type StreamSession,
  type TimelineShotsPayload,
  type VideoItem,
  type VisualAlignResult,
} from '../../api/client'
import { fetchLocalTimelineShotsForExistingVideo, isBiliBridgeAvailable } from '../../lib/biliBridge'
import { findNearestFrameIndex } from '../../composables/workbench/timelineComposer'
import { formatTimestamp } from '../../utils/format'
import SpriteThumb from '../SpriteThumb.vue'

const props = defineProps<{
  showAddSourceBox: boolean
  showAlignPanel: boolean
  video: VideoItem
  session: StreamSession
  allSessions: StreamSession[]
  timeline: TimelineShotsPayload | null
  alignTimeline: TimelineShotsPayload | null
}>()

const emit = defineEmits<{
  (e: 'close-add-source'): void
  (e: 'open-align-panel'): void
  (e: 'navigate-bvid', bvid: string): void
  (e: 'reload-workspace', forceRefresh?: boolean): void
}>()

const newSourceInput = ref('')
const newSourceType = ref<'third_party' | 'official' | ''>('third_party')
const addingSource = ref(false)

const manualOffsetSec = ref<number>(props.video.offset_sec || 0)
const savingAlign = ref(false)
const targetMergeSessionId = ref<number>(0)

const refVideoBvid = ref<string>('')
const refTimeline = ref<TimelineShotsPayload | null>(null)
const refFrameIdx = ref<number>(0)
const curAlignFrameIdx = ref<number>(0)
const runningVisualAlign = ref(false)
const visualAlignRes = ref<VisualAlignResult | null>(null)

function pickDefaultRefBvid() {
  const others = props.session.videos.filter((x) => x.bvid !== props.video.bvid)
  const official = others.find((x) => x.source_type === 'official')
  const chosen = official || others[0]
  if (chosen) {
    refVideoBvid.value = chosen.bvid
  } else {
    refVideoBvid.value = ''
    refTimeline.value = null
  }
}

watch(
  () => [props.video.bvid, props.video.offset_sec, props.session.id, props.session.videos.length] as const,
  () => {
    manualOffsetSec.value = props.video.offset_sec || 0
    visualAlignRes.value = null
    targetMergeSessionId.value = 0
    if (!refVideoBvid.value || refVideoBvid.value === props.video.bvid || !props.session.videos.some((x) => x.bvid === refVideoBvid.value)) {
      pickDefaultRefBvid()
    }
  },
  { immediate: true }
)

watch(
  () => [props.showAlignPanel, refVideoBvid.value] as const,
  async ([open, refBv]) => {
    if (!open || !refBv || refBv === props.video.bvid) return
    if (refTimeline.value?.bvid === refBv) return
    try {
      let data = await api.getVideoTimelineShots(refBv)
      if (data.frames.length === 0 && data.parts.length > 0 && isBiliBridgeAvailable()) {
        const localRes = await fetchLocalTimelineShotsForExistingVideo(data)
        if (localRes.rawPartShots.length > 0) {
          void api.cacheVideoShots(refBv, localRes.rawPartShots).catch(() => {})
        }
        if (localRes.timeline.frames.length > 0) {
          data = localRes.timeline
        }
      }
      refTimeline.value = data
      refFrameIdx.value = Math.min(10, Math.max(0, data.frames.length - 1))
      curAlignFrameIdx.value = Math.min(10, Math.max(0, (props.alignTimeline?.frames.length || 1) - 1))
    } catch {
      refTimeline.value = null
    }
  }
)

const dualAnchorComputedOffset = computed(() => {
  const refF = refTimeline.value?.frames[refFrameIdx.value]
  const curF = props.alignTimeline?.frames[curAlignFrameIdx.value]
  if (!refF || !curF) return 0
  return Math.round(refF.stream_ts - curF.video_ts)
})

async function handleAddSiblingSource() {
  if (!newSourceInput.value.trim()) return
  addingSource.value = true
  try {
    const imported = await api.importVideo({
      input: newSourceInput.value.trim(),
      source_type: newSourceType.value || undefined,
      session_id: props.session.id,
    })
    newSourceInput.value = ''
    emit('close-add-source')
    emit('navigate-bvid', imported.bvid)
    emit('open-align-panel')
  } catch (e: any) {
    alert(e.message || '导入同场视频失败')
  } finally {
    addingSource.value = false
  }
}

async function runAutoSpriteAlign(autoApply = true) {
  runningVisualAlign.value = true
  visualAlignRes.value = null
  try {
    const res = await api.autoVisualAlign(props.video.bvid, {
      ref_bvid: refVideoBvid.value || undefined,
      auto_apply: autoApply,
    })
    visualAlignRes.value = res.result
    manualOffsetSec.value = res.result.suggested_offset_sec
    if (res.applied) {
      emit('reload-workspace', false)
    }
    if (res.result.best_pairs && res.result.best_pairs.length > 0 && refTimeline.value && props.alignTimeline) {
      const top = res.result.best_pairs[0]
      refFrameIdx.value = findNearestFrameIndex(refTimeline.value.frames, top.ref_stream_ts)
      const curTargetStream = top.target_video_ts + res.result.suggested_offset_sec
      curAlignFrameIdx.value = findNearestFrameIndex(props.alignTimeline.frames, curTargetStream)
    }
  } catch (e: any) {
    alert(e.message || '缩略图自动视觉对齐失败')
  } finally {
    runningVisualAlign.value = false
  }
}

async function saveAlignment(extra: {
  source_type?: 'official' | 'third_party'
  target_session_id?: number
  split_new_session?: boolean
}) {
  savingAlign.value = true
  try {
    await api.alignVideo(props.video.bvid, {
      offset_sec: manualOffsetSec.value,
      ...extra,
    })
    emit('reload-workspace', true)
  } catch (e: any) {
    alert(e.message || '保存对齐设置失败')
  } finally {
    savingAlign.value = false
  }
}

async function applyDualAnchorSync() {
  manualOffsetSec.value = dualAnchorComputedOffset.value
  await saveAlignment({})
}
</script>

<template>
  <!-- 内联添加同场其他视频源 & 多源对齐面板（桌面端浮层展开） -->
  <form
    v-if="showAddSourceBox"
    @submit.prevent="handleAddSiblingSource"
    class="mt-2 p-3 rounded-xl bg-slate-950 border border-indigo-500/40 flex flex-col sm:flex-row gap-2 xl:mt-1.5 xl:absolute xl:left-0 xl:right-0 xl:top-full xl:z-50 xl:shadow-2xl"
  >
    <input
      v-model="newSourceInput"
      type="text"
      placeholder="粘贴同一场直播的第三方录播或主播官方回放 BV号/链接，导入后可直接对齐画面..."
      class="flex-1 px-3 py-2 rounded-lg bg-slate-900 border border-slate-700 text-xs text-slate-100 focus:outline-none focus:border-sky-500"
    />
    <select
      v-model="newSourceType"
      class="px-3 py-2 rounded-lg bg-slate-900 border border-slate-700 text-xs text-slate-200"
    >
      <option value="third_party">作为：第三方录播</option>
      <option value="official">作为：主播官方回放</option>
      <option value="">自动识别</option>
    </select>
    <button
      type="submit"
      :disabled="addingSource"
      class="px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-xs font-semibold text-white cursor-pointer"
    >
      {{ addingSource ? '导入中...' : '并入本场并去对齐' }}
    </button>
  </form>

  <!-- 多源时间轴对齐器（桌面端浮层展开且可独立滚动，不挤压下方视口） -->
  <div
    v-if="showAlignPanel"
    class="p-4 rounded-xl bg-slate-950/98 border border-sky-500/40 space-y-4 xl:absolute xl:left-0 xl:right-0 xl:top-full xl:mt-1.5 xl:z-50 xl:max-h-[calc(100vh-140px)] xl:overflow-y-auto xl:shadow-2xl"
  >
    <div class="flex flex-col md:flex-row md:items-center justify-between gap-3">
      <div>
        <div class="text-sm font-bold text-white flex items-center gap-2">
          <Sparkles class="w-4 h-4 text-sky-400" />
          第三方回放 ↔ 主播直播时间轴对齐工作台
        </div>
        <p class="text-xs text-slate-400 mt-0.5">
          公式：<code class="text-sky-300">场次统一时间 = 本视频时间 + 偏移秒数</code>（例如第三方比主播晚开录 120 秒，则偏移设为
          <code class="text-emerald-300">+120</code>；早开录 45 秒设为
          <code class="text-amber-300">-45</code>。对齐后全场次共享同一套游戏标记！）
        </p>
      </div>

      <!-- 手动秒数微调与保存 -->
      <div class="flex flex-wrap items-center gap-1.5">
        <button
          v-for="d in [-60, -10, -2, 2, 10, 60]"
          :key="d"
          @click="manualOffsetSec += d"
          class="px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 text-xs font-mono text-slate-200 cursor-pointer"
        >
          {{ d > 0 ? `+${d}s` : `${d}s` }}
        </button>
        <input
          v-model.number="manualOffsetSec"
          type="number"
          class="w-24 px-2.5 py-1 rounded-lg bg-slate-900 border border-slate-700 text-xs font-mono text-sky-300 text-center"
        />
        <button
          @click="saveAlignment({})"
          :disabled="savingAlign"
          class="px-3.5 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-xs font-semibold text-white cursor-pointer"
        >
          {{ savingAlign ? '保存中...' : '保存偏移' }}
        </button>
      </div>
    </div>

    <!-- 双视频源同画面帧可视化一键对齐 + 缩略图视觉指纹自动对齐 -->
    <div
      v-if="session.videos.length >= 2 && timeline"
      class="p-3.5 rounded-xl bg-slate-900/90 border border-slate-800 space-y-3"
    >
      <!-- 全自动缩略图感知哈希对齐栏 -->
      <div class="p-3 rounded-xl bg-gradient-to-r from-sky-950/70 to-indigo-950/60 border border-sky-500/40 flex flex-col sm:flex-row sm:items-center justify-between gap-3">
        <div>
          <div class="text-xs font-bold text-sky-300 flex items-center gap-1.5">
            <Sparkles class="w-3.5 h-3.5" />
            缩略图视觉指纹全自动对齐（下半区 256-bit dHash 序列互相关 · 自动免疫顶部滚动弹幕）
          </div>
          <div class="text-[11px] text-slate-300 mt-0.5">
            无需知道官方回放几点几分生成，直接提取两边雪碧图序列比对画面纹理，毫秒级定位精确到 ±2 秒的时间线偏移（支持一天两场跨段匹配）
          </div>
          <div v-if="visualAlignRes" class="mt-1.5 text-xs text-emerald-300 font-mono">
            ✓ 匹配成功：偏移
            {{ visualAlignRes.suggested_offset_sec >= 0 ? `+${visualAlignRes.suggested_offset_sec}s` : `${visualAlignRes.suggested_offset_sec}s` }}
            · 置信度 {{ visualAlignRes.confidence_pct }}% · 帧相似度 {{ visualAlignRes.avg_similarity_pct }}% ({{ visualAlignRes.matched_frame_count }}帧参与投票)
          </div>
        </div>

        <button
          @click="runAutoSpriteAlign(true)"
          :disabled="runningVisualAlign"
          class="px-4 py-2 rounded-xl bg-sky-500 hover:bg-sky-400 disabled:opacity-50 text-xs font-bold text-slate-950 flex items-center gap-1.5 shrink-0 cursor-pointer shadow-lg shadow-sky-500/20"
        >
          <Loader2 v-if="runningVisualAlign" class="w-3.5 h-3.5 animate-spin" />
          <Sparkles v-else class="w-3.5 h-3.5" />
          <span>{{ runningVisualAlign ? '正在扫描比对两边雪碧图...' : '一键缩略图视觉自动对齐' }}</span>
        </button>
      </div>

      <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
        <div class="font-semibold text-slate-300">
          或使用双画面滑块人工核对微调：
        </div>
        <div class="flex items-center gap-2">
          <span class="text-slate-400">选择左侧基准源：</span>
          <select
            v-model="refVideoBvid"
            class="px-2.5 py-1 rounded bg-slate-950 border border-slate-700 text-xs text-slate-200"
          >
            <option
              v-for="sv in session.videos.filter((x) => x.bvid !== video.bvid)"
              :key="sv.bvid"
              :value="sv.bvid"
            >
              {{ sv.source_type === 'official' ? '官方回放' : sv.owner_name }} ({{ sv.bvid }})
            </option>
          </select>
        </div>
      </div>

      <div
        v-if="refTimeline && refTimeline.frames.length > 0 && alignTimeline && alignTimeline.frames.length > 0"
        class="grid grid-cols-1 md:grid-cols-2 gap-4"
      >
        <!-- 左侧：基准源画面 -->
        <div class="space-y-2">
          <div class="flex items-center justify-between text-xs">
            <span class="text-emerald-300 font-medium">基准源 ({{ refTimeline.bvid }})</span>
            <span class="font-mono text-slate-200">
              场次时间 {{ formatTimestamp(refTimeline.frames[refFrameIdx].stream_ts) }}
              (P{{ refTimeline.frames[refFrameIdx].page }} {{ formatTimestamp(refTimeline.frames[refFrameIdx].local_ts) }})
            </span>
          </div>
          <div class="max-w-sm mx-auto rounded-lg overflow-hidden border border-emerald-500/40">
            <SpriteThumb
              :frame="refTimeline.frames[refFrameIdx]"
              :sheet-url="refTimeline.sheets[refTimeline.frames[refFrameIdx].sheet_index]"
              :img-x-len="refTimeline.frames[refFrameIdx].img_x_len"
              :img-y-len="refTimeline.frames[refFrameIdx].img_y_len"
            />
          </div>
          <div class="flex items-center gap-2">
            <button @click="refFrameIdx = Math.max(0, refFrameIdx - 1)" class="px-2 py-1 bg-slate-800 rounded text-xs cursor-pointer">
              上一帧
            </button>
            <input
              v-model.number="refFrameIdx"
              type="range"
              :min="0"
              :max="refTimeline.frames.length - 1"
              class="flex-1 accent-emerald-500"
            />
            <button
              @click="refFrameIdx = Math.min(refTimeline.frames.length - 1, refFrameIdx + 1)"
              class="px-2 py-1 bg-slate-800 rounded text-xs cursor-pointer"
            >
              下一帧
            </button>
          </div>
        </div>

        <!-- 右侧：当前待对齐源画面 -->
        <div class="space-y-2">
          <div class="flex items-center justify-between text-xs">
            <span class="text-amber-300 font-medium">当前待对齐源 ({{ alignTimeline.bvid }})</span>
            <span class="font-mono text-slate-200">
              本视频累计 {{ formatTimestamp(alignTimeline.frames[curAlignFrameIdx].video_ts) }}
              (P{{ alignTimeline.frames[curAlignFrameIdx].page }} {{ formatTimestamp(alignTimeline.frames[curAlignFrameIdx].local_ts) }})
            </span>
          </div>
          <div class="max-w-sm mx-auto rounded-lg overflow-hidden border border-amber-500/40">
            <SpriteThumb
              :frame="alignTimeline.frames[curAlignFrameIdx]"
              :sheet-url="alignTimeline.sheets[alignTimeline.frames[curAlignFrameIdx].sheet_index]"
              :img-x-len="alignTimeline.frames[curAlignFrameIdx].img_x_len"
              :img-y-len="alignTimeline.frames[curAlignFrameIdx].img_y_len"
            />
          </div>
          <div class="flex items-center gap-2">
            <button @click="curAlignFrameIdx = Math.max(0, curAlignFrameIdx - 1)" class="px-2 py-1 bg-slate-800 rounded text-xs cursor-pointer">
              上一帧
            </button>
            <input
              v-model.number="curAlignFrameIdx"
              type="range"
              :min="0"
              :max="alignTimeline.frames.length - 1"
              class="flex-1 accent-amber-500"
            />
            <button
              @click="curAlignFrameIdx = Math.min(alignTimeline.frames.length - 1, curAlignFrameIdx + 1)"
              class="px-2 py-1 bg-slate-800 rounded text-xs cursor-pointer"
            >
              下一帧
            </button>
          </div>
        </div>
      </div>

      <div class="flex items-center justify-end gap-3 pt-1">
        <span class="text-xs text-slate-400">
          计算偏移量：<strong class="font-mono text-sky-300">{{
            dualAnchorComputedOffset >= 0 ? `+${dualAnchorComputedOffset}s` : `${dualAnchorComputedOffset}s`
          }}</strong>
        </span>
        <button
          @click="applyDualAnchorSync"
          :disabled="savingAlign"
          class="px-4 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-xs font-bold text-white cursor-pointer"
        >
          按这两帧相同画面一键对齐 ✓
        </button>
      </div>
    </div>

    <!-- 跨场次归并或拆分（应对第三方录播标题没写日期的情况） -->
    <div class="pt-2 border-t border-slate-800 flex flex-wrap items-center justify-between gap-2 text-xs">
      <div class="flex flex-wrap items-center gap-2">
        <span class="text-slate-400">场次归属调整：</span>
        <select
          v-model.number="targetMergeSessionId"
          class="px-2.5 py-1 rounded bg-slate-900 border border-slate-700 text-slate-200"
        >
          <option :value="0">选择另一个已有直播场次并入...</option>
          <option
            v-for="s in allSessions.filter((x) => x.id !== session.id)"
            :key="s.id"
            :value="s.id"
          >
            #{{ s.id }} · {{ s.stream_date }} ({{ s.videos[0]?.title.slice(0, 22) }})
          </option>
        </select>
        <button
          v-if="targetMergeSessionId > 0"
          @click="saveAlignment({ target_session_id: targetMergeSessionId })"
          class="px-3 py-1 rounded bg-indigo-600 hover:bg-indigo-500 text-white cursor-pointer"
        >
          确认并入该场次
        </button>
      </div>

      <button
        v-if="session.videos.length > 1"
        @click="saveAlignment({ split_new_session: true })"
        class="text-rose-400 hover:underline cursor-pointer"
      >
        将当前视频拆出为独立新场次
      </button>
    </div>
  </div>
</template>
