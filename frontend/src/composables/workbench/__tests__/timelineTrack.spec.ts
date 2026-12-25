import { createApp, h, nextTick, type App } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { TimelineShotsPayload, UnifiedTimelineFrame } from '../../../api/client'
import WorkbenchTimelineTrack from '../../../components/workbench/WorkbenchTimelineTrack.vue'

let app: App | undefined
afterEach(() => {
  app?.unmount()
  document.body.replaceChildren()
})

function renderTrack(count: number) {
  const frames = Array.from({ length: count }, (_, i): UnifiedTimelineFrame => ({
    global_index: i, stream_ts: 10 * i, video_ts: 10 * i, page: 1, cid: 44, local_ts: 10 * i,
    sheet_index: 0, offset_x: 0, offset_y: 0, width: 160, height: 90, img_x_len: 1, img_y_len: 1,
  }))
  const timeline: TimelineShotsPayload = {
    bvid: 'BV123', session_id: 1, source_type: 'official', owner_name: '测试', offset_sec: 0,
    total_duration: 100, parts: [], sheets: ['data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw=='],
    total_frames: frames.length, frames,
  }
  const mark = vi.fn()
  const cursor = vi.fn()
  const root = document.body.appendChild(document.createElement('div'))
  app = createApp({ render: () => h(WorkbenchTimelineTrack, {
    timeline, density: 'normal', streamAxisStart: 0, streamAxisSpan: 100, timelineGaps: [],
    effectiveTimelineItems: [], focusedItem: null, markStart: null, markEnd: null, pickTarget: 'start',
    viewportStreamTs: null, onMark: mark, onCursor: cursor,
  }) })
  app.mount(root)
  const bar = root.querySelector<HTMLElement>('.cursor-crosshair')!
  vi.spyOn(bar, 'getBoundingClientRect').mockReturnValue(new DOMRect(100, 0, 200, 40))
  return { root, bar, mark, cursor }
}

describe('工作台总时间轴', () => {
  it('按点击位置选择最近帧，支持移入预览后直接选取胶片', async () => {
    const { root, bar, mark, cursor } = renderTrack(11)
    bar.dispatchEvent(new MouseEvent('click', { clientX: 211 }))
    expect(cursor).toHaveBeenCalledWith(56)
    expect(mark).toHaveBeenCalledWith(60)
    await nextTick()
    const previews = root.querySelectorAll<HTMLElement>('.grid-cols-7 > div')
    expect(previews.length).toBe(7)
    previews[0].click()
    expect(mark).toHaveBeenLastCalledWith(30)
    bar.parentElement!.dispatchEvent(new MouseEvent('mouseleave'))
    await nextTick()
    expect(root.querySelector('.grid-cols-7')).toBeNull()
  })

  it('没有缩略帧时不生成打标时间', () => {
    const { bar, mark, cursor } = renderTrack(0)
    bar.dispatchEvent(new MouseEvent('click', { clientX: 180 }))
    expect(mark).not.toHaveBeenCalled()
    expect(cursor).not.toHaveBeenCalled()
  })
})
