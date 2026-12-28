<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { USERSCRIPT_INSTALL_URL } from '../config/links'
import {
  Scissors,
  ExternalLink,
  Gamepad2,
  Loader2,
  Tv,
  SlidersHorizontal,
  Tag,
  PanelRightOpen,
  Plus,
  ArrowLeftRight,
  ArrowUp,
  ChevronDown,
  History,
  ListVideo,
  Bot,
  X,
  Wand2,
  Filter,
  MessageSquareWarning,
  ZoomIn,
  HelpCircle,
} from 'lucide-vue-next'
import {
  api,
  getNickname,
  notifyFeedbackSubmitted,
  type AIDraftSegment,
  type GameItem,
  type MergedTimelineSourceInfo,
  type PublicFeedbackItem,
  type SegmentItem,
  type StreamSession,
  type SyncStatus,
  type TimelineShotsPayload,
  type UnifiedTimelineFrame,
  type VideoItem,
  type VideoMetaInput,
  type VideoPart,
} from '../api/client'
import {
  fetchLocalTimelineShotsForExistingVideo,
  fetchLocalVideoWorkbench,
  isBiliBridgeAvailable,
  waitForBiliBridge,
  type VideoshotFetchDiagnostics,
} from '../lib/biliBridge'
import { localFeedStore } from '../lib/localFeedStore'
import { useSiteStore } from '../stores/appStore'
import { formatTimestamp } from '../utils/format'
import { buildBiliSpaceLink, buildBiliVideoLink, getBiliLinkTarget } from '../utils/biliLink'
import { recordRecentGame } from '../utils/recentGames'
import { useSpriteViewport } from '../composables/workbench/useSpriteViewport'
import { buildTimelineItems, itemSegmentUUID } from '../composables/workbench/timelineItems'
import { useWorkbenchAI } from '../composables/workbench/useWorkbenchAI'
import WorkbenchTimelineTrack from '../components/workbench/WorkbenchTimelineTrack.vue'
import { useWorkbenchLayout } from '../composables/workbench/useWorkbenchLayout'
import {
  buildOfficialSlotLabels,
  captureRangeThumbDataURL,
  composeMultiOfficialTimeline,
  feedbackCategoryLabel,
  mapStreamTsToTimelineVideo,
  shortSlotLabel,
} from '../composables/workbench/timelineComposer'
import type { UnifiedTimelineItem, WorkbenchFeedbackForm } from '../composables/workbench/types'
import SpriteThumb from '../components/SpriteThumb.vue'
import GamePickerModal from '../components/GamePickerModal.vue'
import WorkbenchLayoutPopover from '../components/workbench/WorkbenchLayoutPopover.vue'
import WorkbenchSessionDrawer from '../components/workbench/WorkbenchSessionDrawer.vue'
import WorkbenchAlignPanel from '../components/workbench/WorkbenchAlignPanel.vue'
import WorkbenchTimelineSidebar from '../components/workbench/WorkbenchTimelineSidebar.vue'
import WorkbenchFinePopover from '../components/workbench/WorkbenchFinePopover.vue'
import WorkbenchFeedbackModal from '../components/workbench/WorkbenchFeedbackModal.vue'
import WorkbenchHelpIdentifyModal from '../components/workbench/WorkbenchHelpIdentifyModal.vue'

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
const { siteInfo, ensureSiteInfo } = useSiteStore()
const isAdminMode = computed(() => Boolean(siteInfo.value?.admin_enabled))
const canServerSync = computed(() => Boolean(siteInfo.value && !siteInfo.value.pure_data_mode))

// ========== 核心交互 0：工作台内置多场直播切换器 & 一键自动获取其他直播 ==========
const showSessionDrawer = ref(false)
const syncStatus = ref<SyncStatus | null>(null)
const fetchingMoreMode = ref<'latest' | 'older' | 'catchup_backup' | null>(null)
let syncPollTimer: number | undefined
let disposed = false

const canLoadOlderInDrawer = computed(() => {
  if (!syncStatus.value) return true
  return syncStatus.value.official_has_more || syncStatus.value.backup_has_more
})

