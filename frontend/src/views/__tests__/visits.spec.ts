import { createApp, h, nextTick, type App } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, type GameAppearance, type GameItem, type StreamSession } from '../../api/client'
import { localFeedStore } from '../../lib/localFeedStore'
import GamesGalleryView from '../GamesGalleryView.vue'
import GameDetailView from '../GameDetailView.vue'
import VideosListView from '../VideosListView.vue'
import IdentifyGamesView from '../IdentifyGamesView.vue'

const game: GameItem = { id: 7, type: 'steam', name: 'Test', color: '#000', segment_count: 1 }
const detail = { game, children: [], sub_tags: [], appearances: [] }
const post = vi.fn()
let app: App | undefined

async function mount(path: string) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', component: GamesGalleryView },
      { path: '/games/:id', component: GameDetailView },
      { path: '/videos', component: VideosListView },
      { path: '/identify', component: IdentifyGamesView },
      { path: '/:pathMatch(.*)*', component: { render: () => null } },
    ],
  })
  await router.push(path)
  app = createApp({ render: () => h(RouterView) })
  app.use(router)
  app.mount(document.body.appendChild(document.createElement('div')))
  await nextTick()
  return router
}

function dismissGameModal() {
  const dialog = document.querySelector<HTMLDialogElement>('dialog.base-modal[open]')!
  dialog.dispatchEvent(new Event('cancel', { cancelable: true }))
}

function events() {
  return post.mock.calls.map(([, init]) => JSON.parse(init.body))
}

function clickLink(selector: string) {
  const link = document.querySelector<HTMLAnchorElement>(selector)!
  link.addEventListener('click', event => event.preventDefault())
  link.click()
}

beforeEach(() => {
  vi.stubGlobal('innerWidth', 1200)
  vi.stubGlobal('fetch', post.mockReset().mockResolvedValue({ ok: true }))
  vi.spyOn(api, 'getSiteInfo').mockResolvedValue({
    target_up_mid: 1, target_up_name: 'Test', pure_data_mode: true, stats: { videos: 1, games: 1, segments: 1 },
  })
  vi.spyOn(api, 'listGames').mockResolvedValue({ items: [game] })
  vi.spyOn(api, 'peekGameDetailCache').mockReturnValue(null)
  vi.spyOn(api, 'getGameDetail').mockResolvedValue(detail)
})

afterEach(() => {
  app?.unmount()
  app = undefined
  document.body.replaceChildren()
  localFeedStore.state.sessions = []
  vi.unstubAllGlobals()
})

it('陈列馆再次点击当前平台会取消筛选并恢复游戏列表', async () => {
  await mount('/')
  const toggle = Array.from(document.querySelectorAll('button')).find(b => b.textContent?.trim() === '平台/类型')!
  toggle.click()
  await nextTick()
  const filters = document.querySelector('[aria-label="平台筛选"]')!
  const platform = Array.from(filters.querySelectorAll('button')).find(b => b.textContent?.trim() === 'Switch')!
  platform.click()
  await nextTick()
  expect(platform.getAttribute('aria-pressed')).toBe('true')
  expect(document.querySelector('article.holo-card')).toBeNull()
  platform.click()
  await nextTick()
  expect(filters.querySelector('[aria-pressed=true]')?.textContent?.trim()).toBe('全部平台')
  expect(document.querySelector('article.holo-card')).toBeTruthy()
})

