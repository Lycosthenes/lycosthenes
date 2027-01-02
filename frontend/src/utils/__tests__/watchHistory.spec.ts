import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { GameAppearance } from '../../api/client'

function makeAppearance(overrides: Partial<GameAppearance> & { segment_uuid: string }): GameAppearance {
  return {
    session_id: 10,
    stream_date: '2026-12-20',
    session_title: '测试回放',
    has_official: true,
    has_third_party: false,
    game_id: 42,
    game_name: '杀戮尖塔',
    start_time: 100,
    end_time: 1900,
    note: '',
    score: 2,
    locked: false,
    primary_bvid: 'BV1TEST',
    sources: [],
    ...overrides,
  }
}

describe('utils/watchHistory', () => {
  beforeEach(() => {
    vi.resetModules()
    localStorage.clear()
  })

  it('promotes previous in-progress segment to watched when starting a new segment', async () => {
    const mod = await import('../watchHistory')
    const game = { id: 42, name: '杀戮尖塔' }

    mod.recordWatchPlay({
      game,
      appearance: makeAppearance({ segment_uuid: 'seg-1' }),
      source: { source_type: 'official', bvid: 'BV1TEST', page: 1, local_start: 100 },
    })

    let rec = mod.getGameWatchRecord(42)
    expect(rec?.last_segment_uuid).toBe('seg-1')
    expect(rec?.watched_uuids).toEqual([])

    mod.recordWatchPlay({
      game,
      appearance: makeAppearance({ segment_uuid: 'seg-2', session_id: 11 }),
      source: { source_type: 'third_party', variant: 'clean', bvid: 'BV1TP', page: 2, local_start: 50 },
    })

    rec = mod.getGameWatchRecord(42)
    expect(rec?.last_segment_uuid).toBe('seg-2')
    expect(rec?.watched_uuids).toContain('seg-1')
    expect(rec?.last_source_variant).toBe('clean')
  })

  it('round-trips LYCO1 share codes with merge & replace modes', async () => {
    const mod = await import('../watchHistory')
    expect(localStorage.getItem('biliup_timeline_ab_v1')).toBeNull()
    mod.recordWatchPlay({
      game: { id: 1, name: '蔚蓝' },
      appearance: makeAppearance({ segment_uuid: 's-1' }),
      source: { source_type: 'official', bvid: 'BV1A', page: 1, local_start: 0 },
    })

    const code = mod.encodeWatchShareCode()
    expect(code.startsWith('LYCO1:')).toBe(true)

    // Add a second local game, then import with merge -> both preserved
    mod.recordWatchPlay({
      game: { id: 2, name: '空洞骑士' },
      appearance: makeAppearance({ segment_uuid: 's-2' }),
      source: { source_type: 'official', bvid: 'BV1B', page: 1, local_start: 0 },
    })

    const mergedCount = mod.importWatchProgressText(code, 'merge')
    expect(mergedCount).toBe(1)
    expect(mod.getGameWatchRecord(1)).not.toBeNull()
    expect(mod.getGameWatchRecord(2)).not.toBeNull()

    // Import with replace -> only game 1 remains
    const replacedCount = mod.importWatchProgressText(code, 'replace')
    expect(replacedCount).toBe(1)
    expect(mod.getGameWatchRecord(1)).not.toBeNull()
    expect(mod.getGameWatchRecord(2)).toBeNull()
  })

  it('formats relative watch times accurately', async () => {
    const { formatRelativeWatchTime } = await import('../watchHistory')
    const now = Date.now()
    expect(formatRelativeWatchTime(undefined)).toBe('')
    expect(formatRelativeWatchTime(now - 20_000)).toBe('刚刚')
    expect(formatRelativeWatchTime(now - 5 * 60_000)).toBe('5分钟前')
    expect(formatRelativeWatchTime(now - 3 * 3600_000)).toBe('3小时前')
    expect(formatRelativeWatchTime(now - 4 * 86400_000)).toBe('4天前')
    expect(formatRelativeWatchTime(now - 65 * 86400_000)).toBe('2个月前')
  })

  describe('safe imports', () => {
    const key = 'biliup_watch_history_v1'
    const addRecord = (mod: typeof import('../watchHistory'), id: number) => mod.recordWatchPlay({
      game: { id, name: `游戏 ${id}` },
      appearance: makeAppearance({ segment_uuid: `seg-${id}` }),
      source: { source_type: 'official', bvid: 'BV1TEST', page: 1, local_start: 100 },
    })

    it.each(['{"other":"demo"}', '{}', '{"version":1,"games":{}}', '{"1":null}', '{"version":2,"games":{}}'])(
      'keeps saved history after rejecting %s',
      async (input) => {
        const mod = await import('../watchHistory')
        addRecord(mod, 42)
        const original = localStorage.getItem(key)
        expect(() => mod.importWatchProgressText(input, 'replace')).toThrow()
        expect(mod.getGameWatchRecord(42)).not.toBeNull()
        expect(localStorage.getItem(key)).toBe(original)
      },
    )

    it('rejects a whole backup if one of its records is invalid', async () => {
      const mod = await import('../watchHistory')
      addRecord(mod, 42)
      const backup = mod.buildWatchExportPayload()
      const original = localStorage.getItem(key)
      const input = JSON.stringify({ ...backup, games: { ...backup.games, 43: { game_id: 43 } } })
      expect(() => mod.importWatchProgressText(input, 'replace')).toThrow('无效的游戏观看记录')
      expect(localStorage.getItem(key)).toBe(original)
    })

    it('does not apply history if storage rejects the import', async () => {
      const mod = await import('../watchHistory')
      addRecord(mod, 42)
      const backup = mod.buildWatchExportPayload()
      const original = localStorage.getItem(key)
      const before = mod.getWatchHistoryMap()
      const incoming = { ...backup, games: { 43: { ...backup.games[42], game_id: 43 } } }
      const write = vi.spyOn(localStorage, 'setItem').mockImplementationOnce(() => {
        throw new DOMException('Storage full', 'QuotaExceededError')
      })
      try {
        expect(() => mod.importWatchProgressText(JSON.stringify(incoming), 'replace')).toThrow('无法保存观看进度')
        expect(mod.getWatchHistoryMap()).toBe(before)
        expect(localStorage.getItem(key)).toBe(original)
      } finally {
        write.mockRestore()
      }
    })

    it('ignores legacy source preferences when importing and undoing a replacement', async () => {
      const legacyKey = 'biliup_preferred_source_v1'
      localStorage.setItem(legacyKey, 'danmaku')
      const mod = await import('../watchHistory')
      addRecord(mod, 42)
      const backup = mod.buildWatchExportPayload()
      expect(backup).not.toHaveProperty('preferred_source')
      const original = localStorage.getItem(key)
      const incoming = { ...backup, preferred_source: 'clean', games: { 43: { ...backup.games[42], game_id: 43 } } }
      mod.importWatchProgressText(JSON.stringify(incoming), 'replace')
      expect(mod.getGameWatchRecord(42)).toBeNull()
      expect(mod.getGameWatchRecord(43)?.last_bvid).toBe('BV1TEST')
      expect(localStorage.getItem(legacyKey)).toBe('danmaku')
      mod.restoreBeforeWatchImport(backup, mod.getWatchHistoryMap())
      expect(localStorage.getItem(key)).toBe(original)
      expect(localStorage.getItem(legacyKey)).toBe('danmaku')
    })

    it('does not undo a replacement after later viewing activity', async () => {
      const mod = await import('../watchHistory')
      addRecord(mod, 42)
      const backup = mod.buildWatchExportPayload()
      mod.importWatchProgressText(JSON.stringify(backup.games), 'replace')
      const importedGames = mod.getWatchHistoryMap()
      addRecord(mod, 43)
      expect(() => mod.restoreBeforeWatchImport(backup, importedGames)).toThrow('导入后已更新')
      expect(mod.getGameWatchRecord(43)).not.toBeNull()
    })
  })
})
