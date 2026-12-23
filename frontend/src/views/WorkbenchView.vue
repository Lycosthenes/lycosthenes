<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { USERSCRIPT_INSTALL_URL } from '../config/links'
import {
  Scissors,
  ThumbsUp,
  ThumbsDown,
  Copy,
  Check,
  ExternalLink,
  Gamepad2,
  Loader2,
  Lock,
  Tv,
  SlidersHorizontal,
  Settings2,
  RotateCcw,
  Tag,
  PanelRightOpen,
  Plus,
  ArrowLeftRight,
  ArrowUp,
  Sparkles,
  ChevronDown,
  History,
  ListVideo,
  Search,
  Bot,
  X,
  CheckCheck,
  Wand2,
  Crosshair,
  Filter,
  MessageSquareWarning,
  ZoomIn,
} from 'lucide-vue-next'
import {
  api,
  getNickname,
  type AIAnalysisJob,
  type AIDraftSegment,
  type AIStatusInfo,
  type GameItem,
  type MergedTimelineSourceInfo,
  type SegmentItem,
  type SiteInfo,
  type StreamSession,
  type SyncStatus,
  type TimelineShotsPayload,
  type UnifiedTimelineFrame,
  type VideoItem,
  type VideoMetaInput,
  type VideoPart,
  type VisualAlignResult,
} from '../api/client'
import {
  fetchLocalTimelineShotsForExistingVideo,
  fetchLocalVideoWorkbench,
  isBiliBridgeAvailable,
  waitForBiliBridge,
  type VideoshotFetchDiagnostics,
} from '../lib/biliBridge'
import { localFeedStore } from '../lib/localFeedStore'
import { formatTimestamp } from '../utils/format'
import { buildBiliSpaceLink, buildBiliVideoLink, getBiliLinkTarget } from '../utils/biliLink'
import { recordRecentGame } from '../utils/recentGames'
import SpriteThumb from '../components/SpriteThumb.vue'
import GamePickerModal from '../components/GamePickerModal.vue'

const biliTarget = getBiliLinkTarget()

const route = useRoute()
const router = useRouter()
const bvid = computed(() => String(route.params.bvid || ''))

const video = ref<VideoItem | null>(null)
const session = ref<StreamSession | null>(null)
const allSessions = ref<StreamSession[]>([])
const timeline = ref<TimelineShotsPayload | null>(null)
// 当前 URL 单 BV 的原始时间轴 & 多段官方合并后的串联时间轴（用于无缝切换「合并全官方 / 仅看当前BV」以及确保时间轴对齐面板始终针对单 BV）
const singleVideoTimeline = ref<TimelineShotsPayload | null>(null)
const compositeOfficialTimeline = ref<TimelineShotsPayload | null>(null)
const singleOfficialOnly = ref(false)
const segments = ref<SegmentItem[]>([])
const localVideoMeta = ref<VideoMetaInput | null>(null)
const isLocalBridgeMode = ref(false)
const bridgeAvailableNow = ref(isBiliBridgeAvailable())
const shotFetchDiagnostics = ref<VideoshotFetchDiagnostics | null>(null)
let pendingBridgeReload = false
const siteInfo = ref<SiteInfo | null>(null)
const isAdminMode = computed(() => Boolean(siteInfo.value?.admin_enabled))
const canServerSync = computed(() => Boolean(siteInfo.value && !siteInfo.value.pure_data_mode))

// ========== 核心交互 0：工作台内置多场直播切换器 & 一键自动获取其他直播 ==========
const showSessionDrawer = ref(false)
const drawerSearch = ref('')
const drawerOnlyUntagged = ref(false)
const syncStatus = ref<SyncStatus | null>(null)
const fetchingMoreMode = ref<'latest' | 'older' | 'catchup_backup' | null>(null)
let syncPollTimer: number | undefined
let lastDrawerAutoLoadAt = 0

const canLoadOlderInDrawer = computed(() => {
  if (!syncStatus.value) return true
  return syncStatus.value.official_has_more || syncStatus.value.backup_has_more
})

function handleDrawerScroll(e: Event) {
  if (!canServerSync.value) return
  const el = e.target as HTMLElement | null
  if (!el) return
  if (drawerSearch.value.trim()) return
  if (fetchingMoreMode.value || syncStatus.value?.running || !canLoadOlderInDrawer.value) return
  const distanceToBottom = el.scrollHeight - el.scrollTop - el.clientHeight
  if (distanceToBottom < 90 && el.scrollTop > 40) {
    const now = Date.now()
    if (now - lastDrawerAutoLoadAt < 2400) return
    lastDrawerAutoLoadAt = now
    fetchMoreStreamsFromWorkbench('older')
  }
}

const currentSessionIndex = computed(() => {
  if (!session.value) return -1
  return allSessions.value.findIndex((s) => s.id === session.value!.id)
})

const untaggedSessionsCount = computed(
  () => allSessions.value.filter((s) => s.segment_count === 0).length
)

