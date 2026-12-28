<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  Dices,
  X,
  ExternalLink,
  Calendar,
  Clock,
  Sparkles,
  Tv,
  Play,
  Loader2,
  ArrowRight,
  RefreshCw,
  Gem,
  Utensils,
  MessageSquareQuote,
} from 'lucide-vue-next'
import {
  api,
  type GameItem,
  type RandomClipDeckItem,
  type RandomClipMode,
  type RandomGameClipResponse,
  type VideoJumpSource,
} from '../../api/client'
import { formatHours, formatTimestamp } from '../../utils/format'
import {
  buildBiliVideoLink,
  getBiliLinkTarget,
  groupPlaybackSources,
  isMobileDevice,
} from '../../utils/biliLink'
import { getGameRarity } from '../../utils/gameMeta'
import { reportReplay } from '../../api/visit'

const props = defineProps<{
  open: boolean
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'open-game', game: GameItem): void
}>()

interface ModeOption {
  key: RandomClipMode
  label: string
  hint: string
}

const MODE_OPTIONS: ModeOption[] = [
  { key: 'all', label: '全部随机', hint: '招牌大作与冷门佳作平滑兼顾' },
  { key: 'rare', label: '冷门挖宝', hint: '总播时长 <5h 的小众宝藏游戏' },
  { key: 'classic', label: '下饭长篇', hint: '经典系列 ≥30 分钟沉浸长切片' },
]

const BUCKET_COUNT = 32
const REFILL_THRESHOLD = 3

const activeMode = ref<RandomClipMode>('all')
const loading = ref(false)
const errorMsg = ref('')
const data = ref<RandomGameClipResponse | null>(null)
const rolling = ref(false)
const imgFailed = ref(false)

const isMobile = isMobileDevice()
const biliTarget = getBiliLinkTarget()

// 按模式维护本地牌堆（CDN 分桶 16 张洗牌），实现 0ms 连抽 + 无短周期重复
const decks: Record<RandomClipMode, RandomClipDeckItem[]> = {
  all: [],
  rare: [],
  classic: [],
}
const poolMeta: Record<RandomClipMode, { pool_games: number; pool_clips: number }> = {
  all: { pool_games: 0, pool_clips: 0 },
  rare: { pool_games: 0, pool_clips: 0 },
  classic: { pool_games: 0, pool_clips: 0 },
}
const lastBucket: Record<RandomClipMode, number> = {
  all: -1,
  rare: -1,
  classic: -1,
}
const inflightDeck: Record<RandomClipMode, Promise<boolean> | null> = {
  all: null,
  rare: null,
  classic: null,
}
const recentUuids: string[] = []

function rememberUuid(uuid?: string) {
  if (!uuid) return
  recentUuids.push(uuid)
  if (recentUuids.length > 16) {
    recentUuids.shift()
  }
}

function shuffleInPlace<T>(arr: T[]): T[] {
  for (let i = arr.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1))
    const tmp = arr[i]!
    arr[i] = arr[j]!
    arr[j] = tmp
  }
  return arr
}

function pickNextBucket(mode: RandomClipMode): number {
  let b = Math.floor(Math.random() * BUCKET_COUNT)
  if (b === lastBucket[mode]) {
    b = (b + 1 + Math.floor(Math.random() * (BUCKET_COUNT - 1))) % BUCKET_COUNT
  }
  lastBucket[mode] = b
  return b
}

function preloadCover(url?: string) {
  if (!url || typeof Image === 'undefined') return
  const img = new Image()
  img.src = url
}

function preloadUpcomingCovers(mode: RandomClipMode, count = 2) {
  const queue = decks[mode]
  for (let i = 0; i < Math.min(count, queue.length); i++) {
    preloadCover(queue[i]?.game?.header_image)
  }
}

