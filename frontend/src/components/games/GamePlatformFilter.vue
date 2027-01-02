<script setup lang="ts">
import { Gamepad2 } from 'lucide-vue-next'

const platform = defineModel<string>({ required: true })
const props = defineProps<{
  variant: 'gallery' | 'picker'
  options: readonly { key: string; label: string; activeClass?: string }[]
}>()

function select(key: string) {
  // 陈列馆允许再次点击取消筛选，选择器再次点击时保留当前库和检索结果。
  platform.value = key === platform.value && props.variant === 'gallery' ? '' : key
}
</script>

<template>
  <div
    role="group"
    :aria-label="variant === 'picker' ? '平台库' : '平台筛选'"
    class="flex flex-wrap items-center gap-1.5"
    :class="variant === 'picker' ? 'text-[11px]' : 'text-xs'"
  >
    <span class="text-slate-400 inline-flex items-center gap-1" :class="variant === 'picker' ? 'mr-0.5' : 'mr-1'">
      <Gamepad2 class="w-3.5 h-3.5 text-sky-400" />
      {{ variant === 'picker' ? '平台库' : '平台' }}
    </span>
    <button
      v-for="option in options"
      :key="option.key"
      type="button"
      :aria-pressed="platform === option.key"
      class="px-2.5 py-1 rounded-lg font-medium border transition cursor-pointer"
      :class="platform === option.key
        ? option.activeClass || 'bg-sky-500 text-white border-sky-400'
        : [variant === 'picker' ? 'bg-slate-900' : 'bg-slate-950/70', 'border-slate-800 text-slate-300 hover:border-slate-600 hover:text-white']"
      @click="select(option.key)"
    >
      {{ option.label }}
    </button>
  </div>
</template>
