<script setup lang="ts">
import { ref } from 'vue'
import { ChevronDown, Play } from 'lucide-vue-next'
import type { GameAppearance } from '../../api/client'
import type { PlaybackSource } from '../../composables/games/gameTimeline'
import { usePlaybackLinks } from '../../composables/games/usePlaybackLinks'
import { getBiliLinkTarget } from '../../utils/biliLink'
import { formatTimestamp } from '../../utils/format'
import type { ExactWatchProgress } from '../../utils/watchHistory'

const props = defineProps<{ appearance: GameAppearance; exact?: ExactWatchProgress | null }>()
const emit = defineEmits<{ play: [appearance: GameAppearance, source: PlaybackSource] }>()
const links = usePlaybackLinks(props)
const target = getBiliLinkTarget()
const expanded = ref(false)
</script>

<template>
  <div class="flex flex-wrap items-center gap-x-2 gap-y-1 text-[13px]">
    <a
      v-if="links.length"
      :href="links[0].href"
      :target="target"
      :title="links[0].title"
      rel="noopener noreferrer"
      class="inline-flex min-h-11 items-center justify-center gap-1.5 rounded-xl border border-emerald-400/25 bg-emerald-400/15 px-3 text-sm font-semibold text-emerald-300 active:bg-emerald-400/25"
      @click="emit('play', appearance, links[0].source)"
    >
      <Play class="size-4 fill-current" />
      {{ links[0].source.source_type === 'official' ? '播放官方' : '播放' + links[0].edition }}
    </a>
    <span v-else class="text-slate-500">暂无可用片源</span>
    <button
      v-if="links.length > 1"
      type="button"
      class="inline-flex min-h-11 items-center gap-1 px-1 text-slate-300"
      :aria-expanded="expanded"
      @click="expanded = !expanded"
    >
      其他片源 <ChevronDown class="size-4" :class="{ 'rotate-180': expanded }" />
    </button>
  </div>
  <div v-if="expanded && links.length > 1" class="col-span-full row-start-2 mt-2 divide-y divide-white/5 rounded-xl bg-white/5 px-3">
    <a
      v-for="{ source, href, label, edition, title, labelTime } in links.slice(1)"
      :key="[source.bvid, source.page, source.local_start, source.variant].join('-')"
      :href="href"
      :target="target"
      rel="noopener noreferrer"
      :title="title"
      class="flex min-h-12 items-center gap-2 text-[13px]"
      @click="emit('play', appearance, source)"
    >
      <Play class="size-3.5 shrink-0 fill-current" :class="source.variant === 'danmaku' ? 'text-amber-300' : 'text-sky-300'" />
      <span class="truncate">{{ label }}</span>
      <span v-if="label !== edition" class="shrink-0 text-slate-400">{{ edition }}</span>
      <span class="ml-auto shrink-0 text-xs tabular-nums text-slate-300">P{{ source.page || 1 }} · {{ formatTimestamp(labelTime) }}</span>
    </a>
  </div>
</template>
