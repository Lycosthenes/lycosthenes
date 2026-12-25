<script setup lang="ts">
import { computed, ref } from 'vue'
import { History, Loader2, Search } from 'lucide-vue-next'
import type { StreamSession } from '../../api/client'
import { formatTimestamp } from '../../utils/format'

const props = defineProps<{
  open: boolean
  sessions: StreamSession[]
  currentSessionId?: number
  canServerSync: boolean
  canLoadOlder: boolean
  fetchingMoreMode: 'latest' | 'older' | 'catchup_backup' | null
  syncRunning: boolean
}>()

const emit = defineEmits<{
  (e: 'select', session: StreamSession): void
  (e: 'fetch-older'): void
}>()

const drawerSearch = ref('')
const drawerOnlyUntagged = ref(false)
let lastDrawerAutoLoadAt = 0

const untaggedSessionsCount = computed(
  () => props.sessions.filter((s) => s.segment_count === 0).length
)

const filteredDrawerSessions = computed(() => {
  const q = drawerSearch.value.trim().toLowerCase()
  return props.sessions.filter((s) => {
    if (drawerOnlyUntagged.value && s.segment_count > 0) return false
    if (!q) return true
    if (s.stream_date.toLowerCase().includes(q) || s.title.toLowerCase().includes(q)) return true
    return s.videos?.some(
      (v) =>
        v.title.toLowerCase().includes(q) ||
        v.bvid.toLowerCase().includes(q) ||
        v.owner_name.toLowerCase().includes(q)
    )
  })
})

function handleDrawerScroll(e: Event) {
  if (!props.canServerSync) return
  const el = e.target as HTMLElement | null
  if (!el) return
  if (drawerSearch.value.trim()) return
  if (props.fetchingMoreMode || props.syncRunning || !props.canLoadOlder) return
  const distanceToBottom = el.scrollHeight - el.scrollTop - el.clientHeight
  if (distanceToBottom < 90 && el.scrollTop > 40) {
    const now = Date.now()
    if (now - lastDrawerAutoLoadAt < 2400) return
    lastDrawerAutoLoadAt = now
    emit('fetch-older')
  }
}
</script>

<template>
  <div
    v-if="open"
    class="mt-2 pt-3 border-t border-slate-800 space-y-3 xl:mt-0 xl:absolute xl:left-0 xl:right-0 xl:top-full xl:mt-1.5 xl:z-50 xl:p-4 xl:rounded-2xl xl:bg-slate-900/98 xl:backdrop-blur-md xl:border xl:border-slate-700 xl:shadow-2xl"
  >
    <div class="flex flex-col sm:flex-row sm:items-center justify-between gap-2">
      <div class="relative flex-1 max-w-md">
        <Search class="w-3.5 h-3.5 text-slate-400 absolute left-3 top-1/2 -translate-y-1/2" />
        <input
          v-model="drawerSearch"
          type="text"
          placeholder="快速搜索日期、直播标题、BV号..."
          class="w-full pl-8 pr-3 py-1.5 rounded-lg bg-slate-950 border border-slate-700 text-xs text-slate-100 focus:outline-none focus:border-sky-500"
        />
      </div>
      <label class="inline-flex items-center gap-2 text-xs text-slate-300 cursor-pointer select-none">
        <input
          v-model="drawerOnlyUntagged"
          type="checkbox"
          class="rounded border-slate-600 bg-slate-950 text-sky-500"
        />
        <span>仅看未打标 ({{ untaggedSessionsCount }})</span>
      </label>
    </div>

    <div
      @scroll="handleDrawerScroll"
      class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4 gap-2 max-h-72 overflow-y-auto pr-1"
    >
      <button
        v-for="s in filteredDrawerSessions"
        :key="s.id"
        @click="emit('select', s)"
        class="text-left p-2.5 rounded-xl border transition cursor-pointer flex flex-col justify-between gap-1.5"
        :class="
          s.id === currentSessionId
            ? 'bg-sky-500/20 border-sky-500 text-white'
            : 'bg-slate-950/80 border-slate-800 hover:border-slate-600 text-slate-200'
        "
      >
        <div class="flex items-center justify-between gap-1 text-[11px]">
          <span class="font-mono font-semibold text-sky-400">{{ s.stream_date }}</span>
          <span
            class="px-1.5 py-0.5 rounded text-[10px] font-medium"
            :class="
              s.segment_count > 0
                ? 'bg-emerald-500/15 text-emerald-300'
                : 'bg-amber-500/15 text-amber-300'
            "
          >
            {{ s.segment_count > 0 ? `已标 ${s.segment_count} 段` : '待打标' }}
          </span>
        </div>
        <div class="text-xs font-medium line-clamp-1">
          {{ s.videos[0]?.title || s.title }}
        </div>
        <div class="flex items-center justify-between text-[10px] text-slate-400">
          <span>
            {{
              s.has_official && s.has_third_party
                ? `官方+第三方 (${s.videos.length}源)`
                : s.has_official
                  ? '官方回放'
                  : `第三方 (${s.videos.length}源)`
            }}
          </span>
          <span class="font-mono">{{ formatTimestamp(s.max_duration) }}</span>
        </div>
      </button>
    </div>

    <div class="flex items-center justify-between pt-1 text-[11px] text-slate-400">
      <span>共 {{ filteredDrawerSessions.length }} / {{ sessions.length }} 场直播</span>
      <button
        v-if="canServerSync && canLoadOlder"
        @click="emit('fetch-older')"
        :disabled="Boolean(fetchingMoreMode)"
        class="text-sky-400 hover:text-sky-300 font-medium inline-flex items-center gap-1 cursor-pointer"
      >
        <Loader2 v-if="fetchingMoreMode === 'older'" class="w-3 h-3 animate-spin" />
        <History v-else class="w-3 h-3" />
        <span>{{ fetchingMoreMode === 'older' ? '拉取中...' : '加载更早 +12 场' }}</span>
      </button>
    </div>
  </div>
</template>
