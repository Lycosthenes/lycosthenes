import { createApp, nextTick, type App } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import {
  api, type AIAnalysisJob, type AIStatusInfo, type IdentityProfile, type SegmentItem, type StreamSession, type TimelineShotsPayload, type VideoItem,
} from '../../api/client'
import * as composer from '../../composables/workbench/timelineComposer'
import { useIdentityStore, useSiteStore } from '../../stores/appStore'
import WorkbenchView from '../WorkbenchView.vue'

const videos = [0, 900].map((offset, idx) => ({
  id: idx + 1, session_id: 1, bvid: 'BV' + idx, title: (19 + idx) + '点场',
  source_type: 'official', owner_name: '官方', duration: 720, offset_sec: offset,
  title_games: idx ? ['游戏甲', '游戏乙'] : ['游戏甲'],
} as VideoItem))
const session = {
  id: 1, title: '回放', videos, stream_date: '2026-12-20', has_official: true,
  has_third_party: false, segment_count: 1, max_duration: 1620,
} satisfies StreamSession
const segment = {
  uuid: 'a', game_id: 3, start_time: 360, end_time: 540, adopted: true, sub_tag: '挑战', note: '备注',
  game: { id: 3, name: '游戏甲', color: '#abcdef', quick_tags: '单人，双人', parent: { name: '系列' } },
} as SegmentItem
const catalog = { local: [segment.game!], parents: [], steam: [], bangumi: [], modrinth: [] }

function shots(video: VideoItem): TimelineShotsPayload {
  const count = video.offset_sec ? 1 : 2
  const duration = video.duration / count
  const frames = Array.from({ length: 12 }, (_, i) => ({
    global_index: i, stream_ts: i * 60 + video.offset_sec, video_ts: i * 60,
    page: Math.floor(i * 60 / duration) + 1, cid: i, local_ts: (i * 60) % duration,
    sheet_index: 0, offset_x: 0, offset_y: 0, width: 160, height: 90, img_x_len: 4, img_y_len: 3,
  }))
  return {
    bvid: video.bvid, session_id: 1, owner_name: '官方', source_type: 'official', offset_sec: video.offset_sec,
    parts: Array.from({ length: count }, (_, i) => ({
      id: i, video_id: video.id, bvid: video.bvid, page: i + 1, cid: i, part_title: 'P' + (i + 1),
      start_offset: i * duration, duration,
    })),
    total_duration: video.duration, total_frames: frames.length, frames, sheets: ['sprite.jpg'],
  }
}

let app: App
let router: ReturnType<typeof createRouter>
const get = (selector: string) => document.querySelector<HTMLElement>(selector)!
async function click(selector: string) {
  get(selector).click()
  await nextTick()
}
function button(label: string) {
  return Array.from(document.querySelectorAll('button')).find(el => el.textContent?.trim() === label)!
}
async function clickText(label: string) {
  button(label).click()
  await nextTick()
}
async function changeVideo(query = '') {
  await router.push('/workbench/BV1' + query)
  await vi.waitFor(() => expect(get('[data-stream-ts="900"]')).toBeTruthy())
}
const source = 'button[title^="当前源"]'
const layout = 'button[title^="自定义雪碧图"]'
const start = 'button[title^="点选起点"]'
const end = 'button[title^="点选终点"]'
const copy = 'button[title^="自动按当前视频源"]'
const sessions = 'button[aria-label="切换场次"]'
const tags = 'button[title^="选择或自定义玩法"]'

function keydown(key: string, target: EventTarget = window) {
  target.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true }))
  return nextTick()
}

beforeEach(async () => {
  vi.spyOn(api, 'getSiteInfo').mockResolvedValue({
    target_up_mid: 1, target_up_name: 'Test', pure_data_mode: true, stats: { videos: 2, games: 1, segments: 1 },
  })
  vi.spyOn(api, 'listSessions').mockResolvedValue({ items: [session], total: 1, has_more: false })
  vi.spyOn(api, 'getVideoWithSession').mockImplementation(async bvid => ({
    video: videos.find(v => v.bvid === bvid)!, session,
  }))
  vi.spyOn(api, 'getSessionAIDrafts').mockResolvedValue({ job: null, status: {} as AIStatusInfo })
  vi.spyOn(api, 'getSessionSegments').mockResolvedValue({ segments: [
    segment, { ...segment, uuid: 'gap', start_time: 720, end_time: 840 },
    { ...segment, uuid: 'b', start_time: 960, end_time: 1100, sub_tag: '', note: '' },
  ] })
  vi.spyOn(api, 'getVideoTimelineShots').mockImplementation(async bvid => shots(videos.find(v => v.bvid === bvid)!))
  router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/workbench/:bvid', component: WorkbenchView }],
  })
  await router.push('/workbench/BV0')
  app = createApp(WorkbenchView)
  app.use(router)
  app.mount(document.body.appendChild(document.createElement('div')))
  await vi.waitFor(() => expect(get('[data-stream-ts="900"]')).toBeTruthy())
})
afterEach(() => {
  app.unmount()
  useIdentityStore().identity.value = null
  const site = useSiteStore().siteInfo.value
  if (site) site.admin_enabled = false
  document.body.replaceChildren()
  localStorage.clear()
  vi.unstubAllGlobals()
})

