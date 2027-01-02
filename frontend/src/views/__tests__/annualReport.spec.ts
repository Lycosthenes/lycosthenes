import { createApp, nextTick, type App } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { api, type AnnualReportData } from '../../api/client'
import AnnualReportView from '../AnnualReportView.vue'

const bucket = { dur: 3600, sess: 1, segs: 1, months: 1 }
const game = {
  id: 1, name: '游戏', type: 'steam', genres: ['冒险'],
  total: bucket, '30d': bucket, '90d': bucket, years: { '2026': bucket },
}
const report: AnnualReportData = {
  generated_at: '2026-12-31', anchor_date: '2026-12-31', default_year: '2026',
  d30_start: '2026-12-02', d90_start: '2026-10-03', total_sessions: 1,
  yearly_sessions: { '2026': 1 }, years: ['2026', '2025'], marathons: [],
  games: [game, { ...game, id: 2, parent_id: 1, name: '扩展包' }],
}

let app: App
let root: HTMLElement

beforeEach(async () => {
  vi.spyOn(api, 'peekAnnualReportCache').mockReturnValue(null)
  vi.spyOn(api, 'getAnnualReport').mockResolvedValue(report)
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/', component: { render: () => null } }, { path: '/report', component: AnnualReportView }],
  })
  await router.push('/report')
  root = document.createElement('div')
  app = createApp(AnnualReportView)
  app.use(router).mount(root)
  await vi.waitFor(() => expect(root.querySelector('[aria-label="历年直播游戏时长趋势"]')).toBeTruthy())
})

afterEach(() => app.unmount())

it('uses the chart as the only year selector and keeps the other reporting periods', async () => {
  const years = root.querySelectorAll<HTMLButtonElement>('[aria-label="历年直播游戏时长趋势"] button')
  const periods = root.querySelectorAll<HTMLButtonElement>('[aria-label="统计时段"] button')
  expect(years).toHaveLength(2)
  expect(Array.from(periods, b => b.textContent?.trim())).toEqual(['全时期', '近 30 天', '近 90 天'])
  expect(root.textContent).not.toContain('热门类型')
  expect(Array.from(root.querySelectorAll('button')).some(b => /^\d{4} 年度$/.test(b.textContent!.trim()))).toBe(false)

  years[0].click()
  await nextTick()
  expect(root.querySelector('h1')?.textContent).toContain('2025 年度直播报告')
  expect(root.textContent).not.toContain('类型筛选')
  years[0].click()
  await nextTick()
  expect(periods[0].getAttribute('aria-pressed')).toBe('true')
  periods[1].click()
  await nextTick()
  expect(root.querySelector('h1')?.textContent).toContain('近 30 天报告')
})

it('changes grouping from the leaderboard controls without changing the selected board', async () => {
  const toolbar = root.querySelector('[aria-label="榜单与子项"]')!
  const button = (label: string) => Array.from(toolbar.querySelectorAll('button')).find(b => b.textContent?.trim() === label)!
  expect(button('肝度总时长').getAttribute('aria-pressed')).toBe('true')
  button('常驻出勤').click()
  button('展开子项').click()
  await nextTick()
  const year = root.querySelector('[aria-label="历年直播游戏时长趋势"] [aria-pressed="true"]')!
  expect(year.textContent).toContain('2款')
  button('合并子项').click()
  await nextTick()
  expect(year.textContent).toContain('1款')
  expect(button('常驻出勤').getAttribute('aria-pressed')).toBe('true')
})
