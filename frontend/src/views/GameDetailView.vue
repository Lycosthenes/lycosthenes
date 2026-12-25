<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { AlertCircle, ArrowLeft, ArrowUp, Play } from 'lucide-vue-next'
import { api, type GameAppearance, type GameChildBrief, type GameItem } from '../api/client'
import { getBiliLinkTarget } from '../utils/biliLink'
import GameDetailContent, { type DetailStickySummary } from '../components/games/GameDetailContent.vue'

const route = useRoute()
const router = useRouter()
const biliTarget = getBiliLinkTarget()

const game = ref<GameItem | null>(null)
const children = ref<GameChildBrief[]>([])
const subTags = ref<Array<{ tag: string; count: number }>>([])
const appearances = ref<GameAppearance[]>([])
const loading = ref(true)
const errorMsg = ref('')

const detailRef = ref<InstanceType<typeof GameDetailContent> | null>(null)
const stickySummary = ref<DetailStickySummary>({
  totalSessions: 0,
  watchedSessions: 0,
  nextEpisode: null,
})
const scrolledPastHero = ref(false)

const gameId = computed(() => Number(route.params.id))
const autoLocateLast = computed(() => route.query.locate === 'last')

function onWindowScroll() {
  scrolledPastHero.value = window.scrollY > 140
}

function scrollToTop() {
  window.scrollTo({ top: 0, behavior: 'smooth' })
}

function onStickyNextClick() {
  const next = stickySummary.value.nextEpisode
  if (next) {
    detailRef.value?.onPlaySource(next.appearance, next.source)
  }
}

async function loadDetail() {
  const id = gameId.value
  if (!Number.isFinite(id) || id <= 0) {
    errorMsg.value = '无效的游戏 ID'
    loading.value = false
    return
  }
  errorMsg.value = ''
  const cached = api.peekGameDetailCache(id)
  if (cached) {
    game.value = cached.game
    children.value = cached.children || []
    subTags.value = cached.sub_tags || []
    appearances.value = cached.appearances || []
    loading.value = false
  } else {
    loading.value = true
  }
  try {
    const res = await api.getGameDetail(id, {
      onRevalidated: (fresh) => {
        if (gameId.value !== id) return
        game.value = fresh.game
        children.value = fresh.children || []
        subTags.value = fresh.sub_tags || []
        appearances.value = fresh.appearances || []
      },
    })
    if (gameId.value !== id) return
    game.value = res.game
    children.value = res.children || []
    subTags.value = res.sub_tags || []
    appearances.value = res.appearances || []
  } catch (e: any) {
    if (!cached) {
      game.value = null
      errorMsg.value = e?.message || '未能加载该游戏详情'
    }
  } finally {
    loading.value = false
  }
}

function goBack() {
  if (window.history.length > 1 && window.history.state?.back) {
    router.back()
  } else {
    router.push('/')
  }
}

onMounted(() => {
  loadDetail()
  onWindowScroll()
  window.addEventListener('scroll', onWindowScroll, { passive: true })
})
onUnmounted(() => {
  window.removeEventListener('scroll', onWindowScroll)
})
watch(gameId, loadDetail)
</script>

