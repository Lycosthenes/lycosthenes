<script setup lang="ts">
import { computed } from 'vue'
import { Tv, ZoomIn } from 'lucide-vue-next'
import type { UnifiedTimelineFrame } from '../../api/client'
import { shortSlotLabel } from '../../composables/workbench/timelineComposer'
import type { UnifiedTimelineItem } from '../../composables/workbench/types'
import { formatTimestamp } from '../../utils/format'
import SpriteThumb from '../SpriteThumb.vue'

const props = defineProps<{
  frames: UnifiedTimelineFrame[]
  sheets: string[]
  items: UnifiedTimelineItem[]
  focusedBounds: { startIdx: number; endIdx: number; color: string } | null
  dimUnfocused: boolean
  dense: boolean
  merged: boolean
  canZoom: boolean
  hovered: number | null
  flash: number | null
  start: number | null
  end: number | null
}>()
const emit = defineEmits<{
  hover: [index: number, event: MouseEvent]
  leave: []
  mark: [seconds: number]
  start: [seconds: number]
  end: [seconds: number]
  zoom: [seconds: number, event: MouseEvent]
  preview: [frame: UnifiedTimelineFrame]
}>()

const badgeSize = computed(() => props.dense ? 'px-1 py-0 text-[9px]' : 'px-1.5 py-0.5 text-[10px]')

// 仅当可见帧或主轨变动时重新匹配，悬停和调整起止点时复用结果。
const cells = computed(() => props.frames.map((frame, index) => {
  const previous = props.frames[index - 1]
  return {
    frame,
    newPart: !previous || previous.page !== frame.page || previous.bvid !== frame.bvid,
    item: props.items.find(item => frame.stream_ts >= item.start_time && frame.stream_ts <= item.end_time),
  }
}))

function isInDraftSelection(ts: number) {
  if (props.start === null) return false
  if (props.end === null) return Math.abs(ts - props.start) < 3
  return ts >= props.start && ts <= props.end
}

function isFrameInFocusedRange(index: number) {
  const bounds = props.focusedBounds
  return bounds && index >= bounds.startIdx && index <= bounds.endIdx
}
</script>

