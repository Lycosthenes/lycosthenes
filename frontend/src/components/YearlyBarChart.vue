<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'

const props = defineProps<{
  title: string
  bars: { yr: string; label: string; pct: number; cnt?: number }[]
  scope?: string
}>()
const emit = defineEmits<{ select: [year: string] }>()

const viewport = ref<HTMLDivElement>()
const width = ref(0)
const interactive = computed(() => props.scope !== undefined)
const gap = computed(() => interactive.value ? 8 : 4)
const minColumnWidth = 44
// 留足标签和点按空间，窄屏按整列铺满，避免两侧露出半个年份。
const capacity = computed(() => Math.max(1, Math.floor((width.value + gap.value) / (minColumnWidth + gap.value))))
const overflow = computed(() => width.value > 0 && props.bars.length > capacity.value)
const columnWidth = computed(() => overflow.value
  ? `calc((100% + ${gap.value}px) / ${capacity.value} - ${gap.value}px)`
  : `minmax(${minColumnWidth}px, 1fr)`)

function revealYear(preferLatest: boolean) {
  const el = viewport.value
  if (!el || !overflow.value) return
  const index = props.bars.findIndex(bar => bar.yr === props.scope)
  if (index < 0) {
    // 初次展示默认看最近几年。取消年份选择时保留用户当前浏览的位置。
    if (preferLatest) el.scrollLeft = el.scrollWidth
    return
  }
  const step = (el.clientWidth + gap.value) / capacity.value
  const first = Math.round(el.scrollLeft / step)
  if (index < first || index >= first + capacity.value) {
    el.scrollLeft = Math.max(0, index - Math.floor(capacity.value / 2)) * step
  }
}

let observer: ResizeObserver | undefined
onMounted(() => {
  const el = viewport.value!
  width.value = el.clientWidth
  observer = new ResizeObserver(() => { width.value = el.clientWidth })
  observer.observe(el)
})
onBeforeUnmount(() => observer?.disconnect())
watch([width, () => props.bars.length], () => revealYear(true), { flush: 'post' })
watch(() => props.scope, () => revealYear(false), { flush: 'post' })
</script>

<template>
  <div class="flex flex-wrap items-center justify-between gap-2 mb-2">
    <span class="text-xs font-bold text-slate-200">{{ title }}</span>
    <span v-if="interactive || overflow" class="text-[11px] text-slate-400">
      {{ overflow ? (interactive ? '左右滑动 · 点年份切换' : '左右滑动查看更多年份') : '点击年份柱子切换' }}
    </span>
  </div>
  <div
    ref="viewport"
    role="group"
    :aria-label="title"
    :tabindex="overflow && !interactive ? 0 : undefined"
    class="grid grid-flow-col items-end overflow-x-auto overscroll-x-contain snap-x snap-mandatory py-1 [scrollbar-width:thin]"
    :style="{ columnGap: `${gap}px`, gridAutoColumns: columnWidth }"
  >
    <component
      :is="interactive ? 'button' : 'div'"
      v-for="bar in bars"
      :key="bar.yr"
      :type="interactive ? 'button' : undefined"
      :aria-pressed="interactive ? scope === bar.yr : undefined"
      :title="`${bar.yr}年：${bar.label}${bar.cnt == null ? '' : ' · ' + bar.cnt + '款游戏'}`"
      class="flex flex-col items-center gap-1 snap-start whitespace-nowrap tabular-nums"
      :class="interactive && 'rounded-xl py-1.5 px-1 transition cursor-pointer hover:bg-slate-800/60 aria-pressed:bg-sky-500/15 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-sky-400'"
      @click="interactive && emit('select', bar.yr)"
    >
      <span class="text-[10px] font-semibold text-slate-400">{{ bar.label }}</span>
      <span class="w-full max-w-8 rounded-md bg-slate-800/60 flex items-end overflow-hidden" :class="interactive ? 'h-16 xl:h-24' : 'h-14'">
        <span
          class="w-full rounded-t-md bg-gradient-to-t motion-safe:transition-[height] duration-300"
          :class="scope === bar.yr ? 'from-amber-500 to-yellow-300' : 'from-sky-600 to-sky-400'"
          :style="{ height: `${bar.pct}%` }"
        />
      </span>
      <span class="text-[11px] font-bold" :class="scope === bar.yr ? 'text-amber-300' : 'text-slate-300'">{{ bar.yr }}</span>
      <span v-if="bar.cnt != null" class="text-[10px] text-slate-400">{{ bar.cnt }}款</span>
    </component>
  </div>
</template>
