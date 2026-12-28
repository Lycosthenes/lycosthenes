<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { ArrowLeftRight, ArrowUpRight, Clock, ExternalLink, Play, X } from 'lucide-vue-next'
import type { GameAppearance, GameChildBrief, GameItem } from '../../api/client'
import { groupGameSessions, type DetailStickySummary } from '../../composables/games/gameTimeline'
import { useGamePlayback } from '../../composables/games/useGamePlayback'
import { useTimelineFilters } from '../../composables/games/useTimelineFilters'
import { formatHours, formatTimestamp } from '../../utils/format'
import { extractThirdPartyCredits, getBiliLinkTarget, isMobileDevice } from '../../utils/biliLink'
import { parsePlatforms, platformBadgeClass, subKindBadge } from '../../utils/gameMeta'
import {
  ensureTimelineExposureReported,
  formatRelativeWatchTime,
  getTimelineViewMode,
  setPreferredSource,
  setTimelineViewMode,
  type SourcePreference,
} from '../../utils/watchHistory'
import GameSessionCard from './GameSessionCard.vue'
import GameSessionHeatmap from './GameSessionHeatmap.vue'
import GameTimelineFilters from './GameTimelineFilters.vue'
import WatchProgressSyncModal from './WatchProgressSyncModal.vue'

export type { DetailStickySummary, NextEpisodeTarget, SessionTimelineNode } from '../../composables/games/gameTimeline'

const props = withDefaults(
  defineProps<{
    game: GameItem
    children: GameChildBrief[]
    subTags: Array<{ tag: string; count: number }>
    appearances: GameAppearance[]
    loading: boolean
    mode?: 'modal' | 'page'
    autoLocateLast?: boolean
  }>(),
  {
    mode: 'page',
    autoLocateLast: false,
  },
)

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'summary-change', summary: DetailStickySummary): void
}>()

const isMobile = isMobileDevice()
const biliTarget = getBiliLinkTarget()
const viewMode = computed(getTimelineViewMode)
const allNodes = computed(() => groupGameSessions(props.appearances))
const {
  watchRecord, effectiveExact, preferredSource, watchedUuidSet, watchedNodeKeys,
  watchedSessionsCount, lastWatchedNode, lastWatchedAppearance,
  resumePrimarySource, resumeHref, mobileNativeResumeHref, nextEpisodeTarget,
  onPlaySource, onToggleNodeWatched, onMarkEarlierWatched, undoNotice, applyUndoMarkEarlier,
} = useGamePlayback(props, allNodes)
const {
  filters, updateFilters, sortBy, setSort, yearStats, filteredNodes, visibleNodes,
  remainingCount, visibleYearMap, shouldShowYearDivider, loadMore, revealNode,
} = useTimelineFilters(() => props.game.id, allNodes, watchedNodeKeys, lastWatchedNode)

const openFeedbackKeys = ref<Set<string>>(new Set())
const selectedNodeKey = ref<string | null>(null)
const flashingKey = ref<string | null>(null)
const heatmapCollapsed = ref(false)
const showSyncModal = ref(false)
const imgFailed = ref(false)
let flashTimer: number | undefined

const rootRef = ref<HTMLElement | null>(null)
const listRef = ref<HTMLElement | null>(null)
let heightAnim: Animation | null = null
let listAnim: Animation | null = null

const prefersReducedMotion =
  typeof window !== 'undefined' && typeof window.matchMedia === 'function'
    ? window.matchMedia('(prefers-reduced-motion: reduce)').matches
    : false

const skeletonCount = computed(() => {
  const est = Math.max(
    props.game.segment_count || 0,
    props.game.ai_draft_count || 0,
    props.game.session_count || 0
  )
  if (est <= 1) return 1
  if (est === 2) return 2
  if (est === 3) return 3
  return 4
})

const expectFilterBar = computed(
  () =>
    (props.game.children_count || 0) > 0 ||
    (props.game.children && props.game.children.length > 0) ||
    (props.game.sub_tags && props.game.sub_tags.length > 0)
)

watch(
  () => props.game.id,
  () => {
    openFeedbackKeys.value = new Set()
    selectedNodeKey.value = null
    flashingKey.value = null
    window.clearTimeout(flashTimer)
    imgFailed.value = false
  }
)

watch(
  () => props.game.header_image,
  () => {
    imgFailed.value = false
  }
)

onMounted(() => {
  ensureTimelineExposureReported()
})

const watchProgressPct = computed(() => {
  if (!allNodes.value.length) return 0
  return Math.round((watchedSessionsCount.value / allNodes.value.length) * 100)
})

