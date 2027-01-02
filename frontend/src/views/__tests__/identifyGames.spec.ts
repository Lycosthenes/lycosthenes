import { createApp, nextTick, type App } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { api, type GameItem } from '../../api/client'
import IdentifyGamesView from '../IdentifyGamesView.vue'

const game: GameItem = { id: 7, type: 'steam', name: '待选条目', color: '#123456' }
const task = {
  session_id: 42, stream_date: '2026-10-01', session_title: '回放', start_time: 0, end_time: 30,
  duration_sec: 30, primary_bvid: 'BVpreview', heat_score: 1, created_at: '2026-10-01', sources: [],
}
let app: App

beforeEach(async () => {
  vi.spyOn(api, 'getContributorLeaderboard').mockResolvedValue({ total: 0, items: [] })
  vi.spyOn(api, 'listCollabTasks').mockResolvedValue({
    items: [
      { ...task, task_key: 'a', task_type: 'identify', draft_id: 'guess', draft_job_id: 18 },
      { ...task, task_key: 'b', task_type: 'wrong_game', primary_feedback_id: 45 },
    ],
    counts: { all: 2, identify: 1, wrong_game: 1, time_fix: 0, source_issue: 0 }, months: [],
  })
  vi.spyOn(api, 'searchGamesForTagging').mockResolvedValue({
    local: [game], parents: [], steam: [], bangumi: [], modrinth: [],
  })
  vi.spyOn(api, 'identifyUnconfirmedDraft').mockResolvedValue({ identified: true, session_id: 42, draft_id: 'guess', game })
  vi.spyOn(api, 'proposeFeedbackFix').mockResolvedValue({
    ok: true, segment_uuid: 'b', game_id: 7, game_name: game.name, status: 'proposed', auto_resolved: false,
  })
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:pathMatch(.*)*', component: IdentifyGamesView }],
  })
  await router.push('/identify')
  app = createApp(IdentifyGamesView)
  app.use(router)
  app.mount(document.body.appendChild(document.createElement('div')))
  await vi.waitFor(() => expect(document.querySelectorAll('article')).toHaveLength(2))
})

afterEach(() => {
  app.unmount()
  document.body.replaceChildren()
  localStorage.clear()
})

async function openTask(label: string) {
  const buttons = document.querySelectorAll<HTMLButtonElement>('article button')
  Array.from(buttons).find(b => b.textContent?.trim() === label)!.click()
  await vi.waitFor(() => expect(document.querySelector('dialog[open]')?.textContent).toContain(game.name))
}

async function selectLocalGame() {
  const name = Array.from(document.querySelectorAll<HTMLElement>('dialog[open] span')).find(el => el.textContent === game.name)
  name!.click()
  await vi.waitFor(() => expect(document.querySelector('dialog[open]')).toBeNull())
}

it('指定游戏保留原场次、草稿和分析任务编号', async () => {
  await openTask('我认得！指定游戏')
  await selectLocalGame()
  expect(api.identifyUnconfirmedDraft).toHaveBeenCalledExactlyOnceWith(42, 'guess', expect.objectContaining({
    draft_job_id: 18, game_id: 7,
  }))
  expect(api.proposeFeedbackFix).not.toHaveBeenCalled()
})

it('取消帮认后再提议正确游戏，只向当前反馈提交方案', async () => {
  await openTask('我认得！指定游戏')
  document.querySelector('dialog[open]')!.dispatchEvent(new Event('cancel', { cancelable: true }))
  await nextTick()
  await openTask('提议正确游戏')
  await selectLocalGame()
  expect(api.proposeFeedbackFix).toHaveBeenCalledExactlyOnceWith(45, expect.objectContaining({ game_id: 7 }))
  expect(api.identifyUnconfirmedDraft).not.toHaveBeenCalled()
})
