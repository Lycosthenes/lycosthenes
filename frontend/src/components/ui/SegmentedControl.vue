<script setup lang="ts" generic="T extends string | number">
defineProps<{
  label: string
  modelValue: T | null
  options: readonly { value: T; label: string }[]
  variant?: 'row' | 'tabs'
  mono?: boolean
}>()
const emit = defineEmits<{ 'update:modelValue': [value: T] }>()
</script>

<template>
  <div
    role="group"
    :aria-label="label"
    :class="variant === 'tabs'
      ? 'inline-flex items-center bg-slate-900 border border-slate-800 rounded-lg p-0.5 text-xs'
      : 'flex items-center justify-between gap-2'"
  >
    <span v-if="variant !== 'tabs'" class="text-slate-300">{{ label }}</span>
    <div class="flex" :class="{ 'gap-1': variant !== 'tabs', 'font-mono': mono }">
      <button
        v-for="option in options"
        :key="option.value"
        type="button"
        :aria-pressed="modelValue === option.value"
        class="transition cursor-pointer whitespace-nowrap"
        :class="variant === 'tabs'
          ? 'px-2.5 py-1 rounded-md aria-pressed:bg-slate-800 aria-pressed:text-sky-300 aria-pressed:font-semibold text-slate-400 hover:text-slate-200'
          : 'px-2 py-0.5 rounded border text-[11px] bg-slate-950 border-slate-800 text-slate-400 hover:border-slate-600 aria-pressed:bg-sky-500/25 aria-pressed:border-sky-400 aria-pressed:text-sky-200 aria-pressed:font-semibold'"
        @click="emit('update:modelValue', option.value)"
      >
        {{ option.label }}
      </button>
    </div>
  </div>
</template>
