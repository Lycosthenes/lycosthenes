<script setup lang="ts">
import { computed, onActivated, onDeactivated, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  Search,
  Sparkles,
  Film,
  Gamepad2,
  Shuffle,
  CalendarClock,
  LayoutGrid,
  ArrowDownWideNarrow,
  ArrowUpNarrowWide,
  SlidersHorizontal,
  Dices,
  BarChart3,
  X,
  History,
  ArrowLeftRight,
  Play,
} from 'lucide-vue-next'
import { api, type GameAppearance, type GameChildBrief, type GameItem } from '../api/client'
import { useSiteStore } from '../stores/appStore'
import { isMobileViewport } from '../utils/biliLink'
import { getGameRarity, parsePlatforms, shuffleWithSeed, type GameRarityKey } from '../utils/gameMeta'
import { matchLocalGameScore } from '../utils/recentGames'
import {
  formatRelativeWatchTime,
  getRecentWatchRecords,
  removeGameWatchRecord,
  type GameWatchRecord,
} from '../utils/watchHistory'
import GameDetailContent from '../components/games/GameDetailContent.vue'
import HoloGameCard from '../components/games/HoloGameCard.vue'
import GameChronicleTimeline from '../components/games/GameChronicleTimeline.vue'
import RandomClipModal from '../components/games/RandomClipModal.vue'
import WatchProgressSyncModal from '../components/games/WatchProgressSyncModal.vue'

defineOptions({ name: 'GamesGalleryView' })

const router = useRouter()
const isMobile = isMobileViewport()

function shouldUseDetailPage(): boolean {
  return isMobileViewport()
}

const PLATFORM_FILTERS = [
  { key: '', label: '全部平台' },
  { key: 'Steam', label: 'Steam' },
  { key: 'Switch', label: 'Switch' },
  { key: 'PSV', label: 'PSV' },
  { key: 'Xbox', label: 'Xbox' },
  { key: 'PS5', label: 'PS5' },
  { key: 'PS4', label: 'PS4' },
  { key: 'PSP', label: 'PSP' },
  { key: '3DS', label: '3DS' },
  { key: 'NDS', label: 'NDS' },
  { key: 'GBA', label: 'GBA' },
  { key: 'PC', label: 'PC' },
  { key: '手游', label: '手游' },
]

const RARITY_FILTERS: Array<{ key: 'all' | GameRarityKey; label: string; tip: string }> = [
  { key: 'all', label: '全部', tip: '显示全部游戏藏品' },
  { key: 'legend', label: '★ 传说', tip: '累计直播时长 ≥ 100 小时' },
  { key: 'epic', label: '◆ 史诗', tip: '累计直播时长 ≥ 25 小时' },
  { key: 'rare', label: '● 稀有', tip: '累计直播时长 ≥ 5 小时' },
  { key: 'common', label: '○ 体验', tip: '累计直播时长 < 5 小时' },
]

type ViewMode = 'foil' | 'timeline'
type CardSortMode = 'random' | 'recent' | 'hours' | 'sessions'

const allGamesCatalog = ref<GameItem[]>([])
const loading = ref(true)
const DEFAULT_GALLERY_TITLE = '直播游戏陈列馆'
const { siteInfo, ensureSiteInfo } = useSiteStore()
const galleryTitle = computed(() => siteInfo.value?.gallery_title?.trim() || DEFAULT_GALLERY_TITLE)

// 年度报告入口（A3）：按钮常驻，顶部轻量横幅仅在 12 月 15 日及之后展示，且每位访客每年只出现一次
const currentYear = new Date().getFullYear()
const ANNUAL_BANNER_STORAGE_KEY = `biliup_annual_report_banner_seen_${currentYear}`
const showAnnualReportBanner = ref(false)

function evaluateAnnualReportBanner() {
  const now = new Date()
  if (now.getMonth() !== 11 || now.getDate() < 15) return
  try {
    if (localStorage.getItem(ANNUAL_BANNER_STORAGE_KEY)) return
    localStorage.setItem(ANNUAL_BANNER_STORAGE_KEY, '1')
    showAnnualReportBanner.value = true
  } catch {
    // ignore storage errors
  }
}

function dismissAnnualReportBanner() {
  showAnnualReportBanner.value = false
  try {
    localStorage.setItem(ANNUAL_BANNER_STORAGE_KEY, '1')
  } catch {
    // ignore
  }
}
const searchQuery = ref('')
const selectedGenre = ref('')
const selectedPlatform = ref('')
const onlyPlayed = ref(true)
const showMoreFilters = ref(false)

// 视图模式与排序：默认 3D 全息藏品墙 + 随机发现（每次访问自动洗牌，发掘更多玩过的游戏）
const viewMode = ref<ViewMode>('foil')
const sortMode = ref<CardSortMode>('random')
const timelineOrder = ref<'desc' | 'asc'>('desc')
const selectedRarity = ref<'all' | GameRarityKey>('all')
const shuffleSeed = ref<number>(Math.floor(Math.random() * 0x7fffffff) || 1)
const shuffling = ref(false)
const showRandomModal = ref(false)
const randomModalRef = ref<{ warmup?: () => void } | null>(null)

