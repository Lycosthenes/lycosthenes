<script setup lang="ts">
import { computed, ref } from 'vue'
import type { TimelineShotsPayload, UnifiedTimelineFrame, VideoPart } from '../../api/client'
import { findNearestFrameIndex, shortSlotLabel } from '../../composables/workbench/timelineComposer'
import type { WorkbenchLayoutPrefs } from '../../composables/workbench/useWorkbenchLayout'
import type { UnifiedTimelineItem } from '../../composables/workbench/types'
import { formatTimestamp } from '../../utils/format'
import SpriteThumb from '../SpriteThumb.vue'

const props = defineProps<{
  timeline: TimelineShotsPayload
  density: WorkbenchLayoutPrefs['timelineDensity']
  streamAxisStart: number
  streamAxisSpan: number
  timelineGaps: { key: string; start: number; duration: number; minutes: number }[]
  effectiveTimelineItems: UnifiedTimelineItem[]
  focusedItem: UnifiedTimelineItem | null
  markStart: number | null
  markEnd: number | null
  pickTarget: 'start' | 'end'
  viewportStreamTs: number | null
}>()

const emit = defineEmits<{
  mark: [time: number]
  cursor: [time: number]
  part: [part: VideoPart]
  select: [item: UnifiedTimelineItem]
  hover: [key: string | null]
}>()

const isCompositeOfficial = computed(() => (props.timeline.merged_sources?.length || 0) > 1)
const timelineBarRef = ref<HTMLElement | null>(null)
const isHoveringBar = ref(false)
const barHoverPct = ref(0)
const barHoverCenterIdx = ref(0)

function pctOnAxis(streamTs: number) {
  return Math.max(0, Math.min(100, ((streamTs - props.streamAxisStart) / props.streamAxisSpan) * 100))
}

// 鼠标在一体式总时间轴上移动时，实时计算指针处的精细胶片窗口（前后共 7 帧）
function handleTimelineMouseMove(e: MouseEvent) {
  const el = timelineBarRef.value
  const frames = props.timeline.frames || []
  if (!el || frames.length === 0) return
  const rect = el.getBoundingClientRect()
  if (!rect.width) return
  const pct = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width))
  barHoverPct.value = pct
  const hoverStreamTs = props.streamAxisStart + pct * props.streamAxisSpan
  emit('cursor', Math.round(hoverStreamTs))
  barHoverCenterIdx.value = findNearestFrameIndex(frames, hoverStreamTs)
  isHoveringBar.value = true
}

const barHoverFilmstrip = computed<UnifiedTimelineFrame[]>(() => {
  const frames = props.timeline.frames || []
  if (frames.length === 0) return []
  const center = barHoverCenterIdx.value
  const start = Math.max(0, Math.min(frames.length - 7, center - 3))
  const end = Math.min(frames.length, start + 7)
  return frames.slice(start, end)
})

const barHoverMainFrame = computed<UnifiedTimelineFrame | null>(() => {
  const frames = props.timeline.frames || []
  return frames[barHoverCenterIdx.value] || null
})

const previewItem = computed(() => {
  const frame = barHoverMainFrame.value
  return frame && props.effectiveTimelineItems.find((item) =>
    frame.stream_ts >= item.start_time && frame.stream_ts <= item.end_time
  )
})

function handleTimelineClick(event: MouseEvent) {
  handleTimelineMouseMove(event)
  if (barHoverMainFrame.value) emit('mark', barHoverMainFrame.value.stream_ts)
}

function leaveTrack() {
  isHoveringBar.value = false
  emit('hover', null)
}
</script>

