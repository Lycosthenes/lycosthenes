import { createApp, h, nextTick, ref, type App } from 'vue'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import {
  api, type PartVideoshotCacheItem, type SegmentItem, type StreamSession, type TimelineShotsPayload,
  type VideoItem, type VideoMetaInput, type VideoPart,
} from '../../../api/client'
import * as bridge from '../../../lib/biliBridge'
import WorkbenchAlignPanel from '../../../components/workbench/WorkbenchAlignPanel.vue'
import { loadSourceTimeline } from '../timelineSources'
import { useWorkbenchData } from '../useWorkbenchData'

vi.mock('../../../stores/appStore', () => ({
  useSiteStore: () => ({ siteInfo: ref(null), ensureSiteInfo: async () => null }),
}))

function source(bvid: string, offset_sec = 0): VideoItem {
  const parts = [{ bvid, page: 1, cid: 17, duration: 60, start_offset: 0 } as VideoPart]
  return { bvid, session_id: 1, source_type: 'official', title: bvid, offset_sec, duration: 60, parts } as VideoItem
}
function shots(bvid: string, empty = false): TimelineShotsPayload {
  const frames = empty ? [] : [{
    global_index: 0, stream_ts: 15, video_ts: 15, local_ts: 15, cid: 17, page: 1,
    sheet_index: 0, img_x_len: 1, img_y_len: 1, width: 160, height: 90, offset_x: 0, offset_y: 0,
  }]
  return {
    bvid, session_id: 1, source_type: 'official', owner_name: '官方', offset_sec: 0,
    parts: source(bvid).parts!, total_duration: 60, sheets: ['sprite.jpg'], total_frames: frames.length, frames,
  }
}
const session = (...videos: VideoItem[]) => ({ id: 1, videos, title: '直播', stream_date: '2026-12-01' } as StreamSession)
const diagnostics = { totalParts: 1, failedParts: 0, okParts: 1, rateLimited412: false, lastError: '' }
const rawPartShots = [{ cid: 17 } as PartVideoshotCacheItem]

let app: App | undefined
function mountData() {
  const bvid = ref('A')
  const onReset = vi.fn()
  const onReady = vi.fn(async () => {})
  const loadDrafts = vi.fn(async () => {})
  let data!: ReturnType<typeof useWorkbenchData>
  app = createApp({
    setup() {
      data = useWorkbenchData({ bvid, onReset, onReady, loadDrafts })
      return () => h('main')
    },
  })
  app.mount(document.createElement('div'))
  return { bvid, data, onReset, onReady, loadDrafts }
}
beforeEach(() => {
  vi.spyOn(bridge, 'isBiliBridgeAvailable').mockReturnValue(false)
  vi.spyOn(bridge, 'waitForBiliBridge').mockResolvedValue(false)
  vi.spyOn(api, 'getVideoWithSession').mockImplementation(async bvid => ({
    video: source(bvid), session: session(source(bvid)),
  }))
  vi.spyOn(api, 'getSessionSegments').mockResolvedValue({ segments: [] })
  vi.spyOn(api, 'getVideoTimelineShots').mockImplementation(async bvid => shots(bvid))
  vi.spyOn(api, 'cacheVideoShots').mockResolvedValue({ bvid: 'A', cached_parts: 1, skipped_parts: 0 })
  vi.spyOn(api, 'invalidateTimelineCache').mockResolvedValue(undefined)
})
afterEach(() => {
  app?.unmount()
  app = undefined
})

it('并行加载多段官方回放，保留独立的对齐源和原始缓存时间', async () => {
  const a = source('A', -10)
  const b = source('B', 100)
  const raw = shots('A')
  vi.mocked(api.getVideoWithSession).mockResolvedValue({ video: a, session: session(a, b) })
  vi.mocked(api.getVideoTimelineShots).mockImplementation(async id => id === 'A' ? raw : shots(id))
  const { data, onReady } = mountData()
  await vi.waitFor(() => expect(onReady).toHaveBeenCalledOnce())
  expect(data.timeline.value?.frames.map(f => f.stream_ts)).toEqual([5, 115])
  expect(data.alignTimeline.value?.frames.map(f => f.stream_ts)).toEqual([5])
  expect(raw.frames[0].stream_ts).toBe(15)
  expect(raw.offset_sec).toBe(0)
  data.singleOfficialOnly.value = true
  expect(data.timeline.value).toBe(data.alignTimeline.value)
  expect(data.isCompositeOfficial.value).toBe(false)
  expect(api.getVideoTimelineShots).toHaveBeenCalledTimes(2)
})

it('主源请求失败但仍有分 P 结构时，保留串联结果且不把它当作单场对齐源', async () => {
  const a = source('A')
  vi.mocked(api.getVideoWithSession).mockResolvedValue({ video: a, session: session(a, source('B', 120)) })
  vi.mocked(api.getVideoTimelineShots).mockRejectedValueOnce(new Error('offline'))
  const { data, onReady } = mountData()
  await vi.waitFor(() => expect(onReady).toHaveBeenCalledOnce())
  expect(data.timeline.value?.frames[0].bvid).toBe('B')
  expect(data.alignTimeline.value).toBeNull()
  expect(data.canToggleMerged.value).toBe(false)
  expect(data.loadError.value).toBe('')
})