<template>
  <div class="max-w-4xl mx-auto px-3 sm:px-4 py-4 sm:py-8">
    <!-- 顶部吸顶标题栏：手机端滚动过头图后自动钉住「游戏名 + 追更进度 + 下一场 + 回顶」，切回网页不用猛翻回顶部 -->
    <div
      class="sticky top-16 z-20 -mx-3 sm:mx-0 px-3 sm:px-0 py-2 mb-3 backdrop-blur-md border-b transition-colors flex items-center justify-between gap-2"
      :class="
        scrolledPastHero
          ? 'bg-slate-950/95 border-sky-400/35 shadow-[0_6px_20px_rgba(0,0,0,0.45)] sm:px-3 sm:rounded-xl sm:border'
          : 'bg-slate-950/88 border-slate-800/70 sm:border-0 sm:bg-transparent sm:backdrop-blur-none'
      "
    >
      <div class="flex items-center gap-2 min-w-0 flex-1">
        <button
          type="button"
          @click="goBack"
          class="inline-flex items-center gap-1.5 rounded-lg bg-slate-900 hover:bg-slate-800 active:bg-slate-700 border border-slate-800 text-xs sm:text-sm font-medium text-slate-200 transition cursor-pointer shrink-0"
          :class="scrolledPastHero ? 'px-2 py-1.5' : 'px-3 py-1.5'"
          title="返回游戏陈列馆"
        >
          <ArrowLeft class="w-4 h-4 text-sky-400" />
          <span :class="scrolledPastHero ? 'hidden sm:inline' : ''">返回游戏陈列馆</span>
        </button>

        <div v-if="game" class="min-w-0 flex-1" :class="scrolledPastHero ? 'block' : 'sm:hidden'">
          <div
            class="truncate transition-all"
            :class="scrolledPastHero ? 'text-sm font-bold text-white leading-tight' : 'text-xs text-slate-400'"
          >
            {{ game.name }}
          </div>
          <div
            v-if="scrolledPastHero && stickySummary.totalSessions > 0"
            class="text-[10.5px] font-mono text-emerald-300 leading-tight mt-0.5"
          >
            已看 {{ stickySummary.watchedSessions }}/{{ stickySummary.totalSessions }} 场
          </div>
        </div>
      </div>

      <!-- 滚动吸顶后的快捷操作：一键播下一场 + 一键回顶 -->
      <div v-if="scrolledPastHero && game" class="flex items-center gap-1.5 shrink-0">
        <a
          v-if="stickySummary.nextEpisode"
          :href="stickySummary.nextEpisode.href"
          :target="biliTarget"
          rel="noopener noreferrer"
          referrerpolicy="no-referrer"
          @click="onStickyNextClick"
          class="px-2.5 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-[11.5px] font-semibold inline-flex items-center gap-1 shadow-sm shadow-emerald-600/25 transition"
          :title="`直接播放下一场 #${stickySummary.nextEpisode.epNo} (${stickySummary.nextEpisode.streamDate})`"
        >
          <Play class="w-3 h-3 fill-current" />
          <span>#{{ stickySummary.nextEpisode.epNo }}</span>
        </a>
        <button
          type="button"
          @click="scrollToTop"
          aria-label="回到顶部"
          title="回到顶部"
          class="w-7 h-7 rounded-lg bg-slate-900 hover:bg-slate-800 border border-slate-700 text-slate-300 hover:text-white inline-flex items-center justify-center transition cursor-pointer"
        >
          <ArrowUp class="w-3.5 h-3.5" />
        </button>
      </div>
    </div>

    <div
      v-if="loading && !game"
      class="rounded-2xl bg-slate-900 border border-slate-800 p-10 text-center text-sm text-slate-400"
    >
      正在加载游戏详情与直播空降点...
    </div>

    <div
      v-else-if="errorMsg || !game"
      class="rounded-2xl bg-slate-900 border border-slate-800 p-10 text-center space-y-3"
    >
      <AlertCircle class="w-9 h-9 text-amber-400 mx-auto" />
      <div class="text-sm text-slate-300">{{ errorMsg || '未找到该游戏' }}</div>
      <RouterLink
        to="/"
        class="inline-flex items-center gap-1.5 px-4 py-2 rounded-xl bg-sky-600 hover:bg-sky-500 text-xs font-medium text-white transition"
      >
        回到首页陈列馆
      </RouterLink>
    </div>

    <GameDetailContent
      v-else
      ref="detailRef"
      :game="game"
      :children="children"
      :sub-tags="subTags"
      :appearances="appearances"
      :loading="loading"
      :auto-locate-last="autoLocateLast"
      mode="page"
      @summary-change="stickySummary = $event"
    />
  </div>
</template>