<template>
  <div class="relative" @mouseleave="leaveTrack">
    <!-- 一体式轨道：上层分P结构带 (slim 模式隐藏并用细线标出) + 下层统一游戏分段带 -->
    <div
      ref="timelineBarRef"
      @mousemove="handleTimelineMouseMove"
      @click="handleTimelineClick"
      class="relative rounded-xl bg-slate-950 border border-slate-700/80 hover:border-sky-500/80 overflow-hidden cursor-crosshair transition"
    >
      <!-- 上层：不同分P在同一条时间轴内的比例分区（自动展示真实断流空隙 & 直播间改标题提示⚡） -->
      <div
        v-if="density !== 'slim'"
        class="relative border-b border-slate-800/90 bg-slate-950"
        :class="density === 'normal' ? 'h-6' : 'h-[18px]'"
      >
        <!-- 真实断播空档斜纹提示带 -->
        <div
          v-for="gap in timelineGaps"
          :key="gap.key"
          class="absolute top-0 bottom-0 flex items-center justify-center text-[9px] font-mono text-amber-300/90 overflow-hidden pointer-events-none border-x border-amber-500/40"
          :style="{
            left: `${pctOnAxis(gap.start)}%`,
            width: `${Math.max(0.5, (gap.duration / streamAxisSpan) * 100)}%`,
            background: 'repeating-linear-gradient(-45deg, rgba(245,158,11,0.18), rgba(245,158,11,0.18) 4px, rgba(15,23,42,0.85) 4px, rgba(15,23,42,0.85) 8px)',
          }"
          :title="`断播空档：约 ${gap.minutes} 分钟`"
        >
          <span v-if="(gap.duration / streamAxisSpan) * 100 >= 2.2" class="truncate px-0.5">⏸{{ gap.minutes }}m</span>
        </div>

        <div
          v-for="(p, pIdx) in timeline.parts"
          :key="`${p.source_bvid || ''}-${p.cid}-${p.page}`"
          @click.stop="emit('part', p)"
          class="absolute top-0 bottom-0 border-r border-slate-700/80 flex items-center justify-center gap-1 text-[10px] font-mono transition hover:bg-sky-500/20 cursor-pointer overflow-hidden"
          :class="[
            p.room_title_changed
              ? 'bg-amber-500/20 text-amber-200 border-l-2 border-l-amber-400'
              : pIdx % 2 === 0
                ? 'bg-slate-900/90 text-slate-300'
                : 'bg-slate-900/40 text-slate-400',
            isCompositeOfficial && pIdx > 0 && p.source_bvid !== timeline.parts[pIdx - 1].source_bvid
              ? 'border-l-2 border-l-emerald-400'
              : '',
          ]"
          :style="{
            left: `${pctOnAxis(timeline.offset_sec + p.start_offset)}%`,
            width: `${(p.duration / streamAxisSpan) * 100}%`,
          }"
          :title="
            (p.source_label ? `[${p.source_label} ${p.source_bvid}] ` : '') +
            `P${p.page}` +
            (p.recorded_clock ? ` · 北京时间 ${p.recorded_clock}` : '') +
            (p.room_title ? ` · 标题「${p.room_title}」` : '') +
            (p.room_title_changed ? ' (⚡ 主播在此P修改了直播间标题，疑似换游戏！)' : '') +
            (p.gap_before_sec ? ` (距上一P间隔 ${Math.round(p.gap_before_sec / 60)} 分钟)` : '')
          "
        >
          <span v-if="p.room_title_changed" class="text-amber-300 font-bold">⚡</span>
          <span class="truncate px-0.5">
            <template v-if="isCompositeOfficial && p.source_label">{{ shortSlotLabel(p.source_label) }}·</template>P{{ p.page }}<template v-if="p.recorded_clock && timeline.parts.length <= 14"> {{ p.recorded_clock.slice(0, 5) }}</template>
          </span>
        </div>
      </div>

      <!-- 下层：人工与 AI/视觉统一游戏分段轨 & 当前打标选区 -->
      <div
        class="relative bg-slate-950/90"
        :class="density === 'normal' ? 'h-8' : 'h-6'"
      >
        <!-- 单轨模式下在游戏轨上用淡竖线标出分P边界 -->
        <template v-if="density === 'slim'">
          <div
            v-for="(p, pIdx) in timeline.parts.slice(1)"
            :key="`slim-sep-${p.source_bvid || ''}-${p.cid}-${p.page}`"
            class="absolute top-0 bottom-0 w-px z-10 pointer-events-none"
            :class="
              isCompositeOfficial && p.source_bvid !== timeline.parts[pIdx].source_bvid
                ? 'bg-emerald-400/90'
                : p.room_title_changed
                  ? 'bg-amber-400/80'
                  : 'bg-white/20'
            "
            :style="{ left: `${pctOnAxis(timeline.offset_sec + p.start_offset)}%` }"
          />
        </template>
        <div
          v-for="item in effectiveTimelineItems"
          :key="item.key"
          @mouseenter="emit('hover', item.key)"
          @mouseleave="emit('hover', null)"
          @click.stop="(e) => e.shiftKey ? handleTimelineClick(e) : emit('select', item)"
          class="absolute top-0.5 bottom-0.5 rounded-xs flex items-center px-2 overflow-hidden text-[11px] font-bold text-white cursor-pointer transition-all duration-150"
          :class="[
            item.origin === 'ai'
              ? 'border border-dashed border-white/45'
              : 'shadow-inner',
            focusedItem && focusedItem.key === item.key
              ? 'z-20 ring-2 ring-white brightness-110 shadow-[0_0_14px_rgba(255,255,255,0.45)] opacity-100'
              : focusedItem
                ? 'opacity-30 hover:opacity-80'
                : item.origin === 'ai'
                  ? 'opacity-85 hover:opacity-100'
                  : 'opacity-95 hover:opacity-100',
          ]"
          :style="{
            left: `${pctOnAxis(item.start_time)}%`,
            width: `${Math.max(0.45, ((item.end_time - item.start_time) / streamAxisSpan) * 100)}%`,
            backgroundColor: item.game_color,
            backgroundImage:
              item.origin === 'ai'
                ? 'repeating-linear-gradient(-45deg, transparent, transparent 5px, rgba(15,23,42,0.22) 5px, rgba(15,23,42,0.22) 10px)'
                : undefined,
          }"
          :title="
            `${item.origin === 'ai' ? `[视觉/AI · ${item.confidence ?? 0}%] ` : '[人工] '}` +
            `${item.game_name} (${formatTimestamp(item.start_time)} ~ ${formatTimestamp(item.end_time)}) · 点击高亮联动雪碧图与右侧栏，Shift+点击可设打标时间`
          "
        >
          <span class="truncate drop-shadow">
            <template v-if="item.origin === 'ai'">✦ </template>{{ item.game_name }}
          </span>
        </div>

        <!-- 焦点片段起止高亮边框（即使悬停的是右侧“备选/已覆盖”版本也能清晰看到范围） -->
        <div
          v-if="focusedItem && !focusedItem.adopted"
          class="absolute top-0 bottom-0 border-2 border-white bg-white/15 pointer-events-none z-25"
          :style="{
            left: `${pctOnAxis(focusedItem.start_time)}%`,
            width: `${Math.max(0.45, ((focusedItem.end_time - focusedItem.start_time) / streamAxisSpan) * 100)}%`,
          }"
        />

        <!-- 草稿划选区间高亮 -->
        <div
          v-if="markStart !== null && markEnd !== null && markEnd > markStart"
          class="absolute top-0 bottom-0 bg-white/30 border-x-2 border-white pointer-events-none z-30"
          :style="{
            left: `${pctOnAxis(markStart)}%`,
            width: `${((markEnd - markStart) / streamAxisSpan) * 100}%`,
          }"
        />
        <div
          v-else-if="markStart !== null"
          class="absolute top-0 bottom-0 w-0.5 bg-emerald-400 pointer-events-none z-30"
          :style="{ left: `${pctOnAxis(markStart)}%` }"
        />

        <!-- 悬停游标竖线 -->
        <div
          v-if="isHoveringBar"
          class="absolute top-0 bottom-0 w-0.5 bg-sky-400 shadow-[0_0_8px_#38bdf8] pointer-events-none z-30"
          :style="{ left: `${barHoverPct * 100}%` }"
        />
      </div>

      <!-- 下方网格当前浏览位置实时游标（贯穿分P与游戏双轨，滚动缩略图或切换粗/细筛时实时同步） -->
      <div
        v-if="viewportStreamTs !== null"
        class="absolute top-0 bottom-0 w-0.5 bg-cyan-300/90 shadow-[0_0_8px_#22d3ee] pointer-events-none z-25 transition-[left] duration-75"
        :style="{ left: `${pctOnAxis(viewportStreamTs)}%` }"
      >
        <span
          v-if="!isHoveringBar"
          class="absolute top-0 -translate-x-1/2 px-1 py-0 rounded-b bg-cyan-400 text-[9px] font-mono font-bold text-slate-950 leading-tight shadow"
        >
          {{ formatTimestamp(viewportStreamTs) }}
        </span>
      </div>
    </div>

    <!-- 鼠标悬停在总时间轴上时向下浮层弹出的「精细帧胶片放大镜」（不挤压下方页面，每帧均支持直接点击设起/终点） -->
    <div
      v-if="isHoveringBar && barHoverMainFrame"
      class="absolute left-0 right-0 top-full z-40 p-3 rounded-xl bg-slate-950/95 backdrop-blur-md border border-sky-500/60 shadow-2xl space-y-2.5 transition-all"
    >
      <div class="flex items-center justify-between gap-2 text-xs flex-nowrap">
        <div class="flex items-center gap-2 min-w-0 flex-1 overflow-hidden">
          <span class="px-2 py-0.5 rounded bg-sky-500 text-slate-950 font-bold font-mono shrink-0 whitespace-nowrap">
            场次轴 {{ formatTimestamp(barHoverMainFrame.stream_ts) }}
          </span>
          <span class="px-2 py-0.5 rounded bg-slate-800 text-amber-300 font-mono shrink-0 whitespace-nowrap">
            <template v-if="barHoverMainFrame.source_label">{{ barHoverMainFrame.source_label }} · </template>P{{ barHoverMainFrame.page }} · {{ formatTimestamp(barHoverMainFrame.local_ts) }}
          </span>
          <span
            v-if="previewItem"
            class="px-2 py-0.5 rounded text-white font-medium inline-flex items-center gap-1 min-w-0 max-w-[200px] lg:max-w-[260px]"
            :style="{ backgroundColor: previewItem?.game_color || '#3b82f6' }"
            :title="previewItem?.game_name"
          >
            <span v-if="previewItem?.origin === 'ai'" class="text-[10px] opacity-90 shrink-0">✦</span>
            <span class="truncate min-w-0">{{ previewItem?.game_name }}</span>
          </span>
        </div>
        <span class="text-slate-300 shrink-0 whitespace-nowrap hidden md:inline">
          点色块高亮联动 · 点胶片或 Shift+点轨道设<strong :class="pickTarget === 'start' ? 'text-emerald-300' : 'text-amber-300'">{{ pickTarget === 'start' ? '【起点】' : '【终点】' }}</strong>
        </span>
      </div>

      <!-- 7 帧连续精细胶片带（中间帧高亮放大，点击直接设起/终点） -->
      <div class="grid grid-cols-7 gap-2 items-center">
        <div
          v-for="ff in barHoverFilmstrip"
          :key="ff.global_index"
          @click.stop="emit('mark', ff.stream_ts)"
          class="rounded-lg overflow-hidden border transition cursor-pointer hover:border-amber-400"
          :class="
            ff.global_index === barHoverMainFrame.global_index
              ? 'border-sky-400 ring-2 ring-sky-400/50 scale-[1.03] z-10'
              : 'border-slate-800 opacity-75 hover:opacity-100'
          "
        >
          <SpriteThumb
            :frame="ff"
            :sheet-url="timeline.sheets[ff.sheet_index]"
            :img-x-len="ff.img_x_len"
            :img-y-len="ff.img_y_len"
          >
            <div class="w-full h-full flex items-end justify-between p-1 bg-gradient-to-t from-black/80 via-transparent to-transparent">
              <span class="text-[10px] font-mono text-amber-300">
                <template v-if="ff.source_label">{{ shortSlotLabel(ff.source_label) }}·</template>P{{ ff.page }}
              </span>
              <span class="text-[10px] font-mono font-semibold text-white">{{ formatTimestamp(ff.stream_ts) }}</span>
            </div>
          </SpriteThumb>
        </div>
      </div>
    </div>
  </div>
</template>
