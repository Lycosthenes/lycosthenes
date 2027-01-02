<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch, watchEffect } from 'vue'
import { ArrowLeft, ArrowLeftRight, Ellipsis, ExternalLink, Play, Search, SlidersHorizontal, X } from 'lucide-vue-next'
import { useGameTimeline, type GameTimelineProps } from '../../composables/games/useGameTimeline'
import { defaultFilters } from '../../composables/games/useTimelineFilters'
import { getBiliLinkTarget, isMobileDevice } from '../../utils/biliLink'
import { sampleCoverTint } from '../../utils/coverTint'
import { formatHours, formatTimestamp } from '../../utils/format'
import { parsePlatforms, subKindBadge } from '../../utils/gameMeta'
import GameActionSheet from './GameActionSheet.vue'
import GamePlatformBadge from './GamePlatformBadge.vue'
import GameTimelineFilters from './GameTimelineFilters.vue'
import MobileSessionRow from './MobileSessionRow.vue'
import WatchProgressSyncModal from './WatchProgressSyncModal.vue'

const props = defineProps<GameTimelineProps>()
const emit = defineEmits<{ back: [] }>()
const {
  rootRef, allNodes, yearStats, totalDurationSec, allThirdPartyCredits,
  filters, updateFilters, sortBy, selectSort, filteredNodes, visibleNodes,
  remainingCount, visibleYearMap, shouldShowYearDivider, loadMore,
  watchRecord, effectiveExact, watchedUuidSet, watchedNodeKeys, watchedSessionsCount,
  lastWatchedNode, lastWatchedAppearance, locateLastWatched, flashingKey,
  resumePrimarySource, resumeHref, mobileNativeResumeHref, nextEpisodeTarget,
  onPlaySource, onToggleNodeWatched, onMarkEarlierWatched, undoNotice, applyUndoMarkEarlier,
} = useGameTimeline(props, 'page')

const native = isMobileDevice()
const target = getBiliLinkTarget()
const showSync = ref(false)
const sheet = ref<'filters' | 'info' | null>(null)
const draft = ref(defaultFilters())
const filterCount = computed(() => {
  const { year, child, subTag, onlyUnwatched } = filters.value
  return [year !== 'all', child !== 'all', subTag, onlyUnwatched].filter(Boolean).length
})
const searching = ref(false)
const searchInput = ref<HTMLInputElement | null>(null)
const nav = ref<HTMLElement | null>(null)
const resultsStart = ref<HTMLElement | null>(null)
const compact = ref(false)
const heroTitle = ref<HTMLElement | null>(null)
const coverTint = ref<string>()
const barColor = computed(() => compact.value || !coverTint.value ? '#060e1c' : coverTint.value)
watch(() => props.game.header_image, () => { coverTint.value = undefined })

// 部分 Safari 版本从页面底色取色。离开场次页时恢复原色，避免影响游戏馆。
watchEffect((onCleanup) => {
  const style = document.body.style
  const previous = style.backgroundColor
  style.backgroundColor = barColor.value
  onCleanup(() => { style.backgroundColor = previous })
})

const durationLabel = computed(() => {
  const sec = totalDurationSec.value
  return sec >= 3600
    ? (sec / 3600).toLocaleString('zh-CN', { minimumFractionDigits: 1, maximumFractionDigits: 1 }) + ' 小时'
    : formatHours(sec)
})

function updateTitle() {
  if (!heroTitle.value || !nav.value) return
  compact.value = heroTitle.value.getBoundingClientRect().top <= nav.value.offsetHeight
}

onMounted(() => {
  updateTitle()
  window.addEventListener('scroll', updateTitle, { passive: true })
  window.addEventListener('resize', updateTitle)
})
onUnmounted(() => {
  window.removeEventListener('scroll', updateTitle)
  window.removeEventListener('resize', updateTitle)
})

// 只在已经滚过工具栏时回到首个结果，保留首屏的封面和继续观看入口。
function showResults() {
  if (!resultsStart.value || !nav.value) return
  const offset = resultsStart.value.getBoundingClientRect().top - nav.value.offsetHeight
  if (offset < 0) window.scrollBy(0, offset)
}

function changeSort(option: 'time' | 'duration') {
  selectSort(option)
  showResults()
}

function toggleSearch() {
  searching.value = !searching.value
  if (searching.value) nextTick(() => searchInput.value?.focus({ preventScroll: true }))
  else updateFilters({ keyword: '' })
  showResults()
}

function openFilters() {
  draft.value = { ...filters.value }
  sheet.value = 'filters'
}

