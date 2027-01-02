import { createApp, nextTick, type App } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, type SessionPage, type StreamSession } from '../../api/client'
import { useIdentityStore, useSiteStore } from '../../stores/appStore'
import VideosListView from '../VideosListView.vue'

const row = (id: number): StreamSession => ({
  id,
  stream_date: '2026-11-18',
  title: '上午和晚间',
  has_official: true,
  has_third_party: true,
  segment_count: 0,
  max_duration: 3000,
  videos: [
    { bvid: 'BV0000000001', title: '上午和晚间', variant: 'official', source_type: 'official', duration: 3000 },
    { bvid: 'BV0000000002', title: '录播', variant: 'clean', source_type: 'third_party', duration: 1200 },
  ] as StreamSession['videos'],
  report: {
    valid: true,
    waiting: false,
    begin: 0,
    finish: 3000,
    events: [
      { type: 'shared', keys: ['official', 'clean'], start: 300, end: 1800, seconds: 1500 },
      {
        type: 'tail',
        keys: ['clean'],
        start: 2400,
        end: 3000,
        seconds: 600,
        bounds: [{ key: 'clean', before: { bvid: 'BV0000000002', page: 2 } }],
        alternatives: [{ key: 'official', bvid: 'BV0000000001', page: 2, start_sec: 600, until: 3000 }],
      },
    ],
  },
})

let app: App
function get<T extends HTMLElement = HTMLElement>(selector: string) {
  return document.querySelector<T>(selector)!
}
async function click(selector: string) {
  get(selector).click()
  await nextTick()
}
beforeEach(async () => {
  vi.stubGlobal('innerWidth', 1200)
  vi.spyOn(api, 'getSiteInfo').mockResolvedValue({
    target_up_mid: 1,
    target_up_name: 'Test',
    pure_data_mode: true,
    stats: { videos: 1, games: 0, segments: 0 },
  })
  vi.spyOn(api, 'listSessions').mockImplementation(async (params) => {
    const page = params?.page || 1
    return {
      items: [row(page)],
      total: 2,
      has_more: page === 1,
      issue_counts: { all: 2, shared: 2, tail: params?.replay?.seconds === 300 ? 2 : 0 },
    }
  })
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/:pathMatch(.*)*', component: VideosListView }],
  })
  await router.push('/videos')
  app = createApp(VideosListView)
  app.use(router)
  app.mount(document.body.appendChild(document.createElement('div')))
  await vi.waitFor(() => expect(get('.item')).toBeTruthy())
})
afterEach(() => {
  app.unmount()
  document.body.replaceChildren()
  vi.unstubAllGlobals()
})

