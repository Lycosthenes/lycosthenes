<script setup lang="ts">
import { Loader2 } from 'lucide-vue-next'
import type { Component } from 'vue'

defineProps<{
  loading: boolean
  disabled?: boolean
  type?: 'button' | 'submit' | 'reset'
  icon?: Component
  small?: boolean
  loadingText?: string
}>()
</script>

<template>
  <button
    :type="type ?? 'button'"
    :disabled="loading || disabled"
    :aria-busy="loading"
    class="inline-flex items-center cursor-pointer"
  >
    <component
      :is="loading ? Loader2 : icon"
      v-if="loading || icon"
      aria-hidden="true"
      :class="[small ? 'w-3 h-3' : 'w-3.5 h-3.5', { 'animate-spin': loading }]"
    />
    <span v-if="loading && loadingText">{{ loadingText }}</span>
    <slot v-else />
  </button>
</template>
