<script setup lang="ts">
import { X } from 'lucide-vue-next'
import BaseModal from '../ui/BaseModal.vue'

defineProps<{ title: string }>()
const emit = defineEmits<{ close: [] }>()
</script>

<template>
  <BaseModal :label="title" class="items-end p-0 bg-slate-950/65" @close="emit('close')">
    <section class="game-sheet flex max-h-[85dvh] w-full max-w-xl flex-col rounded-t-3xl border-t border-slate-700 bg-[#101c2e] text-slate-100 shadow-2xl">
      <div class="flex shrink-0 items-center justify-between gap-3 border-b border-white/10 py-2 pl-5 pr-3">
        <h2 class="min-w-0 break-words text-base font-semibold">{{ title }}</h2>
        <button type="button" aria-label="关闭" autofocus class="grid size-11 shrink-0 place-items-center text-slate-300" @click="emit('close')">
          <X class="size-5" />
        </button>
      </div>
      <div class="overflow-y-auto overscroll-y-contain px-5 py-4"><slot /></div>
      <div v-if="$slots.footer" class="flex shrink-0 gap-3 border-t border-white/10 px-5 py-3">
        <slot name="footer" />
      </div>
    </section>
  </BaseModal>
</template>

<style scoped>
.game-sheet {
  padding-bottom: env(safe-area-inset-bottom);
}
@media (prefers-reduced-motion: no-preference) {
  .game-sheet {
    animation: sheet-in .18s ease-out;
  }
}
@keyframes sheet-in {
  from { transform: translateY(20px); opacity: 0; }
}
</style>
