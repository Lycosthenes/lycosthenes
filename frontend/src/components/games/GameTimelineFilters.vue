<script setup lang="ts">
import { computed } from 'vue'
import { Boxes, Search, Tag } from 'lucide-vue-next'
import type { GameChildBrief } from '../../api/client'
import type { TimelineFilters } from '../../composables/games/useTimelineFilters'
import { getPreferredSource, setPreferredSource } from '../../utils/watchHistory'

const props = defineProps<{
  sidebar?: boolean
  mode: 'modal' | 'page'
  filters: TimelineFilters
  yearStats: { counts: Record<string, number>; descYears: string[] }
  sessionCount: number
  children: GameChildBrief[]
  subTags: Array<{ tag: string; count: number }>
}>()
const emit = defineEmits<{ change: [patch: Partial<TimelineFilters>] }>()

const searchKeyword = computed({
  get: () => props.filters.keyword,
  set: (keyword: string) => emit('change', { keyword }),
})
const preferredSource = computed({ get: getPreferredSource, set: setPreferredSource })
</script>

<template>
  <div :class="sidebar ? 'hidden lg:flex flex-col gap-3.5 px-3.5 py-3.5' : mode === 'modal' ? 'lg:hidden space-y-2' : 'space-y-2'">
    <div v-if="sidebar" class="relative">
      <Search class="w-3.5 h-3.5 text-slate-500 absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none" />
      <input
        v-model="searchKeyword"
        type="text"
        placeholder="搜索日期 / #期号 / 备注"
        class="w-full pl-8 pr-2.5 py-1.5 rounded-lg bg-slate-900 border border-slate-800 focus:border-sky-400 outline-none text-xs text-slate-200 placeholder:text-slate-500"
      />
    </div>

    <div :class="sidebar ? 'space-y-1.5' : 'flex flex-wrap items-center justify-between gap-2'">
      <div v-if="sidebar" class="text-[11px] font-semibold text-slate-400">年份与进度筛选</div>
      <div class="flex items-center gap-1.5" :class="sidebar ? 'flex-wrap' : 'overflow-x-auto no-scrollbar max-w-full pb-0.5 sm:pb-0'">
        <template v-if="yearStats.descYears.length > 1">
          <button
            v-for="year in ['all', ...yearStats.descYears]"
            :key="year"
            type="button"
            @click="emit('change', { year })"
            class="px-2.5 py-1 rounded-full text-[11.5px] transition cursor-pointer shrink-0"
            :class="[
              year !== 'all' && 'font-mono',
              filters.year === year
                ? 'bg-sky-500/20 border border-sky-400/45 text-sky-100 font-semibold'
                : 'bg-slate-800/80 border border-transparent text-slate-400 hover:text-slate-200',
            ]"
          >
            {{ year === 'all' ? '全部' : year }}({{ year === 'all' ? sessionCount : yearStats.counts[year] }})
          </button>
        </template>

        <button
          type="button"
          @click="emit('change', { onlyUnwatched: !filters.onlyUnwatched })"
          class="px-2.5 py-1 rounded-full text-[11.5px] transition cursor-pointer shrink-0 border"
          :class="
            filters.onlyUnwatched
              ? 'bg-amber-500/20 border-amber-400/45 text-amber-200 font-semibold'
              : 'bg-slate-800/80 border-transparent text-slate-400 hover:text-slate-200'
          "
        >
          {{ filters.onlyUnwatched ? '✓ 仅看未看' : '仅看未看' }}
        </button>
      </div>

      <div v-if="!sidebar" class="flex items-center gap-1.5 w-full sm:w-auto">
        <select
          v-model="preferredSource"
          aria-label="片源偏好"
          class="px-2 py-1 rounded-lg bg-slate-900 border border-slate-800 text-[11.5px] text-slate-300 outline-none focus:border-sky-400 cursor-pointer shrink-0"
          :class="mode === 'page' ? 'sm:hidden' : ''"
        >
          <option value="auto">偏好：自动</option>
          <option value="official">偏好：官方</option>
          <option value="clean">偏好：纯净版</option>
          <option value="danmaku">偏好：弹幕版</option>
        </select>
        <div class="relative flex-1 sm:w-36">
          <Search class="w-3 h-3 text-slate-500 absolute left-2 top-1/2 -translate-y-1/2 pointer-events-none" />
          <input
            v-model="searchKeyword"
            type="text"
            placeholder="日期 / #期号 / 备注"
            class="w-full pl-6 pr-2 py-1 rounded-lg bg-slate-900 border border-slate-800 focus:border-sky-400 outline-none text-[11.5px] text-slate-200 placeholder:text-slate-500"
          />
        </div>
      </div>
    </div>

    <div v-if="children.length" :class="sidebar ? 'space-y-1.5' : 'flex items-center gap-1.5 overflow-x-auto no-scrollbar text-xs pt-0.5'">
      <span class="text-slate-400 inline-flex items-center gap-1 shrink-0" :class="sidebar && 'text-[11px] font-semibold'">
        <Boxes class="w-3.5 h-3.5 text-emerald-400" /> {{ sidebar ? '子整合包 / 衍生项' : '子项：' }}
      </span>
      <div :class="sidebar ? 'flex flex-wrap items-center gap-1.5 text-xs' : 'contents'">
        <button
          v-for="key in (['all', 'base'] as const)"
          :key="key"
          type="button"
          @click="emit('change', { child: key })"
          class="px-2.5 py-0.5 rounded-full transition cursor-pointer shrink-0"
          :class="filters.child === key ? 'bg-emerald-500 text-slate-950 font-bold' : 'bg-slate-800 text-slate-300 hover:bg-slate-700'"
        >
          {{ key === 'all' ? '全部' : '本体' }}
        </button>
        <button
          v-for="ch in children"
          :key="ch.id"
          type="button"
          @click="emit('change', { child: ch.id })"
          class="px-2.5 py-0.5 rounded-full transition cursor-pointer"
          :class="[
            !sidebar && 'shrink-0',
            filters.child === ch.id ? 'bg-emerald-500 text-slate-950 font-bold' : 'bg-slate-800 text-emerald-200 hover:bg-slate-700',
          ]"
        >
          ↳ {{ ch.name }} ({{ ch.segment_count }})
        </button>
      </div>
    </div>

    <div v-if="subTags.length" :class="sidebar ? 'space-y-1.5' : 'flex items-center gap-1.5 overflow-x-auto no-scrollbar text-xs pt-0.5'">
      <span class="text-slate-400 inline-flex items-center gap-1 shrink-0" :class="sidebar && 'text-[11px] font-semibold'">
        <Tag class="w-3.5 h-3.5 text-sky-400" /> {{ sidebar ? '玩法模式' : '模式：' }}
      </span>
      <div :class="sidebar ? 'flex flex-wrap items-center gap-1.5 text-xs' : 'contents'">
        <button
          type="button"
          @click="emit('change', { subTag: '' })"
          class="px-2.5 py-0.5 rounded-full transition cursor-pointer shrink-0"
          :class="filters.subTag === '' ? 'bg-sky-500 text-white font-semibold' : 'bg-slate-800 text-slate-300 hover:bg-slate-700'"
        >
          全部
        </button>
        <button
          v-for="st in subTags"
          :key="st.tag"
          type="button"
          @click="emit('change', { subTag: filters.subTag === st.tag ? '' : st.tag })"
          class="px-2.5 py-0.5 rounded-full transition cursor-pointer"
          :class="[
            !sidebar && 'shrink-0',
            filters.subTag === st.tag ? 'bg-sky-500 text-white font-semibold' : 'bg-slate-800 text-sky-200 hover:bg-slate-700',
          ]"
        >
          #{{ st.tag }} ({{ st.count }})
        </button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.no-scrollbar::-webkit-scrollbar {
  display: none;
}
.no-scrollbar {
  scrollbar-width: none;
}
</style>
