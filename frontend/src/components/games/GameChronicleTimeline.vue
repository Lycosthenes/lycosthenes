<script setup lang="ts">
import { computed } from 'vue'
import { Calendar, Clock, Sparkles } from 'lucide-vue-next'
import type { GameItem } from '../../api/client'
import { formatHours } from '../../utils/format'
import { getGameRarity } from '../../utils/gameMeta'

const props = defineProps<{
  games: GameItem[]
  order: 'desc' | 'asc'
}>()

const emit = defineEmits<{
  (e: 'select', game: GameItem): void
}>()

interface MonthGameEntry {
  game: GameItem
  durationSec: number
  sessionCount: number
  segmentCount: number
  lastDate: string
  isMultiMonth: boolean
}

interface MonthBucket {
  ym: string
  label: string
  totalSec: number
  entries: MonthGameEntry[]
}

const monthBuckets = computed<MonthBucket[]>(() => {
  const map = new Map<string, MonthGameEntry[]>()
  for (const g of props.games) {
    if (g.monthly_stats && g.monthly_stats.length > 0) {
      const isMulti = g.monthly_stats.length > 1
      for (const ms of g.monthly_stats) {
        const ym = (ms.month || '').trim() || '未归档'
        if (!map.has(ym)) map.set(ym, [])
        map.get(ym)!.push({
          game: g,
          durationSec: ms.duration_sec,
          sessionCount: ms.session_count,
          segmentCount: ms.segment_count,
          lastDate: ms.last_date || g.last_stream_date || '',
          isMultiMonth: isMulti,
        })
      }
    } else {
      const raw = (g.last_stream_date || '').trim()
      const ym = raw.length >= 7 ? raw.slice(0, 7) : '未归档'
      if (!map.has(ym)) map.set(ym, [])
      map.get(ym)!.push({
        game: g,
        durationSec: g.total_duration_sec || 0,
        sessionCount: g.session_count || 0,
        segmentCount: g.segment_count || 0,
        lastDate: raw,
        isMultiMonth: false,
      })
    }
  }

  const keys = Array.from(map.keys()).sort((a, b) => {
    if (a === '未归档') return 1
    if (b === '未归档') return -1
    return props.order === 'desc' ? b.localeCompare(a) : a.localeCompare(b)
  })

  return keys.map((ym) => {
    const list = map.get(ym)!.slice().sort((a, b) => {
      if (a.lastDate !== b.lastDate) {
        return props.order === 'desc' ? b.lastDate.localeCompare(a.lastDate) : a.lastDate.localeCompare(b.lastDate)
      }
      return b.durationSec - a.durationSec
    })
    const totalSec = list.reduce((sum, x) => sum + x.durationSec, 0)
    const label = ym.includes('-') ? `${ym.slice(0, 4)} 年 ${Number(ym.slice(5, 7))} 月` : ym
    return { ym, label, totalSec, entries: list }
  })
})
</script>

<template>
  <div class="relative pl-6 sm:pl-8 space-y-8">
    <!-- 垂直发光时间轴线 -->
    <div
      class="pointer-events-none absolute left-2.5 sm:left-3 top-2 bottom-2 w-0.5 rounded-full bg-gradient-to-b from-sky-400 via-indigo-500/80 to-slate-800"
    />

    <section
      v-for="bucket in monthBuckets"
      :key="bucket.ym"
      class="relative"
    >
      <!-- 时间节点圆点 -->
      <div
        class="absolute -left-[19px] sm:-left-[25px] top-1.5 w-3.5 h-3.5 rounded-full bg-sky-400 ring-4 ring-sky-500/20 shadow-[0_0_16px_rgba(56,189,248,0.85)]"
      />

      <!-- 月份标题栏 -->
      <div class="flex flex-wrap items-baseline justify-between gap-2 mb-3.5">
        <div class="flex items-center gap-2.5">
          <h2 class="text-lg sm:text-xl font-extrabold text-white tracking-tight">
            {{ bucket.label }}
          </h2>
          <span class="px-2 py-0.5 rounded-full bg-slate-900 border border-slate-700/80 text-[11px] font-mono text-sky-300">
            {{ bucket.ym }}
          </span>
        </div>
        <div class="text-xs text-slate-400 flex items-center gap-2">
          <span>当月游玩 <strong class="text-slate-200">{{ bucket.entries.length }}</strong> 款</span>
          <span>·</span>
          <span>当月累计 <strong class="text-sky-300">{{ formatHours(bucket.totalSec) }}</strong></span>
        </div>
      </div>

      <!-- 当月游戏卡片网格 -->
      <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-3">
        <button
          v-for="entry in bucket.entries"
          :key="`${bucket.ym}-${entry.game.id}`"
          @click="emit('select', entry.game)"
          class="group text-left flex items-center gap-3 p-2.5 rounded-xl bg-slate-900/85 hover:bg-slate-800/90 border border-slate-800/90 hover:border-sky-500/60 transition cursor-pointer shadow-sm hover:shadow-lg hover:shadow-sky-500/10"
        >
          <!-- 左侧稀有度微光指示条 + 海报缩略图 -->
          <div class="relative shrink-0 w-24 h-12 sm:w-28 sm:h-14 rounded-lg overflow-hidden bg-slate-950 border border-slate-800">
            <img
              v-if="entry.game.header_image"
              :src="entry.game.header_image"
              :alt="entry.game.name"
              loading="lazy"
              class="w-full h-full object-cover group-hover:scale-105 transition duration-300"
            />
            <div
              v-else
              class="w-full h-full flex items-center justify-center text-[11px] font-bold text-white px-1.5 text-center leading-tight"
              :style="{ backgroundColor: entry.game.color || '#3b82f6' }"
            >
              {{ entry.game.name }}
            </div>
            <span
              class="absolute bottom-1 left-1 w-2 h-2 rounded-full ring-2 ring-slate-950/90"
              :class="getGameRarity(entry.game.total_duration_sec).dotClass"
              :title="`${getGameRarity(entry.game.total_duration_sec).label} · 历史总计 ${formatHours(entry.game.total_duration_sec || 0)}`"
            />
          </div>

          <!-- 右侧信息 -->
          <div class="min-w-0 flex-1 space-y-1">
            <div class="flex items-center gap-1.5">
              <span class="font-bold text-sm text-slate-100 group-hover:text-sky-300 transition truncate">
                {{ entry.game.name }}
              </span>
              <Sparkles
                v-if="entry.game.has_ai_tags"
                class="w-3 h-3 text-violet-300 shrink-0"
                title="含 AI 自动识别切片"
              />
            </div>
            <div class="flex flex-wrap items-center gap-x-2.5 gap-y-0.5 text-[11px] text-slate-400">
              <span class="inline-flex items-center gap-1 text-slate-200 font-medium tabular-nums" :title="entry.isMultiMonth ? `全档总计 ${formatHours(entry.game.total_duration_sec || 0)}` : undefined">
                <Clock class="w-3 h-3 text-sky-400" />
                {{ formatHours(entry.durationSec) }}
              </span>
              <span>{{ entry.sessionCount }} 场 · {{ entry.segmentCount }} 段</span>
              <span
                v-if="entry.lastDate"
                class="inline-flex items-center gap-0.5 font-mono text-slate-500"
              >
                <Calendar class="w-3 h-3" />
                {{ entry.lastDate.slice(5) }}
              </span>
            </div>
          </div>
        </button>
      </div>
    </section>
  </div>
</template>
