<script setup lang="ts">
import { computed } from 'vue'
import { START_LOCATION, useRouter } from 'vue-router'
import { isMobileViewport } from './utils/biliLink'
import BackToTop from './components/BackToTop.vue'
import NavBar from './components/NavBar.vue'
import SiteFooter from './components/SiteFooter.vue'

const { currentRoute } = useRouter()
const isWorkbenchRoute = computed(() => currentRoute.value.name === 'workbench')
const isGamePage = computed(() => currentRoute.value.name === 'game-detail' && isMobileViewport())
// 等路由解析完成再决定是否显示顶栏，避免沉浸式页面加载时闪现。
const showNavBar = computed(() => currentRoute.value !== START_LOCATION && currentRoute.value.name !== 'annual-report' && !isGamePage.value)
</script>

<template>
  <div
    class="flex flex-col bg-slate-950 text-slate-100"
    :class="[
      isWorkbenchRoute ? 'min-h-screen xl:h-screen xl:overflow-hidden' : 'min-h-screen',
      { 'safe-page': !isGamePage },
    ]"
  >
    <BackToTop v-if="!isWorkbenchRoute" />
    <NavBar v-if="showNavBar" />
    <main class="flex-1" :class="isWorkbenchRoute ? 'xl:min-h-0 xl:overflow-hidden xl:flex xl:flex-col' : ''">
      <RouterView v-slot="{ Component }">
        <KeepAlive :include="['GamesGalleryView', 'VideosListView', 'AnnualReportView']">
          <component :is="Component" />
        </KeepAlive>
      </RouterView>
    </main>
    <SiteFooter v-if="!isWorkbenchRoute && !isGamePage" />
  </div>
</template>
