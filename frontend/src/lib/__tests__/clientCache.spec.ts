import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { cachedFetch, invalidateCacheByPrefix, peekCache, setCacheValue } from '../clientCache'

describe('lib/clientCache', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-12-25T00:00:00Z'))
    localStorage.clear()
    sessionStorage.clear()
    invalidateCacheByPrefix('test:', 'games:', 'sessions:')
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('serves fresh cache hits without calling fetcher and respects TTL expiry', async () => {
    const fetcher = vi.fn().mockResolvedValue({ count: 1 })
    const r1 = await cachedFetch({ key: 'test:fresh', fetcher, ttlMs: 10_000, maxStaleMs: 10_000 })
    const r2 = await cachedFetch({ key: 'test:fresh', fetcher, ttlMs: 10_000, maxStaleMs: 10_000 })
    expect(r1).toEqual({ count: 1 })
    expect(r2).toEqual({ count: 1 })
    expect(fetcher).toHaveBeenCalledTimes(1)

    vi.advanceTimersByTime(11_000)
    fetcher.mockResolvedValueOnce({ count: 2 })
    const r3 = await cachedFetch({ key: 'test:fresh', fetcher, ttlMs: 10_000, maxStaleMs: 10_000 })
    expect(r3).toEqual({ count: 2 })
    expect(fetcher).toHaveBeenCalledTimes(2)
  })

  it('returns stale value immediately and revalidates in background (SWR)', async () => {
    setCacheValue('test:swr', 'v1', 'session')
    vi.advanceTimersByTime(15_000) // past ttlMs(10s), within maxStaleMs(60s)

    const onRevalidated = vi.fn()
    const fetcher = vi.fn().mockResolvedValue('v2')

    const immediate = await cachedFetch({
      key: 'test:swr',
      fetcher,
      ttlMs: 10_000,
      maxStaleMs: 60_000,
      storage: 'session',
      onRevalidated,
    })
    expect(immediate).toBe('v1')
    expect(fetcher).toHaveBeenCalledTimes(1)

    // Flush the chained promises (.then -> .finally -> .then(onRevalidated))
    for (let i = 0; i < 5; i++) {
      await Promise.resolve()
    }
    expect(onRevalidated).toHaveBeenCalledWith('v2')
    expect(peekCache<string>('test:swr', 'session')).toBe('v2')
  })

  it('deduplicates concurrent inflight fetches for the same key', async () => {
    let resolveFetch!: (val: string) => void
    const fetcher = vi.fn(
      () =>
        new Promise<string>((resolve) => {
          resolveFetch = resolve
        })
    )

    const p1 = cachedFetch({ key: 'test:dedupe', fetcher, ttlMs: 10_000 })
    const p2 = cachedFetch({ key: 'test:dedupe', fetcher, ttlMs: 10_000 })
    expect(fetcher).toHaveBeenCalledTimes(1)

    resolveFetch('shared-result')
    await expect(Promise.all([p1, p2])).resolves.toEqual(['shared-result', 'shared-result'])
  })

  it('invalidates only matching prefixes across memory and web storages', () => {
    setCacheValue('games:list', [1, 2], 'local')
    setCacheValue('sessions:list', [3, 4], 'session')

    invalidateCacheByPrefix('games:')
    expect(peekCache('games:list', 'local')).toBeNull()
    expect(localStorage.getItem('biliup_cache_v1:games:list')).toBeNull()
    expect(peekCache('sessions:list', 'session')).toEqual([3, 4])
  })

  it('skips writing cache when shouldCache returns false', async () => {
    const fetcher = vi.fn<() => Promise<number[]>>().mockResolvedValue([])
    await cachedFetch<number[]>({
      key: 'test:empty',
      fetcher,
      ttlMs: 10_000,
      shouldCache: (v) => v.length > 0,
    })
    expect(peekCache('test:empty')).toBeNull()
  })
})
