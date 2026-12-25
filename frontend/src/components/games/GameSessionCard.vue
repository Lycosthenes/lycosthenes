<script setup lang="ts">
import { computed } from 'vue'
import { Check, Flag, Sparkles } from 'lucide-vue-next'
import type { GameAppearance } from '../../api/client'
import { workbenchRouteForNode, type PlaybackSource, type SessionTimelineNode } from '../../composables/games/gameTimeline'
import { isMobileDevice } from '../../utils/biliLink'
import { formatHours, formatTimestamp } from '../../utils/format'
import type { ExactWatchProgress, SourcePreference } from '../../utils/watchHistory'
import AppearanceFeedbackPanel from './AppearanceFeedbackPanel.vue'
import GamePlaybackSources from './GamePlaybackSources.vue'

const props = defineProps<{
  gameId: number
  node: SessionTimelineNode
  showDate: boolean
  flashing: boolean
  watched: boolean
  watchedUuidSet: Set<string>
  lastUuid?: string
  effectiveExact: ExactWatchProgress | null
  preferredSource: SourcePreference
  feedbackOpen: boolean
}>()

const emit = defineEmits<{
  'toggle-watched': [node: SessionTimelineNode]
  'mark-earlier': [node: SessionTimelineNode]
  'toggle-feedback': [key: string]
  play: [appearance: GameAppearance, source: PlaybackSource]
}>()

const isMobile = isMobileDevice()
const isAnchor = computed(() => Boolean(
  props.lastUuid && props.node.segments.some((seg) => seg.segment_uuid === props.lastUuid)
))
const watchState = computed(() => props.watched ? 'watched' : isAnchor.value ? 'watching' : 'unwatched')
const hasAnyFeedback = computed(() => props.node.segments.some((seg) => seg.feedbacks?.length))
const openFeedbackCount = computed(() =>
  props.node.segments.reduce(
    (sum, seg) => sum + (seg.feedbacks || []).filter((f) => f.status !== 'resolved').length,
    0
  )
)

function onPlaySource(appearance: GameAppearance, source: PlaybackSource) {
  emit('play', appearance, source)
}
</script>

