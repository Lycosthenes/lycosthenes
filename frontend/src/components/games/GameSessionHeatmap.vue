<script setup lang="ts">
import { computed, ref } from 'vue'
import type { SessionTimelineNode } from '../../composables/games/gameTimeline'
import { formatHours } from '../../utils/format'

const props = defineProps<{
  mode: 'modal' | 'page'
  nodes: SessionTimelineNode[]
  lastNode: SessionTimelineNode | null
  selectedKey: string | null
  watchedKeys: Set<string>
}>()
const emit = defineEmits<{ locate: [key: string] }>()
const heatmapCollapsed = defineModel<boolean>('collapsed', { required: true })
const hoveredHeatmapKey = ref<string | null>(null)

const heatmapMaxDuration = computed(() => {
  return Math.max(1800, ...props.nodes.map((n) => n.totalDuration))
})

const heatmapFirstYearKeySet = computed(() => {
  const seen = new Set<string>()
  const keys = new Set<string>()
  for (const n of props.nodes) {
    if (n.year && !seen.has(n.year)) {
      seen.add(n.year)
      keys.add(n.key)
    }
  }
  return keys
})

const heatmapFocusedNode = computed<SessionTimelineNode | null>(() => {
  const key = hoveredHeatmapKey.value || props.selectedKey
  if (key) {
    const hit = props.nodes.find((n) => n.key === key)
    if (hit) return hit
  }
  return props.lastNode || props.nodes[props.nodes.length - 1] || null
})
</script>

<template>
  <div
    class="py-2 bg-slate-950/95 border-b border-sky-400/20 shrink-0"
    :class="mode === 'modal' ? 'px-4 sm:px-5' : 'px-3.5 sm:px-5'"
  >
    <div
      class="flex flex-wrap items-center justify-between gap-2 text-[11px] text-slate-400"
      :class="heatmapCollapsed ? '' : 'mb-1.5'"
    >
      <div class="flex flex-wrap items-center gap-2 min-w-0">
        <strong class="text-slate-200 shrink-0">热力时间尺</strong>
        <span v-if="heatmapFocusedNode" class="font-mono text-sky-300 font-semibold truncate">
          #{{ heatmapFocusedNode.epNo }} · {{ heatmapFocusedNode.stream_date }}
          <span class="text-slate-400 font-normal">({{ formatHours(heatmapFocusedNode.totalDuration) }} · {{ heatmapFocusedNode.segments.length }}段)</span>
        </span>
        <span v-else class="text-slate-500">（{{ nodes.length }} 场 · 点击竖柱直达）</span>
      </div>
      <div class="inline-flex items-center gap-2.5 text-[10.5px] shrink-0">
        <span class="inline-flex items-center gap-1"><i class="w-2 h-2 rounded-sm bg-emerald-400 inline-block" />已看</span>
        <span class="inline-flex items-center gap-1"><i class="w-2 h-2 rounded-sm bg-sky-400 inline-block" />上次</span>
        <span class="inline-flex items-center gap-1"><i class="w-2 h-2 rounded-sm bg-slate-500 inline-block" />未看</span>
        <button
          type="button"
          @click="heatmapCollapsed = !heatmapCollapsed"
          class="px-2 py-0.5 rounded-md bg-slate-900 hover:bg-slate-800 border border-slate-700/80 text-slate-300 hover:text-white transition cursor-pointer"
        >
          {{ heatmapCollapsed ? '展开 ▾' : '收起 ▴' }}
        </button>
      </div>
    </div>

    <div
      v-if="!heatmapCollapsed"
      class="heatmap-stage relative h-[52px] pt-2 pb-4 px-1.5 rounded-xl bg-[#030816] border border-slate-800/90 overflow-x-auto flex items-end gap-[3px]"
    >
      <div
        v-for="node in nodes"
        :key="'hm-' + node.key"
        @mouseenter="hoveredHeatmapKey = node.key"
        @mouseleave="hoveredHeatmapKey = null"
        @click="emit('locate', node.key)"
        :title="`#${node.epNo} ${node.stream_date} (${formatHours(node.totalDuration)})`"
        class="flex-1 min-w-[6px] max-w-[16px] h-full flex flex-col justify-end items-center relative cursor-pointer group"
      >
        <span
          v-if="lastNode?.key === node.key"
          class="absolute -top-2 w-0 h-0 border-l-[3.5px] border-r-[3.5px] border-t-[5px] border-l-transparent border-r-transparent border-t-sky-400 drop-shadow-[0_0_5px_rgba(56,189,248,0.9)]"
        />
        <div
          class="w-full min-h-[5px] rounded-t-[3px] rounded-b-[1px] transition-transform duration-150 group-hover:scale-y-110"
          :class="[
            lastNode?.key === node.key
              ? 'bg-gradient-to-t from-sky-600 to-sky-300 shadow-[0_0_10px_rgba(56,189,248,0.5)]'
              : watchedKeys.has(node.key)
                ? 'bg-gradient-to-t from-emerald-600 to-emerald-400'
                : 'bg-slate-600/65 group-hover:bg-slate-400',
            selectedKey === node.key ? 'ring-1 ring-white ring-offset-1 ring-offset-slate-950' : '',
          ]"
          :style="{ height: `${Math.max(16, Math.round((node.totalDuration / heatmapMaxDuration) * 100))}%` }"
        />
        <span
          v-if="heatmapFirstYearKeySet.has(node.key)"
          class="absolute -bottom-[15px] left-0 font-mono text-[9px] text-slate-500 whitespace-nowrap pointer-events-none"
        >
          {{ node.year }}
        </span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.heatmap-stage {
  background-image: repeating-linear-gradient(
    90deg,
    rgba(51, 65, 85, 0.14) 0 1px,
    transparent 1px 56px
  );
}
</style>
