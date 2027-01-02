<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, watch } from 'vue'
import { ArrowLeftRight, Clock, ExternalLink, Play, X } from 'lucide-vue-next'
import { useGameTimeline, type GameTimelineProps } from '../../composables/games/useGameTimeline'
import { formatHours, formatTimestamp } from '../../utils/format'
import { getBiliLinkTarget } from '../../utils/biliLink'
import { parsePlatforms, subKindBadge } from '../../utils/gameMeta'
import GamePlatformBadge from './GamePlatformBadge.vue'
import SegmentedControl from '../ui/SegmentedControl.vue'
import { formatRelativeWatchTime } from '../../utils/watchHistory'
import GameSessionCard from './GameSessionCard.vue'
import GameTimelineFilters from './GameTimelineFilters.vue'
import WatchProgressSyncModal from './WatchProgressSyncModal.vue'

const props = defineProps<GameTimelineProps>()
const emit = defineEmits<{ close: [] }>()
const biliTarget = getBiliLinkTarget()
const {
  allNodes, rootRef, flashingKey, locateLastWatched, totalDurationSec, allThirdPartyCredits,
  watchRecord, effectiveExact, watchedUuidSet, watchedNodeKeys,
  watchedSessionsCount, lastWatchedNode, lastWatchedAppearance,
  resumePrimarySource, resumeHref, nextEpisodeTarget,
  onPlaySource, onToggleNodeWatched, onMarkEarlierWatched, undoNotice, applyUndoMarkEarlier,
  filters, updateFilters, sortBy, selectSort, yearStats, filteredNodes, visibleNodes,
  remainingCount, visibleYearMap, shouldShowYearDivider, loadMore,
} = useGameTimeline(props, 'modal')

const sortOptions = computed(() => [
  { value: 'time', label: sortBy.value === 'asc' ? '按时间排序 ↑' : '按时间排序 ↓' },
  { value: 'duration', label: '最长' },
] as const)

const openFeedbackKeys = ref<Set<string>>(new Set())
const showSyncModal = ref(false)
const imgFailed = ref(false)

const listRef = ref<HTMLElement | null>(null)

function sortSessions(option: 'time' | 'duration') {
  selectSort(option)
  if (listRef.value) listRef.value.scrollTop = 0
}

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

watch(
  () => props.game.id,
  () => {
    openFeedbackKeys.value = new Set()
    imgFailed.value = false
  }
)

watch(
  () => props.game.header_image,
  () => {
    imgFailed.value = false
  }
)

const watchProgressPct = computed(() => {
  if (!allNodes.value.length) return 0
  return Math.round((watchedSessionsCount.value / allNodes.value.length) * 100)
})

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

// 零重排 FLIP（桌面弹窗打开时高度顺滑舒展）
watch(
  [
    () => props.loading,
    () => filteredNodes.value.length,
    () => props.children.length,
    () => props.subTags.length,
  ],
  async (newVals, oldVals) => {
    if (prefersReducedMotion) return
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
})
</script>