function fetchDeckIntoQueue(mode: RandomClipMode): Promise<boolean> {
  if (inflightDeck[mode]) return inflightDeck[mode]!
  const bucket = pickNextBucket(mode)
  const p = api
    .getRandomGameDeck(mode, bucket)
    .then((res) => {
      poolMeta[mode] = {
        pool_games: res.pool_games || 0,
        pool_clips: res.pool_clips || 0,
      }
      const existing = new Set<string>([
        ...recentUuids,
        ...decks[mode].map((it) => it.appearance.segment_uuid),
      ])
      const fresh = shuffleInPlace([...(res.items || [])])
      const unique = fresh.filter((it) => !existing.has(it.appearance.segment_uuid))
      decks[mode].push(...(unique.length > 0 ? unique : fresh))
      preloadUpcomingCovers(mode, 2)
      return decks[mode].length > 0
    })
    .catch(() => false)
    .finally(() => {
      inflightDeck[mode] = null
    })
  inflightDeck[mode] = p
  return p
}

function consumeFromDeck(mode: RandomClipMode): RandomGameClipResponse | null {
  const queue = decks[mode]
  if (queue.length === 0) return null
  const next = queue.shift()!
  rememberUuid(next.appearance.segment_uuid)
  preloadUpcomingCovers(mode, 2)
  if (queue.length <= REFILL_THRESHOLD) {
    void fetchDeckIntoQueue(mode)
  }
  return {
    mode,
    game: next.game,
    appearance: next.appearance,
    pool_games: poolMeta[mode].pool_games,
    pool_clips: poolMeta[mode].pool_clips,
  }
}

function warmup(mode: RandomClipMode = activeMode.value) {
  if (decks[mode].length === 0 && !inflightDeck[mode]) {
    void fetchDeckIntoQueue(mode)
  }
}

defineExpose({ warmup })

const rarity = computed(() => getGameRarity(data.value?.game?.total_duration_sec))

const clipDuration = computed(() => {
  const ap = data.value?.appearance
  if (!ap) return 0
  return Math.max(0, ap.end_time - ap.start_time)
})

const displayNote = computed(() => {
  const raw = (data.value?.appearance?.note || '').trim()
  if (!raw) return ''
  // 过滤底层视觉分析调试日志，仅展示有意义的人工/精选看点说明
  if (
    raw.includes('Apple Vision') ||
    raw.includes('本地高精分段') ||
    raw.includes('v3三态') ||
    raw.includes('视觉匹配') ||
    raw.includes('相似度')
  ) {
    return ''
  }
  return raw
})

function sourceJumpHref(src: VideoJumpSource): string {
  return buildBiliVideoLink({
    bvid: src.bvid,
    aid: src.aid,
    cid: src.cid,
    page: src.page,
    startSec: src.local_start,
    fallbackWebUrl: src.jump_url,
  })
}

const groupedSources = computed(() =>
  groupPlaybackSources(data.value?.appearance?.sources)
)

watch(
  () => data.value?.game?.header_image,
  () => {
    imgFailed.value = false
  }
)

async function drawRandomClip(mode: RandomClipMode = activeMode.value) {
  errorMsg.value = ''

  // 1. 本地牌堆命中：0ms 瞬切 + 后台静默补牌
  const instant = consumeFromDeck(mode)
  if (instant) {
    rolling.value = true
    data.value = instant
    window.setTimeout(() => {
      rolling.value = false
    }, 200)
    return
  }

  // 2. 牌堆为空：从 CDN 分桶拉取 16 张牌；若失败则回退到单条兜底接口
  loading.value = true
  rolling.value = true
  try {
    const ok = await fetchDeckIntoQueue(mode)
    if (ok) {
      const drawn = consumeFromDeck(mode)
      if (drawn) {
        data.value = drawn
        return
      }
    }
    const prevUuid = data.value?.appearance?.segment_uuid
    const fallback = await api.getRandomGameClip(prevUuid, mode)
    rememberUuid(fallback.appearance?.segment_uuid)
    data.value = fallback
  } catch (e: any) {
    errorMsg.value = e?.message || '随机抽取失败，请稍后重试'
  } finally {
    loading.value = false
    window.setTimeout(() => {
      rolling.value = false
    }, 240)
  }
}

