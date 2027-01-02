<script setup lang="ts">
import { computed, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ArrowLeft, LoaderCircle } from 'lucide-vue-next'
import GameSessionsModal from '../components/games/GameSessionsModal.vue'
import MobileGameSessions from '../components/games/MobileGameSessions.vue'
import { useGameDetail } from '../composables/games/useGameDetail'
import { isMobileViewport } from '../utils/biliLink'
import GamesGalleryView from './GamesGalleryView.vue'

const route = useRoute()
const router = useRouter()
const mobile = isMobileViewport()
const gameId = computed(() => Number(route.params.id))
const autoLocateLast = computed(() => route.query.locate === 'last')
const sharedLink = computed(() => ({ id: gameId.value, locateLast: autoLocateLast.value }))
const { game, children, subTags, appearances, loading, errorMsg, loadDetail } = useGameDetail()

if (mobile) watch(gameId, id => loadDetail(id), { immediate: true })

function goBack() {
  if (window.history.state?.back) router.back()
  else void router.replace('/')
}
</script>

<template>
  <!-- 在电脑上直接打开手机分享的链接，也使用陈列馆的场次弹窗。 -->
  <template v-if="!mobile">
    <GamesGalleryView />
    <GameSessionsModal :request="sharedLink" @close="goBack" />
  </template>
  <MobileGameSessions
    v-else-if="game && !errorMsg"
    :key="game.id"
    :game="game"
    :children="children"
    :sub-tags="subTags"
    :appearances="appearances"
    :loading="loading"
    :auto-locate-last="autoLocateLast"
    @back="goBack"
  />
  <div v-else class="min-h-dvh bg-[#060e1c] px-[18px] pt-[calc(0.5rem+var(--safe-top))]">
    <button type="button" aria-label="返回" class="grid size-11 place-items-center rounded-full bg-slate-900" @click="goBack">
      <ArrowLeft class="size-5" />
    </button>
    <div class="mt-24 flex flex-col items-center gap-4 text-sm text-slate-300" role="status">
      <LoaderCircle v-if="loading" class="size-6 text-sky-300 motion-safe:animate-spin" />
      {{ loading ? '正在加载场次…' : errorMsg || '未找到该游戏' }}
      <button v-if="!loading" type="button" class="p-3 text-sky-300" @click="loadDetail(gameId)">重新加载</button>
    </div>
  </div>
</template>
