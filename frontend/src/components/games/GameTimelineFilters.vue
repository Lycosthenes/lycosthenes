<script setup lang="ts">
import { childKindLabels, subKindBadge } from '../../utils/gameMeta'
import { computed } from 'vue'
import { Boxes, Search, Tag } from 'lucide-vue-next'
import type { GameChildBrief } from '../../api/client'
import type { TimelineFilters } from '../../composables/games/useTimelineFilters'

const props = defineProps<{
  layout: 'sidebar' | 'toolbar' | 'sheet'
  filters: TimelineFilters
  yearStats: { counts: Record<string, number>; descYears: string[] }
  sessionCount: number
  children: GameChildBrief[]
  subTags: Array<{ tag: string; count: number }>
}>()
const emit = defineEmits<{ change: [patch: Partial<TimelineFilters>] }>()

const stacked = computed(() => props.layout !== 'toolbar')

const groups = computed(() => {
  const byKind = new Map<string, GameChildBrief[]>()
  for (const ch of props.children) {
    const kind = ch.sub_kind || ''
    if (!byKind.has(kind)) byKind.set(kind, [])
    byKind.get(kind)!.push(ch)
  }
  const order = Object.keys(childKindLabels)
  return Array.from(byKind, ([kind, items]) => ({ kind, items }))
    .sort((a, b) => order.indexOf(a.kind) - order.indexOf(b.kind))
})

const kindOptions = computed(() => groups.value.filter(group => group.kind))
const selectedGroup = computed(() => kindOptions.value.find(({ kind, items }) =>
  props.filters.child === `kind:${kind}` || items.some(ch => ch.id === props.filters.child),
))
const childOptions = computed(() => selectedGroup.value?.items ?? groups.value.flatMap(group => group.items))

const searchKeyword = computed({
  get: () => props.filters.keyword,
  set: (keyword: string) => emit('change', { keyword }),
})
</script>

