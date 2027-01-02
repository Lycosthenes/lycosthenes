<script setup lang="ts">
import { formatTimestamp } from '../../utils/format'

type Edge = 'start' | 'end'
const target = defineModel<Edge>('target', { required: true })
const props = defineProps<{ start: number | null; end: number | null; compact: boolean; hasSegments: boolean }>()
const emit = defineEmits<{
  adjust: [edge: Edge, delta: number]
  resume: []
  finish: []
  clear: []
}>()
</script>

<template>
  <div class="flex flex-wrap sm:flex-nowrap items-center gap-1.5 shrink-0">
    <div
      v-for="edge in ['start', 'end'] as const"
      :key="edge"
      class="flex items-center gap-1.5 rounded-xl border-2 transition cursor-pointer whitespace-nowrap"
      :class="[
        compact ? 'px-2 py-1' : 'px-2.5 py-1.5',
        target !== edge
          ? 'bg-slate-950 border-slate-800 hover:border-slate-600'
          : edge === 'start'
            ? 'bg-emerald-950/50 border-emerald-400 ring-2 ring-emerald-500/20'
            : 'bg-amber-950/40 border-amber-400 ring-2 ring-amber-500/20',
      ]"
      @click="target = edge"
    >
      <button
        type="button"
        :aria-pressed="target === edge"
        :title="edge === 'start' ? '点选起点模式 (I)' : '点选终点模式 (O)'"
        class="flex items-center gap-1.5 cursor-pointer"
      >
        <span class="text-xs font-semibold" :class="target !== edge ? 'text-slate-400' : edge === 'start' ? 'text-emerald-300' : 'text-amber-300'">
          {{ edge === 'start' ? '起点(I)' : '终点(O)' }}
        </span>
        <span class="font-mono text-sm font-bold min-w-[56px] text-center" :class="edge === 'start' ? 'text-emerald-400' : 'text-amber-400'">
          {{ props[edge] === null ? '待点选' : formatTimestamp(props[edge]) }}
        </span>
      </button>
      <template v-if="props[edge] !== null">
        <button
          v-for="delta in [-5, 5]"
          :key="delta"
          type="button"
          :aria-label="(edge === 'start' ? '起点' : '终点') + (delta > 0 ? '增加' : '减少') + '5秒'"
          class="px-1.5 py-0.5 text-[11px] bg-slate-800 rounded hover:bg-slate-700 cursor-pointer"
          @click.stop="emit('adjust', edge, delta)"
        >{{ delta > 0 ? '+5s' : '-5s' }}</button>
      </template>
      <button
        v-else-if="edge === 'start'"
        type="button"
        class="px-1.5 py-0.5 text-[11px] bg-emerald-500/20 text-emerald-300 rounded hover:bg-emerald-500/30 cursor-pointer"
        @click.stop="emit('resume')"
      >
        {{ hasSegments ? '接上段尾' : '从00:00起' }}
      </button>
      <button
        v-if="edge === 'end'"
        type="button"
        class="px-2 py-0.5 text-[11px] bg-slate-800 text-sky-300 rounded hover:bg-slate-700 cursor-pointer"
        @click.stop="emit('finish')"
      >
        至结尾
      </button>
    </div>
    <button
      v-if="start !== null || end !== null"
      type="button"
      class="px-2 py-1 rounded-lg text-[11px] text-slate-400 hover:text-rose-300 hover:bg-slate-800 cursor-pointer whitespace-nowrap"
      title="清空当前起止时间 (Esc)"
      @click="emit('clear')"
    >
      清空
    </button>
  </div>
</template>
