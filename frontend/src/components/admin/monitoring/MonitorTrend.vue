<script setup lang="ts">
import { computed, ref } from 'vue'
import { visitDate } from './visitDisplay'
import { localTime } from './records'

const props = defineProps<{
  title: string
  periodSec: number
  points: { start_unix: number; value: number | null }[]
  format?: (value: number | null) => string
}>()

const focus = ref<number>()
const peak = computed(() => Math.max(0, ...props.points.map(point => point.value ?? 0)))
const focusIndex = computed(() => Math.min(focus.value ?? Infinity, props.points.length - 1))
const point = computed(() => props.points[focusIndex.value])
function time(ms: number) {
  return props.periodSec === 86400 ? visitDate(ms) : localTime(ms)
}
function label(value: number | null) {
  return props.format ? props.format(value) : value?.toLocaleString() ?? '—'
}
</script>

<template>
  <section class="rounded-xl border border-slate-800 p-3">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h4 class="font-semibold text-slate-200">{{ title }} · 每{{ periodSec === 60 ? '分钟' : periodSec === 86400 ? '日' : '小时' }}</h4>
      <div class="flex flex-wrap gap-1"><slot /></div>
    </div>
    <template v-if="point">
      <div class="mt-2 flex justify-between">
        <span>峰值 {{ label(peak) }}</span>
        <span class="text-teal-200">{{ time(point.start_unix * 1000) }} · {{ label(point.value) }}</span>
      </div>
      <div class="mt-2 flex h-32 items-end border-y border-dashed border-slate-700" @mouseleave="focus = undefined">
        <div
          v-for="(bucket, i) in points" :key="bucket.start_unix"
          class="flex h-full flex-1 items-end hover:bg-slate-800/70"
          :class="{ 'bg-slate-800/70': focusIndex === i }"
          @mouseenter="focus = i"
        >
          <div
            v-if="bucket.value" class="mx-auto min-h-px w-4/5 max-w-20 rounded-t-sm"
            :class="focusIndex === i ? 'bg-teal-300' : 'bg-teal-600'"
            :style="{ height: (bucket.value / peak) * 100 + '%' }"
          />
        </div>
      </div>
      <input
        class="block h-3 w-full cursor-pointer accent-teal-500" type="range" aria-label="查看时间段"
        :min="0" :max="points.length - 1" :value="focusIndex" @input="focus = ($event.target as HTMLInputElement).valueAsNumber"
      />
      <div class="mt-1 flex justify-between text-[11px]">
        <span>{{ time(points[0].start_unix * 1000) }}</span>
        <span>{{ time(points[points.length - 1].start_unix * 1000) }}</span>
      </div>
    </template>
    <div v-else class="py-8 text-center">该时段暂无样本</div>
  </section>
</template>
