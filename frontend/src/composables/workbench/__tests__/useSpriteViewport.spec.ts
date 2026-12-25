import { createApp, h, ref } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { TimelineShotsPayload, UnifiedTimelineFrame } from '../../../api/client'
import type { UnifiedTimelineItem } from '../types'
import { useSpriteViewport } from '../useSpriteViewport'

function frame(index: number, bvid = 'BV1', page = 1): UnifiedTimelineFrame {
  const ts = index * 60
  return {
    global_index: index, bvid, page, cid: page, stream_ts: ts, local_ts: ts, video_ts: ts,
    sheet_index: 0, offset_x: 0, offset_y: 0, width: 160, height: 90, img_x_len: 10, img_y_len: 10,
  }
}

const selection: UnifiedTimelineItem = {
  key: 'item', origin: 'human', start_time: 360, end_time: 540, game_id: 42,
  game_name: 'Game', game_color: '#abcdef', adopted: true, is_unconfirmed: false,
}

function mountViewport(frames = Array.from({ length: 16 }, (_, idx) => frame(idx))) {
  const timeline = ref<TimelineShotsPayload | null>({
    bvid: 'BV1', session_id: 1, source_type: 'official', owner_name: 'archive', offset_sec: 0,
    total_duration: 960, parts: [], sheets: [], total_frames: frames.length, frames,
  })
  const lockedItem = ref<UnifiedTimelineItem | null>(selection)
  const focusedItem = ref<UnifiedTimelineItem | null>(selection)
  const host = document.createElement('div')
  document.body.appendChild(host)
  let viewport!: ReturnType<typeof useSpriteViewport>
  const app = createApp({
    setup() {
      viewport = useSpriteViewport({ timeline, lockedItem, focusedItem })
      return () => h('div', { ref: viewport.spriteScrollRef, style: { overflowY: 'auto' } }, [
        h('div', { ref: viewport.thumbGridRef }, viewport.visibleCoarseFrames.value.map((f) => h('div', {
          key: f.global_index,
          id: 'sprite-frame-' + f.global_index,
          'data-stream-ts': f.stream_ts,
          onMouseenter: (e: MouseEvent) => viewport.onCardMouseEnter(f.global_index, e),
        }))),
      ])
    },
  })
  app.mount(host)
  const pane = viewport.spriteScrollRef.value!
  Object.defineProperty(pane, 'clientHeight', { value: 500 })
  vi.spyOn(pane, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, 100, 800, 500))
  const scroll = vi.spyOn(pane, 'scrollTo').mockImplementation(() => {})
  const unmount = () => {
    if (!host.isConnected) return
    app.unmount()
    host.remove()
  }
  cleanup = unmount
  return { viewport, timeline, lockedItem, focusedItem, pane, scroll, unmount }
}

let cleanup: (() => void) | undefined
afterEach(() => {
  cleanup?.()
  cleanup = undefined
  vi.useRealTimers()
})

