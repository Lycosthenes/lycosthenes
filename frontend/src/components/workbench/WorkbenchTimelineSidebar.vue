<script setup lang="ts">
import {
  Bot,
  Check,
  CheckCheck,
  Copy,
  Crosshair,
  ExternalLink,
  Loader2,
  Lock,
  MessageSquareWarning,
  ThumbsDown,
  ThumbsUp,
  Wand2,
  X,
} from 'lucide-vue-next'
import type {
  AIAnalysisJob,
  AIDraftSegment,
  PublicFeedbackItem,
  SegmentItem,
  TimelineShotsPayload,
  VideoItem,
} from '../../api/client'
import {
  confidenceBadgeClass,
  feedbackCategoryLabel,
  mapStreamTsToTimelineVideo,
  shortSlotLabel,
} from '../../composables/workbench/timelineComposer'
import type { MappedVideoPosition, UnifiedTimelineItem } from '../../composables/workbench/types'
import { buildBiliVideoLink, getBiliLinkTarget } from '../../utils/biliLink'
import { formatTimestamp } from '../../utils/format'

const biliTarget = getBiliLinkTarget()

const props = defineProps<{
  sidebarWidthClass: string
  cardPadding: 'normal' | 'compact'
  unifiedItems: UnifiedTimelineItem[]
  effectiveCount: number
  copiedTimeline: boolean
  aiJob: AIAnalysisJob | null
  isAdminMode: boolean
  pendingAIDraftsCount: number
  highConfPendingDraftsCount: number
  adoptingAI: boolean
  isAIRunning: boolean
  activeFeedbackContext: PublicFeedbackItem | null
  activeFeedbackTargetItem: UnifiedTimelineItem | null
  focusedFeedbackId: number | null
  resolveFeedbackNote: string
  resolvingFeedbackId: number | null
  openSessionFeedbacks: PublicFeedbackItem[]
  sessionFeedbacks: PublicFeedbackItem[]
  hiddenCompetingCount: number
  showAllVersions: boolean
  lockedItem: UnifiedTimelineItem | null
  selectedItemKey: string | null
  hoveredItemKey: string | null
  video: VideoItem | null
  timeline: TimelineShotsPayload | null
  isCompositeOfficial: boolean
}>()

const emit = defineEmits<{
  (e: 'copy-timeline'): void
  (e: 'adopt-ai', payload: { draftIds?: string[]; minConfidence?: number }): void
  (e: 'trigger-ai'): void
  (e: 'update:focusedFeedbackId', val: number | null): void
  (e: 'update:resolveFeedbackNote', val: string): void
  (e: 'resolve-feedback', fb: PublicFeedbackItem): void
  (e: 'focus-feedback', fb: PublicFeedbackItem): void
  (e: 'update:showAllVersions', val: boolean): void
  (e: 'clear-focus'): void
  (
    e: 'select-item',
    payload: {
      item: UnifiedTimelineItem
      opts?: { toggle?: boolean; scrollSprites?: boolean; scrollSidebar?: boolean; targetEnd?: boolean }
    }
  ): void
  (e: 'hover-item', key: string | null): void
  (e: 'load-editor', item: UnifiedTimelineItem): void
  (e: 'load-feedback-editor', payload: { item: UnifiedTimelineItem; feedback: PublicFeedbackItem }): void
  (e: 'open-feedback', item: UnifiedTimelineItem): void
  (e: 'open-return', item: UnifiedTimelineItem): void
  (e: 'vote', payload: { seg: SegmentItem; dir: 1 | -1 }): void
  (e: 'pick-draft', draft: AIDraftSegment): void
  (e: 'dismiss-draft', draftId: string): void
}>()

function itemSegmentUUID(item: UnifiedTimelineItem): string {
  if (item.origin === 'human' && item.segment) return item.segment.uuid
  if (item.origin === 'ai' && item.draft) return `ai-draft-${item.draft.id}`
  return ''
}

function openFeedbacksForItem(item: UnifiedTimelineItem): PublicFeedbackItem[] {
  const uid = itemSegmentUUID(item)
  if (!uid) return []
  return props.sessionFeedbacks.filter((f) => f.segment_uuid === uid && f.status !== 'resolved')
}

function mapStart(streamTs: number): MappedVideoPosition {
  return mapStreamTsToTimelineVideo(props.timeline, props.video, props.isCompositeOfficial, streamTs)
}
</script>