describe('replay archive', () => {
  it('opens the first broadcast and links each edition at its own starting page, excluding downtime', async () => {
    const s = row(35)
    const [evening, clean] = s.videos
    evening.title = '晚间 2026年11月18日18点场'
    const morning = { ...evening, bvid: 'BV0000000003', title: '上午 2026年11月18日11点场', duration: 600 }
    const extra = { ...clean, bvid: 'BV0000000004', title: '跨日内容' }
    s.videos.push(morning, extra)
    s.max_duration = 10800
    s.report = {
      valid: true, waiting: false, begin: 0, finish: s.max_duration,
      excluded: [extra.bvid],
      broadcasts: [
        {
          start: 0, end: 600, clock: '11:00:00',
          sources: [{ bvid: morning.bvid, from: 1, to: 1 }, { bvid: clean.bvid, from: 1, to: 6 }],
        },
        {
          start: 7800, end: 10800, clock: '13:10:00',
          sources: [{ bvid: evening.bvid, from: 1, to: 4 }, { bvid: clean.bvid, from: 7, to: 22 }],
        },
      ],
    }
    vi.mocked(api.listSessions).mockResolvedValueOnce({ items: [s], total: 1 })
    await click('.refresh')
    await vi.waitFor(() => expect(get('.slot').textContent).toBe('同日 2 场'))
    expect(get('.runtime').textContent).toBe('01:00:00')
    expect(get('.hero h2').textContent).toBe('上午')
    expect(get<HTMLAnchorElement>('.watch').href).toContain(morning.bvid + '/?p=1')
    expect(get('.broadcast:last-child .broadcast-time').textContent).toContain('13:10:00')
    expect(get<HTMLAnchorElement>('.broadcast:last-child .official').href).toContain(evening.bvid)
    const late = get<HTMLAnchorElement>('.broadcast:last-child .clean')
    expect(late.textContent).toContain('P7–P22')
    expect(late.href).toContain(clean.bvid + '/?p=7')
    expect(get('.check-result')).toBeNull()
    expect(get('.sources').textContent).toContain('跨日合集不参与本日对比')
    expect(get('.broadcasts a[href*="' + extra.bvid + '"]')).toBeNull()
    vi.stubGlobal('innerWidth', 390)
    window.dispatchEvent(new Event('resize'))
    await nextTick()
    expect(get<HTMLAnchorElement>('.mobile-go').href).toContain(morning.bvid)
    await click('.pick')
    expect(get<HTMLAnchorElement>('dialog .broadcast:last-child .clean').href).toBe(late.href)
  })
  it('keeps uncertain breaks visible for review without presenting them as confirmed broadcasts', async () => {
    const s = row(108)
    s.report!.review = true
    vi.mocked(api.listSessions).mockResolvedValueOnce({ items: [s], total: 1 })
    await click('.refresh')
    await vi.waitFor(() => expect(get('.flag').textContent).toContain('长间隔待确认'))
    expect(get('.missing-note').textContent).toContain('长间隔待确认')
    expect(get('.check-result').textContent).toContain('共同空档')
    expect(get('.broadcasts')).toBeNull()
  })
  it('uses archive-wide counts, preserves filters for pagination and opens the matching timestamp', async () => {
    expect(get('.check-result').textContent).toContain('同日两场直播')
    expect(get('.switch-at')).toBeNull()
    await click('.diagnostic')
    await vi.waitFor(() => expect(get('[data-check=shared] span').textContent).toBe('2'))
    const select = get<HTMLSelectElement>('select[aria-label="最短差异时长"]')
    select.value = '300'
    select.dispatchEvent(new Event('change', { bubbles: true }))
    await click('[data-check=tail]')
    await vi.waitFor(() => expect(get('[data-check=tail] span').textContent).toBe('2'))
    expect(get<HTMLAnchorElement>('.switch-at a').href).toContain('BV0000000001/?p=2&t=600')
    await click('.paging .secondary')
    await vi.waitFor(() => expect(document.querySelectorAll('.item')).toHaveLength(2))
    expect(vi.mocked(api.listSessions).mock.lastCall?.[0]).toMatchObject({
      page: 2,
      replay: { issue: 'tail', seconds: 300, variant: '' },
    })
    await click('.part-filters .icon')
    await vi.waitFor(() =>
      expect(vi.mocked(api.listSessions).mock.lastCall?.[0]?.replay).toEqual({
        issue: '',
        seconds: 1500,
        variant: '',
      }),
    )
  })
  it('keeps the list mounted in card detail and hides privileged controls from visitors', async () => {
    await click('.modes button:last-child')
    await click('.tiles .pick')
    expect(get('dialog[open] .detail-card')).toBeTruthy()
    expect(get('.tiles .pick')).toBeTruthy()
    expect(get('.loading-row')).toBeNull()
    await click('.dialog-head button')
    await click('.replay-tools')
    expect(get('dialog').textContent).not.toContain('同步与导入')
    expect(get('dialog').textContent).toContain('安装油猴')
  })
  it('requires both admin gates and sends the chosen source and binding with the import', async () => {
    const { siteInfo } = useSiteStore()
    const { identity } = useIdentityStore()
    const originalSite = siteInfo.value!
    const originalIdentity = identity.value
    const submit = vi.spyOn(api, 'importVideo').mockRejectedValue(new Error('测试导入失败'))
    try {
      siteInfo.value = { ...originalSite, pure_data_mode: false, admin_enabled: true }
      await click('.replay-tools')
      expect(get('dialog').textContent).not.toContain('同步与导入')
      identity.value = {
        is_admin: true,
        public_user_id: 'test',
        nickname: 'Test',
        trust_level: 0,
        reputation: 0,
        total_segments: 0,
        total_votes: 0,
      }
      await nextTick()
      expect(get('dialog').textContent).toContain('同步与导入')
      await click('.dialog-content section:last-child button.secondary')
      expect(get('dialog').textContent).toContain('拉取最新直播')
      const input = get<HTMLInputElement>('input[aria-label="导入 BV"]')
      input.value = 'BV0000000003'
      input.dispatchEvent(new Event('input'))
      const source = get<HTMLSelectElement>('select[aria-label="来源"]')
      source.value = 'third_party'
      source.dispatchEvent(new Event('change'))
      const bind = get<HTMLSelectElement>('select[aria-label="绑定场次"]')
      bind.value = '1'
      bind.dispatchEvent(new Event('change'))
      await nextTick()
      await click('dialog form button.primary')
      expect(submit).toHaveBeenCalledWith({
        input: 'BV0000000003',
        source_type: 'third_party',
        session_id: 1,
        force_new_session: false,
      })
      expect(get('dialog').textContent).toContain('测试导入失败')
      bind.value = 'new'
      bind.dispatchEvent(new Event('change'))
      await click('dialog form button.primary')
      expect(submit).toHaveBeenLastCalledWith({
        input: 'BV0000000003',
        source_type: 'third_party',
        session_id: undefined,
        force_new_session: true,
      })
      siteInfo.value = { ...siteInfo.value, admin_enabled: false }
      await nextTick()
      expect(get('dialog form')).toBeNull()
    } finally {
      siteInfo.value = originalSite
      identity.value = originalIdentity
    }
  })
  it('ignores late responses from a previous filter', async () => {
    let release!: (value: SessionPage) => void
    const slow = new Promise<SessionPage>((resolve) => (release = resolve))
    vi.mocked(api.listSessions).mockReturnValueOnce(slow)
    await click('.diagnostic')
    await vi.waitFor(() => expect(api.listSessions).toHaveBeenCalledTimes(2))
    await click('[data-check=shared]')
    await vi.waitFor(() => expect(api.listSessions).toHaveBeenCalledTimes(3))
    release({ items: [], total: 0 })
    await slow
    await nextTick()
    expect(get('.total b').textContent).toBe('2')
    expect(get('.item')).toBeTruthy()
  })
})
