import { computed, nextTick, onBeforeUnmount, onMounted, ref, type Ref } from 'vue'
import type { TimelineShotsPayload, UnifiedTimelineFrame } from '../../api/client'
import { findNearestFrameIndex } from './timelineComposer'
import type { UnifiedTimelineItem } from './types'

interface SpriteViewportOptions {
  timeline: Readonly<Ref<TimelineShotsPayload | null>>
  lockedItem: Readonly<Ref<UnifiedTimelineItem | null>>
  focusedItem: Readonly<Ref<UnifiedTimelineItem | null>>
}

interface ViewportAnchor {
  streamTs: number
  targetTopInViewport: number
}

const FOCUS_PADDING_SEC = 180

export function useSpriteViewport({ timeline, lockedItem, focusedItem }: SpriteViewportOptions) {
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
  let pinnedZoomAnchor: ViewportAnchor | null = null
  const focusOnlySelected = ref(false)
  let disposed = false
  let alignmentVersion = 0

  // ========== 核心交互 2：粗筛卡片鼠标放上去自动展开周边精细帧 ==========
  const thumbGridRef = ref<HTMLElement | null>(null)
  const hoveredCardIdx = ref<number | null>(null)
  const popoverStyle = ref<Record<string, string>>({})
  let hoverTimer: number | undefined
  let closePopoverTimer: number | undefined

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
    const lo = lockedItem.value.start_time - FOCUS_PADDING_SEC
    const hi = lockedItem.value.end_time + FOCUS_PADDING_SEC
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

  function getGridObservationAnchorY({ top, bottom }: { top: number; bottom: number }): number {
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
    cancelAlignment()
    closePopoverImmediately()
    pinnedZoomAnchor = null
    const scroller = getActiveSpriteScroller()
    if (scroller) {
      scroller.scrollTo({ top: 0, behavior: smooth ? 'smooth' : ('instant' as ScrollBehavior) })
    } else {
      window.scrollTo({ top: 0, behavior: smooth ? 'smooth' : ('instant' as ScrollBehavior) })
    }
  }

  function captureViewportFrameAnchor(): ViewportAnchor | null {
    const grid = thumbGridRef.value
    if (!grid) return null
    const bounds = getSpriteViewportBounds()
    const anchorY = getGridObservationAnchorY(bounds)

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
  }): ViewportAnchor | null {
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

  // 取消上一轮 DOM 更新后的校准，防止快速切换步长或离开页面后旧回调覆盖新锚点。
  function cancelAlignment() {
    alignmentVersion++
    if (alignRaf) window.cancelAnimationFrame(alignRaf)
    alignRaf = 0
  }

  async function alignViewportToTimestamp(
    targetStreamTs: number,
    targetTopInViewport?: number,
    opts: { withFlash?: boolean; preserveExactCursorTs?: boolean; smooth?: boolean } = {}
  ) {
    const { withFlash = true, preserveExactCursorTs = false, smooth = false } = opts
    cancelAlignment()
    const version = alignmentVersion
    await nextTick()
    if (disposed || version !== alignmentVersion) return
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
    sampleIntervalSec.value = newSec
    if (anchor) await restoreViewportAnchor(anchor, true)
  }

  async function toggleFocusOnlySelected() {
    closePopoverImmediately()
    const anchor = getEffectiveAnchor()
    const nextVal = !focusOnlySelected.value
    focusOnlySelected.value = nextVal
    if (nextVal && lockedItem.value) {
      const inside =
        anchor &&
        anchor.streamTs >= lockedItem.value.start_time - FOCUS_PADDING_SEC &&
        anchor.streamTs <= lockedItem.value.end_time + FOCUS_PADDING_SEC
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
      await restoreViewportAnchor(anchor, true)
    }
  }

  function scheduleUpdateViewportCursor() {
    if (disposed || viewportScrollRaf) return
    viewportScrollRaf = window.requestAnimationFrame(() => {
      viewportScrollRaf = 0
      if (performance.now() < suppressScrollSyncUntil) return
      const anchor = captureViewportFrameAnchor()
      viewportStreamTs.value = anchor ? anchor.streamTs : null
    })
  }

  function handleManualScrollIntent() {
    cancelAlignment()
    pinnedZoomAnchor = null
    suppressScrollSyncUntil = 0
  }

  function handleSpritePaneScroll() {
    closePopoverImmediately()
    updateSpritesScrolledFlag()
    if (performance.now() < suppressScrollSyncUntil) return
    pinnedZoomAnchor = null
    scheduleUpdateViewportCursor()
  }

  async function restoreViewportAnchor(anchor: ViewportAnchor, withFlash = false) {
    pinnedZoomAnchor = anchor
    await alignViewportToTimestamp(anchor.streamTs, anchor.targetTopInViewport, {
      withFlash,
      preserveExactCursorTs: true,
    })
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

  function resetSpriteViewport() {
    handleManualScrollIntent()
    closePopoverImmediately()
    clearTimeout(anchorFlashTimer)
    if (viewportScrollRaf) window.cancelAnimationFrame(viewportScrollRaf)
    viewportScrollRaf = 0
    focusOnlySelected.value = false
    anchorFlashFrameIdx.value = null
    viewportStreamTs.value = null
    isSpritesScrolled.value = false
  }

  onMounted(() => {
    window.addEventListener('scroll', handleSpritePaneScroll, { passive: true })
    window.addEventListener('wheel', handleManualScrollIntent, { passive: true })
    window.addEventListener('touchmove', handleManualScrollIntent, { passive: true })
    window.addEventListener('resize', handleSpritePaneScroll, { passive: true })
  })

  onBeforeUnmount(() => {
    disposed = true
    resetSpriteViewport()
    window.removeEventListener('scroll', handleSpritePaneScroll)
    window.removeEventListener('wheel', handleManualScrollIntent)
    window.removeEventListener('touchmove', handleManualScrollIntent)
    window.removeEventListener('resize', handleSpritePaneScroll)
  })

  return {
    sampleIntervalSec, quickMarkBarRef, spriteScrollRef, isSpritesScrolled, thumbGridRef,
    anchorFlashFrameIdx, viewportStreamTs, hoveredCardIdx, popoverStyle, focusOnlySelected,
    coarseFrames, visibleCoarseFrames, focusFrameBounds, isFrameInFocusedRange,
    getActiveSpriteScroller, getEffectiveAnchor, restoreViewportAnchor, resetSpriteViewport,
    scrollSpritesToTop, scrollToTimestampFrame, switchSampleInterval, toggleFocusOnlySelected,
    scheduleUpdateViewportCursor, handleSpritePaneScroll, getFineNeighborhood, onCardMouseEnter,
    cancelClosePopover, scheduleClosePopover, closePopoverImmediately,
  }
}
