import { createApp, h, nextTick, type App } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, type GameAppearance, type GameItem, type StreamSession } from '../../api/client'
import { localFeedStore } from '../../lib/localFeedStore'
import GamesGalleryView from '../GamesGalleryView.vue'
import GameDetailView from '../GameDetailView.vue'
import VideosListView from '../VideosListView.vue'
import IdentifyGamesView from '../IdentifyGamesView.vue'

vi.mock('../../lib/biliBridge', async (original) => ({
  ...await original<typeof import('../../lib/biliBridge')>(),
  isBiliBridgeAvailable: () => true,
}))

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
  vi.spyOn(api, 'reportUIPreference').mockImplementation(() => {})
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

describe('viewer visit events', () => {
  it('ignores hover prefetch, then counts the cached modal once per open including revalidation', async () => {
    await mount('/')
    const card = document.querySelector<HTMLElement>('article.holo-card')!
    card.dispatchEvent(new PointerEvent('pointerenter', { pointerType: 'mouse' }))
    await vi.waitFor(() => expect(api.getGameDetail).toHaveBeenCalledTimes(1))
    expect(post).not.toHaveBeenCalled()
    vi.mocked(api.peekGameDetailCache).mockReturnValue(detail)
    card.click()
    await nextTick()
    const revalidate = vi.mocked(api.getGameDetail).mock.lastCall?.[1]?.onRevalidated
    expect(revalidate).toBeDefined()
    revalidate!(detail)
    expect(events()).toMatchObject([{ event_kind: 'game_open', game_id: 7 }])
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    await nextTick()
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
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    finish(detail)
    await nextTick()
    expect(post).not.toHaveBeenCalled()
    vi.stubGlobal('innerWidth', 390)
    card.click()
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/games/7'))
    expect(events()).toMatchObject([{ event_kind: 'game_open', game_id: 7 }])
  })

  it('counts the standalone page once and skips failed or superseded loads', async () => {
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
      { event_kind: 'game_open', game_id: 7 },
      { event_kind: 'game_open', game_id: 7 },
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
    expect(events()).toMatchObject([{ event_kind: 'version_select', session_id: 88, variant: 'danmaku' }])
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
    expect(events()).toMatchObject([{ event_kind: 'version_select', session_id: 42, variant: 'clean' }])
  })

  it('distinguishes archive version and default links and ignores local temporary sessions', async () => {
    const session = {
      id: 11, title: 'Test', stream_date: '2026-10-02', segment_count: 1,
      videos: [{ session_id: 11, bvid: 'BVlisted', source_type: 'official', variant: 'official', offset_sec: 0 }],
    } as StreamSession
    vi.spyOn(api, 'listSessions').mockResolvedValue({ items: [session] })
    localFeedStore.state.sessions = [{ ...session, id: 12345 }]
    await mount('/videos')
    const selector = 'a[href*="/video/BVlisted/"]'
    await vi.waitFor(() => expect(document.querySelectorAll(selector)).toHaveLength(2))
    expect(post).not.toHaveBeenCalled()
    clickLink(selector)
    clickLink(selector + '.md\\:hidden')
    document.querySelector<HTMLButtonElement>('button[title^="仅在主播刚下播"]')!.click()
    await nextTick()
    expect(document.body.textContent).toContain('手动临时探测')
    clickLink(selector)
    expect(events()).toMatchObject([
      { event_kind: 'version_select', session_id: 11, variant: 'official' },
      { event_kind: 'replay_open', session_id: 11, variant: 'official' },
    ])
  })
})
