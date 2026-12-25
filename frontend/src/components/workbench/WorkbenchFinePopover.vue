<script setup lang="ts">
import type { TimelineShotsPayload, UnifiedTimelineFrame } from '../../api/client'
import { formatTimestamp } from '../../utils/format'
import SpriteThumb from '../SpriteThumb.vue'

defineProps<{
  hoveredCardIdx: number | null
  timeline: TimelineShotsPayload | null
  popoverStyle: Record<string, string>
  pickTarget: 'start' | 'end'
  frames: UnifiedTimelineFrame[]
}>()

const emit = defineEmits<{
  (e: 'mouseenter'): void
  (e: 'mouseleave'): void
  (e: 'select-ts', ts: number): void
  (e: 'set-start', ts: number): void
  (e: 'set-end', ts: number): void
}>()
</script>

<template>
  <Teleport to="body">
    <div
      v-if="hoveredCardIdx !== null && timeline"
      :style="popoverStyle"
      @mouseenter="emit('mouseenter')"
      @mouseleave="emit('mouseleave')"
      @click.stop
      class="fixed z-50 p-2.5 rounded-xl bg-slate-950/98 border border-sky-500/70 shadow-2xl space-y-1.5 overflow-y-auto"
    >
      <div class="flex items-center justify-between gap-2 text-[11px] text-sky-300 px-0.5">
        <span class="font-semibold truncate">
          周边精细帧（点图 =
          <strong :class="pickTarget === 'start' ? 'text-emerald-300' : 'text-amber-300'">{{
            pickTarget === 'start' ? '【起点】' : '【终点】'
          }}</strong
          >，或点起/终）
        </span>
        <span class="font-mono text-slate-400 shrink-0">~6s/帧</span>
      </div>
      <div class="grid grid-cols-3 gap-1.5">
        <div
          v-for="sub in frames"
          :key="sub.global_index"
          @click.stop="emit('select-ts', sub.stream_ts)"
          class="group/sub rounded-md overflow-hidden border transition cursor-pointer hover:scale-105 hover:z-10"
          :class="
            sub.global_index === hoveredCardIdx
              ? 'border-sky-400 ring-1 ring-sky-400/60'
              : 'border-slate-800 hover:border-amber-400'
          "
        >
          <SpriteThumb
            :frame="sub"
            :sheet-url="timeline.sheets[sub.sheet_index]"
            :img-x-len="sub.img_x_len"
            :img-y-len="sub.img_y_len"
          >
            <div class="w-full h-full flex flex-col justify-between p-1 bg-gradient-to-t from-black/85 via-transparent to-black/35">
              <div class="opacity-0 group-hover/sub:opacity-100 flex items-center justify-end gap-0.5 transition">
                <button
                  @click.stop="emit('set-start', sub.stream_ts)"
                  class="px-1 py-0.5 rounded bg-emerald-500 text-[9px] font-bold text-slate-950 leading-none cursor-pointer"
                >
                  起
                </button>
                <button
                  @click.stop="emit('set-end', sub.stream_ts)"
                  class="px-1 py-0.5 rounded bg-amber-400 text-[9px] font-bold text-slate-950 leading-none cursor-pointer"
                >
                  终
                </button>
              </div>
              <div class="flex items-end justify-between">
                <span class="text-[9px] font-mono text-amber-300">P{{ sub.page }}</span>
                <span class="text-[10px] font-mono font-bold text-white">{{ formatTimestamp(sub.stream_ts) }}</span>
              </div>
            </div>
          </SpriteThumb>
        </div>
      </div>
    </div>
  </Teleport>
</template>