<template>
  <div :class="layout === 'sidebar' ? 'hidden lg:flex flex-col gap-3.5 px-3.5 py-3.5' : layout === 'toolbar' ? 'lg:hidden space-y-2' : 'sheet-filters space-y-5'">
    <div v-if="layout === 'sidebar'" class="relative">
      <Search class="w-3.5 h-3.5 text-slate-500 absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none" />
      <input
        v-model="searchKeyword"
        type="text"
        placeholder="搜索日期 / #期号 / 备注"
        class="w-full pl-8 pr-2.5 py-1.5 rounded-lg bg-slate-900 border border-slate-800 focus:border-sky-400 outline-none text-xs text-slate-200 placeholder:text-slate-500"
      />
    </div>

    <div :class="stacked ? 'space-y-1.5' : 'flex flex-wrap items-center justify-between gap-2'">
      <div v-if="stacked" class="text-[11px] font-semibold text-slate-400">年份与进度筛选</div>
      <div class="flex items-center gap-1.5" :class="stacked ? 'flex-wrap' : 'overflow-x-auto no-scrollbar max-w-full pb-0.5 sm:pb-0'">
        <template v-if="yearStats.descYears.length > 1">
          <button
            v-for="year in ['all', ...yearStats.descYears]"
            :key="year"
            :aria-pressed="filters.year === year"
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
          :aria-pressed="filters.onlyUnwatched"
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

      <div v-if="!stacked" class="relative w-full sm:w-36">
        <Search class="w-3 h-3 text-slate-500 absolute left-2 top-1/2 -translate-y-1/2 pointer-events-none" />
        <input
          v-model="searchKeyword"
          type="text"
          placeholder="日期 / #期号 / 备注"
          class="w-full pl-6 pr-2 py-1 rounded-lg bg-slate-900 border border-slate-800 focus:border-sky-400 outline-none text-[11.5px] text-slate-200 placeholder:text-slate-500"
        />
      </div>
    </div>

    <div v-if="children.length" class="flex flex-wrap items-center gap-1.5 text-xs pt-0.5">
      <div class="flex flex-wrap items-center gap-1.5" :class="groups.length > 1 && 'w-full'">
        <span class="text-slate-400 inline-flex items-center gap-1 shrink-0" :class="stacked && 'w-full text-[11px] font-semibold'">
          <Boxes class="w-3.5 h-3.5 text-emerald-400" /> {{ stacked ? '按子项筛选' : '子项' }}
        </span>
        <button
          v-for="key in (['all', 'base'] as const)"
          :key="key"
          type="button"
          :aria-pressed="filters.child === key"
          @click="emit('change', { child: key })"
          class="px-2.5 py-0.5 rounded-full transition cursor-pointer shrink-0"
          :class="filters.child === key ? 'bg-emerald-500 text-slate-950 font-bold' : 'bg-slate-800 text-slate-300 hover:bg-slate-700'"
        >
          {{ key === 'all' ? '全部' : '本体 / 未细分' }}
        </button>
        <template v-if="groups.length > 1">
          <button
            v-for="group in kindOptions"
            :key="group.kind"
            type="button"
            :aria-pressed="filters.child === `kind:${group.kind}`"
            @click="emit('change', { child: `kind:${group.kind}` })"
            class="rounded-md px-2 py-1 text-[11px] font-semibold cursor-pointer shrink-0"
            :class="selectedGroup?.kind === group.kind ? 'bg-emerald-400 text-slate-950' : 'text-emerald-300 bg-emerald-500/10 hover:bg-emerald-500/20'"
          >
            {{ subKindBadge(group.kind) }} · {{ group.items.length }} 项
          </button>
        </template>
      </div>
      <div
        class="flex items-center gap-1.5 max-w-full"
        :class="stacked || selectedGroup ? 'flex-wrap' : 'overflow-x-auto no-scrollbar sm:flex-wrap'"
      >
        <button
          v-for="ch in childOptions"
          :key="ch.id"
          type="button"
          :aria-pressed="filters.child === ch.id"
          @click="emit('change', { child: ch.id })"
          class="px-2.5 py-0.5 rounded-full transition cursor-pointer shrink-0"
          :class="filters.child === ch.id ? 'bg-emerald-500 text-slate-950 font-bold' : 'bg-slate-800 text-emerald-200 hover:bg-slate-700'"
        >
          {{ ch.name }} ({{ ch.segment_count }})
        </button>
      </div>
    </div>

    <div v-if="subTags.length" :class="stacked ? 'space-y-1.5' : 'flex items-center gap-1.5 overflow-x-auto no-scrollbar text-xs pt-0.5'">
      <span class="text-slate-400 inline-flex items-center gap-1 shrink-0" :class="stacked && 'text-[11px] font-semibold'">
        <Tag class="w-3.5 h-3.5 text-sky-400" /> {{ stacked ? '玩法模式' : '模式：' }}
      </span>
      <div :class="stacked ? 'flex flex-wrap items-center gap-1.5 text-xs' : 'contents'">
        <button
          type="button"
          :aria-pressed="!filters.subTag"
          @click="emit('change', { subTag: '' })"
          class="px-2.5 py-0.5 rounded-full transition cursor-pointer shrink-0"
          :class="filters.subTag === '' ? 'bg-sky-500 text-white font-semibold' : 'bg-slate-800 text-slate-300 hover:bg-slate-700'"
        >
          全部
        </button>
        <button
          v-for="st in subTags"
          :key="st.tag"
          :aria-pressed="filters.subTag === st.tag"
          type="button"
          @click="emit('change', { subTag: filters.subTag === st.tag ? '' : st.tag })"
          class="px-2.5 py-0.5 rounded-full transition cursor-pointer"
          :class="[
            !stacked && 'shrink-0',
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
.sheet-filters button {
  font-size: 13px;
  min-height: 40px;
  max-width: 100%;
  overflow-wrap: anywhere;
  padding-inline: 12px;
}
.sheet-filters > div > :first-child {
  font-size: 13px;
}

.no-scrollbar::-webkit-scrollbar {
  display: none;
}
.no-scrollbar {
  scrollbar-width: none;
}
</style>
