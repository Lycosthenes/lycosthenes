<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Search } from 'lucide-vue-next'
import { useGameSearch } from '../../composables/games/useGameSearch'
import { externalGameKey } from '../../utils/gameMeta'
import LoadingButton from '../ui/LoadingButton.vue'
import type { GameCandidate } from './gameMetadata'

const props = defineProps<{ mode: 'create' | 'edit'; initialQuery?: string }>()
const emit = defineEmits<{
  apply: [candidate: GameCandidate, overwrite: boolean]
  error: [message: string]
}>()
const query = ref(props.initialQuery ?? '')
const { results, loading, error, search, clear } = useGameSearch()
const candidates = computed<GameCandidate[]>(() => [
  ...(results.value?.steam ?? []).slice(0, 6),
  ...(results.value?.bangumi ?? []).slice(0, 6),
])

watch(query, clear, { flush: 'sync' })
watch(error, message => {
  if (message) emit('error', message)
})
watch(results, response => {
  const affected = response?.degraded_sources?.filter(source => source !== 'Modrinth')
  if (affected?.length) emit('error', affected.join('、') + ' 检索异常，结果可能不完整，请稍后重试。')
})
</script>

<template>
  <div class="min-w-0 rounded-xl bg-slate-950 border border-slate-800 p-3 space-y-2 text-xs">
    <div class="text-slate-300 font-semibold" :class="{ 'text-[11px]': mode === 'edit' }">
      {{ mode === 'edit' ? '搜 Steam / Bangumi 一键回填元数据' : '快捷搜索 Steam / Bangumi 填入' }}
    </div>
    <form class="flex gap-1.5" @submit.prevent="search(query)">
      <input
        v-model="query"
        aria-label="搜索 Steam / Bangumi"
        placeholder="输入游戏名或 Steam AppID..."
        class="min-w-0 flex-1 px-2.5 rounded-lg bg-slate-900 border border-slate-800 text-white"
        :class="mode === 'edit' ? 'py-1' : 'py-1.5'"
      />
      <LoadingButton
        type="submit" :loading="loading" :disabled="!query.trim()" small :icon="Search"
        class="rounded-lg bg-sky-600 hover:bg-sky-500 text-white gap-1"
        :class="mode === 'edit' ? 'px-2.5 py-1' : 'px-3 py-1.5'"
      >
        检索
      </LoadingButton>
    </form>
    <div v-if="candidates.length" class="max-h-36 overflow-y-auto space-y-1.5">
      <div
        v-for="item in candidates"
        :key="externalGameKey(item)"
        class="p-1.5 rounded-lg bg-slate-900 border border-slate-800 flex items-center justify-between gap-2 text-[11px]"
      >
        <div class="flex items-center gap-2 min-w-0">
          <img v-if="item.header_image" :src="item.header_image" alt="" class="w-12 aspect-[460/215] object-cover rounded shrink-0" />
          <div class="truncate">
            <span class="text-white truncate" :class="{ block: mode === 'edit' }">{{ item.name }}</span>
            <span class="font-mono" :class="[mode === 'edit' ? 'text-[10px]' : 'ml-1', 'appid' in item ? 'text-sky-400' : 'text-pink-400']">
              <template v-if="'appid' in item">{{ mode === 'edit' ? 'Steam ' : '#' }}{{ item.appid }}</template>
              <template v-else-if="mode === 'edit'">BGM {{ item.bangumi_id }} · {{ item.release_date || '-' }}</template>
              <template v-else>BGM #{{ item.bangumi_id }}</template>
            </span>
          </div>
        </div>
        <div class="flex gap-1 shrink-0">
          <button
            v-if="mode === 'edit'" type="button" @click="emit('apply', item, false)"
            class="px-1.5 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-emerald-300 cursor-pointer"
          >补空</button>
          <button
            type="button" @click="emit('apply', item, true)"
            class="px-1.5 py-0.5 rounded text-white cursor-pointer"
            :class="'appid' in item ? 'bg-sky-600 hover:bg-sky-500' : 'bg-pink-600 hover:bg-pink-500'"
          >{{ mode === 'edit' ? '覆盖' : '选用' }}</button>
        </div>
      </div>
    </div>
    <div v-else-if="!loading && (mode === 'edit' || results)" class="text-[11px] text-slate-500 py-4 text-center">
      {{ results ? '未找到匹配的游戏' : '点击「检索」从 Steam 与 Bangumi 拉取候选元数据' }}
    </div>
  </div>
</template>
