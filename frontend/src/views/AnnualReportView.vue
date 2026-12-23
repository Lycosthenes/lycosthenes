<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import {
  ArrowLeft,
  BarChart3,
  Clock,
  Gamepad2,
  Tv,
  Crown,
  Flame,
  CalendarDays,
  Link2,
  Zap,
  Sprout,
  Search,
  ExternalLink,
  X,
  Layers,
  Loader2,
} from 'lucide-vue-next'
import {
  api,
  type AnnualReportData,
  type ReportBucket,
  type ReportGameItem,
  type ReportMarathonItem,
} from '../api/client'
import { buildBiliVideoLink, getBiliLinkTarget, isMobileViewport } from '../utils/biliLink'
import { getGameRarity } from '../utils/gameMeta'

defineOptions({ name: 'AnnualReportView' })

const router = useRouter()

type BoardKey = 'hours' | 'sessions' | 'marathon' | 'avg' | 'months'

interface EffectiveGame extends ReportGameItem {
  _dur: number
  _sess: number
  _segs: number
  _months: number
  _totalDur: number
  _firstDate: string
  _lastDate: string
  _mergedChildren: Array<{ id: number; name: string; dur: number; sess: number }>
  _rank?: number
}

const report = ref<AnnualReportData | null>(null)
const loading = ref(true)
const error = ref('')

// 默认选中今年（服务端下发 default_year，加载前先占位当前自然年）
const scope = ref<string>(String(new Date().getFullYear()))
const board = ref<BoardKey>('hours')
const groupMode = ref<'merge' | 'split'>('merge')
const avgMinSessions = ref<number>(3)
const selectedGenre = ref<string>('')
const searchQuery = ref<string>('')
const listLimit = ref<number>(50)

const activeModalGameId = ref<number | null>(null)

const EMPTY_BUCKET: ReportBucket = { dur: 0, sess: 0, segs: 0, months: 0 }

function getBucket(game: ReportGameItem, sc: string): ReportBucket {
  if (sc === 'total') return game.total || EMPTY_BUCKET
  if (sc === '30d') return game['30d'] || EMPTY_BUCKET
  if (sc === '90d') return game['90d'] || EMPTY_BUCKET
  return (game.years && game.years[sc]) || EMPTY_BUCKET
}

function fmtHours(sec: number): string {
  const h = (sec || 0) / 3600
  if (h >= 100) return `${Math.round(h).toLocaleString()}h`
  if (h >= 10) return `${h.toFixed(1)}h`
  if (h >= 1) return `${h.toFixed(2)}h`
  return `${Math.max(1, Math.round((sec || 0) / 60))}m`
}

function getScopeLabel(sc: string): string {
  if (sc === 'total') return '全时期总览'
  if (sc === '30d') return '近 30 天报告'
  if (sc === '90d') return '近 90 天报告'
  return `${sc} 年度直播报告`
}

function computeEffectiveGames(sc: string): EffectiveGame[] {
  if (!report.value) return []
  const raw = report.value.games || []
  const byId = new Map<number, ReportGameItem>(raw.map((g) => [g.id, g]))
  const merged = new Map<number, EffectiveGame>()

  for (const g of raw) {
    const b = getBucket(g, sc)
    const totalB = getBucket(g, 'total')
    if (groupMode.value === 'merge' && g.parent_id && byId.has(g.parent_id)) {
      const pid = g.parent_id
      if (!merged.has(pid)) {
        const p = byId.get(pid)!
        const pb = getBucket(p, sc)
        const pt = getBucket(p, 'total')
        merged.set(pid, {
          ...p,
          _dur: pb.dur,
          _sess: pb.sess,
          _segs: pb.segs,
          _months: pb.months,
          _totalDur: pt.dur,
          _firstDate: p.first_date || '',
          _lastDate: p.last_date || '',
          _mergedChildren: [],
        })
      }
      const target = merged.get(pid)!
      target._dur += b.dur
      target._sess += b.sess
      target._segs += b.segs
      target._months = Math.max(target._months, b.months)
      target._totalDur += totalB.dur
      if (b.dur > 0) {
        target._mergedChildren.push({ id: g.id, name: g.name, dur: b.dur, sess: b.sess })
      }
      if (g.first_date && (!target._firstDate || g.first_date < target._firstDate)) {
        target._firstDate = g.first_date
      }
      if (g.last_date && (!target._lastDate || g.last_date > target._lastDate)) {
        target._lastDate = g.last_date
      }
    } else if (!merged.has(g.id)) {
      merged.set(g.id, {
        ...g,
        _dur: b.dur,
        _sess: b.sess,
        _segs: b.segs,
        _months: b.months,
        _totalDur: totalB.dur,
        _firstDate: g.first_date || '',
        _lastDate: g.last_date || '',
        _mergedChildren: [],
      })
    }
  }

  return Array.from(merged.values()).filter((g) => g._dur > 0 && g._segs > 0)
}

const scopeOptions = computed(() => {
  const yrs = report.value?.years || []
  const yearCount = yrs.length
  return [
    ...yrs.map((y) => ({ key: y, label: `${y} 年度` })),
    { key: 'total', label: yearCount > 1 ? `全时期 (${yearCount}年)` : '全时期' },
    { key: '30d', label: '近 30 天' },
    { key: '90d', label: '近 90 天' },
  ]
})

const effectiveGames = computed(() => computeEffectiveGames(scope.value))

const overview = computed(() => {
  const list = effectiveGames.value
  const totalSec = list.reduce((acc, g) => acc + g._dur, 0)
  const isYear = /^\d{4}$/.test(scope.value)
  const debutCount = isYear
    ? list.filter((g) => g._firstDate && g._firstDate.startsWith(scope.value)).length
    : 0
  let sessText = '0 场'
  if (report.value) {
    if (scope.value === 'total') {
      sessText = `${report.value.total_sessions.toLocaleString()} 场`
    } else if (isYear) {
      sessText = `${(report.value.yearly_sessions[scope.value] || 0).toLocaleString()} 场`
    } else {
      sessText = `${list.reduce((a, g) => a + g._sess, 0).toLocaleString()} 场次`
    }
  }
  const top1 = list.slice().sort((a, b) => b._dur - a._dur)[0] || null
  const topShare = top1 && totalSec > 0 ? ((top1._dur / totalSec) * 100).toFixed(1) : '0'
  return {
    totalHours: Math.round(totalSec / 3600),
    totalDays: (totalSec / 86400).toFixed(1),
    totalGames: list.length,
    debutCount,
    sessText,
    top1,
    topShare,
  }
})