const currentSessionIndex = computed(() => {
  if (!session.value) return -1
  return allSessions.value.findIndex((s) => s.id === session.value!.id)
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
    if (disposed) return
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
    if (!disposed && st.running) {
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


// ========== 核心交互 3：多源添加 & 第三方回放画面帧对齐面板 ==========
const showAddSourceBox = ref(false)
const showAlignPanel = ref(false)
const showSourceDropdown = ref(false)
const sourceDropdownRef = ref<HTMLElement | null>(null)
const showLayoutSettings = ref(false)
const layoutSettingsRef = ref<HTMLElement | null>(null)
const showSubTagPopover = ref(false)
const subTagPopoverRef = ref<HTMLElement | null>(null)

// ========== 工作台用户自定义布局设置（持久化至 localStorage） ==========
const {
  layoutPrefs,
  resetLayoutPrefs,
  isDenseSpriteGrid,
  spriteGridColsClass,
  spriteGridGapClass,
  sidebarWidthClass,
} = useWorkbenchLayout(() => showToast('已恢复默认布局设置', 'info'))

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

const officialSlotLabels = computed<Map<string, string>>(() => buildOfficialSlotLabels(officialVideos.value))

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

function toggleSingleOfficialOnly() {
  if (!compositeOfficialTimeline.value || !singleVideoTimeline.value) return
  singleOfficialOnly.value = !singleOfficialOnly.value
  timeline.value = singleOfficialOnly.value ? singleVideoTimeline.value : compositeOfficialTimeline.value
  closePopoverImmediately()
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
const editingFeedbackId = ref<number | null>(null)
const myPubUserId = ref<string>('')
const showGameModal = ref(false)
const submitting = ref(false)

// 本场观众公开纠错反馈（用于工作台高亮定位与边看反馈边修正）
const sessionFeedbacks = ref<PublicFeedbackItem[]>([])
const focusedFeedbackId = ref<number | null>(null)
const resolveFeedbackNote = ref('')
const resolvingFeedbackId = ref<number | null>(null)

function feedbacksForItem(item: UnifiedTimelineItem): PublicFeedbackItem[] {
  const uid = itemSegmentUUID(item)
  if (!uid) return []
  return sessionFeedbacks.value.filter((f) => f.segment_uuid === uid)
}

function openFeedbacksForItem(item: UnifiedTimelineItem): PublicFeedbackItem[] {
  return feedbacksForItem(item).filter((f) => f.status !== 'resolved')
}

const openSessionFeedbacks = computed<PublicFeedbackItem[]>(() =>
  sessionFeedbacks.value.filter((f) => f.status !== 'resolved')
)

const activeFeedbackContext = computed<PublicFeedbackItem | null>(() => {
  if (focusedFeedbackId.value != null) {
    const exact = sessionFeedbacks.value.find((f) => f.id === focusedFeedbackId.value)
    if (exact) return exact
  }
  if (lockedItem.value) {
    const itemOpen = openFeedbacksForItem(lockedItem.value)
    if (itemOpen.length > 0) return itemOpen[0]
  }
  return null
})

function findItemBySegmentUUID(segUUID?: string): UnifiedTimelineItem | undefined {
  if (!segUUID) return undefined
  if (segUUID.startsWith('ai-draft-')) {
    const did = segUUID.slice('ai-draft-'.length)
    return unifiedItems.value.find((i) => i.key === `ai-${did}` || i.draft?.id === did)
  }
  return unifiedItems.value.find((i) => i.key === `seg-${segUUID}` || i.segment?.uuid === segUUID)
}

const activeFeedbackTargetItem = computed<UnifiedTimelineItem | null>(() => {
  const fb = activeFeedbackContext.value
  if (!fb) return null
  return findItemBySegmentUUID(fb.segment_uuid) || null
})

async function focusFeedbackInWorkbench(fb: PublicFeedbackItem) {
  focusedFeedbackId.value = fb.id
  resolveFeedbackNote.value = fb.admin_note || ''
  let matched = findItemBySegmentUUID(fb.segment_uuid)
  if (!matched && fb.segment_uuid && !showAllVersions.value) {
    showAllVersions.value = true
    await nextTick()
    matched = findItemBySegmentUUID(fb.segment_uuid)
  }
  if (matched) {
    await selectTimelineItem(matched, {
      toggle: false,
      scrollSidebar: true,
      scrollSprites: true,
      targetEnd: fb.category === 'wrong_end',
    })
  }
}

async function resolveFeedbackInWorkbench(fb: PublicFeedbackItem) {
  if (!isAdminMode.value || resolvingFeedbackId.value !== null) return
  const version = loadVersion
  resolvingFeedbackId.value = fb.id
  try {
    const updated = await api.admin.patchFeedback(fb.id, {
      status: 'resolved',
      admin_note: resolveFeedbackNote.value.trim(),
    })
    if (version !== loadVersion) return
    sessionFeedbacks.value = sessionFeedbacks.value.map((x) =>
      x.id === fb.id
        ? { ...x, status: updated.status || 'resolved', admin_note: updated.admin_note || resolveFeedbackNote.value.trim() }
        : x
    )
    if (focusedFeedbackId.value === fb.id) {
      focusedFeedbackId.value = null
    }
    resolveFeedbackNote.value = ''
    showToast('已标记该条观众纠错为「已修正」并同步前台', 'success')
  } catch (e: any) {
    if (version === loadVersion) showToast(e?.message || '更新反馈状态失败', 'warn')
  } finally {
    if (version === loadVersion) resolvingFeedbackId.value = null
  }
}

// 纠错反馈弹窗（公网严禁任何删除指令，异常/跨人纠错统一上报管理员后台）
const showFeedbackModal = ref(false)
const submittingFeedback = ref(false)
const feedbackForm = ref<WorkbenchFeedbackForm>({
  category: 'wrong_game',
  message: '',
  segment_uuid: '',
  game_id: undefined,
  context_label: '',
})

function openFeedbackModal(item?: UnifiedTimelineItem) {
  if (item) {
    feedbackForm.value = {
      category: 'wrong_game',
      message: '',
      segment_uuid: item.segment?.uuid || (item.draft ? `ai-draft-${item.draft.id}` : ''),
      game_id: item.game_id || undefined,
      context_label: `${item.game_name} (${formatTimestamp(item.start_time)} ~ ${formatTimestamp(item.end_time)})`,
    }
  } else {
    feedbackForm.value = {
      category: 'other',
      message: '',
      segment_uuid: '',
      game_id: undefined,
      context_label: session.value ? `${session.value.stream_date} · ${session.value.title}` : bvid.value,
    }
  }
  showFeedbackModal.value = true
}

async function submitFeedbackReport() {
  if (submittingFeedback.value) return
  const version = loadVersion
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
      game_id: feedbackForm.value.game_id || undefined,
      bvid: video.value?.bvid || bvid.value,
      segment_uuid: feedbackForm.value.segment_uuid || undefined,
      category: feedbackForm.value.category,
      message: prefix + msg,
      nickname: getNickname(),
    })
    notifyFeedbackSubmitted()
    if (version !== loadVersion) return
    showFeedbackModal.value = false
    feedbackForm.value.message = ''
    showToast('✓ 反馈已提交，管理员将在后台看到并及时核查处理', 'success')
  } catch (e: any) {
    if (version === loadVersion) showToast(e.message || '提交反馈失败', 'warn')
  } finally {
    if (version === loadVersion) submittingFeedback.value = false
  }
}

// ========== 核心交互 4：AI/视觉自动分段与人工切片统一并轨（右侧共享时间轴 + 三方联动） ==========
const {
  aiJob, startingAI, adoptingAI, editingDraftForPicker, pendingAIDrafts, highConfPendingDrafts,
  isAIRunning, fetchSessionAIDrafts, triggerAIAnalysis, adoptAIDrafts, dismissAIDraft, updateDraftGame,
} = useWorkbenchAI({
  session, video, showToast, refreshAllSessions, reloadSegments,
  onDismiss: (draftId) => {
    if (selectedItemKey.value === 'ai-' + draftId) clearFocusedItem()
  },
})

// 三方联动聚焦状态（右侧列表 ↔ 顶部总时间轴 ↔ 左侧雪碧图）
const selectedItemKey = ref<string | null>(null)
const hoveredItemKey = ref<string | null>(null)


// 被共识折叠的重叠/备选人工记录数（始终可见统计，杜绝“提交了却看起来没效果”的困惑）
const hiddenCompetingCount = computed(() => segments.value.filter((s) => !s.adopted).length)

// 将人工切片与 AI/视觉分段合并为同类条目：同一时间段若已有生效人工切片（重叠 >= 50%），人类胜出、AI 自动降为备选版本
const unifiedItems = computed(() =>
  buildTimelineItems(segments.value, pendingAIDrafts.value, showAllVersions.value, myPubUserId.value)
)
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

const {
  sampleIntervalSec, quickMarkBarRef, spriteScrollRef, isSpritesScrolled, thumbGridRef,
  anchorFlashFrameIdx, viewportStreamTs, hoveredCardIdx, popoverStyle, focusOnlySelected,
  coarseFrames, visibleCoarseFrames, focusFrameBounds, isFrameInFocusedRange,
  getActiveSpriteScroller, getEffectiveAnchor, restoreViewportAnchor, resetSpriteViewport,
  scrollSpritesToTop, scrollToTimestampFrame, switchSampleInterval, toggleFocusOnlySelected,
  scheduleUpdateViewportCursor, handleSpritePaneScroll, getFineNeighborhood, onCardMouseEnter,
  cancelClosePopover, scheduleClosePopover, closePopoverImmediately,
} = useSpriteViewport({ timeline, lockedItem, focusedItem })

async function loadItemToManualEditor(item: UnifiedTimelineItem, feedback?: PublicFeedbackItem) {
  const beforeAnchor = getEffectiveAnchor()
  markStart.value = Math.round(item.start_time)
  markEnd.value = Math.round(item.end_time)
  pickTarget.value = 'end'
  selectedItemKey.value = item.key
  editingSegmentUuid.value = item.origin === 'human' && item.segment ? item.segment.uuid : null
  editingFeedbackId.value =
    feedback?.status === 'open' && feedback.segment_uuid && feedback.segment_uuid === itemSegmentUUID(item)
      ? feedback.id
      : null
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
    await restoreViewportAnchor(beforeAnchor)
  } else {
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
  const target = editingDraftForPicker.value
  editingDraftForPicker.value = null
  if (target) {
    await updateDraftGame(target, g)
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
    await restoreViewportAnchor(anchor)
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


// 拉取单个视频源的雪碧图时间轴（优先读服务端 DB 缓存，空时自动降级到油猴本地直连并众包回写）
async function fetchSingleVideoTimelineShots(
  target: VideoItem,
  sessId: number,
  forceRefresh: boolean,
  isPrimary: boolean,
  current: () => boolean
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
    if (isPrimary && current()) bridgeAvailableNow.value = hasBridge
    if (hasBridge) {
      try {
        if (shotPayload && shotPayload.parts && shotPayload.parts.length > 0) {
          const localRes = await fetchLocalTimelineShotsForExistingVideo(shotPayload)
          if (isPrimary && current()) shotFetchDiagnostics.value = localRes.diagnostics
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
            if (isPrimary && current()) isLocalBridgeMode.value = true
          }
        } else {
          const info = siteInfo.value || (await ensureSiteInfo())
          const bundle = await fetchLocalVideoWorkbench(target.bvid, info, { force: forceRefresh })
          if (isPrimary && current()) shotFetchDiagnostics.value = bundle.diagnostics || null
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
            if (isPrimary && current()) {
              localVideoMeta.value = bundle.videoMeta
              isLocalBridgeMode.value = true
            }
          }
        }
      } catch (bridgeErr: any) {
        if (isPrimary && current()) {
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

let loadVersion = 0
let segmentVersion = 0

async function loadWorkspace(forceRefresh = false): Promise<void> {
  const targetBvid = bvid.value
  if (!targetBvid || disposed) return
  const version = ++loadVersion
  clearTimeout(toastTimer)
  toastMsg.value = null
  const current = () => version === loadVersion && targetBvid === bvid.value
  let loadingServerData = true
  const currentServer = () => loadingServerData && current()
  segmentVersion++
  pendingBridgeReload = false
  video.value = null
  session.value = null
  timeline.value = null
  segments.value = []
  myPubUserId.value = ''
  showFeedbackModal.value = false
  showHelpIdentifyModal.value = false
  helpPreviewVersion++
  helpIdentifyGenerating.value = false
  showGameModal.value = false
  showEmbedPlayer.value = false
  submitting.value = false
  submittingFeedback.value = false
  submittingHelpIdentify.value = false
  resolvingFeedbackId.value = null
  activeStreamTs.value = 0
  loadingTimeline.value = true
  loadError.value = ''
  localVideoMeta.value = null
  isLocalBridgeMode.value = false
  shotFetchDiagnostics.value = null
  bridgeAvailableNow.value = isBiliBridgeAvailable()
  singleVideoTimeline.value = null
  compositeOfficialTimeline.value = null
  singleOfficialOnly.value = false
  markStart.value = null
  markEnd.value = null
  editingSegmentUuid.value = null
  editingFeedbackId.value = null
  pickTarget.value = 'start'
  selectedItemKey.value = null
  hoveredItemKey.value = null
  sessionFeedbacks.value = []
  focusedFeedbackId.value = null
  resolveFeedbackNote.value = ''
  resetSpriteViewport()

  try {
    try {
      const { video: v, session: sess } = await api.getVideoWithSession(bvid.value, { force: forceRefresh })
      if (!current()) return
      video.value = v
      session.value = sess

      // 拿到 session.id 后立即并行拉取全量人工切片（含重叠备选，以便始终提示存在多条记录）与自动分段
      const initialSegments = segmentVersion
      const segPromise = api.getSessionSegments(sess.id, true).then((res) => {
        if (!currentServer() || initialSegments !== segmentVersion) return
        segments.value = res.segments || []
        sessionFeedbacks.value = res.feedbacks || []
        if (res.my_pub_user_id) myPubUserId.value = res.my_pub_user_id
        return res
      })
      const aiDraftPromise = sess.id > 0 ? fetchSessionAIDrafts() : Promise.resolve()

      const siblingOfficials =
        v.source_type === 'official'
          ? (sess.videos || []).filter((sv) => sv.source_type === 'official')
          : []

      const shots = async () => {
        let shotPayload: TimelineShotsPayload | null = null
        let mergedPayload: TimelineShotsPayload | null = null

        if (siblingOfficials.length > 1) {
          // 多段官方回放合并的场次：并行拉取所有官方 BV 的雪碧图并无缝串联到同一条总时间轴
          const fetchedPairs = await Promise.all(
            siblingOfficials.map(async (ov) => {
              const p = await fetchSingleVideoTimelineShots(ov, sess.id, forceRefresh, ov.bvid === v.bvid, currentServer)
              return [ov.bvid, p] as const
            })
          )
          const payloadMap = new Map<string, TimelineShotsPayload>()
          for (const [ovBvid, p] of fetchedPairs) {
            if (p) payloadMap.set(ovBvid, p)
          }
          shotPayload = payloadMap.get(v.bvid) || null
          mergedPayload = composeMultiOfficialTimeline(v, siblingOfficials, payloadMap, officialSlotLabels.value)
        } else {
          shotPayload = await fetchSingleVideoTimelineShots(v, sess.id, forceRefresh, true, currentServer)
        }

        return { shotPayload, mergedPayload }
      }
      const [{ shotPayload, mergedPayload }] = await Promise.all([shots(), segPromise, aiDraftPromise])
      if (!current()) return
      if (!shotPayload && !mergedPayload) {
        throw new Error('无法加载该视频的雪碧图时间轴（请安装并启用油猴助手后本地直连拉取）')
      }
      singleVideoTimeline.value = shotPayload || mergedPayload
      compositeOfficialTimeline.value = mergedPayload
      timeline.value = mergedPayload && !singleOfficialOnly.value ? mergedPayload : shotPayload || mergedPayload
    } catch (serverErr: any) {
      loadingServerData = false
      if (!current()) return
      // 视频尚未入库（纯数据中心模式不预存未打标 BV）→ 经油猴伴侣脚本本地直连 B站拉取（IndexedDB 7天 LRU 缓存）！
      const hasBridge = isBiliBridgeAvailable() || (await waitForBiliBridge(1200))
      if (!current()) return
      bridgeAvailableNow.value = hasBridge
      if (hasBridge) {
        const info = await ensureSiteInfo()
        const bundle = await fetchLocalVideoWorkbench(targetBvid, info, { force: forceRefresh })
        if (!current()) return
        shotFetchDiagnostics.value = bundle.diagnostics || null
        video.value = bundle.video
        session.value = bundle.session
        timeline.value = bundle.timeline
        localVideoMeta.value = bundle.videoMeta
        isLocalBridgeMode.value = true
        const segRes = await api.getSegmentsByBVID(targetBvid).catch(() => null)
        if (!current()) return
        segments.value = segRes?.segments || []
        sessionFeedbacks.value = segRes?.feedbacks || []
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
  } catch (e: any) {
    if (!current()) return
    loadError.value = e.message || '加载场次时间轴失败'
  } finally {
    if (!current()) return
    loadingTimeline.value = false
    if (pendingBridgeReload) {
      pendingBridgeReload = false
      bridgeAvailableNow.value = isBiliBridgeAvailable()
      if (video.value && (!timeline.value || timeline.value.frames.length === 0) && bridgeAvailableNow.value) {
        return loadWorkspace(false)
      }
    }
  }

  // 若从「帮认游戏」等页面携带 ?draft=<id>&t=<sec> 跳转而来，加载完毕自动选中该待确认片段并滚到对应雪碧帧
  await nextTick()
  if (!current()) return
  const scroller = getActiveSpriteScroller()
  if (scroller) scroller.scrollTop = 0
  isSpritesScrolled.value = false
  await applyInitialRouteFocus()
  scheduleUpdateViewportCursor()
}

async function applyInitialRouteFocus() {
  const fbParam = typeof route.query.fb === 'string' ? Number(route.query.fb) : Number.NaN
  const segParam = typeof route.query.seg === 'string' ? route.query.seg.trim() : ''
  const draftParam = typeof route.query.draft === 'string' ? route.query.draft.trim() : ''
  const tParam = typeof route.query.t === 'string' ? Number(route.query.t) : Number.NaN

  let matchedFb: PublicFeedbackItem | undefined
  if (Number.isFinite(fbParam) && fbParam > 0) {
    matchedFb = sessionFeedbacks.value.find((f) => f.id === fbParam)
    if (matchedFb) {
      focusedFeedbackId.value = matchedFb.id
      resolveFeedbackNote.value = matchedFb.admin_note || ''
    }
  }

  const targetSegUUID =
    segParam ||
    (draftParam ? `ai-draft-${draftParam}` : '') ||
    matchedFb?.segment_uuid ||
    ''

  if (targetSegUUID) {
    let matched = findItemBySegmentUUID(targetSegUUID)
    // 若该片段处于重叠备选/被覆盖列表，自动展开全部版本，确保 100% 精准定位
    if (!matched && !showAllVersions.value) {
      showAllVersions.value = true
      await nextTick()
      matched = findItemBySegmentUUID(targetSegUUID)
    }
    if (matched) {
      const focusEnd = matchedFb?.category === 'wrong_end'
      await selectTimelineItem(matched, {
        toggle: false,
        scrollSidebar: true,
        scrollSprites: true,
        targetEnd: focusEnd,
      })
      if (matchedFb) {
        showToast(
          `已定位纠错片段「${matched.game_name}」· [${feedbackCategoryLabel(matchedFb.category)}] ${matchedFb.message}`,
          'info'
        )
      } else {
        showToast(
          `已定位到「${matched.game_name}」(${formatTimestamp(matched.start_time)} ~ ${formatTimestamp(matched.end_time)})`,
          'info'
        )
      }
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
  const version = ++segmentVersion
  if (session.value.id > 0) {
    const res = await api.getSessionSegments(session.value.id, true)
    if (version !== segmentVersion) return
    segments.value = res.segments || []
    sessionFeedbacks.value = res.feedbacks || []
    if (res.my_pub_user_id) myPubUserId.value = res.my_pub_user_id
  } else if (video.value?.bvid) {
    const res = await api.getSegmentsByBVID(video.value.bvid)
    if (version !== segmentVersion) return
    segments.value = res.segments || []
    sessionFeedbacks.value = res.feedbacks || []
    if (res.session_id) session.value.id = res.session_id
  }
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
  window.addEventListener('biliup:bridge-ready', handleWorkbenchBridgeReady)
  loadWorkspace()
  refreshAllSessions()
  void ensureSiteInfo().then((info) => {
    if (!disposed && info && !info.pure_data_mode) {
      pollSyncStatusInWorkbench()
    }
  })
})

onUnmounted(() => {
  disposed = true
  clearTimeout(toastTimer)
  loadVersion++
  segmentVersion++
  window.removeEventListener('keydown', handleKeydown)
  window.removeEventListener('click', handleDocumentClick)
  window.removeEventListener('biliup:bridge-ready', handleWorkbenchBridgeReady)
  clearTimeout(syncPollTimer)
})

watch(bvid, () => loadWorkspace(false))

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
  editingFeedbackId.value = null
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
function mapStreamTsToCurrentVideo(streamTs: number) {
  return mapStreamTsToTimelineVideo(timeline.value, video.value, isCompositeOfficial.value, streamTs)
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
  if (!video.value || !session.value || submitting.value || loadingTimeline.value) return
  if (markStart.value === null || markEnd.value === null || markEnd.value <= markStart.value) {
    alert('请先在总时间轴或缩略图上点击选择起点和终点')
    return
  }
  if (!selectedGame.value) {
    showGameModal.value = true
    return
  }

  const version = loadVersion
  const game = selectedGame.value
  const prevEnd = markEnd.value
  const tag = segmentSubTag.value.trim()
  submitting.value = true
  try {
    const mappedStart = mapStreamTsToCurrentVideo(markStart.value)
    const created = await api.createSegment({
      session_id: session.value.id > 0 ? session.value.id : undefined,
      bvid: (mappedStart.inRange && mappedStart.bvid) || video.value.bvid,
      start_time: markStart.value,
      end_time: markEnd.value,
      game_id: game.id,
      sub_tag: tag || undefined,
      note: segmentNote.value.trim(),
      nickname: getNickname(),
      replace_uuid: editingSegmentUuid.value || undefined,
      resolves_feedback_id: sessionFeedbacks.value.find(
        (feedback) => feedback.id === editingFeedbackId.value && feedback.status === 'open'
      )?.id,
      video_meta: localVideoMeta.value || undefined,
    })
    if (version !== loadVersion) return
    if (created.session_id && session.value.id <= 0) {
      session.value.id = created.session_id
      video.value.session_id = created.session_id
    }
    recordRecentGame(game)
    const gameName = game.name
    const tagPart = tag ? ` #${tag}` : ''
    const wasInPlace = Boolean(created.updated_in_place)
    const fbStatus = created.feedback_status || ''
    editingSegmentUuid.value = null
    editingFeedbackId.value = null
    markStart.value = prevEnd
    markEnd.value = null
    pickTarget.value = 'end'
    segmentNote.value = ''
    await reloadSegments()
    if (version !== loadVersion) return
    if (session.value.id > 0) {
      fetchSessionAIDrafts()
    }
    refreshAllSessions()
    window.dispatchEvent(new CustomEvent('biliup-unconfirmed-updated'))
    const latestRec = segments.value.find((s) => s.uuid === created.uuid)
    if (fbStatus === 'resolved') {
      showToast(`✓ 已修正「${gameName}${tagPart}」并自动结单关联纠错反馈！`, 'success')
    } else if (fbStatus === 'proposed') {
      showToast(`✓ 已提交修正方案「${gameName}${tagPart}」，已挂入协作广场等待核验！`, 'success')
    } else if (wasInPlace) {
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
    if (version === loadVersion) alert(e.message || '提交失败')
  } finally {
    if (version === loadVersion) submitting.value = false
  }
}

// --- 协作广场：发布「帮认游戏」求助 / 将误标切片打回帮认池（前端 Canvas 自动拼接 4 帧实景预览） ---
const showHelpIdentifyModal = ref(false)
const helpIdentifyMode = ref<'create' | 'return'>('create')
const helpIdentifyTargetUuid = ref('')
const helpIdentifyRange = ref<{ start: number; end: number }>({ start: 0, end: 0 })
const helpIdentifyClue = ref('')
const helpIdentifyThumb = ref('')
const helpIdentifyGenerating = ref(false)
const submittingHelpIdentify = ref(false)

let helpPreviewVersion = 0

async function showHelpPreview() {
  const version = ++helpPreviewVersion
  const { start, end } = helpIdentifyRange.value
  helpIdentifyThumb.value = ''
  showHelpIdentifyModal.value = true
  helpIdentifyGenerating.value = true
  try {
    const thumb = await captureRangeThumbDataURL(timeline.value, start, end)
    if (version === helpPreviewVersion) helpIdentifyThumb.value = thumb
  } finally {
    if (version === helpPreviewVersion) helpIdentifyGenerating.value = false
  }
}

async function openHelpIdentifyModal() {
  if (!video.value || !session.value || markStart.value === null || markEnd.value === null) {
    showToast('请先在雪碧图上点选未知片段的【起点】和【终点】', 'warn')
    return
  }
  if (markEnd.value - markStart.value < 30) {
    showToast('帮认片段时长至少需要 30 秒', 'warn')
    return
  }
  helpIdentifyMode.value = 'create'
  helpIdentifyTargetUuid.value = ''
  helpIdentifyRange.value = { start: markStart.value, end: markEnd.value }
  helpIdentifyClue.value = segmentNote.value.trim()
  await showHelpPreview()
}

async function openReturnSegmentModal(item: UnifiedTimelineItem) {
  if (!item.segment) return
  helpIdentifyMode.value = 'return'
  helpIdentifyTargetUuid.value = item.segment.uuid
  helpIdentifyRange.value = { start: item.start_time, end: item.end_time }
  helpIdentifyClue.value = `原标《${item.game_name}》拿不准，打回协作广场求大佬帮认`
  await showHelpPreview()
}

async function submitHelpIdentifyRequest() {
  if (!video.value || !session.value || submittingHelpIdentify.value) return
  const version = loadVersion
  const preview = helpPreviewVersion
  const current = () => version === loadVersion && preview === helpPreviewVersion
  submittingHelpIdentify.value = true
  try {
    if (helpIdentifyMode.value === 'return' && helpIdentifyTargetUuid.value) {
      await api.returnSegmentToIdentify(helpIdentifyTargetUuid.value, {
        clue_note: helpIdentifyClue.value.trim() || undefined,
        nickname: getNickname() || undefined,
        thumb_data_url: helpIdentifyThumb.value || undefined,
      })
      if (!current()) return
      showHelpIdentifyModal.value = false
      await reloadSegments()
      if (!current()) return
      window.dispatchEvent(new CustomEvent('biliup-unconfirmed-updated'))
      showToast('✓ 已将该片段打回「协作广场 · 帮认游戏」，其他观众认出后将自动入库！', 'success')
    } else {
      const mappedStart = mapStreamTsToCurrentVideo(helpIdentifyRange.value.start)
      await api.createUnconfirmedRequest({
        session_id: session.value.id > 0 ? session.value.id : undefined,
        bvid: (mappedStart.inRange && mappedStart.bvid) || video.value.bvid,
        start_time: helpIdentifyRange.value.start,
        end_time: helpIdentifyRange.value.end,
        clue_note: helpIdentifyClue.value.trim() || undefined,
        nickname: getNickname() || undefined,
        thumb_data_url: helpIdentifyThumb.value || undefined,
      })
      const prevEnd = helpIdentifyRange.value.end
      if (!current()) return
      showHelpIdentifyModal.value = false
      editingSegmentUuid.value = null
      editingFeedbackId.value = null
      markStart.value = prevEnd
      markEnd.value = null
      pickTarget.value = 'end'
      segmentNote.value = ''
      window.dispatchEvent(new CustomEvent('biliup-unconfirmed-updated'))
      showToast('✓ 已发布到「协作广场 · 帮认游戏」！认出后你与认领者都将获得贡献积分！', 'success')
    }
  } catch (e: any) {
    if (current()) showToast(e?.message || '发布帮认求助失败', 'warn')
  } finally {
    if (version === loadVersion) submittingHelpIdentify.value = false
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

async function toggleVideoSourceType() {
  if (!video.value) return
  try {
    await api.alignVideo(video.value.bvid, {
      offset_sec: video.value.offset_sec || 0,
      source_type: video.value.source_type === 'official' ? 'third_party' : 'official',
    })
    await loadWorkspace(true)
  } catch (e: any) {
    alert(e.message || '切换来源身份失败')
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
            <span v-if="startingAI">提交中</span>
            <span v-else-if="aiJob?.status === 'queued'">AI 排队中</span>
            <span v-else-if="aiJob?.status === 'running'">分析中 {{ aiJob.progress }}%</span>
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
          <div ref="layoutSettingsRef">
            <WorkbenchLayoutPopover
              :open="showLayoutSettings"
              :layout-prefs="layoutPrefs"
              :timeline-collapsed="timelineCollapsed"
              @toggle="toggleLayoutSettings"
              @reset="resetLayoutPrefs"
              @expand-timeline="toggleTimelineCollapsed"
            />
          </div>

          <template v-if="isAdminMode && video">
            <button
              @click="toggleVideoSourceType"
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
      <WorkbenchSessionDrawer
        :open="showSessionDrawer"
        :sessions="allSessions"
        :current-session-id="session?.id"
        :can-server-sync="canServerSync"
        :can-load-older="canLoadOlderInDrawer"
        :fetching-more-mode="fetchingMoreMode"
        :sync-running="Boolean(syncStatus?.running)"
        @select="jumpToSession"
        @fetch-older="fetchMoreStreamsFromWorkbench('older')"
      />

      <!-- 内联添加同场其他视频源 & 多源对齐面板（桌面端浮层展开） -->
      <WorkbenchAlignPanel
        v-if="video && session"
        :show-add-source-box="showAddSourceBox"
        :show-align-panel="showAlignPanel"
        :video="video"
        :session="session"
        :all-sessions="allSessions"
        :timeline="timeline"
        :align-timeline="alignTimeline"
        @close-add-source="showAddSourceBox = false"
        @open-align-panel="showAlignPanel = true"
        @navigate-bvid="(bv) => router.push(`/workbench/${bv}`)"
        @reload-workspace="(force) => loadWorkspace(force)"
      />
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

      <WorkbenchTimelineTrack
        v-if="!timelineCollapsed"
        :timeline="timeline"
        :density="layoutPrefs.timelineDensity"
        :stream-axis-start="streamAxisStart"
        :stream-axis-span="streamAxisSpan"
        :timeline-gaps="timelineGaps"
        :effective-timeline-items="effectiveTimelineItems"
        :focused-item="focusedItem"
        :mark-start="markStart"
        :mark-end="markEnd"
        :pick-target="pickTarget"
        :viewport-stream-ts="viewportStreamTs"
        @mark="selectStreamTimestamp"
        @cursor="(ts) => (activeStreamTs = ts)"
        @part="scrollToPart"
        @select="(item) => selectTimelineItem(item, { scrollSidebar: true })"
        @hover="(key) => (hoveredItemKey = key)"
      />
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
                @click="openHelpIdentifyModal"
                :disabled="markStart === null || markEnd === null"
                class="px-2.5 py-1.5 rounded-xl bg-violet-600/20 hover:bg-violet-600/35 border border-violet-500/45 disabled:opacity-35 text-xs font-semibold text-violet-200 flex items-center gap-1 cursor-pointer shrink-0 whitespace-nowrap transition"
                title="认不出这是什么游戏？先切好起止时间，自动截取 4 帧实景发布到「协作广场」让全站观众帮认"
              >
                <HelpCircle class="w-3.5 h-3.5 text-violet-300 shrink-0" />
                <span>求帮认</span>
              </button>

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
      <WorkbenchTimelineSidebar
        v-if="layoutPrefs.sidebarWidth !== 'hidden'"
        :sidebar-width-class="sidebarWidthClass"
        :card-padding="layoutPrefs.cardPadding"
        :unified-items="unifiedItems"
        :effective-count="effectiveTimelineItems.length"
        :copied-timeline="copiedTimeline"
        :ai-job="aiJob"
        :is-admin-mode="isAdminMode"
        :pending-a-i-drafts-count="pendingAIDrafts.length"
        :high-conf-pending-drafts-count="highConfPendingDrafts.length"
        :adopting-a-i="adoptingAI"
        :is-a-i-running="isAIRunning"
        :active-feedback-context="activeFeedbackContext"
        :active-feedback-target-item="activeFeedbackTargetItem"
        :focused-feedback-id="focusedFeedbackId"
        :resolve-feedback-note="resolveFeedbackNote"
        :resolving-feedback-id="resolvingFeedbackId"
        :open-session-feedbacks="openSessionFeedbacks"
        :session-feedbacks="sessionFeedbacks"
        :hidden-competing-count="hiddenCompetingCount"
        :show-all-versions="showAllVersions"
        :locked-item="lockedItem"
        :selected-item-key="selectedItemKey"
        :hovered-item-key="hoveredItemKey"
        :video="video"
        :timeline="timeline"
        :is-composite-official="isCompositeOfficial"
        @copy-timeline="copyCurrentVideoCommentTimeline"
        @adopt-ai="(p) => adoptAIDrafts(p.draftIds, p.minConfidence ?? 0)"
        @trigger-ai="triggerAIAnalysis()"
        @update:focused-feedback-id="(v) => (focusedFeedbackId = v)"
        @update:resolve-feedback-note="(v) => (resolveFeedbackNote = v)"
        @resolve-feedback="resolveFeedbackInWorkbench"
        @focus-feedback="focusFeedbackInWorkbench"
        @update:show-all-versions="(v) => (showAllVersions = v)"
        @clear-focus="clearFocusedItem"
        @select-item="(p) => selectTimelineItem(p.item, p.opts)"
        @hover-item="(k) => (hoveredItemKey = k)"
        @load-editor="loadItemToManualEditor"
        @load-feedback-editor="(p) => loadItemToManualEditor(p.item, p.feedback)"
        @open-feedback="openFeedbackModal"
        @open-return="openReturnSegmentModal"
        @vote="(p) => handleVote(p.seg, p.dir)"
        @pick-draft="openPickerForDraft"
        @dismiss-draft="dismissAIDraft"
      />
    </div>

    <!-- 鼠标放上去自动浮现的「周边 9 帧精细选择器」（Teleport 到 body + 智能防边缘截断定位） -->
    <WorkbenchFinePopover
      :hovered-card-idx="hoveredCardIdx"
      :timeline="timeline"
      :popover-style="popoverStyle"
      :pick-target="pickTarget"
      :frames="hoveredCardIdx !== null ? getFineNeighborhood(hoveredCardIdx) : []"
      @mouseenter="cancelClosePopover"
      @mouseleave="scheduleClosePopover"
      @select-ts="(ts) => { selectStreamTimestamp(ts); closePopoverImmediately() }"
      @set-start="(ts) => { setExplicitStart(ts); closePopoverImmediately() }"
      @set-end="(ts) => { setExplicitEnd(ts); closePopoverImmediately() }"
    />

    <GamePickerModal
      :open="showGameModal"
      :initial-query="modalInitialQuery"
      :title-hints="sessionTitleGameHints"
      :selected-game-name="selectedGame?.name"
      @close="showGameModal = false; editingDraftForPicker = null"
      @select="handleGamePickedFromModal"
    />

    <!-- 纠错反馈弹窗（提交至管理员后台收件箱，不开放任何前端删除接口） -->
    <WorkbenchFeedbackModal
      :open="showFeedbackModal"
      :form="feedbackForm"
      :submitting="submittingFeedback"
      @close="showFeedbackModal = false"
      @submit="submitFeedbackReport"
    />

    <!-- 发布到协作广场「帮认游戏」 / 打回帮认 确认弹窗（附带自动生成的 4 帧实景预览） -->
    <WorkbenchHelpIdentifyModal
      :open="showHelpIdentifyModal"
      :mode="helpIdentifyMode"
      :range="helpIdentifyRange"
      :clue="helpIdentifyClue"
      :thumb="helpIdentifyThumb"
      :generating="helpIdentifyGenerating"
      :submitting="submittingHelpIdentify"
      @close="showHelpIdentifyModal = false"
      @update:clue="(v) => (helpIdentifyClue = v)"
      @submit="submitHelpIdentifyRequest"
    />
  </div>
</template>