function selectMode(mode: RandomClipMode) {
  if (activeMode.value === mode) {
    void drawRandomClip(mode)
    return
  }
  activeMode.value = mode
  void drawRandomClip(mode)
}

watch(
  () => props.open,
  (val) => {
    if (typeof document !== 'undefined') {
      document.body.style.overflow = val ? 'hidden' : ''
    }
    if (val) {
      void drawRandomClip(activeMode.value)
    }
  }
)

function onKeydown(e: KeyboardEvent) {
  if (!props.open) return
  if (e.key === 'Escape') {
    emit('close')
    return
  }
  // 桌面端支持按 Space 或 R 快捷再抽一次盲盒
  const tag = (e.target as HTMLElement | null)?.tagName
  if (tag === 'INPUT' || tag === 'TEXTAREA') return
  if ((e.key === ' ' || e.key === 'r' || e.key === 'R') && !loading.value) {
    e.preventDefault()
    void drawRandomClip(activeMode.value)
  }
}

onMounted(() => window.addEventListener('keydown', onKeydown))
onUnmounted(() => {
  window.removeEventListener('keydown', onKeydown)
  if (typeof document !== 'undefined') {
    document.body.style.overflow = ''
  }
})
</script>

<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="fixed inset-0 z-50 bg-black/80 backdrop-blur-sm flex items-center justify-center p-4 overflow-y-auto"
      @click.self="emit('close')"
    >
      <div
        class="w-full max-w-xl rounded-2xl bg-slate-900 border border-slate-700/80 shadow-2xl overflow-hidden my-auto"
      >
        <!-- 顶部栏 -->
        <div class="flex items-center justify-between px-5 py-3.5 border-b border-slate-800 bg-gradient-to-r from-amber-500/10 via-sky-500/10 to-violet-500/10">
          <div class="flex items-center gap-2 min-w-0">
            <Dices class="w-5 h-5 text-amber-300 shrink-0" :class="rolling ? 'animate-spin' : ''" />
            <span class="font-bold text-slate-100 tracking-tight shrink-0">随机看一场 · 直播盲盒</span>
            <span
              v-if="data && data.pool_games > 0"
              class="hidden sm:inline-block px-2 py-0.5 rounded-full text-[11px] bg-slate-950/80 border border-slate-800 text-slate-400 truncate"
            >
              奖池 {{ data.pool_games }} 款 · {{ data.pool_clips }} 段
            </span>
          </div>
          <button
            @click="emit('close')"
            class="p-1.5 rounded-lg text-slate-400 hover:text-white hover:bg-slate-800 transition cursor-pointer shrink-0"
            aria-label="关闭"
          >
            <X class="w-4 h-4" />
          </button>
        </div>

        <!-- 模式切换条 -->
        <div class="px-5 pt-3.5 pb-0 flex flex-wrap items-center justify-between gap-2">
          <div class="inline-flex items-center gap-1 p-1 rounded-xl bg-slate-950/90 border border-slate-800/90">
            <button
              v-for="m in MODE_OPTIONS"
              :key="m.key"
              @click="selectMode(m.key)"
              @mouseenter="warmup(m.key)"
              :title="m.hint"
              class="px-2.5 py-1 rounded-lg text-xs font-semibold inline-flex items-center gap-1.5 transition cursor-pointer"
              :class="
                activeMode === m.key
                  ? m.key === 'rare'
                    ? 'bg-sky-500/20 text-sky-200 border border-sky-400/40 shadow-sm'
                    : m.key === 'classic'
                      ? 'bg-violet-500/20 text-violet-200 border border-violet-400/40 shadow-sm'
                      : 'bg-amber-500/20 text-amber-200 border border-amber-400/40 shadow-sm'
                  : 'text-slate-400 hover:text-slate-200 border border-transparent'
              "
            >
              <Dices v-if="m.key === 'all'" class="w-3.5 h-3.5" />
              <Gem v-else-if="m.key === 'rare'" class="w-3.5 h-3.5" />
              <Utensils v-else class="w-3.5 h-3.5" />
              <span>{{ m.label }}</span>
            </button>
          </div>
          <span class="hidden sm:inline text-[11px] text-slate-500">
            {{ MODE_OPTIONS.find((x) => x.key === activeMode)?.hint }}
          </span>
        </div>

        <!-- 内容区 -->
        <div class="p-5 pt-3.5">
          <!-- Loading 骨架 -->
          <div v-if="loading && !data" class="py-16 flex flex-col items-center justify-center gap-3 text-slate-400">
            <Loader2 class="w-8 h-8 text-amber-400 animate-spin" />
            <p class="text-sm">正在从全量历年直播档库中随机抽取精彩瞬间...</p>
          </div>

          <!-- Error -->
          <div v-else-if="errorMsg" class="py-12 text-center space-y-3">
            <p class="text-sm text-rose-300">{{ errorMsg }}</p>
            <button
              @click="drawRandomClip()"
              class="px-4 py-2 rounded-xl bg-sky-600 hover:bg-sky-500 text-xs font-semibold text-white cursor-pointer"
            >
              重新抽取
            </button>
          </div>

          <!-- 抽取结果 -->
          <div v-else-if="data" class="space-y-4">
            <!-- 封面横幅 -->
            <div class="relative rounded-xl overflow-hidden aspect-[460/215] bg-slate-950 border border-slate-800 shadow-lg">
              <img
                v-if="data.game.header_image && !imgFailed"
                :src="data.game.header_image"
                :alt="data.game.name"
                decoding="async"
                @error="imgFailed = true"
                class="w-full h-full object-cover transition duration-300"
                :class="loading ? 'opacity-50 scale-105 blur-[2px]' : 'opacity-100'"
              />
              <div
                v-else
                class="w-full h-full flex items-center justify-center text-xl font-bold text-white px-4 text-center"
                :style="{ backgroundColor: data.game.color || '#3b82f6' }"
              >
                {{ data.game.name }}
              </div>

              <!-- 底部暗幕 -->
              <div class="absolute inset-0 bg-gradient-to-t from-slate-950 via-slate-950/35 to-transparent" />

              <!-- 左上角稀有度 -->
              <span
                class="absolute top-3 left-3 px-2.5 py-1 rounded-full text-[11px] font-bold border backdrop-blur-md"
                :class="rarity.badgeClass"
              >
                {{ rarity.label }}
              </span>

              <!-- 右上角 AI / 人工标签 -->
              <span
                v-if="data.appearance.is_ai || data.appearance.is_ai_draft"
                class="absolute top-3 right-3 px-2 py-0.5 rounded-full text-[11px] font-medium bg-violet-500/25 border border-violet-400/40 text-violet-200 backdrop-blur-md inline-flex items-center gap-1"
              >
                <Sparkles class="w-3 h-3" />
                视觉切片
              </span>

              <!-- 底部游戏名 & 场次信息 -->
              <div class="absolute bottom-3 left-4 right-4">
                <h3 class="text-xl sm:text-2xl font-extrabold text-white tracking-tight drop-shadow">
                  {{ data.game.name }}
                </h3>
                <p v-if="data.game.name_en && data.game.name_en !== data.game.name" class="text-xs text-slate-300/80 truncate">
                  {{ data.game.name_en }}
                </p>
              </div>
            </div>

            <!-- 片段详情条 -->
            <div class="rounded-xl bg-slate-950/80 border border-slate-800/90 p-3.5 space-y-2">
              <div class="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-xs">
                <span class="inline-flex items-center gap-1.5 text-sky-300 font-semibold font-mono">
                  <Calendar class="w-3.5 h-3.5" />
                  {{ data.appearance.stream_date }}
                </span>
                <span class="inline-flex items-center gap-1.5 text-slate-200 font-mono">
                  <Clock class="w-3.5 h-3.5 text-amber-400" />
                  {{ formatTimestamp(data.appearance.start_time) }} ~ {{ formatTimestamp(data.appearance.end_time) }}
                </span>
                <span class="px-2 py-0.5 rounded-md bg-slate-900 border border-slate-800 text-slate-300">
                  时长 {{ formatHours(clipDuration) }}
                </span>
              </div>
              <div v-if="data.appearance.session_title" class="text-xs text-slate-400 truncate">
                场次：{{ data.appearance.session_title }}
              </div>
              <div v-if="data.appearance.sub_tag" class="text-xs text-emerald-300">
                细分标签：#{{ data.appearance.sub_tag }}
              </div>
              <div v-if="displayNote" class="text-xs text-amber-200/90 flex items-start gap-1.5 pt-0.5">
                <MessageSquareQuote class="w-3.5 h-3.5 text-amber-400 shrink-0 mt-0.5" />
                <span class="line-clamp-2">{{ displayNote }}</span>
              </div>
            </div>

            <!-- 多源片源分区（官方 + 第三方按 UP 归行） -->
            <div class="space-y-2.5">
              <div class="text-xs font-semibold text-slate-400 flex items-center justify-between">
                <span>选择片源直接观看{{ isMobile ? '（自动唤起 B站 App）' : '' }}</span>
                <span class="text-[11px] text-slate-500">共 {{ data.appearance.sources.length }} 个可用源</span>
              </div>

              <div v-if="data.appearance.sources.length > 0" class="space-y-2.5">
                <!-- 官方回放 -->
                <div v-if="groupedSources.official.length > 0" class="space-y-1.5">
                  <div class="text-[11px] font-medium text-emerald-400 flex items-center gap-1.5">
                    <span class="w-1.5 h-1.5 rounded-full bg-emerald-400" />
                    官方回放
                  </div>
                  <div class="flex flex-wrap gap-2">
                    <a
                      v-for="(src, idx) in groupedSources.official"
                      :key="`${src.bvid}-${src.page}`"
                      :href="sourceJumpHref(src)"
                      @click="reportReplay('version_select', data.appearance.session_id, src)"
                      :target="biliTarget"
                      rel="noopener noreferrer"
                      referrerpolicy="no-referrer"
                      class="flex-1 min-w-[200px] flex items-center justify-between gap-2 px-3.5 py-2.5 rounded-xl bg-emerald-600 hover:bg-emerald-500 active:bg-emerald-700 text-white shadow-sm shadow-emerald-600/25 transition group"
                    >
                      <div class="flex items-center gap-2 min-w-0">
                        <Tv class="w-4 h-4 shrink-0" />
                        <span class="text-xs font-bold shrink-0">
                          {{ groupedSources.official.length > 1 ? `立即观看 (${idx + 1})` : '立即观看' }}
                        </span>
                        <span class="text-[11px] font-mono opacity-90 truncate">
                          P{{ src.page }} · {{ formatTimestamp(src.local_start) }}
                        </span>
                      </div>
                      <ExternalLink class="w-3.5 h-3.5 shrink-0 opacity-80 group-hover:opacity-100 transition" />
                    </a>
                  </div>
                </div>

                <!-- 第三方录播（按 UP 归行） -->
                <div
                  v-if="groupedSources.thirdPartyGroups.length > 0"
                  class="space-y-1.5"
                  :class="groupedSources.official.length > 0 ? 'pt-2 border-t border-slate-800/80' : ''"
                >
                  <div class="text-[11px] font-medium text-slate-500 flex items-center justify-between">
                    <span class="inline-flex items-center gap-1.5">
                      <span class="w-1.5 h-1.5 rounded-full bg-sky-400/80" />
                      第三方录播
                    </span>
                    <span class="text-[10px] text-slate-600">点击 UP 名称前往主页</span>
                  </div>

                  <div
                    v-for="group in groupedSources.thirdPartyGroups"
                    :key="group.key"
                    class="flex flex-col sm:flex-row sm:items-center gap-1.5 sm:gap-2.5 px-3 py-2 rounded-xl bg-slate-950/70 border border-slate-800/80"
                  >
                    <div class="sm:w-32 shrink-0 min-w-0">
                      <a
                        v-if="group.space_url"
                        :href="group.space_url"
                        target="_blank"
                        rel="noopener noreferrer"
                        referrerpolicy="no-referrer"
                        class="inline-flex items-center gap-1 text-xs font-medium text-slate-200 hover:text-sky-300 hover:underline max-w-full transition"
                      >
                        <span class="truncate">{{ group.owner_name }}</span>
                        <ExternalLink class="w-3 h-3 shrink-0 text-slate-500" />
                      </a>
                      <span v-else class="text-xs font-medium text-slate-300 truncate">{{ group.owner_name }}</span>
                    </div>

                    <div
                      class="gap-1.5 flex-1"
                      :class="group.items.length > 1 ? 'grid grid-cols-2 sm:flex sm:flex-wrap' : 'flex flex-wrap'"
                    >
                      <a
                        v-for="src in group.items"
                        :key="`${src.bvid}-${src.page}`"
                        :href="sourceJumpHref(src)"
                        @click="reportReplay('version_select', data.appearance.session_id, src)"
                        :target="biliTarget"
                        rel="noopener noreferrer"
                        referrerpolicy="no-referrer"
                        class="px-2.5 py-1.5 rounded-lg text-xs font-medium inline-flex items-center justify-center sm:justify-start gap-1.5 transition"
                        :class="
                          src.variant === 'clean'
                            ? 'bg-sky-500/12 hover:bg-sky-500/22 text-sky-200 border border-sky-500/35'
                            : 'bg-amber-500/10 hover:bg-amber-500/20 text-amber-200 border border-amber-500/30'
                        "
                      >
                        <Play class="w-3 h-3 fill-current shrink-0" />
                        <span class="shrink-0">{{ src.variant === 'clean' ? '纯净版' : '弹幕版' }}</span>
                        <span class="font-mono text-[11px] opacity-80 truncate">
                          P{{ src.page }} {{ formatTimestamp(src.local_start) }}
                        </span>
                      </a>
                    </div>
                  </div>
                </div>
              </div>
              <div v-else class="text-xs text-slate-500 py-2">
                该片段暂未匹配到可跳转的分P片源，试试再抽一次吧～
              </div>
            </div>

            <!-- 底部操作栏 -->
            <div class="flex flex-wrap items-center justify-between gap-2.5 pt-3 border-t border-slate-800">
              <button
                @click="emit('open-game', data.game); emit('close')"
                class="px-3.5 py-2 rounded-xl bg-slate-800 hover:bg-slate-700 text-xs font-medium text-slate-200 inline-flex items-center gap-1.5 transition cursor-pointer"
              >
                <span>查看《{{ data.game.name }}》全部场次</span>
                <ArrowRight class="w-3.5 h-3.5" />
              </button>

              <button
                @click="drawRandomClip()"
                :disabled="loading"
                class="px-4 py-2 rounded-xl bg-gradient-to-r from-amber-500 to-orange-500 hover:from-amber-400 hover:to-orange-400 disabled:opacity-60 text-xs font-bold text-slate-950 shadow-lg shadow-amber-500/20 inline-flex items-center gap-1.5 transition active:scale-95 cursor-pointer"
                title="快捷键：空格 或 R"
              >
                <RefreshCw class="w-3.5 h-3.5" :class="loading ? 'animate-spin' : ''" />
                <span>再抽一次盲盒</span>
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>
  </Teleport>
</template>
