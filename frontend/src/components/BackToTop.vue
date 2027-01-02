<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { ArrowUpToLine } from 'lucide-vue-next'

const visible = ref(false)

function updateVisibility() {
  visible.value = window.scrollY > 240
}

function scrollToTop() {
  const reduceMotion = window.matchMedia('(prefers-reduced-motion: reduce)').matches
  window.scrollTo({ top: 0, behavior: reduceMotion ? 'instant' : 'smooth' })
}

onMounted(() => {
  updateVisibility()
  window.addEventListener('scroll', updateVisibility, { passive: true })
})
onUnmounted(() => window.removeEventListener('scroll', updateVisibility))
</script>

<template>
  <button
    v-if="visible"
    type="button"
    aria-label="返回顶部"
    title="返回顶部"
    class="fixed right-[calc(1rem+var(--safe-right))] bottom-[max(1rem,var(--safe-bottom))] sm:right-[calc(1.5rem+var(--safe-right))] sm:bottom-[max(1.5rem,var(--safe-bottom))] z-25
           grid size-11 place-items-center rounded-full border border-sky-400/50 bg-slate-900/95
           text-sky-300 shadow-lg shadow-black/40 cursor-pointer hover:bg-sky-900 hover:text-white
           focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-sky-400
           motion-safe:transition motion-safe:hover:-translate-y-0.5 motion-safe:active:scale-95"
    @click="scrollToTop"
  >
    <ArrowUpToLine class="size-5" aria-hidden="true" />
  </button>
</template>