<template>
  <div
    class="grid items-stretch"
    :class="isMobile ? 'grid-cols-[18px_minmax(0,1fr)] gap-x-2' : 'grid-cols-[72px_24px_minmax(0,1fr)] gap-x-2'"
  >
    <!-- 桌面左侧日期刻度 -->
    <div v-if="!isMobile" class="text-right pt-3 pr-1 font-mono select-none">
      <div
        class="text-xs font-bold leading-tight"
        :class="
          isAnchor
            ? 'text-sky-300'
            : watchState === 'watched'
              ? 'text-slate-400'
              : 'text-slate-100'
        "
      >
        {{ node.stream_date.slice(5) }}
      </div>
      <div class="text-[10px] text-slate-500 mt-0.5">
        #{{ node.epNo }} · {{ formatHours(node.totalDuration) }}
      </div>
    </div>

    <!-- 纵向霓虹发光轨 -->
    <div class="relative flex flex-col items-center">
      <div
        class="absolute top-0 bottom-0 w-[2px]"
        :class="
          isAnchor
            ? 'bg-gradient-to-b from-sky-400 to-slate-700/60'
            : watchState === 'watched'
              ? 'bg-gradient-to-b from-emerald-500 to-sky-500 shadow-[0_0_8px_rgba(16,185,129,0.45)]'
              : 'bg-slate-700/50'
        "
      />
      <span
        class="relative z-10 rounded-full border-2 transition-all"
        :class="
          isAnchor
            ? 'mt-2.5 w-3.5 h-3.5 bg-sky-400 border-sky-100 timeline-node-ping'
            : watchState === 'watched'
              ? 'mt-3 w-2.5 h-2.5 bg-emerald-400 border-emerald-200 shadow-[0_0_9px_rgba(52,211,153,0.65)]'
              : 'mt-3 w-2.5 h-2.5 bg-slate-900 border-slate-500'
        "
      />
    </div>

    <!-- 右侧紧凑场次卡片 -->
    <article
      :data-node-key="node.key"
      class="my-1 mb-2.5 p-3 rounded-xl border transition-all space-y-2"
      :class="[
        isAnchor
          ? 'bg-gradient-to-br from-sky-500/15 via-slate-950/90 to-slate-950/95 border-sky-400/60 shadow-[0_4px_20px_rgba(14,165,233,0.16)]'
          : watchState === 'watched'
            ? 'bg-slate-950/55 border-emerald-500/20 hover:border-slate-700'
            : 'bg-slate-950/85 border-slate-800 hover:border-slate-700/90',
        flashing ? 'timeline-flash-hit' : '',
      ]"
    >
      <!-- 卡片头：期号/日期/时间段/徽标 + 策略 2 状态切换 & 纠错图标 -->
      <div class="flex flex-wrap items-center justify-between gap-1.5">
        <div class="flex flex-wrap items-center gap-1.5 min-w-0">
          <span
            v-if="isMobile || showDate"
            class="font-mono text-[11px] font-bold px-1.5 py-0.5 rounded bg-slate-800/90"
            :class="isAnchor ? 'text-sky-300' : 'text-slate-400'"
          >
            #{{ node.epNo }}
          </span>
          <span
            v-if="isMobile || showDate"
            class="font-mono text-xs font-bold"
            :class="watchState === 'watched' && !isAnchor ? 'text-slate-400' : 'text-slate-100'"
          >
            {{ node.stream_date }}
          </span>

          <template v-if="node.segments.length === 1">
            <span class="text-xs font-mono text-sky-400/95">
              {{ formatTimestamp(node.segments[0].start_time) }} ~ {{ formatTimestamp(node.segments[0].end_time) }}
            </span>
            <span class="text-[11px] font-mono text-slate-400">
              ({{ formatHours(node.totalDuration) }})
            </span>
          </template>
          <span
            v-else
            class="px-1.5 py-0.5 rounded text-[10.5px] font-semibold bg-sky-500/15 text-sky-300 border border-sky-400/30"
          >
            同场 {{ node.segments.length }} 段 · 共 {{ formatHours(node.totalDuration) }}
          </span>

          <span
            v-if="isAnchor"
            class="px-1.5 py-0.5 rounded text-[10px] font-bold bg-sky-500/25 text-sky-100 border border-sky-400/50"
          >
            {{ watchState === 'watched' ? '上次观看' : '▶ 在看' }}
          </span>

          <span
            v-if="node.segments.length === 1 && node.segments[0].game_id !== gameId"
            class="px-1.5 py-0.5 rounded text-[10.5px] bg-emerald-500/20 text-emerald-300 border border-emerald-500/35 font-medium"
          >
            ↳ {{ node.segments[0].game_name }}
          </span>

          <span
            v-if="node.segments.length === 1 && node.segments[0].sub_tag"
            class="px-1.5 py-0.5 rounded text-[10.5px] bg-indigo-500/20 text-indigo-200 border border-indigo-500/35 font-medium"
          >
            #{{ node.segments[0].sub_tag }}
          </span>

          <span
            v-if="node.segments.some((s) => s.is_ai)"
            class="px-1.5 py-0.5 rounded text-[10px] bg-violet-500/20 text-violet-200 border border-violet-400/40 font-medium inline-flex items-center gap-0.5"
            title="含 AI 自动识别片段"
          >
            <Sparkles class="w-2.5 h-2.5" /> AI
          </span>

          <span
            v-if="node.segments.some((s) => !s.has_official && s.has_third_party) && node.stream_date && node.stream_date < '2021-09-02'"
            class="px-1.5 py-0.5 rounded text-[10px] bg-slate-800/80 text-slate-300 border border-slate-600/40"
            title="早期历史录播归档（官方回放始于 2021-09-02）"
          >
            历史归档
          </span>
          <span
            v-else-if="node.segments.some((s) => !s.has_official && s.has_third_party)"
            class="px-1.5 py-0.5 rounded text-[10px] bg-amber-500/15 text-amber-300 border border-amber-500/30"
          >
            无官方
          </span>

          <span
            v-if="node.segments.length === 1 && node.segments[0].note"
            class="text-xs text-amber-300"
          >
            · {{ node.segments[0].note }}
          </span>
        </div>

        <!-- 卡片右上角轻量工具（已看 / 已看至此 / 纠错 / 桌面时间轴） -->
        <div class="flex items-center gap-1 shrink-0">
          <button
            type="button"
            @click="emit('toggle-watched', node)"
            class="px-2 rounded-md text-[11px] inline-flex items-center gap-1 transition cursor-pointer border"
            :class="[
              isMobile ? 'h-7' : 'h-6',
              watchState === 'watched'
                ? 'bg-emerald-500/15 border-emerald-500/35 text-emerald-300 font-semibold'
                : watchState === 'watching'
                  ? 'bg-sky-500/15 border-sky-400/40 text-sky-200 font-medium hover:bg-emerald-500/20 hover:text-emerald-200'
                  : 'border-transparent text-slate-400 hover:text-slate-100 hover:bg-slate-800/80 hover:border-slate-700',
            ]"
            :title="
              watchState === 'watched'
                ? '点击取消已看标记'
                : '点击手动标记本场已看'
            "
          >
            <Check v-if="watchState === 'watched'" class="w-3 h-3" />
            <span>
              {{
                watchState === 'watched'
                  ? '已看'
                  : watchState === 'watching'
                    ? '标为已看'
                    : '未看'
              }}
            </span>
          </button>

          <button
            type="button"
            @click="emit('mark-earlier', node)"
            class="px-1.5 rounded-md text-[11px] text-slate-500 hover:text-sky-200 hover:bg-slate-800/80 transition cursor-pointer"
            :class="isMobile ? 'h-7' : 'h-6'"
            :title="`将 #1 ~ #${node.epNo} 全部标为已看（补档一键追进度）`"
          >
            已看至此
          </button>

          <button
            type="button"
            @click="emit('toggle-feedback', node.key)"
            class="px-1.5 rounded-md text-[11px] inline-flex items-center gap-0.5 transition cursor-pointer border"
            :class="[
              isMobile ? 'h-7' : 'h-6',
              openFeedbackCount > 0
                ? 'bg-amber-500/15 border-amber-500/35 text-amber-200 font-semibold'
                : 'border-transparent text-slate-500 hover:text-amber-200 hover:bg-slate-800/80',
            ]"
            title="纠错 / 反馈"
          >
            <Flag class="w-3 h-3" />
            <span v-if="openFeedbackCount > 0">{{ openFeedbackCount }}</span>
          </button>

          <RouterLink
            v-if="node.segments[0]?.primary_bvid && !isMobile"
            :to="workbenchRouteForNode(node)"
            class="hidden md:inline-flex items-center h-6 px-1.5 rounded-md text-[11px] text-slate-500 hover:text-sky-400 hover:bg-slate-800/70 transition"
            :title="openFeedbackCount > 0 ? '带着纠错上下文直达工作台对应片段' : '直达工作台对应片段'"
          >
            时间轴 →
          </RouterLink>
        </div>
      </div>

      <GamePlaybackSources
        v-if="node.segments.length === 1"
        :appearance="node.segments[0]"
        :preferred-source="preferredSource"
        :exact="isAnchor ? effectiveExact : null"
        @play="onPlaySource"
      />

      <!-- 同场多段场次：树状紧凑子段条 -->
      <div v-else class="space-y-1.5 pl-2 border-l-2 border-sky-500/30">
        <div
          v-for="(seg, segIdx) in node.segments"
          :key="seg.segment_uuid"
          class="p-2 rounded-lg border space-y-1.5"
          :class="
            lastUuid === seg.segment_uuid
              ? 'bg-sky-500/10 border-sky-400/50'
              : 'bg-slate-900/60 border-slate-800/80'
          "
        >
          <div class="flex flex-wrap items-center gap-1.5 text-[11.5px]">
            <span class="font-bold text-slate-400">段{{ segIdx + 1 }}</span>
            <span class="font-mono text-sky-400">
              {{ formatTimestamp(seg.start_time) }} ~ {{ formatTimestamp(seg.end_time) }}
            </span>
            <span class="font-mono text-slate-500">
              ({{ formatHours(seg.end_time - seg.start_time) }})
            </span>
            <span
              v-if="seg.game_id !== gameId"
              class="px-1.5 py-0.5 rounded text-[10px] bg-emerald-500/20 text-emerald-300 border border-emerald-500/30"
            >
              ↳ {{ seg.game_name }}
            </span>
            <span
              v-if="seg.sub_tag"
              class="px-1.5 py-0.5 rounded text-[10px] bg-indigo-500/20 text-indigo-200 border border-indigo-500/30"
            >
              #{{ seg.sub_tag }}
            </span>
            <span
              v-if="lastUuid === seg.segment_uuid"
              class="px-1.5 py-0.5 rounded text-[10px] font-bold bg-sky-500/25 text-sky-100 border border-sky-400/45"
            >
              {{ watchedUuidSet.has(seg.segment_uuid) ? '上次' : '▶ 在看' }}
            </span>
            <span v-else-if="watchedUuidSet.has(seg.segment_uuid)" class="text-[10.5px] text-emerald-400">
              ✓ 已看
            </span>
            <span v-if="seg.note" class="text-amber-300">· {{ seg.note }}</span>
          </div>

          <GamePlaybackSources
            compact
            :appearance="seg"
            :preferred-source="preferredSource"
            :exact="lastUuid === seg.segment_uuid ? effectiveExact : null"
            @play="onPlaySource"
          />
        </div>
      </div>

      <!-- 精准断点进度条（桌面油猴桥接或跨端导入时出现；手机端不提油猴） -->
      <div
        v-if="isAnchor && effectiveExact"
        class="flex items-center gap-2 px-2.5 py-1 rounded-lg bg-emerald-500/10 border border-emerald-500/25 text-[11px] text-emerald-300"
      >
        <span>断点 P{{ effectiveExact.page }} {{ formatTimestamp(effectiveExact.sec) }}</span>
        <div class="flex-1 h-1 rounded-full bg-slate-800 overflow-hidden">
          <div class="h-full rounded-full bg-gradient-to-r from-sky-400 to-emerald-400" :style="{ width: `${effectiveExact.pct}%` }" />
        </div>
        <span class="font-mono">{{ effectiveExact.pct }}%</span>
      </div>

      <!-- 观众纠错面板：仅当该场已有反馈，或用户主动点开 🚩 时才挂载，彻底消除 0 反馈噪音 -->
      <template v-if="hasAnyFeedback || feedbackOpen">
        <AppearanceFeedbackPanel
          v-for="seg in node.segments"
          :key="'fb-' + seg.segment_uuid"
          :appearance="seg"
        />
      </template>
    </article>
  </div>
</template>

<style scoped>
@keyframes timelineNodePing {
  0% {
    box-shadow: 0 0 0 0 rgba(56, 189, 248, 0.8), 0 0 12px rgba(56, 189, 248, 0.8);
  }
  75% {
    box-shadow: 0 0 0 8px rgba(56, 189, 248, 0), 0 0 12px rgba(56, 189, 248, 0.8);
  }
  100% {
    box-shadow: 0 0 0 0 rgba(56, 189, 248, 0), 0 0 12px rgba(56, 189, 248, 0.8);
  }
}

.timeline-node-ping {
  animation: timelineNodePing 2s infinite;
}

@keyframes timelineFlashHit {
  0% {
    box-shadow: 0 0 0 0 rgba(56, 189, 248, 0.85);
  }
  70% {
    box-shadow: 0 0 0 10px rgba(56, 189, 248, 0);
  }
  100% {
    box-shadow: 0 0 0 0 rgba(56, 189, 248, 0);
  }
}

.timeline-flash-hit {
  animation: timelineFlashHit 1.05s ease-out 2;
  border-color: rgb(56 189 248) !important;
}
</style>