<template>
  <div
    v-for="({ frame, item, newPart }, idx) in cells"
    :key="frame.global_index"
    :id="`sprite-frame-${frame.global_index}`"
    :data-stream-ts="frame.stream_ts"
    @mouseenter="emit('hover', frame.global_index, $event)"
    @mouseleave="emit('leave')"
    @click="emit('mark', frame.stream_ts)"
    class="group relative border-2 transition-all duration-150 cursor-pointer bg-slate-900"
    :class="[
      dense ? 'rounded-lg' : 'rounded-xl',
      flash === frame.global_index
        ? 'border-cyan-300 ring-4 ring-cyan-400/70 shadow-[0_0_24px_rgba(34,211,238,0.65)] z-20'
        : hovered === frame.global_index
          ? 'border-sky-400 ring-2 ring-sky-400/40'
          : isInDraftSelection(frame.stream_ts)
            ? 'border-sky-400 ring-2 ring-sky-500/30'
            : isFrameInFocusedRange(idx)
              ? 'z-10'
              : 'border-slate-800 hover:border-sky-500/70',
      dimUnfocused && !isFrameInFocusedRange(idx) && hovered !== frame.global_index && flash !== frame.global_index
        ? 'opacity-40 hover:opacity-100'
        : 'opacity-100',
    ]"
    :style="
      isFrameInFocusedRange(idx) && focusedBounds && !isInDraftSelection(frame.stream_ts) && hovered !== frame.global_index
        ? {
            borderColor: focusedBounds.color,
            boxShadow: `0 0 0 2px ${focusedBounds.color}44`,
          }
        : undefined
    "
  >
    <span
      v-if="newPart"
      :id="`part-anchor-${frame.bvid || ''}-${frame.page}`"
      class="sr-only"
    />
    <div class="overflow-hidden" :class="dense ? 'rounded-[6px]' : 'rounded-[10px]'">
      <SpriteThumb
        :frame="frame"
        :sheet-url="sheets[frame.sheet_index]"
        :img-x-len="frame.img_x_len"
        :img-y-len="frame.img_y_len"
      >
        <div
          class="w-full h-full flex flex-col justify-between bg-gradient-to-t from-black/85 via-transparent to-black/45"
          :class="dense ? 'p-1' : 'p-1.5'"
        >
          <div class="flex items-center justify-between gap-0.5">
            <!-- 已设为起点/终点 > 聚焦段首/段尾 > 分P路标 -->
            <span
              v-if="start !== null && Math.abs(frame.stream_ts - start) < 3"
              class="rounded bg-emerald-500 font-bold text-slate-950 shadow leading-tight"
              :class="badgeSize"
            >
              ● 起点
            </span>
            <span
              v-else-if="end !== null && Math.abs(frame.stream_ts - end) < 3"
              class="rounded bg-amber-400 font-bold text-slate-950 shadow leading-tight"
              :class="badgeSize"
            >
              ■ 终点
            </span>
            <span
              v-else-if="focusedBounds && idx === focusedBounds.startIdx"
              class="rounded font-bold text-white shadow leading-tight"
              :class="badgeSize"
              :style="{ backgroundColor: focusedBounds.color }"
            >
              ▶ 段首
            </span>
            <span
              v-else-if="focusedBounds && idx === focusedBounds.endIdx && focusedBounds.endIdx !== focusedBounds.startIdx"
              class="rounded font-bold text-white shadow leading-tight"
              :class="badgeSize"
              :style="{ backgroundColor: focusedBounds.color }"
            >
              ■ 段尾
            </span>
            <span
              v-else
              class="rounded bg-slate-950/85 font-mono text-amber-300 border border-amber-500/30 leading-tight truncate"
              :class="badgeSize"
            >
              <template v-if="merged && frame.source_label">{{ shortSlotLabel(frame.source_label) }}·</template>P{{ frame.page }}<template v-if="!dense"> · {{ formatTimestamp(frame.local_ts) }}</template>
            </span>

            <!-- 悬停显式三联快捷按钮：[设为起点] [设为终点] [细筛] [核对] -->
            <div class="opacity-0 group-hover:opacity-100 flex items-center gap-0.5 transition shrink-0">
              <button
                @click.stop="emit('start', frame.stream_ts)"
                class="rounded bg-emerald-600 hover:bg-emerald-500 font-bold text-white shadow cursor-pointer leading-tight"
                :class="badgeSize"
                title="将这一秒设为片段起点"
              >
                {{ dense ? '起' : '设起点' }}
              </button>
              <button
                @click.stop="emit('end', frame.stream_ts)"
                class="rounded bg-amber-500 hover:bg-amber-400 font-bold text-slate-950 shadow cursor-pointer leading-tight"
                :class="badgeSize"
                title="将这一秒设为片段终点"
              >
                {{ dense ? '终' : '设终点' }}
              </button>
              <button
                v-if="canZoom"
                @click.stop="emit('zoom', frame.stream_ts, $event)"
                class="rounded bg-cyan-500/90 hover:bg-cyan-400 font-bold text-slate-950 flex items-center shadow cursor-pointer"
                :class="dense ? 'p-0.5' : 'px-1.5 py-0.5 text-[10px]'"
                title="以此帧为时间锚点原地展开细筛 (20秒)"
              >
                <ZoomIn :class="dense ? 'w-2.5 h-2.5' : 'w-3 h-3'" />
              </button>
              <button
                @click.stop="emit('preview', frame)"
                class="rounded bg-slate-950/90 text-sky-300 hover:bg-sky-600 hover:text-white flex items-center cursor-pointer"
                :class="dense ? 'p-0.5' : 'px-1.5 py-0.5 text-[10px]'"
                title="唤起播放器精确核对"
              >
                <Tv :class="dense ? 'w-2.5 h-2.5' : 'w-3 h-3'" />
              </button>
            </div>
          </div>

          <div class="flex items-center justify-between gap-1">
            <span
              class="rounded bg-black/80 font-mono font-bold text-white leading-tight shrink-0"
              :class="dense ? 'px-1 py-0 text-[10px]' : 'px-1.5 py-0.5 text-xs'"
            >
              {{ formatTimestamp(frame.stream_ts) }}
            </span>

            <span
              v-if="item"
              class="rounded font-medium text-white truncate leading-tight"
              :class="dense ? 'px-1 py-0 text-[9px] max-w-[76px]' : 'px-1.5 py-0.5 text-[10px] max-w-[115px]'"
              :style="{ backgroundColor: item.game_color || '#3b82f6' }"
            >
              <template v-if="item.origin === 'ai'">✦ </template>{{ item.game_name }}
            </span>
          </div>
        </div>
      </SpriteThumb>
    </div>
  </div>
</template>