function applyFilters() {
  const { year, child, subTag, onlyUnwatched } = draft.value
  updateFilters({ year, child, subTag, onlyUnwatched })
  sheet.value = null
  nextTick(showResults)
}
</script>

<template>
  <div ref="rootRef" class="mobile-sessions mx-auto min-h-dvh max-w-3xl bg-[#060e1c] pb-[max(3rem,env(safe-area-inset-bottom))] text-slate-100">
    <Teleport to="head">
      <meta name="theme-color" :content="barColor" />
    </Teleport>
    <div
      ref="nav"
      class="session-nav sticky top-0 z-30 flex items-center justify-between gap-3 px-[18px] transition-colors"
      :class="compact && 'bg-[#060e1c]/95 backdrop-blur-md'"
      :style="{ '--bar-color': barColor }"
    >
      <button type="button" aria-label="返回" title="返回" class="nav-icon" @click="emit('back')">
        <ArrowLeft class="size-[22px]" />
      </button>
      <div v-if="compact" class="min-w-0 flex-1">
        <div class="truncate text-[15px] font-semibold">{{ game.name }}</div>
        <div v-if="allNodes.length" class="text-[11px] text-slate-400">已看 {{ watchedSessionsCount }} / {{ allNodes.length }} 场</div>
      </div>
      <a
        v-if="compact && nextEpisodeTarget"
        :href="nextEpisodeTarget.href"
        :target="target"
        rel="noopener noreferrer"
        class="inline-flex min-h-11 shrink-0 items-center gap-1 text-xs font-medium text-emerald-300"
        @click="onPlaySource(nextEpisodeTarget.appearance, nextEpisodeTarget.source, 'next')"
      >
        <Play class="size-3.5 fill-current" />下一场 #{{ nextEpisodeTarget.epNo }}
      </a>
      <button type="button" aria-label="游戏信息与进度" class="nav-icon" @click="sheet = 'info'">
        <Ellipsis class="size-[22px]" />
      </button>
    </div>

    <div class="cover relative flex flex-col justify-end overflow-hidden px-[18px] pb-6" :style="{ backgroundColor: game.color }">
      <img
        v-if="game.header_image" :key="game.header_image"
        :src="game.header_image" alt="" fetchpriority="high"
        class="absolute inset-0 size-full object-cover"
        @load="coverTint = sampleCoverTint($event.target as HTMLImageElement)"
        @error="($event.target as HTMLImageElement).hidden = true"
      />
      <div class="cover-shade absolute inset-0" />
      <h1 ref="heroTitle" :class="{ 'opacity-0': compact }" class="relative text-[28px] font-bold leading-tight tracking-wide text-white [overflow-wrap:anywhere]">{{ game.name }}</h1>
      <div class="relative mt-1.5 flex flex-wrap items-center gap-x-2.5 text-[13px] tabular-nums text-slate-300">
        <span>{{ allNodes.length }} 场</span><span class="text-slate-500">·</span>
        <span>{{ durationLabel }}</span>
        <template v-if="yearStats.span"><span class="text-slate-500">·</span><span>{{ yearStats.span }}</span></template>
      </div>
    </div>

    <div v-if="watchRecord && lastWatchedNode" class="mx-[18px] mb-2 rounded-2xl border border-sky-300/15 bg-sky-400/5 px-3.5 py-2">
      <div class="flex items-center justify-between gap-2 text-xs text-slate-300">
        <span>上次看到 #{{ lastWatchedNode.epNo }} · {{ watchRecord.last_stream_date }}</span>
        <span>已看 {{ watchedSessionsCount }}/{{ allNodes.length }}</span>
      </div>
      <div class="mt-1 flex flex-wrap items-center gap-x-4 text-[13px] font-semibold">
        <a
          v-if="lastWatchedAppearance && resumePrimarySource"
          :href="native ? mobileNativeResumeHref : resumeHref"
          :target="target"
          rel="noopener noreferrer"
          class="inline-flex min-h-11 items-center gap-1.5 text-sky-300"
          @click="onPlaySource(lastWatchedAppearance, resumePrimarySource, native ? 'native_resume' : 'resume')"
        >
          <Play class="size-3.5 fill-current" />{{ native ? 'B站续播' : '继续观看' }}
          <span v-if="effectiveExact && !native">{{ formatTimestamp(effectiveExact.sec) }}</span>
        </a>
        <button type="button" class="min-h-11 text-slate-300" @click="locateLastWatched">定位该场</button>
        <a
          v-if="nextEpisodeTarget"
          :href="nextEpisodeTarget.href"
          :target="target"
          rel="noopener noreferrer"
          class="ml-auto inline-flex min-h-11 items-center text-emerald-300"
          @click="onPlaySource(nextEpisodeTarget.appearance, nextEpisodeTarget.source, 'next')"
        >下一场 #{{ nextEpisodeTarget.epNo }}</a>
      </div>
    </div>

    <div ref="resultsStart" aria-hidden="true" />
    <div v-if="allNodes.length" class="session-tools sticky z-20 border-b border-slate-700/60 bg-[#060e1c] px-[18px] text-sm text-slate-300">
      <div class="flex h-[54px] items-center justify-between gap-2">
        <div role="group" aria-label="场次排序" class="flex h-full items-stretch gap-4">
          <button type="button" class="sort" :aria-pressed="sortBy !== 'duration'" @click="changeSort('time')">按时间排序 {{ sortBy === 'asc' ? '↑' : '↓' }}</button>
          <button type="button" class="sort" :aria-pressed="sortBy === 'duration'" @click="changeSort('duration')">最长</button>
        </div>
        <div class="flex items-center gap-2">
          <button type="button" aria-label="搜索场次" :aria-expanded="searching" class="grid size-11 place-items-center aria-expanded:text-sky-300" @click="toggleSearch">
            <Search class="size-[19px]" />
          </button>
          <button type="button" class="relative inline-flex min-h-11 items-center gap-1.5" :class="{ 'text-sky-300': filterCount }" @click="openFilters">
            <SlidersHorizontal class="size-[17px]" />筛选
            <span v-if="filterCount" class="absolute -right-2 top-0 grid size-4 place-items-center rounded-full bg-sky-300 text-[10px] font-bold text-slate-950">{{ filterCount }}</span>
          </button>
        </div>
      </div>
      <div v-if="searching" class="mb-3 flex items-center rounded-xl bg-white/5 pl-3">
        <input
          ref="searchInput"
          type="search"
          aria-label="搜索日期、期号或备注"
          placeholder="搜索日期、#期号或备注"
          enterkeyhint="search"
          class="h-11 min-w-0 flex-1 text-base text-white outline-none placeholder:text-sm"
          :value="filters.keyword"
          @input="updateFilters({ keyword: ($event.target as HTMLInputElement).value }); showResults()"
          @keydown.enter="searchInput?.blur()"
          @keydown.esc="toggleSearch"
        />
        <button type="button" aria-label="关闭搜索" class="grid size-11 place-items-center" @click="toggleSearch"><X class="size-4" /></button>
      </div>
    </div>

    <div v-if="!filteredNodes.length" class="px-4 py-14 text-center text-sm text-slate-400">
      <p>{{ allNodes.length ? '没有符合条件的场次' : '暂无场次记录' }}</p>
      <button v-if="allNodes.length" type="button" class="min-h-11 text-sky-300" @click="updateFilters(defaultFilters())">清空筛选和搜索</button>
    </div>
    <template v-for="(node, idx) in visibleNodes" :key="node.key">
      <div v-if="shouldShowYearDivider(idx)" class="flex h-10 items-center justify-between bg-[#0c182a] px-[18px] text-xs text-slate-400">
        <h2 class="text-[13px] font-semibold text-slate-200">{{ node.year }} 年</h2>
        <span>{{ visibleYearMap[node.year].count }} 场　·　{{ formatHours(visibleYearMap[node.year].duration) }}</span>
      </div>
      <MobileSessionRow
        class="mx-[18px]"
        :class="{ 'bg-sky-400/10 ring-2 ring-sky-300/60 rounded-lg': flashingKey === node.key }"
        :node="node"
        :game-id="game.id"
        :show-year="sortBy === 'duration'"
        :watched="watchedNodeKeys.has(node.key)"
        :watched-uuid-set="watchedUuidSet"
        :last-uuid="watchRecord?.last_segment_uuid"
        :exact="effectiveExact"
        @play="(appearance, source) => onPlaySource(appearance, source, 'select')"
        @toggle-watched="onToggleNodeWatched"
        @mark-earlier="onMarkEarlierWatched"
      />
    </template>
    <button v-if="remainingCount > 0" type="button" class="mt-3 min-h-12 w-full text-sm font-semibold text-sky-300" @click="loadMore">
      加载更多场次（剩余 {{ remainingCount }} 场）
    </button>
    <div v-if="undoNotice" role="status" class="fixed bottom-[max(1rem,env(safe-area-inset-bottom))] left-4 right-4 z-40 mx-auto flex max-w-md items-center justify-between gap-3 rounded-xl border border-emerald-400/30 bg-emerald-950 px-4 text-sm text-emerald-100 shadow-xl">
      <span>{{ undoNotice.text }}</span>
      <button type="button" class="min-h-12 shrink-0 font-bold" @click="applyUndoMarkEarlier">撤销</button>
    </div>

    <GameActionSheet v-if="sheet === 'filters'" title="筛选场次" @close="sheet = null">
      <GameTimelineFilters
        layout="sheet"
        :filters="draft"
        :year-stats="yearStats"
        :session-count="allNodes.length"
        :children="children"
        :sub-tags="subTags"
        @change="Object.assign(draft, $event)"
      />
      <template #footer>
        <button type="button" class="min-h-11 flex-1 rounded-xl bg-white/5 text-sm" @click="draft = defaultFilters()">重置</button>
        <button type="button" class="min-h-11 flex-[2] rounded-xl bg-sky-300 text-sm font-bold text-slate-950" @click="applyFilters">应用筛选</button>
      </template>
    </GameActionSheet>
    <GameActionSheet v-if="sheet === 'info'" :title="game.name" @close="sheet = null">
      <div class="space-y-3 text-sm text-slate-300">
        <p v-if="game.parent">隶属 {{ game.parent.name }} · {{ subKindBadge(game.sub_kind) }}</p>
        <p v-if="game.name_en && game.name_en !== game.name">{{ game.name_en }}</p>
        <div class="flex flex-wrap items-center gap-2">
          <GamePlatformBadge v-for="pf in parsePlatforms(game.platforms, game.steam_appid)" :key="pf" :platform="pf" variant="detail" />
          <a v-if="game.steam_appid" :href="`https://store.steampowered.com/app/${game.steam_appid}`" target="_blank" rel="noopener noreferrer" class="inline-flex items-center gap-1 text-sky-300">Steam <ExternalLink class="size-3" /></a>
          <a v-if="game.bangumi_id" :href="`https://bgm.tv/subject/${game.bangumi_id}`" target="_blank" rel="noopener noreferrer" class="inline-flex items-center gap-1 text-sky-300">Bangumi <ExternalLink class="size-3" /></a>
        </div>
        <p>{{ allNodes.length }} 场 · {{ appearances.length }} 段 · 已看 {{ watchedSessionsCount }} 场</p>
        <div v-if="allThirdPartyCredits.length" class="flex flex-wrap gap-2">
          <span>第三方录播致谢</span>
          <template v-for="credit in allThirdPartyCredits" :key="credit.owner_mid || credit.owner_name">
            <a v-if="credit.space_url" :href="credit.space_url" target="_blank" rel="noopener noreferrer" class="text-sky-300">{{ credit.owner_name }}</a>
            <span v-else>{{ credit.owner_name }}</span>
          </template>
        </div>
        <button type="button" class="flex min-h-12 w-full items-center gap-2 border-t border-white/10 text-sky-300" @click="sheet = null; showSync = true">
          <ArrowLeftRight class="size-4" />迁移观看进度
        </button>
      </div>
    </GameActionSheet>
    <WatchProgressSyncModal :open="showSync" @close="showSync = false" />
  </div>
