import { IDBFactory } from 'fake-indexeddb'
import { createIdentity, identityForRequest, refreshIdentity } from '../../lib/identity'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { invalidateCacheByPrefix, peekCache, setCacheValue } from '../../lib/clientCache'
import {
  getTrustLabel,
  getVoteWeight,
  invalidateCachesAfterMutation,
  request,
  setAdminToken,
} from '../http'

describe('api/http', () => {
  beforeEach(async () => {
    vi.stubGlobal('indexedDB', new IDBFactory())
    vi.stubGlobal('confirm', vi.fn(() => true))
    localStorage.clear()
    sessionStorage.clear()
    await refreshIdentity()
    invalidateCacheByPrefix('games:', 'game_detail:', 'sessions:', 'unconfirmed:', 'video_sess:')
  })

  it('computes trust labels and vote weights accurately', () => {
    expect(getTrustLabel(0)).toContain('Lv.0')
    expect(getTrustLabel(1)).toContain('Lv.1')
    expect(getTrustLabel(2)).toContain('Lv.2')
    expect(getTrustLabel(3)).toBe('Lv.3 观众管理者')
    expect(getTrustLabel(4)).toBe('Lv.4 站长管理员')
    expect(getTrustLabel(0, true)).toBe('管理员')

    expect(getVoteWeight(0)).toBe(1)
    expect(getVoteWeight(1)).toBe(2)
    expect(getVoteWeight(2)).toBe(6)
    expect(getVoteWeight(3)).toBe(6)
    expect(getVoteWeight(4)).toBe(10)
    expect(getVoteWeight(0, true)).toBe(10)
  })

  it('creates and persists a 40-char hex private user ID', async () => {
    expect(await identityForRequest()).toBe('')
    const id1 = await createIdentity()
    const id2 = await identityForRequest()
    expect(id1).toMatch(/^[0-9a-f]{40}$/)
    expect(id2).toBe(id1)
  })

  it('routes post-mutation cache invalidation by URL prefix', () => {
    setCacheValue('games:all', [1])
    setCacheValue('game_detail:7', { id: 7 })
    setCacheValue('sessions:recent', [10])

    invalidateCachesAfterMutation('/api/v1/feedback')
    expect(peekCache('game_detail:7')).toBeNull()
    expect(peekCache('games:all')).toEqual([1])
    expect(peekCache('sessions:recent')).toEqual([10])

    invalidateCachesAfterMutation('/api/v1/segments')
    expect(peekCache('games:all')).toBeNull()
    expect(peekCache('sessions:recent')).toBeNull()
  })

  it('injects identity/admin headers and invalidates caches on non-GET mutations', async () => {
    await createIdentity()
    setAdminToken('secret-admin-token')
    setCacheValue('sessions:p1', ['s1'])

    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      status: 200,
      json: async () => ({ ok: true }),
    })
    vi.stubGlobal('fetch', fetchMock)

    const res = await request<{ ok: boolean }>('/api/v1/videos/BV1TEST/offset', {
      method: 'POST',
      body: JSON.stringify({ offset_sec: 12 }),
    })
    expect(res).toEqual({ ok: true })

    const [, init] = fetchMock.mock.calls[0]
    const headers = init.headers as Headers
    expect(headers.get('X-Lyco-Client')).toBe('web')
    expect(headers.get('X-Private-User-ID')).toMatch(/^[0-9a-f]{40}$/)
    expect(headers.get('X-Admin-Token')).toBe('secret-admin-token')
    expect(headers.get('Content-Type')).toBe('application/json')
    expect(peekCache('sessions:p1')).toBeNull()
  })

  it('marks shared API requests made from the admin page', async () => {
    const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({}) })
    vi.stubGlobal('fetch', fetchMock)
    const previous = window.location.href
    try {
      window.history.replaceState({}, '', '/admin')
      await request('/api/v1/site/info')
      expect(fetchMock.mock.calls[0][1].headers.get('X-Lyco-Client')).toBe('admin')
    } finally {
      window.history.replaceState({}, '', previous)
    }
  })

  it('throws backend error message when response is not ok', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn().mockResolvedValue({
        ok: false,
        status: 403,
        json: async () => ({ error: '无管理员权限' }),
      })
    )
    await expect(request('/api/v1/admin/test')).rejects.toThrow('无管理员权限')
  })
})

it('keeps the admin credential out of the web moderation scope', async () => {
  localStorage.setItem('biliup_admin_token', 'admin-test')
  const fetchMock = vi.fn().mockResolvedValue({ ok: true, json: async () => ({}) })
  vi.stubGlobal('fetch', fetchMock)
  try {
    await request('/api/v1/moderation/tasks', { headers: { 'X-Moderation-Session': 'temporary' } })
    const headers = fetchMock.mock.calls[0]![1].headers as Headers
    expect(headers.has('X-Admin-Token')).toBe(false)
    expect(headers.get('X-Moderation-Session')).toBe('temporary')
  } finally {
    localStorage.removeItem('biliup_admin_token')
    vi.unstubAllGlobals()
  }
})