it('切换打标栏布局保留步长、选区及焦点，清空操作按层次处理', async () => {
  await click('[data-stream-ts="180"]')
  await click('[data-stream-ts="540"]')
  expect(document.body.textContent).toContain('区间 03:00 ~ 09:00')
  await click('[aria-label="起点增加5秒"]')
  expect(document.body.textContent).not.toContain('区间 03:00 ~ 09:00')
  expect(get(end).getAttribute('aria-pressed')).toBe('true')
  await click('#sidebar-item-seg-a')
  await click('[title^="中筛"]')
  await click(layout)
  await clickText('经典两行')
  expect(get(start).textContent).toContain('03:05')
  expect(get(end).textContent).toContain('09:00')
  expect(get('[title^="中筛"]').getAttribute('aria-pressed')).toBe('true')
  expect(get('[title^="只展示本段"]').textContent).toContain('仅看本段')
  for (const selector of ['[aria-label="打标动作台"]', '[title^="清空当前起止"]', '[title^="只展示本段"]']) {
    expect(get(selector)).toBeTruthy()
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await nextTick()
    expect(get(selector)).toBeNull()
  }
})

it('片源、布局、场次和快捷标签保持互斥，输入框内 Esc 只关闭当前面板', async () => {
  await click('#sidebar-item-seg-a button[title*="载入左侧"]')
  await click(source)
  await click(layout)
  expect(get(source).getAttribute('aria-expanded')).toBe('false')
  await click(sessions)
  expect(get(layout).getAttribute('aria-expanded')).toBe('false')
  const search = get('input[placeholder^="快速搜索日期"]')
  await keydown('i', search)
  await keydown('Escape', search)
  expect(get(sessions).getAttribute('aria-expanded')).toBe('false')
  await click(sessions)
  await click(tags)
  expect(get(sessions).getAttribute('aria-expanded')).toBe('false')
  const field = get('input[placeholder^="或自定义"]')
  await keydown('Escape', field)
  expect(get(tags).getAttribute('aria-expanded')).toBe('false')
  expect(get(start).textContent).toContain('06:00')
  expect(get(end).textContent).toContain('09:00')
})

it('点击菜单内的选项保持展开，点击会阻止事件冒泡的微调按钮也能收起菜单', async () => {
  await click('#sidebar-item-seg-a button[title*="载入左侧"]')
  await click(layout)
  await clickText('经典两行')
  expect(get(layout).getAttribute('aria-expanded')).toBe('true')
  await click('[aria-label="终点减少5秒"]')
  expect(get(layout).getAttribute('aria-expanded')).toBe('false')
  expect(get(end).textContent).toContain('08:55')
})

it('选择当前片源只收起菜单，换源和从场次抽屉返回各加载一次', async () => {
  await click(source)
  await click('button[title="19点场"]')
  expect(get(source).getAttribute('aria-expanded')).toBe('false')
  expect(api.getVideoWithSession).toHaveBeenCalledOnce()
  await click(source)
  await click('button[title="20点场"]')
  await vi.waitFor(() => expect(get('h1')?.textContent).toBe('20点场'))
  expect(router.currentRoute.value.path).toBe('/workbench/BV1')
  await click(sessions)
  const sessionButton = Array.from(document.querySelectorAll('button')).find(b => b.textContent?.includes('已标 1 段'))!
  sessionButton.click()
  await vi.waitFor(() => expect(get('h1')?.textContent).toBe('19点场'))
  expect(api.getVideoWithSession).toHaveBeenCalledTimes(3)
  expect(get(sessions).getAttribute('aria-expanded')).toBe('false')
})

