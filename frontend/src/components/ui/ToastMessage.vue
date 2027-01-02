<script setup lang="ts">
import { computed } from 'vue'
import { AlertCircle, CheckCircle2 } from 'lucide-vue-next'
import { activeModal } from '../../composables/useModal'
import type { ToastMessage } from '../../composables/useToast'

const props = defineProps<{
  message: ToastMessage | null
  variant: 'floating' | 'banner' | 'compact' | 'plain'
}>()

const warning = computed(() => props.message?.type === 'warn')
const layout = computed(() => props.variant === 'compact' && activeModal.value ? 'floating' : props.variant)
const styles = {
  floating: 'fixed bottom-5 right-5 z-50 max-w-[min(28rem,90vw)] px-4 py-3 rounded-xl border shadow-2xl text-xs font-medium flex items-center gap-2',
  compact: 'absolute left-3 right-3 top-full !mt-1.5 z-30 flex items-center justify-between gap-2 px-3 py-1.5 rounded-lg bg-slate-950/95 backdrop-blur-md border border-slate-700/80 shadow-lg text-xs',
  banner: 'mb-4 px-4 py-3 rounded-xl bg-emerald-500/15 border border-emerald-500/40 text-emerald-200 text-xs sm:text-sm flex items-center gap-2',
  plain: 'toast',
}
</script>

<template>
  <Teleport v-if="message" :to="activeModal ?? 'body'" :disabled="layout !== 'floating'">
    <div
      :role="warning ? 'alert' : 'status'"
      :class="[
        styles[layout],
        layout === 'floating' && (warning
          ? 'bg-rose-950/95 border-rose-500/50 text-rose-200'
          : 'bg-emerald-950/95 border-emerald-500/50 text-emerald-200'),
      ]"
    >
      <template v-if="layout === 'floating' || layout === 'banner'">
        <AlertCircle v-if="warning" class="w-4 h-4 shrink-0 text-rose-400" />
        <CheckCircle2 v-else class="w-4 h-4 shrink-0 text-emerald-400" />
      </template>
      <span :class="layout === 'compact' && (warning ? 'truncate text-rose-300' : 'truncate text-sky-300')">
        {{ message.text }}
      </span>
      <slot v-if="layout !== 'floating'" />
    </div>
  </Teleport>
</template>
