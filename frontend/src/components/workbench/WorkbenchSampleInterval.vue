<script setup lang="ts">
defineProps<{ seconds: number; compact?: boolean }>()
const emit = defineEmits<{ change: [seconds: number] }>()

const intervals = [
  { seconds: 180, name: '粗筛', duration: '3分钟', short: '3m' },
  { seconds: 60, name: '中筛', duration: '1分钟', short: '1m' },
  { seconds: 20, name: '细筛', duration: '20秒', short: '20s' },
]
</script>

<template>
  <div
    role="group"
    aria-label="全景网格步长"
    class="items-center whitespace-nowrap"
    :class="compact
      ? 'inline-flex gap-0.5 bg-slate-950 p-0.5 rounded-lg border border-slate-800'
      : 'flex gap-1.5 shrink-0'"
  >
    <span v-if="compact" class="text-[10px] text-slate-500 px-1 hidden sm:inline">步长</span>
    <span v-else class="text-slate-400"><span class="hidden 2xl:inline">全景网格</span>步长：</span>
    <button
      v-for="option in intervals"
      :key="option.seconds"
      type="button"
      :aria-pressed="seconds === option.seconds"
      :title="`${option.name} (每${option.duration}1帧)`"
      class="transition cursor-pointer aria-pressed:text-sky-300 aria-pressed:font-semibold text-slate-400 hover:text-slate-200"
      :class="compact
        ? 'px-2 py-0.5 rounded text-[11px] font-mono aria-pressed:bg-sky-500/25'
        : 'px-2.5 py-1 rounded-md bg-slate-800/70 aria-pressed:bg-sky-500/20'"
      @click="emit('change', option.seconds)"
    >
      {{ compact ? option.short : `${option.name} (${option.duration})` }}
    </button>
  </div>
</template>
