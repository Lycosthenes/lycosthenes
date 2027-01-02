<script setup lang="ts">
import { computed } from 'vue'
import { Boxes, History, Loader2, Search } from 'lucide-vue-next'
import type { GameItem } from '../../api/client'
import GamePlatformFilter from './GamePlatformFilter.vue'
import { pickerPlatform, PLATFORM_TABS } from './pickerPlatforms'

const query = defineModel<string>('query', { required: true })
const props = defineProps<{
  platform: string
  loading: boolean
  loadingExternal: boolean
  creating: boolean
  titleHints?: string[]
  selectedGameName?: string
  quickPickingHint: string
  recent: GameItem[]
  minecraftParent?: GameItem
}>()
const emit = defineEmits<{
  platform: [key: string]
  hint: [name: string]
  select: [game: GameItem]
  preset: [keyword: string]
  'add-child': [parent: GameItem]
}>()
const activeTabMeta = computed(() => pickerPlatform(props.platform))
</script>

<template>
  <GamePlatformFilter
    variant="picker"
    :model-value="platform"
    :options="PLATFORM_TABS"
    @update:model-value="emit('platform', $event)"
  />

  <div class="relative">
    <Search class="w-4 h-4 text-slate-400 absolute left-3.5 top-1/2 -translate-y-1/2" />
    <input
      v-model="query"
      type="text"
      aria-label="搜索游戏"
      autofocus
      :placeholder="activeTabMeta.hint"
      class="w-full pl-10 pr-28 py-2.5 rounded-xl bg-slate-900 border border-slate-700 text-sm text-slate-100 focus:outline-none focus:border-sky-500"
    />
    <button
      v-if="query && !loading && !loadingExternal"
      @click="query = ''"
      class="absolute right-3 top-1/2 -translate-y-1/2 text-xs text-slate-400 hover:text-slate-200 cursor-pointer"
    >
      清空
    </button>
    <div
      v-if="loading || loadingExternal"
      class="absolute right-3 top-1/2 -translate-y-1/2 flex items-center gap-1.5 text-xs text-sky-400"
    >
      <Loader2 class="w-4 h-4 animate-spin" />
      <span>{{ creating ? '创建中...' : loading ? '检索本地库...' : '同步 Steam/外部库...' }}</span>
    </div>
  </div>

  <!-- 标题括号自动提取的本场快捷候选游戏（点击自动匹配 Steam，未命中则填入搜索） -->
  <div
    v-if="props.titleHints && props.titleHints.length > 0"
    class="flex flex-wrap items-center gap-1.5 text-[11px] px-2.5 py-2 rounded-xl bg-amber-500/8 border border-amber-500/25"
  >
    <span class="text-amber-300 font-medium shrink-0">⚡ 标题识别本场游戏（点击自动匹配 Steam）：</span>
    <button
      v-for="hint in props.titleHints"
      :key="hint"
      :disabled="Boolean(quickPickingHint)"
      @click="emit('hint', hint)"
      class="px-2.5 py-0.5 rounded-full border transition cursor-pointer inline-flex items-center gap-1 disabled:opacity-60"
      :class="
        props.selectedGameName && props.selectedGameName.includes(hint)
          ? 'bg-amber-500 text-slate-950 border-amber-400 font-bold'
          : 'bg-amber-500/12 border-amber-500/35 text-amber-200 hover:bg-amber-500/25'
      "
    >
      <Loader2 v-if="quickPickingHint === hint" class="w-3 h-3 animate-spin" />
      <span>{{ hint }}</span>
    </button>
  </div>

  <!-- 快捷入口：最近用过直选 + 高频快捷 -->
  <div class="flex flex-wrap items-center gap-1.5 text-[11px]">
    <template v-if="recent.length > 0">
      <span class="text-amber-300/90 inline-flex items-center gap-1">
        <History class="w-3 h-3" />
        最近用过：
      </span>
      <button
        v-for="rg in recent"
        :key="`recent-${rg.id}`"
        @click="emit('select', rg)"
        class="px-2 py-0.5 rounded-md bg-amber-500/12 border border-amber-500/35 text-amber-200 hover:bg-amber-500/25 max-w-[140px] truncate cursor-pointer"
        :title="`一键选中最近用过的「${rg.name}」`"
      >
        {{ rg.name }}
      </button>
      <span class="text-slate-700 mx-0.5">|</span>
    </template>
    <span class="text-slate-500">快捷：</span>
    <button
      @click="emit('preset', '英雄联盟')"
      class="px-2 py-0.5 rounded-md bg-sky-500/10 border border-sky-500/30 text-sky-300 hover:bg-sky-500/20 cursor-pointer"
    >
      英雄联盟 (LOL)
    </button>
    <button
      @click="emit('preset', 'Minecraft')"
      class="px-2 py-0.5 rounded-md bg-emerald-500/10 border border-emerald-500/30 text-emerald-300 hover:bg-emerald-500/20 cursor-pointer"
    >
      Minecraft
    </button>
    <button
      v-if="minecraftParent"
      @click="emit('add-child', minecraftParent)"
      class="px-2 py-0.5 rounded-md bg-emerald-600/20 border border-emerald-500/40 text-emerald-200 hover:bg-emerald-600/30 inline-flex items-center gap-1 cursor-pointer"
    >
      <Boxes class="w-3 h-3" />
      + 新建 MC 子项
    </button>
    <span v-if="platform && platform !== 'Steam'" class="text-slate-500 ml-auto hidden sm:inline">
      提示：当前已锁定 <strong class="text-slate-200">{{ activeTabMeta.label }}</strong> 库，不输入关键词即可直接逛热门条目
    </span>
  </div>
</template>
