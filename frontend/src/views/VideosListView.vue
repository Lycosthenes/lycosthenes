<script setup lang="ts">
import ToastMessage from '../components/ui/ToastMessage.vue'
import { useReplaySync } from '../composables/useReplaySync'
import { useToast } from '../composables/useToast'
import { computed, nextTick, onMounted, onUnmounted, onActivated, onDeactivated, ref, reactive, watch } from 'vue'
import { useGameSessions } from '../composables/games/useGameSessions'
import GameSessionsModal from '../components/games/GameSessionsModal.vue'
import { useRouter } from 'vue-router'
import {
  CalendarDays,
  Check,
  ChevronsDown,
  ChevronDown,
  ChevronRight,
  PanelLeft,
  LayoutGrid,
  Layers3,
  Radio,
  Activity,
  X,
  Scissors,
  ScanLine,
  Play,
  ArrowLeft,
  CalendarSearch,
  LoaderCircle,
  Plus,
  Database,
  Download,
  RotateCcw,
  Settings2,
  Search,
  SlidersHorizontal,
  PlugZap,
  Trophy,
  RefreshCw,
} from 'lucide-vue-next'
import { USERSCRIPT_INSTALL_URL } from '../config/links'
import { api, type StreamSession, type SyncResult } from '../api/client'
import type { ReplayCounts, ReplayIssue, ReplayVersion } from '../api/replay'
import { useIdentityStore, useSiteStore } from '../stores/appStore'
import { reportReplay } from '../api/visit'
import { isBiliBridgeAvailable, waitForBiliBridge } from '../lib/biliBridge'
import { localFeedStore } from '../lib/localFeedStore'
import { formatTimestamp as duration } from '../utils/format'
import { buildBiliVideoLink, getBiliLinkTarget, isMobileDevice } from '../utils/biliLink'
import ContributorLeaderboardModal from '../components/ContributorLeaderboardModal.vue'
import Detail from '../components/replay/Detail.vue'
import Cover from '../components/replay/Cover.vue'
import PartFilters from '../components/replay/PartFilters.vue'
import { picks, eventLabel, sourceChecks, types } from '../components/replay/coverage'
import { sessionTitle, dateLabel, statusInfo, gameText, slotLabel, workbench, mainVideo, replayDuration } from '../components/replay/labels'
import '../components/replay/replay.css'

defineOptions({ name: 'VideosListView' })
const router = useRouter()
const { sessionModal, openGameSessions } = useGameSessions()
const feedMode = ref<'archive' | 'local'>('archive')
const local = computed(() => feedMode.value === 'local')
const initializing = ref(true)
const showLeaderboardModal = ref(false)
const term = ref('')
const width = ref(window.innerWidth)
const tiny = computed(() => width.value < 768 || isMobileDevice())
const grid = ref(false)
const split = computed(() => width.value >= 1000 && !grid.value)
const queryInput = ref<HTMLInputElement>()
const dropdown = ref('')
const drawer = ref<'filters' | 'tools' | 'admin' | 'date' | 'detail' | ''>('')
const dlg = ref<HTMLDialogElement>()
const selected = reactive({ source: '', state: '', tag: '' })
const filters = [
  {
    key: 'source',
    name: '回放来源',
    icon: Layers3,
    choices: [
      ['全部来源', ''],
      ['含官方回放', 'official'],
      ['仅第三方留档', 'third_party_only'],
      ['多源对齐', 'multi_source'],
    ],
  },
  {
    key: 'state',
    name: '完整度',
    icon: Activity,
    choices: [
      ['全部完整度', ''],
      ['更新中', 'live_updating'],
      ['待官方发布', 'waiting_official'],
      ['多源齐全', 'complete'],
      ['历史归档', 'historical_archive'],
      ['缺源 / 异常', 'attention'],
      ['时长差异', 'duration_mismatch'],
      ['缺官方', 'missing_official'],
      ['缺第三方', 'missing_third_party'],
    ],
  },
  {
    key: 'tag',
    name: '打标状态',
    icon: Scissors,
    choices: [
      ['全部打标状态', ''],
      ['待打标', 'untagged'],
      ['AI 草稿待审', 'ai_draft'],
      ['已打标', 'tagged'],
    ],
  },
] as const
const enabledFilters = computed(() =>
  filters.filter((f) => (f.key !== 'tag' || !tiny.value) && (f.key !== 'state' || !local.value)),
)
const active = computed(() => enabledFilters.value.filter((f) => selected[f.key]).length)
const inspecting = ref(false)
const issue = ref<ReplayIssue | ''>('')
const variant = ref<ReplayVersion | ''>('')
const seconds = ref(1500)
const counts = ref<ReplayCounts>({})
const constrained = computed(() => Boolean(term.value.trim() || active.value || (!local.value && issue.value)))
const countText = (n: number) => n.toLocaleString('en-US')

