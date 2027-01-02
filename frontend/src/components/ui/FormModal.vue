<script setup lang="ts">
import { X } from 'lucide-vue-next'
import BaseModal from './BaseModal.vue'

defineProps<{
  title: string
  size?: 'md' | 'lg' | '2xl' | '3xl'
  panelClass?: string
  titleClass?: string
  footerClass?: string
}>()
const emit = defineEmits<{ close: [] }>()
const widths = { md: 'max-w-md', lg: 'max-w-lg', '2xl': 'max-w-2xl', '3xl': 'max-w-3xl' }
</script>

<template>
  <BaseModal :label="title" @close="emit('close')">
    <div
      class="w-full max-h-[92vh] overflow-y-auto rounded-2xl bg-slate-900 border space-y-4"
      :class="[widths[size ?? 'md'], panelClass ?? 'border-slate-700 p-5']"
    >
      <header class="flex items-center justify-between gap-2">
        <div>
          <h3 class="flex items-center gap-1.5" :class="titleClass ?? 'text-sm font-bold text-white'">
            <slot name="icon" />
            {{ title }}
          </h3>
          <slot name="description" />
        </div>
        <button
          type="button"
          :aria-label="'关闭' + title"
          class="p-1 rounded-lg text-slate-400 hover:bg-slate-800 hover:text-white cursor-pointer"
          @click="emit('close')"
        >
          <X class="w-4 h-4" />
        </button>
      </header>
      <slot />
      <footer v-if="$slots.footer" class="flex items-center justify-end gap-2" :class="footerClass">
        <slot name="footer" />
      </footer>
    </div>
  </BaseModal>
</template>
