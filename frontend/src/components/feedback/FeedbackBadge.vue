<script setup lang="ts">
import type { FeedbackCategory } from '../../api/collab'
import { feedbackCategoryLabel, isFeedbackCategory } from '../../utils/feedbackMeta'

defineProps<{ category: string; context: 'appearance' | 'personal' | 'identify' | 'report' }>()

const colors: Record<FeedbackCategory, string> = {
  too_early: 'bg-amber-500/20 text-amber-200 border-amber-500/35',
  too_late: 'bg-orange-500/20 text-orange-200 border-orange-500/35',
  wrong_end: 'bg-sky-500/20 text-sky-200 border-sky-500/35',
  wrong_game: 'bg-rose-500/20 text-rose-200 border-rose-500/35',
  source_issue: 'bg-violet-500/20 text-violet-200 border-violet-500/35',
  wrong_time: 'bg-amber-500/20 text-amber-200 border-amber-500/35',
  split_session: 'bg-indigo-500/20 text-indigo-200 border-indigo-500/35',
  other: 'bg-slate-700/70 text-slate-200 border-slate-600/70',
}

const styles = {
  appearance: 'px-1.5 border text-[10px] font-semibold',
  personal: 'px-1.5 bg-slate-800 text-slate-300 text-[10px]',
  identify: 'px-1.5 bg-slate-800/90 text-[10px] text-slate-300',
  report: 'px-2 bg-amber-500/20 text-amber-200 font-semibold',
}
</script>

<template>
  <span
    class="py-0.5 rounded"
    :class="[styles[context], context === 'appearance' && colors[isFeedbackCategory(category) ? category : 'other']]"
  >{{ context === 'identify' ? '#' : '' }}{{ feedbackCategoryLabel(category, context) }}</span>
</template>