const filteredDrawerSessions = computed(() => {
  const q = drawerSearch.value.trim().toLowerCase()
  return allSessions.value.filter((s) => {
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

async function refreshAllSessions(forceRemote = false) {
  // 优先复用 /videos 页面已由油猴拉取并缓存的场次，避免在工作台再次全量 dump 429 场服务端档案
  if (!forceRemote && localFeedStore.state.sessions.length > 0) {
    allSessions.value = localFeedStore.state.sessions
    return
  }
  try {
    const r = await api.listSessions({ page: 1, page_size: 30 })
    allSessions.value = r.items || []
  } catch {
    // ignore transient error
  }
}

async function pollSyncStatusInWorkbench() {
  try {
    const prevRunning = syncStatus.value?.running
    const st = await api.getSyncStatus()
    syncStatus.value = st
    if (prevRunning && !st.running) {
      await refreshAllSessions()
      if (st.last_result && (st.last_result.imported_official > 0 || st.last_result.imported_backup > 0)) {
        showToast(
          `后台自动获取到新直播：官方 +${st.last_result.imported_official}，备份 +${st.last_result.imported_backup}（共 ${st.total_sessions} 场可切换）`,
          'success'
        )
      }
    }
    if (st.running) {
      clearTimeout(syncPollTimer)
      syncPollTimer = window.setTimeout(pollSyncStatusInWorkbench, 1800)
    }
  } catch {
    // ignore
  }
}

async function fetchMoreStreamsFromWorkbench(mode: 'latest' | 'older' | 'catchup_backup') {
  fetchingMoreMode.value = mode
  try {
    const res = await api.syncDualAccounts({
      mode,
      count: 12,
      sync_official: mode !== 'catchup_backup',
      sync_backup: true,
    })
    syncStatus.value = res.status
    await refreshAllSessions()
    if (mode === 'catchup_backup') {
      await loadWorkspace()
    }
    if (res.imported_official === 0 && res.imported_backup === 0) {
      showToast(
        mode === 'latest'
          ? `最新直播已在列表中（共 ${res.status.total_sessions} 场），可点「获取更早历史」继续向后拉取`
          : mode === 'catchup_backup'
            ? `已按日期扫描备份号至 ${res.target_date || '最早场次'}，可配对第三方录播已补齐`
            : '已到达合集最早期，暂无更多历史直播',
        'info'
      )
    } else {
      showToast(
        `已自动获取新直播：官方 +${res.imported_official}，备份 +${res.imported_backup}（新增 ${res.new_sessions} 场）`,
        'success'
      )
      if (mode !== 'catchup_backup') {
        showSessionDrawer.value = true
      }
    }
  } catch (e: any) {
    showToast(e.message || '自动获取直播失败', 'warn')
  } finally {
    fetchingMoreMode.value = null
  }
}

function jumpToSession(target: StreamSession) {
  if (!target.videos?.length) return
  showSessionDrawer.value = false
  router.push(`/workbench/${target.videos[0].bvid}`)
}

const loadingTimeline = ref(false)
const loadError = ref('')
const showAllVersions = ref(false)

// 全景粗筛步长（默认每 180 秒一张，覆盖全部分P）
const sampleIntervalSec = ref<number>(180)
const quickMarkBarRef = ref<HTMLElement | null>(null)
const spriteScrollRef = ref<HTMLElement | null>(null)
const isSpritesScrolled = ref(false)
// 切换粗/中/细筛时的锚点帧短暂脉冲高亮 & 顶部总时间轴当前视野游标
const anchorFlashFrameIdx = ref<number | null>(null)
const viewportStreamTs = ref<number | null>(null)
let anchorFlashTimer: number | undefined
let viewportScrollRaf = 0
let alignRaf = 0
let suppressScrollSyncUntil = 0
// 未手动滚动前的缩放/展开会话锚点：连续切换粗/中/细筛、收起/展开轨道时锁住同一精确时间与视口高度，杜绝来回漂移
let pinnedZoomAnchor: { streamTs: number; targetTopInViewport: number } | null = null

// ========== 核心交互 1：全分P一体式总时间轴悬停放大镜 ==========
const timelineBarRef = ref<HTMLElement | null>(null)
const isHoveringBar = ref(false)
const barHoverPct = ref(0) // 0 ~ 1
const barHoverCenterIdx = ref(0)

// ========== 核心交互 2：粗筛卡片鼠标放上去自动展开周边精细帧 ==========
const thumbGridRef = ref<HTMLElement | null>(null)
const hoveredCardIdx = ref<number | null>(null)
const popoverStyle = ref<Record<string, string>>({})
let hoverTimer: number | undefined
let closePopoverTimer: number | undefined

// ========== 核心交互 3：多源添加 & 第三方回放画面帧对齐面板 ==========
const showAddSourceBox = ref(false)
const newSourceInput = ref('')
const newSourceType = ref<'third_party' | 'official' | ''>('third_party')
const addingSource = ref(false)

const showAlignPanel = ref(false)
const manualOffsetSec = ref<number>(0)
const savingAlign = ref(false)
const targetMergeSessionId = ref<number>(0)
const showSourceDropdown = ref(false)
const sourceDropdownRef = ref<HTMLElement | null>(null)
const showLayoutSettings = ref(false)
const layoutSettingsRef = ref<HTMLElement | null>(null)
const showSubTagPopover = ref(false)
const subTagPopoverRef = ref<HTMLElement | null>(null)

// ========== 工作台用户自定义布局设置（持久化至 localStorage） ==========
interface WorkbenchLayoutPrefs {
  timelineDensity: 'normal' | 'compact' | 'slim'
  markBarMode: 'single_row' | 'two_rows'
  subTagMode: 'popover' | 'inline_row'
  gridCols: 4 | 5 | 6 | 7
  gridGap: 'normal' | 'compact' | 'tight'
  outerSpacing: 'normal' | 'compact'
  sidebarWidth: '25%' | '22%' | '19%' | 'hidden'
  cardPadding: 'normal' | 'compact'
}

const LAYOUT_PREFS_STORAGE_KEY = 'biliup_workbench_layout_prefs_v1'
const DEFAULT_LAYOUT_PREFS: WorkbenchLayoutPrefs = {
  timelineDensity: 'compact',
  markBarMode: 'single_row',
  subTagMode: 'popover',
  gridCols: 7,
  gridGap: 'tight',
  outerSpacing: 'compact',
  sidebarWidth: '22%',
  cardPadding: 'compact',
}

function loadLayoutPrefs(): WorkbenchLayoutPrefs {
  try {
    const raw = localStorage.getItem(LAYOUT_PREFS_STORAGE_KEY)
    if (!raw) return { ...DEFAULT_LAYOUT_PREFS }
    const parsed = JSON.parse(raw) as Partial<WorkbenchLayoutPrefs>
    const out: WorkbenchLayoutPrefs = { ...DEFAULT_LAYOUT_PREFS }
    if (parsed.timelineDensity === 'normal' || parsed.timelineDensity === 'compact' || parsed.timelineDensity === 'slim') {
      out.timelineDensity = parsed.timelineDensity
    }
    if (parsed.markBarMode === 'single_row' || parsed.markBarMode === 'two_rows') {
      out.markBarMode = parsed.markBarMode
    }
    if (parsed.subTagMode === 'popover' || parsed.subTagMode === 'inline_row') {
      out.subTagMode = parsed.subTagMode
    }
    if (parsed.gridCols === 4 || parsed.gridCols === 5 || parsed.gridCols === 6 || parsed.gridCols === 7) {
      out.gridCols = parsed.gridCols
    }
    if (parsed.gridGap === 'normal' || parsed.gridGap === 'compact' || parsed.gridGap === 'tight') {
      out.gridGap = parsed.gridGap
    }
    if (parsed.outerSpacing === 'normal' || parsed.outerSpacing === 'compact') {
      out.outerSpacing = parsed.outerSpacing
    }
    if (parsed.sidebarWidth === '25%' || parsed.sidebarWidth === '22%' || parsed.sidebarWidth === '19%' || parsed.sidebarWidth === 'hidden') {
      out.sidebarWidth = parsed.sidebarWidth
    }
    if (parsed.cardPadding === 'normal' || parsed.cardPadding === 'compact') {
      out.cardPadding = parsed.cardPadding
    }
    return out
  } catch {
    return { ...DEFAULT_LAYOUT_PREFS }
  }
}

const layoutPrefs = ref<WorkbenchLayoutPrefs>(loadLayoutPrefs())

watch(
  layoutPrefs,
  (val) => {
    try {
      localStorage.setItem(LAYOUT_PREFS_STORAGE_KEY, JSON.stringify(val))
    } catch {
      // ignore storage quota errors
    }
  },
  { deep: true }
)

function resetLayoutPrefs() {
  layoutPrefs.value = { ...DEFAULT_LAYOUT_PREFS }
  showToast('已恢复默认布局设置', 'info')
}

const isDenseSpriteGrid = computed(() => layoutPrefs.value.gridCols >= 6)

const spriteGridColsClass = computed(() => {
  if (layoutPrefs.value.gridCols === 4) return 'grid-cols-2 sm:grid-cols-3 md:grid-cols-4'
  if (layoutPrefs.value.gridCols === 5) return 'grid-cols-2 sm:grid-cols-3 md:grid-cols-4 xl:grid-cols-5'
  if (layoutPrefs.value.gridCols === 6) return 'grid-cols-2 sm:grid-cols-3 md:grid-cols-4 xl:grid-cols-6'
  return 'grid-cols-2 sm:grid-cols-3 md:grid-cols-5 xl:grid-cols-7'
})

const spriteGridGapClass = computed(() => {
  if (layoutPrefs.value.gridGap === 'normal') return 'gap-3'
  if (layoutPrefs.value.gridGap === 'compact') return 'gap-2'
  return 'gap-1.5'
})

const sidebarWidthClass = computed(() => {
  if (layoutPrefs.value.sidebarWidth === '25%') return 'w-full xl:w-[25%]'
  if (layoutPrefs.value.sidebarWidth === '22%') return 'w-full xl:w-[22%]'
  if (layoutPrefs.value.sidebarWidth === '19%') return 'w-full xl:w-[19%]'
  return 'hidden'
})

const hasOpenTopPanel = computed(
  () =>
    showSessionDrawer.value ||
    showAlignPanel.value ||
    showAddSourceBox.value ||
    showSourceDropdown.value ||
    showLayoutSettings.value ||
    showSubTagPopover.value
)

function closeTopPanels() {
  showSessionDrawer.value = false
  showAlignPanel.value = false
  showAddSourceBox.value = false
  showSourceDropdown.value = false
  showLayoutSettings.value = false
  showSubTagPopover.value = false
}

function toggleSessionDrawer() {
  const next = !showSessionDrawer.value
  closeTopPanels()
  showSessionDrawer.value = next
}

function toggleAlignPanel() {
  const next = !showAlignPanel.value
  closeTopPanels()
  showAlignPanel.value = next
}

function toggleAddSourceBox() {
  const next = !showAddSourceBox.value
  closeTopPanels()
  showAddSourceBox.value = next
}

function toggleSourceDropdown() {
  const next = !showSourceDropdown.value
  closeTopPanels()
  showSourceDropdown.value = next
}

function toggleLayoutSettings() {
  const next = !showLayoutSettings.value
  closeTopPanels()
  showLayoutSettings.value = next
}

const officialVideos = computed<VideoItem[]>(() => {
  return (session.value?.videos || []).filter((sv) => sv.source_type === 'official')
})

const officialSlotLabels = computed<Map<string, string>>(() => {
  const list = officialVideos.value
  const baseLabels = list.map((sv, idx) => {
    const m = (sv.title || '').match(/(\d{1,2})点场/)
    return m ? `${m[1]}点场` : `第${idx + 1}段`
  })
  const counts = new Map<string, number>()
  for (const l of baseLabels) counts.set(l, (counts.get(l) || 0) + 1)
  const seen = new Map<string, number>()
  const circled = ['①', '②', '③', '④', '⑤', '⑥', '⑦', '⑧', '⑨']
  const out = new Map<string, string>()
  list.forEach((sv, idx) => {
    const base = baseLabels[idx]
    if ((counts.get(base) || 0) > 1) {
      const n = (seen.get(base) || 0) + 1
      seen.set(base, n)
      out.set(sv.bvid, `${base}${circled[n - 1] || `#${n}`}`)
    } else {
      out.set(sv.bvid, base)
    }
  })
  return out
})

const isCompositeOfficial = computed(() => {
  return Boolean(timeline.value?.merged_sources && timeline.value.merged_sources.length > 1)
})

const alignTimeline = computed<TimelineShotsPayload | null>(() => {
  return singleVideoTimeline.value || timeline.value
})

function formatSourceShortName(sv: VideoItem): string {
  if (sv.source_type === 'official') {
    if (officialVideos.value.length > 1) {
      const slot = officialSlotLabels.value.get(sv.bvid)
      if (slot) return `官方 · ${slot}`
    }
    return '官方'
  }
  return sv.owner_name || '第三方录播'
}

function shortSlotLabel(label?: string): string {
  if (!label) return ''
  return label.replace('点场', '点')
}

function toggleSingleOfficialOnly() {
  if (!compositeOfficialTimeline.value || !singleVideoTimeline.value) return
  singleOfficialOnly.value = !singleOfficialOnly.value
  timeline.value = singleOfficialOnly.value ? singleVideoTimeline.value : compositeOfficialTimeline.value
  hoveredCardIdx.value = null
  scheduleUpdateViewportCursor()
}

function jumpToMergedSource(src: MergedTimelineSourceInfo) {
  void scrollToTimestampFrame(src.offset_sec)
}

function isMergedSourceActive(src: MergedTimelineSourceInfo): boolean {
  const ts = viewportStreamTs.value
  if (ts === null) return false
  return ts >= src.offset_sec - 2 && ts <= src.offset_sec + Math.max(60, src.duration) + 2
}

function switchVideoSource(sv: VideoItem) {
  showSourceDropdown.value = false
  if (sv.bvid === video.value?.bvid) return
  router.push(`/workbench/${sv.bvid}`)
}

function handleDocumentClick(e: MouseEvent) {
  const target = e.target as Node | null
  if (!target) return
  if (showSourceDropdown.value && sourceDropdownRef.value && !sourceDropdownRef.value.contains(target)) {
    showSourceDropdown.value = false
  }
  if (showLayoutSettings.value && layoutSettingsRef.value && !layoutSettingsRef.value.contains(target)) {
    showLayoutSettings.value = false
  }
  if (showSubTagPopover.value && subTagPopoverRef.value && !subTagPopoverRef.value.contains(target)) {
    showSubTagPopover.value = false
  }
}

// 双源同画面锚点对齐 & 缩略图视觉指纹自动对齐状态
const refVideoBvid = ref<string>('')
const refTimeline = ref<TimelineShotsPayload | null>(null)
const refFrameIdx = ref<number>(0)
const curAlignFrameIdx = ref<number>(0)
const runningVisualAlign = ref(false)
const visualAlignRes = ref<VisualAlignResult | null>(null)

// 标题括号游戏名智能提示（传入选择游戏弹窗）
const modalInitialQuery = ref<string>('')
const toastMsg = ref<{ text: string; type: 'info' | 'success' | 'warn' } | null>(null)
let toastTimer: number | undefined

function showToast(text: string, type: 'info' | 'success' | 'warn' = 'info') {
  toastMsg.value = { text, type }
  clearTimeout(toastTimer)
  toastTimer = window.setTimeout(() => {
    toastMsg.value = null
  }, 3200)
}

// 汇总本场所有关联视频标题括号中提取到的游戏名清单（例如 Cyan_Rose_Sea 弹幕版标题末尾的顿号清单）
const sessionTitleGameHints = computed<string[]>(() => {
  const set = new Set<string>()
  for (const g of timeline.value?.title_games || []) set.add(g)
  for (const sv of session.value?.videos || []) {
    for (const g of sv.title_games || []) set.add(g)
  }
  return Array.from(set)
})

async function runAutoSpriteAlign(autoApply = true) {
  if (!video.value) return
  runningVisualAlign.value = true
  visualAlignRes.value = null
  try {
    const res = await api.autoVisualAlign(video.value.bvid, {
      ref_bvid: refVideoBvid.value || undefined,
      auto_apply: autoApply,
    })
    visualAlignRes.value = res.result
    manualOffsetSec.value = res.result.suggested_offset_sec
    if (res.applied) {
      await loadWorkspace()
    }
    // 自动把下方双画面预览滑块也跳到算法找到的最相似代表帧对上，方便肉眼一秒确认！
    if (res.result.best_pairs && res.result.best_pairs.length > 0 && refTimeline.value && alignTimeline.value) {
      const top = res.result.best_pairs[0]
      refFrameIdx.value = findNearestFrameIndex(refTimeline.value.frames, top.ref_stream_ts)
      const curTargetStream = top.target_video_ts + res.result.suggested_offset_sec
      curAlignFrameIdx.value = findNearestFrameIndex(alignTimeline.value.frames, curTargetStream)
    }
  } catch (e: any) {
    alert(e.message || '缩略图自动视觉对齐失败')
  } finally {
    runningVisualAlign.value = false
  }
}

// 打标草稿状态（基于场次基准时间轴 T_stream，天然支持跨 P1->P8 划选！）
const markStart = ref<number | null>(null)
const markEnd = ref<number | null>(null)
// 显式操作指针：当前下一次点击要设的是「起点 start」还是「终点 end」，彻底告别盲猜！
const pickTarget = ref<'start' | 'end'>('start')
const activeStreamTs = ref<number>(0)
const selectedGame = ref<GameItem | null>(null)
const segmentSubTag = ref('')
const segmentNote = ref('')
const editingSegmentUuid = ref<string | null>(null)
const myPubUserId = ref<string>('')
const showGameModal = ref(false)
const submitting = ref(false)

// 纠错反馈弹窗（公网严禁任何删除指令，异常/跨人纠错统一上报管理员后台）
const showFeedbackModal = ref(false)
const submittingFeedback = ref(false)
const feedbackForm = ref<{
  category: 'wrong_game' | 'wrong_time' | 'split_session' | 'other'
  message: string
  segment_uuid: string
  context_label: string
}>({
  category: 'wrong_game',
  message: '',
  segment_uuid: '',
  context_label: '',
})

function openFeedbackModal(item?: UnifiedTimelineItem) {
  if (item) {
    feedbackForm.value = {
      category: 'wrong_game',
      message: '',
      segment_uuid: item.segment?.uuid || '',
      context_label: `${item.game_name} (${formatTimestamp(item.start_time)} ~ ${formatTimestamp(item.end_time)})`,
    }
  } else {
    feedbackForm.value = {
      category: 'other',
      message: '',
      segment_uuid: '',
      context_label: session.value ? `${session.value.stream_date} · ${session.value.title}` : bvid.value,
    }
  }
  showFeedbackModal.value = true
}

async function submitFeedbackReport() {
  const msg = feedbackForm.value.message.trim()
  if (msg.length < 2) {
    showToast('请简要说明需要管理员处理的问题（至少 2 个字）', 'warn')
    return
  }
  submittingFeedback.value = true
  try {
    const prefix = feedbackForm.value.context_label ? `[${feedbackForm.value.context_label}] ` : ''
    await api.submitFeedback({
      session_id: session.value && session.value.id > 0 ? session.value.id : undefined,
      bvid: video.value?.bvid || bvid.value,
      segment_uuid: feedbackForm.value.segment_uuid || undefined,
      category: feedbackForm.value.category,
      message: prefix + msg,
      nickname: getNickname(),
    })
    showFeedbackModal.value = false
    feedbackForm.value.message = ''
    showToast('✓ 反馈已提交，管理员将在后台看到并及时核查处理', 'success')
  } catch (e: any) {
    showToast(e.message || '提交反馈失败', 'warn')
  } finally {
    submittingFeedback.value = false
  }
}

// ========== 核心交互 4：AI/视觉自动分段与人工切片统一并轨（右侧共享时间轴 + 三方联动） ==========
interface UnifiedTimelineItem {
  key: string
  origin: 'human' | 'ai'
  start_time: number
  end_time: number
  game_id: number
  game_name: string
  parent_name?: string
  game_color: string
  header_image?: string
  sub_tag?: string
  note?: string
  adopted: boolean
  is_unconfirmed: boolean
  is_superseded?: boolean
  confidence?: number
  kind?: string
  locked?: boolean
  upvotes?: number
  downvotes?: number
  competing_count?: number
  is_mine?: boolean
  segment?: SegmentItem
  draft?: AIDraftSegment
}

const aiStatus = ref<AIStatusInfo | null>(null)
const aiJob = ref<AIAnalysisJob | null>(null)
const startingAI = ref(false)
const adoptingAI = ref(false)
const editingDraftForPicker = ref<AIDraftSegment | null>(null)
let aiPollTimer: number | undefined

// 三方联动聚焦状态（右侧列表 ↔ 顶部总时间轴 ↔ 左侧雪碧图）
const selectedItemKey = ref<string | null>(null)
const hoveredItemKey = ref<string | null>(null)
const focusOnlySelected = ref(false)

function isDraftUnconfirmed(d: AIDraftSegment): boolean {
  if (d.matched_game_id && d.matched_game_id > 0) return false
  if (d.match_source === 'unconfirmed') return true
  const nm = (d.suggested_name || d.game_name || '').toLowerCase()
  return nm.includes('待确认') || nm.startsWith('未知游戏') || nm.startsWith('未知片段')
}

function confidenceBadgeClass(conf: number): string {
  if (conf >= 80) return 'bg-emerald-500/15 border-emerald-500/40 text-emerald-300'
  if (conf >= 60) return 'bg-amber-500/15 border-amber-500/40 text-amber-300'
  return 'bg-rose-500/15 border-rose-500/40 text-rose-300'
}

const pendingAIDrafts = computed(() =>
  (aiJob.value?.drafts || []).filter((d) => d.status === 'pending')
)
const highConfPendingDrafts = computed(() =>
  pendingAIDrafts.value.filter((d) => d.confidence >= 75)
)
const isAIRunning = computed(() => startingAI.value || aiJob.value?.status === 'running')

function segOverlapRatio(s1: number, e1: number, s2: number, e2: number): number {
  const start = Math.max(s1, s2)
  const end = Math.min(e1, e2)
  if (end <= start) return 0
  const minLen = Math.min(e1 - s1, e2 - s2)
  return minLen <= 0 ? 1 : (end - start) / minLen
}

// 被共识折叠的重叠/备选人工记录数（始终可见统计，杜绝“提交了却看起来没效果”的困惑）
const hiddenCompetingCount = computed(() => segments.value.filter((s) => !s.adopted).length)

// 将人工切片与 AI/视觉分段合并为同类条目：同一时间段若已有生效人工切片（重叠 >= 50%），人类胜出、AI 自动降为备选版本
const unifiedItems = computed<UnifiedTimelineItem[]>(() => {
  const humanAdopted = segments.value.filter((s) => s.adopted)
  const items: UnifiedTimelineItem[] = []

  for (const seg of segments.value) {
    if (!seg.adopted && !showAllVersions.value) continue
    const competingCount = segments.value.filter(
      (other) => other.uuid !== seg.uuid && segOverlapRatio(seg.start_time, seg.end_time, other.start_time, other.end_time) >= 0.35
    ).length
    items.push({
      key: `seg-${seg.uuid}`,
      origin: 'human',
      start_time: seg.start_time,
      end_time: seg.end_time,
      game_id: seg.game_id,
      game_name: seg.game?.name || `Game #${seg.game_id}`,
      parent_name: seg.game?.parent?.name,
      game_color: seg.game?.color || '#3b82f6',
      header_image: seg.game?.header_image,
      sub_tag: seg.sub_tag,
      note: seg.note,
      adopted: seg.adopted,
      is_unconfirmed: false,
      locked: seg.locked,
      upvotes: seg.upvotes,
      downvotes: seg.downvotes,
      competing_count: competingCount,
      is_mine: Boolean(myPubUserId.value && seg.submitter_id === myPubUserId.value),
      segment: seg,
    })
  }

  for (const d of pendingAIDrafts.value) {
    const dur = Math.max(1, d.end_time - d.start_time)
    const isSuperseded = humanAdopted.some((s) => {
      const overlap = Math.max(0, Math.min(d.end_time, s.end_time) - Math.max(d.start_time, s.start_time))
      return overlap / dur >= 0.5
    })
    if (isSuperseded && !showAllVersions.value) continue
    const unconfirmed = isDraftUnconfirmed(d)
    items.push({
      key: `ai-${d.id}`,
      origin: 'ai',
      start_time: d.start_time,
      end_time: d.end_time,
      game_id: d.matched_game_id || 0,
      game_name: d.matched_game?.name || d.suggested_name || d.game_name || '未知游戏（待确认）',
      parent_name: d.matched_game?.parent?.name,
      game_color: unconfirmed ? '#d97706' : d.matched_game?.color || '#8b5cf6',
      header_image: d.matched_game?.header_image || d.suggested_header_image,
      sub_tag: d.sub_tag,
      note: d.note,
      adopted: !isSuperseded,
      is_unconfirmed: unconfirmed,
      is_superseded: isSuperseded,
      confidence: d.confidence,
      kind: d.kind,
      draft: d,
    })
  }

  items.sort((a, b) => {
    if (a.start_time !== b.start_time) return a.start_time - b.start_time
    if (a.origin !== b.origin) return a.origin === 'human' ? -1 : 1
    return a.end_time - b.end_time
  })
  return items
})

// 在顶部总时间轴、雪碧图角标、本源指路轴上生效的唯一主轨（人工优先，空档由 AI 补齐）
const effectiveTimelineItems = computed<UnifiedTimelineItem[]>(() =>
  unifiedItems.value.filter((i) => i.adopted)
)

const lockedItem = computed<UnifiedTimelineItem | null>(() => {
  if (!selectedItemKey.value) return null
  return unifiedItems.value.find((i) => i.key === selectedItemKey.value) || null
})

// 当前用于时间轴 & 雪碧图高亮联动的焦点片段（悬停优先预览，松开后回到已锁定片段）
const focusedItem = computed<UnifiedTimelineItem | null>(() => {
  const key = hoveredItemKey.value || selectedItemKey.value
  if (!key) return null
  return unifiedItems.value.find((i) => i.key === key) || null
})

async function fetchSessionAIDrafts() {
  if (!session.value) return
  clearTimeout(aiPollTimer)
  try {
    const res = await api.getSessionAIDrafts(session.value.id)
    aiStatus.value = res.status
    const prevStatus = aiJob.value?.status
    aiJob.value = res.job
    if (res.job) {
      if (res.job.status === 'running') {
        aiPollTimer = window.setTimeout(() => fetchSessionAIDrafts(), 2000)
      } else if (prevStatus === 'running' && res.job.status === 'done') {
        showToast(`自动分段完成：已将 ${res.job.drafts.length} 个分段同步至右侧本场共享时间轴`, 'success')
        refreshAllSessions()
      }
    }
  } catch {
    // ignore transient poll error
  }
}

async function triggerAIAnalysis(ignoreBudget = false) {
  if (!session.value || isAIRunning.value) return
  startingAI.value = true
  try {
    const res = await api.startSessionAIAnalysis(session.value.id, video.value?.bvid, ignoreBudget)
    aiJob.value = res.job
    showToast('已启动 AI 视觉分段分析，进度显示在右侧时间轴顶部...', 'info')
    aiPollTimer = window.setTimeout(() => fetchSessionAIDrafts(), 1800)
  } catch (e: any) {
    const msg = e?.message || '启动 AI 分析失败'
    if (!ignoreBudget && (msg.includes('上限') || msg.includes('预算') || msg.includes('熔断'))) {
      const confirmed = window.confirm(`${msg}\n\n是否忽略本次预算/熔断限制，强行运行这一场分析？`)
      if (confirmed) {
        startingAI.value = false
        return triggerAIAnalysis(true)
      }
    }
    showToast(msg, 'warn')
  } finally {
    startingAI.value = false
  }
}

async function adoptAIDrafts(draftIds?: string[], minConfidence = 0) {
  if (!session.value || adoptingAI.value) return
  adoptingAI.value = true
  try {
    const res = await api.adoptSessionAIDrafts(session.value.id, {
      draft_ids: draftIds,
      min_confidence: minConfidence,
      nickname: getNickname(),
    })
    aiJob.value = res.job
    await reloadSegments()
    refreshAllSessions()
    window.dispatchEvent(new CustomEvent('biliup-unconfirmed-updated'))
    if (res.adopted_count > 0) {
      showToast(`✓ 已正式采纳并入库 ${res.adopted_count} 个片段（已同步至本场时间轴与首页陈列馆）`, 'success')
    } else {
      showToast('没有符合条件的待审核草稿可采纳', 'info')
    }
  } catch (e: any) {
    showToast(e.message || '采纳草稿失败', 'warn')
  } finally {
    adoptingAI.value = false
  }
}

async function dismissAIDraft(draftId: string) {
  if (!session.value) return
  try {
    const res = await api.dismissSessionAIDraft(session.value.id, draftId)
    aiJob.value = res.job
    if (selectedItemKey.value === `ai-${draftId}`) {
      selectedItemKey.value = null
      focusOnlySelected.value = false
    }
    refreshAllSessions()
    window.dispatchEvent(new CustomEvent('biliup-unconfirmed-updated'))
  } catch (e: any) {
    showToast(e.message || '操作失败', 'warn')
  }
}

async function loadItemToManualEditor(item: UnifiedTimelineItem) {
  const beforeAnchor = getEffectiveAnchor()
  markStart.value = Math.round(item.start_time)
  markEnd.value = Math.round(item.end_time)
  pickTarget.value = 'end'
  selectedItemKey.value = item.key
  editingSegmentUuid.value = item.origin === 'human' && item.segment ? item.segment.uuid : null
  if (item.segment?.game) {
    selectedGame.value = item.segment.game
  } else if (item.draft?.matched_game) {
    selectedGame.value = item.draft.matched_game
  }
  segmentSubTag.value = item.sub_tag || ''
  segmentNote.value = item.note || ''
  const tip =
    item.origin === 'human' && item.is_mine && !item.locked
      ? `已载入你提交的「${item.game_name}」：更换游戏或微调时间后提交将原地更新`
      : `已将「${item.game_name}」(${formatTimestamp(item.start_time)}~${formatTimestamp(item.end_time)}) 载入打标栏，可直接微调时间或更换游戏后提交`
  showToast(tip, 'info')

  // 若当前雪碧图视野本来就在该片段范围附近，保持原位并补偿吸顶栏高度变化；仅当离得太远时再跳去段首
  const alreadyNearby =
    beforeAnchor &&
    beforeAnchor.streamTs >= item.start_time - 180 &&
    beforeAnchor.streamTs <= item.end_time + 180
  if (alreadyNearby && beforeAnchor) {
    pinnedZoomAnchor = beforeAnchor
    await alignViewportToTimestamp(beforeAnchor.streamTs, beforeAnchor.targetTopInViewport, {
      withFlash: false,
      preserveExactCursorTs: true,
    })
  } else {
    pinnedZoomAnchor = null
    await scrollToTimestampFrame(item.start_time)
  }
}

function openPickerForDraft(d: AIDraftSegment) {
  editingDraftForPicker.value = d
  const rawName = d.suggested_name || d.game_name || ''
  const unconfirmed = !d.matched_game_id && (d.match_source === 'unconfirmed' || rawName.includes('待确认') || rawName.startsWith('未知游戏'))
  modalInitialQuery.value = unconfirmed ? '' : rawName
  showGameModal.value = true
}

async function handleGamePickedFromModal(g: GameItem) {
  showGameModal.value = false
  if (editingDraftForPicker.value && session.value) {
    const targetDraft = editingDraftForPicker.value
    editingDraftForPicker.value = null
    try {
      const res = await api.updateSessionAIDraft(session.value.id, targetDraft.id, {
        game_id: g.id,
      })
      aiJob.value = res.job
      window.dispatchEvent(new CustomEvent('biliup-unconfirmed-updated'))
      showToast(`已将分段游戏更换为「${g.name}」`, 'success')
    } catch (e: any) {
      showToast(e.message || '更新分段游戏失败', 'warn')
    }
    return
  }
  selectedGame.value = g
}

const selectedGameQuickTags = computed<string[]>(() => {
  const raw = selectedGame.value?.quick_tags || selectedGame.value?.parent?.quick_tags || ''
  return raw
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean)
})

watch(
  () => selectedGame.value?.id,
  () => {
    if (segmentSubTag.value && !selectedGameQuickTags.value.includes(segmentSubTag.value)) {
      segmentSubTag.value = ''
    }
  }
)

// 嵌入式 B站播放器精确核对
const showEmbedPlayer = ref(false)
const embedBvid = ref('')
const embedAid = ref<number | undefined>(undefined)
const embedSourceLabel = ref('')
const embedPage = ref(1)
const embedCid = ref(0)
const embedLocalSec = ref(0)

const copiedTimeline = ref(false)
const TIMELINE_COLLAPSED_KEY = 'biliup_workbench_timeline_collapsed'
const timelineCollapsed = ref(localStorage.getItem(TIMELINE_COLLAPSED_KEY) === 'true')
async function toggleTimelineCollapsed() {
  const anchor = getEffectiveAnchor()
  timelineCollapsed.value = !timelineCollapsed.value
  localStorage.setItem(TIMELINE_COLLAPSED_KEY, String(timelineCollapsed.value))
  if (anchor) {
    pinnedZoomAnchor = anchor
    await alignViewportToTimestamp(anchor.streamTs, anchor.targetTopInViewport, {
      withFlash: false,
      preserveExactCursorTs: true,
    })
  }
}

// 提取当前视频中 ≥2 分钟的断播/重连空档（如中途网络断流或跨零点断播十几分钟），在总时间轴上显式标注
const timelineGaps = computed(() => {
  const tl = timeline.value
  if (!tl || !tl.parts || tl.parts.length < 2) return []
  const gaps: Array<{ key: string; start: number; duration: number; minutes: number }> = []
  for (let i = 1; i < tl.parts.length; i++) {
    const p = tl.parts[i]
    const gapSec = p.gap_before_sec || 0
    if (gapSec >= 120) {
      const gapStart = tl.offset_sec + p.start_offset - gapSec
      gaps.push({
        key: `gap-${p.cid}`,
        start: gapStart,
        duration: gapSec,
        minutes: Math.round(gapSec / 60),
      })
    }
  }
  return gaps
})

// 总时间轴起止范围（兼容负偏移与多源最大时长）
const streamAxisStart = computed(() => {
  const frames = timeline.value?.frames || []
  const minFrameTs = frames.length > 0 ? frames[0].stream_ts : 0
  return Math.min(0, minFrameTs)
})

const streamAxisEnd = computed(() => {
  const vEnd = (timeline.value?.offset_sec || 0) + (timeline.value?.total_duration || 1)
  const sMax = session.value?.max_duration || 0
  return Math.max(vEnd, sMax, streamAxisStart.value + 60)
})

const streamAxisSpan = computed(() => Math.max(1, streamAxisEnd.value - streamAxisStart.value))

function pctOnAxis(streamTs: number): number {
  return Math.max(0, Math.min(100, ((streamTs - streamAxisStart.value) / streamAxisSpan.value) * 100))
}

// 拉取单个视频源的雪碧图时间轴（优先读服务端 DB 缓存，空时自动降级到油猴本地直连并众包回写）
async function fetchSingleVideoTimelineShots(
  target: VideoItem,
  sessId: number,
  forceRefresh: boolean,
  isPrimary: boolean
): Promise<TimelineShotsPayload | null> {
  let shotPayload: TimelineShotsPayload | null = null
  try {
    shotPayload = await api.getVideoTimelineShots(target.bvid, { force: forceRefresh })
    if (shotPayload && shotPayload.frames && shotPayload.offset_sec !== (target.offset_sec || 0)) {
      const offset = target.offset_sec || 0
      for (const f of shotPayload.frames) {
        f.stream_ts = f.video_ts + offset
      }
      shotPayload.offset_sec = offset
    }
  } catch {
    shotPayload = null
  }

  // 若服务端未缓存该视频雪碧图（返回空帧数组或报错），经油猴本地直连 B 站拉取并众包回写服务端缓存
  if (!shotPayload || !shotPayload.frames || shotPayload.frames.length === 0) {
    const hasBridge = isBiliBridgeAvailable() || (isPrimary ? await waitForBiliBridge(1200) : false)
    if (isPrimary) bridgeAvailableNow.value = hasBridge
    if (hasBridge) {
      try {
        if (shotPayload && shotPayload.parts && shotPayload.parts.length > 0) {
          const localRes = await fetchLocalTimelineShotsForExistingVideo(shotPayload)
          if (isPrimary) shotFetchDiagnostics.value = localRes.diagnostics
          if (localRes.rawPartShots.length > 0) {
            void api
              .cacheVideoShots(target.bvid, localRes.rawPartShots)
              .then(() => {
                void api.invalidateTimelineCache(target.bvid)
              })
              .catch(() => {})
          }
          if (localRes.timeline.frames.length > 0) {
            shotPayload = localRes.timeline
            if (isPrimary) isLocalBridgeMode.value = true
          }
        } else {
          const info = siteInfo.value || (await api.getSiteInfo().catch(() => null))
          const bundle = await fetchLocalVideoWorkbench(target.bvid, info, { force: forceRefresh })
          if (isPrimary) shotFetchDiagnostics.value = bundle.diagnostics || null
          if (bundle.rawPartShots && bundle.rawPartShots.length > 0) {
            void api
              .cacheVideoShots(target.bvid, bundle.rawPartShots)
              .then(() => {
                void api.invalidateTimelineCache(target.bvid)
              })
              .catch(() => {})
          }
          const offset = target.offset_sec || 0
          if (offset !== 0) {
            for (const f of bundle.timeline.frames) {
              f.stream_ts = f.video_ts + offset
            }
          }
          bundle.timeline.session_id = sessId
          bundle.timeline.offset_sec = offset
          bundle.timeline.source_type = target.source_type
          if (bundle.timeline.frames.length > 0) {
            shotPayload = bundle.timeline
            if (isPrimary) {
              localVideoMeta.value = bundle.videoMeta
              isLocalBridgeMode.value = true
            }
          }
        }
      } catch (bridgeErr: any) {
        if (isPrimary) {
          const msg = String(bridgeErr?.message || bridgeErr || '油猴直连 B 站失败')
          shotFetchDiagnostics.value = {
            totalParts: shotPayload?.parts?.length || 0,
            okParts: 0,
            failedParts: shotPayload?.parts?.length || 1,
            rateLimited412: /\b412\b/.test(msg),
            lastError: msg,
          }
        }
      }
    }
  }
  return shotPayload
}

// 将同场次多段接续官方回放（如 16点场 + 17点场，或 19点场 + 23点场 + 02点场）无缝串联为一条贯通总时间轴
function composeMultiOfficialTimeline(
  primaryVideo: VideoItem,
  officialList: VideoItem[],
  payloadByBvid: Map<string, TimelineShotsPayload>
): TimelineShotsPayload | null {
  const entries = officialList
    .map((ov) => ({ video: ov, payload: payloadByBvid.get(ov.bvid) || null }))
    .filter((item) => item.payload !== null || (item.video.parts && item.video.parts.length > 0))
  if (entries.length < 2) return null

  const labels = officialSlotLabels.value
  let minOffset = Infinity
  let maxEnd = -Infinity
  for (const { video: ov, payload } of entries) {
    const off = ov.offset_sec || 0
    const dur = Math.max(ov.duration || 0, payload?.total_duration || 0)
    if (off < minOffset) minOffset = off
    if (off + dur > maxEnd) maxEnd = off + dur
  }
  if (!Number.isFinite(minOffset)) minOffset = 0
  if (!Number.isFinite(maxEnd) || maxEnd <= minOffset) maxEnd = minOffset + 1

  const allSheets: string[] = []
  const mergedParts: VideoPart[] = []
  const mergedFrames: UnifiedTimelineFrame[] = []
  const mergedSources: MergedTimelineSourceInfo[] = []
  const titleGamesSet = new Set<string>()
  let prevPartEndAbs: number | null = null

  for (const { video: ov, payload } of entries) {
    const off = ov.offset_sec || 0
    const slotLabel = labels.get(ov.bvid) || ov.bvid.slice(-4)
    for (const g of payload?.title_games || ov.title_games || []) {
      titleGamesSet.add(g)
    }

    const srcParts = (payload?.parts && payload.parts.length > 0 ? payload.parts : ov.parts || []).slice()
    srcParts.sort((a, b) => a.page - b.page)
    for (let pi = 0; pi < srcParts.length; pi++) {
      const p = srcParts[pi]
      const absStart = off + (p.start_offset || 0)
      const relStart = absStart - minOffset
      let gapBefore = p.gap_before_sec || 0
      if (pi === 0 && prevPartEndAbs !== null) {
        const crossGap = absStart - prevPartEndAbs
        if (crossGap >= 120) {
          gapBefore = Math.round(crossGap)
        }
      }
      mergedParts.push({
        ...p,
        start_offset: relStart,
        gap_before_sec: gapBefore,
        source_bvid: ov.bvid,
        source_aid: ov.aid,
        source_label: slotLabel,
      })
      const partEndAbs = absStart + (p.duration || 0)
      if (prevPartEndAbs === null || partEndAbs > prevPartEndAbs) {
        prevPartEndAbs = partEndAbs
      }
    }

    let framesCount = 0
    if (payload && payload.frames && payload.frames.length > 0) {
      const sheetBase = allSheets.length
      for (const sh of payload.sheets || []) {
        allSheets.push(sh)
      }
      for (const f of payload.frames) {
        const streamTs = f.video_ts + off
        mergedFrames.push({
          ...f,
          stream_ts: streamTs,
          video_ts: streamTs - minOffset,
          sheet_index: sheetBase + f.sheet_index,
          bvid: ov.bvid,
          aid: ov.aid,
          source_label: slotLabel,
        })
        framesCount++
      }
    }

    mergedSources.push({
      bvid: ov.bvid,
      aid: ov.aid,
      label: slotLabel,
      title: ov.title,
      offset_sec: off,
      duration: Math.max(ov.duration || 0, payload?.total_duration || 0),
      parts_count: srcParts.length,
      frames_count: framesCount,
    })
  }

  mergedFrames.sort((a, b) => a.stream_ts - b.stream_ts)
  for (let i = 0; i < mergedFrames.length; i++) {
    mergedFrames[i].global_index = i
  }

  return {
    bvid: primaryVideo.bvid,
    session_id: primaryVideo.session_id,
    source_type: 'official',
    variant: 'official',
    title_games: Array.from(titleGamesSet),
    owner_name: primaryVideo.owner_name,
    offset_sec: minOffset,
    total_duration: Math.max(1, Math.round(maxEnd - minOffset)),
    parts: mergedParts,
    sheets: allSheets,
    total_frames: mergedFrames.length,
    frames: mergedFrames,
    merged_sources: mergedSources,
  }
}

async function loadWorkspace(forceRefresh = false) {
  if (!bvid.value) return
  loadingTimeline.value = true
  loadError.value = ''
  hoveredCardIdx.value = null
  localVideoMeta.value = null
  isLocalBridgeMode.value = false
  shotFetchDiagnostics.value = null
  bridgeAvailableNow.value = isBiliBridgeAvailable()
  singleVideoTimeline.value = null
  compositeOfficialTimeline.value = null
  singleOfficialOnly.value = false
  markStart.value = null
  markEnd.value = null
  pickTarget.value = 'start'
  aiJob.value = null
  selectedItemKey.value = null
  hoveredItemKey.value = null
  focusOnlySelected.value = false
  anchorFlashFrameIdx.value = null
  viewportStreamTs.value = null
  pinnedZoomAnchor = null
  suppressScrollSyncUntil = 0

  try {
    try {
      const { video: v, session: sess } = await api.getVideoWithSession(bvid.value, { force: forceRefresh })
      video.value = v
      session.value = sess
      manualOffsetSec.value = v.offset_sec || 0

      // 拿到 session.id 后立即并行拉取全量人工切片（含重叠备选，以便始终提示存在多条记录）与自动分段
      const segPromise = api.getSessionSegments(sess.id, true).then((res) => {
        segments.value = res.segments || []
        if (res.my_pub_user_id) myPubUserId.value = res.my_pub_user_id
        return res
      })
      const aiDraftPromise = sess.id > 0 ? fetchSessionAIDrafts() : Promise.resolve()

      const siblingOfficials =
        v.source_type === 'official'
          ? (sess.videos || []).filter((sv) => sv.source_type === 'official')
          : []

      let shotPayload: TimelineShotsPayload | null = null
      let mergedPayload: TimelineShotsPayload | null = null

      if (siblingOfficials.length > 1) {
        // 多段官方回放合并的场次：并行拉取所有官方 BV 的雪碧图并无缝串联到同一条总时间轴
        const fetchedPairs = await Promise.all(
          siblingOfficials.map(async (ov) => {
            const p = await fetchSingleVideoTimelineShots(ov, sess.id, forceRefresh, ov.bvid === v.bvid)
            return [ov.bvid, p] as const
          })
        )
        const payloadMap = new Map<string, TimelineShotsPayload>()
        for (const [ovBvid, p] of fetchedPairs) {
          if (p) payloadMap.set(ovBvid, p)
        }
        shotPayload = payloadMap.get(v.bvid) || null
        mergedPayload = composeMultiOfficialTimeline(v, siblingOfficials, payloadMap)
      } else {
        shotPayload = await fetchSingleVideoTimelineShots(v, sess.id, forceRefresh, true)
      }

      await Promise.all([segPromise, aiDraftPromise])
      if (!shotPayload && !mergedPayload) {
        throw new Error('无法加载该视频的雪碧图时间轴（请安装并启用油猴助手后本地直连拉取）')
      }
      singleVideoTimeline.value = shotPayload || mergedPayload
      compositeOfficialTimeline.value = mergedPayload
      timeline.value = mergedPayload && !singleOfficialOnly.value ? mergedPayload : shotPayload || mergedPayload
    } catch (serverErr: any) {
      // 视频尚未入库（纯数据中心模式不预存未打标 BV）→ 经油猴伴侣脚本本地直连 B站拉取（IndexedDB 7天 LRU 缓存）！
      const hasBridge = isBiliBridgeAvailable() || (await waitForBiliBridge(1200))
      bridgeAvailableNow.value = hasBridge
      if (hasBridge) {
        const siteInfo = await api.getSiteInfo().catch(() => null)
        const bundle = await fetchLocalVideoWorkbench(bvid.value, siteInfo, { force: forceRefresh })
        shotFetchDiagnostics.value = bundle.diagnostics || null
        video.value = bundle.video
        session.value = bundle.session
        timeline.value = bundle.timeline
        localVideoMeta.value = bundle.videoMeta
        isLocalBridgeMode.value = true
        manualOffsetSec.value = 0
        const segRes = await api.getSegmentsByBVID(bvid.value).catch(() => null)
        segments.value = segRes?.segments || []
        if (segRes?.session_id) {
          session.value.id = segRes.session_id
          video.value.session_id = segRes.session_id
          await fetchSessionAIDrafts()
        }
      } else {
        throw new Error(
          `${serverErr?.message || '该视频尚未被收录'}。请安装「油猴伴侣脚本」后在本地直接拉取任意 B站回放并参与打标。`
        )
      }
    }

    // 如果同场有其他视频源（如主播官方回放），默认选另一个源作为双画面对齐参考基准
    const other = session.value?.videos?.find((x) => x.bvid !== video.value?.bvid)
    if (other) {
      refVideoBvid.value = other.bvid
    } else {
      refVideoBvid.value = ''
      refTimeline.value = null
    }
  } catch (e: any) {
    loadError.value = e.message || '加载场次时间轴失败'
  } finally {
    loadingTimeline.value = false
    if (pendingBridgeReload) {
      pendingBridgeReload = false
      bridgeAvailableNow.value = isBiliBridgeAvailable()
      if (video.value && (!timeline.value || timeline.value.frames.length === 0) && bridgeAvailableNow.value) {
        void loadWorkspace(false)
      }
    }
  }

  // 若从「帮认游戏」等页面携带 ?draft=<id>&t=<sec> 跳转而来，加载完毕自动选中该待确认片段并滚到对应雪碧帧
  await nextTick()
  const scroller = getActiveSpriteScroller()
  if (scroller) scroller.scrollTop = 0
  isSpritesScrolled.value = false
  await applyInitialRouteFocus()
  scheduleUpdateViewportCursor()
}

async function applyInitialRouteFocus() {
  const draftParam = typeof route.query.draft === 'string' ? route.query.draft.trim() : ''
  const tParam = typeof route.query.t === 'string' ? Number(route.query.t) : Number.NaN

  if (draftParam) {
    const matched = unifiedItems.value.find(
      (item) => item.key === `ai-${draftParam}` || item.draft?.id === draftParam
    )
    if (matched) {
      await selectTimelineItem(matched, { toggle: false, scrollSidebar: true, scrollSprites: true })
      showToast(
        `已定位到「${matched.game_name}」(${formatTimestamp(matched.start_time)} ~ ${formatTimestamp(matched.end_time)})`,
        'info'
      )
      return
    }
  }

  if (Number.isFinite(tParam) && tParam >= 0) {
    activeStreamTs.value = Math.round(tParam)
    await scrollToTimestampFrame(tParam)
  }
}

async function reloadSegments() {
  if (!session.value) return
  localFeedStore.markDirty()
  if (session.value.id > 0) {
    const res = await api.getSessionSegments(session.value.id, true)
    segments.value = res.segments || []
    if (res.my_pub_user_id) myPubUserId.value = res.my_pub_user_id
  } else if (video.value?.bvid) {
    const res = await api.getSegmentsByBVID(video.value.bvid)
    segments.value = res.segments || []
    if (res.session_id) session.value.id = res.session_id
  }
}

function getActiveSpriteScroller(): HTMLElement | null {
  const el = spriteScrollRef.value
  if (!el) return null
  const style = window.getComputedStyle(el)
  if ((style.overflowY === 'auto' || style.overflowY === 'scroll') && el.clientHeight > 0) {
    return el
  }
  return null
}

function getSpriteViewportBounds(): { top: number; bottom: number } {
  const scroller = getActiveSpriteScroller()
  if (scroller) {
    const rect = scroller.getBoundingClientRect()
    return { top: rect.top, bottom: rect.bottom }
  }
  const stickyBottom = quickMarkBarRef.value?.getBoundingClientRect().bottom ?? 180
  return { top: stickyBottom, bottom: window.innerHeight }
}

function getGridObservationAnchorY(): number {
  const { top, bottom } = getSpriteViewportBounds()
  const span = bottom - top
  if (span > 160) {
    return Math.min(bottom - 100, top + Math.min(110, span * 0.25))
  }
  return (top + bottom) / 2
}

function clampAnchorTop(top: number, bounds: { top: number; bottom: number }): number {
  const minTop = bounds.top + 8
  const maxTop = Math.max(minTop, bounds.bottom - 130)
  return Math.max(minTop, Math.min(maxTop, top))
}

function updateSpritesScrolledFlag() {
  const scroller = getActiveSpriteScroller()
  if (scroller) {
    isSpritesScrolled.value = scroller.scrollTop > 220
  } else {
    isSpritesScrolled.value = window.scrollY > 300
  }
}

function scrollSpritesToTop(smooth = true) {
  closePopoverImmediately()
  pinnedZoomAnchor = null
  const scroller = getActiveSpriteScroller()
  if (scroller) {
    scroller.scrollTo({ top: 0, behavior: smooth ? 'smooth' : ('instant' as ScrollBehavior) })
  } else {
    window.scrollTo({ top: 0, behavior: smooth ? 'smooth' : ('instant' as ScrollBehavior) })
  }
}

function captureViewportFrameAnchor(): { streamTs: number; targetTopInViewport: number } | null {
  const grid = thumbGridRef.value
  if (!grid) return null
  const bounds = getSpriteViewportBounds()
  const anchorY = getGridObservationAnchorY()

  let bestEl: HTMLElement | null = null
  let bestDist = Infinity
  let bestLeft = Infinity

  const children = grid.children
  for (let i = 0; i < children.length; i++) {
    const el = children[i] as HTMLElement
    const tsRaw = el.dataset.streamTs
    if (!tsRaw) continue
    const rect = el.getBoundingClientRect()
    if (rect.bottom <= bounds.top + 8 || rect.top >= bounds.bottom) continue
    const midY = (rect.top + rect.bottom) / 2
    const dist = Math.abs(midY - anchorY)
    // 同行卡片（垂直距离差在 16px 内）优先取最左一张作为锚点，阅读顺序最自然
    if (dist < bestDist - 16 || (Math.abs(dist - bestDist) <= 16 && rect.left < bestLeft)) {
      bestDist = dist
      bestLeft = rect.left
      bestEl = el
    }
  }
  if (!bestEl) return null
  const ts = Number(bestEl.dataset.streamTs)
  if (!Number.isFinite(ts)) return null
  const rect = bestEl.getBoundingClientRect()
  return { streamTs: ts, targetTopInViewport: clampAnchorTop(rect.top, bounds) }
}

function getEffectiveAnchor(explicit?: {
  streamTs: number
  targetTopInViewport?: number
}): { streamTs: number; targetTopInViewport: number } | null {
  const bounds = getSpriteViewportBounds()
  if (explicit) {
    return {
      streamTs: explicit.streamTs,
      targetTopInViewport:
        explicit.targetTopInViewport !== undefined
          ? clampAnchorTop(explicit.targetTopInViewport, bounds)
          : bounds.top + 16,
    }
  }
  // 连续展开/缩小/折叠轨道（中间没有手动滚动）时复用同一精确时间戳与视口高度，杜绝来回漂移
  if (pinnedZoomAnchor) {
    return { ...pinnedZoomAnchor }
  }
  // 优先对齐顶部时间轴当前指针所指帧在视口中的实际位置
  if (viewportStreamTs.value !== null) {
    const list = visibleCoarseFrames.value
    if (list.length > 0) {
      const nearest = list[findNearestFrameIndex(list, viewportStreamTs.value)]
      if (nearest) {
        const el = document.getElementById(`sprite-frame-${nearest.global_index}`)
        if (el) {
          const rect = el.getBoundingClientRect()
          if (rect.bottom > bounds.top + 8 && rect.top < bounds.bottom) {
            return {
              streamTs: viewportStreamTs.value,
              targetTopInViewport: clampAnchorTop(rect.top, bounds),
            }
          }
        }
      }
    }
  }
  return captureViewportFrameAnchor()
}

function flashAnchorFrame(globalIndex: number) {
  anchorFlashFrameIdx.value = globalIndex
  clearTimeout(anchorFlashTimer)
  anchorFlashTimer = window.setTimeout(() => {
    if (anchorFlashFrameIdx.value === globalIndex) {
      anchorFlashFrameIdx.value = null
    }
  }, 1400)
}

async function alignViewportToTimestamp(
  targetStreamTs: number,
  targetTopInViewport?: number,
  opts: { withFlash?: boolean; preserveExactCursorTs?: boolean; smooth?: boolean } = {}
) {
  const { withFlash = true, preserveExactCursorTs = false, smooth = false } = opts
  if (alignRaf) {
    cancelAnimationFrame(alignRaf)
    alignRaf = 0
  }
  await nextTick()
  const list = visibleCoarseFrames.value
  if (list.length === 0) return
  const idx = findNearestFrameIndex(list, targetStreamTs)
  const frame = list[idx]
  if (!frame) return
  const el = document.getElementById(`sprite-frame-${frame.global_index}`)
  if (!el) return

  const scrollByDelta = (delta: number, useSmooth: boolean) => {
    const scroller = getActiveSpriteScroller()
    const behavior = useSmooth ? 'smooth' : ('instant' as ScrollBehavior)
    if (scroller) {
      scroller.scrollTo({ top: Math.max(0, scroller.scrollTop + delta), behavior })
    } else {
      window.scrollTo({ top: Math.max(0, window.scrollY + delta), behavior })
    }
  }

  const applyAlignment = (useSmooth: boolean) => {
    const bounds = getSpriteViewportBounds()
    const desiredTop =
      targetTopInViewport !== undefined
        ? clampAnchorTop(targetTopInViewport, bounds)
        : bounds.top + 16
    const rect = el.getBoundingClientRect()
    const delta = rect.top - desiredTop
    suppressScrollSyncUntil = performance.now() + (useSmooth ? 520 : 280)
    if (Math.abs(delta) > 0.5) {
      scrollByDelta(delta, useSmooth)
    }
    viewportStreamTs.value = preserveExactCursorTs ? targetStreamTs : frame.stream_ts
  }

  applyAlignment(smooth)
  if (!smooth) {
    // 下一帧二次校准，消除吸顶栏高度变化或网格大批量重排后的残留位移
    alignRaf = window.requestAnimationFrame(() => {
      alignRaf = 0
      const latestEl = document.getElementById(`sprite-frame-${frame.global_index}`)
      if (!latestEl) return
      const bounds = getSpriteViewportBounds()
      const desiredTop =
        targetTopInViewport !== undefined
          ? clampAnchorTop(targetTopInViewport, bounds)
          : bounds.top + 16
      const rect = latestEl.getBoundingClientRect()
      const delta = rect.top - desiredTop
      if (Math.abs(delta) > 1) {
        suppressScrollSyncUntil = performance.now() + 240
        scrollByDelta(delta, false)
      }
      viewportStreamTs.value = preserveExactCursorTs ? targetStreamTs : frame.stream_ts
      updateSpritesScrolledFlag()
    })
  }

  if (withFlash) {
    flashAnchorFrame(frame.global_index)
  }
}

async function switchSampleInterval(newSec: number, explicitAnchorTs?: number, sourceEvent?: Event) {
  if (sampleIntervalSec.value === newSec && explicitAnchorTs === undefined) return
  closePopoverImmediately()

  // 从单张卡片点击放大镜展开细筛时，保留该卡片原本在视口中的垂直坐标（原地展开，不强行顶到最上）
  let explicitTop: number | undefined
  if (explicitAnchorTs !== undefined && sourceEvent?.currentTarget) {
    const cardEl = (sourceEvent.currentTarget as HTMLElement).closest('[data-stream-ts]') as HTMLElement | null
    if (cardEl) {
      explicitTop = cardEl.getBoundingClientRect().top
    }
  }

  const anchor = getEffectiveAnchor(
    explicitAnchorTs !== undefined
      ? { streamTs: explicitAnchorTs, targetTopInViewport: explicitTop }
      : undefined
  )
  if (anchor) {
    pinnedZoomAnchor = anchor
  }

  sampleIntervalSec.value = newSec
  if (anchor) {
    await alignViewportToTimestamp(anchor.streamTs, anchor.targetTopInViewport, {
      withFlash: true,
      preserveExactCursorTs: true,
    })
  }
}

async function toggleFocusOnlySelected() {
  closePopoverImmediately()
  const anchor = getEffectiveAnchor()
  const nextVal = !focusOnlySelected.value
  focusOnlySelected.value = nextVal
  if (nextVal && lockedItem.value) {
    const inside =
      anchor &&
      anchor.streamTs >= lockedItem.value.start_time - 180 &&
      anchor.streamTs <= lockedItem.value.end_time + 180
    const targetTs = inside && anchor ? anchor.streamTs : lockedItem.value.start_time
    if (inside && anchor) {
      pinnedZoomAnchor = anchor
    } else {
      pinnedZoomAnchor = null
    }
    await alignViewportToTimestamp(targetTs, inside ? anchor?.targetTopInViewport : undefined, {
      withFlash: true,
      preserveExactCursorTs: Boolean(inside),
    })
  } else if (anchor) {
    pinnedZoomAnchor = anchor
    await alignViewportToTimestamp(anchor.streamTs, anchor.targetTopInViewport, {
      withFlash: true,
      preserveExactCursorTs: true,
    })
  }
}

function scheduleUpdateViewportCursor() {
  if (viewportScrollRaf) return
  viewportScrollRaf = window.requestAnimationFrame(() => {
    viewportScrollRaf = 0
    if (performance.now() < suppressScrollSyncUntil) return
    const anchor = captureViewportFrameAnchor()
    viewportStreamTs.value = anchor ? anchor.streamTs : null
  })
}

function handleManualScrollIntent() {
  pinnedZoomAnchor = null
  suppressScrollSyncUntil = 0
}

function handleWindowScroll() {
  closePopoverImmediately()
  updateSpritesScrolledFlag()
  if (performance.now() < suppressScrollSyncUntil) return
  pinnedZoomAnchor = null
  scheduleUpdateViewportCursor()
}

function handleSpritePaneScroll() {
  closePopoverImmediately()
  updateSpritesScrolledFlag()
  if (performance.now() < suppressScrollSyncUntil) return
  pinnedZoomAnchor = null
  scheduleUpdateViewportCursor()
}

function handleWorkbenchBridgeReady() {
  bridgeAvailableNow.value = isBiliBridgeAvailable()
  if (loadingTimeline.value) {
    // 若首屏加载正在进行中（可能已错过油猴检测分支），记下标记在 finally 中补拉一次
    pendingBridgeReload = true
    return
  }
  if (video.value && (!timeline.value || timeline.value.frames.length === 0) && bridgeAvailableNow.value) {
    loadWorkspace()
  }
}

onMounted(() => {
  window.addEventListener('keydown', handleKeydown)
  window.addEventListener('click', handleDocumentClick)
  window.addEventListener('scroll', handleWindowScroll, { passive: true })
  window.addEventListener('wheel', handleManualScrollIntent, { passive: true })
  window.addEventListener('touchmove', handleManualScrollIntent, { passive: true })
  window.addEventListener('resize', handleWindowScroll, { passive: true })
  window.addEventListener('biliup:bridge-ready', handleWorkbenchBridgeReady)
  loadWorkspace()
  refreshAllSessions()
  api.getSiteInfo().then((info) => {
    siteInfo.value = info
    if (!info.pure_data_mode) {
      pollSyncStatusInWorkbench()
    }
  }).catch(() => {})
})

onUnmounted(() => {
  clearTimeout(aiPollTimer)
  clearTimeout(anchorFlashTimer)
  if (viewportScrollRaf) cancelAnimationFrame(viewportScrollRaf)
  if (alignRaf) cancelAnimationFrame(alignRaf)
  window.removeEventListener('keydown', handleKeydown)
  window.removeEventListener('click', handleDocumentClick)
  window.removeEventListener('scroll', handleWindowScroll)
  window.removeEventListener('wheel', handleManualScrollIntent)
  window.removeEventListener('touchmove', handleManualScrollIntent)
  window.removeEventListener('resize', handleWindowScroll)
  window.removeEventListener('biliup:bridge-ready', handleWorkbenchBridgeReady)
  clearTimeout(hoverTimer)
  clearTimeout(closePopoverTimer)
  clearTimeout(syncPollTimer)
})

watch(bvid, () => loadWorkspace(false))
watch(showAllVersions, reloadSegments)

// 当打开对齐面板或切换参考源时，按需加载参考源的全分P雪碧图以供双画面比对
watch([showAlignPanel, refVideoBvid], async ([open, refBv]) => {
  if (!open || !refBv || refBv === video.value?.bvid) return
  if (refTimeline.value?.bvid === refBv) return
  try {
    let data = await api.getVideoTimelineShots(refBv)
    if (data.frames.length === 0 && data.parts.length > 0 && isBiliBridgeAvailable()) {
      const localRes = await fetchLocalTimelineShotsForExistingVideo(data)
      if (localRes.rawPartShots.length > 0) {
        void api.cacheVideoShots(refBv, localRes.rawPartShots).catch(() => {})
      }
      if (localRes.timeline.frames.length > 0) {
        data = localRes.timeline
      }
    }
    refTimeline.value = data
    refFrameIdx.value = Math.min(10, Math.max(0, data.frames.length - 1))
    curAlignFrameIdx.value = Math.min(10, Math.max(0, (alignTimeline.value?.frames.length || 1) - 1))
  } catch {
    refTimeline.value = null
  }
})

// 二分查找最接近某场次秒数 (stream_ts) 的雪碧帧索引 —— O(log N) 丝滑零卡顿
function findNearestFrameIndex(frames: UnifiedTimelineFrame[], targetStreamTs: number): number {
  if (frames.length === 0) return 0
  let lo = 0
  let hi = frames.length - 1
  while (lo < hi) {
    const mid = (lo + hi) >> 1
    if (frames[mid].stream_ts < targetStreamTs) {
      lo = mid + 1
    } else {
      hi = mid
    }
  }
  if (lo > 0 && Math.abs(frames[lo - 1].stream_ts - targetStreamTs) < Math.abs(frames[lo].stream_ts - targetStreamTs)) {
    return lo - 1
  }
  return lo
}

// 鼠标在一体式总时间轴上移动时，实时计算指针处的精细胶片窗口（前后共 7 帧）
function handleTimelineMouseMove(e: MouseEvent) {
  const el = timelineBarRef.value
  const frames = timeline.value?.frames || []
  if (!el || frames.length === 0) return
  const rect = el.getBoundingClientRect()
  const pct = Math.max(0, Math.min(1, (e.clientX - rect.left) / rect.width))
  barHoverPct.value = pct
  const hoverStreamTs = streamAxisStart.value + pct * streamAxisSpan.value
  activeStreamTs.value = Math.round(hoverStreamTs)
  barHoverCenterIdx.value = findNearestFrameIndex(frames, hoverStreamTs)
  isHoveringBar.value = true
}

const barHoverFilmstrip = computed<UnifiedTimelineFrame[]>(() => {
  const frames = timeline.value?.frames || []
  if (frames.length === 0) return []
  const center = barHoverCenterIdx.value
  const start = Math.max(0, Math.min(frames.length - 7, center - 3))
  const end = Math.min(frames.length, start + 7)
  return frames.slice(start, end)
})

const barHoverMainFrame = computed<UnifiedTimelineFrame | null>(() => {
  const frames = timeline.value?.frames || []
  return frames[barHoverCenterIdx.value] || null
})

function handleTimelineClick() {
  if (!barHoverMainFrame.value) return
  selectStreamTimestamp(barHoverMainFrame.value.stream_ts)
}

// 全景粗筛网格（跨全部分P与多段官方回放连续采样，并在每个分P首帧打上分P路标）
const coarseFrames = computed<UnifiedTimelineFrame[]>(() => {
  const all = timeline.value?.frames || []
  if (all.length === 0) return []
  if (sampleIntervalSec.value <= 0) return all

  const out: UnifiedTimelineFrame[] = []
  let lastKeptStreamTs = -Infinity
  let lastPartKey = ''

  for (let i = 0; i < all.length; i++) {
    const f = all[i]
    const partKey = `${f.bvid || ''}:${f.page}`
    const isNewPartFirst = partKey !== lastPartKey
    const isLast = i === all.length - 1
    if (isNewPartFirst || isLast || f.stream_ts - lastKeptStreamTs >= sampleIntervalSec.value) {
      out.push(f)
      lastKeptStreamTs = f.stream_ts
      lastPartKey = partKey
    }
  }
  return out
})

// 当启用「仅看选中片段 ±3m」聚焦过滤时，只展示该片段前后 180s 范围内的雪碧图，方便核对边界切点
const visibleCoarseFrames = computed<UnifiedTimelineFrame[]>(() => {
  const base = coarseFrames.value
  if (!focusOnlySelected.value || !lockedItem.value) return base
  const padSec = 180
  const lo = lockedItem.value.start_time - padSec
  const hi = lockedItem.value.end_time + padSec
  const filtered = base.filter((f) => f.stream_ts >= lo && f.stream_ts <= hi)
  return filtered.length > 0 ? filtered : base
})

// 计算当前焦点片段在 visibleCoarseFrames 中的首/尾帧索引，确保即使短片段也能精确高亮段首与段尾帧
const focusFrameBounds = computed<{ startIdx: number; endIdx: number; color: string; name: string } | null>(() => {
  const item = focusedItem.value
  const list = visibleCoarseFrames.value
  if (!item || list.length === 0) return null
  const startIdx = findNearestFrameIndex(list, item.start_time)
  const endIdx = Math.max(startIdx, findNearestFrameIndex(list, item.end_time))
  return {
    startIdx,
    endIdx,
    color: item.game_color,
    name: item.game_name,
  }
})

function isFrameInFocusedRange(idx: number): boolean {
  const b = focusFrameBounds.value
  if (!b) return false
  return idx >= b.startIdx && idx <= b.endIdx
}

async function scrollToTimestampFrame(targetStreamTs: number) {
  pinnedZoomAnchor = null
  const bounds = getSpriteViewportBounds()
  const preferredTop = bounds.top + Math.max(16, Math.min(100, (bounds.bottom - bounds.top) * 0.18))
  await alignViewportToTimestamp(targetStreamTs, preferredTop, {
    withFlash: false,
    preserveExactCursorTs: false,
    smooth: true,
  })
}

async function selectTimelineItem(
  item: UnifiedTimelineItem,
  opts: { toggle?: boolean; scrollSprites?: boolean; scrollSidebar?: boolean; targetEnd?: boolean } = {}
) {
  const { toggle = true, scrollSprites = true, scrollSidebar = false, targetEnd = false } = opts
  if (toggle && selectedItemKey.value === item.key && !targetEnd) {
    selectedItemKey.value = null
    focusOnlySelected.value = false
    return
  }
  selectedItemKey.value = item.key
  if (scrollSidebar) {
    await nextTick()
    const cardEl = document.getElementById(`sidebar-item-${item.key}`)
    if (cardEl) cardEl.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
  }
  if (scrollSprites) {
    await scrollToTimestampFrame(targetEnd ? item.end_time : item.start_time)
  }
}

function clearFocusedItem() {
  selectedItemKey.value = null
  hoveredItemKey.value = null
  focusOnlySelected.value = false
}

// 当鼠标悬停在某张粗筛缩略图上时，自动取出它前后相邻的 9 张原始精细帧（每 ~6 秒一帧）
function getFineNeighborhood(globalIdx: number): UnifiedTimelineFrame[] {
  const all = timeline.value?.frames || []
  if (all.length === 0) return []
  const start = Math.max(0, Math.min(all.length - 9, globalIdx - 4))
  const end = Math.min(all.length, start + 9)
  return all.slice(start, end)
}

function computePopoverPosition(cardEl: HTMLElement) {
  const rect = cardEl.getBoundingClientRect()
  const margin = 12
  const vw = window.innerWidth
  const vh = window.innerHeight
  const width = Math.min(420, vw - margin * 2)
  const estHeight = 290

  // 水平定位：优先相对当前卡片居中，再智能约束在缩略图网格与视口安全边距内，避免最左/最右列被截断
  let minLeft = margin
  let maxLeft = vw - width - margin
  const gridRect = thumbGridRef.value?.getBoundingClientRect()
  if (gridRect && gridRect.width >= width) {
    const gridMin = Math.max(margin, gridRect.left)
    const gridMax = Math.min(maxLeft, gridRect.right - width)
    if (gridMin <= gridMax) {
      minLeft = gridMin
      maxLeft = gridMax
    }
  }
  let left = rect.left + rect.width / 2 - width / 2
  left = Math.max(minLeft, Math.min(maxLeft, left))

  // 垂直定位：默认在卡片下方展开；若视口底部空间不足且上方空间更充裕，则自动向上翻转
  const spaceBelow = vh - rect.bottom - margin
  const spaceAbove = rect.top - margin
  const style: Record<string, string> = {
    left: `${Math.round(left)}px`,
    width: `${Math.round(width)}px`,
  }
  if (spaceBelow < estHeight && spaceAbove > spaceBelow) {
    style.bottom = `${Math.round(vh - rect.top + 6)}px`
    style.maxHeight = `${Math.max(180, Math.round(spaceAbove - 6))}px`
  } else {
    style.top = `${Math.round(rect.bottom + 6)}px`
    style.maxHeight = `${Math.max(180, Math.round(spaceBelow - 6))}px`
  }
  popoverStyle.value = style
}

function onCardMouseEnter(globalIdx: number, e: MouseEvent) {
  clearTimeout(closePopoverTimer)
  clearTimeout(hoverTimer)
  const cardEl = e.currentTarget as HTMLElement | null
  hoverTimer = window.setTimeout(() => {
    if (cardEl) computePopoverPosition(cardEl)
    hoveredCardIdx.value = globalIdx
  }, 140)
}

function cancelClosePopover() {
  clearTimeout(closePopoverTimer)
}

function scheduleClosePopover() {
  clearTimeout(hoverTimer)
  clearTimeout(closePopoverTimer)
  closePopoverTimer = window.setTimeout(() => {
    hoveredCardIdx.value = null
  }, 160)
}

function closePopoverImmediately() {
  clearTimeout(hoverTimer)
  clearTimeout(closePopoverTimer)
  hoveredCardIdx.value = null
}

function setExplicitStart(streamTs: number) {
  const ts = Math.round(streamTs)
  activeStreamTs.value = ts
  markStart.value = ts
  if (markEnd.value !== null && markEnd.value <= ts) {
    markEnd.value = null
  }
  pickTarget.value = 'end'
  showToast(`已设起点 ${formatTimestamp(ts)} → 现在请点选【终点】画面`, 'info')
}

function setExplicitEnd(streamTs: number) {
  const ts = Math.round(streamTs)
  activeStreamTs.value = ts
  if (markStart.value === null) {
    // 如果还没设起点就直接设终点，自动将起点设为上一段结尾或本场开头
    const lastEffectiveEnd =
      effectiveTimelineItems.value.length > 0
        ? effectiveTimelineItems.value[effectiveTimelineItems.value.length - 1].end_time
        : Math.max(0, Math.round(timeline.value?.offset_sec || 0))
    markStart.value = ts > lastEffectiveEnd ? Math.round(lastEffectiveEnd) : 0
  }
  if (ts < markStart.value) {
    // 若点的终点比起点还早，智能交换起终点，不让用户卡死！
    markEnd.value = markStart.value
    markStart.value = ts
  } else if (ts === markStart.value) {
    showToast('终点需要晚于起点时间，请点选更靠后的画面', 'warn')
    return
  } else {
    markEnd.value = ts
  }
  if (!selectedGame.value) {
    showToast(`区间 ${formatTimestamp(markStart.value)} ~ ${formatTimestamp(markEnd.value)} 已就绪 → 请选择游戏并提交`, 'success')
  } else {
    showToast(`区间 ${formatTimestamp(markStart.value)} ~ ${formatTimestamp(markEnd.value)} 已就绪 → 点击【提交此片段】即可`, 'success')
  }
}

function selectStreamTimestamp(streamTs: number) {
  if (pickTarget.value === 'start') {
    setExplicitStart(streamTs)
  } else {
    setExplicitEnd(streamTs)
    // 选完终点后若再次直接点图，允许随时改终点；若想重选起点可点起点框或重置
  }
}

function clearDraftSelection() {
  markStart.value = null
  markEnd.value = null
  editingSegmentUuid.value = null
  pickTarget.value = 'start'
}

function handleKeydown(e: KeyboardEvent) {
  const tag = (e.target as HTMLElement)?.tagName
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return
  if (e.key === 'i' || e.key === 'I') {
    setExplicitStart(activeStreamTs.value)
  } else if (e.key === 'o' || e.key === 'O') {
    setExplicitEnd(activeStreamTs.value)
  } else if (e.key === 'Escape') {
    if (hasOpenTopPanel.value) {
      closeTopPanels()
    } else if (markStart.value !== null || markEnd.value !== null) {
      clearDraftSelection()
    } else if (selectedItemKey.value) {
      clearFocusedItem()
    }
  }
}

function adjustTime(which: 'start' | 'end', delta: number) {
  if (which === 'start' && markStart.value !== null) {
    markStart.value = Math.max(0, markStart.value + delta)
  }
  if (which === 'end' && markEnd.value !== null) {
    markEnd.value = Math.max(0, markEnd.value + delta)
  }
}

function setStartFromBeginningOrLastSeg() {
  if (effectiveTimelineItems.value.length > 0) {
    const lastEnd = effectiveTimelineItems.value[effectiveTimelineItems.value.length - 1].end_time
    setExplicitStart(lastEnd)
  } else {
    setExplicitStart(Math.max(0, timeline.value?.offset_sec || 0))
  }
}

function setEndToStreamEnd() {
  if (!timeline.value) return
  setExplicitEnd(timeline.value.offset_sec + timeline.value.total_duration)
}

function findActiveItemAt(streamTs: number): UnifiedTimelineItem | undefined {
  return effectiveTimelineItems.value.find((s) => streamTs >= s.start_time && streamTs <= s.end_time)
}

function isInDraftSelection(streamTs: number): boolean {
  if (markStart.value === null) return false
  if (markEnd.value === null) return Math.abs(streamTs - markStart.value) < 3
  return streamTs >= markStart.value && streamTs <= markEnd.value
}

// 将场次时间 (T_stream) 反向映射为当前视频（或串联模式下精确命中的那段官方 BV）的「P几 + 分P内秒数」，用于展示、跳转和导出评论区指路轴
function mapStreamTsToCurrentVideo(streamTs: number): {
  bvid: string
  aid?: number
  sourceLabel?: string
  page: number
  cid: number
  localSec: number
  inRange: boolean
} {
  const tl = timeline.value
  const fallbackBvid = video.value?.bvid || ''
  const fallbackAid = video.value?.aid
  if (!tl || !tl.parts.length) {
    return { bvid: fallbackBvid, aid: fallbackAid, page: 1, cid: 0, localSec: 0, inRange: false }
  }
  const videoTs = streamTs - tl.offset_sec
  if (videoTs < -2 || videoTs > tl.total_duration + 2) {
    return { bvid: fallbackBvid, aid: fallbackAid, page: 1, cid: tl.parts[0].cid, localSec: 0, inRange: false }
  }

  // 1) 优先精确匹配落在某分P有效时长区间内的归属段
  for (let i = 0; i < tl.parts.length; i++) {
    const p = tl.parts[i]
    if (videoTs >= p.start_offset - 2 && videoTs <= p.start_offset + p.duration + 2) {
      const localSec = Math.max(0, Math.min(Math.max(0, p.duration - 1), Math.floor(videoTs - p.start_offset)))
      return {
        bvid: p.source_bvid || fallbackBvid,
        aid: p.source_aid ?? fallbackAid,
        sourceLabel: p.source_label,
        page: p.page,
        cid: p.cid,
        localSec,
        inRange: true,
      }
    }
  }

  // 2) 若落在断播空档中，取紧随其后最近的一 P（仅允许向后吸附 <= 120s 的小断流，避免跨 5 小时午休误判）
  const clamped = Math.max(0, Math.min(tl.total_duration, videoTs))
  for (let i = 0; i < tl.parts.length; i++) {
    const p = tl.parts[i]
    if (clamped < p.start_offset + p.duration || i === tl.parts.length - 1) {
      const gapAhead = p.start_offset - clamped
      if (isCompositeOfficial.value && gapAhead > 120) {
        return { bvid: fallbackBvid, aid: fallbackAid, page: p.page, cid: p.cid, localSec: 0, inRange: false }
      }
      return {
        bvid: p.source_bvid || fallbackBvid,
        aid: p.source_aid ?? fallbackAid,
        sourceLabel: p.source_label,
        page: p.page,
        cid: p.cid,
        localSec: Math.max(0, Math.floor(clamped - p.start_offset)),
        inRange: true,
      }
    }
  }
  return { bvid: fallbackBvid, aid: fallbackAid, page: 1, cid: tl.parts[0].cid, localSec: 0, inRange: false }
}

function previewFrameInPlayer(f: UnifiedTimelineFrame) {
  embedBvid.value = f.bvid || video.value?.bvid || ''
  embedAid.value = f.aid ?? video.value?.aid
  embedSourceLabel.value = f.source_label || ''
  embedPage.value = f.page
  embedCid.value = f.cid
  embedLocalSec.value = f.local_ts
  showEmbedPlayer.value = true
  scrollSpritesToTop(true)
}

function scrollToPart(part: VideoPart) {
  if (timeline.value) {
    void scrollToTimestampFrame(timeline.value.offset_sec + part.start_offset)
    return
  }
  const el = document.getElementById(`part-anchor-${part.source_bvid || ''}-${part.page}`)
  if (el) el.scrollIntoView({ behavior: 'smooth', block: 'center' })
}

async function submitSegment() {
  if (!video.value || !session.value) return
  if (markStart.value === null || markEnd.value === null || markEnd.value <= markStart.value) {
    alert('请先在总时间轴或缩略图上点击选择起点和终点')
    return
  }
  if (!selectedGame.value) {
    showGameModal.value = true
    return
  }

  submitting.value = true
  try {
    const mappedStart = mapStreamTsToCurrentVideo(markStart.value)
    const created = await api.createSegment({
      session_id: session.value.id > 0 ? session.value.id : undefined,
      bvid: (mappedStart.inRange && mappedStart.bvid) || video.value.bvid,
      start_time: markStart.value,
      end_time: markEnd.value,
      game_id: selectedGame.value.id,
      sub_tag: segmentSubTag.value.trim() || undefined,
      note: segmentNote.value.trim(),
      nickname: getNickname(),
      replace_uuid: editingSegmentUuid.value || undefined,
      video_meta: localVideoMeta.value || undefined,
    })
    if (created.session_id && session.value.id <= 0) {
      session.value.id = created.session_id
      video.value.session_id = created.session_id
    }
    recordRecentGame(selectedGame.value)
    const prevEnd = markEnd.value
    const gameName = selectedGame.value.name
    const tagPart = segmentSubTag.value.trim() ? ` #${segmentSubTag.value.trim()}` : ''
    const wasInPlace = Boolean(created.updated_in_place)
    editingSegmentUuid.value = null
    markStart.value = prevEnd
    markEnd.value = null
    pickTarget.value = 'end'
    segmentNote.value = ''
    await reloadSegments()
    if (session.value.id > 0) {
      fetchSessionAIDrafts()
    }
    refreshAllSessions()
    window.dispatchEvent(new CustomEvent('biliup-unconfirmed-updated'))
    const latestRec = segments.value.find((s) => s.uuid === created.uuid)
    if (wasInPlace) {
      showToast(`✓ 已原地更新你提交的「${gameName}${tagPart}」片段！`, 'success')
    } else if (latestRec && !latestRec.adopted) {
      showAllVersions.value = true
      showToast(
        `已提交「${gameName}${tagPart}」为重叠备选记录（本区间已存在多条记录，已自动展开供投票对比或反馈给管理员）`,
        'warn'
      )
    } else {
      showToast(`✓ 已提交「${gameName}${tagPart}」！下一段起点已自动衔接在 ${formatTimestamp(prevEnd)}，继续点选下一段终点即可`, 'success')
    }
  } catch (e: any) {
    alert(e.message || '提交失败')
  } finally {
    submitting.value = false
  }
}

async function handleVote(seg: SegmentItem, dir: 1 | -1) {
  try {
    await api.voteSegment(seg.uuid, dir)
    await reloadSegments()
  } catch (e: any) {
    alert(e.message || '投票失败')
  }
}

// 在当前场次内直接粘贴添加另一个同场录播/官方回放源
async function handleAddSiblingSource() {
  if (!newSourceInput.value.trim() || !session.value) return
  addingSource.value = true
  try {
    const imported = await api.importVideo({
      input: newSourceInput.value.trim(),
      source_type: newSourceType.value || undefined,
      session_id: session.value.id,
    })
    newSourceInput.value = ''
    showAddSourceBox.value = false
    router.push(`/workbench/${imported.bvid}`)
    showAlignPanel.value = true
  } catch (e: any) {
    alert(e.message || '导入同场视频失败')
  } finally {
    addingSource.value = false
  }
}

// 双画面锚点一键计算并保存偏移：T_stream(基准帧) = T_video(当前帧) + OffsetSec => OffsetSec = refFrame.stream_ts - curFrame.video_ts
const dualAnchorComputedOffset = computed(() => {
  const refF = refTimeline.value?.frames[refFrameIdx.value]
  const curF = alignTimeline.value?.frames[curAlignFrameIdx.value]
  if (!refF || !curF) return 0
  return Math.round(refF.stream_ts - curF.video_ts)
})

async function applyDualAnchorSync() {
  manualOffsetSec.value = dualAnchorComputedOffset.value
  await saveAlignment({})
}

async function saveAlignment(extra: {
  source_type?: 'official' | 'third_party'
  target_session_id?: number
  split_new_session?: boolean
}) {
  if (!video.value) return
  savingAlign.value = true
  try {
    await api.alignVideo(video.value.bvid, {
      offset_sec: manualOffsetSec.value,
      ...extra,
    })
    await loadWorkspace(true)
  } catch (e: any) {
    alert(e.message || '保存对齐设置失败')
  } finally {
    savingAlign.value = false
  }
}

// 导出适配当前正在查看的视频源（多段官方串联时按 BV 分段输出，单源自动扣减 OffsetSec 并换算为 P1..PN）的 B站评论区指路轴
function copyCurrentVideoCommentTimeline() {
  if (effectiveTimelineItems.value.length === 0 || !timeline.value) return
  if (isCompositeOfficial.value && timeline.value.merged_sources) {
    const groups = new Map<string, { label: string; bvid: string; lines: string[]; multiP: boolean }>()
    for (const src of timeline.value.merged_sources) {
      groups.set(src.bvid, { label: src.label, bvid: src.bvid, lines: [], multiP: src.parts_count > 1 })
    }
    for (const s of effectiveTimelineItems.value) {
      const mapped = mapStreamTsToCurrentVideo(s.start_time)
      if (!mapped.inRange) continue
      const grp = groups.get(mapped.bvid)
      if (!grp) continue
      const gName = s.parent_name ? `${s.parent_name} · ${s.game_name}` : s.game_name
      const subTagStr = s.sub_tag ? ` [${s.sub_tag}]` : ''
      const noteStr = s.note && s.origin === 'human' ? ` (${s.note})` : ''
      const prefix = grp.multiP ? `P${mapped.page} ${formatTimestamp(mapped.localSec)}` : formatTimestamp(mapped.localSec)
      grp.lines.push(`${prefix} ${gName}${subTagStr}${noteStr}`)
    }
    const blocks: string[] = []
    for (const grp of groups.values()) {
      if (grp.lines.length === 0) continue
      blocks.push(`【官方回放 · ${grp.label} (${grp.bvid})】\n${grp.lines.join('\n')}`)
    }
    if (blocks.length === 0) return
    navigator.clipboard.writeText(blocks.join('\n\n'))
    copiedTimeline.value = true
    setTimeout(() => {
      copiedTimeline.value = false
    }, 1800)
    return
  }

  const multiP = timeline.value.parts.length > 1
  const lines: string[] = []
  for (const s of effectiveTimelineItems.value) {
    const mapped = mapStreamTsToCurrentVideo(s.start_time)
    if (!mapped.inRange) continue
    const gName = s.parent_name ? `${s.parent_name} · ${s.game_name}` : s.game_name
    const subTagStr = s.sub_tag ? ` [${s.sub_tag}]` : ''
    const noteStr = s.note && s.origin === 'human' ? ` (${s.note})` : ''
    const prefix = multiP ? `P${mapped.page} ${formatTimestamp(mapped.localSec)}` : formatTimestamp(mapped.localSec)
    lines.push(`${prefix} ${gName}${subTagStr}${noteStr}`)
  }
  const srcLabel =
    video.value?.source_type === 'official' ? '官方回放' : `录播(${video.value?.owner_name})`
  const text = `【本场直播指路时间轴 · 适配${srcLabel}】\n${lines.join('\n')}`
  navigator.clipboard.writeText(text)
  copiedTimeline.value = true
  setTimeout(() => {
    copiedTimeline.value = false
  }, 1800)
}
</script>

<template>
  <div
    class="w-full max-w-[1640px] mx-auto flex flex-col xl:flex-1 xl:min-h-0 xl:overflow-hidden"
    :class="layoutPrefs.outerSpacing === 'compact' ? 'px-3 py-1.5 gap-1.5' : 'px-4 py-3 gap-2.5'"
  >
    <!-- 1. 顶部固定单行栏：场次切换 + 当前标题（自动省略） + 多源下拉切换 + 布局设置 + 工具按钮 -->
    <div
      class="relative z-40 shrink-0 rounded-2xl bg-slate-900/95 border border-slate-800 px-3"
      :class="layoutPrefs.outerSpacing === 'compact' ? 'py-1.5' : 'py-2'"
    >
      <div class="flex items-center justify-between gap-2 min-w-0 flex-nowrap">
        <!-- 左侧：切换场次 + 日期/标题（超出自动省略） -->
        <div class="flex items-center gap-2 min-w-0 flex-1 overflow-hidden">
          <button
            @click="toggleSessionDrawer"
            class="px-2.5 py-1.5 rounded-xl border text-xs font-semibold inline-flex items-center gap-1.5 transition cursor-pointer shrink-0 whitespace-nowrap"
            :class="
              showSessionDrawer
                ? 'bg-sky-600 border-sky-500 text-white'
                : 'bg-slate-950 border-slate-700 text-slate-100 hover:border-sky-500'
            "
          >
            <ListVideo class="w-3.5 h-3.5 text-sky-400" :class="showSessionDrawer ? 'text-white' : ''" />
            <span>切换场次</span>
            <span class="px-1.5 py-0.2 rounded bg-slate-800/90 text-[11px] font-mono text-sky-300">
              {{ currentSessionIndex >= 0 ? `${currentSessionIndex + 1}/${allSessions.length}` : `${allSessions.length}` }}
            </span>
            <ChevronDown
              class="w-3.5 h-3.5 transition-transform"
              :class="showSessionDrawer ? 'rotate-180' : ''"
            />
          </button>

          <template v-if="video && session">
            <span class="px-2 py-0.5 rounded-md bg-sky-500/15 text-sky-300 text-xs font-mono font-semibold border border-sky-500/30 shrink-0 whitespace-nowrap">
              {{ session.stream_date }}
            </span>
            <span
              v-if="!session.has_official && session.has_third_party"
              class="hidden lg:inline-flex px-1.5 py-0.5 rounded-md bg-amber-500/15 text-amber-300 text-[11px] border border-amber-500/30 shrink-0 whitespace-nowrap"
            >
              仅第三方
            </span>
            <h1
              class="text-sm font-semibold text-slate-100 truncate min-w-0 flex-1"
              :title="video.title"
            >
              {{ video.title }}
            </h1>
          </template>
        </div>

        <!-- 右侧：多源下拉选择器 + 工具按钮 -->
        <div class="flex items-center gap-1.5 shrink-0">
          <!-- 多源下拉选择器 -->
          <div
            v-if="video && session && session.videos && session.videos.length > 0"
            ref="sourceDropdownRef"
            class="relative"
          >
            <button
              @click.stop="toggleSourceDropdown"
              class="px-2.5 py-1.5 rounded-lg border text-xs font-medium inline-flex items-center gap-1.5 transition cursor-pointer whitespace-nowrap"
              :class="
                showSourceDropdown
                  ? 'bg-sky-500/20 border-sky-500 text-white'
                  : 'bg-slate-950 border-slate-700 hover:border-sky-500 text-slate-100'
              "
              :title="`当前源：${video.title}（共 ${session.videos.length} 个源）`"
            >
              <span
                class="w-1.5 h-1.5 rounded-full shrink-0"
                :class="video.source_type === 'official' ? 'bg-emerald-400' : video.variant === 'clean' ? 'bg-cyan-400' : 'bg-amber-400'"
              />
              <span class="max-w-[128px] truncate">
                {{
                  isCompositeOfficial
                    ? `官方串联 (${timeline?.merged_sources?.length}场)`
                    : formatSourceShortName(video)
                }}
              </span>
              <span
                v-if="video.source_type !== 'official'"
                class="text-[10px] px-1 py-0 rounded border leading-tight"
                :class="
                  video.variant === 'clean'
                    ? 'border-cyan-500/40 text-cyan-300 bg-cyan-500/10'
                    : 'border-amber-500/40 text-amber-300 bg-amber-500/10'
                "
              >
                {{ video.variant === 'clean' ? '纯净' : '弹幕' }}
              </span>
              <span class="font-mono text-[11px] text-slate-400">
                {{ isCompositeOfficial ? timeline?.parts.length || 1 : video.parts_count || video.parts?.length || timeline?.parts.length || 1 }}P
              </span>
              <span
                v-if="session.videos.length > 1"
                class="px-1 rounded bg-slate-800 text-[10px] font-mono text-sky-300"
              >
                {{ session.videos.length }}源
              </span>
              <ChevronDown
                class="w-3.5 h-3.5 text-slate-400 transition-transform"
                :class="showSourceDropdown ? 'rotate-180 text-sky-300' : ''"
              />
            </button>

            <div
              v-if="showSourceDropdown"
              class="absolute right-0 top-full mt-1.5 z-50 w-76 max-h-80 overflow-y-auto rounded-xl bg-slate-900/98 backdrop-blur-md border border-slate-700 shadow-2xl p-1.5 space-y-1"
            >
              <div
                v-if="officialVideos.length > 1 && video.source_type === 'official'"
                class="px-2.5 py-1.5 rounded-lg bg-emerald-950/50 border border-emerald-500/30 flex items-center justify-between gap-2 text-[11px]"
              >
                <span class="text-emerald-200 truncate">
                  {{ singleOfficialOnly ? '当前仅看单个官方 BV' : `已自动串联全部 ${officialVideos.length} 场官方回放` }}
                </span>
                <button
                  @click.stop="toggleSingleOfficialOnly(); showSourceDropdown = false"
                  class="px-1.5 py-0.5 rounded bg-emerald-500/20 hover:bg-emerald-500/35 text-emerald-200 font-medium shrink-0 cursor-pointer"
                >
                  {{ singleOfficialOnly ? '恢复串联' : '仅看单场' }}
                </button>
              </div>
              <button
                v-for="sv in session.videos"
                :key="sv.bvid"
                @click="switchVideoSource(sv)"
                class="w-full text-left px-2.5 py-2 rounded-lg border transition cursor-pointer flex items-center justify-between gap-2"
                :class="
                  sv.bvid === video.bvid
                    ? 'bg-sky-500/20 border-sky-500/70 text-white'
                    : 'bg-slate-950/70 border-slate-800/80 hover:border-slate-600 text-slate-200'
                "
                :title="sv.title"
              >
                <div class="min-w-0 flex-1 space-y-0.5">
                  <div class="flex items-center gap-1.5 min-w-0">
                    <span
                      class="w-1.5 h-1.5 rounded-full shrink-0"
                      :class="sv.source_type === 'official' ? 'bg-emerald-400' : sv.variant === 'clean' ? 'bg-cyan-400' : 'bg-amber-400'"
                    />
                    <span class="text-xs font-medium truncate">{{ formatSourceShortName(sv) }}</span>
                    <span
                      v-if="sv.source_type !== 'official'"
                      class="text-[10px] px-1 py-0 rounded border shrink-0"
                      :class="
                        sv.variant === 'clean'
                          ? 'border-cyan-500/40 text-cyan-300 bg-cyan-500/10'
                          : 'border-amber-500/40 text-amber-300 bg-amber-500/10'
                      "
                    >
                      {{ sv.variant === 'clean' ? '纯净' : '弹幕' }}
                    </span>
                    <span class="font-mono text-[11px] text-slate-400 shrink-0">
                      {{ sv.parts_count || sv.parts?.length || 1 }}P
                    </span>
                    <span v-if="sv.offset_sec !== 0" class="text-[10px] font-mono text-sky-300 shrink-0">
                      {{ sv.offset_sec > 0 ? `+${sv.offset_sec}s` : `${sv.offset_sec}s` }}
                    </span>
                  </div>
                  <div class="text-[11px] text-slate-400 truncate">{{ sv.title }}</div>
                </div>
                <Check v-if="sv.bvid === video.bvid" class="w-3.5 h-3.5 text-sky-400 shrink-0" />
              </button>
            </div>
          </div>

          <button
            v-if="isAdminMode"
            @click="triggerAIAnalysis()"
            :disabled="startingAI || isAIRunning"
            class="px-2.5 py-1.5 rounded-lg border text-xs font-medium inline-flex items-center gap-1 transition cursor-pointer disabled:opacity-60 whitespace-nowrap"
            :class="
              isAIRunning
                ? 'bg-violet-600/30 border-violet-400 text-violet-100'
                : 'bg-slate-950 border-slate-700 hover:border-violet-400 text-violet-200'
            "
          >
            <Loader2 v-if="isAIRunning" class="w-3.5 h-3.5 animate-spin" />
            <Bot v-else class="w-3.5 h-3.5" />
            <span v-if="isAIRunning">分析中 {{ aiJob?.progress || 10 }}%</span>
            <span v-else>AI 分析</span>
          </button>

          <button
            @click="openFeedbackModal()"
            class="px-2.5 py-1.5 rounded-lg border border-amber-500/35 bg-amber-500/10 hover:bg-amber-500/20 text-xs font-medium text-amber-200 inline-flex items-center gap-1 transition cursor-pointer whitespace-nowrap"
            title="发现游戏误标、时间轴错位或断播需合并？点击一键反馈给管理员"
          >
            <MessageSquareWarning class="w-3.5 h-3.5 text-amber-300" />
            <span>反馈纠错</span>
          </button>

          <!-- 工作台布局自定义设置（持久化到本地浏览器） -->
          <div ref="layoutSettingsRef" class="relative">
            <button
              @click.stop="toggleLayoutSettings"
              class="px-2.5 py-1.5 rounded-lg border text-xs font-medium inline-flex items-center gap-1 transition cursor-pointer whitespace-nowrap"
              :class="
                showLayoutSettings
                  ? 'bg-sky-500/20 border-sky-500 text-sky-100'
                  : 'bg-slate-950 border-slate-700 hover:border-sky-500 text-slate-200'
              "
              title="自定义雪碧图列数、网格间距、时间轴样式与侧边栏宽度（自动记住）"
            >
              <Settings2 class="w-3.5 h-3.5 text-sky-400" />
              <span>布局</span>
            </button>

            <div
              v-if="showLayoutSettings"
              @click.stop
              class="absolute right-0 top-full mt-1.5 z-50 w-80 rounded-2xl bg-slate-900/98 backdrop-blur-md border border-slate-700 shadow-2xl p-3.5 space-y-2.5 text-xs"
            >
              <div class="flex items-center justify-between pb-2 border-b border-slate-800">
                <span class="font-bold text-slate-100 inline-flex items-center gap-1.5">
                  <Settings2 class="w-3.5 h-3.5 text-sky-400" />
                  <span>工作台布局设置</span>
                </span>
                <button
                  @click="resetLayoutPrefs"
                  class="px-2 py-0.5 rounded-md bg-slate-800 hover:bg-slate-700 text-[11px] text-slate-300 inline-flex items-center gap-1 cursor-pointer"
                  title="恢复默认布局参数"
                >
                  <RotateCcw class="w-3 h-3" />
                  <span>恢复默认</span>
                </button>
              </div>

              <!-- 雪碧图列数 -->
              <div class="flex items-center justify-between gap-2">
                <span class="text-slate-300">雪碧图列数</span>
                <div class="flex gap-1">
                  <button
                    v-for="col in [4, 5, 6, 7] as const"
                    :key="col"
                    @click="layoutPrefs.gridCols = col"
                    class="px-2 py-0.5 rounded border font-mono text-[11px] cursor-pointer transition"
                    :class="
                      layoutPrefs.gridCols === col
                        ? 'bg-sky-500/25 border-sky-400 text-sky-200 font-semibold'
                        : 'bg-slate-950 border-slate-800 text-slate-400 hover:border-slate-600'
                    "
                  >
                    {{ col }}列
                  </button>
                </div>
              </div>

              <!-- 网格间距 -->
              <div class="flex items-center justify-between gap-2">
                <span class="text-slate-300">网格间距</span>
                <div class="flex gap-1">
                  <button
                    v-for="opt in [
                      { k: 'normal', l: '12px' },
                      { k: 'compact', l: '8px' },
                      { k: 'tight', l: '6px' },
                    ] as const"
                    :key="opt.k"
                    @click="layoutPrefs.gridGap = opt.k"
                    class="px-2 py-0.5 rounded border font-mono text-[11px] cursor-pointer transition"
                    :class="
                      layoutPrefs.gridGap === opt.k
                        ? 'bg-sky-500/25 border-sky-400 text-sky-200 font-semibold'
                        : 'bg-slate-950 border-slate-800 text-slate-400 hover:border-slate-600'
                    "
                  >
                    {{ opt.l }}
                  </button>
                </div>
              </div>

              <!-- 总时间轴样式 -->
              <div class="flex items-center justify-between gap-2">
                <span class="text-slate-300">总时间轴</span>
                <div class="flex gap-1">
                  <button
                    v-for="opt in [
                      { k: 'normal', l: '标准' },
                      { k: 'compact', l: '紧凑' },
                      { k: 'slim', l: '单轨' },
                    ] as const"
                    :key="opt.k"
                    @click="layoutPrefs.timelineDensity = opt.k; if (timelineCollapsed) toggleTimelineCollapsed()"
                    class="px-2 py-0.5 rounded border text-[11px] cursor-pointer transition"
                    :class="
                      layoutPrefs.timelineDensity === opt.k && !timelineCollapsed
                        ? 'bg-sky-500/25 border-sky-400 text-sky-200 font-semibold'
                        : 'bg-slate-950 border-slate-800 text-slate-400 hover:border-slate-600'
                    "
                  >
                    {{ opt.l }}
                  </button>
                </div>
              </div>

              <!-- 打标动作台行数 -->
              <div class="flex items-center justify-between gap-2">
                <span class="text-slate-300">打标动作台</span>
                <div class="flex gap-1">
                  <button
                    v-for="opt in [
                      { k: 'single_row', l: '合并单行' },
                      { k: 'two_rows', l: '经典两行' },
                    ] as const"
                    :key="opt.k"
                    @click="layoutPrefs.markBarMode = opt.k"
                    class="px-2 py-0.5 rounded border text-[11px] cursor-pointer transition"
                    :class="
                      layoutPrefs.markBarMode === opt.k
                        ? 'bg-sky-500/25 border-sky-400 text-sky-200 font-semibold'
                        : 'bg-slate-950 border-slate-800 text-slate-400 hover:border-slate-600'
                    "
                  >
                    {{ opt.l }}
                  </button>
                </div>
              </div>

              <!-- 快捷玩法标签 -->
              <div class="flex items-center justify-between gap-2">
                <span class="text-slate-300">快捷玩法标签</span>
                <div class="flex gap-1">
                  <button
                    v-for="opt in [
                      { k: 'popover', l: '气泡弹出' },
                      { k: 'inline_row', l: '独立占行' },
                    ] as const"
                    :key="opt.k"
                    @click="layoutPrefs.subTagMode = opt.k"
                    class="px-2 py-0.5 rounded border text-[11px] cursor-pointer transition"
                    :class="
                      layoutPrefs.subTagMode === opt.k
                        ? 'bg-sky-500/25 border-sky-400 text-sky-200 font-semibold'
                        : 'bg-slate-950 border-slate-800 text-slate-400 hover:border-slate-600'
                    "
                  >
                    {{ opt.l }}
                  </button>
                </div>
              </div>

              <!-- 右侧共享时间轴宽度 -->
              <div class="flex items-center justify-between gap-2">
                <span class="text-slate-300">右侧时间轴</span>
                <div class="flex gap-1">
                  <button
                    v-for="w in ['25%', '22%', '19%', 'hidden'] as const"
                    :key="w"
                    @click="layoutPrefs.sidebarWidth = w"
                    class="px-1.5 py-0.5 rounded border font-mono text-[11px] cursor-pointer transition"
                    :class="
                      layoutPrefs.sidebarWidth === w
                        ? 'bg-sky-500/25 border-sky-400 text-sky-200 font-semibold'
                        : 'bg-slate-950 border-slate-800 text-slate-400 hover:border-slate-600'
                    "
                  >
                    {{ w === 'hidden' ? '隐藏' : w }}
                  </button>
                </div>
              </div>

              <!-- 整体边距密度 -->
              <div class="flex items-center justify-between gap-2">
                <span class="text-slate-300">界面边距</span>
                <div class="flex gap-1">
                  <button
                    v-for="opt in [
                      { k: 'compact', l: '紧凑' },
                      { k: 'normal', l: '宽松' },
                    ] as const"
                    :key="opt.k"
                    @click="layoutPrefs.outerSpacing = opt.k; layoutPrefs.cardPadding = opt.k"
                    class="px-2 py-0.5 rounded border text-[11px] cursor-pointer transition"
                    :class="
                      layoutPrefs.outerSpacing === opt.k
                        ? 'bg-sky-500/25 border-sky-400 text-sky-200 font-semibold'
                        : 'bg-slate-950 border-slate-800 text-slate-400 hover:border-slate-600'
                    "
                  >
                    {{ opt.l }}
                  </button>
                </div>
              </div>

              <p class="pt-1 border-t border-slate-800/80 text-[10px] text-slate-500">
                设置会自动保存在本地浏览器，下次打开工作台生效。
              </p>
            </div>
          </div>

          <template v-if="isAdminMode && video">
            <button
              @click="saveAlignment({ source_type: video.source_type === 'official' ? 'third_party' : 'official' })"
              class="px-2.5 py-1.5 rounded-lg border border-slate-700 bg-slate-950 hover:bg-slate-800 text-xs text-slate-300 inline-flex items-center gap-1 cursor-pointer whitespace-nowrap"
              title="切换官方/第三方源身份"
            >
              <ArrowLeftRight class="w-3.5 h-3.5 text-amber-400" />
              <span>{{ video.source_type === 'official' ? '官方' : '第三方' }}</span>
            </button>

            <button
              @click="toggleAlignPanel"
              class="px-2.5 py-1.5 rounded-lg border text-xs inline-flex items-center gap-1 transition cursor-pointer whitespace-nowrap"
              :class="
                showAlignPanel
                  ? 'bg-sky-600 border-sky-500 text-white'
                  : 'bg-slate-950 border-slate-700 text-sky-300 hover:border-sky-500'
              "
            >
              <SlidersHorizontal class="w-3.5 h-3.5" />
              <span>对齐 {{ video.offset_sec !== 0 ? `(${video.offset_sec > 0 ? `+${video.offset_sec}s` : `${video.offset_sec}s`})` : '' }}</span>
            </button>

            <button
              @click="toggleAddSourceBox"
              class="px-2.5 py-1.5 rounded-lg border text-xs inline-flex items-center gap-1 cursor-pointer transition whitespace-nowrap"
              :class="
                showAddSourceBox
                  ? 'bg-indigo-600 border-indigo-500 text-white'
                  : 'bg-indigo-600/20 border-indigo-500/35 hover:bg-indigo-600/30 text-indigo-300'
              "
            >
              <Plus class="w-3.5 h-3.5" />
              <span>关联源</span>
            </button>
          </template>
        </div>
      </div>

      <!-- 展开式多场直播快速切换抽屉（桌面端浮层展示，不挤压下方视口高度） -->
      <div
        v-if="showSessionDrawer"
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
            @click="jumpToSession(s)"
            class="text-left p-2.5 rounded-xl border transition cursor-pointer flex flex-col justify-between gap-1.5"
            :class="
              s.id === session?.id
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
                {{ s.has_official && s.has_third_party ? `官方+第三方 (${s.videos.length}源)` : s.has_official ? '官方回放' : `第三方 (${s.videos.length}源)` }}
              </span>
              <span class="font-mono">{{ formatTimestamp(s.max_duration) }}</span>
            </div>
          </button>
        </div>

        <div class="flex items-center justify-between pt-1 text-[11px] text-slate-400">
          <span>
            共 {{ filteredDrawerSessions.length }} / {{ allSessions.length }} 场直播
          </span>
          <button
            v-if="canServerSync && canLoadOlderInDrawer"
            @click="fetchMoreStreamsFromWorkbench('older')"
            :disabled="Boolean(fetchingMoreMode)"
            class="text-sky-400 hover:text-sky-300 font-medium inline-flex items-center gap-1 cursor-pointer"
          >
            <Loader2 v-if="fetchingMoreMode === 'older'" class="w-3 h-3 animate-spin" />
            <History v-else class="w-3 h-3" />
            <span>{{ fetchingMoreMode === 'older' ? '拉取中...' : '加载更早 +12 场' }}</span>
          </button>
        </div>
      </div>

      <!-- 内联添加同场其他视频源 & 多源对齐面板（桌面端浮层展开） -->
      <template v-if="video && session">
      <form
        v-if="showAddSourceBox"
        @submit.prevent="handleAddSiblingSource"
        class="mt-2 p-3 rounded-xl bg-slate-950 border border-indigo-500/40 flex flex-col sm:flex-row gap-2 xl:mt-1.5 xl:absolute xl:left-0 xl:right-0 xl:top-full xl:z-50 xl:shadow-2xl"
      >
        <input
          v-model="newSourceInput"
          type="text"
          placeholder="粘贴同一场直播的第三方录播或主播官方回放 BV号/链接，导入后可直接对齐画面..."
          class="flex-1 px-3 py-2 rounded-lg bg-slate-900 border border-slate-700 text-xs text-slate-100 focus:outline-none focus:border-sky-500"
        />
        <select
          v-model="newSourceType"
          class="px-3 py-2 rounded-lg bg-slate-900 border border-slate-700 text-xs text-slate-200"
        >
          <option value="third_party">作为：第三方录播</option>
          <option value="official">作为：主播官方回放</option>
          <option value="">自动识别</option>
        </select>
        <button
          type="submit"
          :disabled="addingSource"
          class="px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-xs font-semibold text-white cursor-pointer"
        >
          {{ addingSource ? '导入中...' : '并入本场并去对齐' }}
        </button>
      </form>

      <!-- 多源时间轴对齐器（桌面端浮层展开且可独立滚动，不挤压下方视口） -->
      <div
        v-if="showAlignPanel"
        class="p-4 rounded-xl bg-slate-950/98 border border-sky-500/40 space-y-4 xl:absolute xl:left-0 xl:right-0 xl:top-full xl:mt-1.5 xl:z-50 xl:max-h-[calc(100vh-140px)] xl:overflow-y-auto xl:shadow-2xl"
      >
        <div class="flex flex-col md:flex-row md:items-center justify-between gap-3">
          <div>
            <div class="text-sm font-bold text-white flex items-center gap-2">
              <Sparkles class="w-4 h-4 text-sky-400" />
              第三方回放 ↔ 主播直播时间轴对齐工作台
            </div>
            <p class="text-xs text-slate-400 mt-0.5">
              公式：<code class="text-sky-300">场次统一时间 = 本视频时间 + 偏移秒数</code>（例如第三方比主播晚开录 120 秒，则偏移设为 <code class="text-emerald-300">+120</code>；早开录 45 秒设为 <code class="text-amber-300">-45</code>。对齐后全场次共享同一套游戏标记！）
            </p>
          </div>

          <!-- 手动秒数微调与保存 -->
          <div class="flex flex-wrap items-center gap-1.5">
            <button
              v-for="d in [-60, -10, -2, 2, 10, 60]"
              :key="d"
              @click="manualOffsetSec += d"
              class="px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 text-xs font-mono text-slate-200 cursor-pointer"
            >
              {{ d > 0 ? `+${d}s` : `${d}s` }}
            </button>
            <input
              v-model.number="manualOffsetSec"
              type="number"
              class="w-24 px-2.5 py-1 rounded-lg bg-slate-900 border border-slate-700 text-xs font-mono text-sky-300 text-center"
            />
            <button
              @click="saveAlignment({})"
              :disabled="savingAlign"
              class="px-3.5 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-xs font-semibold text-white cursor-pointer"
            >
              {{ savingAlign ? '保存中...' : '保存偏移' }}
            </button>
          </div>
        </div>

        <!-- 双视频源同画面帧可视化一键对齐 + 缩略图视觉指纹自动对齐 -->
        <div
          v-if="session.videos.length >= 2 && timeline"
          class="p-3.5 rounded-xl bg-slate-900/90 border border-slate-800 space-y-3"
        >
          <!-- 全自动缩略图感知哈希对齐栏 -->
          <div class="p-3 rounded-xl bg-gradient-to-r from-sky-950/70 to-indigo-950/60 border border-sky-500/40 flex flex-col sm:flex-row sm:items-center justify-between gap-3">
            <div>
              <div class="text-xs font-bold text-sky-300 flex items-center gap-1.5">
                <Sparkles class="w-3.5 h-3.5" />
                缩略图视觉指纹全自动对齐（下半区 256-bit dHash 序列互相关 · 自动免疫顶部滚动弹幕）
              </div>
              <div class="text-[11px] text-slate-300 mt-0.5">
                无需知道官方回放几点几分生成，直接提取两边雪碧图序列比对画面纹理，毫秒级定位精确到 ±2 秒的时间线偏移（支持一天两场跨段匹配）
              </div>
              <div v-if="visualAlignRes" class="mt-1.5 text-xs text-emerald-300 font-mono">
                ✓ 匹配成功：偏移 {{ visualAlignRes.suggested_offset_sec >= 0 ? `+${visualAlignRes.suggested_offset_sec}s` : `${visualAlignRes.suggested_offset_sec}s` }}
                · 置信度 {{ visualAlignRes.confidence_pct }}% · 帧相似度 {{ visualAlignRes.avg_similarity_pct }}% ({{ visualAlignRes.matched_frame_count }}帧参与投票)
              </div>
            </div>

            <button
              @click="runAutoSpriteAlign(true)"
              :disabled="runningVisualAlign"
              class="px-4 py-2 rounded-xl bg-sky-500 hover:bg-sky-400 disabled:opacity-50 text-xs font-bold text-slate-950 flex items-center gap-1.5 shrink-0 cursor-pointer shadow-lg shadow-sky-500/20"
            >
              <Loader2 v-if="runningVisualAlign" class="w-3.5 h-3.5 animate-spin" />
              <Sparkles v-else class="w-3.5 h-3.5" />
              <span>{{ runningVisualAlign ? '正在扫描比对两边雪碧图...' : '一键缩略图视觉自动对齐' }}</span>
            </button>
          </div>

          <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
            <div class="font-semibold text-slate-300">
              或使用双画面滑块人工核对微调：
            </div>
            <div class="flex items-center gap-2">
              <span class="text-slate-400">选择左侧基准源：</span>
              <select
                v-model="refVideoBvid"
                class="px-2.5 py-1 rounded bg-slate-950 border border-slate-700 text-xs text-slate-200"
              >
                <option
                  v-for="sv in session.videos.filter((x) => x.bvid !== video?.bvid)"
                  :key="sv.bvid"
                  :value="sv.bvid"
                >
                  {{ sv.source_type === 'official' ? '官方回放' : sv.owner_name }} ({{ sv.bvid }})
                </option>
              </select>
            </div>
          </div>

          <div v-if="refTimeline && refTimeline.frames.length > 0 && alignTimeline && alignTimeline.frames.length > 0" class="grid grid-cols-1 md:grid-cols-2 gap-4">
            <!-- 左侧：基准源画面 -->
            <div class="space-y-2">
              <div class="flex items-center justify-between text-xs">
                <span class="text-emerald-300 font-medium">基准源 ({{ refTimeline.bvid }})</span>
                <span class="font-mono text-slate-200">
                  场次时间 {{ formatTimestamp(refTimeline.frames[refFrameIdx].stream_ts) }}
                  (P{{ refTimeline.frames[refFrameIdx].page }} {{ formatTimestamp(refTimeline.frames[refFrameIdx].local_ts) }})
                </span>
              </div>
              <div class="max-w-sm mx-auto rounded-lg overflow-hidden border border-emerald-500/40">
                <SpriteThumb
                  :frame="refTimeline.frames[refFrameIdx]"
                  :sheet-url="refTimeline.sheets[refTimeline.frames[refFrameIdx].sheet_index]"
                  :img-x-len="refTimeline.frames[refFrameIdx].img_x_len"
                  :img-y-len="refTimeline.frames[refFrameIdx].img_y_len"
                />
              </div>
              <div class="flex items-center gap-2">
                <button @click="refFrameIdx = Math.max(0, refFrameIdx - 1)" class="px-2 py-1 bg-slate-800 rounded text-xs cursor-pointer">上一帧</button>
                <input
                  v-model.number="refFrameIdx"
                  type="range"
                  :min="0"
                  :max="refTimeline.frames.length - 1"
                  class="flex-1 accent-emerald-500"
                />
                <button @click="refFrameIdx = Math.min(refTimeline.frames.length - 1, refFrameIdx + 1)" class="px-2 py-1 bg-slate-800 rounded text-xs cursor-pointer">下一帧</button>
              </div>
            </div>

            <!-- 右侧：当前待对齐源画面 -->
            <div class="space-y-2">
              <div class="flex items-center justify-between text-xs">
                <span class="text-amber-300 font-medium">当前待对齐源 ({{ alignTimeline.bvid }})</span>
                <span class="font-mono text-slate-200">
                  本视频累计 {{ formatTimestamp(alignTimeline.frames[curAlignFrameIdx].video_ts) }}
                  (P{{ alignTimeline.frames[curAlignFrameIdx].page }} {{ formatTimestamp(alignTimeline.frames[curAlignFrameIdx].local_ts) }})
                </span>
              </div>
              <div class="max-w-sm mx-auto rounded-lg overflow-hidden border border-amber-500/40">
                <SpriteThumb
                  :frame="alignTimeline.frames[curAlignFrameIdx]"
                  :sheet-url="alignTimeline.sheets[alignTimeline.frames[curAlignFrameIdx].sheet_index]"
                  :img-x-len="alignTimeline.frames[curAlignFrameIdx].img_x_len"
                  :img-y-len="alignTimeline.frames[curAlignFrameIdx].img_y_len"
                />
              </div>
              <div class="flex items-center gap-2">
                <button @click="curAlignFrameIdx = Math.max(0, curAlignFrameIdx - 1)" class="px-2 py-1 bg-slate-800 rounded text-xs cursor-pointer">上一帧</button>
                <input
                  v-model.number="curAlignFrameIdx"
                  type="range"
                  :min="0"
                  :max="alignTimeline.frames.length - 1"
                  class="flex-1 accent-amber-500"
                />
                <button @click="curAlignFrameIdx = Math.min(alignTimeline.frames.length - 1, curAlignFrameIdx + 1)" class="px-2 py-1 bg-slate-800 rounded text-xs cursor-pointer">下一帧</button>
              </div>
            </div>
          </div>

          <div class="flex items-center justify-end gap-3 pt-1">
            <span class="text-xs text-slate-400">
              计算偏移量：<strong class="font-mono text-sky-300">{{ dualAnchorComputedOffset >= 0 ? `+${dualAnchorComputedOffset}s` : `${dualAnchorComputedOffset}s` }}</strong>
            </span>
            <button
              @click="applyDualAnchorSync"
              :disabled="savingAlign"
              class="px-4 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-xs font-bold text-white cursor-pointer"
            >
              按这两帧相同画面一键对齐 ✓
            </button>
          </div>
        </div>

        <!-- 跨场次归并或拆分（应对第三方录播标题没写日期的情况） -->
        <div class="pt-2 border-t border-slate-800 flex flex-wrap items-center justify-between gap-2 text-xs">
          <div class="flex flex-wrap items-center gap-2">
            <span class="text-slate-400">场次归属调整：</span>
            <select
              v-model.number="targetMergeSessionId"
              class="px-2.5 py-1 rounded bg-slate-900 border border-slate-700 text-slate-200"
            >
              <option :value="0">选择另一个已有直播场次并入...</option>
              <option
                v-for="s in allSessions.filter((x) => x.id !== session?.id)"
                :key="s.id"
                :value="s.id"
              >
                #{{ s.id }} · {{ s.stream_date }} ({{ s.videos[0]?.title.slice(0, 22) }})
              </option>
            </select>
            <button
              v-if="targetMergeSessionId > 0"
              @click="saveAlignment({ target_session_id: targetMergeSessionId })"
              class="px-3 py-1 rounded bg-indigo-600 hover:bg-indigo-500 text-white cursor-pointer"
            >
              确认并入该场次
            </button>
          </div>

          <button
            v-if="session.videos.length > 1"
            @click="saveAlignment({ split_new_session: true })"
            class="text-rose-400 hover:underline cursor-pointer"
          >
            将当前视频拆出为独立新场次
          </button>
        </div>
      </div>
      </template>
    </div>

    <!-- 2. 固定·全分P贯通一体式总时间轴（人工与 AI/视觉分段统一并轨 + 断流空档标注 + 三方高亮联动） -->
    <div
      v-if="timeline"
      class="sticky top-14 xl:static shrink-0 z-30 rounded-2xl bg-slate-900/95 backdrop-blur-md border border-slate-700/80 shadow-xl select-none relative transition-all"
      :class="layoutPrefs.timelineDensity === 'normal' ? 'px-3.5 py-2' : 'px-3 py-1.5'"
    >
      <div
        class="flex items-center justify-between text-xs text-slate-400 gap-2 flex-nowrap"
        :class="timelineCollapsed ? '' : layoutPrefs.timelineDensity === 'normal' ? 'mb-1.5' : 'mb-1'"
      >
        <div class="flex items-center gap-2 min-w-0 flex-1 overflow-hidden">
          <span class="font-semibold text-slate-200 shrink-0 whitespace-nowrap">
            总时间轴 · {{ timeline.parts.length }}P
          </span>
          <!-- 多段官方回放串联胶囊导航：一目了然展示合并的全部官方场次，点击直达对应场次位置 -->
          <div
            v-if="isCompositeOfficial && timeline.merged_sources"
            class="hidden md:inline-flex items-center gap-1 min-w-0 overflow-hidden"
          >
            <button
              v-for="src in timeline.merged_sources"
              :key="src.bvid"
              @click="jumpToMergedSource(src)"
              class="px-1.5 py-0.5 rounded border text-[10px] font-mono transition cursor-pointer shrink-0 whitespace-nowrap"
              :class="
                isMergedSourceActive(src)
                  ? 'bg-emerald-500/25 border-emerald-400/70 text-emerald-100 font-semibold'
                  : 'bg-slate-950/80 border-slate-700/80 text-slate-300 hover:border-emerald-400/60 hover:text-emerald-200'
              "
              :title="`${src.title} (${src.bvid}) · 场次轴 ${formatTimestamp(src.offset_sec)} ~ ${formatTimestamp(src.offset_sec + src.duration)} · 共 ${src.parts_count}P，点击滚动定位`"
            >
              {{ src.label }}·{{ src.parts_count }}P
            </button>
          </div>
          <button
            v-else-if="compositeOfficialTimeline && singleOfficialOnly"
            @click="toggleSingleOfficialOnly"
            class="px-1.5 py-0.5 rounded bg-emerald-500/15 hover:bg-emerald-500/25 border border-emerald-500/40 text-[10px] font-medium text-emerald-200 cursor-pointer shrink-0 whitespace-nowrap"
            title="当前仅展示单个官方 BV，点击恢复显示合并后的全部官方场次"
          >
            恢复全官方串联 ({{ officialVideos.length }}场)
          </button>
          <span
            v-if="timelineGaps.length > 0"
            class="px-1.5 py-0.5 rounded bg-amber-500/15 border border-amber-500/35 text-[10px] font-medium text-amber-200 shrink-0 whitespace-nowrap"
            :title="timelineGaps.map((g) => `在 ${formatTimestamp(g.start)} 处断播约 ${g.minutes} 分钟`).join('；')"
          >
            含 {{ timelineGaps.length }} 处断播空档
          </span>
          <!-- 单行打标模式下，锁定片段时直接在此处展示段首/段尾/仅本段±3m/取消控制 -->
          <div
            v-if="layoutPrefs.markBarMode === 'single_row' && lockedItem"
            class="inline-flex items-center gap-1 px-1.5 py-0.5 rounded-md bg-slate-950/90 border text-[11px] min-w-0 flex-nowrap overflow-hidden"
            :style="{ borderColor: `${lockedItem.game_color}99` }"
            :title="`${lockedItem.game_name} (${formatTimestamp(lockedItem.start_time)}~${formatTimestamp(lockedItem.end_time)})`"
          >
            <span class="w-2 h-2 rounded-full shrink-0" :style="{ backgroundColor: lockedItem.game_color }" />
            <span class="text-white font-semibold truncate min-w-0 max-w-[110px] lg:max-w-[160px]">
              {{ lockedItem.game_name }}
            </span>
            <span class="font-mono text-[10px] text-slate-400 shrink-0 whitespace-nowrap">
              {{ formatTimestamp(lockedItem.start_time) }}~{{ formatTimestamp(lockedItem.end_time) }}
            </span>
            <button
              @click="scrollToTimestampFrame(lockedItem.start_time)"
              class="px-1 py-0 rounded bg-slate-800 hover:bg-slate-700 text-[10px] text-emerald-300 cursor-pointer shrink-0 whitespace-nowrap"
              title="滚动雪碧图至段首"
            >
              段首
            </button>
            <button
              @click="scrollToTimestampFrame(lockedItem.end_time)"
              class="px-1 py-0 rounded bg-slate-800 hover:bg-slate-700 text-[10px] text-amber-300 cursor-pointer shrink-0 whitespace-nowrap"
              title="滚动雪碧图至段尾"
            >
              段尾
            </button>
            <button
              @click="toggleFocusOnlySelected"
              class="px-1.5 py-0 rounded text-[10px] inline-flex items-center gap-0.5 transition cursor-pointer shrink-0 whitespace-nowrap"
              :class="
                focusOnlySelected
                  ? 'bg-sky-600 text-white font-semibold'
                  : 'bg-slate-800 hover:bg-slate-700 text-slate-300'
              "
              title="只展示本段及前后 3 分钟边界画面，方便精准核对切点"
            >
              <Filter class="w-2.5 h-2.5 shrink-0" />
              <span>{{ focusOnlySelected ? '全部' : '仅本段±3m' }}</span>
            </button>
            <button
              @click="clearFocusedItem"
              class="p-0.5 rounded text-slate-400 hover:text-white hover:bg-slate-800 cursor-pointer shrink-0"
              title="取消选中聚焦 (Esc)"
            >
              <X class="w-3 h-3" />
            </button>
          </div>
          <span
            v-else-if="focusedItem"
            class="inline-flex items-center gap-1.5 px-2 py-0.5 rounded-md text-[11px] font-medium text-white min-w-0 max-w-[180px] sm:max-w-[260px] lg:max-w-[340px]"
            :style="{ backgroundColor: `${focusedItem.game_color}cc` }"
            :title="`${focusedItem.game_name} (${formatTimestamp(focusedItem.start_time)}~${formatTimestamp(focusedItem.end_time)})`"
          >
            <span class="truncate min-w-0">{{ focusedItem.game_name }}</span>
            <span class="font-mono text-[10px] opacity-90 shrink-0 whitespace-nowrap">
              {{ formatTimestamp(focusedItem.start_time) }}~{{ formatTimestamp(focusedItem.end_time) }}
            </span>
          </span>
        </div>
        <div class="flex items-center gap-2 shrink-0">
          <!-- 单行打标模式下，步长切换合并至总时间轴标题栏右侧 -->
          <div
            v-if="layoutPrefs.markBarMode === 'single_row'"
            class="inline-flex items-center gap-0.5 bg-slate-950 p-0.5 rounded-lg border border-slate-800"
          >
            <span class="text-[10px] text-slate-500 px-1 hidden sm:inline">步长</span>
            <button
              v-for="opt in [
                { label: '3m', title: '粗筛 (每3分钟1帧)', sec: 180 },
                { label: '1m', title: '中筛 (每1分钟1帧)', sec: 60 },
                { label: '20s', title: '细筛 (每20秒1帧)', sec: 20 },
              ]"
              :key="opt.sec"
              @click="switchSampleInterval(opt.sec)"
              :title="opt.title"
              class="px-2 py-0.5 rounded text-[11px] font-mono transition cursor-pointer whitespace-nowrap"
              :class="
                sampleIntervalSec === opt.sec
                  ? 'bg-sky-500/25 text-sky-300 font-semibold'
                  : 'text-slate-400 hover:text-slate-200'
              "
            >
              {{ opt.label }}
            </button>
          </div>

          <span class="hidden 2xl:inline-flex items-center gap-2 text-[11px] text-slate-500">
            <span class="inline-flex items-center gap-1">
              <span class="w-2.5 h-2.5 rounded-xs bg-sky-500 inline-block" />人工
            </span>
            <span class="inline-flex items-center gap-1">
              <span
                class="w-2.5 h-2.5 rounded-xs inline-block border border-dashed border-violet-300/80"
                style="background: repeating-linear-gradient(-45deg, #7c3aed, #7c3aed 3px, rgba(124,58,237,0.45) 3px, rgba(124,58,237,0.45) 6px)"
              />视觉/AI
            </span>
          </span>
          <span class="hidden md:inline font-mono text-[11px]">
            {{ formatTimestamp(Math.max(0, streamAxisStart)) }} ~ {{ formatTimestamp(streamAxisEnd) }}
          </span>
          <button
            v-if="isSpritesScrolled"
            @click="scrollSpritesToTop(true)"
            class="px-2 py-0.5 rounded-md bg-sky-500/20 hover:bg-sky-500/30 border border-sky-500/40 text-[11px] font-medium text-sky-200 inline-flex items-center gap-0.5 cursor-pointer transition"
            title="回到缩略图顶部"
          >
            <ArrowUp class="w-3 h-3" />
            <span>顶部</span>
          </button>
          <button
            v-if="layoutPrefs.sidebarWidth === 'hidden'"
            @click="layoutPrefs.sidebarWidth = '22%'"
            class="px-2 py-0.5 rounded-md bg-slate-800/90 hover:bg-slate-700 border border-slate-700 text-[11px] text-sky-300 inline-flex items-center gap-1 cursor-pointer"
            title="重新展开右侧共享时间轴"
          >
            <PanelRightOpen class="w-3 h-3" />
            <span>共享轴</span>
          </button>
          <button
            @click="toggleTimelineCollapsed"
            class="px-2 py-0.5 rounded-md bg-slate-800/90 hover:bg-slate-700 border border-slate-700 text-[11px] text-slate-300 cursor-pointer"
          >
            {{ timelineCollapsed ? '展开轨道' : '收起' }}
          </button>
        </div>
      </div>

      <!-- 一体式轨道：上层分P结构带 (slim 模式隐藏并用细线标出) + 下层统一游戏分段带 -->
      <div
        v-show="!timelineCollapsed"
        ref="timelineBarRef"
        @mousemove="handleTimelineMouseMove"
        @mouseleave="isHoveringBar = false; hoveredItemKey = null"
        @click="handleTimelineClick"
        class="relative rounded-xl bg-slate-950 border border-slate-700/80 hover:border-sky-500/80 overflow-hidden cursor-crosshair transition"
      >
        <!-- 上层：不同分P在同一条时间轴内的比例分区（自动展示真实断流空隙 & 直播间改标题提示⚡） -->
        <div
          v-if="layoutPrefs.timelineDensity !== 'slim'"
          class="relative border-b border-slate-800/90 bg-slate-950"
          :class="layoutPrefs.timelineDensity === 'normal' ? 'h-6' : 'h-[18px]'"
        >
          <!-- 真实断播空档斜纹提示带 -->
          <div
            v-for="gap in timelineGaps"
            :key="gap.key"
            class="absolute top-0 bottom-0 flex items-center justify-center text-[9px] font-mono text-amber-300/90 overflow-hidden pointer-events-none border-x border-amber-500/40"
            :style="{
              left: `${pctOnAxis(gap.start)}%`,
              width: `${Math.max(0.5, (gap.duration / streamAxisSpan) * 100)}%`,
              background: 'repeating-linear-gradient(-45deg, rgba(245,158,11,0.18), rgba(245,158,11,0.18) 4px, rgba(15,23,42,0.85) 4px, rgba(15,23,42,0.85) 8px)',
            }"
            :title="`断播空档：约 ${gap.minutes} 分钟`"
          >
            <span v-if="(gap.duration / streamAxisSpan) * 100 >= 2.2" class="truncate px-0.5">⏸{{ gap.minutes }}m</span>
          </div>

          <div
            v-for="(p, pIdx) in timeline.parts"
            :key="`${p.source_bvid || ''}-${p.cid}-${p.page}`"
            @click.stop="scrollToPart(p)"
            class="absolute top-0 bottom-0 border-r border-slate-700/80 flex items-center justify-center gap-1 text-[10px] font-mono transition hover:bg-sky-500/20 cursor-pointer overflow-hidden"
            :class="[
              p.room_title_changed
                ? 'bg-amber-500/20 text-amber-200 border-l-2 border-l-amber-400'
                : pIdx % 2 === 0
                  ? 'bg-slate-900/90 text-slate-300'
                  : 'bg-slate-900/40 text-slate-400',
              isCompositeOfficial && pIdx > 0 && p.source_bvid !== timeline.parts[pIdx - 1].source_bvid
                ? 'border-l-2 border-l-emerald-400'
                : '',
            ]"
            :style="{
              left: `${pctOnAxis(timeline.offset_sec + p.start_offset)}%`,
              width: `${(p.duration / streamAxisSpan) * 100}%`,
            }"
            :title="
              (p.source_label ? `[${p.source_label} ${p.source_bvid}] ` : '') +
              `P${p.page}` +
              (p.recorded_clock ? ` · 北京时间 ${p.recorded_clock}` : '') +
              (p.room_title ? ` · 标题「${p.room_title}」` : '') +
              (p.room_title_changed ? ' (⚡ 主播在此P修改了直播间标题，疑似换游戏！)' : '') +
              (p.gap_before_sec ? ` (距上一P间隔 ${Math.round(p.gap_before_sec / 60)} 分钟)` : '')
            "
          >
            <span v-if="p.room_title_changed" class="text-amber-300 font-bold">⚡</span>
            <span class="truncate px-0.5">
              <template v-if="isCompositeOfficial && p.source_label">{{ shortSlotLabel(p.source_label) }}·</template>P{{ p.page }}<template v-if="p.recorded_clock && timeline.parts.length <= 14"> {{ p.recorded_clock.slice(0, 5) }}</template>
            </span>
          </div>
        </div>

        <!-- 下层：人工与 AI/视觉统一游戏分段轨 & 当前打标选区 -->
        <div
          class="relative bg-slate-950/90"
          :class="layoutPrefs.timelineDensity === 'normal' ? 'h-8' : 'h-6'"
        >
          <!-- 单轨模式下在游戏轨上用淡竖线标出分P边界 -->
          <template v-if="layoutPrefs.timelineDensity === 'slim'">
            <div
              v-for="(p, pIdx) in timeline.parts.slice(1)"
              :key="`slim-sep-${p.source_bvid || ''}-${p.cid}-${p.page}`"
              class="absolute top-0 bottom-0 w-px z-10 pointer-events-none"
              :class="
                isCompositeOfficial && p.source_bvid !== timeline.parts[pIdx].source_bvid
                  ? 'bg-emerald-400/90'
                  : p.room_title_changed
                    ? 'bg-amber-400/80'
                    : 'bg-white/20'
              "
              :style="{ left: `${pctOnAxis(timeline.offset_sec + p.start_offset)}%` }"
            />
          </template>
          <div
            v-for="item in effectiveTimelineItems"
            :key="item.key"
            @mouseenter="hoveredItemKey = item.key"
            @mouseleave="hoveredItemKey = null"
            @click.stop="(e) => e.shiftKey ? handleTimelineClick() : selectTimelineItem(item, { scrollSidebar: true, scrollSprites: true })"
            class="absolute top-0.5 bottom-0.5 rounded-xs flex items-center px-2 overflow-hidden text-[11px] font-bold text-white cursor-pointer transition-all duration-150"
            :class="[
              item.origin === 'ai'
                ? 'border border-dashed border-white/45'
                : 'shadow-inner',
              focusedItem && focusedItem.key === item.key
                ? 'z-20 ring-2 ring-white brightness-110 shadow-[0_0_14px_rgba(255,255,255,0.45)] opacity-100'
                : focusedItem
                  ? 'opacity-30 hover:opacity-80'
                  : item.origin === 'ai'
                    ? 'opacity-85 hover:opacity-100'
                    : 'opacity-95 hover:opacity-100',
            ]"
            :style="{
              left: `${pctOnAxis(item.start_time)}%`,
              width: `${Math.max(0.45, ((item.end_time - item.start_time) / streamAxisSpan) * 100)}%`,
              backgroundColor: item.game_color,
              backgroundImage:
                item.origin === 'ai'
                  ? 'repeating-linear-gradient(-45deg, transparent, transparent 5px, rgba(15,23,42,0.22) 5px, rgba(15,23,42,0.22) 10px)'
                  : undefined,
            }"
            :title="
              `${item.origin === 'ai' ? `[视觉/AI · ${item.confidence ?? 0}%] ` : '[人工] '}` +
              `${item.game_name} (${formatTimestamp(item.start_time)} ~ ${formatTimestamp(item.end_time)}) · 点击高亮联动雪碧图与右侧栏，Shift+点击可设打标时间`
            "
          >
            <span class="truncate drop-shadow">
              <template v-if="item.origin === 'ai'">✦ </template>{{ item.game_name }}
            </span>
          </div>

          <!-- 焦点片段起止高亮边框（即使悬停的是右侧“备选/已覆盖”版本也能清晰看到范围） -->
          <div
            v-if="focusedItem && !focusedItem.adopted"
            class="absolute top-0 bottom-0 border-2 border-white bg-white/15 pointer-events-none z-25"
            :style="{
              left: `${pctOnAxis(focusedItem.start_time)}%`,
              width: `${Math.max(0.45, ((focusedItem.end_time - focusedItem.start_time) / streamAxisSpan) * 100)}%`,
            }"
          />

          <!-- 草稿划选区间高亮 -->
          <div
            v-if="markStart !== null && markEnd !== null && markEnd > markStart"
            class="absolute top-0 bottom-0 bg-white/30 border-x-2 border-white pointer-events-none z-30"
            :style="{
              left: `${pctOnAxis(markStart)}%`,
              width: `${((markEnd - markStart) / streamAxisSpan) * 100}%`,
            }"
          />
          <div
            v-else-if="markStart !== null"
            class="absolute top-0 bottom-0 w-0.5 bg-emerald-400 pointer-events-none z-30"
            :style="{ left: `${pctOnAxis(markStart)}%` }"
          />

          <!-- 悬停游标竖线 -->
          <div
            v-if="isHoveringBar"
            class="absolute top-0 bottom-0 w-0.5 bg-sky-400 shadow-[0_0_8px_#38bdf8] pointer-events-none z-30"
            :style="{ left: `${barHoverPct * 100}%` }"
          />
        </div>

        <!-- 下方网格当前浏览位置实时游标（贯穿分P与游戏双轨，滚动缩略图或切换粗/细筛时实时同步） -->
        <div
          v-if="viewportStreamTs !== null"
          class="absolute top-0 bottom-0 w-0.5 bg-cyan-300/90 shadow-[0_0_8px_#22d3ee] pointer-events-none z-25 transition-[left] duration-75"
          :style="{ left: `${pctOnAxis(viewportStreamTs)}%` }"
        >
          <span
            v-if="!isHoveringBar"
            class="absolute top-0 -translate-x-1/2 px-1 py-0 rounded-b bg-cyan-400 text-[9px] font-mono font-bold text-slate-950 leading-tight shadow"
          >
            {{ formatTimestamp(viewportStreamTs) }}
          </span>
        </div>
      </div>

      <!-- 鼠标悬停在总时间轴上时向下浮层弹出的「精细帧胶片放大镜」（不挤压下方页面，每帧均支持直接点击设起/终点） -->
      <div
        v-if="!timelineCollapsed && isHoveringBar && barHoverMainFrame"
        class="absolute left-0 right-0 top-full mt-1.5 z-40 p-3 rounded-xl bg-slate-950/95 backdrop-blur-md border border-sky-500/60 shadow-2xl space-y-2.5 transition-all"
      >
        <div class="flex items-center justify-between gap-2 text-xs flex-nowrap">
          <div class="flex items-center gap-2 min-w-0 flex-1 overflow-hidden">
            <span class="px-2 py-0.5 rounded bg-sky-500 text-slate-950 font-bold font-mono shrink-0 whitespace-nowrap">
              场次轴 {{ formatTimestamp(barHoverMainFrame.stream_ts) }}
            </span>
            <span class="px-2 py-0.5 rounded bg-slate-800 text-amber-300 font-mono shrink-0 whitespace-nowrap">
              <template v-if="barHoverMainFrame.source_label">{{ barHoverMainFrame.source_label }} · </template>P{{ barHoverMainFrame.page }} · {{ formatTimestamp(barHoverMainFrame.local_ts) }}
            </span>
            <span
              v-if="findActiveItemAt(barHoverMainFrame.stream_ts)"
              class="px-2 py-0.5 rounded text-white font-medium inline-flex items-center gap-1 min-w-0 max-w-[200px] lg:max-w-[260px]"
              :style="{ backgroundColor: findActiveItemAt(barHoverMainFrame.stream_ts)?.game_color || '#3b82f6' }"
              :title="findActiveItemAt(barHoverMainFrame.stream_ts)?.game_name"
            >
              <span v-if="findActiveItemAt(barHoverMainFrame.stream_ts)?.origin === 'ai'" class="text-[10px] opacity-90 shrink-0">✦</span>
              <span class="truncate min-w-0">{{ findActiveItemAt(barHoverMainFrame.stream_ts)?.game_name }}</span>
            </span>
          </div>
          <span class="text-slate-300 shrink-0 whitespace-nowrap hidden md:inline">
            点色块高亮联动 · 点胶片或 Shift+点轨道设<strong :class="pickTarget === 'start' ? 'text-emerald-300' : 'text-amber-300'">{{ pickTarget === 'start' ? '【起点】' : '【终点】' }}</strong>
          </span>
        </div>

        <!-- 7 帧连续精细胶片带（中间帧高亮放大，点击直接设起/终点） -->
        <div class="grid grid-cols-7 gap-2 items-center">
          <div
            v-for="ff in barHoverFilmstrip"
            :key="ff.global_index"
            @click.stop="selectStreamTimestamp(ff.stream_ts)"
            class="rounded-lg overflow-hidden border transition cursor-pointer hover:border-amber-400"
            :class="
              ff.global_index === barHoverMainFrame.global_index
                ? 'border-sky-400 ring-2 ring-sky-400/50 scale-[1.03] z-10'
                : 'border-slate-800 opacity-75 hover:opacity-100'
            "
          >
            <SpriteThumb
              :frame="ff"
              :sheet-url="timeline.sheets[ff.sheet_index]"
              :img-x-len="ff.img_x_len"
              :img-y-len="ff.img_y_len"
            >
              <div class="w-full h-full flex items-end justify-between p-1 bg-gradient-to-t from-black/80 via-transparent to-transparent">
                <span class="text-[10px] font-mono text-amber-300">
                  <template v-if="ff.source_label">{{ shortSlotLabel(ff.source_label) }}·</template>P{{ ff.page }}
                </span>
                <span class="text-[10px] font-mono font-semibold text-white">{{ formatTimestamp(ff.stream_ts) }}</span>
              </div>
            </SpriteThumb>
          </div>
        </div>
      </div>
    </div>

    <!-- 3. 主工作区：桌面端锁定视口，左侧打标栏固定 + 雪碧图独立滚动，右侧共享时间轴动态宽列独立滚动 -->
    <div
      class="flex flex-col xl:flex-row items-stretch xl:flex-1 xl:min-h-0 xl:overflow-hidden"
      :class="layoutPrefs.outerSpacing === 'compact' ? 'gap-2.5' : 'gap-4'"
    >
      <div
        class="flex-1 min-w-0 flex flex-col xl:min-h-0 xl:overflow-hidden [overflow-anchor:none]"
        :class="layoutPrefs.outerSpacing === 'compact' ? 'gap-2' : 'gap-3'"
      >
        <!-- 固定打标动作台（桌面端常驻在雪碧图滚区上方，小屏退化为吸顶） -->
        <div
          ref="quickMarkBarRef"
          class="sticky xl:static shrink-0 z-20 relative rounded-2xl bg-slate-900/95 backdrop-blur-md border border-slate-700/80 shadow-xl transition-colors"
          :class="[
            timeline ? (timelineCollapsed ? 'top-[106px]' : 'top-[168px]') : 'top-16',
            layoutPrefs.markBarMode === 'single_row' ? 'px-3 py-2' : 'p-3 space-y-2',
          ]"
        >
          <div class="flex flex-wrap xl:flex-nowrap items-center justify-between gap-2">
            <div class="flex flex-wrap sm:flex-nowrap items-center gap-1.5 shrink-0">
              <!-- 点击起点盒子可随时切回“选起点”模式 -->
              <div
                @click="pickTarget = 'start'"
                class="flex items-center gap-1.5 rounded-xl border-2 transition cursor-pointer whitespace-nowrap"
                :class="[
                  layoutPrefs.markBarMode === 'single_row' ? 'px-2 py-1' : 'px-2.5 py-1.5',
                  pickTarget === 'start'
                    ? 'bg-emerald-950/50 border-emerald-400 ring-2 ring-emerald-500/20'
                    : 'bg-slate-950 border-slate-800 hover:border-slate-600',
                ]"
                title="点选起点模式 (I)"
              >
                <span class="text-xs font-semibold" :class="pickTarget === 'start' ? 'text-emerald-300' : 'text-slate-400'">
                  起点(I)
                </span>
                <span class="font-mono text-sm font-bold text-emerald-400 min-w-[56px] text-center">
                  {{ markStart !== null ? formatTimestamp(markStart) : '待点选' }}
                </span>
                <button
                  v-if="markStart === null"
                  @click.stop="setStartFromBeginningOrLastSeg"
                  class="px-1.5 py-0.5 text-[11px] bg-emerald-500/20 text-emerald-300 rounded hover:bg-emerald-500/30 cursor-pointer"
                >
                  {{ effectiveTimelineItems.length > 0 ? '接上段尾' : '从00:00起' }}
                </button>
                <template v-else>
                  <button @click.stop="adjustTime('start', -5)" class="px-1.5 py-0.5 text-[11px] bg-slate-800 rounded hover:bg-slate-700 cursor-pointer">-5s</button>
                  <button @click.stop="adjustTime('start', 5)" class="px-1.5 py-0.5 text-[11px] bg-slate-800 rounded hover:bg-slate-700 cursor-pointer">+5s</button>
                </template>
              </div>

              <!-- 点击终点盒子可随时切到“选终点”模式 -->
              <div
                @click="pickTarget = 'end'"
                class="flex items-center gap-1.5 rounded-xl border-2 transition cursor-pointer whitespace-nowrap"
                :class="[
                  layoutPrefs.markBarMode === 'single_row' ? 'px-2 py-1' : 'px-2.5 py-1.5',
                  pickTarget === 'end'
                    ? 'bg-amber-950/40 border-amber-400 ring-2 ring-amber-500/20'
                    : 'bg-slate-950 border-slate-800 hover:border-slate-600',
                ]"
                title="点选终点模式 (O)"
              >
                <span class="text-xs font-semibold" :class="pickTarget === 'end' ? 'text-amber-300' : 'text-slate-400'">
                  终点(O)
                </span>
                <span class="font-mono text-sm font-bold text-amber-400 min-w-[56px] text-center">
                  {{ markEnd !== null ? formatTimestamp(markEnd) : '待点选' }}
                </span>
                <template v-if="markEnd !== null">
                  <button @click.stop="adjustTime('end', -5)" class="px-1.5 py-0.5 text-[11px] bg-slate-800 rounded hover:bg-slate-700 cursor-pointer">-5s</button>
                  <button @click.stop="adjustTime('end', 5)" class="px-1.5 py-0.5 text-[11px] bg-slate-800 rounded hover:bg-slate-700 cursor-pointer">+5s</button>
                </template>
                <button
                  @click.stop="setEndToStreamEnd"
                  class="px-2 py-0.5 text-[11px] bg-slate-800 text-sky-300 rounded hover:bg-slate-700 cursor-pointer"
                >
                  至结尾
                </button>
              </div>

              <button
                v-if="markStart !== null || markEnd !== null"
                @click="clearDraftSelection"
                class="px-2 py-1 rounded-lg text-[11px] text-slate-400 hover:text-rose-300 hover:bg-slate-800 cursor-pointer whitespace-nowrap"
                title="清空当前起止时间 (Esc)"
              >
                清空
              </button>
            </div>

            <div class="flex items-center gap-1.5 min-w-0 flex-1 justify-end flex-nowrap">
              <button
                @click="modalInitialQuery = ''; showGameModal = true"
                class="px-2.5 py-1.5 rounded-xl border text-xs font-medium flex items-center gap-1.5 transition cursor-pointer min-w-0 max-w-[180px] 2xl:max-w-[220px] flex-initial"
                :class="
                  selectedGame
                    ? 'bg-sky-500/15 border-sky-500 text-sky-200'
                    : 'bg-slate-950 border-slate-700 text-slate-200 hover:border-sky-500'
                "
                :title="
                  selectedGame
                    ? `${selectedGame.parent ? `${selectedGame.parent.name} · ` : ''}${selectedGame.name}`
                    : '③ 选择游戏 / MC整合包 / 环节'
                "
              >
                <Gamepad2 class="w-4 h-4 text-sky-400 shrink-0" />
                <span class="truncate min-w-0">
                  {{
                    selectedGame
                      ? `${selectedGame.parent ? `${selectedGame.parent.name} · ` : ''}${selectedGame.name}`
                      : '③ 选择游戏 / MC整合包 / 环节'
                  }}
                </span>
              </button>

              <!-- 气泡式快捷玩法模式标签（不撑高打标栏高度） -->
              <div
                v-if="selectedGame && selectedGameQuickTags.length > 0 && layoutPrefs.subTagMode === 'popover'"
                ref="subTagPopoverRef"
                class="relative shrink-0"
              >
                <button
                  @click.stop="showSubTagPopover = !showSubTagPopover"
                  class="px-2 py-1.5 rounded-xl border text-xs font-medium inline-flex items-center gap-1 cursor-pointer transition whitespace-nowrap"
                  :class="
                    segmentSubTag
                      ? 'bg-indigo-500/20 border-indigo-400 text-indigo-200'
                      : 'bg-slate-950 border-slate-700 text-slate-300 hover:border-indigo-400'
                  "
                  title="选择或自定义玩法模式子标签"
                >
                  <Tag class="w-3.5 h-3.5 text-indigo-300 shrink-0" />
                  <span class="max-w-[72px] truncate">{{ segmentSubTag ? `#${segmentSubTag}` : '标签' }}</span>
                </button>
                <div
                  v-if="showSubTagPopover"
                  @click.stop
                  class="absolute right-0 top-full mt-1.5 z-50 w-72 p-3 rounded-xl bg-slate-900/98 backdrop-blur-md border border-indigo-500/50 shadow-2xl space-y-2.5 text-xs"
                >
                  <div class="flex items-center justify-between text-[11px]">
                    <span class="text-indigo-300 font-semibold">🏷️ 快捷玩法模式（可选）</span>
                    <button
                      v-if="segmentSubTag"
                      @click="segmentSubTag = ''"
                      class="text-slate-400 hover:text-rose-300 cursor-pointer"
                    >
                      清空
                    </button>
                  </div>
                  <div class="flex flex-wrap gap-1.5">
                    <button
                      v-for="tag in selectedGameQuickTags"
                      :key="tag"
                      @click="segmentSubTag = segmentSubTag === tag ? '' : tag; showSubTagPopover = false"
                      class="px-2.5 py-0.5 rounded-full border transition cursor-pointer"
                      :class="
                        segmentSubTag === tag
                          ? 'bg-indigo-500 text-white border-indigo-400 font-bold'
                          : 'bg-indigo-500/10 border-indigo-500/30 text-indigo-200 hover:bg-indigo-500/20'
                      "
                    >
                      #{{ tag }}
                    </button>
                  </div>
                  <input
                    v-model="segmentSubTag"
                    type="text"
                    placeholder="或自定义模式标签..."
                    class="w-full px-2.5 py-1 rounded-lg bg-slate-950 border border-slate-700 text-xs text-slate-200 focus:outline-none focus:border-indigo-400"
                  />
                </div>
              </div>

              <input
                v-model="segmentNote"
                type="text"
                placeholder="备注(可选)"
                class="w-20 2xl:w-24 shrink-0 px-2 py-1.5 rounded-xl bg-slate-950 border border-slate-800 text-xs text-slate-200 focus:outline-none focus:border-sky-500"
              />

              <button
                @click="submitSegment"
                :disabled="submitting || markStart === null || markEnd === null"
                class="px-3 py-1.5 rounded-xl bg-sky-600 hover:bg-sky-500 disabled:opacity-40 text-xs font-bold text-white flex items-center gap-1.5 cursor-pointer shadow-lg shadow-sky-600/20 shrink-0 whitespace-nowrap"
              >
                <Scissors class="w-3.5 h-3.5 shrink-0" />
                <span>提交此片段</span>
              </button>
            </div>
          </div>

          <!-- 独立占行模式下的快捷玩法模式标签条 -->
          <div
            v-if="selectedGame && selectedGameQuickTags.length > 0 && layoutPrefs.subTagMode === 'inline_row'"
            class="mt-2 pt-2 border-t border-slate-800/80 flex flex-wrap items-center gap-1.5 text-xs"
          >
            <span class="text-indigo-300 font-medium">🏷️ 快捷玩法模式（可选）：</span>
            <button
              v-for="tag in selectedGameQuickTags"
              :key="tag"
              @click="segmentSubTag = segmentSubTag === tag ? '' : tag"
              class="px-2.5 py-1 rounded-full border transition cursor-pointer"
              :class="
                segmentSubTag === tag
                  ? 'bg-indigo-500 text-white border-indigo-400 font-bold'
                  : 'bg-indigo-500/10 border-indigo-500/30 text-indigo-200 hover:bg-indigo-500/20'
              "
            >
              #{{ tag }}
            </button>
            <input
              v-model="segmentSubTag"
              type="text"
              placeholder="或自定义模式标签..."
              class="w-32 px-2 py-0.5 rounded-full bg-slate-950 border border-slate-700 text-[11px] text-slate-200 focus:outline-none focus:border-indigo-400"
            />
          </div>

          <!-- 经典两行模式下的步长与聚焦控制条 -->
          <div
            v-if="layoutPrefs.markBarMode === 'two_rows'"
            class="pt-2 border-t border-slate-800 flex flex-wrap lg:flex-nowrap items-center justify-between gap-2 text-xs"
          >
            <div class="flex items-center gap-1.5 shrink-0 whitespace-nowrap">
              <span class="text-slate-400">
                <span class="hidden 2xl:inline">全景网格</span>步长：
              </span>
              <button
                v-for="opt in [
                  { label: '粗筛 (3分钟)', sec: 180 },
                  { label: '中筛 (1分钟)', sec: 60 },
                  { label: '细筛 (20秒)', sec: 20 },
                ]"
                :key="opt.sec"
                @click="switchSampleInterval(opt.sec)"
                class="px-2.5 py-1 rounded-md transition cursor-pointer whitespace-nowrap"
                :class="
                  sampleIntervalSec === opt.sec
                    ? 'bg-sky-500/20 text-sky-300 font-semibold'
                    : 'bg-slate-800/70 text-slate-400 hover:text-slate-200'
                "
              >
                {{ opt.label }}
              </button>
            </div>

            <!-- 选中聚焦片段快捷联动控制条 -->
            <div
              v-if="lockedItem"
              class="flex items-center gap-1.5 px-2 py-1 rounded-lg bg-slate-950/90 border min-w-0 flex-nowrap overflow-hidden"
              :style="{ borderColor: `${lockedItem.game_color}99` }"
            >
              <span
                class="w-2 h-2 rounded-full shrink-0"
                :style="{ backgroundColor: lockedItem.game_color }"
              />
              <span
                class="text-slate-100 font-semibold truncate min-w-0 max-w-[110px] 2xl:max-w-[160px]"
                :title="lockedItem.game_name"
              >
                {{ lockedItem.game_name }}
              </span>
              <span class="font-mono text-[11px] text-slate-400 shrink-0 whitespace-nowrap">
                {{ formatTimestamp(lockedItem.start_time) }}~{{ formatTimestamp(lockedItem.end_time) }}
              </span>
              <button
                @click="scrollToTimestampFrame(lockedItem.start_time)"
                class="px-1.5 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-[11px] text-emerald-300 cursor-pointer shrink-0 whitespace-nowrap"
                title="滚动雪碧图至段首"
              >
                段首
              </button>
              <button
                @click="scrollToTimestampFrame(lockedItem.end_time)"
                class="px-1.5 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-[11px] text-amber-300 cursor-pointer shrink-0 whitespace-nowrap"
                title="滚动雪碧图至段尾"
              >
                段尾
              </button>
              <button
                @click="toggleFocusOnlySelected"
                class="px-2 py-0.5 rounded text-[11px] inline-flex items-center gap-1 transition cursor-pointer shrink-0 whitespace-nowrap"
                :class="
                  focusOnlySelected
                    ? 'bg-sky-600 text-white font-semibold'
                    : 'bg-slate-800 hover:bg-slate-700 text-slate-300'
                "
                title="只展示本段及前后 3 分钟边界画面，方便精准核对切点"
              >
                <Filter class="w-3 h-3 shrink-0" />
                <span>{{ focusOnlySelected ? '显示全部' : '仅看本段±3m' }}</span>
              </button>
              <button
                @click="clearFocusedItem"
                class="p-0.5 rounded text-slate-400 hover:text-white hover:bg-slate-800 cursor-pointer shrink-0"
                title="取消选中聚焦 (Esc)"
              >
                <X class="w-3.5 h-3.5" />
              </button>
            </div>
          </div>

          <!-- 操作反馈 Toast 浮层（置于末尾且不占文档流高度，避免弹出/消失时把下方雪碧图顶动） -->
          <div
            v-if="toastMsg"
            class="absolute left-3 right-3 top-full !mt-1.5 z-30 flex items-center justify-between gap-2 px-3 py-1.5 rounded-lg bg-slate-950/95 backdrop-blur-md border border-slate-700/80 shadow-lg text-xs"
          >
            <span class="truncate" :class="toastMsg.type === 'warn' ? 'text-rose-300' : 'text-sky-300'">
              {{ toastMsg.text }}
            </span>
            <button
              v-if="markStart !== null || markEnd !== null"
              @click="clearDraftSelection"
              class="text-slate-400 hover:text-rose-300 cursor-pointer shrink-0"
            >
              清空 (Esc)
            </button>
          </div>
        </div>

        <!-- 缩略图独立滚动容器（桌面端内部滚动，顶部场次栏/总时间轴/打标栏常驻不滚走） -->
        <div
          ref="spriteScrollRef"
          @scroll.passive="handleSpritePaneScroll"
          class="space-y-4 xl:flex-1 xl:min-h-0 xl:overflow-y-auto xl:pr-1 [overflow-anchor:none]"
        >
        <!-- 嵌入式播放器精确核对 -->
        <div v-if="showEmbedPlayer && video" class="rounded-2xl bg-slate-900 border border-slate-800 overflow-hidden">
          <div class="px-4 py-2 bg-slate-950 flex flex-wrap items-center justify-between gap-2 text-xs">
            <div class="flex flex-wrap items-center gap-x-2.5 gap-y-1 text-slate-300">
              <span>
                精细秒数播放器 · 已定位至
                <strong class="text-sky-400 font-mono">
                  <template v-if="embedSourceLabel">{{ embedSourceLabel }} · </template>P{{ embedPage }} {{ formatTimestamp(embedLocalSec) }}
                </strong>
              </span>
              <span class="text-slate-700">|</span>
              <span class="inline-flex items-center gap-1 text-[11px] text-slate-400">
                <span>{{ video.source_type === 'third_party' ? '第三方录播来源：' : '官方回放：' }}</span>
                <a
                  v-if="buildBiliSpaceLink(video.owner_mid, video.owner_name)"
                  :href="buildBiliSpaceLink(video.owner_mid, video.owner_name)"
                  target="_blank"
                  rel="noopener noreferrer"
                  referrerpolicy="no-referrer"
                  class="text-sky-300 hover:text-sky-200 hover:underline inline-flex items-center gap-0.5 font-medium"
                >
                  <span>UP {{ video.owner_name }}</span>
                  <ExternalLink class="w-3 h-3 opacity-75" />
                </a>
                <span v-else class="text-slate-200">UP {{ video.owner_name }}</span>
              </span>
              <a
                :href="buildBiliVideoLink({ bvid: embedBvid || video.bvid, aid: embedAid ?? video.aid, cid: embedCid, page: embedPage, startSec: embedLocalSec })"
                :target="biliTarget"
                rel="noopener noreferrer"
                referrerpolicy="no-referrer"
                class="text-[11px] text-slate-400 hover:text-sky-300 inline-flex items-center gap-0.5"
              >
                <span>在 B站打开原视频</span>
                <ExternalLink class="w-3 h-3 opacity-75" />
              </a>
            </div>
            <button @click="showEmbedPlayer = false" class="text-slate-400 hover:text-white cursor-pointer">收起播放器</button>
          </div>
          <iframe
            :src="`https://player.bilibili.com/player.html?bvid=${embedBvid || video.bvid}&cid=${embedCid}&page=${embedPage}&t=${embedLocalSec}&autoplay=1`"
            class="w-full aspect-video border-0"
            allowfullscreen
          />
        </div>

        <!-- 加载状态 -->
        <div v-if="loadingTimeline" class="py-20 text-center text-slate-400 flex flex-col items-center gap-2">
          <Loader2 class="w-7 h-7 animate-spin text-sky-400" />
          <span class="text-sm">正在加载全分P缩略图...</span>
        </div>

        <div v-else-if="loadError" class="p-8 rounded-2xl bg-rose-950/30 border border-rose-800/50 text-center text-sm text-rose-300">
          {{ loadError }}
        </div>

        <div
          v-else-if="timeline && coarseFrames.length === 0"
          class="p-8 rounded-2xl bg-slate-900/90 border border-slate-800 text-center space-y-3"
        >
          <template v-if="!bridgeAvailableNow">
            <p class="text-sm font-semibold text-slate-200">
              本场雪碧图暂未入库，需要油猴伴侣脚本首次拉取
            </p>
            <p class="text-xs text-slate-400">
              未检测到油猴伴侣脚本。安装并启用后拉取一次将自动缓存至站点，后续所有访客（含无油猴/手机端）均可直接秒开。
            </p>
            <div class="flex items-center justify-center gap-2 pt-1">
              <a
                :href="USERSCRIPT_INSTALL_URL"
                target="_blank"
                rel="noopener"
                class="px-3.5 py-1.5 rounded-lg bg-violet-600 hover:bg-violet-500 text-xs font-semibold text-white"
              >
                安装 / 更新油猴脚本
              </a>
              <button
                @click="loadWorkspace(true)"
                class="px-3.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-200 cursor-pointer"
              >
                重新检测
              </button>
            </div>
          </template>
          <template v-else-if="shotFetchDiagnostics?.rateLimited412">
            <p class="text-sm font-semibold text-amber-300">
              油猴已连接，但 B 站雪碧图接口触发临时风控 (HTTP 412)
            </p>
            <p class="text-xs text-slate-400">
              油猴伴侣脚本工作正常，但当前网络访问 B 站 <code class="text-slate-300">/x/player/videoshot</code> 被 B 站防火墙暂时拦截。可先打开一次 B 站原视频页或稍等片刻后点击「重新拉取」（拉通一次后会自动入库缓存，无需再次请求 B 站）。
            </p>
            <div class="flex items-center justify-center gap-2 pt-1">
              <a
                v-if="video"
                :href="buildBiliVideoLink({ bvid: video.bvid })"
                :target="biliTarget"
                rel="noopener"
                class="px-3.5 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-xs font-semibold text-white"
              >
                打开 B 站原视频页
              </a>
              <button
                @click="loadWorkspace(true)"
                class="px-3.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-200 cursor-pointer"
              >
                重新拉取
              </button>
            </div>
          </template>
          <template v-else-if="shotFetchDiagnostics?.lastError">
            <p class="text-sm font-semibold text-rose-300">
              油猴已连接，但拉取 B 站雪碧图失败
            </p>
            <p class="text-xs text-slate-400">
              失败原因：{{ shotFetchDiagnostics.lastError }}
            </p>
            <div class="flex items-center justify-center gap-2 pt-1">
              <button
                @click="loadWorkspace(true)"
                class="px-3.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-200 cursor-pointer"
              >
                重新拉取
              </button>
            </div>
          </template>
          <template v-else>
            <p class="text-sm font-semibold text-slate-200">
              该视频暂未生成 B 站雪碧图缩略图
            </p>
            <p class="text-xs text-slate-400">
              油猴脚本已连接并完成了拉取，但 B 站暂未返回该视频的分 P 缩略图数据。
            </p>
            <div class="flex items-center justify-center gap-2 pt-1">
              <button
                @click="loadWorkspace(true)"
                class="px-3.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-200 cursor-pointer"
              >
                重新拉取
              </button>
            </div>
          </template>
        </div>

        <!-- 部分分P因 B 站 412 限流未加载完时的轻量补拉提示条 -->
        <div
          v-if="timeline && coarseFrames.length > 0 && shotFetchDiagnostics && shotFetchDiagnostics.failedParts > 0"
          class="px-3.5 py-2 rounded-xl bg-amber-950/35 border border-amber-500/35 flex flex-wrap items-center justify-between gap-2 text-xs text-amber-200"
        >
          <span>
            已加载 {{ shotFetchDiagnostics.okParts }}/{{ shotFetchDiagnostics.totalParts }} 个分 P 的雪碧图，其余 {{ shotFetchDiagnostics.failedParts }} 个分 P 因
            {{ shotFetchDiagnostics.rateLimited412 ? 'B 站临时风控 (HTTP 412)' : '请求失败' }}暂缺。
          </span>
          <button
            @click="loadWorkspace(true)"
            class="px-2.5 py-1 rounded-lg bg-amber-500/20 hover:bg-amber-500/30 border border-amber-400/40 text-amber-100 font-medium cursor-pointer"
          >
            仅补拉缺失分 P
          </button>
        </div>

        <!-- 全分P连续全景缩略图网格（与右侧共享时间轴 & 顶部总时间轴三方高亮联动） -->
        <div
          v-if="timeline && coarseFrames.length > 0 && !loadingTimeline && !loadError"
          ref="thumbGridRef"
          class="grid [overflow-anchor:none]"
          :class="[spriteGridColsClass, spriteGridGapClass]"
        >
          <div
            v-for="(frame, idx) in visibleCoarseFrames"
            :key="frame.global_index"
            :id="`sprite-frame-${frame.global_index}`"
            :data-stream-ts="frame.stream_ts"
            @mouseenter="onCardMouseEnter(frame.global_index, $event)"
            @mouseleave="scheduleClosePopover"
            @click="selectStreamTimestamp(frame.stream_ts)"
            class="group relative border-2 transition-all duration-150 cursor-pointer bg-slate-900"
            :class="[
              isDenseSpriteGrid ? 'rounded-lg' : 'rounded-xl',
              anchorFlashFrameIdx === frame.global_index
                ? 'border-cyan-300 ring-4 ring-cyan-400/70 shadow-[0_0_24px_rgba(34,211,238,0.65)] z-20'
                : hoveredCardIdx === frame.global_index
                  ? 'border-sky-400 ring-2 ring-sky-400/40'
                  : isInDraftSelection(frame.stream_ts)
                    ? 'border-sky-400 ring-2 ring-sky-500/30'
                    : isFrameInFocusedRange(idx)
                      ? 'z-10'
                      : 'border-slate-800 hover:border-sky-500/70',
              lockedItem && !focusOnlySelected && !isFrameInFocusedRange(idx) && hoveredCardIdx !== frame.global_index && anchorFlashFrameIdx !== frame.global_index
                ? 'opacity-40 hover:opacity-100'
                : 'opacity-100',
            ]"
            :style="
              isFrameInFocusedRange(idx) && focusFrameBounds && !isInDraftSelection(frame.stream_ts) && hoveredCardIdx !== frame.global_index
                ? {
                    borderColor: focusFrameBounds.color,
                    boxShadow: `0 0 0 2px ${focusFrameBounds.color}44`,
                  }
                : undefined
            "
          >
            <span
              v-if="idx === 0 || visibleCoarseFrames[idx - 1].page !== frame.page || visibleCoarseFrames[idx - 1].bvid !== frame.bvid"
              :id="`part-anchor-${frame.bvid || ''}-${frame.page}`"
              class="sr-only"
            />
            <div class="overflow-hidden" :class="isDenseSpriteGrid ? 'rounded-[6px]' : 'rounded-[10px]'">
              <SpriteThumb
                :frame="frame"
                :sheet-url="timeline.sheets[frame.sheet_index]"
                :img-x-len="frame.img_x_len"
                :img-y-len="frame.img_y_len"
              >
                <div
                  class="w-full h-full flex flex-col justify-between bg-gradient-to-t from-black/85 via-transparent to-black/45"
                  :class="isDenseSpriteGrid ? 'p-1' : 'p-1.5'"
                >
                  <div class="flex items-center justify-between gap-0.5">
                    <!-- 已设为起点/终点 > 聚焦段首/段尾 > 分P路标 -->
                    <span
                      v-if="markStart !== null && Math.abs(frame.stream_ts - markStart) < 3"
                      class="rounded bg-emerald-500 font-bold text-slate-950 shadow leading-tight"
                      :class="isDenseSpriteGrid ? 'px-1 py-0 text-[9px]' : 'px-1.5 py-0.5 text-[10px]'"
                    >
                      ● 起点
                    </span>
                    <span
                      v-else-if="markEnd !== null && Math.abs(frame.stream_ts - markEnd) < 3"
                      class="rounded bg-amber-400 font-bold text-slate-950 shadow leading-tight"
                      :class="isDenseSpriteGrid ? 'px-1 py-0 text-[9px]' : 'px-1.5 py-0.5 text-[10px]'"
                    >
                      ■ 终点
                    </span>
                    <span
                      v-else-if="focusFrameBounds && idx === focusFrameBounds.startIdx"
                      class="rounded font-bold text-white shadow leading-tight"
                      :class="isDenseSpriteGrid ? 'px-1 py-0 text-[9px]' : 'px-1.5 py-0.5 text-[10px]'"
                      :style="{ backgroundColor: focusFrameBounds.color }"
                    >
                      ▶ 段首
                    </span>
                    <span
                      v-else-if="focusFrameBounds && idx === focusFrameBounds.endIdx && focusFrameBounds.endIdx !== focusFrameBounds.startIdx"
                      class="rounded font-bold text-white shadow leading-tight"
                      :class="isDenseSpriteGrid ? 'px-1 py-0 text-[9px]' : 'px-1.5 py-0.5 text-[10px]'"
                      :style="{ backgroundColor: focusFrameBounds.color }"
                    >
                      ■ 段尾
                    </span>
                    <span
                      v-else
                      class="rounded bg-slate-950/85 font-mono text-amber-300 border border-amber-500/30 leading-tight truncate"
                      :class="isDenseSpriteGrid ? 'px-1 py-0 text-[9px]' : 'px-1.5 py-0.5 text-[10px]'"
                    >
                      <template v-if="isCompositeOfficial && frame.source_label">{{ shortSlotLabel(frame.source_label) }}·</template>P{{ frame.page }}<template v-if="!isDenseSpriteGrid"> · {{ formatTimestamp(frame.local_ts) }}</template>
                    </span>

                    <!-- 悬停显式三联快捷按钮：[设为起点] [设为终点] [细筛] [核对] -->
                    <div class="opacity-0 group-hover:opacity-100 flex items-center gap-0.5 transition shrink-0">
                      <button
                        @click.stop="setExplicitStart(frame.stream_ts)"
                        class="rounded bg-emerald-600 hover:bg-emerald-500 font-bold text-white shadow cursor-pointer leading-tight"
                        :class="isDenseSpriteGrid ? 'px-1 py-0 text-[9px]' : 'px-1.5 py-0.5 text-[10px]'"
                        title="将这一秒设为片段起点"
                      >
                        {{ isDenseSpriteGrid ? '起' : '设起点' }}
                      </button>
                      <button
                        @click.stop="setExplicitEnd(frame.stream_ts)"
                        class="rounded bg-amber-500 hover:bg-amber-400 font-bold text-slate-950 shadow cursor-pointer leading-tight"
                        :class="isDenseSpriteGrid ? 'px-1 py-0 text-[9px]' : 'px-1.5 py-0.5 text-[10px]'"
                        title="将这一秒设为片段终点"
                      >
                        {{ isDenseSpriteGrid ? '终' : '设终点' }}
                      </button>
                      <button
                        v-if="sampleIntervalSec > 20"
                        @click.stop="switchSampleInterval(20, frame.stream_ts, $event)"
                        class="rounded bg-cyan-500/90 hover:bg-cyan-400 font-bold text-slate-950 flex items-center shadow cursor-pointer"
                        :class="isDenseSpriteGrid ? 'p-0.5' : 'px-1.5 py-0.5 text-[10px]'"
                        title="以此帧为时间锚点原地展开细筛 (20秒)"
                      >
                        <ZoomIn :class="isDenseSpriteGrid ? 'w-2.5 h-2.5' : 'w-3 h-3'" />
                      </button>
                      <button
                        @click.stop="previewFrameInPlayer(frame)"
                        class="rounded bg-slate-950/90 text-sky-300 hover:bg-sky-600 hover:text-white flex items-center cursor-pointer"
                        :class="isDenseSpriteGrid ? 'p-0.5' : 'px-1.5 py-0.5 text-[10px]'"
                        title="唤起播放器精确核对"
                      >
                        <Tv :class="isDenseSpriteGrid ? 'w-2.5 h-2.5' : 'w-3 h-3'" />
                      </button>
                    </div>
                  </div>

                  <div class="flex items-center justify-between gap-1">
                    <span
                      class="rounded bg-black/80 font-mono font-bold text-white leading-tight shrink-0"
                      :class="isDenseSpriteGrid ? 'px-1 py-0 text-[10px]' : 'px-1.5 py-0.5 text-xs'"
                    >
                      {{ formatTimestamp(frame.stream_ts) }}
                    </span>

                    <span
                      v-if="findActiveItemAt(frame.stream_ts)"
                      class="rounded font-medium text-white truncate leading-tight"
                      :class="isDenseSpriteGrid ? 'px-1 py-0 text-[9px] max-w-[76px]' : 'px-1.5 py-0.5 text-[10px] max-w-[115px]'"
                      :style="{ backgroundColor: findActiveItemAt(frame.stream_ts)?.game_color || '#3b82f6' }"
                    >
                      <template v-if="findActiveItemAt(frame.stream_ts)?.origin === 'ai'">✦ </template>{{ findActiveItemAt(frame.stream_ts)?.game_name }}
                    </span>
                  </div>
                </div>
              </SpriteThumb>
            </div>
          </div>
        </div>
        </div>
      </div>

      <!-- 右侧栏：统一本场共享时间轴（动态宽列，封面做渐变背景，仅列表区单层滚动） -->
      <aside
        v-if="layoutPrefs.sidebarWidth !== 'hidden'"
        class="shrink-0 rounded-2xl bg-slate-900 border border-slate-800 p-3 flex flex-col gap-2 overflow-hidden xl:min-h-0 xl:h-full transition-all"
        :class="sidebarWidthClass"
      >
        <div class="shrink-0 flex items-center justify-between gap-2">
          <div class="flex items-center gap-1.5 min-w-0">
            <h2 class="text-sm font-bold text-slate-100 truncate">共享时间轴 ({{ unifiedItems.length }})</h2>
          </div>
          <button
            @click="copyCurrentVideoCommentTimeline"
            :disabled="effectiveTimelineItems.length === 0"
            class="px-2 py-1 rounded-lg bg-emerald-600/20 border border-emerald-500/40 hover:bg-emerald-600/30 disabled:opacity-40 text-[11px] font-medium text-emerald-300 flex items-center gap-1 shrink-0 cursor-pointer"
            title="自动按当前视频源的偏移量与分P结构生成评论区指路轴"
          >
            <Check v-if="copiedTimeline" class="w-3 h-3" />
            <Copy v-else class="w-3 h-3" />
            {{ copiedTimeline ? '已复制!' : '复制指路轴' }}
          </button>
        </div>

        <!-- AI / 视觉分析运行中或失败的紧凑内联状态条 -->
        <div
          v-if="aiJob && aiJob.status === 'running'"
          class="p-2.5 rounded-xl bg-violet-950/40 border border-violet-500/35 space-y-1.5"
        >
          <div class="flex items-center justify-between text-xs text-violet-200">
            <span class="inline-flex items-center gap-1.5 truncate">
              <Loader2 class="w-3.5 h-3.5 animate-spin text-violet-400 shrink-0" />
              <span class="truncate">{{ aiJob.stage || '正在自动分段...' }}</span>
            </span>
            <span class="font-mono font-bold shrink-0">{{ aiJob.progress }}%</span>
          </div>
          <div class="h-1.5 rounded-full bg-slate-950 overflow-hidden border border-slate-800">
            <div
              class="h-full bg-gradient-to-r from-violet-500 to-sky-400 transition-all duration-500"
              :style="{ width: `${Math.max(8, aiJob.progress)}%` }"
            />
          </div>
        </div>
        <div
          v-else-if="aiJob && aiJob.status === 'failed'"
          class="p-2.5 rounded-xl bg-rose-950/40 border border-rose-500/35 text-xs text-rose-200"
        >
          自动分段未完成：{{ aiJob.error_msg || '未知错误' }}
        </div>

        <!-- 管理员对 AI/视觉条目的紧凑批量动作条 -->
        <div
          v-if="isAdminMode && pendingAIDrafts.length > 0"
          class="flex flex-wrap items-center gap-1.5 p-2 rounded-xl bg-slate-950/75 border border-violet-500/25"
        >
          <button
            @click="adoptAIDrafts()"
            :disabled="adoptingAI"
            class="px-2.5 py-1 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-[11px] font-semibold text-white inline-flex items-center gap-1 cursor-pointer"
          >
            <Loader2 v-if="adoptingAI" class="w-3 h-3 animate-spin" />
            <CheckCheck v-else class="w-3 h-3" />
            <span>{{ adoptingAI ? '入库中...' : `采纳全部 (${pendingAIDrafts.length})` }}</span>
          </button>
          <button
            v-if="highConfPendingDrafts.length > 0 && highConfPendingDrafts.length < pendingAIDrafts.length"
            @click="adoptAIDrafts(undefined, 75)"
            :disabled="adoptingAI"
            class="px-2 py-1 rounded-lg bg-sky-600/20 border border-sky-500/40 hover:bg-sky-600/30 text-[11px] text-sky-200 cursor-pointer"
          >
            高置信 ({{ highConfPendingDrafts.length }})
          </button>
          <button
            @click="triggerAIAnalysis()"
            :disabled="isAIRunning"
            class="px-2 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 disabled:opacity-50 text-[11px] text-violet-300 inline-flex items-center gap-1 cursor-pointer"
          >
            <Wand2 class="w-3 h-3" />
            <span>AI 重跑</span>
          </button>
        </div>

        <!-- 存在重叠/备选记录时的显式提示条（避免“提交了看起来没效果”的困惑） -->
        <button
          v-if="hiddenCompetingCount > 0 && !showAllVersions"
          @click="showAllVersions = true"
          class="w-full px-3 py-2 rounded-xl bg-amber-500/15 hover:bg-amber-500/25 border border-amber-500/40 text-left text-xs text-amber-200 flex items-center justify-between gap-2 transition cursor-pointer"
        >
          <span class="truncate">
            本场另有 <strong>{{ hiddenCompetingCount }}</strong> 条重叠/备选提交记录
          </span>
          <span class="text-[11px] font-semibold text-amber-300 shrink-0 underline">
            展开全部
          </span>
        </button>

        <div class="flex items-center justify-between gap-2 text-xs text-slate-400">
          <label class="flex items-center gap-1.5 cursor-pointer select-none">
            <input v-model="showAllVersions" type="checkbox" class="rounded border-slate-700 bg-slate-950" />
            <span>
              显示重叠备选 / 被覆盖版本<template v-if="hiddenCompetingCount > 0"> ({{ hiddenCompetingCount }})</template>
            </span>
          </label>
          <button
            v-if="lockedItem"
            @click="clearFocusedItem"
            class="text-[11px] text-sky-400 hover:underline cursor-pointer shrink-0"
          >
            取消聚焦
          </button>
        </div>

        <div v-if="unifiedItems.length === 0" class="py-10 text-center text-xs text-slate-400 leading-relaxed">
          本场直播还没有任何游戏标记。<br />
          点击上方总时间轴或左侧缩略图即可设起止点完成首标。
        </div>

        <div v-else class="space-y-2 max-h-[68vh] xl:max-h-none xl:flex-1 xl:min-h-0 overflow-y-auto pr-1">
          <div
            v-for="item in unifiedItems"
            :key="item.key"
            :id="`sidebar-item-${item.key}`"
            @click="selectTimelineItem(item, { scrollSprites: true })"
            @mouseenter="hoveredItemKey = item.key"
            @mouseleave="hoveredItemKey = null"
            class="group/card relative overflow-hidden rounded-xl border-l-4 border transition cursor-pointer"
            :class="[
              layoutPrefs.cardPadding === 'compact' ? 'p-2' : 'p-2.5',
              selectedItemKey === item.key
                ? 'bg-slate-800/90 border-sky-400/70 ring-1 ring-sky-400/40 shadow-lg'
                : hoveredItemKey === item.key
                  ? 'bg-slate-800/70 border-slate-700'
                  : item.is_unconfirmed
                    ? 'bg-amber-950/20 border-amber-500/35 hover:border-amber-400/60'
                    : item.adopted
                      ? 'bg-slate-950/90 border-slate-800 hover:border-slate-700'
                      : 'bg-slate-950/40 border-dashed border-slate-800/70 opacity-70',
            ]"
            :style="{ borderLeftColor: item.game_color }"
          >
            <!-- 封面背景图 + 左侧深色渐变遮罩（右侧透出封面，左侧保证文字高对比度） -->
            <template v-if="item.header_image">
              <img
                :src="item.header_image"
                @error="(e) => { const img = e.target as HTMLImageElement; img.style.display = 'none' }"
                alt=""
                aria-hidden="true"
                class="pointer-events-none select-none absolute inset-0 w-full h-full object-cover object-center transition-transform duration-300 group-hover/card:scale-105"
                :class="selectedItemKey === item.key ? 'opacity-45' : 'opacity-35 group-hover/card:opacity-45'"
              />
              <div
                aria-hidden="true"
                class="pointer-events-none absolute inset-0 bg-gradient-to-r from-slate-950/95 via-slate-950/80 to-slate-950/35"
              />
              <div
                aria-hidden="true"
                class="pointer-events-none absolute inset-0 bg-gradient-to-t from-slate-950/85 via-transparent to-slate-950/25"
              />
            </template>

            <div class="relative z-10 space-y-1.5">
              <div class="flex items-start justify-between gap-1.5">
                <div class="min-w-0 flex-1">
                  <div class="flex items-center gap-1 min-w-0 flex-nowrap">
                    <span
                      v-if="item.parent_name"
                      class="px-1.5 py-0.2 rounded bg-emerald-950/80 text-[10px] text-emerald-300 border border-emerald-500/35 shrink-0 max-w-[72px] truncate"
                      :title="item.parent_name"
                    >
                      {{ item.parent_name }}
                    </span>
                    <span
                      class="font-semibold text-[13px] text-white drop-shadow-[0_1px_2px_rgba(0,0,0,0.8)] truncate min-w-0 flex-1"
                      :title="item.game_name"
                    >
                      {{ item.game_name }}
                    </span>
                    <span
                      v-if="item.sub_tag"
                      class="px-1.5 py-0.2 rounded bg-indigo-950/80 text-[10px] text-indigo-200 border border-indigo-500/40 shrink-0 max-w-[72px] truncate"
                      :title="item.sub_tag"
                    >
                      #{{ item.sub_tag }}
                    </span>
                    <Lock v-if="item.locked" class="w-3 h-3 text-amber-400 shrink-0" />
                  </div>

                  <!-- 来源与时间信息行 -->
                  <div class="mt-1 flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-[11px]">
                    <span class="font-mono text-slate-200 drop-shadow-[0_1px_2px_rgba(0,0,0,0.75)]">
                      {{ formatTimestamp(item.start_time) }}~{{ formatTimestamp(item.end_time) }}
                    </span>
                    <span class="text-slate-400">
                      {{ Math.max(1, Math.round((item.end_time - item.start_time) / 60)) }}m
                    </span>

                    <!-- 来源徽章：同类平权展示，仅以轻量标签区分人工与 AI/视觉 -->
                    <span
                      v-if="item.origin === 'human'"
                      class="px-1.5 py-0.2 rounded bg-sky-950/75 border border-sky-500/35 text-[10px] text-sky-300 backdrop-blur-[1px]"
                    >
                      {{ item.is_mine ? '人工·我的' : '人工' }}
                    </span>
                    <button
                      v-if="item.origin === 'human' && (item.competing_count || 0) > 0 && !showAllVersions"
                      @click.stop="showAllVersions = true"
                      class="px-1.5 py-0.2 rounded bg-amber-950/75 hover:bg-amber-900/80 border border-amber-500/45 text-[10px] font-medium text-amber-200 cursor-pointer"
                      title="此时间段存在多条提交记录，点击展开全部记录进行投票对比"
                    >
                      共 {{ (item.competing_count || 0) + 1 }} 条
                    </button>
                    <span
                      v-else
                      class="px-1.5 py-0.2 rounded border text-[10px] font-mono inline-flex items-center gap-0.5 backdrop-blur-[1px]"
                      :class="item.is_unconfirmed ? 'bg-amber-950/75 border-amber-500/45 text-amber-300' : confidenceBadgeClass(item.confidence ?? 0)"
                    >
                      <Bot class="w-2.5 h-2.5" />
                      <span>{{ item.is_unconfirmed ? '待认' : `${item.confidence ?? 0}%` }}</span>
                    </span>

                    <span
                      v-if="item.is_superseded"
                      class="px-1.5 py-0.2 rounded bg-slate-900/80 text-[10px] text-slate-400"
                    >
                      已被人工覆盖
                    </span>
                    <span
                      v-else-if="!item.adopted"
                      class="px-1.5 py-0.2 rounded bg-slate-900/80 text-[10px] text-slate-400"
                    >
                      候选版本
                    </span>
                  </div>

                  <!-- 自动映射当前视频源的 P几+秒数空降链接 -->
                  <div class="mt-0.5 flex flex-wrap items-center gap-1.5 text-[11px]">
                    <a
                      v-if="video && mapStreamTsToCurrentVideo(item.start_time).inRange"
                      @click.stop
                      :href="
                        buildBiliVideoLink({
                          bvid: mapStreamTsToCurrentVideo(item.start_time).bvid || video.bvid,
                          aid: mapStreamTsToCurrentVideo(item.start_time).aid ?? video.aid,
                          cid: mapStreamTsToCurrentVideo(item.start_time).cid,
                          page: mapStreamTsToCurrentVideo(item.start_time).page,
                          startSec: mapStreamTsToCurrentVideo(item.start_time).localSec,
                        })
                      "
                      :target="biliTarget"
                      rel="noopener noreferrer"
                      referrerpolicy="no-referrer"
                      class="font-mono text-sky-300 hover:text-sky-200 hover:underline inline-flex items-center gap-0.5 drop-shadow-[0_1px_2px_rgba(0,0,0,0.8)]"
                    >
                      <template v-if="isCompositeOfficial && mapStreamTsToCurrentVideo(item.start_time).sourceLabel">
                        {{ shortSlotLabel(mapStreamTsToCurrentVideo(item.start_time).sourceLabel) }}·
                      </template>P{{ mapStreamTsToCurrentVideo(item.start_time).page }}
                      {{ formatTimestamp(mapStreamTsToCurrentVideo(item.start_time).localSec) }}
                      <ExternalLink class="w-3 h-3" />
                    </a>
                    <span v-else class="text-rose-400/90">(超出当前源范围)</span>

                    <span v-if="item.note && item.origin === 'human'" class="text-amber-300/95 truncate">
                      {{ item.note }}
                    </span>
                  </div>
                </div>

                <!-- 右侧快捷投票（人工片段）或选中指示图标 -->
                <div v-if="item.origin === 'human' && item.segment" class="flex items-center gap-1 shrink-0" @click.stop>
                  <button
                    @click="handleVote(item.segment, 1)"
                    class="px-1.5 py-0.5 rounded-md bg-slate-950/75 hover:bg-emerald-500/25 border border-slate-700/80 text-[10px] text-slate-200 hover:text-emerald-300 flex items-center gap-0.5 cursor-pointer backdrop-blur-[2px]"
                  >
                    <ThumbsUp class="w-2.5 h-2.5" />
                    <span>{{ item.upvotes }}</span>
                  </button>
                  <button
                    @click="handleVote(item.segment, -1)"
                    class="px-1.5 py-0.5 rounded-md bg-slate-950/75 hover:bg-rose-500/25 border border-slate-700/80 text-[10px] text-slate-300 hover:text-rose-300 flex items-center gap-0.5 cursor-pointer backdrop-blur-[2px]"
                  >
                    <ThumbsDown class="w-2.5 h-2.5" />
                    <span>{{ item.downvotes }}</span>
                  </button>
                </div>
                <Crosshair
                  v-else
                  class="w-3.5 h-3.5 shrink-0 mt-0.5 transition"
                  :class="selectedItemKey === item.key ? 'text-sky-400' : 'text-slate-400/70'"
                />
              </div>

              <!-- 底部统一操作行：所有条目都支持定位段首/段尾与载入微调；AI 条目管理员可指定/采纳/忽略 -->
              <div
                class="pt-1.5 border-t border-white/10 flex flex-wrap items-center justify-between gap-1"
                @click.stop
              >
                <div class="flex flex-wrap items-center gap-1">
                  <button
                    @click="selectTimelineItem(item, { toggle: false, scrollSprites: true, targetEnd: false })"
                    class="px-1.5 py-0.5 rounded bg-slate-950/75 hover:bg-slate-800/90 border border-slate-700/80 text-[10px] text-slate-200 hover:text-emerald-300 cursor-pointer backdrop-blur-[2px]"
                    title="高亮并定位雪碧图到该段起点"
                  >
                    段首
                  </button>
                  <button
                    @click="selectTimelineItem(item, { toggle: false, scrollSprites: true, targetEnd: true })"
                    class="px-1.5 py-0.5 rounded bg-slate-950/75 hover:bg-slate-800/90 border border-slate-700/80 text-[10px] text-slate-200 hover:text-amber-300 cursor-pointer backdrop-blur-[2px]"
                    title="高亮并定位雪碧图到该段终点"
                  >
                    段尾
                  </button>
                  <button
                    @click="loadItemToManualEditor(item)"
                    class="px-1.5 py-0.5 rounded bg-slate-950/75 hover:bg-sky-600/35 border border-slate-700/80 hover:border-sky-500/50 text-[10px] text-sky-300 cursor-pointer backdrop-blur-[2px]"
                    :title="item.origin === 'human' && item.is_mine && !item.locked ? '载入左侧打标栏直接修改游戏或时间（本人提交自动原地更新）' : '将起止时间与游戏载入左侧打标栏微调并提交新版本'"
                  >
                    {{ item.origin === 'human' && item.is_mine && !item.locked ? '修改' : '微调' }}
                  </button>
                  <button
                    @click="openFeedbackModal(item)"
                    class="px-1.5 py-0.5 rounded bg-slate-950/75 hover:bg-amber-500/25 border border-slate-700/80 hover:border-amber-500/50 text-[10px] text-amber-300/95 cursor-pointer backdrop-blur-[2px]"
                    title="向管理员反馈此片段有误或存在争议"
                  >
                    反馈
                  </button>
                </div>

                <div v-if="item.origin === 'ai' && item.draft && isAdminMode" class="flex items-center gap-1">
                  <button
                    @click="openPickerForDraft(item.draft)"
                    class="px-1.5 py-0.5 rounded text-[10px] font-medium cursor-pointer"
                    :class="
                      item.is_unconfirmed
                        ? 'bg-amber-500 hover:bg-amber-400 text-slate-950 font-bold'
                        : 'bg-slate-900/85 hover:bg-slate-800 border border-slate-700/80 text-slate-200'
                    "
                  >
                    {{ item.is_unconfirmed ? '指定' : '换游戏' }}
                  </button>
                  <button
                    @click="dismissAIDraft(item.draft.id)"
                    class="px-1.5 py-0.5 rounded bg-slate-950/75 hover:bg-rose-950/80 border border-slate-700/80 text-[10px] text-slate-300 hover:text-rose-300 cursor-pointer"
                  >
                    忽略
                  </button>
                  <button
                    @click="adoptAIDrafts([item.draft.id])"
                    :disabled="adoptingAI || item.is_unconfirmed"
                    class="px-1.5 py-0.5 rounded bg-emerald-600/35 hover:bg-emerald-600/50 disabled:opacity-40 border border-emerald-500/50 text-[10px] font-semibold text-emerald-200 cursor-pointer disabled:cursor-not-allowed"
                  >
                    采纳
                  </button>
                </div>
              </div>
            </div>
          </div>
        </div>
      </aside>
    </div>

    <!-- 鼠标放上去自动浮现的「周边 9 帧精细选择器」（Teleport 到 body + 智能防边缘截断定位） -->
    <Teleport to="body">
      <div
        v-if="hoveredCardIdx !== null && timeline"
        :style="popoverStyle"
        @mouseenter="cancelClosePopover"
        @mouseleave="scheduleClosePopover"
        @click.stop
        class="fixed z-50 p-2.5 rounded-xl bg-slate-950/98 border border-sky-500/70 shadow-2xl space-y-1.5 overflow-y-auto"
      >
        <div class="flex items-center justify-between gap-2 text-[11px] text-sky-300 px-0.5">
          <span class="font-semibold truncate">
            周边精细帧（点图 = <strong :class="pickTarget === 'start' ? 'text-emerald-300' : 'text-amber-300'">{{ pickTarget === 'start' ? '【起点】' : '【终点】' }}</strong>，或点起/终）
          </span>
          <span class="font-mono text-slate-400 shrink-0">~6s/帧</span>
        </div>
        <div class="grid grid-cols-3 gap-1.5">
          <div
            v-for="sub in getFineNeighborhood(hoveredCardIdx)"
            :key="sub.global_index"
            @click.stop="selectStreamTimestamp(sub.stream_ts); closePopoverImmediately()"
            class="group/sub rounded-md overflow-hidden border transition cursor-pointer hover:scale-105 hover:z-10"
            :class="
              sub.global_index === hoveredCardIdx
                ? 'border-sky-400 ring-1 ring-sky-400/60'
                : 'border-slate-800 hover:border-amber-400'
            "
          >
            <SpriteThumb
              :frame="sub"
              :sheet-url="timeline.sheets[sub.sheet_index]"
              :img-x-len="sub.img_x_len"
              :img-y-len="sub.img_y_len"
            >
              <div class="w-full h-full flex flex-col justify-between p-1 bg-gradient-to-t from-black/85 via-transparent to-black/35">
                <div class="opacity-0 group-hover/sub:opacity-100 flex items-center justify-end gap-0.5 transition">
                  <button
                    @click.stop="setExplicitStart(sub.stream_ts); closePopoverImmediately()"
                    class="px-1 py-0.5 rounded bg-emerald-500 text-[9px] font-bold text-slate-950 leading-none cursor-pointer"
                  >
                    起
                  </button>
                  <button
                    @click.stop="setExplicitEnd(sub.stream_ts); closePopoverImmediately()"
                    class="px-1 py-0.5 rounded bg-amber-400 text-[9px] font-bold text-slate-950 leading-none cursor-pointer"
                  >
                    终
                  </button>
                </div>
                <div class="flex items-end justify-between">
                  <span class="text-[9px] font-mono text-amber-300">P{{ sub.page }}</span>
                  <span class="text-[10px] font-mono font-bold text-white">{{ formatTimestamp(sub.stream_ts) }}</span>
                </div>
              </div>
            </SpriteThumb>
          </div>
        </div>
      </div>
    </Teleport>

    <GamePickerModal
      :open="showGameModal"
      :initial-query="modalInitialQuery"
      :title-hints="sessionTitleGameHints"
      :selected-game-name="selectedGame?.name"
      @close="showGameModal = false; editingDraftForPicker = null"
      @select="handleGamePickedFromModal"
    />

    <!-- 纠错反馈弹窗（提交至管理员后台收件箱，不开放任何前端删除接口） -->
    <div
      v-if="showFeedbackModal"
      @click.self="showFeedbackModal = false"
      class="fixed inset-0 z-50 bg-black/75 backdrop-blur-xs flex items-center justify-center p-4"
    >
      <div class="w-full max-w-md rounded-2xl bg-slate-900 border border-slate-700 shadow-2xl p-5 space-y-4">
        <div class="flex items-center justify-between gap-2">
          <div class="flex items-center gap-2 text-amber-300 font-bold text-sm">
            <MessageSquareWarning class="w-4 h-4" />
            <span>提交纠错 / 问题反馈给管理员</span>
          </div>
          <button
            @click="showFeedbackModal = false"
            class="p-1 rounded-lg hover:bg-slate-800 text-slate-400 hover:text-slate-200 cursor-pointer"
          >
            <X class="w-4 h-4" />
          </button>
        </div>

        <div
          v-if="feedbackForm.context_label"
          class="px-3 py-2 rounded-xl bg-slate-950 border border-slate-800 text-xs text-slate-300 truncate"
        >
          关联对象：{{ feedbackForm.context_label }}
        </div>

        <div class="space-y-1.5">
          <div class="text-xs text-slate-400">问题类型</div>
          <div class="grid grid-cols-2 gap-1.5">
            <button
              v-for="opt in [
                { val: 'wrong_game', label: '游戏名称有误' },
                { val: 'wrong_time', label: '起止时间不准' },
                { val: 'split_session', label: '断播/场次需合并' },
                { val: 'other', label: '其他异常/建议' },
              ]"
              :key="opt.val"
              @click="feedbackForm.category = opt.val as any"
              class="px-2.5 py-1.5 rounded-lg border text-xs font-medium transition cursor-pointer"
              :class="
                feedbackForm.category === opt.val
                  ? 'bg-amber-500/20 border-amber-400 text-amber-200'
                  : 'bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200'
              "
            >
              {{ opt.label }}
            </button>
          </div>
        </div>

        <div class="space-y-1.5">
          <label class="block text-xs text-slate-400">具体说明（如正确的游戏名或时间段）</label>
          <textarea
            v-model="feedbackForm.message"
            rows="3"
            maxlength="500"
            placeholder="例如：第一段 00:00~01:00 实际玩的是 Path of Exile 2，不是无畏契约..."
            class="w-full px-3 py-2 rounded-xl bg-slate-950 border border-slate-700 text-xs text-slate-100 focus:outline-none focus:border-amber-400 resize-none"
          />
        </div>

        <div class="flex items-center justify-end gap-2 pt-1">
          <button
            @click="showFeedbackModal = false"
            class="px-3.5 py-2 rounded-xl bg-slate-800 hover:bg-slate-700 text-xs text-slate-300 cursor-pointer"
          >
            取消
          </button>
          <button
            @click="submitFeedbackReport"
            :disabled="submittingFeedback"
            class="px-4 py-2 rounded-xl bg-amber-500 hover:bg-amber-400 disabled:opacity-50 text-xs font-bold text-slate-950 inline-flex items-center gap-1.5 cursor-pointer"
          >
            <Loader2 v-if="submittingFeedback" class="w-3.5 h-3.5 animate-spin" />
            <span>{{ submittingFeedback ? '提交中...' : '发送给管理员' }}</span>
          </button>
        </div>
      </div>
    </div>
  </div>
</template>