const yearlyBars = computed(() => {
  if (!report.value) return []
  const yrsAsc = report.value.years.slice().reverse()
  const stats = yrsAsc.map((yr) => {
    const list = computeEffectiveGames(yr)
    const hrs = list.reduce((a, g) => a + g._dur, 0) / 3600
    return { yr, hrs, cnt: list.length }
  })
  const maxHrs = Math.max(1, ...stats.map((x) => x.hrs))
  return stats.map((x) => ({
    ...x,
    pct: x.hrs > 0 ? Math.max(6, Math.round((x.hrs / maxHrs) * 100)) : 0,
    labelHrs: x.hrs >= 10 ? `${Math.round(x.hrs)}h` : `${x.hrs.toFixed(1)}h`,
  }))
})

const topGenres = computed(() => {
  const counts = new Map<string, number>()
  for (const g of effectiveGames.value) {
    for (const gn of g.genres || []) {
      counts.set(gn, (counts.get(gn) || 0) + 1)
    }
  }
  return Array.from(counts.entries())
    .sort((a, b) => b[1] - a[1])
    .slice(0, 9)
})

const rankedGames = computed<EffectiveGame[]>(() => {
  let list = effectiveGames.value.slice()
  if (selectedGenre.value) {
    list = list.filter((g) => (g.genres || []).includes(selectedGenre.value))
  }
  if (board.value === 'avg') {
    list = list.filter((g) => g._sess >= avgMinSessions.value)
  }
  if (board.value === 'hours') {
    list.sort((a, b) => b._dur - a._dur || b._sess - a._sess)
  } else if (board.value === 'sessions') {
    list.sort((a, b) => b._sess - a._sess || b._dur - a._dur)
  } else if (board.value === 'avg') {
    list.sort((a, b) => b._dur / Math.max(1, b._sess) - a._dur / Math.max(1, a._sess) || b._dur - a._dur)
  } else if (board.value === 'months') {
    list.sort((a, b) => b._months - a._months || b._dur - a._dur)
  }

  const withRank = list.map((g, i) => ({ ...g, _rank: i + 1 }))
  const q = searchQuery.value.trim().toLowerCase()
  if (!q) return withRank
  return withRank.filter(
    (g) =>
      g.name.toLowerCase().includes(q) ||
      (g.name_en || '').toLowerCase().includes(q) ||
      (g.children_names || []).some((cn) => cn.toLowerCase().includes(q))
  )
})

interface RankedMarathon extends ReportMarathonItem {
  _rank: number
}

const rankedMarathons = computed<RankedMarathon[]>(() => {
  if (!report.value) return []
  let list = (report.value.marathons || []).slice()
  if (scope.value === '30d') {
    list = list.filter((m) => m.stream_date >= report.value!.d30_start)
  } else if (scope.value === '90d') {
    list = list.filter((m) => m.stream_date >= report.value!.d90_start)
  } else if (/^\d{4}$/.test(scope.value)) {
    list = list.filter((m) => m.stream_date.startsWith(scope.value))
  }
  if (selectedGenre.value) {
    const gMap = new Map(report.value.games.map((g) => [g.id, g]))
    list = list.filter((m) => (gMap.get(m.game_id)?.genres || []).includes(selectedGenre.value))
  }
  const withRank = list.map((m, i) => ({ ...m, _rank: i + 1 }))
  const q = searchQuery.value.trim().toLowerCase()
  if (!q) return withRank
  return withRank.filter(
    (m) =>
      m.game_name.toLowerCase().includes(q) ||
      (m.session_title || '').toLowerCase().includes(q) ||
      m.stream_date.includes(q)
  )
})

function gameMetric(g: EffectiveGame): { val: number; text: string; unit: string; subRight: string; subBottom: string } {
  if (board.value === 'hours') {
    return {
      val: g._dur,
      text: fmtHours(g._dur),
      unit: '累计时长',
      subRight: `${g._sess} 场 · 均 ${fmtHours(g._dur / Math.max(1, g._sess))}`,
      subBottom: g._lastDate ? `最近 ${g._lastDate}` : '',
    }
  }
  if (board.value === 'sessions') {
    return {
      val: g._sess,
      text: `${g._sess} 场`,
      unit: '出场场次',
      subRight: `累计 ${fmtHours(g._dur)}`,
      subBottom: g._lastDate ? `最近 ${g._lastDate}` : '',
    }
  }
  if (board.value === 'avg') {
    const avg = g._dur / Math.max(1, g._sess)
    return {
      val: avg,
      text: `${fmtHours(avg)}/场`,
      unit: '场均时长',
      subRight: `${g._sess} 场 · 共 ${fmtHours(g._dur)}`,
      subBottom: g._lastDate ? `最近 ${g._lastDate}` : '',
    }
  }
  return {
    val: g._months,
    text: `${g._months} 个月`,
    unit: '活跃跨度',
    subRight: `${g._sess} 场 · ${fmtHours(g._dur)}`,
    subBottom: g._firstDate && g._lastDate ? `${g._firstDate.slice(0, 7)} ~ ${g._lastDate.slice(0, 7)}` : '',
  }
}

const activeRowCount = computed(() => (board.value === 'marathon' ? rankedMarathons.value.length : rankedGames.value.length))
const showPodium = computed(() => !searchQuery.value.trim() && activeRowCount.value >= 3)

const topMetricValue = computed(() => {
  if (board.value === 'marathon') {
    return Math.max(1, rankedMarathons.value[0]?.duration_sec || 1)
  }
  const first = rankedGames.value[0]
  return first ? Math.max(1, gameMetric(first).val) : 1
})

const podiumGames = computed<EffectiveGame[]>(() => {
  if (!showPodium.value || board.value === 'marathon') return []
  return [rankedGames.value[1]!, rankedGames.value[0]!, rankedGames.value[2]!]
})

const podiumMarathons = computed<RankedMarathon[]>(() => {
  if (!showPodium.value || board.value !== 'marathon') return []
  return [rankedMarathons.value[1]!, rankedMarathons.value[0]!, rankedMarathons.value[2]!]
})

const visibleGames = computed(() => {
  const start = showPodium.value ? 3 : 0
  return rankedGames.value.slice(start, start + listLimit.value)
})

const visibleMarathons = computed(() => {
  const start = showPodium.value ? 3 : 0
  return rankedMarathons.value.slice(start, start + listLimit.value)
})