</template>

<style scoped>
.mobile-sessions {
  --nav-height: calc(60px + var(--safe-top));
}
.session-nav {
  height: var(--nav-height);
  padding-top: var(--safe-top);
  margin-bottom: calc(-1 * var(--nav-height));
  /* 标签页在状态栏下方开始绘制，顶边与浏览器同色。能延伸到刘海下时保留原图。 */
  background-image: linear-gradient(var(--bar-color), transparent);
  background-repeat: no-repeat;
  background-size: 100% max(0px, calc(40px - var(--safe-top)));
}
.session-nav::before {
  content: '';
  position: absolute;
  inset: 0 0 auto;
  height: var(--safe-top);
  background: linear-gradient(#02061780, transparent);
  pointer-events: none;
}
.nav-icon {
  display: grid;
  place-items: center;
  width: 44px;
  height: 44px;
  flex-shrink: 0;
  border-radius: 50%;
  background: #060e1c9e;
  backdrop-filter: blur(10px);
}
.cover {
  /* 封面从屏幕顶边开始，仅文字和操作避开刘海，短标题复用原有留白。 */
  min-height: 184px;
  padding-top: calc(var(--nav-height) + 12px);
}
.cover-shade {
  background: linear-gradient(0deg, #060e1c, #060e1cdd 19%, #060e1c77 52%, #02061744),
    linear-gradient(90deg, #02061780, transparent);
}
.session-tools {
  top: var(--nav-height);
}
.sort {
  border-bottom: 2px solid transparent;
  min-width: 44px;
}
.sort[aria-pressed="true"] {
  border-color: #6ad4ff;
  color: #6ad4ff;
  font-weight: 650;
}
</style>