<template>
  <div
    ref="rootRef"
    class="game-modal-panel w-full max-w-6xl rounded-2xl bg-slate-900 border border-slate-800 shadow-2xl overflow-hidden max-h-[90vh] lg:h-[90vh] flex flex-col lg:flex-row"
  >
    <!-- 左侧概览与筛选栏 -->
    <aside
      class="w-full lg:w-[316px] xl:w-[332px] shrink-0 lg:border-r lg:border-slate-800 lg:bg-slate-950/65 max-h-[42vh] lg:max-h-none overflow-y-auto flex flex-col"
    >
      <!-- 1. 顶部海报头图 -->
      <div
        class="relative bg-slate-950 shrink-0 overflow-hidden h-32 sm:h-36 lg:h-36"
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

        <div class="lg:hidden absolute top-3 right-3 z-10">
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
          class="absolute bottom-3 flex items-end justify-between gap-3 z-10 left-4 right-4"
        >
          <div class="min-w-0 flex-1">
            <div v-if="game.parent" class="text-[11px] text-emerald-300 mb-0.5">
              隶属 {{ game.parent.name }} · {{ subKindBadge(game.sub_kind) }}
            </div>
            <h2 class="text-lg sm:text-xl font-bold text-white leading-snug line-clamp-2">
              {{ game.name }}
            </h2>
            <div class="text-[11.5px] text-slate-300 mt-1 flex flex-wrap items-center gap-1.5 sm:gap-2">
              <GamePlatformBadge
                v-for="pf in parsePlatforms(game.platforms, game.steam_appid)"
                :key="pf"
                :platform="pf"
                variant="detail"
              />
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
        class="py-2.5 bg-slate-950/70 border-b border-slate-800/85 text-xs text-slate-300 shrink-0 px-4 flex flex-wrap items-center justify-between gap-2 lg:flex-col lg:items-stretch lg:gap-2"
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
            class="flex items-center gap-2 lg:flex-1"
            title="本游戏追更进度（策略 2：切到下一场自动标前一场为已看，也可手动勾选）"
          >
            <div
              class="h-1.5 rounded-full bg-slate-800 overflow-hidden w-16 sm:w-20 lg:flex-1 lg:w-auto"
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

      <!-- 3. 上次观看 / 继续追更卡片 -->
      <div
        v-if="!loading && watchRecord && lastWatchedNode"
        class="border-b border-sky-400/30 bg-gradient-to-r from-sky-500/15 via-emerald-500/10 to-slate-900/90 shrink-0 px-4 py-2.5 flex flex-wrap items-center justify-between gap-2.5 lg:m-3.5 lg:p-3 lg:rounded-xl lg:border lg:border-sky-400/35 lg:flex-col lg:items-stretch lg:gap-2.5"
      >
        <div class="flex items-center gap-2.5 min-w-0 flex-1 lg:flex-none">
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
          class="flex flex-wrap items-center gap-1.5 shrink-0 lg:w-full lg:grid lg:grid-cols-2"
        >
          <button
            type="button"
            @click="locateLastWatched"
            class="px-2.5 py-1.5 rounded-lg bg-slate-900/80 hover:bg-slate-800 border border-slate-700 text-slate-200 text-xs font-medium inline-flex items-center justify-center transition cursor-pointer"
          >
            定位该场
          </button>

          <!-- 桌面端：直接从精准断点或起点续播 -->
          <a
            v-if="resumeHref && lastWatchedAppearance && resumePrimarySource"
            :href="resumeHref"
            :target="biliTarget"
            rel="noopener noreferrer"
            referrerpolicy="no-referrer"
            @click="onPlaySource(lastWatchedAppearance, resumePrimarySource, 'resume')"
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
            @click="onPlaySource(nextEpisodeTarget.appearance, nextEpisodeTarget.source, 'next')"
            class="lg:col-span-2 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold inline-flex items-center justify-center gap-1 shadow-sm shadow-emerald-600/25 transition"
          >
            <span>下一场 #{{ nextEpisodeTarget.epNo }}</span>
            <span class="font-mono text-[11px] opacity-90">({{ nextEpisodeTarget.streamDate.slice(5) }})</span>
            <span>→</span>
          </a>
          <span
            v-else
            class="lg:col-span-2 px-2.5 py-1.5 rounded-lg bg-emerald-500/15 border border-emerald-500/30 text-emerald-300 text-xs font-semibold inline-flex items-center justify-center"
          >
            已追平全部场次 ✓
          </span>
        </div>
      </div>

      <GameTimelineFilters
        v-if="!loading && appearances.length > 0"
        layout="sidebar"
        :filters="filters"
        :year-stats="yearStats"
        :session-count="allNodes.length"
        :children="children"
        :sub-tags="subTags"
        @change="updateFilters"
      />
    </aside>

    <!-- 场次工具栏与列表 -->
    <section
      class="flex-1 min-w-0 min-h-0 flex flex-col overflow-hidden"
    >
      <div
        class="py-2 bg-slate-950/85 border-b border-slate-800 space-y-2 shrink-0 px-4 sm:px-5"
      >
        <div class="flex flex-wrap items-center justify-between gap-2">
          <!-- 排序切换 -->
          <SegmentedControl
            v-if="!loading && appearances.length > 0"
            label="场次排序"
            variant="tabs"
            :model-value="sortBy === 'duration' ? 'duration' : 'time'"
            :options="sortOptions"
            @update:model-value="sortSessions"
          />
          <div v-else class="text-xs text-slate-400">
            {{ loading ? '正在加载场次时间线...' : '暂无场次记录' }}
          </div>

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

            <button
              type="button"
              @click="emit('close')"
              aria-label="关闭"
              class="hidden lg:flex w-7 h-7 rounded-full bg-slate-900 hover:bg-slate-800 text-slate-300 hover:text-white items-center justify-center cursor-pointer border border-slate-700/80 transition"
            >
              <X class="w-4 h-4" />
            </button>
          </div>
        </div>

        <GameTimelineFilters
          v-if="!loading && appearances.length > 0"
          layout="toolbar"
          :filters="filters"
          :year-stats="yearStats"
          :session-count="allNodes.length"
          :children="children"
          :sub-tags="subTags"
          @change="updateFilters"
        />
      </div>

      <!-- 批量「已看至此」撤回条 -->
      <div
        v-if="undoNotice"
        class="py-2 bg-emerald-950/75 border-b border-emerald-500/35 text-xs text-emerald-100 flex items-center justify-between gap-3 shrink-0 px-5"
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

      <!-- 场次列表 -->
      <div
        ref="listRef"
        class="flex-1 overflow-y-auto px-4 sm:px-5 py-3.5"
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
            :feedback-open="openFeedbackKeys.has(node.key)"
            @play="(appearance, source) => onPlaySource(appearance, source, 'select')"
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