it('从提交入口选择标题提示，只给打标栏填入游戏，不直接提交片段', async () => {
  vi.spyOn(api, 'searchGamesForTagging').mockResolvedValue(catalog)
  const save = vi.spyOn(api, 'createSegment').mockResolvedValue(segment)
  await click('[data-stream-ts="180"]')
  await click('[data-stream-ts="360"]')
  await clickText('提交此片段')
  await vi.waitFor(() => expect(get('dialog[open] input[autofocus]')).toMatchObject({ value: '' }))
  const hints = Array.from(document.querySelectorAll('dialog button')).filter(b => /^游戏[甲乙]$/.test(b.textContent!.trim()))
  expect(hints.map(b => b.textContent?.trim())).toEqual(['游戏甲', '游戏乙'])
  await clickText('游戏甲')
  await vi.waitFor(() => expect(get('dialog[open]')).toBeNull())
  expect(get('button[title="系列 · 游戏甲"]')).toBeTruthy()
  expect(save).not.toHaveBeenCalled()
  expect(get(end).textContent).toContain('06:00')
})

it('管理员为 AI 草稿选游戏保留任务编号，取消后手工选游戏不再修改草稿', async () => {
  const site = useSiteStore().siteInfo.value!
  site.admin_enabled = true
  vi.mocked(api.getSiteInfo).mockResolvedValue(site)
  useIdentityStore().identity.value = { is_admin: true } as IdentityProfile
  const job = { id: 27, status: 'done', drafts: [
    { id: 'known', start_time: 0, end_time: 120, game_name: '旧名', suggested_name: '游戏乙', status: 'pending' },
    { id: 'unknown', start_time: 120, end_time: 240, game_name: '未知游戏', status: 'pending' },
  ] } as AIAnalysisJob
  vi.mocked(api.getSessionAIDrafts).mockResolvedValue({ job, status: {} as AIStatusInfo })
  vi.spyOn(api, 'searchGamesForTagging').mockResolvedValue(catalog)
  const update = vi.spyOn(api, 'updateSessionAIDraft').mockResolvedValue({ job })
  await changeVideo()
  expect(button('AI 分析')).toBeTruthy()
  await clickText('换游戏')
  expect(get('dialog input[autofocus]')).toMatchObject({ value: '游戏乙' })
  await clickText('游戏甲')
  await vi.waitFor(() => expect(update).toHaveBeenCalledExactlyOnceWith(1, 'known', { draft_job_id: 27, game_id: 3 }))
  await clickText('指定')
  expect(get('dialog input[autofocus]')).toMatchObject({ value: '' })
  get('dialog[open]').dispatchEvent(new Event('cancel', { cancelable: true }))
  await nextTick()
  await click('button[title^="③ 选择游戏"]')
  await clickText('游戏甲')
  expect(get('button[title="系列 · 游戏甲"]')).toBeTruthy()
  expect(update).toHaveBeenCalledOnce()
})

it('微调片段、选择快捷标签并模拟保存，下一段衔接新终点', async () => {
  const save = vi.spyOn(api, 'createSegment').mockResolvedValue(segment)
  await click('#sidebar-item-seg-a button[title*="载入左侧"]')
  expect(get(tags).textContent).toContain('#挑战')
  await click(tags)
  await clickText('#双人')
  expect(get('input[placeholder^="或自定义"]')).toBeNull()
  await click(layout)
  await clickText('独立占行')
  expect(get('input[placeholder^="或自定义"]')).toMatchObject({ value: '双人' })
  await click('[aria-label="终点减少5秒"]')
  await clickText('提交此片段')
  expect(save).toHaveBeenCalledWith(expect.objectContaining({
    bvid: 'BV0', start_time: 360, end_time: 535, sub_tag: '双人', note: '备注', replace_uuid: 'a',
  }))
  await vi.waitFor(() => expect(get(start).textContent).toContain('08:55'))
  expect(get(end).textContent).toContain('待点选')
  expect(get('input[placeholder^="备注"]')).toMatchObject({ value: '' })
})

it('提交串联回放的后一场只发送一次，等待期间修改的终点保留', async () => {
  let finish!: (value: SegmentItem) => void
  const save = vi.spyOn(api, 'createSegment').mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
  await click('#sidebar-item-seg-b button[title*="载入左侧"]')
  await clickText('提交此片段')
  expect(button('提交此片段').disabled).toBe(true)
  await clickText('提交此片段')
  await click('[aria-label="终点减少5秒"]')
  expect(save).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({
    bvid: 'BV1', session_id: 1, start_time: 960, end_time: 1100, replace_uuid: 'b',
  }))
  finish({ ...segment, uuid: 'b' })
  await vi.waitFor(() => expect(button('提交此片段').disabled).toBe(false))
  expect(get(start).textContent).toContain('16:00')
  expect(get(end).textContent).toContain('18:15')
  expect(document.body.textContent).not.toContain('下一段起点已自动衔接')
})

