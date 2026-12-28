<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { USERSCRIPT_INSTALL_URL } from '../config/links'
import {
  PlusCircle,
  Search,
  Scissors,
  Loader2,
  ExternalLink,
  Layers,
  Calendar,
  RefreshCw,
  History,
  Radio,
  CheckCircle2,
  Sparkles,
  PlugZap,
  Download,
  X,
  Database,
  ArrowLeft,
  Trophy,
} from 'lucide-vue-next'
import { api, type StreamSession, type SyncStatus } from '../api/client'
import { useSiteStore } from '../stores/appStore'
import { reportReplay } from '../api/visit'
import { isBiliBridgeAvailable } from '../lib/biliBridge'
import { localFeedStore } from '../lib/localFeedStore'
import { formatTimestamp, proxiedBiliImage } from '../utils/format'
import { buildBiliSpaceLink, buildBiliVideoLink, getBiliLinkTarget, isMobileViewport } from '../utils/biliLink'
import ContributorLeaderboardModal from '../components/ContributorLeaderboardModal.vue'

defineOptions({ name: 'VideosListView' })

const isMobile = isMobileViewport()
const biliTarget = getBiliLinkTarget()
const router = useRouter()

function formatSourceRowLabel(v: StreamSession['videos'][number], officialCount: number): string {
  if (v.source_type === 'official') {
    if (officialCount > 1) {
      const m = (v.title || '').match(/(\d{1,2})点场/)
      const dur = v.duration > 0 ? formatTimestamp(v.duration) : ''
      if (m) return `官方原流 · ${m[1]}点场${dur ? ` (${dur})` : ''}`
      return `官方原流${dur ? ` (${dur})` : ''}`
    }
    return '官方原流'
  }
  return v.variant === 'clean' ? `${v.owner_name} · 纯净流` : `${v.owner_name} · 弹幕版`
}

// 挑选卡片封面与主标题代表源：多段官方回放时优先最长那一段，避免开场 1 分钟断流碎片抢占封面；
// 视频列表本身仍严格按开播时间先后顺序排列。
function pickSessionDisplayVideo(sess: StreamSession): StreamSession['videos'][number] | undefined {
  const vids = sess.videos || []
  if (vids.length === 0) return undefined
  const officials = vids.filter((v) => v.source_type === 'official')
  const pool = officials.length > 0 ? officials : vids
  let best = pool[0]
  for (const v of pool.slice(1)) {
    if ((v.duration || 0) > (best.duration || 0)) {
      best = v
    }
  }
  return best
}

function formatOffsetBadge(sec: number): string {
  const abs = Math.abs(Math.round(sec))
  const sign = sec >= 0 ? '+' : '-'
  if (abs < 120) return `${sign}${abs}s`
  return `${sign}${formatTimestamp(abs)}`
}

// 数据源模式：
// - 'archive'（默认唯一主路径）：直接读取服务端已统一绑定官方 + 第三方多源与偏移校准的 StreamSession 分页档案库（每页 24 场，全库可搜可筛，零 B站风控、双端一致）
// - 'local'（仅手动按需尝鲜）：仅在用户主动点击「探测 B站刚播新录播」时临时经油猴直连 B站查看尚未被定时任务同步的最新场次，绝不自动进入
const feedMode = ref<'archive' | 'local'>('archive')
const initializing = ref(true)

const modeFilter = ref('')
const tagStatusFilter = ref('')
const completenessFilter = ref('')
const searchQuery = ref('')
const showLeaderboardModal = ref(false)

function getSessionStatusPill(sess: StreamSession): { text: string; cls: string; title: string } | null {
  switch (sess.completeness_status) {
    case 'live_updating':
      return {
        text: '更新中 · 正在追更分P',
        cls: 'bg-sky-950/90 text-sky-200 border-sky-400/50',
        title: sess.completeness_detail || '本场回放仍在更新分P中',
      }
    case 'waiting_official':
      return {
        text: '待官方发布',
        cls: 'bg-amber-950/90 text-amber-200 border-amber-400/50',
        title: sess.completeness_detail || '已有第三方录播，等待官方回放发布',
      }
    case 'historical_archive':
      return {
        text: '历史录播归档',
        cls: 'bg-slate-900/90 text-slate-200 border-slate-500/45',
        title: sess.completeness_detail || '早期历史录播归档（官方回放始于 2021-09-02）',
      }
    case 'missing_official':
      return {
        text: '无官方 · 仅第三方留档',
        cls: 'bg-orange-950/90 text-orange-200 border-orange-500/45',
        title: sess.completeness_detail || '本场暂无官方回放，仅第三方录播留档',
      }
    case 'missing_third_party':
      return {
        text: '仅官方回放',
        cls: 'bg-emerald-950/90 text-emerald-300 border-emerald-500/40',
        title: sess.completeness_detail || '仅有官方回放，暂缺第三方录播',
      }
    case 'duration_mismatch':
      return {
        text: '时长差异 · 疑似缺P',
        cls: 'bg-amber-950/90 text-amber-200 border-amber-500/50',
        title: sess.completeness_detail || '多源时长差异较大',
      }
    case 'complete':
      return {
        text: sess.has_official && sess.has_third_party ? `多源齐全 (${sess.videos.length}源)` : '主播官方回放',
        cls: 'bg-emerald-950/90 text-emerald-300 border-emerald-500/40',
        title: sess.completeness_detail || '本场多源回放已齐备',
      }
    default:
      return null
  }
}

// 服务端分页档案库状态（仅在 feedMode === 'archive' 或非纯数据模式使用）
const ARCHIVE_PAGE_SIZE = 24
const archiveSessions = ref<StreamSession[]>([])
const archivePage = ref(0)
const archiveTotal = ref(0)
const archiveHasMore = ref(false)
const archiveLoading = ref(false)
const archiveError = ref('')

// 快速跳转任意 BV / 非纯数据模式手动导入
const importInput = ref('')
const importSourceType = ref('')
const bindMode = ref<'auto' | 'new' | number>('auto')
const importing = ref(false)
const importError = ref('')

const syncStatus = ref<SyncStatus | null>(null)
const { siteInfo, ensureSiteInfo } = useSiteStore()
const bridgeConnected = ref(false)
const HIDE_BRIDGE_TIP_KEY = 'biliup_hide_bridge_tip'
const hideBridgeTip = ref(localStorage.getItem(HIDE_BRIDGE_TIP_KEY) === 'true')
function dismissBridgeTip() {
  hideBridgeTip.value = true
  localStorage.setItem(HIDE_BRIDGE_TIP_KEY, 'true')
}

const syncingLatest = ref(false)
const syncingOlder = ref(false)
const syncingCatchup = ref(false)
const syncSummary = ref('')
let pollTimer: number | undefined
let archiveSearchTimer: number | undefined

// 滚动到底部自动加载下一批（local 模式自动拉油猴下一批 B站 + lookup；archive 模式自动拉服务端下一页 24 场）
const AUTO_LOAD_KEY = 'biliup_auto_load_older'
const autoLoadOlder = ref(localStorage.getItem(AUTO_LOAD_KEY) !== 'false')
const loadOlderSentinelRef = ref<HTMLElement | null>(null)
const autoLoadNotice = ref('')
const reachedHistoryEnd = ref(false)
let lastAutoLoadAt = 0
let sentinelObserver: IntersectionObserver | null = null