it('录播不混入同场官方源，强制重试时重读站内缓存', async () => {
  const video = { ...source('A'), source_type: 'third_party' as const }
  vi.mocked(api.getVideoWithSession).mockResolvedValue({ video, session: session(video, source('B'), source('C')) })
  const { data, onReady } = mountData()
  await vi.waitFor(() => expect(onReady).toHaveBeenCalledOnce())
  expect(api.getVideoTimelineShots).toHaveBeenCalledOnce()
  const guard = data.workspaceGuard()
  await data.loadWorkspace(true)
  expect(guard()).toBe(false)
  expect(api.getVideoWithSession).toHaveBeenLastCalledWith('A', { force: true })
  expect(api.getVideoTimelineShots).toHaveBeenLastCalledWith('A', { force: true })
})

it('切到新视频后忽略旧时间轴，不再尝试旧视频的本地补拉', async () => {
  let finish!: (timeline: TimelineShotsPayload) => void
  vi.mocked(api.getVideoTimelineShots).mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
  const { data, bvid, onReady } = mountData()
  await vi.waitFor(() => expect(api.getVideoTimelineShots).toHaveBeenCalledOnce())
  bvid.value = 'B'
  await vi.waitFor(() => expect(onReady).toHaveBeenCalledOnce())
  finish(shots('A', true))
  await new Promise(resolve => setTimeout(resolve, 0))
  expect(bridge.waitForBiliBridge).not.toHaveBeenCalled()
  expect(data.timeline.value?.bvid).toBe('B')
  expect(data.video.value?.bvid).toBe('B')
  expect(onReady).toHaveBeenCalledOnce()
})

it('迟到的首屏切片不能覆盖编辑后重新获取的记录', async () => {
  let finish!: (value: { segments: SegmentItem[] }) => void
  vi.mocked(api.getSessionSegments)
    .mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    .mockResolvedValueOnce({ segments: [{ uuid: 'new' } as SegmentItem], my_pub_user_id: 'author' })
  const { data, onReady } = mountData()
  await vi.waitFor(() => expect(api.getSessionSegments).toHaveBeenCalledOnce())
  await data.reloadSegments()
  finish({ segments: [{ uuid: 'old' } as SegmentItem] })
  await vi.waitFor(() => expect(onReady).toHaveBeenCalledOnce())
  expect(data.segments.value.map(s => s.uuid)).toEqual(['new'])
  expect(data.myPubUserId.value).toBe('author')
})

it('脚本晚于首屏加载就绪时补拉空帧，成功回写后清理时间轴缓存', async () => {
  vi.mocked(api.getVideoTimelineShots).mockResolvedValue(shots('A', true))
  const local = vi.spyOn(bridge, 'fetchLocalTimelineShotsForExistingVideo').mockResolvedValue({
    timeline: shots('A'), diagnostics, rawPartShots,
  })
  const { data, onReady } = mountData()
  await vi.waitFor(() => expect(onReady).toHaveBeenCalledOnce())
  expect(data.timeline.value?.frames).toHaveLength(0)
  vi.mocked(bridge.isBiliBridgeAvailable).mockReturnValue(true)
  window.dispatchEvent(new Event('biliup:bridge-ready'))
  await vi.waitFor(() => expect(onReady).toHaveBeenCalledTimes(2))
  expect(local).toHaveBeenCalledOnce()
  expect(api.cacheVideoShots).toHaveBeenCalledExactlyOnceWith('A', rawPartShots)
  expect(api.invalidateTimelineCache).toHaveBeenCalledExactlyOnceWith('A')
  expect(data.shotFetchDiagnostics.value).toEqual(diagnostics)
  window.dispatchEvent(new Event('biliup:bridge-ready'))
  expect(api.getVideoWithSession).toHaveBeenCalledTimes(2)
})

it('等待脚本期间收到就绪事件且补拉失败时，保留诊断并避免重复拉取', async () => {
  vi.mocked(api.getVideoTimelineShots).mockResolvedValue(shots('A', true))
  vi.mocked(bridge.waitForBiliBridge).mockImplementation(async () => {
    vi.mocked(bridge.isBiliBridgeAvailable).mockReturnValue(true)
    window.dispatchEvent(new Event('biliup:bridge-ready'))
    return true
  })
  vi.spyOn(bridge, 'fetchLocalTimelineShotsForExistingVideo').mockRejectedValue(new Error('HTTP 412'))
  const { data, onReady } = mountData()
  await vi.waitFor(() => expect(onReady).toHaveBeenCalledOnce())
  expect(data.shotFetchDiagnostics.value).toMatchObject({ rateLimited412: true, failedParts: 1 })
  expect(api.getVideoWithSession).toHaveBeenCalledOnce()
  expect(api.cacheVideoShots).not.toHaveBeenCalled()
})

