import { computed, nextTick, ref, type Ref } from 'vue'
import type { LocationQuery } from 'vue-router'
import type { MergedTimelineSourceInfo, PublicFeedbackItem, VideoPart } from '../../api/client'
import { feedbackCategoryLabel } from '../../utils/feedbackMeta'
import { formatTimestamp } from '../../utils/format'
import type { useToast } from '../useToast'
import type { TimelineSelectionOptions, UnifiedTimelineItem } from './types'
import { inFocusWindow, useSpriteViewport } from './useSpriteViewport'
import type { useWorkbenchData } from './useWorkbenchData'
import type { useWorkbenchFeedback } from './useWorkbenchFeedback'
import type { useWorkbenchMarks } from './useWorkbenchMarks'

interface Options {
  data: Pick<ReturnType<typeof useWorkbenchData>, 'timeline' | 'session' | 'canToggleMerged' | 'singleOfficialOnly' | 'workspaceGuard'>
  marks: Pick<ReturnType<typeof useWorkbenchMarks>, 'loadMarks' | 'activeStreamTs'>
  unifiedItems: Readonly<Ref<UnifiedTimelineItem[]>>
  showToast: ReturnType<typeof useToast>['show']
}

type Feedback = Pick<ReturnType<typeof useWorkbenchFeedback>, 'sessionFeedbacks' | 'focusFeedback' | 'locateSegment'>

const TIMELINE_COLLAPSED_KEY = 'biliup_workbench_timeline_collapsed'

export function useWorkbenchTimeline({ data, marks, unifiedItems, showToast }: Options) {
  const { timeline, session, singleOfficialOnly, canToggleMerged } = data
  // 三方联动聚焦状态（右侧列表 ↔ 顶部总时间轴 ↔ 左侧雪碧图）
  const selectedItemKey = ref<string | null>(null)
  const hoveredItemKey = ref<string | null>(null)

  const lockedItem = computed<UnifiedTimelineItem | null>(() => {
    if (!selectedItemKey.value) return null
    return unifiedItems.value.find((i) => i.key === selectedItemKey.value) || null
  })

  // 当前用于时间轴 & 雪碧图高亮联动的焦点片段（悬停优先预览，松开后回到已锁定片段）
  const focusedItem = computed<UnifiedTimelineItem | null>(() => {
    if (!hoveredItemKey.value) return lockedItem.value
    return unifiedItems.value.find((i) => i.key === hoveredItemKey.value) || null
  })

  const viewport = useSpriteViewport({ timeline, lockedItem, focusedItem })
  const {
    getActiveSpriteScroller, isSpritesScrolled, focusOnlySelected, viewportStreamTs,
    getEffectiveAnchor, restoreViewportAnchor, closePopoverImmediately,
    scrollToTimestampFrame, scheduleUpdateViewportCursor, resetSpriteViewport,
  } = viewport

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

  function toggleSingleOfficialOnly() {
    if (!canToggleMerged.value) return
    singleOfficialOnly.value = !singleOfficialOnly.value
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

  function scrollToPart(part: VideoPart) {
    if (timeline.value) {
      void scrollToTimestampFrame(timeline.value.offset_sec + part.start_offset)
      return
    }
    const el = document.getElementById(`part-anchor-${part.source_bvid || ''}-${part.page}`)
    if (el) el.scrollIntoView({ behavior: 'smooth', block: 'center' })
  }

  async function selectTimelineItem(
    item: UnifiedTimelineItem,
    opts: TimelineSelectionOptions = {}
  ) {
    const { toggle = true, scrollSprites = true, scrollSidebar = false, targetEnd = false } = opts
    if (toggle && selectedItemKey.value === item.key && !targetEnd) {
      selectedItemKey.value = null
      focusOnlySelected.value = false
      return
    }
    selectedItemKey.value = item.key
    if (scrollSidebar) {
      const current = data.workspaceGuard()
      await nextTick()
      if (!current() || selectedItemKey.value !== item.key) return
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

  async function loadItemToManualEditor(item: UnifiedTimelineItem, feedback?: PublicFeedbackItem) {
    const anchor = getEffectiveAnchor()
    selectedItemKey.value = item.key
    marks.loadMarks(item, feedback)
    if (anchor && inFocusWindow(item, anchor.streamTs)) {
      await restoreViewportAnchor(anchor)
    } else {
      await scrollToTimestampFrame(item.start_time)
    }
  }

  function resetTimeline() {
    marks.activeStreamTs.value = 0
    clearFocusedItem()
    resetSpriteViewport()
  }

  // 来自协作广场或管理页的链接优先定位指定片段。片段已被替换时，仍可按场次秒数查看画面。
  async function restoreWorkspaceFocus(query: LocationQuery, feedback: Feedback, current: () => boolean) {
    await nextTick()
    if (!current()) return
    const scroller = getActiveSpriteScroller()
    if (scroller) scroller.scrollTop = 0
    isSpritesScrolled.value = false

    const param = (key: string) => typeof query[key] === 'string' ? query[key].trim() : ''
    const feedbackId = Number(param('fb'))
    const report = feedbackId > 0 ? feedback.sessionFeedbacks.value.find(f => f.id === feedbackId) : undefined
    if (report) feedback.focusFeedback(report)

    const draft = param('draft')
    const uuid = param('seg') || (draft ? 'ai-draft-' + draft : report?.segment_uuid)
    const item = uuid ? await feedback.locateSegment(uuid, report?.category === 'wrong_end') : undefined
    if (!current()) return
    if (item) {
      if (selectedItemKey.value !== item.key) return
      const message = report
        ? `已定位纠错片段「${item.game_name}」· [${feedbackCategoryLabel(report.category)}] ${report.message}`
        : `已定位到「${item.game_name}」(${formatTimestamp(item.start_time)} ~ ${formatTimestamp(item.end_time)})`
      showToast(message, 'info')
    } else if (param('t')) {
      const seconds = Number(param('t'))
      if (Number.isFinite(seconds) && seconds >= 0) {
        marks.activeStreamTs.value = Math.round(seconds)
        await scrollToTimestampFrame(seconds)
      }
    }
    if (current()) scheduleUpdateViewportCursor()
  }

  return {
    selectedItemKey, hoveredItemKey, lockedItem, focusedItem, viewport,
    timelineCollapsed, timelineGaps, streamAxisStart, streamAxisEnd, streamAxisSpan,
    toggleTimelineCollapsed, toggleSingleOfficialOnly, jumpToMergedSource, isMergedSourceActive, scrollToPart,
    selectTimelineItem, clearFocusedItem, loadItemToManualEditor, restoreWorkspaceFocus, resetTimeline,
  }
}
