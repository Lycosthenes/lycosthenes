import { createApp, h, nextTick, type App } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { CollabTaskItem, GameItem } from '../../api/client'

// Only the collaboration page needs to render in this suite.
vi.mock('../../views/GamesGalleryView.vue', () => ({ default: { render: () => null } }))
vi.mock('../../views/WorkbenchView.vue', () => ({ default: { render: () => null } }))
vi.mock('../../views/VideosListView.vue', () => ({ default: { render: () => null } }))

let app: App | undefined
const game: GameItem = { id: 7, type: 'steam', name: '小丑牌', color: '#fff' }
const task: CollabTaskItem = {
  task_key: 'id:1:u-a',
  task_type: 'identify',
  draft_id: 'u-a',
  session_id: 1,
  stream_date: '2026-12-24',
  session_title: '游戏回放',
  start_time: 20,
  end_time: 100,
  duration_sec: 80,
  primary_bvid: 'BV1234',
  sources: [],
  thumb_url: '/preview.jpg',
  heat_score: 5,
  created_at: '2026-12-24',
}
const feedback: CollabTaskItem = {
  ...task,
  task_type: 'wrong_game',
  task_key: 'fb:2',
  thumb_url: undefined,
  draft_id: undefined,
  primary_feedback_id: 2,
  segment_uuid: 'seg',
}

async function openPlaza(width: number, mobile = false) {
  vi.stubGlobal('innerWidth', width)
  if (mobile) vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('iPhone Mobile Safari')
  const { router: site } = await import('../index')
  site.options.history.destroy()
  const router = createRouter({ history: createMemoryHistory(), routes: site.options.routes })
  const { api } = await import('../../api/client')
  vi.spyOn(api, 'listCollabTasks').mockResolvedValue({
    items: [task, feedback],
    counts: { all: 2, identify: 1, wrong_game: 1, time_fix: 0, source_issue: 0 },
    months: [],
  })
  vi.spyOn(api, 'getContributorLeaderboard').mockResolvedValue({ total: 0, items: [] })
  vi.spyOn(api, 'searchGamesForTagging').mockResolvedValue({
    local: [game], parents: [], steam: [], bangumi: [], modrinth: [],
  })
  await router.push('/identify')
  expect(router.currentRoute.value.name).toBe('identify')
  app = createApp({ render: () => h(RouterView) })
  app.use(router)
  app.mount(document.body.appendChild(document.createElement('div')))
  await vi.waitFor(() => expect(document.querySelectorAll('article')).toHaveLength(2))
  return { router, api }
}

function clickButton(label: string) {
  const button = Array.from(document.querySelectorAll('button')).find(el => el.textContent?.includes(label))
  if (!button) throw new Error('Missing button ' + label)
  button.click()
}

async function selectGame() {
  await vi.waitFor(() => {
    const name = Array.from(document.querySelectorAll('span')).find(el => el.textContent === game.name)
    expect(name).toBeDefined()
    name!.click()
  })
  await nextTick()
}

afterEach(() => {
  app?.unmount()
  app = undefined
  document.body.replaceChildren()
  localStorage.clear()
  vi.unstubAllGlobals()
  // The Bilibili link helper caches device detection for each page load.
  vi.resetModules()
})

describe('collaboration routes', () => {
  it('allows a phone in landscape to claim and propose fixes without entering the workbench', async () => {
    const { router, api } = await openPlaza(844, true)
    expect(document.querySelector('a[href^="/workbench/"]')).toBeNull()
    expect(document.querySelector('a[href^="bilibili://video/BV1234"]')).toBeTruthy()
    const claim = vi.spyOn(api, 'identifyUnconfirmedDraft').mockResolvedValue({
      identified: true, session_id: 1, draft_id: 'u-a', game,
    })
    clickButton('我认得')
    await selectGame()
    expect(claim).toHaveBeenCalledWith(1, 'u-a', expect.objectContaining({ game_id: game.id }))

    const propose = vi.spyOn(api, 'proposeFeedbackFix').mockResolvedValue({
      ok: true, game_id: game.id, game_name: game.name, segment_uuid: 'new', auto_resolved: false, status: 'proposed',
    })
    await vi.waitFor(() => expect(document.querySelectorAll('article')).toHaveLength(2))
    clickButton('提议正确游戏')
    await selectGame()
    expect(propose).toHaveBeenCalledWith(2, expect.objectContaining({ game_id: game.id }))
    await router.push('/workbench/BV1234')
    expect(router.currentRoute.value.path).toBe('/videos')
  })

  it('keeps the workbench links in sync with the route guard on window resize', async () => {
    const { router } = await openPlaza(390)
    expect(document.querySelector('a[href^="/workbench/"]')).toBeNull()
    expect(document.querySelector('a[href^="https://www.bilibili.com/video/"]')).toBeTruthy()
    await router.push('/workbench/BV1234')
    expect(router.currentRoute.value.path).toBe('/videos')
    await router.push('/identify')
    vi.stubGlobal('innerWidth', 768)
    window.dispatchEvent(new Event('resize'))
    await vi.waitFor(() => expect(document.querySelectorAll('a[href^="/workbench/"]')).toHaveLength(2))
    await router.push('/workbench/BV1234')
    expect(router.currentRoute.value.name).toBe('workbench')
  })

  it('does not apply the hidden preview filter to feedback tabs', async () => {
    await openPlaza(390)
    document.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click()
    await nextTick()
    expect(document.querySelectorAll('article')).toHaveLength(1)
    clickButton('游戏认错了')
    await nextTick()
    expect(document.querySelector('article')?.textContent).toContain('提议正确游戏')
  })
})
