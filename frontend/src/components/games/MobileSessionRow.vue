<script setup lang="ts">
import { computed, ref } from 'vue'
import { Check, Ellipsis, Flag, List, ListChecks } from 'lucide-vue-next'
import type { GameAppearance } from '../../api/client'
import type { PlaybackSource, SessionTimelineNode } from '../../composables/games/gameTimeline'
import type { ExactWatchProgress } from '../../utils/watchHistory'
import { formatHours, formatTimestamp } from '../../utils/format'
import AppearanceFeedbackPanel from './AppearanceFeedbackPanel.vue'
import GameActionSheet from './GameActionSheet.vue'
import MobileSessionPlayback from './MobileSessionPlayback.vue'

const props = defineProps<{
  gameId: number
  node: SessionTimelineNode
  showYear: boolean
  watched: boolean
  watchedUuidSet: Set<string>
  lastUuid?: string
  exact: ExactWatchProgress | null
}>()
const emit = defineEmits<{
  play: [appearance: GameAppearance, source: PlaybackSource]
  'toggle-watched': [node: SessionTimelineNode]
  'mark-earlier': [node: SessionTimelineNode]
}>()
const showSegments = ref(false)
const menu = ref<'actions' | 'feedback' | null>(null)
const single = computed(() => props.node.segments.length === 1 ? props.node.segments[0] : null)
const last = computed(() => props.node.segments.some(s => s.segment_uuid === props.lastUuid))
const feedbackCount = computed(() => props.node.segments.reduce((sum, seg) =>
  sum + (seg.feedbacks || []).filter(f => f.status !== 'resolved').length, 0))
const dateLabel = computed(() => {
  const date = props.node.stream_date
  const match = /^(\d{4})-(\d\d)-(\d\d)/.exec(date)
  if (!match) return date || '日期未知'
  return (props.showYear ? match[1] + ' 年 ' : '') + Number(match[2]) + ' 月 ' + Number(match[3]) + ' 日'
})

function segmentLabel(segment: GameAppearance) {
  return [
    segment.game_id !== props.gameId && segment.game_name,
    segment.sub_tag && '#' + segment.sub_tag,
    segment.note,
  ].filter(Boolean).join(' · ')
}

function play(appearance: GameAppearance, source: PlaybackSource) {
  emit('play', appearance, source)
}
</script>