const remainingCount = computed(() => {
  const start = showPodium.value ? 3 : 0
  const shown = board.value === 'marathon' ? visibleMarathons.value.length : visibleGames.value.length
  return Math.max(0, activeRowCount.value - (start + shown))
})

function marathonJumpHref(m: ReportMarathonItem): string {
  if (!m.bvid) return ''
  return buildBiliVideoLink({
    bvid: m.bvid,
    aid: m.aid,
    cid: m.cid,
    page: m.page || 1,
    startSec: m.local_start ?? m.start_time,
    fallbackWebUrl: m.jump_url,
  })
}

const biliTarget = getBiliLinkTarget()

function setScope(sc: string) {
  scope.value = sc
  listLimit.value = 50
}

function setBoard(b: BoardKey) {
  board.value = b
  listLimit.value = 50
}

function toggleGenre(gn: string) {
  selectedGenre.value = selectedGenre.value === gn ? '' : gn
  listLimit.value = 50
}

function openGameStats(gid: number) {
  if (isMobileViewport()) {
    router.push(`/games/${gid}`)
    return
  }
  activeModalGameId.value = gid
}

const modalStats = computed(() => {
  if (!activeModalGameId.value || !report.value) return null
  const allTotal = computeEffectiveGames('total')
  let g = allTotal.find((x) => x.id === activeModalGameId.value)
  if (!g) {
    const raw = report.value.games.find((x) => x.id === activeModalGameId.value)
    if (raw?.parent_id) {
      g = allTotal.find((x) => x.id === raw.parent_id)
    }
  }
  if (!g) return null

  const byDur = allTotal.slice().sort((a, b) => b._dur - a._dur)
  const bySess = allTotal.slice().sort((a, b) => b._sess - a._sess)
  const byAvg = allTotal.filter((x) => x._sess >= 3).sort((a, b) => b._dur / b._sess - a._dur / a._sess)
  const byMonths = allTotal.slice().sort((a, b) => b._months - a._months || b._dur - a._dur)

  const rawGame = report.value.games.find((x) => x.id === g!.id)
  const childGames = groupMode.value === 'merge' ? report.value.games.filter((x) => x.parent_id === g!.id) : []
  const yrsAsc = report.value.years.slice().reverse()
  const yrData = yrsAsc.map((yr) => {
    let sec = rawGame ? getBucket(rawGame, yr).dur : 0
    for (const ch of childGames) sec += getBucket(ch, yr).dur
    return { yr, hrs: sec / 3600 }
  })
  const maxY = Math.max(1, ...yrData.map((x) => x.hrs))

  return {
    game: g,
    rarity: getGameRarity(g._totalDur),
    rDur: byDur.findIndex((x) => x.id === g!.id) + 1,
    rSess: bySess.findIndex((x) => x.id === g!.id) + 1,
    rAvg: byAvg.findIndex((x) => x.id === g!.id) + 1,
    rMonths: byMonths.findIndex((x) => x.id === g!.id) + 1,
    yrBars: yrData.map((x) => ({
      ...x,
      pct: x.hrs > 0 ? Math.max(6, Math.round((x.hrs / maxY) * 100)) : 0,
      label: x.hrs > 0 ? (x.hrs >= 10 ? `${Math.round(x.hrs)}h` : `${x.hrs.toFixed(1)}h`) : '-',
    })),
  }
})

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && activeModalGameId.value !== null) {
    activeModalGameId.value = null
  }
}

async function loadReport() {
  const cached = api.peekAnnualReportCache()
  if (cached) {
    report.value = cached
    if (cached.default_year) scope.value = cached.default_year
    loading.value = false
  } else {
    loading.value = true
  }
  error.value = ''
  try {
    const fresh = await api.getAnnualReport({
      onRevalidated: (d) => {
        report.value = d
      },
    })
    const hadPrev = Boolean(report.value)
    report.value = fresh
    if (!hadPrev && fresh.default_year) {
      scope.value = fresh.default_year
    } else if (fresh.default_year && !fresh.years.includes(scope.value) && scope.value !== 'total' && scope.value !== '30d' && scope.value !== '90d') {
      scope.value = fresh.default_year
    }
  } catch (e: any) {
    if (!report.value) {
      error.value = e?.message || '加载年度报告失败'
    }
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  loadReport()
  window.addEventListener('keydown', onKeydown)
})

