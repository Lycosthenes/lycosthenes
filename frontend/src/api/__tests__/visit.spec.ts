import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { reportGameOpen, reportReplay, reportPageView } from '../visit'
import { setVisitReporting, visitPreference } from '../../utils/visitPrivacy'

const post = vi.fn()
const uuidV4 = /^[\da-f]{8}-[\da-f]{4}-4[\da-f]{3}-[89ab][\da-f]{3}-[\da-f]{12}$/i
const source = { source_type: 'third_party', variant: 'clean', bvid: 'private', owner_name: 'private' }

describe('anonymous visit reporting', () => {
  beforeEach(() => {
    setVisitReporting(true)
    vi.stubGlobal('fetch', post.mockReset().mockResolvedValue({ ok: true }))
  })

  afterEach(() => {
    vi.useRealTimers()
    sessionStorage.clear()
    vi.unstubAllGlobals()
    localStorage.clear()
  })

  it.each(['127.0.0.1:8081', '127.0.0.2:8080', 'localhost', 'LOCALHOST.:8080', '[::1]:8080'])(
    'skips visits on %s', host => {
      vi.stubGlobal('window', { location: new URL('http://' + host), navigator, localStorage })
      expect(visitPreference()).toBe('local')
      reportGameOpen(1)
      reportReplay('version_select', 9, source)
      expect(post).not.toHaveBeenCalled()
    },
  )

  it('only sends allowlisted fields and a unique event id for each action', () => {
    localStorage.setItem('biliup_admin_token', 'private')
    localStorage.setItem('biliup_sb_private_user_id', 'private')
    reportGameOpen(1)
    reportReplay('version_select', 9, source)
    reportReplay('replay_open', 9, source)
    const events = post.mock.calls.map(([url, init]) => {
      expect(url).toBe('/api/v1/telemetry/visits')
      expect(init).toEqual({
        method: 'POST',
        keepalive: true,
        credentials: 'omit',
        referrerPolicy: 'no-referrer',
        headers: { 'Content-Type': 'application/json', 'X-Lyco-Client': 'web' },
        body: expect.any(String),
      })
      return JSON.parse(init.body)
    })
    expect(events[0].visit_id).toMatch(uuidV4)
    const common = { visit_id: events[0].visit_id, device: 'desktop' }
    expect(events).toEqual([
      { ...common, event_id: expect.stringMatching(uuidV4), event_kind: 'game_open', game_id: 1, entry: 'game_page' },
      { ...common, event_id: expect.stringMatching(uuidV4), event_kind: 'version_select', action: 'select', session_id: 9, variant: 'clean' },
      { ...common, event_id: expect.stringMatching(uuidV4), event_kind: 'replay_open', action: 'default', session_id: 9, variant: 'clean' },
    ])
    expect(new Set(events.map(event => event.event_id)).size).toBe(3)
  })

  it('uses secure random bytes without randomUUID and skips when crypto is unavailable', () => {
    vi.stubGlobal('crypto', { getRandomValues: crypto.getRandomValues.bind(crypto) })
    reportGameOpen(1)
    expect(JSON.parse(post.mock.calls[0][1].body).event_id).toMatch(uuidV4)
    vi.stubGlobal('crypto', undefined)
    reportGameOpen(2)
    expect(post).toHaveBeenCalledTimes(1)
  })

  it('skips invalid or missing variants and checks privacy for every event', () => {
    for (const id of [0, -5, 1.5, Number.NaN, Number.MAX_SAFE_INTEGER + 1]) {
      reportGameOpen(id)
      reportReplay('replay_open', id, source)
    }
    reportReplay('version_select', 1, { source_type: 'official' })
    reportReplay('version_select', 1, { source_type: 'third_party', variant: 'other' })
    reportReplay('version_select', 1, { source_type: 'third_party', variant: 'official' })
    reportGameOpen(1)
    setVisitReporting(false)
    reportGameOpen(1)
    reportReplay('version_select', 1, source)
    expect(post).toHaveBeenCalledTimes(1)
  })

  it('respects browser privacy signals even when enabled locally', () => {
    const browser = window.navigator as Navigator & { globalPrivacyControl?: boolean }
    Object.defineProperty(browser, 'globalPrivacyControl', { configurable: true, value: true })
    try {
      reportGameOpen(1)
      reportReplay('version_select', 1, source)
      expect(post).not.toHaveBeenCalled()
    } finally {
      delete browser.globalPrivacyControl
    }
  })

  it('only counts public pages, rotates the anonymous tab session on inactivity and clears it on opt-out', () => {
    vi.useFakeTimers()
    reportPageView('admin')
    reportPageView('workbench')
    reportPageView('games?search=private')
    expect(post).not.toHaveBeenCalled()
    reportPageView('games')
    vi.advanceTimersByTime(29 * 60000)
    reportGameOpen(1, 'game_modal')
    vi.advanceTimersByTime(30 * 60000)
    reportPageView('videos')
    setVisitReporting(false)
    expect(sessionStorage.getItem('lyco_visit_session')).toBeNull()
    setVisitReporting(true)
    reportPageView('identify')
    const [a, b, c, d] = post.mock.calls.map(([, init]) => JSON.parse(init.body))
    expect(a).toMatchObject({ event_kind: 'page_view', entry: 'games' })
    expect(b).toMatchObject({ visit_id: a.visit_id, entry: 'game_modal' })
    expect(c.visit_id).not.toBe(b.visit_id)
    expect(d.visit_id).not.toBe(c.visit_id)
  })

  it('reports only the actual jump target and omits native app progress', () => {
    const target = { ...source, bvid: 'BV1234567890', page: 3, local_start: 0 }
    reportReplay('replay_open', 42, target, 'game_page', 8, 'next')
    reportReplay('replay_open', 42, target, 'game_modal', 8, 'native_resume')
    const [next, native] = post.mock.calls.map(([, init]) => JSON.parse(init.body))
    expect(next).toMatchObject({ action: 'next', origin_game_id: 8, bvid: target.bvid, part: 3, start_sec: 0 })
    expect(next).not.toHaveProperty('owner_name')
    expect(native).not.toHaveProperty('start_sec')
  })

  it('never throws or retries on failure', async () => {
    post.mockRejectedValueOnce(new Error('offline'))
      .mockImplementationOnce(() => { throw new Error('blocked') })
      .mockResolvedValueOnce({ ok: false, status: 500 })
    expect(() => reportGameOpen(1)).not.toThrow()
    expect(() => reportReplay('replay_open', 1, source)).not.toThrow()
    expect(() => reportGameOpen(2)).not.toThrow()
    await Promise.resolve()
    expect(post).toHaveBeenCalledTimes(3)
  })
})