<template>
  <article
    :data-node-key="node.key"
    class="session-row border-b border-slate-700/55 pb-3.5 pt-4"
    :class="{ 'text-sky-100': last }"
  >
    <div class="flex items-center justify-between gap-2">
      <div class="flex flex-wrap items-baseline gap-x-2">
        <h3 class="text-[17px] font-semibold leading-6">{{ dateLabel }}</h3>
        <span class="text-[13px] text-slate-400">#{{ node.epNo }}</span>
        <span v-if="last" class="text-xs text-sky-300">{{ watched ? '上次观看' : '在看' }}</span>
        <span v-if="node.segments.some(s => s.is_ai)" class="text-[11px] text-violet-300">AI</span>
      </div>
      <span class="shrink-0 text-[13px] text-slate-400">{{ formatHours(node.totalDuration) }}</span>
    </div>
    <div class="mb-2.5 mt-1 flex flex-wrap items-center gap-x-2 text-[13px] leading-5 text-slate-300">
      <template v-if="single">
        <span v-if="segmentLabel(single)" class="[overflow-wrap:anywhere]">{{ segmentLabel(single) }} ·</span>
        <span class="tabular-nums">{{ formatTimestamp(single.start_time) }} 起</span>
      </template>
      <span v-else>同场 {{ node.segments.length }} 段</span>
      <span v-if="last && exact" class="text-emerald-300">已播至 P{{ exact.page }} {{ formatTimestamp(exact.sec) }}</span>
      <button v-if="feedbackCount" type="button" class="text-amber-300" @click="menu = 'feedback'">{{ feedbackCount }} 条纠错</button>
    </div>
    <div class="grid grid-cols-[minmax(0,1fr)_auto] items-start gap-x-1">
      <MobileSessionPlayback
        v-if="single"
        :appearance="single"
        :exact="last ? exact : null"
        @play="play"
      />
      <button
        v-else
        type="button"
        class="inline-flex min-h-11 justify-self-start items-center gap-1.5 rounded-xl border border-emerald-400/25 bg-emerald-400/15 px-3 text-sm font-semibold text-emerald-300"
        :aria-expanded="showSegments"
        @click="showSegments = !showSegments"
      >
        <List class="size-4" />{{ showSegments ? '收起分段' : '选择分段' }}
      </button>
      <div class="col-start-2 row-start-1 -mr-2 flex items-center">
        <button
          type="button"
          class="min-h-11 min-w-11 text-[13px]"
          :class="watched ? 'text-emerald-300' : 'text-slate-400'"
          :aria-pressed="watched"
          :aria-label="watched ? '取消已看' : '标为已看'"
          @click="emit('toggle-watched', node)"
        >{{ watched ? '已看' : '未看' }}</button>
        <button type="button" :aria-label="'第 ' + node.epNo + ' 场更多操作'" class="grid size-11 place-items-center text-slate-300" @click="menu = 'actions'">
          <Ellipsis class="size-5" />
        </button>
      </div>
    </div>
    <div v-if="!single && showSegments" class="mt-3 divide-y divide-white/10 rounded-xl bg-slate-900 px-3">
      <div v-for="(segment, index) in node.segments" :key="segment.segment_uuid" class="space-y-2 py-3 text-[13px]">
        <div class="flex flex-wrap items-center gap-x-2">
          <strong>第 {{ index + 1 }} 段</strong>
          <span class="tabular-nums text-slate-300">{{ formatTimestamp(segment.start_time) }} – {{ formatTimestamp(segment.end_time) }}</span>
          <span v-if="watchedUuidSet.has(segment.segment_uuid)" class="text-emerald-300">已看</span>
          <span v-else-if="segment.segment_uuid === lastUuid" class="text-sky-300">在看</span>
        </div>
        <p v-if="segmentLabel(segment)" class="text-slate-400 [overflow-wrap:anywhere]">{{ segmentLabel(segment) }}</p>
        <MobileSessionPlayback :appearance="segment" :exact="segment.segment_uuid === lastUuid ? exact : null" @play="play" />
      </div>
    </div>
    <GameActionSheet v-if="menu" :title="'#' + node.epNo + ' · ' + node.stream_date" @close="menu = null">
      <div v-if="menu === 'actions'" class="divide-y divide-white/10 text-sm">
        <button type="button" class="flex min-h-12 w-full items-center gap-3" @click="menu = null; emit('toggle-watched', node)">
          <Check class="size-5 text-emerald-300" />{{ watched ? '取消已看' : '标为已看' }}
        </button>
        <button type="button" class="flex min-h-12 w-full items-center gap-3" @click="menu = null; emit('mark-earlier', node)">
          <ListChecks class="size-5 text-emerald-300" />已看至此 <span class="text-xs text-slate-400">第 1 – {{ node.epNo }} 场</span>
        </button>
        <button type="button" class="flex min-h-12 w-full items-center gap-3" @click="menu = 'feedback'">
          <Flag class="size-5 text-amber-300" />纠错与反馈
        </button>
      </div>
      <template v-else>
        <div v-for="(segment, index) in node.segments" :key="segment.segment_uuid" class="mb-4 text-sm">
          <div class="mb-2">第 {{ index + 1 }} 段 · {{ formatTimestamp(segment.start_time) }} – {{ formatTimestamp(segment.end_time) }}</div>
          <AppearanceFeedbackPanel :appearance="segment" :initially-open="!!single" />
        </div>
      </template>
    </GameActionSheet>
  </article>
</template>

<style scoped>
.session-row {
  scroll-margin-block: 120px;
}
</style>