const activeGame = ref<GameItem | null>(null)
const activeAutoLocateLast = ref(false)
const activeChildren = ref<GameChildBrief[]>([])
const activeSubTags = ref<Array<{ tag: string; count: number }>>([])
const appearances = ref<GameAppearance[]>([])
const loadingDetail = ref(false)
const showWatchSyncModal = ref(false)

const recentWatchRecords = computed(() => getRecentWatchRecords(8))

function openFromWatchHistory(rec: GameWatchRecord) {
  if (shouldUseDetailPage()) {
    router.push({ path: `/games/${rec.game_id}`, query: { locate: 'last' } })
    return
  }
  const hit = allGamesCatalog.value.find((g) => g.id === rec.game_id)
  const fallback: GameItem = hit || {
    id: rec.game_id,
    type: 'steam',
    name: rec.game_name || `游戏 #${rec.game_id}`,
    color: '#1e3a8a',
    header_image: rec.header_image,
  }
  void openGameDetail(fallback, { autoLocateLast: true })
}

// 渐进分批挂载（首屏 48 张秒开，向下滚动距底 600px 无感续加载；筛选/搜索仍对全量实时生效）
const RENDER_BATCH_SIZE = 48
const renderedCount = ref(RENDER_BATCH_SIZE)
const loadMoreSentinelRef = ref<HTMLElement | null>(null)
let loadMoreObserver: IntersectionObserver | null = null

function setupLoadMoreObserver() {
  if (loadMoreObserver) {
    loadMoreObserver.disconnect()
    loadMoreObserver = null
  }
  if (viewMode.value !== 'foil' || !loadMoreSentinelRef.value) return
  loadMoreObserver = new IntersectionObserver(
    (entries) => {
      if (entries.some((e) => e.isIntersecting) && renderedCount.value < displayedGames.value.length) {
        renderedCount.value = Math.min(displayedGames.value.length, renderedCount.value + RENDER_BATCH_SIZE)
      }
    },
    { rootMargin: '600px' }
  )
  loadMoreObserver.observe(loadMoreSentinelRef.value)
}

// 一次性拉取全量游戏字典（localStorage SWR 缓存：二次访问 0ms 瞬开 + 后台静默更新），搜索与筛选全部纯前端 0ms 即时计算
async function loadGames() {
  const cached = api.peekGamesCatalogCache()
  if (cached?.items?.length) {
    allGamesCatalog.value = cached.items
    loading.value = false
  } else {
    loading.value = true
  }
  try {
    const res = await api.listGames(
      { only_played: false },
      {
        onRevalidated: (fresh) => {
          if (fresh?.items) allGamesCatalog.value = fresh.items
        },
      }
    )
    allGamesCatalog.value = res.items || []
  } catch {
    if (allGamesCatalog.value.length === 0) {
      allGamesCatalog.value = []
    }
  } finally {
    loading.value = false
  }
}

function onModalKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && activeGame.value) {
    activeGame.value = null
  }
}

watch(activeGame, (val) => {
  if (typeof document !== 'undefined') {
    document.body.style.overflow = val ? 'hidden' : ''
  }
})

onMounted(() => {
  loadGames()
  void ensureSiteInfo()
  evaluateAnnualReportBanner()
  window.addEventListener('keydown', onModalKeydown)
})

onActivated(() => {
  setupLoadMoreObserver()
  void ensureSiteInfo()
})

onUnmounted(() => {
  if (loadMoreObserver) {
    loadMoreObserver.disconnect()
    loadMoreObserver = null
  }
  window.removeEventListener('keydown', onModalKeydown)
  if (typeof document !== 'undefined') {
    document.body.style.overflow = ''
  }
})

onDeactivated(() => {
  if (loadMoreObserver) {
    loadMoreObserver.disconnect()
    loadMoreObserver = null
  }
  if (activeGame.value) {
    activeGame.value = null
  }
  if (typeof document !== 'undefined') {
    document.body.style.overflow = ''
  }
})

function hasPlayedRecords(g: GameItem): boolean {
  return (g.segment_count || 0) > 0 || (g.total_duration_sec || 0) > 0 || (g.ai_draft_count || 0) > 0
}

function matchesGameQuery(g: GameItem, qRaw: string): boolean {
  const qLower = qRaw.toLowerCase()
  if (matchLocalGameScore(g, qRaw) > 0) return true
  if ((g.genres || '').toLowerCase().includes(qLower)) return true
  if (g.sub_tags?.some((st) => st.toLowerCase().includes(qLower))) return true
  return false
}

