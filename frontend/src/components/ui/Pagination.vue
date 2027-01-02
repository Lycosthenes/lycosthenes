<script setup lang="ts">
const page = defineModel<number>('page', { required: true })
defineProps<{ totalPages: number; large?: boolean }>()
const buttonClass = 'bg-slate-900 border border-slate-800 disabled:opacity-40 hover:bg-slate-800 text-slate-200 cursor-pointer'
</script>

<template>
  <div class="flex items-center" :class="large ? 'gap-3' : 'gap-2'">
    <button
      type="button"
      :disabled="page <= 1"
      :class="[buttonClass, large ? 'px-3 py-1.5 rounded-lg' : 'px-2 py-1 rounded']"
      @click="page--"
    >
      上一页
    </button>
    <span class="font-mono text-slate-300" aria-live="polite">
      <slot>{{ page }} / {{ totalPages }}</slot>
    </span>
    <button
      type="button"
      :disabled="page >= totalPages"
      :class="[buttonClass, large ? 'px-3 py-1.5 rounded-lg' : 'px-2 py-1 rounded']"
      @click="page++"
    >
      下一页
    </button>
  </div>
</template>