it('未入库时用本地元数据展示，按 BV 取回关联场次后再获取草稿', async () => {
  vi.mocked(api.getVideoWithSession).mockRejectedValue(new Error('未收录'))
  vi.mocked(bridge.isBiliBridgeAvailable).mockReturnValue(true)
  const video = { ...source('A'), session_id: 0 }
  vi.spyOn(bridge, 'fetchLocalVideoWorkbench').mockResolvedValue({
    video, session: { ...session(video), id: 0 }, timeline: shots('A'), videoMeta: { bvid: 'A' } as VideoMetaInput,
  })
  vi.spyOn(api, 'getSegmentsByBVID').mockResolvedValue({ bvid: 'A', registered: true, session_id: 9, segments: [] })
  const { data, onReady, loadDrafts } = mountData()
  await vi.waitFor(() => expect(onReady).toHaveBeenCalledOnce())
  expect(data.localVideoMeta.value?.bvid).toBe('A')
  expect(data.session.value?.id).toBe(9)
  expect(data.video.value?.session_id).toBe(9)
  expect(loadDrafts).toHaveBeenCalledOnce()
  expect(api.getSessionSegments).not.toHaveBeenCalled()
})

it('缓存回写失败不会丢弃已加载的本地画面或清掉旧缓存', async () => {
  vi.mocked(bridge.isBiliBridgeAvailable).mockReturnValue(true)
  vi.mocked(api.getVideoTimelineShots).mockRejectedValue(new Error('offline'))
  vi.mocked(api.cacheVideoShots).mockRejectedValue(new Error('offline'))
  const video = source('A', 60)
  const result = await loadSourceTimeline(video, {
    current: () => true, primary: true,
    loadLocalVideo: async () => ({
      video, session: session(video), timeline: shots('A'), rawPartShots, videoMeta: { bvid: 'A' } as VideoMetaInput,
    }),
  })
  expect(result.timeline?.frames[0].stream_ts).toBe(75)
  expect(result.videoMeta?.bvid).toBe('A')
  expect(api.cacheVideoShots).toHaveBeenCalledOnce()
  expect(api.invalidateTimelineCache).not.toHaveBeenCalled()
})

it('切换对齐参照源后，慢响应不能替换当前画面', async () => {
  let finish!: (value: TimelineShotsPayload) => void
  vi.mocked(api.getVideoTimelineShots).mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
  const video = source('A')
  app = createApp(WorkbenchAlignPanel, {
    showAlignPanel: true, showAddSourceBox: false, video, session: session(video, source('B'), source('C')),
    allSessions: [], timeline: shots('A'), alignTimeline: shots('A'),
  })
  const root = document.createElement('div')
  app.mount(root)
  const select = root.querySelector<HTMLOptionElement>('option[value="C"]')!.parentElement as HTMLSelectElement
  select.value = 'C'
  select.dispatchEvent(new Event('change'))
  await vi.waitFor(() => expect(root.textContent).toContain('基准源 (C)'))
  finish(shots('B'))
  await new Promise(resolve => setTimeout(resolve, 0))
  await nextTick()
  expect(root.textContent).toContain('基准源 (C)')
  expect(root.textContent).not.toContain('基准源 (B)')
})

it('旧切片请求失败时不应触发整场回退', async () => {
  let fail!: (error: Error) => void
  vi.mocked(api.getSessionSegments).mockImplementationOnce(() => new Promise((_, reject) => { fail = reject }))
  const { data, onReady } = mountData()
  await vi.waitFor(() => expect(api.getSessionSegments).toHaveBeenCalledOnce())
  await data.reloadSegments()
  fail(new Error('old'))
  await vi.waitFor(() => expect(onReady).toHaveBeenCalledOnce())
  expect(data.loadError.value).toBe('')
  expect(bridge.waitForBiliBridge).not.toHaveBeenCalled()
  expect(data.timeline.value?.bvid).toBe('A')
})

it('卸载期间完成的本地请求不回写缓存或恢复旧焦点', async () => {
  vi.mocked(bridge.isBiliBridgeAvailable).mockReturnValue(true)
  vi.mocked(api.getVideoTimelineShots).mockResolvedValue(shots('A', true))
  let finish!: () => void
  const local = vi.spyOn(bridge, 'fetchLocalTimelineShotsForExistingVideo').mockImplementation(() =>
    new Promise(resolve => { finish = () => resolve({ timeline: shots('A'), rawPartShots, diagnostics }) })
  )
  const { data, onReady } = mountData()
  await vi.waitFor(() => expect(local).toHaveBeenCalledOnce())
  app!.unmount()
  app = undefined
  finish()
  await new Promise(resolve => setTimeout(resolve, 0))
  window.dispatchEvent(new Event('biliup:bridge-ready'))
  expect(api.cacheVideoShots).not.toHaveBeenCalled()
  expect(api.getVideoWithSession).toHaveBeenCalledOnce()
  expect(onReady).not.toHaveBeenCalled()
  expect(data.timeline.value).toBeNull()
})