it('切换视频后旧提交不能重置新选区或重刷片段', async () => {
  let finish!: (value: SegmentItem) => void
  vi.spyOn(api, 'createSegment').mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
  await click('#sidebar-item-seg-a button[title*="载入左侧"]')
  await clickText('提交此片段')
  await changeVideo()
  await click('[data-stream-ts="900"]')
  await click('[data-stream-ts="1080"]')
  finish(segment)
  await nextTick()
  expect(api.getSessionSegments).toHaveBeenCalledTimes(2)
  expect(get(start).textContent).toContain('15:00')
  expect(get(end).textContent).toContain('18:00')
  expect(button('提交此片段').disabled).toBe(false)
})

it('断播空档回退当前视频，首标后用新场次编号刷新片段和草稿', async () => {
  const video = { ...videos[1], session_id: 0 }
  vi.mocked(api.getVideoWithSession).mockResolvedValueOnce({ video, session: { ...session, id: 0 } })
  vi.spyOn(api, 'getSegmentsByBVID').mockResolvedValueOnce({
    bvid: 'BV1', registered: false, session_id: 0, segments: [{ ...segment, start_time: 720, end_time: 840 }],
  })
  const save = vi.spyOn(api, 'createSegment').mockResolvedValue({ ...segment, session_id: 42 })
  await changeVideo('?seg=a')
  await vi.waitFor(() => expect(document.body.textContent).toContain('已定位到「游戏甲」'))
  await click('#sidebar-item-seg-a button[title*="载入左侧"]')
  await clickText('提交此片段')
  expect(save).toHaveBeenCalledWith(expect.objectContaining({
    session_id: undefined, bvid: 'BV1', start_time: 720, end_time: 840,
  }))
  await vi.waitFor(() => expect(api.getSessionAIDrafts).toHaveBeenCalledWith(42, false))
  expect(api.getSessionSegments).toHaveBeenCalledWith(42, true)
})

it('投票后刷新失败仍提示票已记录', async () => {
  const vote = vi.spyOn(api, 'voteSegment').mockResolvedValue(segment)
  vi.mocked(api.getSessionSegments).mockRejectedValueOnce(new Error('offline'))
  await click('#sidebar-item-seg-a button[aria-label^="赞同此片段"]')
  expect(vote).toHaveBeenCalledExactlyOnceWith('a', 1)
  await vi.waitFor(() => expect(document.body.textContent).toContain('投票已记录，时间轴刷新失败'))
})

it('提交后从刷新结果识别并展开重叠备选版本', async () => {
  vi.spyOn(api, 'createSegment').mockResolvedValue({ ...segment, uuid: 'new' })
  vi.mocked(api.getSessionSegments).mockResolvedValueOnce({
    segments: [segment, { ...segment, uuid: 'new', adopted: false }],
  })
  await click('#sidebar-item-seg-a button[title*="载入左侧"]')
  await clickText('提交此片段')
  await vi.waitFor(() => expect(get('#sidebar-item-seg-new')).toBeTruthy())
  expect(document.body.textContent).toContain('重叠备选记录')
})

it('写入成功但刷新失败时，仍衔接下一段且不提示重新提交', async () => {
  const alert = vi.fn()
  vi.stubGlobal('alert', alert)
  vi.spyOn(api, 'createSegment').mockResolvedValue(segment)
  vi.mocked(api.getSessionSegments).mockRejectedValueOnce(new Error('offline'))
  await click('#sidebar-item-seg-a button[title*="载入左侧"]')
  await clickText('提交此片段')
  await vi.waitFor(() => expect(document.body.textContent).toContain('已提交，时间轴刷新失败'))
  expect(get(start).textContent).toContain('09:00')
  expect(get(end).textContent).toContain('待点选')
  expect(alert).not.toHaveBeenCalled()
})