watch(autoLoadOlder, (val) => {
  localStorage.setItem(AUTO_LOAD_KEY, String(val))
})

const localState = localFeedStore.state
const isPureDataMode = computed(() => Boolean(siteInfo.value?.pure_data_mode))
const isAdminPort = computed(() => Boolean(siteInfo.value?.admin_enabled))
const isAnySyncRunning = computed(
  () => syncingLatest.value || syncingOlder.value || syncingCatchup.value || Boolean(syncStatus.value?.running)
)

const isLoadingInitial = computed(() => {
  if (initializing.value) return true
  if (feedMode.value === 'local') {
    return localState.loading && localState.sessions.length === 0
  }
  return archiveLoading.value && archiveSessions.value.length === 0
})

// 本地模式客户端即时过滤（0 服务端请求）
const filteredLocalSessions = computed<StreamSession[]>(() => {
  const q = searchQuery.value.trim().toLowerCase()
  const mode = modeFilter.value
  const tagStatus = tagStatusFilter.value

  return localState.sessions.filter((s) => {
    if (mode === 'official' && !s.has_official) return false
    if (mode === 'third_party_only' && (s.has_official || !s.has_third_party)) return false
    if (mode === 'multi_source' && !(s.has_official && s.has_third_party)) return false

    if (tagStatus === 'untagged' && s.segment_count > 0) return false
    if (tagStatus === 'tagged' && s.segment_count <= 0) return false
    if (tagStatus === 'ai_draft' && (!s.ai_draft_count || s.ai_draft_count <= 0)) return false

    if (!q) return true
    if ((s.stream_date || '').toLowerCase().includes(q)) return true
    if ((s.title || '').toLowerCase().includes(q)) return true
    if (s.games?.some((g) => g.name.toLowerCase().includes(q))) return true
    return s.videos?.some(
      (v) =>
        (v.title || '').toLowerCase().includes(q) ||
        (v.bvid || '').toLowerCase().includes(q) ||
        (v.owner_name || '').toLowerCase().includes(q)
    )
  })
})

const displayedSessions = computed<StreamSession[]>(() =>
  feedMode.value === 'local' ? filteredLocalSessions.value : archiveSessions.value
)

const nextUntaggedSession = computed(() =>
  displayedSessions.value.find((s) => s.segment_count === 0 && s.videos?.length > 0)
)

const canLoadMoreLocal = computed(() => feedMode.value === 'local' && bridgeConnected.value && localFeedStore.hasMore())

const canLoadMoreArchive = computed(() => feedMode.value === 'archive' && archiveHasMore.value)

const canServerSyncOlder = computed(() => {
  if (!siteInfo.value || isPureDataMode.value || !isAdminPort.value) return false
  if (reachedHistoryEnd.value) return false
  if (!syncStatus.value) return true
  return syncStatus.value.official_has_more || syncStatus.value.backup_has_more
})

function maybeTriggerAutoLoadMore() {
  if (!autoLoadOlder.value) return
  if (initializing.value) return
  // 正在关键词搜索时不自动翻页拉取，避免干扰精确查找
  if (feedMode.value === 'local' && searchQuery.value.trim()) return

  const scrollTop = window.scrollY || document.documentElement.scrollTop || 0
  if (scrollTop < 120) return
  const now = Date.now()
  if (now - lastAutoLoadAt < 2000) return

  if (feedMode.value === 'local') {
    if (!canLoadMoreLocal.value || localState.loading || !siteInfo.value) return
    lastAutoLoadAt = now
    handleLoadNextLocalBatch()
    return
  }

  // archive 模式：优先加载服务端下一页 24 场
  if (canLoadMoreArchive.value && !archiveLoading.value) {
    lastAutoLoadAt = now
    loadArchivePage(archivePage.value + 1, true)
    return
  }

  // 非纯数据模式下服务端已翻完所有入库页时，才触发向 B站同步更早历史
  if (!isPureDataMode.value && canServerSyncOlder.value && !isAnySyncRunning.value) {
    lastAutoLoadAt = now
    autoLoadNotice.value = '已滚动到底部，正在自动加载更早场次的直播回放...'
    handleSync('older', true)
  }
}

function setupSentinelObserver() {
  if (sentinelObserver) {
    sentinelObserver.disconnect()
    sentinelObserver = null
  }
  if (!loadOlderSentinelRef.value || typeof IntersectionObserver === 'undefined') return
  sentinelObserver = new IntersectionObserver(
    (entries) => {
      if (entries.some((e) => e.isIntersecting)) {
        maybeTriggerAutoLoadMore()
      }
    },
    { root: null, rootMargin: '420px 0px', threshold: 0.01 }
  )
  sentinelObserver.observe(loadOlderSentinelRef.value)
}

watch(loadOlderSentinelRef, () => {
  setupSentinelObserver()
})

async function handleLoadNextLocalBatch() {
  const info = await ensureSiteInfo()
  if (!info || !bridgeConnected.value) return
  try {
    await localFeedStore.loadNextBatch(info)
  } catch {
    // 错误已记录在 localState.error
  }
}

async function handleRefreshLocalFeed() {
  const info = await ensureSiteInfo()
  if (!info || !bridgeConnected.value) return
  feedMode.value = 'local'
  try {
    await localFeedStore.resetAndLoadFirstBatch(info)
  } catch {
    // 错误已记录在 localState.error
  }
}

async function loadArchivePage(page: number, append = false) {
  if (archiveLoading.value) return
  archiveLoading.value = true
  archiveError.value = ''
  try {
    const res = await api.listSessions({
      q: searchQuery.value.trim() || undefined,
      mode: modeFilter.value || undefined,
      tag_status: tagStatusFilter.value || undefined,
      completeness: completenessFilter.value || undefined,
      page,
      page_size: ARCHIVE_PAGE_SIZE,
    })
    const items = res.items || []
    if (append) {
      const seenIds = new Set(archiveSessions.value.map((s) => s.id))
      for (const item of items) {
        if (!seenIds.has(item.id)) {
          archiveSessions.value.push(item)
          seenIds.add(item.id)
        }
      }
    } else {
      archiveSessions.value = items
    }
    archivePage.value = page
    archiveTotal.value = res.total ?? archiveSessions.value.length
    archiveHasMore.value = Boolean(res.has_more)
  } catch (e: any) {
    archiveError.value = e?.message || '加载服务端档案库失败'
  } finally {
    archiveLoading.value = false
  }
}

function switchToArchiveSearch() {
  feedMode.value = 'archive'
  loadArchivePage(1, false)
}

async function switchBackToLocalFeed() {
  feedMode.value = 'local'
  if (localState.sessions.length === 0 && bridgeConnected.value) {
    await handleLoadNextLocalBatch()
  }
}

function formatSyncTime(iso?: string): string {
  if (!iso) return '尚未同步'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return '刚刚'
  return d.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit' })
}