const games = computed<GameItem[]>(() => {
  const qRaw = searchQuery.value.trim()
  const qLower = qRaw.toLowerCase()
  const pf = selectedPlatform.value.trim().toLowerCase()
  const genre = selectedGenre.value.trim().toLowerCase()
  const enforceOnlyPlayed = !qLower && !pf && onlyPlayed.value

  return allGamesCatalog.value.filter((g) => {
    if (enforceOnlyPlayed && !hasPlayedRecords(g)) return false
    if (pf) {
      const pList = parsePlatforms(g.platforms, g.steam_appid).map((x) => x.toLowerCase())
      if (!pList.includes(pf)) return false
    }
    if (genre) {
      const gTags = (g.genres || '')
        .split(',')
        .map((x) => x.trim().toLowerCase())
        .filter(Boolean)
      if (!gTags.includes(genre)) return false
    }
    if (qLower && !matchesGameQuery(g, qRaw)) return false
    return true
  })
})

const allGenres = computed(() => {
  const set = new Set<string>()
  const baseList = onlyPlayed.value ? allGamesCatalog.value.filter(hasPlayedRecords) : allGamesCatalog.value
  for (const g of baseList) {
    if (!g.genres) continue
    for (const tag of g.genres.split(',')) {
      const t = tag.trim()
      if (t) set.add(t)
    }
  }
  return Array.from(set).slice(0, 14)
})

const rarityCounts = computed<Record<'all' | GameRarityKey, number>>(() => {
  const counts: Record<'all' | GameRarityKey, number> = {
    all: games.value.length,
    legend: 0,
    epic: 0,
    rare: 0,
    common: 0,
  }
  for (const g of games.value) {
    counts[getGameRarity(g.total_duration_sec).key]++
  }
  return counts
})

const rarityFilteredGames = computed(() => {
  if (selectedRarity.value === 'all') return games.value
  return games.value.filter((g) => getGameRarity(g.total_duration_sec).key === selectedRarity.value)
})

const displayedGames = computed(() => {
  const list = rarityFilteredGames.value
  const qRaw = searchQuery.value.trim()
  if (sortMode.value === 'random') {
    if (qRaw) {
      // 搜索时按「匹配相关度 > 最近直播日期 > 累计时长」排序，避免搜索结果被随机打乱
      return list.slice().sort((a, b) => {
        const sa = matchLocalGameScore(a, qRaw)
        const sb = matchLocalGameScore(b, qRaw)
        if (sa !== sb) return sb - sa
        const cmp = (b.last_stream_date || '').localeCompare(a.last_stream_date || '')
        return cmp !== 0 ? cmp : (b.total_duration_sec || 0) - (a.total_duration_sec || 0)
      })
    }
    return shuffleWithSeed(list, shuffleSeed.value)
  }
  const copy = list.slice()
  if (sortMode.value === 'recent') {
    copy.sort((a, b) => {
      const cmp = (b.last_stream_date || '').localeCompare(a.last_stream_date || '')
      return cmp !== 0 ? cmp : (b.total_duration_sec || 0) - (a.total_duration_sec || 0)
    })
  } else if (sortMode.value === 'hours') {
    copy.sort((a, b) => (b.total_duration_sec || 0) - (a.total_duration_sec || 0))
  } else if (sortMode.value === 'sessions') {
    copy.sort((a, b) => (b.session_count || 0) - (a.session_count || 0))
  }
  return copy
})

const visibleFoilGames = computed(() => displayedGames.value.slice(0, renderedCount.value))

watch(
  [searchQuery, selectedGenre, selectedPlatform, onlyPlayed, selectedRarity, sortMode, shuffleSeed],
  () => {
    renderedCount.value = RENDER_BATCH_SIZE
  }
)

watch([viewMode, loadMoreSentinelRef, () => displayedGames.value.length], () => {
  setupLoadMoreObserver()
})

function triggerReshuffle() {
  viewMode.value = 'foil'
  sortMode.value = 'random'
  shuffleSeed.value = (shuffleSeed.value + Math.floor(Math.random() * 100000) + 1) >>> 0
  shuffling.value = true
  window.setTimeout(() => {
    shuffling.value = false
  }, 360)
}

function rarityPillClass(key: 'all' | GameRarityKey): string {
  const active = selectedRarity.value === key
  if (key === 'all') {
    return active
      ? 'bg-sky-500 text-slate-950 border-sky-400 font-bold shadow-md shadow-sky-500/25'
      : 'bg-slate-950/75 text-slate-300 border-slate-800 hover:border-slate-600 hover:text-white'
  }
  const sampleSec = key === 'legend' ? 400000 : key === 'epic' ? 100000 : key === 'rare' ? 20000 : 1000
  const meta = getGameRarity(sampleSec)
  return active
    ? `${meta.pillActiveClass} font-bold`
    : 'bg-slate-950/75 text-slate-300 border-slate-800 hover:border-slate-600 hover:text-white'
}

