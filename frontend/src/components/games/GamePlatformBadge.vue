<script setup lang="ts">
import { platformBadgeClass } from '../../utils/gameMeta'

defineProps<{ platform: string; variant: 'card' | 'detail' | 'picker' }>()
</script>

<template>
  <span
    class="px-1.5 rounded border"
    :class="variant === 'card'
      ? 'py-0.5 bg-slate-950/88 text-[9.5px] font-medium text-slate-200 border-white/12'
      : [platformBadgeClass(platform, variant), 'text-[10px]', variant === 'picker' ? 'py-0.2 font-medium' : 'py-0.5 font-semibold']"
  >{{ platform }}</span>
</template>
