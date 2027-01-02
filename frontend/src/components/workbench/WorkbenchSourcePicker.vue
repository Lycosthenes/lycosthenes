<script setup lang="ts">
import { computed } from 'vue'
import { Check, ChevronDown } from 'lucide-vue-next'
import type { TimelineShotsPayload, VideoItem } from '../../api/client'

const props = defineProps<{
  open: boolean
  video: VideoItem
  videos: VideoItem[]
  slotLabels: Map<string, string>
  officialCount: number
  timeline: TimelineShotsPayload | null
  canToggleMerged: boolean
  singleOfficialOnly: boolean
}>()
const emit = defineEmits<{ toggle: []; select: [video: VideoItem]; 'toggle-merged': [] }>()
const merged = computed(() => (props.timeline?.merged_sources?.length ?? 0) > 1)

function formatSourceShortName(sv: VideoItem): string {
  if (sv.source_type === 'official') {
    if (props.officialCount > 1) {
      const slot = props.slotLabels.get(sv.bvid)
      if (slot) return `官方 · ${slot}`
    }
    return '官方'
  }
  return sv.owner_name || '第三方录播'
}
</script>

<template>
  <button
    @click.stop="emit('toggle')"
    :aria-expanded="open"
    class="px-2.5 py-1.5 rounded-lg border text-xs font-medium inline-flex items-center gap-1.5 transition cursor-pointer whitespace-nowrap"
    :class="
      open
        ? 'bg-sky-500/20 border-sky-500 text-white'
        : 'bg-slate-950 border-slate-700 hover:border-sky-500 text-slate-100'
    "
    :title="`当前源：${video.title}（共 ${videos.length} 个源）`"
  >
    <span
      class="w-1.5 h-1.5 rounded-full shrink-0"
      :class="video.source_type === 'official' ? 'bg-emerald-400' : video.variant === 'clean' ? 'bg-cyan-400' : 'bg-amber-400'"
    />
    <span class="max-w-[128px] truncate">
      {{
        merged
          ? `官方串联 (${timeline?.merged_sources?.length}场)`
          : formatSourceShortName(video)
      }}
    </span>
    <span
      v-if="video.source_type !== 'official'"
      class="text-[10px] px-1 py-0 rounded border leading-tight"
      :class="
        video.variant === 'clean'
          ? 'border-cyan-500/40 text-cyan-300 bg-cyan-500/10'
          : 'border-amber-500/40 text-amber-300 bg-amber-500/10'
      "
    >
      {{ video.variant === 'clean' ? '纯净' : '弹幕' }}
    </span>
    <span class="font-mono text-[11px] text-slate-400">
      {{ merged ? timeline?.parts.length || 1 : video.parts_count || video.parts?.length || timeline?.parts.length || 1 }}P
    </span>
    <span
      v-if="videos.length > 1"
      class="px-1 rounded bg-slate-800 text-[10px] font-mono text-sky-300"
    >
      {{ videos.length }}源
    </span>
    <ChevronDown
      class="w-3.5 h-3.5 text-slate-400 transition-transform"
      :class="open ? 'rotate-180 text-sky-300' : ''"
    />
  </button>

  <div
    v-if="open"
    class="absolute right-0 top-full mt-1.5 z-50 w-76 max-h-80 overflow-y-auto rounded-xl bg-slate-900/98 backdrop-blur-md border border-slate-700 shadow-2xl p-1.5 space-y-1"
  >
    <div
      v-if="canToggleMerged"
      class="px-2.5 py-1.5 rounded-lg bg-emerald-950/50 border border-emerald-500/30 flex items-center justify-between gap-2 text-[11px]"
    >
      <span class="text-emerald-200 truncate">
        {{ singleOfficialOnly ? '当前仅看单个官方 BV' : `已自动串联全部 ${officialCount} 场官方回放` }}
      </span>
      <button
        @click.stop="emit('toggle-merged')"
        class="px-1.5 py-0.5 rounded bg-emerald-500/20 hover:bg-emerald-500/35 text-emerald-200 font-medium shrink-0 cursor-pointer"
      >
        {{ singleOfficialOnly ? '恢复串联' : '仅看单场' }}
      </button>
    </div>
    <button
      v-for="sv in videos"
      :key="sv.bvid"
      :aria-pressed="sv.bvid === video.bvid"
      @click="emit('select', sv)"
      class="w-full text-left px-2.5 py-2 rounded-lg border transition cursor-pointer flex items-center justify-between gap-2"
      :class="
        sv.bvid === video.bvid
          ? 'bg-sky-500/20 border-sky-500/70 text-white'
          : 'bg-slate-950/70 border-slate-800/80 hover:border-slate-600 text-slate-200'
      "
      :title="sv.title"
    >
      <div class="min-w-0 flex-1 space-y-0.5">
        <div class="flex items-center gap-1.5 min-w-0">
          <span
            class="w-1.5 h-1.5 rounded-full shrink-0"
            :class="sv.source_type === 'official' ? 'bg-emerald-400' : sv.variant === 'clean' ? 'bg-cyan-400' : 'bg-amber-400'"
          />
          <span class="text-xs font-medium truncate">{{ formatSourceShortName(sv) }}</span>
          <span
            v-if="sv.source_type !== 'official'"
            class="text-[10px] px-1 py-0 rounded border shrink-0"
            :class="
              sv.variant === 'clean'
                ? 'border-cyan-500/40 text-cyan-300 bg-cyan-500/10'
                : 'border-amber-500/40 text-amber-300 bg-amber-500/10'
            "
          >
            {{ sv.variant === 'clean' ? '纯净' : '弹幕' }}
          </span>
          <span class="font-mono text-[11px] text-slate-400 shrink-0">
            {{ sv.parts_count || sv.parts?.length || 1 }}P
          </span>
          <span v-if="sv.offset_sec !== 0" class="text-[10px] font-mono text-sky-300 shrink-0">
            {{ sv.offset_sec > 0 ? `+${sv.offset_sec}s` : `${sv.offset_sec}s` }}
          </span>
        </div>
        <div class="text-[11px] text-slate-400 truncate">{{ sv.title }}</div>
      </div>
      <Check v-if="sv.bvid === video.bvid" class="w-3.5 h-3.5 text-sky-400 shrink-0" />
    </button>
  </div>
</template>