// 同步汇总信息给父级（供 GameDetailView 手机吸顶栏使用）
watch(
  [() => allNodes.value.length, watchedSessionsCount, nextEpisodeTarget],
  () => {
    emit('summary-change', {
      totalSessions: allNodes.value.length,
      watchedSessions: watchedSessionsCount.value,
      nextEpisode: nextEpisodeTarget.value,
    })
  },
  { immediate: true }
)

function onChangePrefSource(ev: Event) {
  const val = (ev.target as HTMLSelectElement).value as SourcePreference
  setPreferredSource(val)
}

async function scrollToNodeKey(key: string) {
  selectedNodeKey.value = key
  revealNode(key)
  await nextTick()
  const el = rootRef.value?.querySelector(`[data-node-key="${CSS.escape(key)}"]`) as HTMLElement | null
  if (el) {
    el.scrollIntoView({ behavior: prefersReducedMotion ? 'auto' : 'smooth', block: 'center' })
    flashingKey.value = null
    await nextTick()
    flashingKey.value = key
    window.clearTimeout(flashTimer)
    flashTimer = window.setTimeout(() => {
      if (flashingKey.value === key) flashingKey.value = null
    }, 2200)
  }
}

function locateLastWatched() {
  const target = lastWatchedNode.value
  if (target) {
    void scrollToNodeKey(target.key)
  }
}

function toggleFeedbackPanel(key: string) {
  const next = new Set(openFeedbackKeys.value)
  if (next.has(key)) next.delete(key)
  else next.add(key)
  openFeedbackKeys.value = next
}

function variantText(v?: string): string {
  if (v === 'official') return '官方回放'
  if (v === 'danmaku') return '弹幕版'
  if (v === 'clean') return '纯净版'
  return '片源'
}

// 如果从首页「最近观看 -> 续看」进入，数据就绪后自动定位到上次那一场
watch(
  [() => props.loading, () => props.autoLocateLast, () => allNodes.value.length],
  ([isLoading, shouldLocate, len]) => {
    if (!isLoading && shouldLocate && len > 0 && lastWatchedNode.value) {
      void locateLastWatched()
    }
  }
)

// 零重排 FLIP（桌面弹窗打开时高度顺滑舒展）
watch(
  [
    () => props.loading,
    () => filteredNodes.value.length,
    () => props.children.length,
    () => props.subTags.length,
  ],
  async (newVals, oldVals) => {
    if (props.mode !== 'modal' || prefersReducedMotion) return
    const el = rootRef.value
    if (!el || typeof el.animate !== 'function') return
    const prevHeight = el.offsetHeight
    if (prevHeight <= 0) return

    await nextTick()
    const nextEl = rootRef.value
    if (!nextEl) return
    const nextHeight = nextEl.offsetHeight
    const delta = nextHeight - prevHeight

    if (delta > 8) {
      heightAnim?.cancel()
      heightAnim = nextEl.animate(
        [
          { clipPath: `inset(0 0 ${Math.round(delta)}px 0 round 16px)` },
          { clipPath: 'inset(0 0 0px 0 round 16px)' },
        ],
        {
          duration: Math.min(280, Math.max(180, Math.round(150 + delta * 0.25))),
          easing: 'cubic-bezier(0.22, 1, 0.36, 1)',
        }
      )
      heightAnim.onfinish = () => {
        heightAnim = null
      }
    }

    const wasLoading = oldVals?.[0] === true
    const nowLoaded = newVals[0] === false
    if (wasLoading && nowLoaded && listRef.value && typeof listRef.value.animate === 'function') {
      listAnim?.cancel()
      listAnim = listRef.value.animate(
        [
          { opacity: 0, transform: 'translate3d(0, 8px, 0)' },
          { opacity: 1, transform: 'translate3d(0, 0, 0)' },
        ],
        {
          duration: 200,
          easing: 'cubic-bezier(0.22, 1, 0.36, 1)',
        }
      )
      listAnim.onfinish = () => {
        listAnim = null
      }
    }
  },
  { flush: 'pre' }
)

onUnmounted(() => {
  heightAnim?.cancel()
  listAnim?.cancel()
  window.clearTimeout(flashTimer)
})

const totalDurationSec = computed(() => {
  if (props.game.total_duration_sec && props.game.total_duration_sec > 0) {
    return props.game.total_duration_sec
  }
  return props.appearances.reduce((acc, ap) => acc + Math.max(0, ap.end_time - ap.start_time), 0)
})

const allThirdPartyCredits = computed(() => {
  const flat = filteredNodes.value.flatMap((n) => n.segments.flatMap((ap) => ap.sources || []))
  return extractThirdPartyCredits(flat)
})