describe('useSpriteViewport', () => {
  it('keeps part boundaries, source changes and the final frame at a coarse interval', async () => {
    const { viewport, timeline } = mountViewport([
      frame(0), frame(1), frame(2, 'BV1', 2), frame(3, 'BV2', 2),
      frame(4, 'BV2', 2), frame(5, 'BV2', 2), frame(6, 'BV2', 2), frame(7, 'BV2', 2),
    ])
    expect(viewport.coarseFrames.value.map((f) => f.global_index)).toEqual([0, 2, 3, 6, 7])
    await viewport.switchSampleInterval(0)
    expect(viewport.coarseFrames.value).toHaveLength(8)
    timeline.value = null
    expect(viewport.visibleCoarseFrames.value).toEqual([])
    expect(viewport.focusFrameBounds.value).toBeNull()
  })

  it('filters by the locked item but highlights the hovered item within the filtered list', async () => {
    const { viewport, focusedItem, lockedItem } = mountViewport()
    await viewport.toggleFocusOnlySelected()
    expect(viewport.visibleCoarseFrames.value.map((f) => f.stream_ts)).toEqual([180, 360, 540, 720])
    expect(viewport.isFrameInFocusedRange(0)).toBe(false)
    expect(viewport.isFrameInFocusedRange(1)).toBe(true)
    focusedItem.value = { ...selection, start_time: 680, end_time: 705 }
    expect(viewport.focusFrameBounds.value).toMatchObject({ startIdx: 3, endIdx: 3 })
    lockedItem.value = null
    expect(viewport.visibleCoarseFrames.value).toEqual(viewport.coarseFrames.value)
  })

  it('selects nine original frames near the beginning, middle and end regardless of sampling', () => {
    const { viewport } = mountViewport()
    for (const [center, first] of [[0, 0], [8, 4], [15, 7]]) {
      expect(viewport.getFineNeighborhood(center).map((f) => f.global_index))
        .toEqual(Array.from({ length: 9 }, (_, i) => first + i))
    }
  })

  it('pins exact time through zooms, cancels superseded alignment and honors manual scroll', async () => {
    vi.useFakeTimers()
    const { viewport, scroll } = mountViewport()
    const card = document.getElementById('sprite-frame-6')!
    vi.spyOn(card, 'getBoundingClientRect').mockReturnValue(new DOMRect(40, 235, 160, 90))
    const earlier = viewport.switchSampleInterval(60, 100)
    const latest = viewport.switchSampleInterval(180, 375)
    await Promise.all([earlier, latest])
    expect(scroll).toHaveBeenCalledTimes(1)
    expect(scroll).toHaveBeenCalledWith({ top: 119, behavior: 'instant' })
    expect(viewport.anchorFlashFrameIdx.value).toBe(6)
    await viewport.switchSampleInterval(60)
    expect(viewport.viewportStreamTs.value).toBe(375)
    expect(viewport.getEffectiveAnchor()?.targetTopInViewport).toBe(116)
    window.dispatchEvent(new Event('wheel'))
    window.dispatchEvent(new Event('scroll'))
    vi.advanceTimersByTime(50)
    expect(viewport.viewportStreamTs.value).toBe(360)
    vi.advanceTimersByTime(1400)
    expect(viewport.anchorFlashFrameIdx.value).toBeNull()
  })

  it('positions the popover after hovering and cancels delayed close on entry', () => {
    vi.useFakeTimers()
    const { viewport } = mountViewport()
    const card = document.getElementById('sprite-frame-3')!
    vi.spyOn(card, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, window.innerHeight - 100, 160, 90))
    card.dispatchEvent(new MouseEvent('mouseenter'))
    vi.advanceTimersByTime(139)
    expect(viewport.hoveredCardIdx.value).toBeNull()
    vi.advanceTimersByTime(1)
    expect(viewport.hoveredCardIdx.value).toBe(3)
    expect(viewport.popoverStyle.value).toMatchObject({ left: '12px', bottom: '106px' })
    viewport.scheduleClosePopover()
    viewport.cancelClosePopover()
    vi.advanceTimersByTime(200)
    expect(viewport.hoveredCardIdx.value).toBe(3)
    viewport.scheduleClosePopover()
    vi.advanceTimersByTime(160)
    expect(viewport.hoveredCardIdx.value).toBeNull()
  })

  it('discards pending hover, scroll and zoom work during reset and unmount', async () => {
    vi.useFakeTimers()
    const { viewport, scroll, unmount } = mountViewport()
    const removeListener = vi.spyOn(window, 'removeEventListener')
    const card = document.getElementById('sprite-frame-0')!
    const pending = viewport.switchSampleInterval(60, 0)
    viewport.scheduleUpdateViewportCursor()
    card.dispatchEvent(new MouseEvent('mouseenter'))
    viewport.resetSpriteViewport()
    await pending
    vi.advanceTimersByTime(1500)
    expect(scroll).not.toHaveBeenCalled()
    expect(viewport.sampleIntervalSec.value).toBe(60)
    expect(viewport.hoveredCardIdx.value).toBeNull()
    expect(viewport.viewportStreamTs.value).toBeNull()
    card.dispatchEvent(new MouseEvent('mouseenter'))
    viewport.scheduleUpdateViewportCursor()
    unmount()
    vi.advanceTimersByTime(1500)
    expect(viewport.hoveredCardIdx.value).toBeNull()
    expect(removeListener).toHaveBeenCalledWith('scroll', viewport.handleSpritePaneScroll)
    expect(removeListener).toHaveBeenCalledWith('resize', viewport.handleSpritePaneScroll)
    expect(removeListener).toHaveBeenCalledWith('wheel', expect.any(Function))
    expect(removeListener).toHaveBeenCalledWith('touchmove', expect.any(Function))
  })
})
