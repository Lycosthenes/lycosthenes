<script lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { setVisitReporting, visitPreference } from '../utils/visitPrivacy'

const preference = ref(visitPreference())
const saved = ref(true)
const preferenceLabels = {
  enabled: '已开启',
  disabled: '已关闭',
  browser: '浏览器已禁止',
  unavailable: '存储不可用，已关闭',
  local: '本机访问不统计',
}
</script>

<script setup lang="ts">
const enabled = computed(() => preference.value === 'enabled')

function syncPreference() {
  preference.value = visitPreference()
}

syncPreference()

function togglePreference() {
  syncPreference()
  if (preference.value !== 'enabled' && preference.value !== 'disabled') return
  saved.value = setVisitReporting(!enabled.value)
  syncPreference()
}

onMounted(() => {
  window.addEventListener('storage', syncPreference)
  window.addEventListener('pageshow', syncPreference)
})
onUnmounted(() => {
  window.removeEventListener('storage', syncPreference)
  window.removeEventListener('pageshow', syncPreference)
})
</script>

<template>
  <div class="flex flex-wrap items-center gap-x-3 gap-y-1 leading-relaxed">
    <button
      type="button"
      role="switch"
      aria-label="匿名访问统计"
      :aria-checked="enabled"
      :disabled="preference !== 'enabled' && preference !== 'disabled'"
      class="inline-flex items-center gap-1.5 py-1 text-slate-300 enabled:cursor-pointer enabled:hover:text-teal-300 disabled:text-slate-400"
      @click="togglePreference"
    >
      <span aria-hidden="true" class="flex h-4 w-7 rounded-full p-0.5" :class="enabled ? 'bg-teal-600 justify-end' : 'bg-slate-600'">
        <span class="size-3 rounded-full bg-white" />
      </span>
      匿名访问统计 · {{ preferenceLabels[preference] }}
    </button>
    <span v-if="!saved" role="status" class="text-amber-300">偏好保存失败，刷新后请重新检查。</span>
  </div>
</template>