async function fetchSyncStatus() {
  try {
    const prevRunning = syncStatus.value?.running
    const st = await api.getSyncStatus()
    syncStatus.value = st
    if (prevRunning && !st.running) {
      if (feedMode.value === 'archive') {
        await loadArchivePage(1, false)
      }
      if (st.last_result && (st.last_result.imported_official > 0 || st.last_result.imported_backup > 0)) {
        syncSummary.value = `后台自动同步完成：新增官方回放 ${st.last_result.imported_official} 条，第三方备份 ${st.last_result.imported_backup} 条（共收录 ${st.total_sessions} 场直播）`
      }
    }
    if (st.running) {
      schedulePoll()
    }
  } catch {
    // ignore transient status error
  }
}

function schedulePoll() {
  clearTimeout(pollTimer)
  pollTimer = window.setTimeout(fetchSyncStatus, 1800)
}

async function handleSync(mode: 'latest' | 'older' | 'catchup_backup', fromAutoScroll = false) {
  if (mode === 'latest') syncingLatest.value = true
  else if (mode === 'older') syncingOlder.value = true
  else syncingCatchup.value = true

  importError.value = ''
  if (!fromAutoScroll) {
    syncSummary.value = ''
    autoLoadNotice.value = ''
  }
  try {
    const res = await api.syncDualAccounts({
      mode,
      count: 12,
      sync_official: mode !== 'catchup_backup',
      sync_backup: true,
    })
    syncStatus.value = res.status
    const label =
      mode === 'latest'
        ? '最新直播巡检完成'
        : mode === 'catchup_backup'
          ? `第三方录播按日期补齐完成 (覆盖至 ${res.target_date || '最早场次'})`
          : `历史直播拉取完成 (双源日期已对齐至 ${res.target_date || '目标日期'})`
    if (res.imported_official === 0 && res.imported_backup === 0) {
      if (mode === 'older' && !res.status.official_has_more && !res.status.backup_has_more) {
        reachedHistoryEnd.value = true
      }
      const emptyMsg =
        mode === 'latest'
          ? `最新直播均已在库中（当前共 ${res.status.total_sessions} 场）`
          : mode === 'catchup_backup'
            ? `已扫描备份号 ${res.scanned_backup} 条投稿至 ${res.target_date || '最早场次'}，可配对的第三方录播已全部补齐`
            : '已抵达当前合集末尾，暂无更早的新直播可导入'
      syncSummary.value = emptyMsg
      if (fromAutoScroll) autoLoadNotice.value = emptyMsg
    } else {
      const doneMsg = `${label}：新增官方回放 ${res.imported_official} 条，第三方备份录播 ${res.imported_backup} 条（新增 ${res.new_sessions} 场直播，跳过断流短片 ${res.skipped_short} 条）`
      syncSummary.value = doneMsg
      if (fromAutoScroll) {
        autoLoadNotice.value = `已自动加载 +${res.new_sessions} 场更早直播（对齐至 ${res.target_date || '更早日期'} · 共 ${res.status.total_sessions} 场）`
      }
    }
    if (feedMode.value === 'archive') {
      await loadArchivePage(1, false)
    }
  } catch (e: any) {
    importError.value = e.message || '同步失败'
    if (fromAutoScroll) autoLoadNotice.value = `自动加载失败：${e.message || '网络异常'}`
  } finally {
    syncingLatest.value = false
    syncingOlder.value = false
    syncingCatchup.value = false
  }
}

function handleBridgeReadyEvent() {
  bridgeConnected.value = isBiliBridgeAvailable()
}

function waitForBridgeBrief(ms = 320): Promise<boolean> {
  if (isBiliBridgeAvailable()) return Promise.resolve(true)
  return new Promise((resolve) => {
    let settled = false
    const onReady = () => {
      if (settled) return
      settled = true
      window.removeEventListener('biliup:bridge-ready', onReady)
      resolve(isBiliBridgeAvailable())
    }
    window.addEventListener('biliup:bridge-ready', onReady)
    window.setTimeout(() => {
      if (settled) return
      settled = true
      window.removeEventListener('biliup:bridge-ready', onReady)
      resolve(isBiliBridgeAvailable())
    }, ms)
  })
}

onMounted(async () => {
  window.addEventListener('biliup:bridge-ready', handleBridgeReadyEvent)

  // 默认始终以服务端本地绑定好的 StreamSession 档案库作为唯一主数据源（免等待油猴、零客户端拼场错位、零 B站列表风控）
  feedMode.value = 'archive'
  const [info, hasBridge] = await Promise.all([
    ensureSiteInfo(),
    waitForBridgeBrief(320),
    loadArchivePage(1, false),
  ])
  bridgeConnected.value = hasBridge

  if (info && !info.pure_data_mode) {
    fetchSyncStatus()
  }

  initializing.value = false
  setupSentinelObserver()
})

onUnmounted(() => {
  clearTimeout(pollTimer)
  clearTimeout(archiveSearchTimer)
  window.removeEventListener('biliup:bridge-ready', handleBridgeReadyEvent)
  if (sentinelObserver) {
    sentinelObserver.disconnect()
    sentinelObserver = null
  }
})

watch([modeFilter, tagStatusFilter, completenessFilter, searchQuery], () => {
  if (feedMode.value !== 'archive') return
  clearTimeout(archiveSearchTimer)
  archiveSearchTimer = window.setTimeout(() => {
    loadArchivePage(1, false)
  }, 220)
})

async function handleImport() {
  const raw = importInput.value.trim()
  if (!raw) return
  importing.value = true
  importError.value = ''
  const bvMatch = raw.match(/BV[0-9A-Za-z]{10}/)

  if ((siteInfo.value?.pure_data_mode || bridgeConnected.value) && bvMatch) {
    importing.value = false
    importInput.value = ''
    router.push(`/workbench/${bvMatch[0]}`)
    return
  }

  try {
    const video = await api.importVideo({
      input: raw,
      source_type: importSourceType.value || undefined,
      session_id: typeof bindMode.value === 'number' ? bindMode.value : undefined,
      force_new_session: bindMode.value === 'new',
    })
    importInput.value = ''
    router.push(`/workbench/${video.bvid}`)
  } catch (e: any) {
    if (bvMatch && isBiliBridgeAvailable()) {
      importInput.value = ''
      router.push(`/workbench/${bvMatch[0]}`)
      return
    }
    importError.value = e.message || '导入失败'
  } finally {
    importing.value = false
  }
}
</script>

