import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { reportGameOpen, reportReplay } from '../visit'
import { setVisitReporting } from '../../utils/visitPrivacy'

const post = vi.fn()
const uuidV4 = /^[\da-f]{8}-[\da-f]{4}-4[\da-f]{3}-[89ab][\da-f]{3}-[\da-f]{12}$/i
const source = { source_type: 'third_party', variant: 'clean', bvid: 'private', owner_name: 'private' }

describe('anonymous visit reporting', () => {
  beforeEach(() => {
    setVisitReporting(true)
    vi.stubGlobal('fetch', post.mockReset().mockResolvedValue({ ok: true }))
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    localStorage.clear()
  })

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
    expect(events).toEqual([
      { event_id: expect.stringMatching(uuidV4), event_kind: 'game_open', game_id: 1 },
      { event_id: expect.stringMatching(uuidV4), event_kind: 'version_select', session_id: 9, variant: 'clean' },
      { event_id: expect.stringMatching(uuidV4), event_kind: 'replay_open', session_id: 9, variant: 'clean' },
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