function clearIssue() {
  issue.value = ''
  variant.value = ''
  seconds.value = 1500
}
function toggleIssues() {
  inspecting.value = !inspecting.value
  if (!inspecting.value) clearIssue()
  else issue.value = 'all'
}
function reset() {
  clearIssue()
  term.value = ''
  selected.source = selected.state = selected.tag = dropdown.value = ''
}
function badge(s: StreamSession) {
  if (!local.value && issue.value && sourceChecks.includes(issue.value)) return [types[issue.value], 'warn']
  const event = picks(s.report, issue.value, variant.value, seconds.value)[0]
  if (!issue.value && s.report?.review && (!event || event.type === 'shared')) return ['长间隔待确认', 'shared-flag']
  if (!local.value && event) return [eventLabel(event, variant.value), event.type === 'shared' ? 'shared-flag' : 'warn']
  return statusInfo(s)
}
function play(s: StreamSession) {
  if (!local.value) reportReplay('replay_open', s.id, mainVideo(s), 'videos')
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
const directInput = ref('')
const directBV = computed(() => directInput.value.match(/BV[0-9A-Za-z]{10}/)?.[0])
function goToWorkbench() {
  if (!directBV.value || !bridgeConnected.value) return
  void router.push('/workbench/' + directBV.value)
  directInput.value = ''
}
const importInput = ref('')
const importSourceType = ref('')
const bindMode = ref<'auto' | 'new' | number>('auto')
const importing = ref(false)
const importError = ref('')

const { siteInfo, ensureSiteInfo } = useSiteStore()
const bridgeConnected = ref(false)
const HIDE_BRIDGE_TIP_KEY = 'biliup_hide_bridge_tip'
const hideBridgeTip = ref(localStorage.getItem(HIDE_BRIDGE_TIP_KEY) === 'true')
function dismissBridgeTip() {
  hideBridgeTip.value = true
  localStorage.setItem(HIDE_BRIDGE_TIP_KEY, 'true')
}

const syncSummary = ref('')
const { syncStatus, syncingMode, isAnySyncRunning, hasMoreHistory, fetchSyncStatus, syncReplays } = useReplaySync(async status => {
  if (feedMode.value === 'archive') await loadArchivePage(1, false, true)
  const result = status.last_result
  if (result && (result.imported_official > 0 || result.imported_backup > 0)) {
    syncSummary.value = `后台自动同步完成：新增官方回放 ${result.imported_official} 条，第三方备份 ${result.imported_backup} 条（共收录 ${status.total_sessions} 场直播）`
  }
})
let archiveSearchTimer: number | undefined

// 滚动到底部自动加载下一批（local 模式自动拉油猴下一批 B站 + lookup；archive 模式自动拉服务端下一页 24 场）
const AUTO_LOAD_KEY = 'biliup_auto_load_older'
const autoLoadOlder = ref(localStorage.getItem(AUTO_LOAD_KEY) !== 'false')
const loadOlderSentinelRef = ref<HTMLElement | null>(null)
const autoLoadNotice = ref('')
let lastAutoLoadAt = 0
let sentinelObserver: IntersectionObserver | null = null

watch(autoLoadOlder, (val) => {
  localStorage.setItem(AUTO_LOAD_KEY, String(val))
})

const localState = localFeedStore.state
const isPureDataMode = computed(() => Boolean(siteInfo.value?.pure_data_mode))
const { isAdmin } = useIdentityStore()
const isAdminPort = computed(() => Boolean(siteInfo.value?.admin_enabled && isAdmin.value))
const canManage = computed(() => !tiny.value && isAdminPort.value && !isPureDataMode.value)
const isLoadingInitial = computed(() => {
  if (initializing.value && !local.value && !archiveSessions.value.length) return true
  if (feedMode.value === 'local') {
    return localState.loading && localState.sessions.length === 0
  }
  return archiveLoading.value && archiveSessions.value.length === 0
})

// 本地模式客户端即时过滤（0 服务端请求）
const filteredLocalSessions = computed<StreamSession[]>(() => {
  const q = term.value.trim().toLowerCase()
  const mode = selected.source
  const tagStatus = tiny.value ? '' : selected.tag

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
        (v.owner_name || '').toLowerCase().includes(q),
    )
  })
})

const displayedSessions = computed<StreamSession[]>(() =>
  feedMode.value === 'local' ? filteredLocalSessions.value : archiveSessions.value,
)

const nextUntaggedSession = computed(() =>
  displayedSessions.value.find((s) => s.segment_count === 0 && s.videos?.length > 0),
)

const canLoadMoreLocal = computed(() => feedMode.value === 'local' && bridgeConnected.value && localFeedStore.hasMore())

const canLoadMoreArchive = computed(() => feedMode.value === 'archive' && archiveHasMore.value)

const canServerSyncOlder = computed(() => canManage.value && hasMoreHistory.value)

