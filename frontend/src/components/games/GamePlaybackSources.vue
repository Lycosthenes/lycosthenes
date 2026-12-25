<script setup lang="ts">
import { computed } from 'vue'
import { Play } from 'lucide-vue-next'
import type { GameAppearance } from '../../api/client'
import { makeSourceHref, orderSourcesByPref, type PlaybackSource } from '../../composables/games/gameTimeline'
import { getBiliLinkTarget, isMobileDevice } from '../../utils/biliLink'
import { formatTimestamp } from '../../utils/format'
import type { ExactWatchProgress, SourcePreference } from '../../utils/watchHistory'

const props = defineProps<{
  appearance: GameAppearance
  preferredSource: SourcePreference
  exact?: ExactWatchProgress | null
  compact?: boolean
}>()
const emit = defineEmits<{ play: [appearance: GameAppearance, source: PlaybackSource] }>()
const isMobile = isMobileDevice()
const biliTarget = getBiliLinkTarget()
const links = computed(() =>
  orderSourcesByPref(props.appearance.sources, props.preferredSource).map((source) => {
    const exact = props.exact?.bvid === source.bvid ? props.exact : null
    return {
      source,
      href: makeSourceHref(source, exact ? { overrideStartSec: exact.sec } : undefined),
      labelTime: !props.compact && exact ? exact.sec : source.local_start || 0,
    }
  })
)

function sourceEditionLabel(src: PlaybackSource): string {
  if (src.source_type === 'official') return '官方回放'
  if (src.variant === 'danmaku') return '弹幕版'
  return '纯净版'
}

function sourceDisplayName(src: PlaybackSource): string {
  const name = (src.owner_name || '').trim()
  if (name) return name
  return sourceEditionLabel(src)
}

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
      v-for="({ source: src, href, labelTime }, index) in links"
      :key="`${src.bvid}-${src.page}-${src.local_start}`"
      :href="href"
      :target="biliTarget"
      rel="noopener noreferrer"
      referrerpolicy="no-referrer"
      @click="emit('play', appearance, src)"
      class="text-xs font-semibold inline-flex items-center transition border"
      :class="[
        compact ? 'rounded-md gap-1' : 'rounded-lg gap-1.5',
        compact ? (isMobile ? 'px-2.5 py-1.5' : 'px-2 py-1') : (isMobile ? 'px-3 py-2' : 'px-2.5 py-1.5'),
        sourceButtonClass(src, index === 0),
      ]"
      :title="`${sourceDisplayName(src)} · ${sourceEditionLabel(src)} · ${src.bvid} P${src.page || 1} ${formatTimestamp(src.local_start || 0)}`"
    >
      <Play class="w-3 h-3 fill-current shrink-0" />
      <span>{{ sourceDisplayName(src) }}</span>
      <span class="font-mono opacity-90" :class="compact ? 'text-[10.5px]' : 'text-[11px]'">
        P{{ src.page || 1 }} {{ formatTimestamp(labelTime) }}
      </span>
      <span v-if="isMobile && !compact" class="px-1 py-0.5 rounded bg-black/25 text-[9px] leading-none font-bold">
        App
      </span>
    </a>
  </div>
</template>