it.each([['resolved', '自动结单'], ['proposed', '等待核验']])('由纠错链接载入并提交时关联原反馈，显示 %s 结果', async (status, message) => {
  vi.mocked(api.getSessionSegments).mockResolvedValueOnce({
    segments: [{ ...segment, adopted: false }],
    feedbacks: [{ id: 7, session_id: 1, segment_uuid: 'a', category: 'wrong_end', message: '提前结束',
      nickname: '', agree_count: 0, status: 'open', created_at: '', updated_at: '' }],
  })
  const save = vi.spyOn(api, 'createSegment').mockResolvedValue({ ...segment, feedback_status: status })
  await changeVideo('?fb=7')
  await vi.waitFor(() => expect(document.body.textContent).toContain('已定位纠错片段'))
  expect(get('#sidebar-item-seg-a')).toBeTruthy()
  await clickText('载入编辑此段')
  await click('[aria-label="终点减少5秒"]')
  await clickText('提交此片段')
  expect(save).toHaveBeenCalledWith(expect.objectContaining({
    bvid: 'BV0', replace_uuid: 'a', resolves_feedback_id: 7, end_time: 535,
  }))
  await vi.waitFor(() => expect(document.body.textContent).toContain(message))
})

it('定位被人工片段覆盖的 AI 草稿时自动展开该版本', async () => {
  vi.mocked(api.getSessionAIDrafts).mockResolvedValueOnce({
    job: { id: 1, status: 'done', drafts: [
      { id: 'guess', start_time: 360, end_time: 540, game_name: '游戏乙', status: 'pending' },
    ] } as AIAnalysisJob,
    status: {} as AIStatusInfo,
  })
  await changeVideo('?draft=guess&t=0')
  await vi.waitFor(() => expect(document.body.textContent).toContain('已定位到「游戏乙」'))
  expect(get('#sidebar-item-ai-guess')).toBeTruthy()
  expect(get('[title^="只展示本段"]')).toBeTruthy()
})

it('失效的片段链接按场次时间定位，快捷键从对应秒数起标', async () => {
  await changeVideo('?seg=missing&t=123.6')
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'i' }))
  await nextTick()
  expect(get(start).textContent).toContain('02:04')
})

it('帮认发布使用预览对应的片源、场次时间和线索，弹窗期间不响应打标快捷键', async () => {
  const thumb = 'data:image/jpeg;base64,AAAA'
  const preview = vi.spyOn(composer, 'captureRangeThumbDataURL').mockResolvedValue(thumb)
  const create = vi.spyOn(api, 'createUnconfirmedRequest').mockResolvedValue({ ok: true, draft_id: 'new' })
  await click('[data-stream-ts="900"]')
  await click('[data-stream-ts="1080"]')
  await clickText('求帮认')
  expect(preview).toHaveBeenCalledWith(expect.anything(), 900, 1080)
  await vi.waitFor(() => expect(get('dialog[open] img')?.getAttribute('src')).toBe(thumb))
  for (const key of ['Escape', 'i', 'o']) window.dispatchEvent(new KeyboardEvent('keydown', { key }))
  await nextTick()
  expect(get(start).textContent).toContain('15:00')
  expect(get(end).textContent).toContain('18:00')
  const clue = get('dialog textarea') as HTMLTextAreaElement
  clue.value = '  像素风  '
  clue.dispatchEvent(new Event('input'))
  await clickText('发布求帮认')
  expect(create).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({
    bvid: 'BV1', session_id: 1, start_time: 900, end_time: 1080, clue_note: '像素风', thumb_data_url: thumb,
  }))
  await vi.waitFor(() => expect(get('dialog[open]')).toBeNull())
  expect(get(start).textContent).toContain('18:00')
  expect(get(end).textContent).toContain('待点选')
})

it('预览生成期间禁止发布，关闭后迟到的截图不会覆盖新表单', async () => {
  let finish!: (url: string) => void
  const thumb = 'data:image/jpeg;base64,BBBB'
  vi.spyOn(composer, 'captureRangeThumbDataURL')
    .mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    .mockResolvedValueOnce(thumb)
  await click('#sidebar-item-seg-a button[title*="载入左侧"]')
  await clickText('求帮认')
  expect(button('发布求帮认').disabled).toBe(true)
  await clickText('取消')
  await click('#sidebar-item-seg-b button[title*="载入左侧"]')
  await clickText('求帮认')
  await vi.waitFor(() => expect(button('发布求帮认').disabled).toBe(false))
  finish('data:image/jpeg;base64,AAAA')
  await nextTick()
  expect(get('dialog[open] img').getAttribute('src')).toBe(thumb)
  expect(get('dialog textarea')).toMatchObject({ value: '' })
})