onUnmounted(() => {
  window.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <div class="max-w-7xl mx-auto px-3 sm:px-4 py-4 sm:py-8 space-y-5">
    <!-- 顶部标题栏 -->
    <div class="flex flex-wrap items-end justify-between gap-3">
      <div>
        <div class="flex items-center gap-2 mb-1.5">
          <RouterLink
            to="/"
            class="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-slate-900 border border-slate-800 hover:border-sky-500/45 text-xs text-slate-300 hover:text-white transition"
          >
            <ArrowLeft class="w-3.5 h-3.5" />
            <span>返回游戏陈列馆</span>
          </RouterLink>
          <span
            v-if="report"
            class="text-[11px] text-slate-500 font-mono"
          >
            数据截至 {{ report.anchor_date }}
          </span>
        </div>
        <h1 class="text-xl sm:text-3xl font-extrabold tracking-tight bg-gradient-to-r from-white via-sky-200 to-amber-200 bg-clip-text text-transparent flex items-center gap-2.5">
          <BarChart3 class="w-6 h-6 sm:w-7 sm:h-7 text-sky-400 shrink-0" />
          <span>{{ getScopeLabel(scope) }}</span>
        </h1>
        <p class="text-xs sm:text-sm text-slate-400 mt-1">
          从历年直播回放沉淀出的游戏战绩：支持按年份回顾、类型筛选、查看单场坐牢纪录并直达回放
        </p>
      </div>
    </div>

    <!-- 加载态 -->
    <div v-if="loading && !report" class="py-20 flex flex-col items-center justify-center gap-3 text-slate-400">
      <Loader2 class="w-7 h-7 animate-spin text-sky-400" />
      <span class="text-sm">正在汇总历年直播游戏战绩…</span>
    </div>

    <div v-else-if="error && !report" class="rounded-2xl border border-rose-500/40 bg-rose-950/25 p-8 text-center text-rose-200 text-sm">
      {{ error }}
    </div>

    <template v-else-if="report">
      <!-- KPI + 历年趋势柱状图 -->
      <div class="grid grid-cols-1 lg:grid-cols-12 gap-4">
        <div class="lg:col-span-7 grid grid-cols-2 gap-3">
          <div class="rounded-2xl bg-gradient-to-b from-slate-900/95 to-slate-950 border border-slate-800/90 p-4">
            <div class="flex items-center justify-between text-xs text-slate-400">
              <span>累计游戏时长</span>
              <Clock class="w-4 h-4 text-sky-400" />
            </div>
            <div class="text-2xl sm:text-3xl font-extrabold text-sky-400 mt-1.5 tabular-nums">
              {{ overview.totalHours.toLocaleString() }}h
            </div>
            <div class="text-[11px] text-slate-500 mt-1 truncate">
              折合 {{ overview.totalDays }} 个完整日夜
            </div>
          </div>

          <div class="rounded-2xl bg-gradient-to-b from-slate-900/95 to-slate-950 border border-slate-800/90 p-4">
            <div class="flex items-center justify-between text-xs text-slate-400">
              <span>涉猎游戏数</span>
              <Gamepad2 class="w-4 h-4 text-emerald-400" />
            </div>
            <div class="text-2xl sm:text-3xl font-extrabold text-emerald-400 mt-1.5 tabular-nums">
              {{ overview.totalGames }} <span class="text-sm font-semibold text-slate-400">款</span>
            </div>
            <div class="text-[11px] text-slate-500 mt-1 truncate">
              {{ overview.debutCount > 0 ? `其中 ${overview.debutCount} 款为 ${scope} 年首次开播` : '覆盖多平台直播游戏档案' }}
            </div>
          </div>

          <div class="rounded-2xl bg-gradient-to-b from-slate-900/95 to-slate-950 border border-slate-800/90 p-4">
            <div class="flex items-center justify-between text-xs text-slate-400">
              <span>归档直播场次</span>
              <Tv class="w-4 h-4 text-purple-400" />
            </div>
            <div class="text-2xl sm:text-3xl font-extrabold text-purple-400 mt-1.5 tabular-nums">
              {{ overview.sessText }}
            </div>
            <div class="text-[11px] text-slate-500 mt-1 truncate">
              官方 + 第三方录播多源归并
            </div>
          </div>

          <div class="rounded-2xl bg-gradient-to-b from-slate-900/95 to-slate-950 border border-slate-800/90 p-4">
            <div class="flex items-center justify-between text-xs text-slate-400">
              <span>本区间沉迷王</span>
              <Crown class="w-4 h-4 text-amber-400" />
            </div>
            <div
              class="text-lg sm:text-xl font-extrabold text-amber-300 mt-2 truncate"
              :title="overview.top1?.name || ''"
            >
              {{ overview.top1?.name || '暂无' }}
            </div>
            <div class="text-[11px] text-slate-500 mt-1 truncate tabular-nums">
              {{ overview.top1 ? `${fmtHours(overview.top1._dur)} · 占总时长 ${overview.topShare}%` : '切换年份查看' }}
            </div>
          </div>
        </div>

        <!-- 历年柱状图 + 热门类型筛选 -->
        <div class="lg:col-span-5 rounded-2xl bg-gradient-to-b from-slate-900/95 to-slate-950 border border-slate-800/90 p-4 flex flex-col justify-between">
          <div class="flex items-center justify-between gap-2 mb-2">
            <span class="text-xs font-bold text-slate-200">历年直播游戏时长趋势</span>
            <span class="text-[11px] text-slate-500">点击年份柱子切换</span>
          </div>

          <div
            class="grid gap-2 items-end pt-1"
            :style="{ gridTemplateColumns: `repeat(${Math.max(1, yearlyBars.length)}, minmax(0, 1fr))` }"
          >
            <button
              v-for="bar in yearlyBars"
              :key="bar.yr"
              @click="setScope(scope === bar.yr ? 'total' : bar.yr)"
              class="flex flex-col items-center gap-1 rounded-xl py-1.5 px-1 transition cursor-pointer"
              :class="scope === bar.yr ? 'bg-sky-500/15' : 'hover:bg-slate-800/60'"
              :title="`${bar.yr}年：${bar.labelHrs} · ${bar.cnt}款游戏`"
            >
              <span class="text-[10px] font-semibold text-slate-400 tabular-nums">{{ bar.labelHrs }}</span>
              <div class="w-full max-w-[32px] h-16 rounded-md bg-slate-800/60 flex items-end overflow-hidden">
                <div
                  class="w-full rounded-t-md transition-all duration-300"
                  :class="scope === bar.yr ? 'bg-gradient-to-t from-amber-500 to-yellow-300' : 'bg-gradient-to-t from-sky-600 to-sky-400'"
                  :style="{ height: `${bar.pct}%` }"
                />
              </div>
              <span class="text-[11px] font-bold tabular-nums" :class="scope === bar.yr ? 'text-amber-300' : 'text-slate-300'">
                {{ bar.yr }}
              </span>
              <span class="text-[10px] text-slate-500 tabular-nums">{{ bar.cnt }}款</span>
            </button>
          </div>

          <div class="flex flex-wrap items-center gap-1.5 mt-3 pt-3 border-t border-slate-800/70">
            <span class="text-[11px] text-slate-500 mr-0.5">热门类型：</span>
            <button
              v-if="selectedGenre"
              @click="selectedGenre = ''"
              class="px-2 py-0.5 rounded-full text-[11px] font-semibold bg-sky-500/20 border border-sky-400/60 text-sky-200 cursor-pointer"
            >
              ✕ {{ selectedGenre }}
            </button>
            <button
              v-for="[gn, cnt] in topGenres"
              :key="gn"
              @click="toggleGenre(gn)"
              class="px-2 py-0.5 rounded-full text-[11px] border transition cursor-pointer"
              :class="
                selectedGenre === gn
                  ? 'bg-sky-500/20 border-sky-400 text-sky-200 font-semibold'
                  : 'bg-slate-950/80 border-slate-800 text-slate-400 hover:text-white hover:border-slate-600'
              "
            >
              {{ gn }} <span class="opacity-65">{{ cnt }}</span>
            </button>
          </div>
        </div>
      </div>

      <!-- 筛选与子榜单控制栏 -->
      <div class="rounded-2xl bg-slate-900/90 border border-slate-800/90 p-3.5 sm:p-4 space-y-3">
        <div class="flex flex-wrap items-center justify-between gap-2.5">
          <!-- 时间范围 pills -->
          <div class="flex flex-wrap items-center gap-1.5">
            <button
              v-for="opt in scopeOptions"
              :key="opt.key"
              @click="setScope(opt.key)"
              class="px-3 py-1.5 rounded-xl text-xs font-bold border transition cursor-pointer"
              :class="
                scope === opt.key
                  ? 'bg-gradient-to-r from-sky-500 to-indigo-500 text-white border-sky-400/70 shadow-md shadow-sky-500/25'
                  : 'bg-slate-950/80 text-slate-300 border-slate-800 hover:border-slate-600 hover:text-white'
              "
            >
              {{ opt.label }}
            </button>
          </div>

          <!-- 保留：合并整合包 / 展开整合包 -->
          <div class="inline-flex items-center bg-slate-950 p-1 rounded-xl border border-slate-800 text-xs shrink-0">
            <Layers class="w-3.5 h-3.5 text-slate-500 ml-1.5 mr-1" />
            <button
              @click="groupMode = 'merge'; listLimit = 50"
              class="px-2.5 py-1 rounded-lg font-semibold transition cursor-pointer"
              :class="groupMode === 'merge' ? 'bg-sky-500/20 text-sky-200' : 'text-slate-400 hover:text-slate-200'"
            >
              合并整合包
            </button>
            <button
              @click="groupMode = 'split'; listLimit = 50"
              class="px-2.5 py-1 rounded-lg font-semibold transition cursor-pointer"
              :class="groupMode === 'split' ? 'bg-sky-500/20 text-sky-200' : 'text-slate-400 hover:text-slate-200'"
            >
              展开整合包
            </button>
          </div>
        </div>

        <div class="flex flex-wrap items-center justify-between gap-2.5 pt-2.5 border-t border-slate-800/70">
          <!-- 5 个子维度 Tab -->
          <div class="flex flex-wrap items-center gap-1.5">
            <button
              @click="setBoard('hours')"
              class="px-3 py-1.5 rounded-xl text-xs sm:text-[13px] font-bold border inline-flex items-center gap-1.5 transition cursor-pointer"
              :class="board === 'hours' ? 'bg-gradient-to-r from-sky-500/25 to-indigo-500/25 border-sky-400/65 text-white' : 'bg-slate-950/75 border-slate-800 text-slate-400 hover:text-white'"
            >
              <Flame class="w-3.5 h-3.5 text-orange-400" />
              <span>肝度总时长</span>
            </button>
            <button
              @click="setBoard('sessions')"
              class="px-3 py-1.5 rounded-xl text-xs sm:text-[13px] font-bold border inline-flex items-center gap-1.5 transition cursor-pointer"
              :class="board === 'sessions' ? 'bg-gradient-to-r from-sky-500/25 to-indigo-500/25 border-sky-400/65 text-white' : 'bg-slate-950/75 border-slate-800 text-slate-400 hover:text-white'"
            >
              <CalendarDays class="w-3.5 h-3.5 text-sky-400" />
              <span>常驻出勤</span>
            </button>
            <button
              @click="setBoard('marathon')"
              class="px-3 py-1.5 rounded-xl text-xs sm:text-[13px] font-bold border inline-flex items-center gap-1.5 transition cursor-pointer"
              :class="board === 'marathon' ? 'bg-gradient-to-r from-sky-500/25 to-indigo-500/25 border-sky-400/65 text-white' : 'bg-slate-950/75 border-slate-800 text-slate-400 hover:text-white'"
            >
              <Link2 class="w-3.5 h-3.5 text-rose-400" />
              <span>单场坐牢纪录</span>
            </button>
            <button
              @click="setBoard('avg')"
              class="px-3 py-1.5 rounded-xl text-xs sm:text-[13px] font-bold border inline-flex items-center gap-1.5 transition cursor-pointer"
              :class="board === 'avg' ? 'bg-gradient-to-r from-sky-500/25 to-indigo-500/25 border-sky-400/65 text-white' : 'bg-slate-950/75 border-slate-800 text-slate-400 hover:text-white'"
            >
              <Zap class="w-3.5 h-3.5 text-amber-400" />
              <span>场均上头</span>
            </button>
            <button
              @click="setBoard('months')"
              class="px-3 py-1.5 rounded-xl text-xs sm:text-[13px] font-bold border inline-flex items-center gap-1.5 transition cursor-pointer"
              :class="board === 'months' ? 'bg-gradient-to-r from-sky-500/25 to-indigo-500/25 border-sky-400/65 text-white' : 'bg-slate-950/75 border-slate-800 text-slate-400 hover:text-white'"
            >
              <Sprout class="w-3.5 h-3.5 text-emerald-400" />
              <span>长青老友</span>
            </button>
          </div>

          <div class="flex items-center gap-2 flex-wrap">
            <!-- 场均榜最低场次门槛 -->
            <div v-if="board === 'avg'" class="inline-flex bg-slate-950 p-0.5 rounded-lg border border-slate-800 text-xs">
              <button
                v-for="minN in [3, 5, 10]"
                :key="minN"
                @click="avgMinSessions = minN"
                class="px-2 py-1 rounded-md font-semibold cursor-pointer"
                :class="avgMinSessions === minN ? 'bg-sky-500/20 text-sky-200' : 'text-slate-400 hover:text-slate-200'"
              >
                ≥{{ minN }}场
              </button>
            </div>

            <div class="relative">
              <Search class="w-3.5 h-3.5 text-slate-500 absolute left-3 top-1/2 -translate-y-1/2" />
              <input
                v-model="searchQuery"
                type="text"
                placeholder="查某款游戏排第几名…"
                class="pl-8 pr-3 py-1.5 rounded-xl bg-slate-950 border border-slate-800 text-xs text-slate-100 focus:outline-none focus:border-sky-500 w-48 sm:w-56"
              />
            </div>
          </div>
        </div>
      </div>

      <!-- Top 3 领奖台：游戏维度 -->
      <div v-if="showPodium && board !== 'marathon'" class="grid grid-cols-1 md:grid-cols-3 gap-4 items-end">
        <article
          v-for="g in podiumGames"
          :key="g.id"
          @click="openGameStats(g.id)"
          class="rounded-2xl overflow-hidden border bg-gradient-to-b from-slate-900/95 to-slate-950 cursor-pointer transition hover:-translate-y-1"
          :class="
            g._rank === 1
              ? 'order-first md:order-none border-amber-400/60 shadow-xl shadow-amber-500/10'
              : g._rank === 2
                ? 'border-slate-400/45'
                : 'border-orange-400/45'
          "
        >
          <div class="relative aspect-[460/215] bg-slate-800 overflow-hidden">
            <img
              v-if="g.header_image"
              :src="g.header_image"
              :alt="g.name"
              loading="lazy"
              class="w-full h-full object-cover"
            />
            <div class="absolute inset-0 bg-gradient-to-t from-slate-950/90 via-slate-950/20 to-transparent" />
            <span
              class="absolute top-2.5 left-2.5 px-2.5 py-0.5 rounded-full text-xs font-extrabold"
              :class="
                g._rank === 1
                  ? 'bg-amber-400 text-slate-950'
                  : g._rank === 2
                    ? 'bg-slate-200 text-slate-950'
                    : 'bg-orange-400 text-slate-950'
              "
            >
              {{ g._rank === 1 ? '👑 NO.1 榜首' : g._rank === 2 ? '🥈 NO.2 亚军' : '🥉 NO.3 季军' }}
            </span>
            <span
              class="absolute top-2.5 right-2.5 px-2 py-0.5 rounded-full text-[11px] font-bold border"
              :class="getGameRarity(g._totalDur).badgeClass"
            >
              {{ getGameRarity(g._totalDur).short }}
            </span>
          </div>
          <div class="p-4">
            <h3 class="font-extrabold text-white truncate" :class="g._rank === 1 ? 'text-lg' : 'text-base'">
              {{ g.name }}
            </h3>
            <p class="text-[11.5px] text-slate-500 truncate mt-0.5">
              {{ g.name_en || (g.platforms || []).join(' / ') || '多平台游戏' }}
            </p>
            <div class="mt-3 flex items-baseline justify-between gap-2 tabular-nums">
              <span
                class="font-black tracking-tight"
                :class="
                  g._rank === 1
                    ? 'text-3xl text-amber-300'
                    : g._rank === 2
                      ? 'text-2xl text-slate-200'
                      : 'text-2xl text-orange-300'
                "
              >
                {{ gameMetric(g).text }}
              </span>
              <span class="text-xs text-slate-500">{{ gameMetric(g).unit }}</span>
            </div>
            <div class="mt-3 pt-2.5 border-t border-slate-800/80 flex items-center justify-between text-xs text-slate-400 tabular-nums">
              <span>{{ gameMetric(g).subRight }}</span>
              <span class="text-slate-500">{{ gameMetric(g).subBottom }}</span>
            </div>
          </div>
        </article>
      </div>

      <!-- Top 3 领奖台：单场坐牢纪录 -->
      <div v-if="showPodium && board === 'marathon'" class="grid grid-cols-1 md:grid-cols-3 gap-4 items-end">
        <article
          v-for="m in podiumMarathons"
          :key="`${m.session_id}-${m.game_id}-${m.start_time}`"
          @click="openGameStats(m.game_id)"
          class="rounded-2xl overflow-hidden border bg-gradient-to-b from-slate-900/95 to-slate-950 cursor-pointer transition hover:-translate-y-1"
          :class="
            m._rank === 1
              ? 'order-first md:order-none border-amber-400/60 shadow-xl shadow-amber-500/10'
              : m._rank === 2
                ? 'border-slate-400/45'
                : 'border-orange-400/45'
          "
        >
          <div class="relative aspect-[460/215] bg-slate-800 overflow-hidden">
            <img
              v-if="m.header_image"
              :src="m.header_image"
              :alt="m.game_name"
              loading="lazy"
              class="w-full h-full object-cover"
            />
            <div class="absolute inset-0 bg-gradient-to-t from-slate-950/90 via-slate-950/20 to-transparent" />
            <span
              class="absolute top-2.5 left-2.5 px-2.5 py-0.5 rounded-full text-xs font-extrabold"
              :class="
                m._rank === 1
                  ? 'bg-amber-400 text-slate-950'
                  : m._rank === 2
                    ? 'bg-slate-200 text-slate-950'
                    : 'bg-orange-400 text-slate-950'
              "
            >
              {{ m._rank === 1 ? '👑 NO.1 榜首' : m._rank === 2 ? '🥈 NO.2 亚军' : '🥉 NO.3 季军' }}
            </span>
            <span class="absolute top-2.5 right-2.5 px-2 py-0.5 rounded-full text-[11px] font-mono font-bold bg-slate-950/80 text-sky-200 border border-sky-400/40">
              {{ m.stream_date }}
            </span>
          </div>
          <div class="p-4">
            <h3 class="font-extrabold text-white truncate" :class="m._rank === 1 ? 'text-lg' : 'text-base'">
              {{ m.game_name }}
            </h3>
            <p class="text-[11.5px] text-slate-500 truncate mt-0.5" :title="m.session_title">
              {{ m.session_title }}
            </p>
            <div class="mt-3 flex items-baseline justify-between gap-2 tabular-nums">
              <span
                class="font-black tracking-tight"
                :class="
                  m._rank === 1
                    ? 'text-3xl text-amber-300'
                    : m._rank === 2
                      ? 'text-2xl text-slate-200'
                      : 'text-2xl text-orange-300'
                "
              >
                {{ fmtHours(m.duration_sec) }}
              </span>
              <span class="text-xs text-slate-500">单次连续</span>
            </div>
            <div class="mt-3 pt-2.5 border-t border-slate-800/80 flex items-center justify-between text-xs text-slate-400">
              <span class="font-mono">{{ m.page ? `P${m.page}` : m.stream_date }}</span>
              <a
                v-if="marathonJumpHref(m)"
                :href="marathonJumpHref(m)"
                :target="biliTarget"
                rel="noopener noreferrer"
                referrerpolicy="no-referrer"
                @click.stop
                class="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-sky-500/15 hover:bg-sky-500/30 border border-sky-400/45 text-sky-200 font-bold transition"
              >
                <span>▶ B站空降</span>
              </a>
            </div>
          </div>
        </article>
      </div>

      <!-- 完整榜单列表 -->
      <div class="rounded-2xl bg-slate-900/90 border border-slate-800/90 overflow-hidden">
        <div class="px-4 py-3 border-b border-slate-800 bg-slate-950/55 flex flex-wrap items-center justify-between gap-2 text-xs text-slate-400">
          <span>共 <strong class="text-slate-200">{{ activeRowCount }}</strong> 条上榜</span>
          <span>{{ board === 'marathon' ? '点击「B站空降」直达对应分P与时间点' : '点击任意游戏查看历年战绩与站内回放' }}</span>
        </div>

        <div v-if="activeRowCount === 0" class="py-14 text-center text-sm text-slate-400">
          当前筛选条件下暂无上榜记录，试试放宽年份或类型筛选～
        </div>

        <!-- 游戏榜单行 -->
        <template v-else-if="board !== 'marathon'">
          <div
            v-for="g in visibleGames"
            :key="g.id"
            @click="openGameStats(g.id)"
            class="grid grid-cols-[40px_76px_1fr] md:grid-cols-[54px_92px_1.5fr_1.3fr_150px] items-center gap-3 px-3 sm:px-4 py-3 border-b border-slate-800/60 last:border-b-0 hover:bg-sky-500/5 cursor-pointer transition"
          >
            <div class="text-center font-extrabold tabular-nums text-sm" :class="(g._rank || 99) <= 10 ? 'text-slate-100' : 'text-slate-500'">
              #{{ g._rank }}
            </div>
            <div class="w-[76px] md:w-[92px] aspect-[460/215] rounded-lg overflow-hidden bg-slate-800 border border-slate-700/60 shrink-0">
              <img v-if="g.header_image" :src="g.header_image" :alt="g.name" loading="lazy" class="w-full h-full object-cover" />
            </div>
            <div class="min-w-0">
              <div class="flex items-center gap-1.5 flex-wrap">
                <span
                  class="w-2 h-2 rounded-full shrink-0"
                  :style="{ backgroundColor: getGameRarity(g._totalDur).colorHex }"
                />
                <span class="font-bold text-sm text-slate-100 truncate">{{ g.name }}</span>
                <span
                  v-if="g._mergedChildren.length > 0"
                  class="px-1.5 py-0.5 rounded text-[10px] font-semibold bg-emerald-500/15 border border-emerald-500/35 text-emerald-300"
                >
                  含 {{ g._mergedChildren.length }} 个整合包
                </span>
                <span
                  v-else-if="g.sub_kind === 'modpack'"
                  class="px-1.5 py-0.5 rounded text-[10px] font-semibold bg-emerald-500/15 border border-emerald-500/35 text-emerald-300"
                >
                  整合包
                </span>
              </div>
              <div class="text-[11px] text-slate-500 truncate mt-0.5">
                {{ (g.genres || []).slice(0, 3).join(' · ') || g.name_en || (g.platforms || []).join(' / ') }}
              </div>
            </div>
            <div class="col-span-2 col-start-2 md:col-span-1 md:col-start-auto">
              <div class="flex items-baseline justify-between tabular-nums mb-1">
                <span class="text-sm font-extrabold text-white">{{ gameMetric(g).text }}</span>
                <span class="text-[11px] text-slate-500">{{ Math.max(3, Math.round((gameMetric(g).val / topMetricValue) * 100)) }}%</span>
              </div>
              <div class="h-1.5 rounded-full bg-slate-800 overflow-hidden">
                <div
                  class="h-full rounded-full bg-gradient-to-r from-sky-600 to-sky-400"
                  :style="{ width: `${Math.max(3, Math.round((gameMetric(g).val / topMetricValue) * 100))}%` }"
                />
              </div>
            </div>
            <div class="col-span-2 col-start-2 md:col-span-1 md:col-start-auto md:text-right text-xs text-slate-400 tabular-nums">
              <div>{{ gameMetric(g).subRight }}</div>
              <div class="text-[11px] text-slate-500">{{ gameMetric(g).subBottom }}</div>
            </div>
          </div>
        </template>

        <!-- 单场坐牢纪录行 -->
        <template v-else>
          <div
            v-for="m in visibleMarathons"
            :key="`${m.session_id}-${m.game_id}-${m.start_time}`"
            @click="openGameStats(m.game_id)"
            class="grid grid-cols-[40px_76px_1fr] md:grid-cols-[54px_92px_1.5fr_1.3fr_150px] items-center gap-3 px-3 sm:px-4 py-3 border-b border-slate-800/60 last:border-b-0 hover:bg-sky-500/5 cursor-pointer transition"
          >
            <div class="text-center font-extrabold tabular-nums text-sm" :class="m._rank <= 10 ? 'text-slate-100' : 'text-slate-500'">
              #{{ m._rank }}
            </div>
            <div class="w-[76px] md:w-[92px] aspect-[460/215] rounded-lg overflow-hidden bg-slate-800 border border-slate-700/60 shrink-0">
              <img v-if="m.header_image" :src="m.header_image" :alt="m.game_name" loading="lazy" class="w-full h-full object-cover" />
            </div>
            <div class="min-w-0">
              <div class="flex items-center gap-1.5 flex-wrap">
                <span class="font-bold text-sm text-slate-100 truncate">{{ m.game_name }}</span>
                <span v-if="m.sub_tag" class="px-1.5 py-0.5 rounded text-[10px] bg-slate-800 text-slate-300">{{ m.sub_tag }}</span>
              </div>
              <div class="text-[11px] text-slate-500 truncate mt-0.5" :title="m.session_title">
                {{ m.session_title }}
              </div>
            </div>
            <div class="col-span-2 col-start-2 md:col-span-1 md:col-start-auto">
              <div class="flex items-baseline justify-between tabular-nums mb-1">
                <span class="text-sm font-extrabold text-white">{{ fmtHours(m.duration_sec) }}</span>
                <span class="text-[11px] text-slate-500">{{ Math.max(3, Math.round((m.duration_sec / topMetricValue) * 100)) }}%</span>
              </div>
              <div class="h-1.5 rounded-full bg-slate-800 overflow-hidden">
                <div
                  class="h-full rounded-full bg-gradient-to-r from-rose-500 to-amber-400"
                  :style="{ width: `${Math.max(3, Math.round((m.duration_sec / topMetricValue) * 100))}%` }"
                />
              </div>
            </div>
            <div class="col-span-2 col-start-2 md:col-span-1 md:col-start-auto md:text-right flex md:flex-col items-center md:items-end justify-between gap-1">
              <a
                v-if="marathonJumpHref(m)"
                :href="marathonJumpHref(m)"
                :target="biliTarget"
                rel="noopener noreferrer"
                referrerpolicy="no-referrer"
                @click.stop
                class="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-sky-500/15 hover:bg-sky-500/30 border border-sky-400/45 text-sky-200 text-xs font-bold transition"
              >
                <span>▶ B站空降</span>
              </a>
              <span class="text-[11px] text-slate-500 font-mono">{{ m.stream_date }}{{ m.page ? ` · P${m.page}` : '' }}</span>
            </div>
          </div>
        </template>

        <div v-if="remainingCount > 0" class="p-4 text-center border-t border-slate-800">
          <button
            @click="listLimit += 100"
            class="px-5 py-2 rounded-xl bg-sky-500/15 hover:bg-sky-500/25 border border-sky-400/45 text-sky-200 text-xs font-bold transition cursor-pointer"
          >
            展开更多排名（还有 {{ remainingCount }} 条）
          </button>
        </div>
      </div>
    </template>

    <!-- 桌面端游戏历年战绩弹窗 -->
    <Teleport to="body">
      <div
        v-if="modalStats"
        class="fixed inset-0 z-50 bg-slate-950/80 backdrop-blur-xs flex items-center justify-center p-4"
        @click.self="activeModalGameId = null"
      >
        <div class="w-full max-w-2xl max-h-[88vh] overflow-y-auto rounded-2xl bg-slate-900 border border-sky-500/35 shadow-2xl">
          <div class="relative aspect-[460/200] bg-slate-800 overflow-hidden">
            <img
              v-if="modalStats.game.header_image"
              :src="modalStats.game.header_image"
              :alt="modalStats.game.name"
              class="w-full h-full object-cover"
            />
            <div class="absolute inset-0 bg-gradient-to-t from-slate-900 via-slate-900/20 to-transparent" />
            <span
              class="absolute top-3 left-3 px-2.5 py-0.5 rounded-full text-xs font-bold border"
              :class="modalStats.rarity.badgeClass"
            >
              {{ modalStats.rarity.label }}
            </span>
            <button
              @click="activeModalGameId = null"
              class="absolute top-3 right-3 w-8 h-8 rounded-full bg-slate-950/75 border border-slate-700 text-white flex items-center justify-center hover:bg-slate-800 cursor-pointer"
            >
              <X class="w-4 h-4" />
            </button>
          </div>

          <div class="p-5 space-y-4">
            <div class="flex flex-wrap items-start justify-between gap-3">
              <div>
                <h2 class="text-xl font-extrabold text-white">{{ modalStats.game.name }}</h2>
                <p class="text-xs text-slate-400 mt-0.5">
                  {{ modalStats.game.name_en || '' }}
                  <span v-if="modalStats.game._firstDate"> · {{ modalStats.game._firstDate }} ~ {{ modalStats.game._lastDate }}</span>
                </p>
              </div>
              <RouterLink
                :to="`/games/${modalStats.game.id}`"
                @click="activeModalGameId = null"
                class="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-sky-500/20 hover:bg-sky-500/30 border border-sky-400/50 text-sky-200 text-xs font-bold transition"
              >
                <span>查看全部回放空降点</span>
                <ExternalLink class="w-3.5 h-3.5" />
              </RouterLink>
            </div>

            <div class="grid grid-cols-2 sm:grid-cols-4 gap-2.5 tabular-nums">
              <div class="rounded-xl bg-slate-950/80 border border-slate-800 p-3 text-center">
                <div class="text-[11px] text-slate-500">全期时长榜</div>
                <div class="text-lg font-extrabold text-sky-400 mt-0.5">{{ modalStats.rDur > 0 ? `#${modalStats.rDur}` : '-' }}</div>
                <div class="text-[11px] text-slate-400">{{ fmtHours(modalStats.game._dur) }}</div>
              </div>
              <div class="rounded-xl bg-slate-950/80 border border-slate-800 p-3 text-center">
                <div class="text-[11px] text-slate-500">出勤场次榜</div>
                <div class="text-lg font-extrabold text-sky-400 mt-0.5">{{ modalStats.rSess > 0 ? `#${modalStats.rSess}` : '-' }}</div>
                <div class="text-[11px] text-slate-400">{{ modalStats.game._sess }} 场</div>
              </div>
              <div class="rounded-xl bg-slate-950/80 border border-slate-800 p-3 text-center">
                <div class="text-[11px] text-slate-500">场均上头榜</div>
                <div class="text-lg font-extrabold text-sky-400 mt-0.5">{{ modalStats.rAvg > 0 ? `#${modalStats.rAvg}` : '-' }}</div>
                <div class="text-[11px] text-slate-400">{{ fmtHours(modalStats.game._dur / Math.max(1, modalStats.game._sess)) }}/场</div>
              </div>
              <div class="rounded-xl bg-slate-950/80 border border-slate-800 p-3 text-center">
                <div class="text-[11px] text-slate-500">长青老友榜</div>
                <div class="text-lg font-extrabold text-sky-400 mt-0.5">{{ modalStats.rMonths > 0 ? `#${modalStats.rMonths}` : '-' }}</div>
                <div class="text-[11px] text-slate-400">{{ modalStats.game._months }} 个活跃月</div>
              </div>
            </div>

            <div>
              <div class="text-xs font-bold text-slate-300 mb-2">历年游玩分布</div>
              <div
                class="grid gap-2 items-end"
                :style="{ gridTemplateColumns: `repeat(${Math.max(1, modalStats.yrBars.length)}, minmax(0, 1fr))` }"
              >
                <div v-for="b in modalStats.yrBars" :key="b.yr" class="flex flex-col items-center gap-1">
                  <span class="text-[10px] text-slate-400 tabular-nums">{{ b.label }}</span>
                  <div class="w-full max-w-[30px] h-14 rounded-md bg-slate-800/70 flex items-end overflow-hidden">
                    <div class="w-full rounded-t-md bg-gradient-to-t from-sky-600 to-sky-400" :style="{ height: `${b.pct}%` }" />
                  </div>
                  <span class="text-[11px] font-bold text-slate-400 tabular-nums">{{ b.yr }}</span>
                </div>
              </div>
            </div>

            <div v-if="modalStats.game._mergedChildren.length > 0" class="pt-3 border-t border-slate-800">
              <div class="text-xs font-bold text-emerald-300 mb-2">旗下合并统计的整合包 / 子项目</div>
              <div class="flex flex-wrap gap-2">
                <span
                  v-for="ch in modalStats.game._mergedChildren.slice().sort((a, b) => b.dur - a.dur)"
                  :key="ch.id"
                  class="px-2.5 py-1 rounded-lg text-xs bg-emerald-500/15 border border-emerald-500/35 text-emerald-200 tabular-nums"
                >
                  {{ ch.name }} · {{ fmtHours(ch.dur) }} ({{ ch.sess }}场)
                </span>
              </div>
            </div>
          </div>
        </div>
      </div>
    </Teleport>
  </div>
</template>
