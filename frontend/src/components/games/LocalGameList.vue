<script setup lang="ts">
import { FolderTree, Loader2 } from 'lucide-vue-next'
import type { GameItem } from '../../api/client'
import { parsePlatforms, subKindBadge } from '../../utils/gameMeta'
import { isMinecraftRoot } from '../../utils/recentGames'
import GamePlatformBadge from './GamePlatformBadge.vue'

defineProps<{
  games: GameItem[]
  recentIds: ReadonlySet<number>
  loadingExternal: boolean
}>()
const emit = defineEmits<{
  select: [game: GameItem]
  'add-child': [parent: GameItem]
}>()
</script>

<template>
  <div v-if="games.length > 0">
    <div class="text-xs font-medium text-slate-400 mb-2.5 flex items-center justify-between gap-2">
      <span class="inline-flex items-center gap-1.5">
        <FolderTree class="w-3.5 h-3.5 text-sky-400" />
        <span>已收录游戏 / 子项 / 常规环节（最近用过优先 · 点击即选）</span>
      </span>
      <span v-if="loadingExternal" class="inline-flex items-center gap-1 text-[11px] text-sky-400/90">
        <Loader2 class="w-3 h-3 animate-spin" />
        同步外部库...
      </span>
    </div>
    <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
      <div
        v-for="g in games"
        :key="g.id"
        class="relative flex items-center gap-3 p-2 rounded-xl border bg-slate-950/60 hover:border-sky-500/60 hover:bg-slate-800/60 text-left transition cursor-pointer"
        :class="g.parent_id ? 'border-emerald-500/30 pl-3' : 'border-slate-800'"
      >
        <button
          type="button"
          class="flex min-w-0 flex-1 items-center gap-3 text-left cursor-pointer after:absolute after:inset-0 after:rounded-xl"
          :aria-label="'选择' + g.name"
          @click="emit('select', g)"
        >
          <img
            v-if="g.header_image"
            :src="g.header_image"
            alt=""
            class="w-20 h-11 object-cover rounded-md shrink-0 bg-slate-800"
          />
          <span
            v-else
            class="w-20 h-11 rounded-md shrink-0 flex items-center justify-center text-xs font-bold text-white"
            :style="{ backgroundColor: g.color || '#3b82f6' }"
          >
            {{ g.type === 'category' ? '环节' : '游戏' }}
          </span>
          <span class="min-w-0 flex-1">
            <span class="flex items-center gap-1.5">
              <span v-if="g.parent_id" class="text-emerald-400 text-xs font-bold">↳</span>
              <span class="text-sm font-medium text-slate-100 truncate">{{ g.name }}</span>
              <span
                v-if="recentIds.has(g.id)"
                class="px-1.5 py-0.2 rounded bg-amber-500/15 border border-amber-500/35 text-[10px] text-amber-300 shrink-0"
              >
                最近用过
              </span>
            </span>
            <span class="text-[11px] text-slate-400 truncate flex flex-wrap items-center gap-1 mt-1">
              <span
                v-if="g.parent"
                class="px-1.5 py-0.2 rounded bg-emerald-500/15 text-emerald-300 text-[10px]"
              >
                {{ g.parent.name }} · {{ subKindBadge(g.sub_kind) }}
              </span>
              <template v-else-if="parsePlatforms(g.platforms).length > 0">
                <GamePlatformBadge v-for="pf in parsePlatforms(g.platforms).slice(0, 3)" :key="pf" :platform="pf" variant="picker" />
              </template>
              <span v-else-if="g.steam_appid">Steam #{{ g.steam_appid }}</span>
              <span v-else>{{ g.genres || (g.type === 'category' ? '常规环节' : '非Steam游戏') }}</span>
            </span>
          </span>
        </button>
        <button
          v-if="!g.parent_id && g.type === 'non_steam' && (isMinecraftRoot(g) || g.name.includes('英雄联盟'))"
          type="button"
          @click="emit('add-child', g)"
          class="relative px-2 py-1 rounded-lg bg-slate-800 hover:bg-emerald-600/30 border border-slate-700 hover:border-emerald-500/50 text-[10px] text-emerald-300 shrink-0 cursor-pointer"
          :title="`在 ${g.name} 下新建整合包或子项目`"
        >
          + 子项
        </button>
      </div>
    </div>
  </div>
</template>