<template>
  <div class="max-w-7xl mx-auto px-3 sm:px-4 py-4 sm:py-8 space-y-4 sm:space-y-5">
    <!-- 顶部状态条：默认统一使用服务端已绑定多源场次库（仅桌面端展示） -->
    <div
      v-if="!isMobile && (bridgeConnected || !hideBridgeTip || feedMode === 'local')"
      class="hidden md:flex rounded-xl border px-4 py-2.5 flex-wrap items-center justify-between gap-2.5 text-xs"
      :class="
        feedMode === 'local'
          ? 'bg-amber-950/20 border-amber-500/35'
          : 'bg-slate-900/90 border-slate-800'
      "
    >
      <div class="flex flex-wrap items-center gap-2 min-w-0">
        <Database
          v-if="feedMode === 'archive'"
          class="w-4 h-4 shrink-0 text-sky-400"
        />
        <PlugZap
          v-else
          class="w-4 h-4 shrink-0 text-amber-400"
        />

        <template v-if="feedMode === 'archive'">
          <span class="text-slate-100 font-medium">
            服务端统一多源绑定库 · 官方 + 第三方已按场次归并对齐（共匹配 {{ archiveTotal }} 场）
          </span>
          <span
            v-if="bridgeConnected"
            class="px-2 py-0.5 rounded-full bg-emerald-500/15 border border-emerald-500/30 text-emerald-300 text-[11px]"
          >
            油猴已就绪（辅助工作台雪碧图）
          </span>
        </template>

        <template v-else>
          <span class="text-amber-200 font-medium">
            手动临时探测 B 站模式（官方 {{ localState.totalFetchedOfficial }} · 第三方 {{ localState.totalFetchedBackup }} · 仅供尝鲜尚未定时同步的新播场次）
          </span>
          <span v-if="localState.error" class="text-rose-400">{{ localState.error }}</span>
        </template>
      </div>

      <div class="flex flex-wrap items-center gap-2 shrink-0">
        <template v-if="feedMode === 'archive'">
          <button
            @click="showLeaderboardModal = true"
            class="px-2.5 py-1.5 rounded-lg bg-amber-500/10 hover:bg-amber-500/20 border border-amber-400/35 text-amber-200 font-semibold inline-flex items-center gap-1.5 transition cursor-pointer"
            title="查看社区切片与帮认游戏协作者荣誉榜"
          >
            <Trophy class="w-3.5 h-3.5 text-amber-400" />
            <span>协作者荣誉榜</span>
          </button>
          <button
            @click="loadArchivePage(1, false)"
            :disabled="archiveLoading"
            class="px-2.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 disabled:opacity-50 border border-slate-700 text-slate-200 inline-flex items-center gap-1.5 cursor-pointer"
          >
            <RefreshCw class="w-3.5 h-3.5" :class="archiveLoading ? 'animate-spin' : ''" />
            <span>刷新列表</span>
          </button>
          <button
            v-if="bridgeConnected"
            @click="switchBackToLocalFeed"
            class="px-2.5 py-1.5 rounded-lg bg-slate-900 hover:bg-slate-800 border border-slate-700 text-slate-300 inline-flex items-center gap-1 cursor-pointer"
            title="仅在主播刚下播、服务端定时任务尚未同步时，临时用油猴直连 B站查看最新投稿"
          >
            <PlugZap class="w-3.5 h-3.5 text-emerald-400" />
            <span>探测 B站刚播新录播</span>
          </button>
          <template v-else>
            <a
              :href="USERSCRIPT_INSTALL_URL"
              target="_blank"
              rel="noopener"
              class="px-3 py-1.5 rounded-lg bg-violet-600/90 hover:bg-violet-500 font-semibold text-white inline-flex items-center gap-1.5 transition"
              title="列表浏览无需油猴；仅在进入尚无雪碧图缓存的老场次打标工作台时作为辅助"
            >
              <Download class="w-3.5 h-3.5" />
              <span>安装打标辅助油猴</span>
            </a>
            <button
              v-if="!hideBridgeTip"
              @click="dismissBridgeTip"
              class="p-1 rounded-lg text-slate-500 hover:text-slate-300 hover:bg-slate-800 cursor-pointer"
              title="收起提示"
            >
              <X class="w-3.5 h-3.5" />
            </button>
          </template>
        </template>

        <template v-else>
          <button
            @click="switchToArchiveSearch"
            class="px-3 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 font-semibold text-white inline-flex items-center gap-1.5 cursor-pointer"
          >
            <ArrowLeft class="w-3.5 h-3.5" />
            <span>返回服务端统一场次库</span>
          </button>
          <button
            @click="handleRefreshLocalFeed"
            :disabled="localState.loading"
            class="px-2.5 py-1.5 rounded-lg bg-slate-900 hover:bg-slate-800 border border-amber-500/40 text-amber-200 disabled:opacity-50 inline-flex items-center gap-1.5 cursor-pointer"
          >
            <RefreshCw class="w-3.5 h-3.5" :class="localState.loading ? 'animate-spin' : ''" />
            <span>{{ localState.loading ? '探测中...' : '重新探测' }}</span>
          </button>
        </template>
      </div>
    </div>

    <!-- 自动获取与双号同步状态控制台（仅本机管理端口桌面端展示；公网访客直接享受按需分页档案库） -->
    <div
      v-if="!isMobile && siteInfo && !siteInfo.pure_data_mode && isAdminPort"
      class="hidden md:block rounded-2xl bg-slate-900 border border-slate-800 p-6 space-y-4"
    >
      <div class="flex flex-col lg:flex-row lg:items-center justify-between gap-4">
        <div class="space-y-1">
          <div class="flex flex-wrap items-center gap-2 text-base font-bold text-white">
            <Radio class="w-5 h-5 text-emerald-400" />
            <span>
              自动获取直播回放库 · {{ siteInfo.target_up_name }}({{ siteInfo.target_up_mid }})
              <template v-if="siteInfo.backup_sources && siteInfo.backup_sources.length > 0">
                &amp; {{ siteInfo.backup_sources.map((s) => `${s.short_name || s.name}(${s.mid})`).join(' / ') }}
              </template>
              <template v-else-if="siteInfo.backup_up_mid">
                &amp; {{ siteInfo.backup_up_name || '第三方备份' }}({{ siteInfo.backup_up_mid }})
              </template>
            </span>
            <span
              v-if="syncStatus?.auto_sync_enabled"
              class="px-2 py-0.5 rounded-full text-[11px] font-medium bg-emerald-500/15 text-emerald-300 border border-emerald-500/30"
            >
              后台每 {{ syncStatus.interval_minutes }} 分钟自动巡检
            </span>
          </div>
          <p class="text-xs text-slate-400 leading-relaxed">
            已接入免 WBI 零风控直拉通道：自动同步官方回放系列
            <code v-if="siteInfo.official_series_id" class="text-emerald-300">Series {{ siteInfo.official_series_id }}</code>
            与第三方备份号最新投稿（按配置过滤非目标主播视频，自动配对纯净流 / 弹幕版 / 官方原流）。
          </p>
        </div>

        <div class="flex flex-wrap items-center gap-2 shrink-0">
          <button
            @click="handleSync('latest')"
            :disabled="isAnySyncRunning"
            class="px-3.5 py-2 rounded-xl bg-emerald-600/20 border border-emerald-500/40 hover:bg-emerald-600/30 disabled:opacity-50 text-xs font-semibold text-emerald-300 inline-flex items-center gap-1.5 cursor-pointer"
          >
            <RefreshCw class="w-3.5 h-3.5" :class="syncingLatest || syncStatus?.running ? 'animate-spin' : ''" />
            <span>{{ syncingLatest || syncStatus?.running ? '正在自动获取最新直播...' : '拉取最新直播' }}</span>
          </button>

          <button
            @click="handleSync('older')"
            :disabled="isAnySyncRunning || !canServerSyncOlder"
            class="px-3.5 py-2 rounded-xl bg-sky-600/20 border border-sky-500/40 hover:bg-sky-600/30 disabled:opacity-50 text-xs font-semibold text-sky-300 inline-flex items-center gap-1.5 cursor-pointer"
          >
            <History class="w-3.5 h-3.5" :class="syncingOlder ? 'animate-spin' : ''" />
            <span>{{ syncingOlder ? '正在按日期对齐拉取历史...' : '获取更早的历史直播 (+12场)' }}</span>
          </button>

          <button
            v-if="syncStatus && syncStatus.missing_backup_sessions > 0"
            @click="handleSync('catchup_backup')"
            :disabled="isAnySyncRunning"
            class="px-3.5 py-2 rounded-xl bg-amber-500/20 border border-amber-500/45 hover:bg-amber-500/30 disabled:opacity-50 text-xs font-semibold text-amber-200 inline-flex items-center gap-1.5 cursor-pointer"
          >
            <Layers class="w-3.5 h-3.5" :class="syncingCatchup ? 'animate-spin' : ''" />
            <span>{{ syncingCatchup ? '正在补齐第三方录播...' : `补齐缺失第三方录播 (${syncStatus.missing_backup_sessions}场)` }}</span>
          </button>

          <RouterLink
            v-if="nextUntaggedSession"
            :to="`/workbench/${nextUntaggedSession.videos[0].bvid}`"
            class="px-3.5 py-2 rounded-xl bg-indigo-600 hover:bg-indigo-500 text-xs font-semibold text-white inline-flex items-center gap-1.5 transition"
          >
            <Sparkles class="w-3.5 h-3.5" />
            <span>进入下一场待打标</span>
          </RouterLink>
        </div>
      </div>

      <div
        v-if="syncStatus"
        class="px-3.5 py-2.5 rounded-xl bg-slate-950/80 border border-slate-800/90 flex flex-wrap items-center justify-between gap-2 text-xs"
      >
        <div class="flex flex-wrap items-center gap-3 text-slate-300">
          <span v-if="syncStatus.running" class="inline-flex items-center gap-1.5 text-amber-300 font-medium">
            <Loader2 class="w-3.5 h-3.5 animate-spin" />
            后台正在自动同步 B站最新直播回放，完成后将自动刷新列表...
          </span>
          <span v-else class="inline-flex items-center gap-1.5 text-emerald-400">
            <CheckCircle2 class="w-3.5 h-3.5" />
            上次同步：{{ formatSyncTime(syncStatus.last_sync_at) }}
          </span>
          <span class="text-slate-600">|</span>
          <span>共收录 <strong class="text-white">{{ syncStatus.total_sessions }}</strong> 场直播 ({{ syncStatus.total_videos }} 个视频源)</span>
          <span class="text-slate-600">|</span>
          <span class="text-amber-300">待打标 <strong>{{ syncStatus.untagged_sessions }}</strong> 场</span>
          <span class="text-emerald-400">已打标 <strong>{{ syncStatus.tagged_sessions }}</strong> 场</span>
        </div>
        <span v-if="syncStatus.last_error" class="text-rose-400">{{ syncStatus.last_error }}</span>
      </div>

      <p v-if="syncSummary" class="text-xs text-emerald-400">{{ syncSummary }}</p>

      <div class="pt-3 border-t border-slate-800/80">
        <div class="flex items-center gap-1.5 text-xs font-medium text-slate-300 mb-2">
          <PlusCircle class="w-3.5 h-3.5 text-sky-400" />
          <span>手动补充指定 BV 号（如其他录播组备份、特殊单场回放）</span>
        </div>
        <form @submit.prevent="handleImport" class="grid grid-cols-1 md:grid-cols-12 gap-3">
          <input
            v-model="importInput"
            type="text"
            placeholder="粘贴 BV号 或 https://www.bilibili.com/video/BV..."
            class="md:col-span-5 px-4 py-2.5 rounded-xl bg-slate-950 border border-slate-700 text-sm text-slate-100 focus:outline-none focus:border-sky-500"
          />
          <select
            v-model="importSourceType"
            class="md:col-span-2 px-3 py-2.5 rounded-xl bg-slate-950 border border-slate-700 text-xs text-slate-200 focus:outline-none focus:border-sky-500"
          >
            <option value="">自动识别(官方/第三方)</option>
            <option value="official">主播官方回放</option>
            <option value="third_party">第三方他人录播</option>
          </select>
          <select
            v-model="bindMode"
            class="md:col-span-3 px-3 py-2.5 rounded-xl bg-slate-950 border border-slate-700 text-xs text-slate-200 focus:outline-none focus:border-sky-500"
          >
            <option value="auto">按直播日期自动归并场次</option>
            <option value="new">强制新建独立场次(如一天两播)</option>
            <optgroup v-if="displayedSessions.length > 0" label="手动并入已有直播场次以对齐：">
              <option v-for="s in displayedSessions.slice(0, 30)" :key="s.id" :value="s.id">
                并入：{{ s.stream_date }} ({{ s.videos[0]?.title.slice(0, 18) }}...)
              </option>
            </optgroup>
          </select>
          <button
            type="submit"
            :disabled="importing"
            class="md:col-span-2 px-4 py-2.5 rounded-xl bg-sky-600 hover:bg-sky-500 disabled:opacity-50 text-sm font-semibold text-white flex items-center justify-center gap-1.5 cursor-pointer"
          >
            <Loader2 v-if="importing" class="w-4 h-4 animate-spin" />
            <Scissors v-else class="w-4 h-4" />
            <span>导入打标</span>
          </button>
        </form>
        <p v-if="importError" class="text-xs text-rose-400 mt-2">{{ importError }}</p>
      </div>
    </div>

    <!-- 纯数据模式 + 油猴已连接：极简粘贴任意 BV 直达工作台（仅桌面端） -->
    <form
      v-else-if="!isMobile && isPureDataMode && bridgeConnected"
      @submit.prevent="handleImport"
      class="hidden md:flex flex-row items-center gap-2"
    >
      <div class="relative flex-1">
        <PlusCircle class="w-4 h-4 text-slate-500 absolute left-3 top-1/2 -translate-y-1/2" />
        <input
          v-model="importInput"
          type="text"
          placeholder="粘贴任意 B站直播回放链接或 BV 号，直接用油猴打开极速打标工作台..."
          class="w-full pl-9 pr-3 py-2 rounded-xl bg-slate-900/80 border border-slate-800 text-xs text-slate-100 focus:outline-none focus:border-emerald-500/70"
        />
      </div>
      <button
        type="submit"
        :disabled="!importInput.trim()"
        class="px-4 py-2 rounded-xl bg-slate-800 hover:bg-slate-700 disabled:opacity-40 border border-slate-700 text-xs font-semibold text-slate-100 inline-flex items-center justify-center gap-1.5 cursor-pointer shrink-0"
      >
        <Scissors class="w-3.5 h-3.5 text-emerald-400" />
        <span>直达工作台</span>
      </button>
    </form>

    <!-- 场次类型筛选 + 打标状态筛选（仅桌面端） + 搜索 -->
    <div class="flex flex-col gap-2.5 sm:gap-3">
      <div class="flex flex-col sm:flex-row sm:items-center justify-between gap-2.5 sm:gap-3">
        <div class="flex items-center gap-1.5 sm:gap-2 overflow-x-auto no-scrollbar sm:flex-wrap pb-0.5 sm:pb-0">
          <template v-if="!isMobile">
            <button
              v-for="tab in [
                { label: '全部状态', val: '' },
                { label: '待打标开荒', val: 'untagged' },
                { label: '含 AI 草稿待审', val: 'ai_draft' },
                { label: '已打标完成', val: 'tagged' },
              ]"
              :key="'tag-' + tab.val"
              @click="tagStatusFilter = tab.val"
              class="hidden md:inline-flex px-3 py-1.5 rounded-lg text-xs font-medium transition cursor-pointer shrink-0 whitespace-nowrap"
              :class="
                tagStatusFilter === tab.val
                  ? 'bg-amber-500 text-slate-950 font-semibold'
                  : 'bg-slate-900 border border-slate-800 text-slate-300 hover:bg-slate-800'
              "
            >
              {{ tab.label }}
            </button>

            <span class="text-slate-700 hidden md:inline">|</span>
          </template>

          <button
            v-for="tab in [
              { label: '全部来源', val: '' },
              { label: '含主播官方回放', val: 'official' },
              { label: '无官方 · 仅第三方留档', val: 'third_party_only' },
              { label: '多源对齐场次', val: 'multi_source' },
            ]"
            :key="tab.val"
            @click="modeFilter = tab.val"
            class="px-3 py-1.5 rounded-lg text-xs font-medium transition cursor-pointer shrink-0 whitespace-nowrap"
            :class="
              modeFilter === tab.val
                ? 'bg-sky-500 text-white'
                : 'bg-slate-900 border border-slate-800 text-slate-300 hover:bg-slate-800'
            "
          >
            {{ tab.label }}
          </button>

          <span class="text-slate-700 hidden md:inline">|</span>

          <button
            v-for="tab in [
              { label: '更新中', val: 'live_updating' },
              { label: '待官方', val: 'waiting_official' },
              { label: '三源齐全', val: 'complete' },
              { label: '历史归档', val: 'historical_archive' },
              { label: '缺源/异常', val: 'attention' },
            ]"
            :key="'comp-' + tab.val"
            @click="completenessFilter = completenessFilter === tab.val ? '' : tab.val"
            class="px-2.5 py-1.5 rounded-lg text-xs font-medium transition cursor-pointer shrink-0 whitespace-nowrap"
            :class="
              completenessFilter === tab.val
                ? 'bg-emerald-500 text-slate-950 font-semibold'
                : 'bg-slate-900 border border-slate-800 text-slate-300 hover:bg-slate-800'
            "
          >
            {{ tab.label }}
          </button>
        </div>

        <div class="relative w-full sm:w-72">
          <Search class="w-4 h-4 text-slate-400 absolute left-3 top-1/2 -translate-y-1/2" />
          <input
            v-model="searchQuery"
            type="text"
            placeholder="搜索日期 / 标题 / 游戏 / BV号..."
            class="w-full pl-9 pr-3 py-2 rounded-xl bg-slate-900 border border-slate-800 text-xs text-slate-100 focus:outline-none focus:border-sky-500"
          />
        </div>
      </div>

      <!-- 在油猴模式输入搜索词时，提供一键检索服务端全量历史档案入口 -->
      <div
        v-if="feedMode === 'local' && (searchQuery.trim() || tagStatusFilter || modeFilter)"
        class="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2 rounded-xl bg-slate-900/70 border border-slate-800/80 text-xs text-slate-400"
      >
        <span>
          当前在油猴已拉取的 <strong class="text-slate-200">{{ localState.sessions.length }}</strong> 场直播中筛选，命中
          <strong class="text-emerald-300">{{ displayedSessions.length }}</strong> 场
        </span>
        <button
          @click="switchToArchiveSearch"
          class="px-3 py-1 rounded-lg bg-sky-600/20 hover:bg-sky-600/30 border border-sky-500/40 text-sky-300 font-medium inline-flex items-center gap-1.5 cursor-pointer"
        >
          <Database class="w-3.5 h-3.5" />
          <span>在服务端全部历史档案中检索</span>
        </button>
      </div>
    </div>

    <!-- 骨架屏 / 首屏加载状态 -->
    <div v-if="isLoadingInitial" class="space-y-4">
      <div class="flex items-center justify-center gap-2 py-3 text-xs text-emerald-300">
        <Loader2 class="w-4 h-4 animate-spin" />
        <span>
          {{
            feedMode === 'local'
              ? '正在通过油猴直连 B站按日期拉取官方与第三方最新回放，并查询本批打标数据...'
              : '正在分页加载直播回放档案...'
          }}
        </span>
      </div>
      <div class="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-5">
        <div
          v-for="n in 6"
          :key="n"
          class="rounded-2xl bg-slate-900/80 border border-slate-800 overflow-hidden animate-pulse"
        >
          <div class="aspect-[16/10] bg-slate-800/70" />
          <div class="p-4 space-y-3">
            <div class="h-3 w-28 bg-slate-800 rounded" />
            <div class="h-4 w-5/6 bg-slate-800 rounded" />
            <div class="h-7 w-full bg-slate-800/70 rounded-lg" />
          </div>
        </div>
      </div>
    </div>

    <!-- 空状态 / 错误回退 -->
    <div
      v-else-if="displayedSessions.length === 0"
      class="text-center py-16 text-sm text-slate-400 space-y-3"
    >
      <p v-if="feedMode === 'local' && localState.error" class="text-rose-400">
        油猴直连 B站拉取失败：{{ localState.error }}
      </p>
      <p v-else-if="feedMode === 'archive' && archiveError" class="text-rose-400">
        {{ archiveError }}
      </p>
      <p v-else>暂无符合当前筛选条件的直播场次</p>

      <div class="flex flex-wrap items-center justify-center gap-2">
        <button
          v-if="searchQuery || modeFilter || tagStatusFilter || completenessFilter"
          @click="searchQuery = ''; modeFilter = ''; tagStatusFilter = ''; completenessFilter = ''"
          class="px-4 py-2 rounded-xl bg-slate-800 hover:bg-slate-700 text-xs font-semibold text-slate-200 cursor-pointer"
        >
          重置筛选条件
        </button>
        <button
          v-if="feedMode === 'local' && bridgeConnected"
          @click="handleRefreshLocalFeed"
          :disabled="localState.loading"
          class="px-4 py-2 rounded-xl bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-xs font-semibold text-white cursor-pointer"
        >
          {{ localState.loading ? '正在直连 B站...' : '重新通过油猴拉取最新回放' }}
        </button>
        <button
          v-if="feedMode === 'local'"
          @click="switchToArchiveSearch"
          class="px-4 py-2 rounded-xl bg-slate-900 hover:bg-slate-800 border border-slate-700 text-xs font-semibold text-sky-300 cursor-pointer"
        >
          改用服务端历史档案库分页浏览
        </button>
        <button
          v-else-if="siteInfo && !isPureDataMode"
          @click="handleSync('latest')"
          :disabled="isAnySyncRunning"
          class="px-4 py-2 rounded-xl bg-emerald-600 hover:bg-emerald-500 text-xs font-semibold text-white cursor-pointer"
        >
          立即自动拉取 {{ siteInfo.target_up_name || '主播' }} &amp; 备份号直播回放
        </button>
      </div>
    </div>

    <!-- 直播场次卡片网格 -->
    <div v-else class="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-5">
      <div
        v-for="sess in displayedSessions"
        :key="`${sess.id}-${sess.stream_date}-${sess.videos[0]?.bvid}`"
        class="rounded-2xl bg-slate-900 border border-slate-800 hover:border-slate-700 overflow-hidden flex flex-col"
      >
        <div class="relative w-full aspect-[16/10] shrink-0 overflow-hidden bg-slate-950">
          <img
            v-if="pickSessionDisplayVideo(sess)?.cover"
            :src="proxiedBiliImage(pickSessionDisplayVideo(sess)!.cover)"
            loading="lazy"
            class="absolute inset-0 w-full h-full object-cover object-[50%_22%]"
          />

          <!-- 场次生命周期完整度角标（区分正在追更/等待官方 vs 确实缺源/多源齐全） -->
          <div class="absolute top-2.5 left-2.5 flex flex-wrap gap-1.5">
            <span
              v-if="getSessionStatusPill(sess)"
              class="px-2 py-0.5 rounded-md text-[11px] font-medium border backdrop-blur-xs flex items-center gap-1"
              :class="getSessionStatusPill(sess)!.cls"
              :title="getSessionStatusPill(sess)!.title"
            >
              <span
                v-if="sess.completeness_status === 'live_updating'"
                class="w-1.5 h-1.5 rounded-full bg-sky-300 animate-pulse"
              />
              <Layers v-else-if="sess.has_official && sess.has_third_party" class="w-3 h-3" />
              {{ getSessionStatusPill(sess)!.text }}
            </span>
            <span
              v-else-if="sess.has_official && sess.has_third_party"
              class="px-2 py-0.5 rounded-md text-[11px] font-medium bg-sky-950/90 text-sky-300 border border-sky-500/40 backdrop-blur-xs flex items-center gap-1"
            >
              <Layers class="w-3 h-3" /> 官方 + 第三方 ({{ sess.videos.length }}源)
            </span>
            <span
              v-else-if="!sess.has_official && sess.has_third_party && sess.stream_date && sess.stream_date < '2021-09-02'"
              class="px-2 py-0.5 rounded-md text-[11px] font-medium bg-slate-900/90 text-slate-200 border border-slate-500/45 backdrop-blur-xs"
            >
              历史录播归档 ({{ sess.videos.length }}源)
            </span>
            <span
              v-else-if="!sess.has_official && sess.has_third_party"
              class="px-2 py-0.5 rounded-md text-[11px] font-medium bg-amber-950/90 text-amber-300 border border-amber-500/40 backdrop-blur-xs"
            >
              无官方 · 仅第三方留档 ({{ sess.videos.length }}源)
            </span>
            <span
              v-else
              class="px-2 py-0.5 rounded-md text-[11px] font-medium bg-emerald-950/90 text-emerald-300 border border-emerald-500/40 backdrop-blur-xs"
            >
              主播官方回放
            </span>
          </div>

          <span class="absolute bottom-2 right-2 px-2 py-0.5 rounded bg-black/80 text-[11px] font-mono text-slate-100">
            总长 {{ formatTimestamp(sess.max_duration) }}
          </span>
        </div>

        <div class="p-4 flex-1 flex flex-col justify-between space-y-3">
          <div>
            <div class="text-xs text-sky-400 font-medium flex items-center gap-1.5">
              <Calendar class="w-3.5 h-3.5" />
              {{ sess.stream_date }} 直播场次
            </div>
            <h3 class="font-semibold text-sm text-slate-100 mt-1 line-clamp-2 leading-snug">
              {{ pickSessionDisplayVideo(sess)?.title || sess.title }}
            </h3>

            <!-- 服务端按需 lookup 命中的游戏标签胶囊 -->
            <div v-if="sess.games && sess.games.length > 0" class="mt-2 flex flex-wrap gap-1.5">
              <span
                v-for="g in sess.games.slice(0, 4)"
                :key="g.id || g.name"
                class="px-2 py-0.5 rounded-md text-[10px] font-medium bg-slate-950/90 border border-slate-700/80 text-slate-200 inline-flex items-center gap-1 max-w-[140px]"
              >
                <span class="w-1.5 h-1.5 rounded-full shrink-0" :style="{ backgroundColor: g.color || '#3b82f6' }" />
                <span class="truncate">{{ g.name }}</span>
              </span>
              <span
                v-if="sess.games.length > 4"
                class="px-1.5 py-0.5 rounded-md text-[10px] text-slate-400 bg-slate-950/60"
              >
                +{{ sess.games.length - 4 }}
              </span>
            </div>

            <!-- 本场次挂载的所有视频源（官方 + 第三方纯净流 / 弹幕版） -->
            <div class="mt-3 space-y-1.5">
              <div
                v-for="v in sess.videos"
                :key="v.bvid"
                class="px-2.5 py-1.5 rounded-lg bg-slate-950/80 border border-slate-800/80 flex items-center justify-between text-[11px]"
              >
                <div class="flex items-center gap-1.5 min-w-0">
                  <span
                    class="w-1.5 h-1.5 rounded-full shrink-0"
                    :class="
                      v.source_type === 'official'
                        ? 'bg-emerald-400'
                        : v.variant === 'clean'
                          ? 'bg-sky-400'
                          : 'bg-amber-400'
                    "
                  />
                  <span
                    v-if="v.source_type === 'official'"
                    class="text-slate-300 truncate"
                  >
                    {{
                      formatSourceRowLabel(
                        v,
                        sess.videos.filter((x) => x.source_type === 'official').length
                      )
                    }}
                  </span>
                  <span v-else class="text-slate-300 truncate inline-flex items-center gap-1 min-w-0">
                    <a
                      v-if="buildBiliSpaceLink(v.owner_mid, v.owner_name)"
                      :href="buildBiliSpaceLink(v.owner_mid, v.owner_name)"
                      target="_blank"
                      rel="noopener noreferrer"
                      referrerpolicy="no-referrer"
                      class="text-sky-300/90 hover:text-sky-200 hover:underline truncate"
                      :title="`第三方录播来源：前往 UP「${v.owner_name}」的 B站主页`"
                    >
                      {{ v.owner_name }}
                    </a>
                    <span v-else class="truncate">{{ v.owner_name }}</span>
                    <span class="text-slate-400 shrink-0">
                      · {{ v.variant === 'clean' ? '纯净流' : '弹幕版' }}
                    </span>
                  </span>
                  <span class="text-slate-500 font-mono">({{ v.parts_count || v.parts?.length || 1 }}P)</span>
                  <span
                    v-if="v.sync_status === 'updating'"
                    class="px-1 py-0.2 rounded bg-sky-500/20 text-sky-300 text-[10px] shrink-0"
                    title="该源正在连载追更分P中"
                  >
                    追更中
                  </span>
                  <span v-if="v.offset_sec !== 0" class="text-sky-400 font-mono">
                    {{ formatOffsetBadge(v.offset_sec) }}
                  </span>
                </div>
                <a
                  :href="buildBiliVideoLink({ bvid: v.bvid, aid: v.aid })"
                  @click="feedMode === 'archive' && reportReplay('version_select', sess.id, v)"
                  :target="biliTarget"
                  rel="noopener noreferrer"
                  referrerpolicy="no-referrer"
                  class="text-slate-500 hover:text-sky-400 font-mono inline-flex items-center gap-0.5 shrink-0"
                >
                  {{ v.bvid }} <ExternalLink class="w-2.5 h-2.5" />
                </a>
              </div>
            </div>
          </div>

          <div class="pt-3 border-t border-slate-800 flex items-center justify-between gap-2">
            <div class="flex flex-wrap items-center gap-1.5">
              <span
                class="text-xs font-medium"
                :class="sess.segment_count > 0 ? 'text-emerald-400' : 'text-slate-400'"
              >
                {{
                  sess.segment_count > 0
                    ? `已收录 ${sess.segment_count} 段游戏`
                    : isMobile
                      ? '暂未收录游戏切片'
                      : '待打标开荒'
                }}
              </span>
              <span
                v-if="!isMobile && sess.ai_draft_count && sess.ai_draft_count > 0"
                class="hidden md:inline-flex px-2 py-0.5 rounded-full bg-violet-500/20 border border-violet-500/40 text-[10px] font-semibold text-violet-200 items-center gap-1"
              >
                <Sparkles class="w-2.5 h-2.5" />
                AI草稿 {{ sess.ai_draft_count }}段
              </span>
            </div>

            <RouterLink
              v-if="!isMobile"
              :to="`/workbench/${sess.videos[0].bvid}`"
              class="hidden md:inline-flex px-3.5 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-xs font-semibold text-white items-center gap-1.5 transition shrink-0"
            >
              <Scissors class="w-3.5 h-3.5" />
              {{ sess.ai_draft_count && sess.ai_draft_count > 0 ? '审核 AI 草稿' : '全分P单轴打标 / 对齐' }}
            </RouterLink>
            <a
              v-if="sess.videos[0]"
              :href="buildBiliVideoLink({ bvid: sess.videos[0].bvid, aid: sess.videos[0].aid })"
              @click="feedMode === 'archive' && reportReplay('replay_open', sess.id, sess.videos[0])"
              :target="biliTarget"
              rel="noopener noreferrer"
              referrerpolicy="no-referrer"
              class="inline-flex md:hidden px-3 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 active:bg-sky-700 text-xs font-semibold text-white items-center gap-1.5 transition shrink-0"
            >
              <span>去 B站观看</span>
              <ExternalLink class="w-3.5 h-3.5" />
            </a>
          </div>
        </div>
      </div>
    </div>

    <!-- 底部渐进加载哨兵 -->
    <div
      v-if="displayedSessions.length > 0"
      ref="loadOlderSentinelRef"
      class="pt-4 pb-6 flex flex-col items-center justify-center gap-3"
    >
      <!-- 油猴直拉模式底部 -->
      <template v-if="feedMode === 'local'">
        <div v-if="canLoadMoreLocal" class="flex flex-wrap items-center justify-center gap-3">
          <button
            @click="handleLoadNextLocalBatch"
            :disabled="localState.loading"
            class="px-6 py-2.5 rounded-2xl bg-slate-900 hover:bg-slate-800 border border-slate-700 hover:border-emerald-500/60 disabled:opacity-60 text-xs font-medium text-emerald-300 inline-flex items-center gap-2 transition cursor-pointer"
          >
            <Loader2 v-if="localState.loading" class="w-4 h-4 animate-spin" />
            <History v-else class="w-4 h-4" />
            <span>
              {{
                localState.loading
                  ? '正在经油猴直连 B站拉取下一批官方 + 第三方回放...'
                  : `继续从 B站加载更早场次（已拉取 ${localState.sessions.length} 场 · 第 ${localState.batchCount} 批）`
              }}
            </span>
          </button>

          <label
            class="inline-flex items-center gap-2 px-3 py-2 rounded-xl bg-slate-900/90 border border-slate-800 text-xs text-slate-300 cursor-pointer select-none hover:border-slate-700"
          >
            <input
              v-model="autoLoadOlder"
              type="checkbox"
              class="rounded border-slate-600 bg-slate-950 text-emerald-500"
            />
            <span>滚到底部自动拉取下一批</span>
          </label>
        </div>

        <div
          v-else
          class="text-xs text-slate-500 px-4 py-2 rounded-full bg-slate-900/60 border border-slate-800/80"
        >
          已通过油猴拉取完当前双号全部历史直播（共 {{ localState.sessions.length }} 场）
        </div>
      </template>

      <!-- 服务端分页档案库模式底部 -->
      <template v-else>
        <div
          v-if="autoLoadNotice"
          class="text-xs px-3.5 py-1.5 rounded-full bg-slate-900 border border-slate-800 text-sky-300"
        >
          {{ autoLoadNotice }}
        </div>

        <div v-if="canLoadMoreArchive" class="flex flex-wrap items-center justify-center gap-3">
          <button
            @click="loadArchivePage(archivePage + 1, true)"
            :disabled="archiveLoading"
            class="px-6 py-2.5 rounded-2xl bg-slate-900 hover:bg-slate-800 border border-slate-700 hover:border-sky-500/60 disabled:opacity-60 text-xs font-medium text-sky-300 inline-flex items-center gap-2 transition cursor-pointer"
          >
            <Loader2 v-if="archiveLoading" class="w-4 h-4 animate-spin" />
            <History v-else class="w-4 h-4" />
            <span>
              {{
                archiveLoading
                  ? '正在加载下一页档案...'
                  : `加载更多历史档案（已展示 ${archiveSessions.length} / ${archiveTotal} 场）`
              }}
            </span>
          </button>

          <label
            class="inline-flex items-center gap-2 px-3 py-2 rounded-xl bg-slate-900/90 border border-slate-800 text-xs text-slate-300 cursor-pointer select-none hover:border-slate-700"
          >
            <input
              v-model="autoLoadOlder"
              type="checkbox"
              class="rounded border-slate-600 bg-slate-950 text-sky-500"
            />
            <span>滚到底部自动翻页</span>
          </label>
        </div>

        <div
          v-else-if="!isPureDataMode && canServerSyncOlder"
          class="flex flex-wrap items-center justify-center gap-3"
        >
          <button
            @click="handleSync('older')"
            :disabled="isAnySyncRunning"
            class="px-6 py-2.5 rounded-2xl bg-slate-900 hover:bg-slate-800 border border-slate-700 hover:border-sky-500/60 disabled:opacity-60 text-xs font-medium text-sky-300 inline-flex items-center gap-2 transition cursor-pointer"
          >
            <Loader2 v-if="syncingOlder" class="w-4 h-4 animate-spin" />
            <History v-else class="w-4 h-4" />
            <span>
              {{
                syncingOlder
                  ? '正在向 B站同步更早历史直播...'
                  : '继续从 B站同步更早历史直播 (+12场)'
              }}
            </span>
          </button>
        </div>

        <div
          v-else
          class="text-xs text-slate-500 px-4 py-2 rounded-full bg-slate-900/60 border border-slate-800/80"
        >
          已展示全部 {{ archiveSessions.length }} 场匹配的历史档案
        </div>
      </template>
    </div>

    <!-- 社区协作者荣誉榜弹窗（B2 ②） -->
    <ContributorLeaderboardModal
      :open="showLeaderboardModal"
      @close="showLeaderboardModal = false"
    />
  </div>
</template>