defineExpose({
  locateLastWatched,
  onPlaySource,
})
</script>

<template>
  <div
    ref="rootRef"
    :class="
      mode === 'modal'
        ? 'game-modal-panel w-full max-w-6xl rounded-2xl bg-slate-900 border border-slate-800 shadow-2xl overflow-hidden max-h-[90vh] lg:h-[90vh] flex flex-col lg:flex-row'
        : 'rounded-2xl bg-slate-900 border border-slate-800/90 shadow-xl overflow-x-clip flex flex-col'
    "
  >
    <!-- 左侧概览与筛选栏（桌面弹窗采用左右分栏，页面模式自然垂直流） -->
    <aside
      :class="
        mode === 'modal'
          ? 'w-full lg:w-[316px] xl:w-[332px] shrink-0 lg:border-r lg:border-slate-800 lg:bg-slate-950/65 max-h-[42vh] lg:max-h-none overflow-y-auto flex flex-col'
          : 'flex flex-col'
      "
    >
      <!-- 1. 顶部海报头图（弹窗 & 详情页统一紧凑高质感） -->
      <div
        class="relative bg-slate-950 shrink-0 overflow-hidden"
        :class="mode === 'modal' ? 'h-32 sm:h-36 lg:h-36' : 'h-36 sm:h-44 rounded-t-2xl'"
      >
        <img
          v-if="game.header_image && !imgFailed"
          :src="game.header_image"
          :alt="game.name"
          decoding="async"
          @error="imgFailed = true"
          class="w-full h-full object-cover opacity-50"
        />
        <div
          v-else
          class="w-full h-full opacity-40"
          :style="{ backgroundColor: game.color || '#1e3a8a' }"
        />
        <div class="absolute inset-0 bg-gradient-to-t from-slate-900 via-slate-900/65 to-slate-950/35" />

        <!-- 窄屏弹窗仍保留右上角入口；桌面宽屏弹窗移至右侧栏顶栏，给左栏海报留出完整标题空间 -->
        <div v-if="mode === 'modal'" class="lg:hidden absolute top-3 right-3 flex items-center gap-2 z-10">
          <RouterLink
            :to="`/games/${game.id}`"
            title="独立详情页打开"
            class="px-2.5 h-8 rounded-full bg-slate-950/75 text-slate-300 hover:text-white text-xs inline-flex items-center gap-1 border border-slate-700/70 transition"
          >
            <span>详情页</span>
            <ArrowUpRight class="w-3.5 h-3.5" />
          </RouterLink>
          <button
            type="button"
            @click="emit('close')"
            aria-label="关闭"
            class="w-8 h-8 rounded-full bg-slate-950/75 text-slate-300 hover:text-white flex items-center justify-center cursor-pointer border border-slate-700/70"
          >
            <X class="w-4 h-4" />
          </button>
        </div>

        <div
          class="absolute bottom-3 flex items-end justify-between gap-3 z-10"
          :class="mode === 'modal' ? 'left-4 right-4' : 'left-3.5 right-3.5 sm:left-5 sm:right-5'"
        >
          <div class="min-w-0 flex-1">
            <div v-if="game.parent" class="text-[11px] text-emerald-300 mb-0.5">
              隶属 {{ game.parent.name }} · {{ subKindBadge(game.sub_kind) }}
            </div>
            <h1
              v-if="mode === 'page'"
              class="text-lg sm:text-2xl font-bold text-white leading-snug break-words"
            >
              {{ game.name }}
            </h1>
            <h2 v-else class="text-lg sm:text-xl font-bold text-white leading-snug line-clamp-2">
              {{ game.name }}
            </h2>
            <div class="text-[11.5px] text-slate-300 mt-1 flex flex-wrap items-center gap-1.5 sm:gap-2">
              <span
                v-for="pf in parsePlatforms(game.platforms, game.steam_appid)"
                :key="pf"
                class="px-1.5 py-0.5 rounded border text-[10px] font-semibold"
                :class="platformBadgeClass(pf)"
              >
                {{ pf }}
              </span>
              <span v-if="game.name_en && game.name_en !== game.name" class="text-slate-300/90 truncate max-w-[180px]">
                {{ game.name_en }}
              </span>
              <a
                v-if="game.steam_appid"
                :href="`https://store.steampowered.com/app/${game.steam_appid}`"
                target="_blank"
                rel="noopener noreferrer"
                referrerpolicy="no-referrer"
                class="text-sky-400 hover:underline inline-flex items-center gap-0.5"
              >
                Steam <ExternalLink class="w-3 h-3" />
              </a>
              <a
                v-if="game.bangumi_id"
                :href="`https://bgm.tv/subject/${game.bangumi_id}`"
                target="_blank"
                rel="noopener noreferrer"
                referrerpolicy="no-referrer"
                class="text-indigo-300 hover:underline inline-flex items-center gap-0.5"
              >
                Bangumi <ExternalLink class="w-3 h-3" />
              </a>
            </div>
          </div>
        </div>
      </div>

      <!-- 2. 统一汇总条（时长/场次/跨度/追更进度） -->
      <div
        class="py-2.5 bg-slate-950/70 border-b border-slate-800/85 text-xs text-slate-300 shrink-0"
        :class="
          mode === 'modal'
            ? 'px-4 flex flex-wrap items-center justify-between gap-2 lg:flex-col lg:items-stretch lg:gap-2'
            : 'px-3.5 sm:px-5 flex flex-wrap items-center justify-between gap-2'
        "
      >
        <div class="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
          <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
            <span class="inline-flex items-center gap-1 font-semibold text-slate-100">
              <Clock class="w-3.5 h-3.5 text-sky-400" />
              {{ formatHours(totalDurationSec) }}
            </span>
            <span class="text-slate-400">
              <strong class="text-slate-200">{{ allNodes.length || game.session_count || 0 }}</strong> 场 ·
              <strong class="text-sky-400">{{ appearances.length || game.segment_count || 0 }}</strong> 段
            </span>
          </div>
          <span v-if="yearStats.span" class="text-slate-400 font-mono text-[11px]">
            {{ yearStats.span }}
          </span>
        </div>

        <div class="flex items-center gap-2.5">
          <div
            v-if="allNodes.length > 0"
            class="flex items-center gap-2"
            :class="mode === 'modal' ? 'lg:flex-1' : ''"
            title="本游戏追更进度（策略 2：切到下一场自动标前一场为已看，也可手动勾选）"
          >
            <div
              class="h-1.5 rounded-full bg-slate-800 overflow-hidden"
              :class="mode === 'modal' ? 'w-16 sm:w-20 lg:flex-1 lg:w-auto' : 'w-16 sm:w-20'"
            >
              <div
                class="h-full rounded-full bg-gradient-to-r from-sky-400 to-emerald-400 transition-all duration-300"
                :style="{ width: `${watchProgressPct}%` }"
              />
            </div>
            <span class="font-mono text-[11px] font-semibold text-emerald-300 shrink-0">
              {{ watchedSessionsCount }}/{{ allNodes.length }}
            </span>
          </div>

          <button
            type="button"
            @click="showSyncModal = true"
            class="px-2 py-1 rounded-md bg-slate-800/80 hover:bg-slate-700 border border-slate-700/80 text-[11px] text-slate-300 hover:text-white inline-flex items-center gap-1 transition cursor-pointer shrink-0"
            title="导出或导入本地观看进度（手机与电脑迁移）"
          >
            <ArrowLeftRight class="w-3 h-3 text-sky-400" />
            <span class="hidden sm:inline">迁移进度</span>
          </button>
        </div>
      </div>

      <!-- 3. 上次观看 / 继续追更卡片（桌面弹窗左栏为紧凑卡片，页面模式为通栏横条） -->
      <div
        v-if="!loading && watchRecord && lastWatchedNode"
        class="border-b border-sky-400/30 bg-gradient-to-r from-sky-500/15 via-emerald-500/10 to-slate-900/90 shrink-0"
        :class="
          mode === 'modal'
            ? 'px-4 py-2.5 flex flex-wrap items-center justify-between gap-2.5 lg:m-3.5 lg:p-3 lg:rounded-xl lg:border lg:border-sky-400/35 lg:flex-col lg:items-stretch lg:gap-2.5'
            : 'px-3.5 sm:px-5 py-2.5 flex flex-wrap items-center justify-between gap-2.5'
        "
      >
        <div class="flex items-center gap-2.5 min-w-0 flex-1" :class="mode === 'modal' ? 'lg:flex-none' : 'basis-56'">
          <div class="w-7 h-7 rounded-lg bg-sky-500/20 border border-sky-400/50 text-sky-300 flex items-center justify-center shrink-0 shadow-[0_0_12px_rgba(56,189,248,0.3)]">
            <Play class="w-3.5 h-3.5 fill-current" />
          </div>
          <div class="min-w-0">
            <div class="text-xs font-semibold text-white flex flex-wrap items-center gap-1.5">
              <span>上次看到</span>
              <span class="font-mono text-sky-300">#{{ lastWatchedNode.epNo }} · {{ watchRecord.last_stream_date }}</span>
              <span class="text-[11px] font-normal text-slate-400">({{ formatRelativeWatchTime(watchRecord.watched_at) }})</span>
            </div>
            <div class="text-[11px] text-slate-400 flex flex-wrap items-center gap-1.5 mt-0.5">
              <span>{{ variantText(watchRecord.last_source_variant) }}</span>
              <span
                v-if="effectiveExact"
                class="px-1.5 py-0.5 rounded bg-emerald-500/15 border border-emerald-400/40 text-emerald-300 font-mono text-[10px] font-semibold"
              >
                断点 P{{ effectiveExact.page }} {{ formatTimestamp(effectiveExact.sec) }} ({{ effectiveExact.pct }}%)
              </span>
              <span v-else class="font-mono text-sky-300/90">
                P{{ watchRecord.last_page }} {{ formatTimestamp(watchRecord.last_local_start) }}
              </span>
            </div>
          </div>
        </div>

        <div
          class="flex flex-wrap items-center gap-1.5 shrink-0"
          :class="
            isMobile
              ? 'w-full grid grid-cols-2 gap-1.5'
              : mode === 'modal'
                ? 'lg:w-full lg:grid lg:grid-cols-2 lg:gap-1.5'
                : ''
          "
        >
          <button
            type="button"
            @click="locateLastWatched"
            class="px-2.5 py-1.5 rounded-lg bg-slate-900/80 hover:bg-slate-800 border border-slate-700 text-slate-200 text-xs font-medium inline-flex items-center justify-center transition cursor-pointer"
          >
            定位该场
          </button>

          <!-- 手机端：优先给「B站续播」（不带 start_progress，让 B站 App 自己接上次播放进度） -->
          <a
            v-if="isMobile && mobileNativeResumeHref && lastWatchedAppearance && resumePrimarySource"
            :href="mobileNativeResumeHref"
            rel="noopener noreferrer"
            referrerpolicy="no-referrer"
            @click="onPlaySource(lastWatchedAppearance, resumePrimarySource)"
            class="px-2.5 py-1.5 rounded-lg bg-sky-500/20 hover:bg-sky-500/30 border border-sky-400/45 text-sky-100 text-xs font-semibold inline-flex items-center justify-center transition"
            title="不重置进度，交给 B站 App 自动接上次播放秒数"
          >
            B站续播
          </a>
          <!-- 桌面端：直接从精准断点或起点续播 -->
          <a
            v-else-if="resumeHref && lastWatchedAppearance && resumePrimarySource"
            :href="resumeHref"
            :target="biliTarget"
            rel="noopener noreferrer"
            referrerpolicy="no-referrer"
            @click="onPlaySource(lastWatchedAppearance, resumePrimarySource)"
            class="px-2.5 py-1.5 rounded-lg bg-sky-500/20 hover:bg-sky-500/30 border border-sky-400/45 text-sky-100 text-xs font-semibold inline-flex items-center justify-center transition"
          >
            {{ effectiveExact ? '断点续播' : '重看此场' }}
          </a>

          <a
            v-if="nextEpisodeTarget"
            :href="nextEpisodeTarget.href"
            :target="biliTarget"
            rel="noopener noreferrer"
            referrerpolicy="no-referrer"
            @click="onPlaySource(nextEpisodeTarget.appearance, nextEpisodeTarget.source)"
            class="px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold inline-flex items-center justify-center gap-1 shadow-sm shadow-emerald-600/25 transition"
            :class="isMobile ? 'col-span-2' : mode === 'modal' ? 'lg:col-span-2' : ''"
          >
            <span>下一场 #{{ nextEpisodeTarget.epNo }}</span>
            <span class="font-mono text-[11px] opacity-90">({{ nextEpisodeTarget.streamDate.slice(5) }})</span>
            <span>→</span>
          </a>
          <span
            v-else
            class="px-2.5 py-1.5 rounded-lg bg-emerald-500/15 border border-emerald-500/30 text-emerald-300 text-xs font-semibold inline-flex items-center justify-center"
            :class="isMobile ? 'col-span-2' : mode === 'modal' ? 'lg:col-span-2' : ''"
          >
            已追平全部场次 ✓
          </span>
        </div>
      </div>

      <GameTimelineFilters
        v-if="mode === 'modal' && !loading && appearances.length > 0"
        sidebar
        :mode="mode"
        :filters="filters"
        :year-stats="yearStats"
        :session-count="allNodes.length"
        :children="children"
        :sub-tags="subTags"
        @change="updateFilters"
      />
    </aside>

    <!-- 右侧场次主区（桌面弹窗占满全高：精简工具栏 + 瘦身热力尺 + 超大场次滚动列表） -->
    <section
      :class="
        mode === 'modal'
          ? 'flex-1 min-w-0 min-h-0 flex flex-col overflow-hidden'
          : 'flex flex-col'
      "
    >
      <!-- 4. 控制栏：排序 + 色标图例 + 片源偏好 + 光轨/热力尺单选（桌面弹窗右侧始终挂载关闭与详情页按钮） -->
      <div
        v-if="mode === 'modal' || (!loading && appearances.length > 0)"
        class="py-2 bg-slate-950/85 border-b border-slate-800 space-y-2 shrink-0"
        :class="mode === 'modal' ? 'px-4 sm:px-5' : 'px-3.5 sm:px-5'"
      >
        <div class="flex flex-wrap items-center justify-between gap-2">
          <!-- 排序切换 -->
          <div
            v-if="!loading && appearances.length > 0"
            class="inline-flex items-center bg-slate-900 border border-slate-800 rounded-lg p-0.5 text-xs"
          >
            <button
              type="button"
              @click="setSort('asc')"
              class="px-2.5 py-1 rounded-md transition cursor-pointer whitespace-nowrap"
              :class="sortBy === 'asc' ? 'bg-slate-800 text-sky-300 font-semibold' : 'text-slate-400 hover:text-slate-200'"
            >
              从头追更 ↑
            </button>
            <button
              type="button"
              @click="setSort('desc')"
              class="px-2.5 py-1 rounded-md transition cursor-pointer whitespace-nowrap"
              :class="sortBy === 'desc' ? 'bg-slate-800 text-sky-300 font-semibold' : 'text-slate-400 hover:text-slate-200'"
            >
              最新 ↓
            </button>
            <button
              type="button"
              @click="setSort('duration')"
              class="px-2.5 py-1 rounded-md transition cursor-pointer whitespace-nowrap"
              :class="sortBy === 'duration' ? 'bg-slate-800 text-sky-300 font-semibold' : 'text-slate-400 hover:text-slate-200'"
            >
              最长
            </button>
          </div>
          <div v-else class="text-xs text-slate-400">
            {{ loading ? '正在加载场次时间线...' : '暂无场次记录' }}
          </div>

          <!-- 右侧操作组：片源色标图例 + 偏好源 + 光轨/热力尺单选 + 桌面弹窗详情页/关闭按钮 -->
          <div class="flex flex-wrap items-center gap-1.5 sm:gap-2 ml-auto">
            <!-- 片源颜色图例：绿=官方、蓝=纯净版、橙=弹幕版 -->
            <span
              v-if="!loading && appearances.length > 0"
              class="inline-flex items-center gap-2 px-2 py-1 rounded-full bg-slate-900/90 border border-slate-800 text-[10.5px] text-slate-400 select-none"
              title="跳转按钮显示对应 UP 主名，并用颜色区分版本"
            >
              <span class="inline-flex items-center gap-1"><i class="w-2 h-2 rounded-full bg-emerald-500 inline-block" />官方</span>
              <span class="inline-flex items-center gap-1"><i class="w-2 h-2 rounded-full bg-sky-400 inline-block" />纯净版</span>
              <span class="inline-flex items-center gap-1"><i class="w-2 h-2 rounded-full bg-amber-400 inline-block" />弹幕版</span>
            </span>

            <select
              v-if="!loading && appearances.length > 0"
              :value="preferredSource"
              @change="onChangePrefSource"
              aria-label="片源偏好"
              class="px-2 py-1 rounded-lg bg-slate-900 border border-slate-800 text-[11.5px] text-slate-300 outline-none focus:border-sky-400 cursor-pointer shrink-0"
              :class="mode === 'modal' ? 'hidden lg:inline-block' : 'hidden sm:inline-block'"
            >
              <option value="auto">偏好：自动</option>
              <option value="official">偏好：官方</option>
              <option value="clean">偏好：纯净版</option>
              <option value="danmaku">偏好：弹幕版</option>
            </select>

            <!-- 视图风格单选（🌌 光轨 vs 🎛️ 热力尺，切换即静默上报匿名去重偏好） -->
            <div
              v-if="!loading && appearances.length > 0"
              role="radiogroup"
              aria-label="场次时间线视图切换"
              class="inline-flex items-center p-0.5 rounded-lg bg-slate-950 border border-sky-400/35 text-xs gap-0.5"
            >
              <button
                type="button"
                role="radio"
                :aria-checked="viewMode === 'rail'"
                @click="setTimelineViewMode('rail')"
                class="px-2.5 py-1 rounded-md inline-flex items-center gap-1.5 transition cursor-pointer whitespace-nowrap"
                :class="
                  viewMode === 'rail'
                    ? 'bg-sky-500/25 text-sky-100 font-semibold shadow-sm'
                    : 'text-slate-400 hover:text-slate-200'
                "
              >
                <span
                  class="w-1.5 h-1.5 rounded-full border"
                  :class="viewMode === 'rail' ? 'bg-sky-400 border-sky-200' : 'border-slate-500'"
                />
                <span>光轨</span>
              </button>
              <button
                type="button"
                role="radio"
                :aria-checked="viewMode === 'heatmap'"
                @click="setTimelineViewMode('heatmap')"
                class="px-2.5 py-1 rounded-md inline-flex items-center gap-1.5 transition cursor-pointer whitespace-nowrap"
                :class="
                  viewMode === 'heatmap'
                    ? 'bg-emerald-500/25 text-emerald-100 font-semibold shadow-sm'
                    : 'text-slate-400 hover:text-slate-200'
                "
              >
                <span
                  class="w-1.5 h-1.5 rounded-full border"
                  :class="viewMode === 'heatmap' ? 'bg-emerald-400 border-emerald-200' : 'border-slate-500'"
                />
                <span>热力尺</span>
              </button>
            </div>

            <!-- 桌面宽屏弹窗的详情页入口与关闭按钮 -->
            <template v-if="mode === 'modal'">
              <RouterLink
                :to="`/games/${game.id}`"
                title="独立详情页打开"
                class="hidden lg:inline-flex px-2.5 h-7 rounded-full bg-slate-900 hover:bg-slate-800 text-slate-300 hover:text-white text-xs items-center gap-1 border border-slate-700/80 transition"
              >
                <span>详情页</span>
                <ArrowUpRight class="w-3.5 h-3.5" />
              </RouterLink>
              <button
                type="button"
                @click="emit('close')"
                aria-label="关闭"
                class="hidden lg:flex w-7 h-7 rounded-full bg-slate-900 hover:bg-slate-800 text-slate-300 hover:text-white items-center justify-center cursor-pointer border border-slate-700/80 transition"
              >
                <X class="w-4 h-4" />
              </button>
            </template>
          </div>
        </div>

        <GameTimelineFilters
          v-if="!loading && appearances.length > 0"
          :mode="mode"
          :filters="filters"
          :year-stats="yearStats"
          :session-count="allNodes.length"
          :children="children"
          :sub-tags="subTags"
          @change="updateFilters"
        />
      </div>

      <!-- 预估筛选条骨架占位 -->
      <div
        v-else-if="loading && expectFilterBar"
        class="px-3.5 sm:px-5 py-3 bg-slate-950/80 border-b border-slate-800 shrink-0 flex items-center gap-2 animate-pulse"
      >
        <div class="h-5 w-20 rounded bg-slate-800/80" />
        <div class="h-6 w-16 rounded-full bg-slate-800/90" />
        <div class="h-6 w-20 rounded-full bg-slate-800/75" />
      </div>

      <GameSessionHeatmap
        v-if="!loading && viewMode === 'heatmap' && allNodes.length > 0"
        :key="game.id"
        v-model:collapsed="heatmapCollapsed"
        :mode="mode"
        :nodes="allNodes"
        :last-node="lastWatchedNode"
        :selected-key="selectedNodeKey"
        :watched-keys="watchedNodeKeys"
        @locate="scrollToNodeKey"
      />

      <!-- 批量「已看至此」撤回条 -->
      <div
        v-if="undoNotice"
        class="py-2 bg-emerald-950/75 border-b border-emerald-500/35 text-xs text-emerald-100 flex items-center justify-between gap-3 shrink-0"
        :class="mode === 'modal' ? 'px-5' : 'px-3.5 sm:px-5'"
      >
        <span>✓ {{ undoNotice.text }}</span>
        <button
          type="button"
          @click="applyUndoMarkEarlier"
          class="px-2.5 py-0.5 rounded-md bg-emerald-500/25 hover:bg-emerald-500/40 border border-emerald-400/45 text-emerald-100 font-semibold transition cursor-pointer shrink-0"
        >
          撤销
        </button>
      </div>

      <!-- 6. 霓虹光轨时间线场次列表（方案 1 & 方案 2 共享列表，切换零跳动） -->
      <div
        ref="listRef"
        :class="mode === 'modal' ? 'flex-1 overflow-y-auto px-4 sm:px-5 py-3.5' : 'px-3 sm:px-5 py-3.5'"
      >
      <!-- 骨架卡 -->
      <template v-if="loading">
        <div class="space-y-3">
          <div
            v-for="n in skeletonCount"
            :key="'sk-' + n"
            class="p-3.5 rounded-xl bg-slate-950/75 border border-slate-800/90 space-y-2.5 animate-pulse"
          >
            <div class="flex items-center justify-between gap-2">
              <div class="flex items-center gap-2">
                <div class="h-4 w-10 rounded bg-slate-800" />
                <div class="h-4 w-24 rounded bg-slate-800" />
                <div class="h-4 w-28 rounded bg-slate-800/80" />
              </div>
              <div class="h-5 w-16 rounded bg-slate-800/70" />
            </div>
            <div class="flex items-center gap-2">
              <div class="h-8 w-36 rounded-lg bg-slate-800/90" />
              <div class="h-8 w-24 rounded-lg bg-slate-800/70" />
              <div class="h-8 w-24 rounded-lg bg-slate-800/70" />
            </div>
          </div>
        </div>
      </template>

      <div v-else-if="filteredNodes.length === 0" class="text-center py-10 text-sm text-slate-400">
        {{ filters.onlyUnwatched ? '🎉 筛选范围内的场次已全部看完！' : '暂无符合条件的已采纳直播时间段记录' }}
      </div>

      <template v-else>
        <div v-for="(node, idx) in visibleNodes" :key="node.key">
          <!-- 年份荧光分隔线 -->
          <div
            v-if="shouldShowYearDivider(idx)"
            class="flex items-center gap-2.5"
            :class="idx === 0 ? 'mb-2.5' : 'mt-4 mb-2.5'"
          >
            <span class="font-mono text-xs font-extrabold px-2.5 py-0.5 rounded-full bg-gradient-to-r from-sky-500/20 to-emerald-500/15 border border-sky-400/45 text-sky-100">
              {{ node.year }}
            </span>
            <span class="flex-1 h-px bg-gradient-to-r from-sky-400/40 to-transparent" />
            <span class="font-mono text-[11px] text-slate-400">
              {{ visibleYearMap[node.year]?.count || 0 }} 场 · {{ formatHours(visibleYearMap[node.year]?.duration || 0) }}
            </span>
          </div>

          <GameSessionCard
            :game-id="game.id"
            :node="node"
            :show-date="sortBy === 'duration'"
            :flashing="flashingKey === node.key"
            :watched="watchedNodeKeys.has(node.key)"
            :watched-uuid-set="watchedUuidSet"
            :last-uuid="watchRecord?.last_segment_uuid"
            :effective-exact="effectiveExact"
            :preferred-source="preferredSource"
            :feedback-open="openFeedbackKeys.has(node.key)"
            @play="(appearance, source) => onPlaySource(appearance, source, 'version_select')"
            @toggle-watched="onToggleNodeWatched"
            @mark-earlier="onMarkEarlierWatched"
            @toggle-feedback="toggleFeedbackPanel"
          />
        </div>

        <!-- 分批加载更多 -->
        <button
          v-if="remainingCount > 0"
          type="button"
          @click="loadMore"
          class="w-full mt-2 py-2.5 rounded-xl bg-slate-800/70 hover:bg-slate-800 border border-dashed border-slate-700 hover:border-sky-400/60 text-xs font-semibold text-slate-300 hover:text-white transition cursor-pointer"
        >
          加载更多场次（已显示 {{ visibleNodes.length }} / {{ filteredNodes.length }}，剩余 {{ remainingCount }} 场）
        </button>

        <!-- 本游戏第三方录播汇总致谢 -->
        <div
          v-if="allThirdPartyCredits.length > 0"
          class="mt-3 px-3.5 py-2.5 rounded-xl bg-slate-950/50 border border-slate-800/70 flex flex-wrap items-center justify-between gap-2 text-[11px] text-slate-400"
        >
          <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
            <span class="text-slate-500">本页第三方录播由以下 B站 UP 主录制留档：</span>
            <template v-for="(credit, cIdx) in allThirdPartyCredits" :key="credit.owner_mid || credit.owner_name">
              <span v-if="cIdx > 0" class="text-slate-700">·</span>
              <a
                v-if="credit.space_url"
                :href="credit.space_url"
                target="_blank"
                rel="noopener noreferrer"
                referrerpolicy="no-referrer"
                class="inline-flex items-center gap-1 text-sky-300 hover:text-sky-200 hover:underline font-medium"
              >
                <span>{{ credit.owner_name }}</span>
                <ExternalLink class="w-3 h-3 opacity-80" />
              </a>
              <span v-else class="text-slate-300">{{ credit.owner_name }}</span>
            </template>
          </div>
          <span class="text-slate-500">点击直达 UP 主页</span>
        </div>
      </template>
      </div>
    </section>

    <!-- 跨设备进度导出/导入弹窗 -->
    <WatchProgressSyncModal :open="showSyncModal" @close="showSyncModal = false" />
  </div>
</template>
