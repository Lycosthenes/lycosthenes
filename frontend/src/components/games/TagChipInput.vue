<script setup lang="ts">
import { computed } from 'vue'
import { parseGameTags, platformBadgeClass } from '../../utils/gameMeta'

const value = defineModel<string>({ required: true })
const props = defineProps<{
  label: string
  options: string[]
  variant: 'platforms' | 'genres' | 'picker'
  placeholder?: string
}>()

const tags = computed(() => parseGameTags(value.value))
const selected = computed(() => new Set(tags.value.map(tag => tag.toLowerCase())))
function isSelected(tag: string) {
  return selected.value.has(tag.toLowerCase())
}

function toggle(tag: string) {
  const next = isSelected(tag)
    ? tags.value.filter(item => item.toLowerCase() !== tag.toLowerCase())
    : [...tags.value, tag]
  value.value = next.join(',')
}

function color(tag: string) {
  if (props.variant === 'picker') {
    return isSelected(tag)
      ? platformBadgeClass(tag, 'picker') + ' ring-1 ring-white/40'
      : 'bg-slate-900 border-slate-700 text-slate-400 hover:text-slate-200'
  }
  if (!isSelected(tag)) return 'bg-slate-950 border-slate-800 text-slate-400 hover:text-white'
  return props.variant === 'genres'
    ? 'bg-emerald-500/25 border-emerald-400/60 text-emerald-200'
    : 'bg-sky-500/25 border-sky-400/60 text-sky-200'
}
</script>

<template>
  <div role="group" :aria-label="label" :class="variant === 'picker' ? 'space-y-1' : 'space-y-1.5'">
    <span v-if="variant === 'picker'" class="block text-[11px] text-slate-400">{{ label }}</span>
    <label v-else class="flex flex-wrap items-center justify-between gap-1">
      <span class="text-slate-400">{{ label }}</span>
      <input
        v-model="value"
        :placeholder="placeholder"
        class="w-64 max-w-full px-2.5 py-1 rounded bg-slate-950 border border-slate-800 text-white"
      />
    </label>
    <div class="flex flex-wrap" :class="variant === 'picker' ? 'gap-1.5' : 'gap-1'">
      <button
        v-for="tag in options"
        :key="tag"
        type="button"
        :aria-pressed="isSelected(tag)"
        class="border text-[11px] cursor-pointer transition"
        :class="[color(tag), variant === 'picker' ? 'px-2.5 py-1 rounded-md font-medium' : 'px-2 py-0.5 rounded']"
        @click="toggle(tag)"
      >
        {{ tag }}
      </button>
    </div>
  </div>
</template>
