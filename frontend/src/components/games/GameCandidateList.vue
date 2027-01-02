<script setup lang="ts">
import { computed } from 'vue'
import { Boxes, Library } from 'lucide-vue-next'
import type { BangumiCandidate, ModrinthCandidate, SteamCandidate } from '../../api/client'
import { externalGameKey, type ExternalGameCandidate } from '../../utils/gameMeta'
import GamePlatformBadge from './GamePlatformBadge.vue'
import { pickerPlatform } from './pickerPlatforms'

const props = defineProps<{
  bangumi: BangumiCandidate[]
  steam: SteamCandidate[]
  modrinth: ModrinthCandidate[]
  platform: string
  query: string
  clientSteamActive: boolean
  importingKey: string | null
}>()
const emit = defineEmits<{ select: [item: ExternalGameCandidate] }>()

const groups = computed(() => [
  {
    source: 'bangumi',
    items: props.bangumi,
    card: 'border-indigo-500/25 bg-indigo-950/20 hover:border-indigo-400 hover:bg-indigo-950/40',
    cover: 'w-16 h-12 rounded-md',
    pending: '正在导入平台游戏元数据...',
  },
  {
    source: 'steam',
    items: props.steam,
    card: 'border-slate-800 bg-slate-950/40 hover:border-sky-500 hover:bg-sky-500/10',
    cover: 'w-24 h-11 rounded-md',
    pending: '正在同步 Steam 元数据...',
  },
  {
    source: 'modrinth',
    items: props.modrinth,
    card: 'border-emerald-500/25 bg-emerald-950/20 hover:border-emerald-400 hover:bg-emerald-950/40',
    cover: 'w-11 h-11 rounded-lg',
    pending: '正在创建整合包条目...',
  },
].filter(group => group.items.length))

function cover(item: ExternalGameCandidate) {
  return 'project_id' in item ? item.icon_url : item.header_image
}
</script>

<template>
  <div v-for="group in groups" :key="group.source">
    <div v-if="group.source === 'bangumi'" class="text-xs font-medium text-indigo-300 mb-2.5 flex items-center justify-between gap-2">
      <span class="inline-flex items-center gap-1.5">
        <Library class="w-3.5 h-3.5" />
        <span v-if="platform && platform !== 'Steam' && platform !== 'Minecraft'">
          {{ pickerPlatform(platform).label }} 平台游戏库{{ query.trim() ? `（搜索「${query.trim()}」）` : '（热门榜单 · 点击一键入库）' }}
        </span>
        <span v-else>主机 / 掌机 / 多平台游戏库（Switch · PSV · Xbox · PS · 任天堂掌机 · 点击带封面入库）</span>
      </span>
      <span class="text-[10px] text-slate-500">数据源：Bangumi 游戏条目库</span>
    </div>
    <div v-else-if="group.source === 'steam'" class="text-xs font-medium text-sky-400 mb-2.5 flex flex-wrap items-center justify-between gap-2">
      <span>Steam 商店搜索结果（点击自动拉取官方海报与分类标签入库）</span>
      <span v-if="clientSteamActive" class="text-[10px] text-emerald-400/90">
        ✓ 已启用油猴本机网络并发直连 Steam + 公开镜像兜底
      </span>
    </div>
    <div v-else class="text-xs font-medium text-emerald-400 mb-2.5 flex items-center gap-1.5">
      <Boxes class="w-3.5 h-3.5" />
      <span>Modrinth · Minecraft 整合包库（点击自动归类到 Minecraft 名下并带图标入库）</span>
    </div>

    <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
      <button
        v-for="item in group.items"
        :key="externalGameKey(item)"
        type="button"
        :disabled="importingKey === externalGameKey(item)"
        :class="group.card"
        class="flex items-center gap-3 p-2 rounded-xl border text-left transition cursor-pointer disabled:opacity-50"
        @click="emit('select', item)"
      >
        <img
          v-if="cover(item)"
          :src="cover(item)"
          alt=""
          loading="lazy"
          :class="group.cover"
          class="object-cover shrink-0 bg-slate-800"
        />
        <span
          v-else
          :class="[group.cover, 'project_id' in item ? 'bg-emerald-600/30 text-emerald-300' : 'bg-indigo-900/40 text-indigo-200']"
          class="shrink-0 flex items-center justify-center text-[11px] font-bold"
        >
          {{ 'project_id' in item ? 'MC' : 'appid' in item ? 'Steam' : item.platforms?.[0] || 'GAME' }}
        </span>
        <span class="min-w-0 flex-1" :class="{ 'space-y-1': 'bangumi_id' in item }">
          <span class="block text-sm font-medium text-slate-100 truncate" :title="'project_id' in item ? item.title : item.name">
            {{ 'project_id' in item ? item.title : item.name }}
          </span>
          <span v-if="'bangumi_id' in item" class="flex flex-wrap items-center gap-1">
            <GamePlatformBadge v-for="pf in item.platforms?.slice(0, 4)" :key="pf" :platform="pf" variant="picker" />
            <span v-if="item.release_date" class="text-[10px] text-slate-400 font-mono">{{ item.release_date.slice(0, 4) }}</span>
          </span>
          <span v-if="importingKey === externalGameKey(item)" class="block text-[11px] text-sky-400">{{ group.pending }}</span>
          <span v-else-if="'bangumi_id' in item" class="block text-[11px] text-indigo-300/80 truncate">
            {{ item.genres?.join(' / ') || item.name_en || `Bangumi #${item.bangumi_id}` }}
          </span>
          <span v-else-if="'appid' in item" class="text-[11px] text-sky-400 flex items-center gap-1.5">
            Steam AppID: {{ item.appid }}
            <span v-if="item.from_client" class="px-1.5 py-0.2 rounded bg-emerald-500/15 border border-emerald-500/35 text-[10px] text-emerald-300">
              本机直连
            </span>
          </span>
          <span v-else class="block text-[11px] text-emerald-300/80 truncate">
            {{ item.description || `Modrinth · ${item.slug}` }}
          </span>
        </span>
      </button>
    </div>
  </div>
</template>