async function openGameDetail(g: GameItem, opts?: { autoLocateLast?: boolean }) {
  if (shouldUseDetailPage()) {
    router.push(
      opts?.autoLocateLast
        ? { path: `/games/${g.id}`, query: { locate: 'last' } }
        : `/games/${g.id}`
    )
    return
  }
  activeAutoLocateLast.value = Boolean(opts?.autoLocateLast)
  const targetId = g.id
  const cached = api.peekGameDetailCache(targetId)
  if (cached) {
    activeGame.value = cached.game
    activeChildren.value = cached.children || []
    activeSubTags.value = cached.sub_tags || []
    appearances.value = cached.appearances || []
    loadingDetail.value = false
  } else {
    activeGame.value = g
    activeChildren.value = []
    activeSubTags.value = []
    appearances.value = []
    loadingDetail.value = true
  }
  try {
    const res = await api.getGameDetail(targetId, {
      onRevalidated: (fresh) => {
        if (activeGame.value?.id !== targetId) return
        activeGame.value = fresh.game
        activeChildren.value = fresh.children || []
        activeSubTags.value = fresh.sub_tags || []
        appearances.value = fresh.appearances || []
      },
    })
    if (activeGame.value?.id !== targetId) return
    activeGame.value = res.game
    activeChildren.value = res.children || []
    activeSubTags.value = res.sub_tags || []
    appearances.value = res.appearances || []
  } finally {
    loadingDetail.value = false
  }
}
</script>