it('短于 30 秒不截取预览，满 30 秒截图失败可用文字发布', async () => {
  vi.mocked(api.getSessionSegments).mockResolvedValueOnce({ segments: [{ ...segment, end_time: 390 }] })
  const preview = vi.spyOn(composer, 'captureRangeThumbDataURL').mockRejectedValue(new Error('offline'))
  const create = vi.spyOn(api, 'createUnconfirmedRequest').mockResolvedValue({ ok: true, draft_id: 'new' })
  await changeVideo()
  await click('#sidebar-item-seg-a button[title*="载入左侧"]')
  await click('[aria-label="终点减少5秒"]')
  await clickText('求帮认')
  expect(document.body.textContent).toContain('至少需要 30 秒')
  expect(preview).not.toHaveBeenCalled()
  await click('[aria-label="终点增加5秒"]')
  await clickText('求帮认')
  await vi.waitFor(() => expect(get('dialog[open]').textContent).toContain('未能从当前雪碧图截取预览'))
  await clickText('发布求帮认')
  expect(create).toHaveBeenCalledWith(expect.objectContaining({
    start_time: 360, end_time: 390, clue_note: '备注', thumb_data_url: undefined,
  }))
})

it('旧帮认请求完成时不会关闭新表单或衔接旧终点', async () => {
  let finish!: () => void
  vi.spyOn(composer, 'captureRangeThumbDataURL').mockResolvedValue('')
  vi.spyOn(api, 'createUnconfirmedRequest').mockImplementationOnce(() =>
    new Promise(resolve => { finish = () => resolve({ ok: true, draft_id: 'old' }) }))
  await click('#sidebar-item-seg-a button[title*="载入左侧"]')
  await clickText('求帮认')
  await clickText('发布求帮认')
  expect(button('发布中...').disabled).toBe(true)
  await clickText('取消')
  await click('#sidebar-item-seg-b button[title*="载入左侧"]')
  await clickText('求帮认')
  finish()
  await vi.waitFor(() => expect(button('发布求帮认').disabled).toBe(false))
  expect(get('dialog[open]').textContent).toContain('16:00 ~ 18:20')
  expect(get(start).textContent).toContain('16:00')
  expect(get(end).textContent).toContain('18:20')
})

it('打回本人片段沿用原标记并刷新侧栏，不清空正在编辑的区间', async () => {
  vi.mocked(api.getSessionSegments)
    .mockResolvedValueOnce({ segments: [{ ...segment, submitter_id: 'mine' }], my_pub_user_id: 'mine' })
    .mockResolvedValueOnce({ segments: [] })
  vi.spyOn(composer, 'captureRangeThumbDataURL').mockResolvedValue('')
  const send = vi.spyOn(api, 'returnSegmentToIdentify').mockResolvedValue({ ok: true, draft_id: 'returned' })
  await changeVideo()
  await click('[data-stream-ts="900"]')
  await clickText('打回帮认')
  await clickText('确认打回帮认池')
  expect(send).toHaveBeenCalledWith('a', expect.objectContaining({ clue_note: expect.stringContaining('游戏甲') }))
  await vi.waitFor(() => expect(get('#sidebar-item-seg-a')).toBeNull())
  expect(get(start).textContent).toContain('15:00')
})

it('切换单场和串联时，导出按分 P 换算时间且跳过断播空档', async () => {
  const write = vi.spyOn(navigator.clipboard, 'writeText').mockResolvedValue(undefined)
  await click(copy)
  expect(write).toHaveBeenCalledWith('【官方回放 · 19点场 (BV0)】\nP2 00:00 系列 · 游戏甲 [挑战] (备注)\n\n【官方回放 · 20点场 (BV1)】\n01:00 系列 · 游戏甲')
  await click(source)
  expect(get('button[title="19点场"][aria-pressed="true"]')).toBeTruthy()
  await clickText('仅看单场')
  expect(get('[data-stream-ts="900"]')).toBeNull()
  expect(get(copy).textContent).toContain('复制指路轴')
  await click(copy)
  expect(write).toHaveBeenLastCalledWith('【本场直播指路时间轴 · 适配官方回放】\nP2 00:00 系列 · 游戏甲 [挑战] (备注)')
  await click(source)
  await clickText('恢复串联')
  expect(get('[data-stream-ts="900"]')).toBeTruthy()
})

it('剪贴板拒绝写入时保留复制按钮并提示原因', async () => {
  vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new Error('denied'))
  await click(copy)
  await nextTick()
  expect(get(copy).textContent).toContain('复制指路轴')
  expect(document.body.textContent).toContain('剪贴板权限')
})
