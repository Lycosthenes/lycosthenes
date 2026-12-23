<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ArrowLeft, AlertCircle } from 'lucide-vue-next'
import { api, type GameAppearance, type GameChildBrief, type GameItem } from '../api/client'
import GameDetailContent from '../components/games/GameDetailContent.vue'

const route = useRoute()
const router = useRouter()

const game = ref<GameItem | null>(null)
const children = ref<GameChildBrief[]>([])
const subTags = ref<Array<{ tag: string; count: number }>>([])
const appearances = ref<GameAppearance[]>([])
const loading = ref(true)
const errorMsg = ref('')

const gameId = computed(() => Number(route.params.id))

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

onMounted(loadDetail)
watch(gameId, loadDetail)
</script>

<template>
  <div class="max-w-4xl mx-auto px-3 sm:px-4 py-4 sm:py-8">
    <!-- 顶部粘性返回条：方便单手返回陈列馆 -->
    <div class="sticky top-16 z-20 -mx-3 sm:mx-0 px-3 sm:px-0 py-2.5 mb-3 bg-slate-950/90 backdrop-blur-md border-b border-slate-800/70 sm:border-0 sm:bg-transparent sm:backdrop-blur-none flex items-center justify-between gap-3">
      <button
        @click="goBack"
        class="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-slate-900 hover:bg-slate-800 active:bg-slate-700 border border-slate-800 text-xs sm:text-sm font-medium text-slate-200 transition cursor-pointer shrink-0"
      >
        <ArrowLeft class="w-4 h-4 text-sky-400" />
        返回游戏陈列馆
      </button>
      <span
        v-if="game"
        class="text-xs text-slate-400 truncate sm:hidden"
      >
        {{ game.name }}
      </span>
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
      :game="game"
      :children="children"
      :sub-tags="subTags"
      :appearances="appearances"
      :loading="loading"
      mode="page"
    />
  </div>
</template>