<template>
  <aside
    class="shrink-0 rounded-2xl bg-slate-900 border border-slate-800 p-3 flex flex-col gap-2 overflow-hidden xl:min-h-0 xl:h-full transition-all"
    :class="sidebarWidthClass"
  >
    <div class="shrink-0 flex items-center justify-between gap-2">
      <div class="flex items-center gap-1.5 min-w-0">
        <h2 class="text-sm font-bold text-slate-100 truncate">共享时间轴 ({{ unifiedItems.length }})</h2>
      </div>
      <button
        @click="emit('copy-timeline')"
        :disabled="effectiveCount === 0"
        class="px-2 py-1 rounded-lg bg-emerald-600/20 border border-emerald-500/40 hover:bg-emerald-600/30 disabled:opacity-40 text-[11px] font-medium text-emerald-300 flex items-center gap-1 shrink-0 cursor-pointer"
        title="自动按当前视频源的偏移量与分P结构生成评论区指路轴"
      >
        <Check v-if="copiedTimeline" class="w-3 h-3" />
        <Copy v-else class="w-3 h-3" />
        {{ copiedTimeline ? '已复制!' : '复制指路轴' }}
      </button>
    </div>

    <div
      v-if="aiJob?.status === 'queued' || aiJob?.status === 'canceled'"
      class="p-2.5 rounded-xl bg-slate-900/60 border border-slate-700 text-xs text-slate-200"
    >
      {{ aiJob.stage || (aiJob.status === 'queued' ? 'AI 分析排队中' : 'AI 分析已取消') }}
    </div>
    <div
      v-else-if="aiJob?.status === 'running'"
      class="p-2.5 rounded-xl bg-violet-950/40 border border-violet-500/35 space-y-1.5"
    >
      <div class="flex items-center justify-between text-xs text-violet-200">
        <span class="inline-flex items-center gap-1.5 truncate">
          <Loader2 class="w-3.5 h-3.5 animate-spin text-violet-400 shrink-0" />
          <span class="truncate">{{ aiJob.stage || '正在自动分段...' }}</span>
        </span>
        <span class="font-mono font-bold shrink-0">{{ aiJob.progress }}%</span>
      </div>
      <div class="h-1.5 rounded-full bg-slate-950 overflow-hidden border border-slate-800">
        <div
          class="h-full bg-gradient-to-r from-violet-500 to-sky-400 transition-all duration-500"
          :style="{ width: `${Math.max(8, aiJob.progress)}%` }"
        />
      </div>
    </div>
    <div
      v-else-if="aiJob && aiJob.status === 'failed'"
      class="p-2.5 rounded-xl bg-rose-950/40 border border-rose-500/35 text-xs text-rose-200"
    >
      自动分段未完成：{{ aiJob.error_msg || '未知错误' }}
    </div>

    <p
      v-if="pendingAIDraftsCount && aiJob?.draft_job_id && aiJob.draft_job_id !== aiJob.id"
      class="text-xs text-slate-400"
    >
      时间轴保留上次成功分析的草稿（任务 #{{ aiJob.draft_job_id }}）
    </p>

    <!-- 管理员对 AI/视觉条目的紧凑批量动作条 -->
    <div
      v-if="isAdminMode && pendingAIDraftsCount > 0"
      class="flex flex-wrap items-center gap-1.5 p-2 rounded-xl bg-slate-950/75 border border-violet-500/25"
    >
      <button
        @click="emit('adopt-ai', {})"
        :disabled="adoptingAI"
        class="px-2.5 py-1 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-[11px] font-semibold text-white inline-flex items-center gap-1 cursor-pointer"
      >
        <Loader2 v-if="adoptingAI" class="w-3 h-3 animate-spin" />
        <CheckCheck v-else class="w-3 h-3" />
        <span>{{ adoptingAI ? '入库中...' : `采纳全部 (${pendingAIDraftsCount})` }}</span>
      </button>
      <button
        v-if="highConfPendingDraftsCount > 0 && highConfPendingDraftsCount < pendingAIDraftsCount"
        @click="emit('adopt-ai', { minConfidence: 75 })"
        :disabled="adoptingAI"
        class="px-2 py-1 rounded-lg bg-sky-600/20 border border-sky-500/40 hover:bg-sky-600/30 text-[11px] text-sky-200 cursor-pointer"
      >
        高置信 ({{ highConfPendingDraftsCount }})
      </button>
      <button
        @click="emit('trigger-ai')"
        :disabled="isAIRunning"
        class="px-2 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 disabled:opacity-50 text-[11px] text-violet-300 inline-flex items-center gap-1 cursor-pointer"
      >
        <Wand2 class="w-3 h-3" />
        <span>AI 重跑</span>
      </button>
    </div>

    <!-- 观众纠错上下文卡片：从后台/游戏详情页带 ?fb= 跳转或选中报错切片时常驻展示，一眼看清报错点 -->
    <div
      v-if="activeFeedbackContext"
      class="p-3 rounded-xl bg-amber-950/55 border border-amber-400/50 shadow-lg space-y-2"
    >
      <div class="flex items-start justify-between gap-2">
        <div class="flex flex-wrap items-center gap-1.5 text-[11px]">
          <MessageSquareWarning class="w-3.5 h-3.5 text-amber-400 shrink-0" />
          <span class="font-bold text-amber-200">观众纠错上下文</span>
          <span class="px-1.5 py-0.5 rounded bg-amber-500/25 border border-amber-400/45 text-amber-100 font-semibold">
            {{ feedbackCategoryLabel(activeFeedbackContext.category) }}
          </span>
          <span
            v-if="activeFeedbackContext.agree_count > 0"
            class="px-1.5 py-0.5 rounded bg-sky-500/20 text-sky-200 font-mono"
          >
            👍 {{ activeFeedbackContext.agree_count }}
          </span>
          <span
            v-if="activeFeedbackContext.status === 'resolved'"
            class="px-1.5 py-0.5 rounded bg-emerald-500/20 text-emerald-300 font-semibold"
          >
            已修正
          </span>
        </div>
        <button
          v-if="focusedFeedbackId != null"
          type="button"
          @click="emit('update:focusedFeedbackId', null)"
          class="text-slate-400 hover:text-white p-0.5 cursor-pointer"
          title="关闭置顶提示"
        >
          <X class="w-3.5 h-3.5" />
        </button>
      </div>

      <div
        v-if="activeFeedbackTargetItem"
        class="text-[11px] text-slate-300 flex flex-wrap items-center gap-1.5"
      >
        <span class="font-semibold text-white">{{ activeFeedbackTargetItem.game_name }}</span>
        <span class="font-mono text-sky-300">
          {{ formatTimestamp(activeFeedbackTargetItem.start_time) }}~{{ formatTimestamp(activeFeedbackTargetItem.end_time) }}
        </span>
      </div>

      <p class="text-xs text-amber-50 leading-relaxed whitespace-pre-wrap break-words bg-slate-950/60 border border-amber-500/25 rounded-lg px-2.5 py-2">
        {{ activeFeedbackContext.message }}
      </p>

      <div class="text-[10.5px] text-slate-400 flex items-center justify-between gap-2">
        <span>提交人：{{ activeFeedbackContext.nickname || '热心观众' }}</span>
        <span class="font-mono">{{ activeFeedbackContext.created_at.slice(0, 16).replace('T', ' ') }}</span>
      </div>

      <div v-if="activeFeedbackTargetItem" class="flex flex-wrap items-center gap-1.5 pt-0.5">
        <button
          type="button"
          @click="emit('select-item', { item: activeFeedbackTargetItem, opts: { toggle: false, scrollSprites: true, targetEnd: false } })"
          class="px-2 py-1 rounded-md bg-slate-900 hover:bg-slate-800 border border-slate-700 text-[11px] text-sky-300 cursor-pointer"
        >
          跳至起点
        </button>
        <button
          type="button"
          @click="emit('select-item', { item: activeFeedbackTargetItem, opts: { toggle: false, scrollSprites: true, targetEnd: true } })"
          class="px-2 py-1 rounded-md bg-slate-900 hover:bg-slate-800 border border-slate-700 text-[11px] text-sky-300 cursor-pointer"
        >
          跳至终点
        </button>
        <button
          type="button"
          @click="emit('load-feedback-editor', { item: activeFeedbackTargetItem, feedback: activeFeedbackContext })"
          class="px-2.5 py-1 rounded-md bg-amber-500 hover:bg-amber-400 text-slate-950 text-[11px] font-bold cursor-pointer"
        >
          载入编辑此段
        </button>
      </div>

      <!-- 管理员在工作台修完直接一键结单，不用切回后台 -->
      <div
        v-if="isAdminMode && activeFeedbackContext.status !== 'resolved'"
        class="pt-2 border-t border-amber-500/25 flex items-center gap-1.5"
      >
        <input
          :value="resolveFeedbackNote"
          @input="emit('update:resolveFeedbackNote', ($event.target as HTMLInputElement).value)"
          type="text"
          placeholder="处理说明（可选，前台公开）"
          class="flex-1 min-w-0 px-2 py-1 rounded-md bg-slate-950 border border-slate-700 text-[11px] text-white placeholder:text-slate-500 focus:outline-none focus:border-emerald-400"
        />
        <button
          type="button"
          :disabled="resolvingFeedbackId === activeFeedbackContext.id"
          @click="emit('resolve-feedback', activeFeedbackContext)"
          class="px-2.5 py-1 rounded-md bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-[11px] font-semibold text-white shrink-0 cursor-pointer"
        >
          {{ resolvingFeedbackId === activeFeedbackContext.id ? '处理中...' : '✓ 标为已修正' }}
        </button>
      </div>
    </div>

    <!-- 本场存在待处理观众纠错时的折叠汇总提示 -->
    <div
      v-else-if="openSessionFeedbacks.length > 0"
      class="p-2.5 rounded-xl bg-amber-500/10 border border-amber-500/35 space-y-1.5"
    >
      <div class="flex items-center justify-between text-[11px] text-amber-200 font-semibold">
        <span class="inline-flex items-center gap-1">
          <MessageSquareWarning class="w-3.5 h-3.5 text-amber-400" />
          本场有 {{ openSessionFeedbacks.length }} 条待处理观众纠错
        </span>
      </div>
      <div class="space-y-1">
        <button
          v-for="fb in openSessionFeedbacks.slice(0, 3)"
          :key="fb.id"
          type="button"
          @click="emit('focus-feedback', fb)"
          class="w-full text-left px-2 py-1 rounded-lg bg-slate-950/75 hover:bg-slate-900 border border-amber-500/25 text-[11px] text-slate-200 flex items-center justify-between gap-2 cursor-pointer transition"
        >
          <span class="truncate">
            <strong class="text-amber-300">[{{ feedbackCategoryLabel(fb.category) }}]</strong>
            {{ fb.message }}
          </span>
          <span class="text-sky-400 shrink-0">定位 →</span>
        </button>
      </div>
    </div>

    <!-- 存在重叠/备选记录时的显式提示条 -->
    <button
      v-if="hiddenCompetingCount > 0 && !showAllVersions"
      @click="emit('update:showAllVersions', true)"
      class="w-full px-3 py-2 rounded-xl bg-amber-500/15 hover:bg-amber-500/25 border border-amber-500/40 text-left text-xs text-amber-200 flex items-center justify-between gap-2 transition cursor-pointer"
    >
      <span class="truncate">
        本场另有 <strong>{{ hiddenCompetingCount }}</strong> 条重叠/备选提交记录
      </span>
      <span class="text-[11px] font-semibold text-amber-300 shrink-0 underline">
        展开全部
      </span>
    </button>

    <div class="flex items-center justify-between gap-2 text-xs text-slate-400">
      <label class="flex items-center gap-1.5 cursor-pointer select-none">
        <input
          :checked="showAllVersions"
          @change="emit('update:showAllVersions', ($event.target as HTMLInputElement).checked)"
          type="checkbox"
          class="rounded border-slate-700 bg-slate-950"
        />
        <span>
          显示重叠备选 / 被覆盖版本<template v-if="hiddenCompetingCount > 0"> ({{ hiddenCompetingCount }})</template>
        </span>
      </label>
      <button
        v-if="lockedItem"
        @click="emit('clear-focus')"
        class="text-[11px] text-sky-400 hover:underline cursor-pointer shrink-0"
      >
        取消聚焦
      </button>
    </div>

    <div v-if="unifiedItems.length === 0" class="py-10 text-center text-xs text-slate-400 leading-relaxed">
      本场直播还没有任何游戏标记。<br />
      点击上方总时间轴或左侧缩略图即可设起止点完成首标。
    </div>

    <div v-else class="space-y-2 max-h-[68vh] xl:max-h-none xl:flex-1 xl:min-h-0 overflow-y-auto pr-1">
      <div
        v-for="item in unifiedItems"
        :key="item.key"
        :id="`sidebar-item-${item.key}`"
        @click="emit('select-item', { item, opts: { scrollSprites: true } })"
        @mouseenter="emit('hover-item', item.key)"
        @mouseleave="emit('hover-item', null)"
        class="group/card relative overflow-hidden rounded-xl border-l-4 border transition cursor-pointer"
        :class="[
          cardPadding === 'compact' ? 'p-2' : 'p-2.5',
          selectedItemKey === item.key
            ? 'bg-slate-800/90 border-sky-400/70 ring-1 ring-sky-400/40 shadow-lg'
            : hoveredItemKey === item.key
              ? 'bg-slate-800/70 border-slate-700'
              : item.is_unconfirmed
                ? 'bg-amber-950/20 border-amber-500/35 hover:border-amber-400/60'
                : item.adopted
                  ? 'bg-slate-950/90 border-slate-800 hover:border-slate-700'
                  : 'bg-slate-950/40 border-dashed border-slate-800/70 opacity-70',
        ]"
        :style="{ borderLeftColor: item.game_color }"
      >
        <!-- 封面背景图 + 左侧深色渐变遮罩 -->
        <template v-if="item.header_image">
          <img
            :src="item.header_image"
            @error="(e) => { const img = e.target as HTMLImageElement; img.style.display = 'none' }"
            alt=""
            aria-hidden="true"
            class="pointer-events-none select-none absolute inset-0 w-full h-full object-cover object-center transition-transform duration-300 group-hover/card:scale-105"
            :class="selectedItemKey === item.key ? 'opacity-45' : 'opacity-35 group-hover/card:opacity-45'"
          />
          <div
            aria-hidden="true"
            class="pointer-events-none absolute inset-0 bg-gradient-to-r from-slate-950/95 via-slate-950/80 to-slate-950/35"
          />
          <div
            aria-hidden="true"
            class="pointer-events-none absolute inset-0 bg-gradient-to-t from-slate-950/85 via-transparent to-slate-950/25"
          />
        </template>

        <div class="relative z-10 space-y-1.5">
          <div class="flex items-start justify-between gap-1.5">
            <div class="min-w-0 flex-1">
              <div class="flex items-center gap-1 min-w-0 flex-nowrap">
                <span
                  v-if="item.parent_name"
                  class="px-1.5 py-0.2 rounded bg-emerald-950/80 text-[10px] text-emerald-300 border border-emerald-500/35 shrink-0 max-w-[72px] truncate"
                  :title="item.parent_name"
                >
                  {{ item.parent_name }}
                </span>
                <span
                  class="font-semibold text-[13px] text-white drop-shadow-[0_1px_2px_rgba(0,0,0,0.8)] truncate min-w-0 flex-1"
                  :title="item.game_name"
                >
                  {{ item.game_name }}
                </span>
                <span
                  v-if="item.sub_tag"
                  class="px-1.5 py-0.2 rounded bg-indigo-950/80 text-[10px] text-indigo-200 border border-indigo-500/40 shrink-0 max-w-[72px] truncate"
                  :title="item.sub_tag"
                >
                  #{{ item.sub_tag }}
                </span>
                <Lock v-if="item.locked" class="w-3 h-3 text-amber-400 shrink-0" />
              </div>

              <!-- 来源与时间信息行 -->
              <div class="mt-1 flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-[11px]">
                <span class="font-mono text-slate-200 drop-shadow-[0_1px_2px_rgba(0,0,0,0.75)]">
                  {{ formatTimestamp(item.start_time) }}~{{ formatTimestamp(item.end_time) }}
                </span>
                <span class="text-slate-400">
                  {{ Math.max(1, Math.round((item.end_time - item.start_time) / 60)) }}m
                </span>

                <span
                  v-if="item.origin === 'human'"
                  class="px-1.5 py-0.2 rounded bg-sky-950/75 border border-sky-500/35 text-[10px] text-sky-300 backdrop-blur-[1px]"
                >
                  {{ item.is_mine ? '人工·我的' : '人工' }}
                </span>
                <button
                  v-if="openFeedbacksForItem(item).length > 0"
                  type="button"
                  @click.stop="emit('focus-feedback', openFeedbacksForItem(item)[0])"
                  class="px-1.5 py-0.2 rounded bg-amber-500/25 hover:bg-amber-500/35 border border-amber-400/55 text-[10px] font-semibold text-amber-100 inline-flex items-center gap-0.5 cursor-pointer"
                  :title="openFeedbacksForItem(item)[0].message"
                >
                  <MessageSquareWarning class="w-2.5 h-2.5 text-amber-300" />
                  <span>{{ openFeedbacksForItem(item).length }}条纠错·{{ feedbackCategoryLabel(openFeedbacksForItem(item)[0].category) }}</span>
                </button>
                <button
                  v-if="item.origin === 'human' && (item.competing_count || 0) > 0 && !showAllVersions"
                  @click.stop="emit('update:showAllVersions', true)"
                  class="px-1.5 py-0.2 rounded bg-amber-950/75 hover:bg-amber-900/80 border border-amber-500/45 text-[10px] font-medium text-amber-200 cursor-pointer"
                  title="此时间段存在多条提交记录，点击展开全部记录进行投票对比"
                >
                  共 {{ (item.competing_count || 0) + 1 }} 条
                </button>
                <span
                  v-else-if="item.origin === 'ai'"
                  class="px-1.5 py-0.2 rounded border text-[10px] font-mono inline-flex items-center gap-0.5 backdrop-blur-[1px]"
                  :class="item.is_unconfirmed ? 'bg-amber-950/75 border-amber-500/45 text-amber-300' : confidenceBadgeClass(item.confidence ?? 0)"
                >
                  <Bot class="w-2.5 h-2.5" />
                  <span>{{ item.is_unconfirmed ? '待认' : `${item.confidence ?? 0}%` }}</span>
                </span>

                <span
                  v-if="item.is_superseded"
                  class="px-1.5 py-0.2 rounded bg-slate-900/80 text-[10px] text-slate-400"
                >
                  已被人工覆盖
                </span>
                <span
                  v-else-if="!item.adopted"
                  class="px-1.5 py-0.2 rounded bg-slate-900/80 text-[10px] text-slate-400"
                >
                  候选版本
                </span>
              </div>

              <!-- 自动映射当前视频源的 P几+秒数空降链接 -->
              <div class="mt-0.5 flex flex-wrap items-center gap-1.5 text-[11px]">
                <a
                  v-if="video && mapStart(item.start_time).inRange"
                  @click.stop
                  :href="
                    buildBiliVideoLink({
                      bvid: mapStart(item.start_time).bvid || video.bvid,
                      aid: mapStart(item.start_time).aid ?? video.aid,
                      cid: mapStart(item.start_time).cid,
                      page: mapStart(item.start_time).page,
                      startSec: mapStart(item.start_time).localSec,
                    })
                  "
                  :target="biliTarget"
                  rel="noopener noreferrer"
                  referrerpolicy="no-referrer"
                  class="font-mono text-sky-300 hover:text-sky-200 hover:underline inline-flex items-center gap-0.5 drop-shadow-[0_1px_2px_rgba(0,0,0,0.8)]"
                >
                  <template v-if="isCompositeOfficial && mapStart(item.start_time).sourceLabel">
                    {{ shortSlotLabel(mapStart(item.start_time).sourceLabel) }}·
                  </template>P{{ mapStart(item.start_time).page }}
                  {{ formatTimestamp(mapStart(item.start_time).localSec) }}
                  <ExternalLink class="w-3 h-3" />
                </a>
                <span v-else class="text-rose-400/90">(超出当前源范围)</span>

                <span v-if="item.note && item.origin === 'human'" class="text-amber-300/95 truncate">
                  {{ item.note }}
                </span>
              </div>
            </div>

            <!-- 右侧快捷投票（人工片段）或选中指示图标 -->
            <div v-if="item.origin === 'human' && item.segment" class="flex items-center gap-1 shrink-0" @click.stop>
              <button
                @click="emit('vote', { seg: item.segment, dir: 1 })"
                class="px-1.5 py-0.5 rounded-md bg-slate-950/75 hover:bg-emerald-500/25 border border-slate-700/80 text-[10px] text-slate-200 hover:text-emerald-300 flex items-center gap-0.5 cursor-pointer backdrop-blur-[2px]"
              >
                <ThumbsUp class="w-2.5 h-2.5" />
                <span>{{ item.upvotes }}</span>
              </button>
              <button
                @click="emit('vote', { seg: item.segment, dir: -1 })"
                class="px-1.5 py-0.5 rounded-md bg-slate-950/75 hover:bg-rose-500/25 border border-slate-700/80 text-[10px] text-slate-300 hover:text-rose-300 flex items-center gap-0.5 cursor-pointer backdrop-blur-[2px]"
              >
                <ThumbsDown class="w-2.5 h-2.5" />
                <span>{{ item.downvotes }}</span>
              </button>
            </div>
            <Crosshair
              v-else
              class="w-3.5 h-3.5 shrink-0 mt-0.5 transition"
              :class="selectedItemKey === item.key ? 'text-sky-400' : 'text-slate-400/70'"
            />
          </div>

          <!-- 底部统一操作行 -->
          <div
            class="pt-1.5 border-t border-white/10 flex flex-wrap items-center justify-between gap-1"
            @click.stop
          >
            <div class="flex flex-wrap items-center gap-1">
              <button
                @click="emit('select-item', { item, opts: { toggle: false, scrollSprites: true, targetEnd: false } })"
                class="px-1.5 py-0.5 rounded bg-slate-950/75 hover:bg-slate-800/90 border border-slate-700/80 text-[10px] text-slate-200 hover:text-emerald-300 cursor-pointer backdrop-blur-[2px]"
                title="高亮并定位雪碧图到该段起点"
              >
                段首
              </button>
              <button
                @click="emit('select-item', { item, opts: { toggle: false, scrollSprites: true, targetEnd: true } })"
                class="px-1.5 py-0.5 rounded bg-slate-950/75 hover:bg-slate-800/90 border border-slate-700/80 text-[10px] text-slate-200 hover:text-amber-300 cursor-pointer backdrop-blur-[2px]"
                title="高亮并定位雪碧图到该段终点"
              >
                段尾
              </button>
              <button
                @click="emit('load-editor', item)"
                class="px-1.5 py-0.5 rounded bg-slate-950/75 hover:bg-sky-600/35 border border-slate-700/80 hover:border-sky-500/50 text-[10px] text-sky-300 cursor-pointer backdrop-blur-[2px]"
                :title="
                  item.origin === 'human' && item.is_mine && !item.locked
                    ? '载入左侧打标栏直接修改游戏或时间（本人提交自动原地更新）'
                    : '将起止时间与游戏载入左侧打标栏微调并提交新版本'
                "
              >
                {{ item.origin === 'human' && item.is_mine && !item.locked ? '修改' : '微调' }}
              </button>
              <button
                @click="emit('open-feedback', item)"
                class="px-1.5 py-0.5 rounded bg-slate-950/75 hover:bg-amber-500/25 border border-slate-700/80 hover:border-amber-500/50 text-[10px] text-amber-300/95 cursor-pointer backdrop-blur-[2px]"
                title="向管理员反馈此片段有误或存在争议"
              >
                反馈
              </button>
              <button
                v-if="item.origin === 'human' && item.segment && (isAdminMode || (item.is_mine && !item.locked))"
                @click="emit('open-return', item)"
                class="px-1.5 py-0.5 rounded bg-slate-950/75 hover:bg-violet-500/25 border border-slate-700/80 hover:border-violet-400/50 text-[10px] text-violet-300 cursor-pointer backdrop-blur-[2px]"
                title="保留时间边界，将该切片打回「协作广场 · 帮认游戏」重新认领"
              >
                打回帮认
              </button>
            </div>

            <div v-if="item.origin === 'ai' && item.draft && isAdminMode" class="flex items-center gap-1">
              <button
                @click="emit('pick-draft', item.draft)"
                class="px-1.5 py-0.5 rounded text-[10px] font-medium cursor-pointer"
                :class="
                  item.is_unconfirmed
                    ? 'bg-amber-500 hover:bg-amber-400 text-slate-950 font-bold'
                    : 'bg-slate-900/85 hover:bg-slate-800 border border-slate-700/80 text-slate-200'
                "
              >
                {{ item.is_unconfirmed ? '指定' : '换游戏' }}
              </button>
              <button
                @click="emit('dismiss-draft', item.draft.id)"
                class="px-1.5 py-0.5 rounded bg-slate-950/75 hover:bg-rose-950/80 border border-slate-700/80 text-[10px] text-slate-300 hover:text-rose-300 cursor-pointer"
              >
                忽略
              </button>
              <button
                @click="emit('adopt-ai', { draftIds: [item.draft.id] })"
                :disabled="adoptingAI || item.is_unconfirmed"
                class="px-1.5 py-0.5 rounded bg-emerald-600/35 hover:bg-emerald-600/50 disabled:opacity-40 border border-emerald-500/50 text-[10px] font-semibold text-emerald-200 cursor-pointer disabled:cursor-not-allowed"
              >
                采纳
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>
  </aside>
</template>
