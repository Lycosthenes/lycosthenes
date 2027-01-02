<script setup lang="ts">
import { Filter, X } from 'lucide-vue-next'
import type { UnifiedTimelineItem } from '../../composables/workbench/types'
import { formatTimestamp } from '../../utils/format'

defineProps<{ item: UnifiedTimelineItem; filtered: boolean; compact?: boolean }>()
const emit = defineEmits<{ seek: [seconds: number]; toggle: []; clear: [] }>()
</script>

<template>
  <div
    class="flex items-center bg-slate-950/90 border min-w-0 flex-nowrap overflow-hidden whitespace-nowrap"
    :class="compact ? 'gap-1 px-1.5 py-0.5 rounded-md text-[11px]' : 'gap-1.5 px-2 py-1 rounded-lg'"
    :style="{ borderColor: item.game_color + '99' }"
    :title="`${item.game_name} (${formatTimestamp(item.start_time)}~${formatTimestamp(item.end_time)})`"
  >
    <span class="w-2 h-2 rounded-full shrink-0" :style="{ backgroundColor: item.game_color }" />
    <span class="text-slate-100 font-semibold truncate min-w-0 max-w-[110px]" :class="compact ? 'lg:max-w-[160px]' : '2xl:max-w-[160px]'">
      {{ item.game_name }}
    </span>
    <span class="font-mono text-slate-400 shrink-0" :class="compact ? 'text-[10px]' : 'text-[11px]'">
      {{ formatTimestamp(item.start_time) }}~{{ formatTimestamp(item.end_time) }}
    </span>
    <button
      v-for="edge in ['start_time', 'end_time'] as const"
      :key="edge"
      type="button"
      class="rounded bg-slate-800 hover:bg-slate-700 cursor-pointer shrink-0"
      :class="[
        compact ? 'px-1 text-[10px]' : 'px-1.5 py-0.5 text-[11px]',
        edge === 'start_time' ? 'text-emerald-300' : 'text-amber-300',
      ]"
      :title="edge === 'start_time' ? '滚动雪碧图至段首' : '滚动雪碧图至段尾'"
      @click="emit('seek', item[edge])"
    >
      {{ edge === 'start_time' ? '段首' : '段尾' }}
    </button>
    <button
      type="button"
      :aria-pressed="filtered"
      class="rounded inline-flex items-center transition cursor-pointer shrink-0"
      :class="[
        compact ? 'px-1.5 text-[10px] gap-0.5' : 'px-2 py-0.5 text-[11px] gap-1',
        filtered ? 'bg-sky-600 text-white font-semibold' : 'bg-slate-800 hover:bg-slate-700 text-slate-300',
      ]"
      title="只展示本段及前后 3 分钟边界画面，方便精准核对切点"
      @click="emit('toggle')"
    >
      <Filter class="shrink-0" :class="compact ? 'size-2.5' : 'size-3'" />
      <span v-if="filtered">{{ compact ? '全部' : '显示全部' }}</span>
      <span v-else>{{ compact ? '仅本段±3m' : '仅看本段±3m' }}</span>
    </button>
    <button
      type="button"
      class="p-0.5 rounded text-slate-400 hover:text-white hover:bg-slate-800 cursor-pointer shrink-0"
      title="取消选中聚焦 (Esc)"
      @click="emit('clear')"
    >
      <X :class="compact ? 'size-3' : 'size-3.5'" />
    </button>
  </div>
</template>