function maybeTriggerAutoLoadMore() {
  if (!pageActive || !autoLoadOlder.value) return
  if (initializing.value || drawer.value || showLeaderboardModal.value) return
  // 正在关键词搜索时不自动翻页拉取，避免干扰精确查找
  if (feedMode.value === 'local' && term.value.trim()) return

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
  if (
    !archiveLoading.value &&
    !constrained.value &&
    !archiveError.value &&
    !isPureDataMode.value &&
    canServerSyncOlder.value &&
    !isAnySyncRunning.value
  ) {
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
  if (!pageActive || !loadOlderSentinelRef.value || typeof IntersectionObserver === 'undefined') return
  sentinelObserver = new IntersectionObserver(
    (entries) => {
      if (entries.some((e) => e.isIntersecting)) {
        maybeTriggerAutoLoadMore()
      }
    },
    { root: null, rootMargin: '420px 0px', threshold: 0.01 },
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

const busy = computed(() => (local.value ? localState.loading : archiveLoading.value))
const total = computed(() => (local.value ? displayedSessions.value.length : archiveTotal.value))
const more = computed(() => canLoadMoreLocal.value || canLoadMoreArchive.value)
const error = computed(() => (local.value ? localState.error : archiveError.value))
const selectedIndex = ref(0)
const current = computed(() => displayedSessions.value[selectedIndex.value] || displayedSessions.value[0])
// Prefer game art that has not just appeared in neighboring rows. Appending
// another page leaves existing choices intact, including the detail image.
const coverImages = computed(() => {
  const lastUse = new Map<string, number>()
  return displayedSessions.value.map((session, i) => {
    const choices = (session.games || []).map((game) => game.header_image).filter((url): url is string => !!url)
    if (!choices.length) return
    let url = choices[Math.abs(session.id) % choices.length]
    for (const candidate of choices) {
      if ((lastUse.get(candidate) ?? -1) < (lastUse.get(url) ?? -1)) url = candidate
    }
    lastUse.set(url, i)
    return url
  })
})
let revision = 0

async function loadArchivePage(page: number, append = false, force = false) {
  if (append && archiveLoading.value) return
  clearTimeout(archiveSearchTimer)
  const request = ++revision
  archiveLoading.value = true
  archiveError.value = ''
  try {
    const res = await api.listSessions(
      {
        q: term.value.trim() || undefined,
        mode: selected.source || undefined,
        tag_status: tiny.value ? undefined : selected.tag || undefined,
        completeness: selected.state || undefined,
        replay: { issue: issue.value, variant: variant.value, seconds: seconds.value },
        page,
        page_size: ARCHIVE_PAGE_SIZE,
      },
      { force },
    )
    if (request !== revision) return
    const items = res.items || []
    if (append) {
      const seen = new Set(archiveSessions.value.map((s) => s.id))
      for (const item of items) {
        if (!seen.has(item.id)) {
          archiveSessions.value.push(item)
          seen.add(item.id)
        }
      }
    } else {
      archiveSessions.value = items
      selectedIndex.value = 0
    }
    counts.value = res.issue_counts || {}
    archivePage.value = page
    archiveTotal.value = res.total ?? archiveSessions.value.length
    archiveHasMore.value = Boolean(res.has_more)
  } catch (e) {
    if (request !== revision) return
    archiveError.value = e instanceof Error ? e.message : '加载回放失败'
    if (!append) {
      archiveSessions.value = []
      archiveTotal.value = 0
      counts.value = {}
      archiveHasMore.value = false
    }
  } finally {
    if (request === revision) archiveLoading.value = false
  }
}

function load() {
  if (local.value) void handleLoadNextLocalBatch()
  else void loadArchivePage(archivePage.value + 1, true)
}
function refresh() {
  top()
  selectedIndex.value = 0
  if (local.value) void handleRefreshLocalFeed()
  else void loadArchivePage(1, false, true)
}

function switchToArchiveSearch() {
  close()
  feedMode.value = 'archive'
  top()
  void loadArchivePage(1)
}
async function switchBackToLocalFeed() {
  close()
  clearTimeout(archiveSearchTimer)
  revision++
  archiveLoading.value = false
  feedMode.value = 'local'
  selectedIndex.value = 0
  top()
  if (localState.sessions.length === 0 && bridgeConnected.value) await handleLoadNextLocalBatch()
}
function formatSyncTime(iso?: string): string {
  if (!iso) return '尚未同步'
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return '刚刚'
  return d.toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit' })
}

async function handleSync(mode: SyncResult['mode'], fromAutoScroll = false) {
  if (!canManage.value || isAnySyncRunning.value) return
  importError.value = ''
  if (!fromAutoScroll) {
    syncSummary.value = ''
    autoLoadNotice.value = ''
  }
  try {
    await syncReplays(mode, async res => {
      const label =
        mode === 'latest'
          ? '最新直播巡检完成'
          : mode === 'catchup_backup'
            ? `第三方录播按日期补齐完成 (覆盖至 ${res.target_date || '最早场次'})`
            : `历史直播拉取完成 (双源日期已对齐至 ${res.target_date || '目标日期'})`
      if (res.imported_official === 0 && res.imported_backup === 0) {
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
        await loadArchivePage(1, false, true)
      }
    })
  } catch (e: any) {
    importError.value = e.message || '同步失败'
    if (fromAutoScroll) autoLoadNotice.value = `自动加载失败：${e.message || '网络异常'}`
  }
}

function handleBridgeReadyEvent() {
  bridgeConnected.value = isBiliBridgeAvailable()
}

async function handleImport() {
  if (!canManage.value || importing.value) return
  const raw = importInput.value.trim()
  if (!raw) return
  importing.value = true
  importError.value = ''
  const bvMatch = raw.match(/BV[0-9A-Za-z]{10}/)

  if (bridgeConnected.value && bvMatch && bindMode.value === 'auto' && !importSourceType.value) {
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

const { message: notice, show: toast } = useToast(2700)
const dateInput = ref('')
function top() {
  window.scrollTo({ top: 0, behavior: 'instant' })
}
function focusSession(i: number) {
  selectedIndex.value = i
  if (!split.value) open('detail')
}
function open(key: typeof drawer.value) {
  dropdown.value = ''
  drawer.value = key
  nextTick(() => {
    if (!dlg.value || !drawer.value) return
    if (!dlg.value.open) dlg.value.showModal()
    dlg.value.scrollTop = 0
  })
}
function close() {
  dlg.value?.close()
  drawer.value = ''
}
function outside(e: MouseEvent) {
  if (!(e.target instanceof Element && e.target.closest('.select-filter'))) dropdown.value = ''
}
function keypress(e: KeyboardEvent) {
  if (drawer.value || showLeaderboardModal.value) return
  if (e.key === 'Escape') {
    dropdown.value = ''
    queryInput.value?.blur()
  }
  if (
    e.key === '/' &&
    !e.metaKey &&
    !e.ctrlKey &&
    !e.altKey &&
    !(e.target instanceof Element && e.target.closest('input,textarea,select,[contenteditable]'))
  ) {
    e.preventDefault()
    queryInput.value?.focus()
  }
}
function resize() {
  width.value = window.innerWidth
  if ((split.value && drawer.value === 'detail') || (tiny.value && ['admin', 'tools'].includes(drawer.value))) close()
}
async function setView(value: boolean) {
  if (grid.value === value) return
  grid.value = value
  await nextTick()
  if (selectedIndex.value < 2) top()
  else document.querySelectorAll('.replay-archive .pick')[selectedIndex.value]?.scrollIntoView({ block: 'nearest' })
}
function jump(i: number) {
  const next = document.querySelectorAll<HTMLButtonElement>('.replay-archive .pick')[i]
  if (!next) return
  next.focus({ preventScroll: true })
  next.scrollIntoView({ block: 'nearest', behavior: 'instant' })
  if (split.value) selectedIndex.value = i
}
function chooseFilter(key: keyof typeof selected, value: string) {
  selected[key] = selected[key] === value ? '' : value
  dropdown.value = ''
}
function showDatePicker() {
  dateInput.value = /^\d{4}-\d\d-\d\d$/.test(term.value) ? term.value : ''
  open('date')
}
function byDate() {
  if (dateInput.value) {
    term.value = dateInput.value
    close()
  }
}
function clearDate() {
  dateInput.value = ''
  term.value = ''
  close()
}

let pageActive = false
function activate() {
  if (pageActive) return
  pageActive = true
  resize()
  document.addEventListener('click', outside)
  window.addEventListener('keydown', keypress)
  window.addEventListener('resize', resize)
  setupSentinelObserver()
}
function deactivate() {
  pageActive = false
  close()
  showLeaderboardModal.value = false
  dropdown.value = ''
  document.removeEventListener('click', outside)
  window.removeEventListener('keydown', keypress)
  window.removeEventListener('resize', resize)
  sentinelObserver?.disconnect()
}
onActivated(activate)
onDeactivated(deactivate)
onMounted(async () => {
  activate()
  window.addEventListener('biliup:bridge-ready', handleBridgeReadyEvent)

  // 默认始终以服务端本地绑定好的 StreamSession 档案库作为唯一主数据源（免等待油猴、零客户端拼场错位、零 B站列表风控）
  feedMode.value = 'archive'
  const [info, hasBridge] = await Promise.all([ensureSiteInfo(), waitForBiliBridge(320), loadArchivePage(1, false)])
  bridgeConnected.value = hasBridge

  if (info && !info.pure_data_mode) {
    fetchSyncStatus()
  }

  initializing.value = false
  setupSentinelObserver()
})

onUnmounted(() => {
  deactivate()
  revision++
  clearTimeout(archiveSearchTimer)
  window.removeEventListener('biliup:bridge-ready', handleBridgeReadyEvent)
  if (sentinelObserver) {
    sentinelObserver.disconnect()
    sentinelObserver = null
  }
})

// Ignore results from earlier queries even while the new text is debouncing.
watch(
  [term, selected, tiny, issue, variant, seconds],
  ([query], [previous]) => {
    selectedIndex.value = 0
    if (pageActive) top()
    if (local.value) return
    clearTimeout(archiveSearchTimer)
    revision++
    archiveLoading.value = true
    archiveSearchTimer = window.setTimeout(() => loadArchivePage(1), query === previous ? 0 : 220)
  },
  { deep: true },
)
</script>

<template>
  <div class="replay-archive">
    <div class="wrap">
      <div class="intro">
        <h1>{{ local ? '最新探测' : '直播回放' }}</h1>
        <div class="total" role="status">
          {{ constrained ? '匹配' : '共' }} <b>{{ isLoadingInitial ? '…' : countText(total) }}</b> 条
        </div>
        <div class="utility">
          <button v-if="!local" class="plain diagnostic" :aria-expanded="inspecting" @click="toggleIssues">
            <ScanLine />{{ tiny ? '查缺 P' : '缺源 / 缺 P' }}
          </button>
          <button v-if="!tiny" class="plain trophy" @click="showLeaderboardModal = true"><Trophy />协作者荣誉榜</button>
          <button v-if="!tiny" class="plain replay-tools" @click="open('tools')" :class="{ accent: local }">
            <Settings2 />回放工具
          </button>
          <button class="plain refresh" :disabled="busy" @click="refresh" aria-label="刷新列表" title="刷新列表">
            <RefreshCw :class="{ spin: busy }" /><span>刷新</span>
          </button>
        </div>
      </div>
      <div v-if="local" class="local-banner">
        <PlugZap /> 手动临时探测 · 官方 {{ localState.totalFetchedOfficial }} 场 · 第三方
        {{ localState.totalFetchedBackup }} 场
        <button @click="switchToArchiveSearch">
          <ArrowLeft />{{ constrained ? '在全部档案中搜索' : '返回场次库' }}
        </button>
      </div>
      <div class="toolbar">
        <div class="find">
          <Search /><input
            ref="queryInput"
            v-model="term"
            autocomplete="off"
            aria-label="搜索回放"
            :placeholder="
              width < 365 ? '搜索回放' : width < 475 ? '标题、游戏、日期、BV' : '搜索标题、游戏、日期或 BV 号'
            "
          />
          <button v-if="term" class="icon" aria-label="清空搜索" @click="term = ''"><X /></button
          ><kbd v-else-if="!tiny">/</kbd>
          <button
            class="icon pick-date"
            title="按日期查找"
            aria-label="按日期查找"
            @click="showDatePicker"
          >
            <CalendarDays />
          </button>
        </div>
        <div v-if="width >= 910" class="filters">
          <div class="select-filter" v-for="f in enabledFilters" :key="f.key">
            <button
              class="control"
              :class="{ on: selected[f.key] }"
              :aria-expanded="dropdown === f.key"
              @click="dropdown = dropdown === f.key ? '' : f.key"
            >
              <component :is="f.icon" />{{
                selected[f.key] ? f.choices.find((c) => c[1] === selected[f.key])?.[0] : f.name
              }}<ChevronDown />
            </button>
            <div class="select-menu" v-if="dropdown === f.key">
              <button
                v-for="[label, val] in f.choices"
                :key="val"
                :aria-pressed="selected[f.key] === val"
                @click="chooseFilter(f.key, val)"
              >
                {{ label }} <Check v-if="selected[f.key] === val" />
              </button>
            </div>
          </div>
          <button v-if="constrained" class="icon" @click="reset" title="清空全部筛选" aria-label="清空全部筛选">
            <RotateCcw />
          </button>
        </div>
        <button v-else class="control condensed" :class="{ on: active }" @click="open('filters')" aria-label="筛选">
          <SlidersHorizontal /><span>筛选</span><em v-if="active">{{ active }}</em>
        </button>
        <div class="modes">
          <button
            :aria-pressed="!grid"
            :title="width >= 1000 ? '分栏视图' : '列表视图'"
            aria-label="列表视图"
            @click="setView(false)"
          >
            <PanelLeft />
          </button>
          <button :aria-pressed="grid" title="卡片视图" aria-label="卡片视图" @click="setView(true)">
            <LayoutGrid />
          </button>
        </div>
      </div>
      <div v-if="active && width < 910" class="chips">
        <template v-for="f in enabledFilters" :key="f.key"
          ><button v-if="selected[f.key]" @click="selected[f.key] = ''">
            {{ f.choices.find((o) => o[1] === selected[f.key])?.[0] }}<X /></button
        ></template>
        <button @click="reset">清空</button>
      </div>

      <PartFilters
        v-if="inspecting && !local"
        :counts="counts"
        :loading="archiveLoading"
        v-model:topic="issue"
        v-model:variant="variant"
        v-model:seconds="seconds"
        @close="toggleIssues"
      />
      <div class="loading-row" v-if="isLoadingInitial">
        <LoaderCircle class="spin" />{{ local ? '正在探测 B 站回放…' : '正在加载回放档案…' }}
      </div>
      <div class="empty" v-else-if="!displayedSessions.length">
        <CalendarSearch />
        <h2>{{ error ? '加载失败' : !local && issue === 'holes' ? '没有发现 P 号跳号' : '没有找到符合条件的场次' }}</h2>
        <p v-if="error" class="error-text" role="alert">{{ error }}</p>
        <p v-else-if="!local && issue === 'holes'">当前筛选范围内的原始分 P 目录均连续，仍可检查时间轴空档。</p>
        <p v-else>试试其他日期或游戏名，也可以减少筛选条件。</p>
        <div>
          <button v-if="constrained" class="primary" @click="reset">重置筛选</button>
          <button v-if="error || local" class="secondary" :disabled="busy" @click="refresh">
            {{ local ? '重新探测' : '重试' }}
          </button>
          <button v-if="local" class="secondary" @click="switchToArchiveSearch">搜索全部档案</button>
          <button v-else-if="canManage" class="secondary" :disabled="isAnySyncRunning" @click="handleSync('latest')">
            拉取最新直播
          </button>
        </div>
        <p v-if="canManage">{{ importError || syncSummary }}</p>
      </div>
      <div v-else class="library" :class="{ split }" :aria-busy="busy">
        <div class="results">
          <div :class="grid ? 'tiles' : 'rows'">
            <template v-for="(s, i) in displayedSessions" :key="s.id + '-' + s.videos[0]?.bvid">
              <div
                v-if="
                  !grid && (i === 0 || s.stream_date.slice(0, 7) !== displayedSessions[i - 1].stream_date.slice(0, 7))
                "
                class="month"
              >
                <span>{{ s.stream_date.slice(0, 4) }} 年 {{ Number(s.stream_date.slice(5, 7)) }} 月</span><i />
                <span v-if="i === 0">最新在前</span>
              </div>
              <article class="item" :class="{ chosen: split && selectedIndex === i }">
                <button
                  class="pick"
                  @click="focusSession(i)"
                  :aria-pressed="split ? selectedIndex === i : undefined"
                  :aria-label="s.stream_date + ' ' + slotLabel(s) + ' ' + sessionTitle(s) + '，查看场次'"
                  @keydown.down.prevent="jump(i + 1)"
                  @keydown.up.prevent="jump(i - 1)"
                >
                  <span class="thumb" :style="{ '--h': ((s.id * 23) % 160) + 174 }">
                    <Cover :s="s" :image="coverImages[i]" />
                    <span v-if="grid" class="status" :class="badge(s)[1]"><i />{{ badge(s)[0] }}</span>
                    <span class="runtime">{{ duration(replayDuration(s)) }}</span>
                  </span>
                  <span class="summary">
                    <span class="date">
                      {{ grid ? dateLabel(s, true) : dateLabel(s) }}
                      <span v-if="slotLabel(s)" class="slot" :class="{ multiple: s.report?.broadcasts?.length }">{{ slotLabel(s) }}</span>
                      <span
                        class="flag"
                        :title="s.completeness_detail"
                        v-if="!grid && (s.completeness_status !== 'complete' || badge(s)[1] !== 'ok')"
                        :class="badge(s)[1]"
                        >{{ badge(s)[0] }}</span
                      >
                    </span>
                    <strong :title="mainVideo(s).title">{{ sessionTitle(s) }}</strong>
                    <span class="tags" :title="gameText(s)">{{ gameText(s) }}</span>
                  </span>
                  <span class="row-end" v-if="!grid">
                    <span class="equalizer" v-if="split && selectedIndex === i"><i /><i /><i /><i /></span>
                    <ChevronRight v-else />
                  </span>
                </button>
                <a
                  v-if="tiny && !grid"
                  class="mobile-go"
                  @click="play(s)"
                  referrerpolicy="no-referrer"
                  :href="buildBiliVideoLink(mainVideo(s))"
                  :target="getBiliLinkTarget()"
                  rel="noopener noreferrer"
                  :aria-label="'去 B 站观看 ' + sessionTitle(s)"
                  ><Play fill="currentColor"
                /></a>
                <div class="tile-ops" v-if="grid">
                  <button @click="focusSession(i)"><Layers3 />{{ s.videos.length }} 个来源<ChevronRight /></button>
                  <RouterLink v-if="!tiny" :to="workbench(s)"
                    ><Scissors />{{ s.ai_draft_count ? '审核草稿 · ' + s.ai_draft_count : '打标 / 对齐' }}</RouterLink
                  >
                  <a
                    v-else
                    @click="play(s)"
                    referrerpolicy="no-referrer"
                    :href="buildBiliVideoLink(mainVideo(s))"
                    :target="getBiliLinkTarget()"
                    rel="noopener"
                    ><Play />去 B 站观看</a
                  >
                </div>
              </article>
            </template>
          </div>

          <div class="paging">
            <span v-if="autoLoadNotice && !local" role="status">{{ autoLoadNotice }}</span>
            <span v-if="error" role="alert" class="error-text">{{ error }}</span>
            <button v-if="more" class="secondary" :disabled="busy" @click="load">
              <LoaderCircle class="spin" v-if="busy" /><ChevronsDown v-else />
              {{ busy ? '加载中…' : local ? '加载下一批' : '加载更多' }} ·
              {{
                local
                  ? '已探测 ' + localState.sessions.length + ' 场 · 第 ' + localState.batchCount + ' 批'
                  : displayedSessions.length + ' / ' + countText(total)
              }}
            </button>
            <button
              v-else-if="!local && canServerSyncOlder"
              class="secondary"
              :disabled="isAnySyncRunning"
              @click="handleSync('older')"
            >
              继续从 B 站同步更早历史直播（+12 场）
            </button>
            <span v-else>已展示全部 {{ displayedSessions.length }} 条</span>
            <label v-if="more"><input type="checkbox" v-model="autoLoadOlder" />滚动到底部自动加载</label>
            <button v-if="local && !more" class="plain" @click="switchToArchiveSearch">返回档案库</button>
            <i v-if="more || (!local && canServerSyncOlder && !constrained)" ref="loadOlderSentinelRef" />
          </div>
        </div>
        <aside v-if="split && current" class="panel" :key="current.id" aria-label="场次详情">
          <Detail
            :s="current"
            :image="coverImages[selectedIndex]"
            :local="local"
            :tiny="tiny"
            :issue="issue"
            :variant="variant"
            :seconds="seconds"
            @toast="toast"
            @open-game="openGameSessions"
          />
        </aside>
      </div>
    </div>
    <dialog
      ref="dlg"
      :class="{ detail: drawer === 'detail' }"
      @cancel.prevent="close"
      @keydown.stop
      @click.self="close"
      aria-labelledby="dialog-title"
    >
      <div class="inside">
        <div class="dialog-head">
          <h2 id="dialog-title">
            {{
              drawer &&
              { filters: '筛选回放', tools: '回放工具', detail: '场次详情', date: '按日期查找', admin: '同步与导入' }[
                drawer
              ]
            }}
          </h2>
          <button class="icon" aria-label="关闭" autofocus @click="close"><X /></button>
        </div>
        <Detail
          v-if="drawer === 'detail' && current"
          :s="current"
          :image="coverImages[selectedIndex]"
          :tiny="tiny"
          :local="local"
          :issue="issue"
          :variant="variant"
          :seconds="seconds"
          @toast="toast"
          @open-game="openGameSessions"
        />
        <div v-else-if="drawer" class="dialog-content">
          <template v-if="drawer === 'filters'">
            <section v-for="f in enabledFilters" :key="f.key">
              <h3>{{ f.name }}</h3>
              <div class="choices">
                <button
                  v-for="[label, val] in f.choices"
                  :key="val"
                  :aria-pressed="selected[f.key] === val"
                  @click="chooseFilter(f.key, val)"
                >
                  {{ label }}
                </button>
              </div>
            </section>
            <div class="actions">
              <button class="secondary" @click="reset">重置</button
              ><button class="primary" @click="close">查看 {{ busy ? '…' : countText(total) }} 条回放</button>
            </div>
          </template>
          <template v-if="drawer === 'date'">
            <form @submit.prevent="byDate" class="stack">
              <label>直播日期<input aria-label="直播日期" type="date" v-model="dateInput" /></label>
              <div class="actions">
                <button class="secondary" type="button" @click="clearDate">清空</button
                ><button :disabled="!dateInput" class="primary">查找回放</button>
              </div>
            </form>
          </template>

          <template v-if="drawer === 'tools' && !tiny">
            <section class="stack">
              <h3><PlugZap />油猴辅助{{ bridgeConnected ? ' · 已就绪' : '' }}</h3>
              <p v-if="!hideBridgeTip">浏览回放无需安装油猴。可用油猴探测刚发布的录播，或在工作台补取缺失的雪碧图。</p>
              <div class="actions left">
                <button v-if="local" class="secondary" @click="switchToArchiveSearch">返回场次库</button>
                <button
                  v-else-if="bridgeConnected"
                  class="secondary"
                  title="仅在主播刚下播、服务端定时任务尚未同步时，临时用油猴直连 B 站查看最新投稿"
                  @click="switchBackToLocalFeed"
                >
                  探测 B 站新录播
                </button>
                <a class="plain" :href="USERSCRIPT_INSTALL_URL" target="_blank" rel="noopener"><Download />安装油猴</a>
                <button v-if="!hideBridgeTip" class="plain" @click="dismissBridgeTip">收起提示</button>
              </div>
              <form v-if="bridgeConnected" class="actions left" @submit.prevent="goToWorkbench">
                <input v-model.trim="directInput" placeholder="粘贴 BV 号或回放链接" aria-label="直达工作台" />
                <button class="secondary" :disabled="!directBV">直达工作台</button>
              </form>
            </section>
            <section class="stack" v-if="canManage">
              <h3><Database />回放管理</h3>
              <p v-if="syncStatus">
                {{ syncStatus.running ? '正在同步…' : '上次同步 ' + formatSyncTime(syncStatus.last_sync_at) }} · 共
                {{ syncStatus.total_sessions }} 场
              </p>
              <div class="actions left">
                <button class="secondary" @click="open('admin')">同步与导入<ChevronRight /></button>
                <RouterLink class="plain" v-if="nextUntaggedSession" :to="workbench(nextUntaggedSession)"
                  >下一场待打标</RouterLink
                >
              </div>
            </section>
          </template>
          <template v-if="drawer === 'admin' && siteInfo && canManage">
            <button class="plain" @click="open('tools')"><ArrowLeft />回放工具</button>
            <section class="stack">
              <h3>
                <Radio />{{ siteInfo.target_up_name }} · {{ siteInfo.target_up_mid }}
                <span v-if="siteInfo.official_series_id">· 系列 {{ siteInfo.official_series_id }}</span>
              </h3>
              <p v-if="siteInfo.backup_sources?.length">
                {{ siteInfo.backup_sources.map((s) => (s.short_name || s.name) + ' (' + s.mid + ')').join(' / ') }}
              </p>
              <p v-else-if="siteInfo.backup_up_mid">
                {{ siteInfo.backup_up_name || '第三方备份' }} · {{ siteInfo.backup_up_mid }}
              </p>
              <template v-if="syncStatus">
                <p>
                  {{
                    syncStatus.auto_sync_enabled ? '每 ' + syncStatus.interval_minutes + ' 分钟巡检' : '自动巡检已关闭'
                  }}
                  · 上次同步 {{ formatSyncTime(syncStatus.last_sync_at) }} · 共 {{ syncStatus.total_sessions }} 场 /
                  {{ syncStatus.total_videos }} 源
                </p>
                <p>待打标 {{ syncStatus.untagged_sessions }} 场 · 已打标 {{ syncStatus.tagged_sessions }} 场</p>
                <p v-if="syncStatus.last_error" class="error-text">{{ syncStatus.last_error }}</p>
              </template>
              <div class="actions left">
                <button class="secondary" :disabled="isAnySyncRunning" @click="handleSync('latest')">
                  {{ syncingMode === 'latest' || syncStatus?.running ? '同步中…' : '拉取最新直播' }}
                </button>
                <button
                  class="secondary"
                  :disabled="isAnySyncRunning || !canServerSyncOlder"
                  @click="handleSync('older')"
                >
                  {{ syncingMode === 'older' ? '拉取中…' : '获取更早 12 场' }}
                </button>
                <button
                  v-if="syncStatus?.missing_backup_sessions"
                  class="secondary"
                  :disabled="isAnySyncRunning"
                  @click="handleSync('catchup_backup')"
                >
                  {{ syncingMode === 'catchup_backup' ? '补齐中…' : '补齐第三方 · ' + syncStatus.missing_backup_sessions + ' 场' }}
                </button>
              </div>
              <p v-if="syncSummary" class="status-text" role="status">{{ syncSummary }}</p>
            </section>
            <form class="stack" @submit.prevent="handleImport">
              <h3><Plus />补录视频</h3>
              <input v-model="importInput" aria-label="导入 BV" placeholder="BV 号或 B 站视频链接" />
              <select v-model="importSourceType" aria-label="来源">
                <option value="">自动识别来源</option>
                <option value="official">主播官方回放</option>
                <option value="third_party">第三方录播</option>
              </select>
              <select v-model="bindMode" aria-label="绑定场次">
                <option value="auto">按直播日期自动归并</option>
                <option value="new">强制新建独立场次</option>
                <option v-for="s in displayedSessions.slice(0, 30)" :key="s.id" :value="s.id">
                  并入 {{ s.stream_date }} · {{ sessionTitle(s) }}
                </option>
              </select>
              <p v-if="importError" role="alert" class="error-text">{{ importError }}</p>
              <div class="actions">
                <button class="primary" :disabled="importing || !importInput.trim()">
                  {{ importing ? '导入中…' : '导入打标' }}
                </button>
              </div>
            </form>
          </template>
        </div>
        <ToastMessage v-if="drawer" :message="notice" variant="plain" />
      </div>
    </dialog>
    <ToastMessage v-if="!drawer" :message="notice" variant="plain" />
  </div>
  <ContributorLeaderboardModal :open="showLeaderboardModal" @close="showLeaderboardModal = false" />
  <GameSessionsModal :request="sessionModal" @close="sessionModal = null" />
</template>