<template>
  <div class="max-w-7xl mx-auto px-3 sm:px-4 py-3.5 sm:py-8">
    <!-- 顶部控制台（移动端精简压缩，确保首屏立即露出游戏封面卡） -->
    <div class="rounded-2xl bg-gradient-to-br from-slate-900 via-slate-900 to-sky-950/45 border border-slate-800/90 p-3.5 sm:p-6 mb-4 sm:mb-6 shadow-xl">
      <div class="flex flex-col lg:flex-row lg:items-center justify-between gap-2.5 sm:gap-4">
        <div class="flex items-center justify-between gap-2">
          <h1 class="text-base sm:text-2xl font-bold text-white tracking-tight flex items-center gap-2">
            <span>{{ galleryTitle }}</span>
            <span class="px-2 py-0.5 rounded-full text-[11px] font-semibold bg-sky-500/15 text-sky-300 border border-sky-500/30">
              {{ games.length }} 款
            </span>
          </h1>
          <!-- 移动端右上角快捷切换视图（省去一整行垂直空间） -->
          <button
            @click="viewMode = viewMode === 'foil' ? 'timeline' : 'foil'"
            class="sm:hidden px-2.5 py-1 rounded-lg bg-slate-950 border border-slate-800 text-[11px] font-semibold text-sky-300 inline-flex items-center gap-1 shrink-0 cursor-pointer"
          >
            <CalendarClock v-if="viewMode === 'foil'" class="w-3.5 h-3.5" />
            <LayoutGrid v-else class="w-3.5 h-3.5" />
            <span>{{ viewMode === 'foil' ? '时间轴' : '藏品墙' }}</span>
          </button>
        </div>

        <div class="flex flex-row items-center gap-2 sm:gap-2.5 w-full lg:w-auto">
          <div class="relative flex-1 sm:w-72">
            <Search class="w-4 h-4 text-slate-400 absolute left-3 sm:left-3.5 top-1/2 -translate-y-1/2" />
            <input
              v-model="searchQuery"
              type="text"
              placeholder="搜索游戏 / 平台 / 整合包..."
              class="w-full pl-9 sm:pl-10 pr-3 sm:pr-4 py-1.5 sm:py-2 rounded-xl bg-slate-950/90 border border-slate-700/80 text-xs sm:text-sm text-slate-100 focus:outline-none focus:border-sky-500"
            />
          </div>

          <!-- 🎲 随机盲盒入口 -->
          <button
            @click="showRandomModal = true"
            @mouseenter="randomModalRef?.warmup?.()"
            @touchstart.passive="randomModalRef?.warmup?.()"
            class="px-3 sm:px-3.5 py-1.5 sm:py-2 rounded-xl bg-gradient-to-r from-amber-500/90 to-orange-500/90 hover:from-amber-400 hover:to-orange-400 active:scale-95 text-slate-950 text-xs font-extrabold inline-flex items-center justify-center gap-1.5 shadow-lg shadow-amber-500/20 transition shrink-0 cursor-pointer"
            title="随机抽取一场直播切片，直接空降 B站观看"
          >
            <Dices class="w-4 h-4" />
            <span class="hidden sm:inline">随机看一场</span>
            <span class="sm:hidden">随机</span>
          </button>

          <!-- 📊 年度报告入口（A3：不占顶栏，常驻控制台） -->
          <RouterLink
            to="/report"
            class="px-3 sm:px-3.5 py-1.5 sm:py-2 rounded-xl bg-sky-500/15 hover:bg-sky-500/25 border border-sky-400/45 text-sky-200 hover:text-white text-xs font-bold inline-flex items-center justify-center gap-1.5 transition shrink-0"
            :title="`查看 ${currentYear} 年度直播报告与历年游戏时长榜单`"
          >
            <BarChart3 class="w-4 h-4 text-sky-400" />
            <span class="hidden sm:inline">年度报告</span>
            <span class="sm:hidden">年报</span>
            <span class="hidden md:inline px-1.5 py-0.2 rounded-full bg-amber-400/20 text-amber-200 text-[10px] font-extrabold">
              {{ currentYear }}
            </span>
          </RouterLink>

          <!-- 视图切换：桌面端展示完整切换条（移动端已收纳至标题右侧） -->
          <div class="hidden sm:flex items-center gap-1 bg-slate-950 p-1 rounded-xl border border-slate-800 shrink-0">
            <button
              @click="viewMode = 'foil'"
              class="px-3 py-1.5 rounded-lg text-xs font-semibold inline-flex items-center justify-center gap-1.5 transition cursor-pointer"
              :class="
                viewMode === 'foil'
                  ? 'bg-gradient-to-r from-sky-500 to-indigo-500 text-white shadow-md shadow-sky-500/25'
                  : 'text-slate-400 hover:text-slate-200'
              "
            >
              <LayoutGrid class="w-3.5 h-3.5" />
              3D 藏品墙
            </button>
            <button
              @click="viewMode = 'timeline'"
              class="px-3 py-1.5 rounded-lg text-xs font-semibold inline-flex items-center justify-center gap-1.5 transition cursor-pointer"
              :class="
                viewMode === 'timeline'
                  ? 'bg-gradient-to-r from-sky-500 to-indigo-500 text-white shadow-md shadow-sky-500/25'
                  : 'text-slate-400 hover:text-slate-200'
              "
            >
              <CalendarClock class="w-3.5 h-3.5" />
              编年史时间轴
            </button>
          </div>
        </div>
      </div>

      <!-- 年末限定年度报告横幅（仅 12 月 15 日及之后展示，每位访客每年仅出现一次） -->
      <div
        v-if="showAnnualReportBanner"
        class="mt-3 rounded-xl bg-gradient-to-r from-sky-500/15 via-indigo-500/10 to-amber-500/15 border border-sky-400/35 px-3.5 py-2.5 flex flex-wrap items-center justify-between gap-2.5"
      >
        <div class="flex items-start gap-2 text-xs leading-relaxed text-slate-200 min-w-0 flex-1">
          <Sparkles class="w-4 h-4 text-amber-300 shrink-0 mt-0.5" />
          <span class="whitespace-normal break-words">
            <strong class="text-white">{{ currentYear }} 年度直播报告已出炉</strong>
            <span class="text-slate-300"> — 看看主播今年最沉迷哪款游戏、最长单场坐牢纪录与历年变化</span>
          </span>
        </div>
        <div class="flex items-center gap-2 shrink-0">
          <RouterLink
            to="/report"
            @click="dismissAnnualReportBanner"
            class="px-3 py-1 rounded-lg bg-gradient-to-r from-sky-500 to-indigo-500 hover:from-sky-400 hover:to-indigo-400 text-white text-xs font-bold shadow-md shadow-sky-500/20 transition"
          >
            查看年度报告 →
          </RouterLink>
          <button
            @click="dismissAnnualReportBanner"
            class="p-1 rounded-lg text-slate-400 hover:text-white hover:bg-slate-800/70 transition cursor-pointer"
            aria-label="关闭年度报告提示"
            title="不再提醒"
          >
            <X class="w-3.5 h-3.5" />
          </button>
        </div>
      </div>

      <!-- 稀有度筛选 + 排序 / 换一批控制条（移动端单行横向滑动，不撑高首屏） -->
      <div class="flex flex-col sm:flex-row sm:flex-wrap sm:items-center justify-between gap-2 sm:gap-3 mt-2.5 sm:mt-4 pt-2.5 sm:pt-4 border-t border-slate-800/80">
        <!-- 稀有度分级胶囊 -->
        <div class="flex items-center gap-1.5 overflow-x-auto no-scrollbar sm:flex-wrap pb-0.5 sm:pb-0">
          <button
            v-for="rf in RARITY_FILTERS"
            :key="rf.key"
            @click="selectedRarity = rf.key"
            :title="rf.tip"
            class="px-2.5 py-1 rounded-full text-xs border transition cursor-pointer inline-flex items-center gap-1 shrink-0 whitespace-nowrap"
            :class="rarityPillClass(rf.key)"
          >
            <span>{{ rf.label }}</span>
            <span class="opacity-75 text-[11px]">({{ rarityCounts[rf.key] }})</span>
          </button>
        </div>

        <!-- 右侧：随机换一批 & 排序 / 时间方向 -->
        <div class="flex items-center gap-1.5 sm:gap-2 overflow-x-auto no-scrollbar sm:flex-wrap pb-0.5 sm:pb-0">
          <template v-if="viewMode === 'foil'">
            <button
              @click="triggerReshuffle"
              class="px-2.5 sm:px-3 py-1 sm:py-1.5 rounded-xl bg-sky-500/15 hover:bg-sky-500/25 active:scale-95 border border-sky-400/45 text-sky-300 text-xs font-semibold inline-flex items-center gap-1.5 transition cursor-pointer shrink-0 whitespace-nowrap"
              title="重新随机洗牌，发现更多主播玩过的冷门宝藏游戏"
            >
              <Shuffle class="w-3.5 h-3.5 transition-transform duration-300" :class="shuffling ? 'rotate-180' : ''" />
              <span>换一批</span>
            </button>

            <div class="flex items-center gap-0.5 bg-slate-950 p-0.5 sm:p-1 rounded-xl border border-slate-800 text-xs shrink-0">
              <button
                @click="sortMode = 'random'"
                class="px-2 sm:px-2.5 py-1 rounded-lg transition cursor-pointer whitespace-nowrap"
                :class="sortMode === 'random' ? 'bg-slate-800 text-sky-300 font-semibold' : 'text-slate-400 hover:text-slate-200'"
              >
                随机
              </button>
              <button
                @click="sortMode = 'recent'"
                class="px-2 sm:px-2.5 py-1 rounded-lg transition cursor-pointer whitespace-nowrap"
                :class="sortMode === 'recent' ? 'bg-slate-800 text-sky-300 font-semibold' : 'text-slate-400 hover:text-slate-200'"
              >
                最新
              </button>
              <button
                @click="sortMode = 'hours'"
                class="px-2 sm:px-2.5 py-1 rounded-lg transition cursor-pointer whitespace-nowrap"
                :class="sortMode === 'hours' ? 'bg-slate-800 text-sky-300 font-semibold' : 'text-slate-400 hover:text-slate-200'"
              >
                时长
              </button>
              <button
                @click="sortMode = 'sessions'"
                class="px-2 sm:px-2.5 py-1 rounded-lg transition cursor-pointer whitespace-nowrap"
                :class="sortMode === 'sessions' ? 'bg-slate-800 text-sky-300 font-semibold' : 'text-slate-400 hover:text-slate-200'"
              >
                场次
              </button>
            </div>
          </template>

          <template v-else>
            <button
              @click="timelineOrder = timelineOrder === 'desc' ? 'asc' : 'desc'"
              class="px-3 py-1 sm:py-1.5 rounded-xl bg-sky-500/15 hover:bg-sky-500/25 border border-sky-400/40 text-sky-300 text-xs font-semibold inline-flex items-center gap-1.5 transition cursor-pointer shrink-0 whitespace-nowrap"
            >
              <ArrowDownWideNarrow v-if="timelineOrder === 'desc'" class="w-3.5 h-3.5" />
              <ArrowUpNarrowWide v-else class="w-3.5 h-3.5" />
              <span>{{ timelineOrder === 'desc' ? '按时间：最新优先' : '按时间：最早优先' }}</span>
            </button>
          </template>

          <button
            @click="showMoreFilters = !showMoreFilters"
            class="px-2.5 py-1 sm:py-1.5 rounded-xl border text-xs font-medium inline-flex items-center gap-1 transition cursor-pointer shrink-0 whitespace-nowrap"
            :class="
              showMoreFilters || selectedPlatform || selectedGenre || !onlyPlayed
                ? 'bg-slate-800 border-sky-500/50 text-sky-300'
                : 'bg-slate-950/75 border-slate-800 text-slate-400 hover:text-slate-200'
            "
          >
            <SlidersHorizontal class="w-3.5 h-3.5" />
            <span>平台/类型</span>
          </button>
        </div>
      </div>

      <!-- 可折叠的平台 & 类型高级筛选区 -->
      <div v-if="showMoreFilters" class="mt-4 pt-4 border-t border-slate-800/70 space-y-3">
        <div class="flex flex-wrap items-center gap-1.5">
          <span class="text-xs text-slate-400 inline-flex items-center gap-1 mr-1">
            <Gamepad2 class="w-3.5 h-3.5 text-sky-400" />
            平台：
          </span>
          <button
            v-for="pf in PLATFORM_FILTERS"
            :key="pf.key || 'all-pf'"
            @click="selectedPlatform = selectedPlatform === pf.key ? '' : pf.key"
            class="px-2.5 py-1 rounded-lg text-xs font-medium border transition cursor-pointer"
            :class="
              selectedPlatform === pf.key
                ? 'bg-sky-500 text-white border-sky-400'
                : 'bg-slate-950/70 border-slate-800 text-slate-300 hover:border-slate-600 hover:text-white'
            "
          >
            {{ pf.label }}
          </button>
        </div>

        <div class="flex flex-wrap items-center justify-between gap-3 pt-2 border-t border-slate-800/50">
          <div class="flex flex-wrap items-center gap-1.5">
            <button
              @click="selectedGenre = ''"
              class="px-3 py-1 rounded-full text-xs font-medium transition cursor-pointer"
              :class="selectedGenre === '' ? 'bg-sky-500 text-white' : 'bg-slate-800 text-slate-300 hover:bg-slate-700'"
            >
              全部类型
            </button>
            <button
              v-for="tag in allGenres"
              :key="tag"
              @click="selectedGenre = selectedGenre === tag ? '' : tag"
              class="px-3 py-1 rounded-full text-xs font-medium transition cursor-pointer"
              :class="selectedGenre === tag ? 'bg-sky-500 text-white' : 'bg-slate-800/80 text-slate-300 hover:bg-slate-700'"
            >
              {{ tag }}
            </button>
          </div>

          <div class="flex items-center gap-1 bg-slate-950 p-1 rounded-lg border border-slate-800 text-xs shrink-0">
            <button
              @click="onlyPlayed = true"
              class="px-2.5 py-1 rounded-md transition cursor-pointer"
              :class="onlyPlayed ? 'bg-sky-500/20 text-sky-300 font-semibold' : 'text-slate-400 hover:text-slate-200'"
            >
              仅看有切片
            </button>
            <button
              @click="onlyPlayed = false"
              class="px-2.5 py-1 rounded-md transition cursor-pointer"
              :class="!onlyPlayed ? 'bg-sky-500/20 text-sky-300 font-semibold' : 'text-slate-400 hover:text-slate-200'"
            >
              全部游戏库
            </button>
          </div>
        </div>
      </div>
    </div>

    <!-- 最近观看 · 继续追更（纯浏览器本地记录，仅当有观看记录时展示） -->
    <section
      v-if="recentWatchRecords.length > 0"
      class="mb-4 sm:mb-5 rounded-2xl bg-slate-900/80 border border-sky-400/20 px-3.5 py-2.5 sm:px-4 sm:py-3"
    >
      <div class="flex items-center justify-between gap-2 mb-2">
        <div class="flex items-center gap-1.5 text-xs font-bold text-slate-200">
          <History class="w-3.5 h-3.5 text-sky-400" />
          <span>最近观看 · 继续追更</span>
          <span class="text-[10.5px] font-normal text-slate-500 hidden sm:inline">仅存于本机浏览器</span>
        </div>
        <button
          type="button"
          @click="showWatchSyncModal = true"
          class="px-2 py-0.5 rounded-md bg-slate-800/80 hover:bg-slate-700 border border-slate-700 text-[11px] text-slate-300 hover:text-white inline-flex items-center gap-1 transition cursor-pointer"
        >
          <ArrowLeftRight class="w-3 h-3 text-sky-400" />
          <span>导出 / 导入</span>
        </button>
      </div>

      <div class="flex items-stretch gap-2.5 overflow-x-auto no-scrollbar pb-0.5">
        <div
          v-for="rec in recentWatchRecords"
          :key="rec.game_id"
          @click="openFromWatchHistory(rec)"
          class="group relative shrink-0 w-52 sm:w-56 rounded-xl bg-slate-950/90 hover:bg-slate-900 border border-slate-800 hover:border-sky-400/45 p-2 flex items-center gap-2.5 transition cursor-pointer"
        >
          <div class="w-16 h-10 rounded-lg bg-slate-800 overflow-hidden shrink-0 relative">
            <img
              v-if="rec.header_image"
              :src="rec.header_image"
              :alt="rec.game_name"
              loading="lazy"
              decoding="async"
              class="w-full h-full object-cover"
            />
            <div v-else class="w-full h-full flex items-center justify-center text-[10px] text-slate-400 px-1 text-center">
              {{ rec.game_name.slice(0, 4) }}
            </div>
            <div class="absolute inset-0 bg-black/25 flex items-center justify-center opacity-80 group-hover:opacity-100 transition">
              <Play class="w-3.5 h-3.5 text-white fill-current drop-shadow" />
            </div>
          </div>

          <div class="min-w-0 flex-1 pr-4">
            <div class="text-xs font-bold text-slate-100 truncate">{{ rec.game_name }}</div>
            <div class="text-[10.5px] font-mono text-sky-300 truncate mt-0.5">
              看到 {{ rec.last_stream_date }}
            </div>
            <div class="text-[10px] text-slate-500 flex items-center gap-1.5 mt-0.5">
              <span>{{ formatRelativeWatchTime(rec.watched_at) }}</span>
              <span v-if="rec.watched_uuids.length > 0" class="text-emerald-400 font-mono">
                · 已看{{ rec.watched_uuids.length }}段
              </span>
            </div>
          </div>

          <button
            type="button"
            @click.stop="removeGameWatchRecord(rec.game_id)"
            aria-label="移出最近观看"
            title="从本机记录移除"
            class="absolute top-1.5 right-1.5 w-5 h-5 rounded-md text-slate-500 hover:text-white hover:bg-slate-800 flex items-center justify-center opacity-70 sm:opacity-0 group-hover:opacity-100 transition cursor-pointer"
          >
            <X class="w-3 h-3" />
          </button>
        </div>
      </div>
    </section>

    <!-- 首屏加载骨架屏（匹配紧凑磁贴比例，消除黑屏等待感与跳动） -->
    <div
      v-if="loading && allGamesCatalog.length === 0"
      class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4 gap-4 sm:gap-5"
    >
      <div
        v-for="n in 8"
        :key="n"
        class="rounded-2xl bg-[#090d16] border border-white/[0.08] overflow-hidden animate-pulse"
      >
        <div class="aspect-[460/215] bg-slate-800/75" />
        <div class="px-3 pt-2 pb-2.5 space-y-2">
          <div class="flex gap-1.5">
            <div class="h-3.5 w-11 bg-slate-800/80 rounded" />
            <div class="h-3.5 w-14 bg-slate-800/80 rounded" />
          </div>
          <div class="h-0.5 w-full bg-slate-800/70 rounded-full" />
          <div class="flex items-center justify-between">
            <div class="h-3.5 w-14 bg-slate-800 rounded" />
            <div class="h-3 w-20 bg-slate-800/70 rounded" />
          </div>
        </div>
      </div>
    </div>

    <!-- 空态 -->
    <div
      v-else-if="!loading && displayedGames.length === 0"
      class="rounded-2xl border border-dashed border-slate-800 bg-slate-900/30 p-10 sm:p-12 text-center"
    >
      <Sparkles class="w-10 h-10 text-sky-400 mx-auto mb-3" />
      <h3 class="text-lg font-semibold text-slate-200">暂无匹配的游戏切片</h3>
      <p class="text-sm text-slate-400 mt-1 max-w-md mx-auto">
        {{ isMobile ? '试试清空搜索关键词或切换稀有度/平台筛选～' : '试试切换稀有度/平台筛选，或前往「直播回放 & 极速打标」切分更多直播场次！' }}
      </p>
      <div class="flex flex-wrap items-center justify-center gap-3 mt-5">
        <button
          v-if="searchQuery || selectedPlatform || selectedGenre"
          @click="searchQuery = ''; selectedPlatform = ''; selectedGenre = ''"
          class="px-4 py-2.5 rounded-xl bg-sky-600 hover:bg-sky-500 text-sm font-medium text-white cursor-pointer"
        >
          清空筛选条件
        </button>
        <button
          v-if="selectedRarity !== 'all'"
          @click="selectedRarity = 'all'"
          class="px-4 py-2.5 rounded-xl bg-slate-800 hover:bg-slate-700 text-sm text-slate-200 cursor-pointer"
        >
          显示全部稀有度
        </button>
        <button
          v-if="onlyPlayed"
          @click="onlyPlayed = false"
          class="px-4 py-2.5 rounded-xl bg-slate-800 hover:bg-slate-700 text-sm text-slate-200 cursor-pointer"
        >
          查看全部预置游戏库
        </button>
        <RouterLink
          v-if="!isMobile"
          to="/videos"
          class="hidden md:inline-flex items-center gap-2 px-5 py-2.5 rounded-xl bg-sky-600 hover:bg-sky-500 text-sm font-medium text-white transition"
        >
          <Film class="w-4 h-4" />
          去直播场次库打标
        </RouterLink>
      </div>
    </div>

    <!-- 视图 A：💎 3D 全息稀有度藏品墙（默认随机发现顺序 + 渐进分批挂载） -->
    <template v-else-if="viewMode === 'foil'">
      <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4 gap-4 sm:gap-5">
        <HoloGameCard
          v-for="g in visibleFoilGames"
          :key="g.id"
          :game="g"
          @select="openGameDetail"
        />
      </div>
      <div
        v-if="visibleFoilGames.length < displayedGames.length"
        ref="loadMoreSentinelRef"
        class="py-6 text-center text-xs text-slate-500"
      >
        下滑自动加载更多（已显示 {{ visibleFoilGames.length }} / {{ displayedGames.length }} 款）
      </div>
    </template>

    <!-- 视图 B：📅 14 个月游戏编年史（按时间排序） -->
    <GameChronicleTimeline
      v-else
      :games="rarityFilteredGames"
      :order="timelineOrder"
      @select="openGameDetail"
    />

    <!-- 游戏出场场次 & 多源对齐空降弹窗（桌面左右分栏全高 + 纯 GPU 缩放淡入） -->
    <Transition name="game-modal">
      <div
        v-if="activeGame"
        class="fixed inset-0 z-50 bg-slate-950/80 flex items-start justify-center pt-[4vh] px-4 pb-4"
        @click.self="activeGame = null"
      >
        <GameDetailContent
          :game="activeGame"
          :children="activeChildren"
          :sub-tags="activeSubTags"
          :appearances="appearances"
          :loading="loadingDetail"
          :auto-locate-last="activeAutoLocateLast"
          mode="modal"
          @close="activeGame = null"
        />
      </div>
    </Transition>

    <!-- 🎲 随机看一场盲盒弹窗 -->
    <RandomClipModal
      ref="randomModalRef"
      :open="showRandomModal"
      @close="showRandomModal = false"
      @open-game="openGameDetail"
    />

    <!-- 跨设备本地观看进度迁移弹窗 -->
    <WatchProgressSyncModal :open="showWatchSyncModal" @close="showWatchSyncModal = false" />
  </div>
</template>

<style scoped>
.game-modal-enter-active,
.game-modal-leave-active {
  transition: opacity 0.18s ease-out;
}

.game-modal-enter-from,
.game-modal-leave-to {
  opacity: 0;
}

.game-modal-enter-active :deep(.game-modal-panel),
.game-modal-leave-active :deep(.game-modal-panel) {
  transition: transform 0.2s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.18s ease-out;
}

.game-modal-enter-from :deep(.game-modal-panel),
.game-modal-leave-to :deep(.game-modal-panel) {
  opacity: 0;
  transform: translate3d(0, 10px, 0) scale(0.975);
}
</style>