describe('viewer visit events', () => {
  it('ignores hover prefetch, then counts the cached modal once per open including revalidation', async () => {
    await mount('/')
    const card = document.querySelector<HTMLElement>('article.holo-card')!
    card.dispatchEvent(new PointerEvent('pointerenter', { pointerType: 'mouse' }))
    await vi.waitFor(() => expect(api.getGameDetail).toHaveBeenCalledTimes(1))
    expect(post).not.toHaveBeenCalled()
    vi.mocked(api.peekGameDetailCache).mockReturnValue(detail)
    card.focus()
    card.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }))
    await nextTick()
    const revalidate = vi.mocked(api.getGameDetail).mock.lastCall?.[1]?.onRevalidated
    expect(revalidate).toBeDefined()
    revalidate!(detail)
    expect(events()).toMatchObject([{ event_kind: 'game_open', game_id: 7, entry: 'game_modal' }])
    dismissGameModal()
    await nextTick()
    expect(document.activeElement).toBe(card)
    revalidate!(detail)
    card.click()
    await nextTick()
    expect(post).toHaveBeenCalledTimes(2)
  })

  it('skips a dismissed pending modal and counts mobile navigation only on the destination', async () => {
    const router = await mount('/')
    const card = document.querySelector<HTMLElement>('article.holo-card')!
    let finish!: (value: typeof detail) => void
    vi.mocked(api.getGameDetail).mockReturnValueOnce(new Promise(done => { finish = done }))
    card.click()
    await nextTick()
    dismissGameModal()
    finish(detail)
    await nextTick()
    expect(post).not.toHaveBeenCalled()
    vi.stubGlobal('innerWidth', 390)
    card.click()
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/games/7'))
    expect(events()).toMatchObject([{ event_kind: 'game_open', game_id: 7, entry: 'game_page' }])
  })

  it('opens a shared game link as a desktop modal and returns to the gallery when dismissed', async () => {
    const router = await mount('/games/7')
    await vi.waitFor(() => expect(document.querySelector('dialog[open] .game-modal-panel')).toBeTruthy())
    expect(document.querySelector('.mobile-sessions, [title="独立详情页打开"]')).toBeNull()
    expect(events()).toMatchObject([{ game_id: 7, entry: 'game_modal' }])
    dismissGameModal()
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/'))
  })

  it('renders a mobile page with a gallery fallback for a direct link', async () => {
    vi.stubGlobal('innerWidth', 390)
    const router = await mount('/games/7')
    await vi.waitFor(() => expect(document.querySelector('.mobile-sessions h1')?.textContent).toBe('Test'))
    expect(document.querySelector('dialog[open], .game-modal-panel')).toBeNull()
    document.querySelector<HTMLButtonElement>('[aria-label="返回"]')!.click()
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/'))
  })

  it('accepts a catalog redirect only for the requested ID and reports the canonical game', async () => {
    vi.mocked(api.getGameDetail).mockResolvedValueOnce({ ...detail, redirected_from: 499 })
    vi.stubGlobal('innerWidth', 390)
    const router = await mount('/games/499')
    await vi.waitFor(() => expect(events()).toMatchObject([{ game_id: 7 }]))
    vi.mocked(api.getGameDetail).mockResolvedValueOnce({ ...detail, redirected_from: 499 })
    await router.push('/games/500')
    await nextTick()
    expect(post).toHaveBeenCalledTimes(1)
  })

  it('counts the standalone page once and skips failed or superseded loads', async () => {
    vi.stubGlobal('innerWidth', 390)
    const router = await mount('/games/7')
    await router.push('/games/7?locate=last')
    vi.mocked(api.getGameDetail).mockRejectedValueOnce(new Error('offline'))
    await router.push('/games/8')
    await vi.waitFor(() => expect(document.body.textContent).toContain('offline'))
    let resolve!: (value: typeof detail) => void
    vi.mocked(api.getGameDetail).mockReturnValueOnce(new Promise(done => { resolve = done }))
    await router.push('/games/9')
    await router.push('/games/7')
    resolve({ ...detail, game: { ...game, id: 9 } })
    await nextTick()
    expect(events()).toMatchObject([
      { event_kind: 'game_open', game_id: 7, entry: 'game_page' },
      { event_kind: 'game_open', game_id: 7, entry: 'game_page' },
    ])
  })

  it('records only the chosen random clip source, never the deck warmup or draw', async () => {
    const appearance = {
      segment_uuid: 'segment', session_id: 88, stream_date: '2026-10-01', start_time: 1, end_time: 30,
      sources: [{ bvid: 'BVrandom', variant: 'danmaku', source_type: 'third_party', owner_name: 'test', page: 1 }],
    } as GameAppearance
    vi.spyOn(api, 'getRandomGameDeck').mockResolvedValue({
      mode: 'all', bucket: 1, pool_games: 1, pool_clips: 1, items: [{ game, appearance }],
    })
    await mount('/')
    const draw = document.querySelector<HTMLButtonElement>('button[title^="随机抽取"]')!
    draw.dispatchEvent(new MouseEvent('mouseenter'))
    draw.click()
    const selector = 'a[href*="/video/BVrandom/"]'
    await vi.waitFor(() => expect(document.querySelector(selector)).toBeTruthy())
    expect(post).not.toHaveBeenCalled()
    clickLink(selector)
    expect(events()).toMatchObject([{ event_kind: 'version_select', session_id: 88, variant: 'danmaku', entry: 'random', origin_game_id: 7, action: 'select' }])
  })

  it('opens and dismisses a collaboration screenshot without recording a replay', async () => {
    vi.spyOn(api, 'getContributorLeaderboard').mockResolvedValue({ total: 0, items: [] })
    vi.spyOn(api, 'listCollabTasks').mockResolvedValue({
      items: [{
        task_key: 'preview', task_type: 'identify', session_id: 42, stream_date: '2026-10-01',
        session_title: 'Test', start_time: 0, end_time: 30, duration_sec: 30, primary_bvid: 'BVpreview',
        heat_score: 1, created_at: '2026-10-01', sources: [], thumb_url: '/preview.jpg',
      }],
      counts: { all: 1, identify: 1, wrong_game: 0, time_fix: 0, source_issue: 0 }, months: [],
    })
    await mount('/identify')
    const screenshot = 'img[alt="4帧实景拼图"]'
    await vi.waitFor(() => expect(document.querySelector(screenshot)).toBeTruthy())
    document.querySelector<HTMLImageElement>(screenshot)!.click()
    await nextTick()
    const preview = document.querySelector('dialog[open][aria-label="放大预览"]')!
    expect(preview.querySelector('img')?.getAttribute('src')).toBe('/preview.jpg')
    preview.dispatchEvent(new Event('cancel', { cancelable: true }))
    await nextTick()
    expect(document.querySelector('dialog[open]')).toBeNull()
    expect(post).not.toHaveBeenCalled()
  })

  it('skips the collaboration fallback link when only the video id is known', async () => {
    const task = {
      task_key: 'task', task_type: 'identify' as const, session_id: 42, stream_date: '2026-10-01',
      session_title: 'Test', start_time: 0, end_time: 30, duration_sec: 30, primary_bvid: 'BVfallback',
      heat_score: 1, created_at: '2026-10-01', sources: [],
    }
    vi.spyOn(api, 'getContributorLeaderboard').mockResolvedValue({ total: 0, items: [] })
    vi.spyOn(api, 'listCollabTasks').mockResolvedValue({
      items: [task, { ...task, task_key: 'second', sources: [{
        bvid: 'BVdirect', source_type: 'third_party', variant: 'clean', owner_name: 'Test', video_title: '',
        offset_sec: 0, cid: 2, page: 1, part_title: '', local_start: 0, clipped_head: false, jump_url: '',
      }] }],
      counts: { all: 2, identify: 2, wrong_game: 0, time_fix: 0, source_issue: 0 }, months: [],
    })
    await mount('/identify')
    await vi.waitFor(() => expect(document.querySelectorAll('article')).toHaveLength(2))
    clickLink('a[href*="/video/BVfallback/"]')
    clickLink('a[href*="/video/BVdirect/"]')
    expect(events()).toMatchObject([{ event_kind: 'version_select', session_id: 42, variant: 'clean', entry: 'identify', action: 'select' }])
  })

  it('distinguishes archive version and default links and ignores local temporary sessions', async () => {
    const session = {
      id: 11, title: 'Test', stream_date: '2026-10-02', segment_count: 1,
      videos: [{ session_id: 11, bvid: 'BVlisted', source_type: 'official', variant: 'official', offset_sec: 0 }],
    } as StreamSession
    vi.spyOn(api, 'listSessions').mockResolvedValue({ items: [session] })
    vi.stubGlobal('__BILI_CLIP_BRIDGE__', { biliGetJson: vi.fn() })
    localFeedStore.state.sessions = [{ ...session, id: 12345 }]
    await mount('/videos')
    const selector = '.src-row a.version[href*="/video/BVlisted/"]'
    await vi.waitFor(() => expect(document.querySelector(selector)).toBeTruthy())
    expect(post).not.toHaveBeenCalled()
    clickLink(selector)
    clickLink('.watch[href*="/video/BVlisted/"]')
    document.querySelector<HTMLButtonElement>('.replay-tools')!.click()
    await nextTick()
    document.querySelector<HTMLButtonElement>('button[title^="仅在主播刚下播"]')!.click()
    await nextTick()
    expect(document.body.textContent).toContain('手动临时探测')
    clickLink(selector)
    expect(events()).toMatchObject([
      { event_kind: 'version_select', session_id: 11, variant: 'official', entry: 'videos', action: 'select' },
      { event_kind: 'replay_open', session_id: 11, variant: 'official', entry: 'videos', action: 'default' },
    ])
  })
})
