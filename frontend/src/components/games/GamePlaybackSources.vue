<script setup lang="ts">
import { Play } from 'lucide-vue-next'
import type { GameAppearance } from '../../api/client'
import type { PlaybackSource } from '../../composables/games/gameTimeline'
import { usePlaybackLinks } from '../../composables/games/usePlaybackLinks'
import { getBiliLinkTarget } from '../../utils/biliLink'
import { formatTimestamp } from '../../utils/format'
import type { ExactWatchProgress } from '../../utils/watchHistory'

const props = defineProps<{
  appearance: GameAppearance
  exact?: ExactWatchProgress | null
  compact?: boolean
}>()
const emit = defineEmits<{ play: [appearance: GameAppearance, source: PlaybackSource] }>()
const biliTarget = getBiliLinkTarget()
const links = usePlaybackLinks(props)

function sourceButtonClass(src: PlaybackSource, isPrimary: boolean): string {
  if (src.source_type === 'official') {
    return isPrimary
      ? 'bg-emerald-600 hover:bg-emerald-500 text-white border-emerald-400/50 shadow-sm shadow-emerald-600/25'
      : 'bg-emerald-500/15 hover:bg-emerald-500/25 text-emerald-200 border-emerald-400/40'
  }
  if (src.variant === 'danmaku') {
    return isPrimary
      ? 'bg-amber-600 hover:bg-amber-500 text-white border-amber-400/50 shadow-sm shadow-amber-600/25'
      : 'bg-amber-500/15 hover:bg-amber-500/25 text-amber-200 border-amber-400/40'
  }
  return isPrimary
    ? 'bg-sky-600 hover:bg-sky-500 text-white border-sky-400/50 shadow-sm shadow-sky-600/25'
    : 'bg-sky-500/15 hover:bg-sky-500/25 text-sky-200 border-sky-400/40'
}
</script>

<template>
  <div class="flex flex-wrap items-center gap-1.5">
    <a
      v-for="({ source: src, href, label, title, labelTime }, index) in links"
      :key="`${src.bvid}-${src.page}-${src.local_start}`"
      :href="href"
      :target="biliTarget"
      rel="noopener noreferrer"
      referrerpolicy="no-referrer"
      @click="emit('play', appearance, src)"
      class="max-w-full text-xs font-semibold inline-flex items-center transition border"
      :class="[
        compact ? 'rounded-md gap-1 px-2 py-1' : 'rounded-lg gap-1.5 px-2.5 py-1.5',
        sourceButtonClass(src, index === 0),
      ]"
      :title="title"
    >
      <Play class="w-3 h-3 fill-current shrink-0" />
      <span class="min-w-0 [overflow-wrap:anywhere]">{{ label }}</span>
      <span class="shrink-0 whitespace-nowrap font-mono opacity-90" :class="compact ? 'text-[10.5px]' : 'text-[11px]'">
        P{{ src.page || 1 }} {{ formatTimestamp(compact ? src.local_start || 0 : labelTime) }}
      </span>
    </a>
  </div>
</template>
