<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ExternalLink } from 'lucide-vue-next'
import { api, type BackupSourceInfo, type SiteInfo } from '../api/client'
import { buildBiliSpaceLink } from '../utils/biliLink'

const siteInfo = ref<SiteInfo | null>(null)

const officialSource = computed(() => {
  const mid = siteInfo.value?.target_up_mid || 0
  const name = siteInfo.value?.target_up_name || '主播官方'
  return {
    mid,
    name,
    spaceUrl: mid > 0 ? buildBiliSpaceLink(mid, name) : 'https://www.bilibili.com',
  }
})

const backupSources = computed<BackupSourceInfo[]>(() => {
  if (siteInfo.value?.backup_sources && siteInfo.value.backup_sources.length > 0) {
    return siteInfo.value.backup_sources
  }
  return []
})

onMounted(async () => {
  try {
    siteInfo.value = await api.getSiteInfo()
  } catch {
    // 静默使用默认来源列表
  }
})
</script>

<template>
  <footer class="mt-8 border-t border-slate-800/80 bg-slate-950/90 text-slate-400">
    <div class="max-w-7xl mx-auto px-4 sm:px-6 py-4 flex flex-col gap-2 text-xs">
      <div v-if="officialSource.mid > 0 || backupSources.length > 0" class="flex flex-wrap items-center gap-x-2.5 gap-y-1.5">
        <span class="text-slate-500 font-medium">数据与录播来源：</span>

        <span v-if="officialSource.mid > 0" class="inline-flex items-center gap-1">
          <span class="w-1.5 h-1.5 rounded-full bg-emerald-400 shrink-0" />
          <span class="text-slate-500">官方回放</span>
          <a
            :href="officialSource.spaceUrl"
            target="_blank"
            rel="noopener noreferrer"
            referrerpolicy="no-referrer"
            class="text-slate-200 hover:text-emerald-300 hover:underline inline-flex items-center gap-0.5 font-medium transition"
          >
            <span>{{ officialSource.name }}</span>
            <ExternalLink class="w-3 h-3 opacity-70" />
          </a>
        </span>

        <span v-if="officialSource.mid > 0 && backupSources.length > 0" class="text-slate-700">|</span>

        <span v-if="backupSources.length > 0" class="inline-flex flex-wrap items-center gap-x-2 gap-y-1">
          <span class="text-slate-500">第三方录播</span>
          <template v-for="(src, idx) in backupSources" :key="src.mid">
            <span v-if="idx > 0" class="text-slate-700">·</span>
            <a
              :href="buildBiliSpaceLink(src.mid, src.name)"
              target="_blank"
              rel="noopener noreferrer"
              referrerpolicy="no-referrer"
              class="text-sky-300/90 hover:text-sky-200 hover:underline inline-flex items-center gap-1 font-medium transition"
              :title="`前往第三方录播 UP「${src.name}」的 B站主页`"
            >
              <span>{{ src.name }}</span>
              <span
                v-if="src.archived"
                class="px-1 py-0 rounded bg-slate-800/90 border border-slate-700/80 text-[10px] text-slate-400 font-normal"
              >
                历史归档
              </span>
              <ExternalLink class="w-3 h-3 opacity-70" />
            </a>
          </template>
        </span>
      </div>

      <p class="text-[11px] text-slate-500 leading-relaxed">
        本站仅索引直播时间轴与游戏空降点，所有视频播放均跳转至 Bilibili 原页面；视频内容及版权归原主播与各第三方录播 UP 主所有，感谢各位录播组的长期留档。
      </p>
    </div>
  </footer>
</template>
