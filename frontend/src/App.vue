<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import NavBar from './components/NavBar.vue'
import SiteFooter from './components/SiteFooter.vue'

const route = useRoute()
const isWorkbenchRoute = computed(() => route.name === 'workbench')
</script>

<template>
  <div
    class="flex flex-col bg-slate-950 text-slate-100"
    :class="isWorkbenchRoute ? 'min-h-screen xl:h-screen xl:overflow-hidden' : 'min-h-screen'"
  >
    <NavBar />
    <main class="flex-1" :class="isWorkbenchRoute ? 'xl:min-h-0 xl:overflow-hidden xl:flex xl:flex-col' : ''">
      <RouterView v-slot="{ Component }">
        <KeepAlive :include="['GamesGalleryView', 'VideosListView', 'AnnualReportView']">
          <component :is="Component" />
        </KeepAlive>
      </RouterView>
    </main>
    <SiteFooter v-if="!isWorkbenchRoute" />
  </div>
</template>
