<script setup lang="ts">
import { Loader2 } from 'lucide-vue-next'
import type { AIDraftSegment } from '../../api/client'
import { formatTimestamp } from '../../utils/format'

defineProps<{ drafts?: AIDraftSegment[]; compact?: boolean }>()

const statuses = {
  adopted: { text: '已采纳', cls: 'bg-emerald-500/15 text-emerald-300 border-emerald-500/30' },
  dismissed: { text: '已跳过', cls: 'bg-slate-800 text-slate-400 border-slate-700' },
  pending: { text: '草稿', cls: 'bg-sky-500/15 text-sky-300 border-sky-500/30' },
}
</script>

<template>
  <div v-if="!drafts" role="status" class="py-2 text-center text-[11px] text-slate-400">
    <Loader2 class="w-3.5 h-3.5 inline animate-spin mr-1" />加载草稿识别日志...
  </div>
  <div v-else-if="!drafts.length" class="text-center text-[11px] text-slate-500" :class="compact ? 'py-1' : 'py-2'">
    暂无草稿明细
  </div>
  <div v-else :class="compact ? 'space-y-1' : 'space-y-1.5'">
    <div
      v-for="d in drafts"
      :key="d.id"
      class="bg-slate-900/80 border border-slate-800/70 text-[11px]"
      :class="compact ? 'px-2 py-1 rounded space-y-0.5' : 'px-2.5 py-1.5 rounded-lg flex flex-col gap-1'"
    >
      <div class="flex flex-wrap items-center gap-2">
        <span class="font-mono text-sky-300">{{ formatTimestamp(d.start_time) }} ~ {{ formatTimestamp(d.end_time) }}</span>
        <span class="font-semibold text-white">{{ d.matched_game?.name || d.suggested_name || d.game_name || '未命名' }}</span>
        <span v-if="!compact" class="px-1.5 py-0.5 rounded border text-[10px]" :class="(statuses[d.status] ?? statuses.pending).cls">
          {{ (statuses[d.status] ?? statuses.pending).text }}
        </span>
        <span v-if="d.confidence > 0" class="font-mono text-slate-400">{{ compact ? '' : '置信度 ' }}{{ d.confidence }}%</span>
        <span v-if="!compact && d.note" class="text-amber-300">备注：{{ d.note }}</span>
      </div>
      <div class="text-slate-400 font-mono break-all">
        <span v-if="!compact" class="text-slate-500">识别日志：</span>{{ d.evidence || '（无）' }}
      </div>
    </div>
  </div>
</template>
