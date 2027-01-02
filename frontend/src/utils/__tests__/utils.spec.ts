import { afterEach, describe, expect, it, vi } from 'vitest'
import { formatDate, formatHours, formatTimestamp, proxiedBiliImage } from '../format'
import {
  buildBiliSpaceLink,
  buildBiliVideoLink,
  extractThirdPartyCredits,
  groupPlaybackSources,
} from '../biliLink'
import { getGameRarity, parsePlatforms, platformBadgeClass, shuffleWithSeed, subKindBadge } from '../gameMeta'
import {
  getRecentGameRankMap,
  loadRecentGames,
  isMinecraftRoot,
  matchGamePlatform,
  matchLocalGameScore,
  normalizeGameSearchKey,
  recordRecentGame,
} from '../recentGames'
import type { GameItem } from '../../api/client'

function makeGame(overrides: Partial<GameItem>): GameItem {
  return {
    id: 1,
    name: '杀戮尖塔',
    name_en: 'Slay the Spire',
    aliases: '尖塔,STS',
    quick_tags: '卡牌,肉鸽',
    platforms: 'Steam,Switch',
    genres: 'Roguelike',
    type: 'steam',
    steam_appid: 646570,
    header_image: '',
    color: '#38bdf8',
    ...overrides,
  }
}

describe('utils/format', () => {
  it('formats timestamps, durations, dates, and normalizes Bilibili image URLs', () => {
    expect(formatTimestamp(-5)).toBe('00:00')
    expect(formatTimestamp(65)).toBe('01:05')
    expect(formatTimestamp(3661)).toBe('01:01:01')

    expect(formatHours(0)).toBe('0 分钟')
    expect(formatHours(15)).toBe('1 分钟')
    expect(formatHours(1800)).toBe('30 分钟')
    expect(formatHours(5400)).toBe('1.5 小时')

    expect(formatDate('')).toBe('')
    expect(formatDate('not-a-date')).toBe('not-a-date')
    expect(formatDate('2026-12-25T00:00:00Z')).toMatch(/^2026-12-2[45]$/)

    expect(proxiedBiliImage('//i0.hdslb.com/bfs/archive/x.jpg')).toBe('https://i0.hdslb.com/bfs/archive/x.jpg')
    expect(proxiedBiliImage('http://i1.hdslb.com/a.jpg')).toBe('https://i1.hdslb.com/a.jpg')
    expect(
      proxiedBiliImage('/api/v1/proxy/image?url=' + encodeURIComponent('http://i2.hdslb.com/b.jpg'))
    ).toBe('https://i2.hdslb.com/b.jpg')
  })
})

describe('utils/biliLink', () => {
  afterEach(() => {
    vi.resetModules()
  })

  it('builds desktop web video links and space links', () => {
    expect(buildBiliVideoLink({ bvid: 'BV1TEST123', page: 2, startSec: 125.9 })).toBe(
      'https://www.bilibili.com/video/BV1TEST123/?p=2&t=125'
    )
    expect(buildBiliVideoLink({ bvid: 'BV1TEST123', fallbackWebUrl: 'https://custom.example/v' })).toBe(
      'https://custom.example/v'
    )
    expect(buildBiliSpaceLink(13046)).toBe('https://space.bilibili.com/13046')
    expect(buildBiliSpaceLink(0)).toBe('')
  })

  it('extracts deduplicated third-party credits and groups playback sources', () => {
    const sources = [
      { source_type: 'official', owner_mid: 13046, owner_name: '官方' },
      { source_type: 'third_party', owner_mid: 9001, owner_name: '录播组A', variant: 'clean' },
      { source_type: 'third_party', owner_mid: 9001, owner_name: '录播组A', variant: 'danmaku' },
      { source_type: 'third_party', owner_mid: 0, owner_name: '野生录播B' },
    ]
    const credits = extractThirdPartyCredits(sources)
    expect(credits).toHaveLength(2)
    expect(credits[0]).toMatchObject({ owner_mid: 9001, short_name: '录播组A', space_url: 'https://space.bilibili.com/9001' })
    expect(credits[1]).toMatchObject({ owner_mid: 0, short_name: '野生录播B', space_url: '' })

    const grouped = groupPlaybackSources(sources)
    expect(grouped.official).toHaveLength(1)
    expect(grouped.thirdPartyGroups).toHaveLength(2)
    expect(grouped.thirdPartyGroups[0].items).toHaveLength(2)
  })
})

describe('utils/gameMeta', () => {
  it('parses platforms, rarity tiers, and deterministic seeded shuffles', () => {
    expect(parsePlatforms('Steam, Switch , , PS5')).toEqual(['Steam', 'Switch', 'PS5'])
    expect(parsePlatforms('', 646570)).toEqual(['Steam'])
    expect(parsePlatforms('', undefined)).toEqual([])
    expect(platformBadgeClass('Switch')).toContain('red')
    expect(platformBadgeClass('PS5')).toContain('blue')
    expect(platformBadgeClass('PS5', 'picker')).toContain('bg-blue-500/20')
    expect(platformBadgeClass('Switch 2', 'picker')).toContain('bg-red-500/20')
    expect(platformBadgeClass('PC', 'picker')).toContain('bg-slate-800')
    expect(subKindBadge('modpack')).toBe('整合包')
    expect(subKindBadge('event')).toBe('大型活动')

    expect(getGameRarity(100 * 3600).key).toBe('legend')
    expect(getGameRarity(25 * 3600).key).toBe('epic')
    expect(getGameRarity(5 * 3600).key).toBe('rare')
    expect(getGameRarity(3600).key).toBe('common')

    const base = [1, 2, 3, 4, 5, 6, 7, 8]
    const s1 = shuffleWithSeed(base, 42)
    const s2 = shuffleWithSeed(base, 42)
    expect(s1).toEqual(s2)
    expect(base).toEqual([1, 2, 3, 4, 5, 6, 7, 8])
    expect(s1.slice().sort((a, b) => a - b)).toEqual(base)
  })
})

describe('utils/recentGames', () => {
  it('scores local game matches across tiers and tracks recent games with deduplication', () => {
    localStorage.clear()
    const g = makeGame({})

    expect(normalizeGameSearchKey('Slay: The - Spire！')).toBe('slaythespire')
    expect(matchGamePlatform(g, 'steam')).toBe(true)
    expect(matchGamePlatform(g, 'switch')).toBe(true)
    expect(matchGamePlatform(g, 'playstation')).toBe(false)

    // Steam URL / AppID highest tier (450)
    expect(matchLocalGameScore(g, 'https://store.steampowered.com/app/646570/Slay_the_Spire/')).toBe(450)
    // Exact name match (400)
    expect(matchLocalGameScore(g, 'slay the spire')).toBe(400)
    // Exact alias match (380)
    expect(matchLocalGameScore(g, 'sts')).toBe(380)
    // Name prefix match (300)
    expect(matchLocalGameScore(g, '杀戮')).toBe(300)
    // Multi-token match (150)
    expect(matchLocalGameScore(g, '肉鸽 switch')).toBe(150)
    // Unmatched (0)
    expect(matchLocalGameScore(g, '不存在的游戏xyz')).toBe(0)

    recordRecentGame({ id: 10, name: 'A' })
    recordRecentGame({ id: 20, name: 'B' })
    recordRecentGame({ id: 10, name: 'A' })
    const recent = loadRecentGames()
    expect(recent.map((x) => x.id)).toEqual([10, 20])
    const rank = getRecentGameRankMap(recent)
    expect(rank.get(10)).toBe(0)
    expect(rank.get(20)).toBe(1)
  })
})

describe('Minecraft catalog', () => {
  const root = makeGame({ id: 11, type: 'non_steam', steam_appid: undefined, name: '我的世界', name_en: 'Minecraft' })
  const renamed = { ...root, name: '自定义名称', name_en: '', catalog_key: 'minecraft' }
  it('finds a localized or renamed root without matching standalone titles', () => {
    expect(isMinecraftRoot(root)).toBe(true)
    expect(isMinecraftRoot(renamed)).toBe(true)
    expect(isMinecraftRoot({ ...root, name: 'Minecraft Dungeons', name_en: '', aliases: 'Minecraft' })).toBe(false)
    expect(matchGamePlatform(root, 'Minecraft')).toBe(false)
    expect(matchGamePlatform(makeGame({ name: 'Minecraft Dungeons' }), 'Minecraft')).toBe(false)
  })

  it('uses parent membership and supports old child names in gallery search', () => {
    const child = { ...root, id: 507, name: '起床战争', aliases: '起床', name_en: '', parent_id: 11, parent: renamed }
    expect(matchGamePlatform(child, 'Minecraft')).toBe(true)
    expect(matchGamePlatform({ ...child, parent_id: 12 }, 'Minecraft')).toBe(false)
    expect(matchLocalGameScore({ ...root, children: [{ ...child, name: '新标题',
      total_duration_sec: 0, session_count: 0, segment_count: 0 }] }, '起床')).toBeGreaterThan(0)
    expect(subKindBadge('mod')).toBe('模组')
    expect(subKindBadge('minigame')).toBe('小游戏')
  })
})

it('keeps the Steam channel separate from device filters', () => {
  const game = makeGame({ platforms: 'PC,Switch 2,iOS' })
  expect(matchGamePlatform(game, 'Steam')).toBe(true)
  expect(matchGamePlatform(game, 'PC')).toBe(true)
  expect(matchGamePlatform(game, '手游')).toBe(true)
  expect(matchGamePlatform(game, 'Switch')).toBe(false)
  expect(matchGamePlatform(game, 'Switch 2')).toBe(true)
  expect(matchGamePlatform(makeGame({ platforms: 'PC', steam_appid: undefined }), 'Steam')).toBe(false)
})

it('includes child devices when filtering a parent gallery card', () => {
  const parent = makeGame({ type: 'non_steam', platforms: 'PC', steam_appid: undefined, children: [
    { id: 505, name: '云顶之弈', color: '', platforms: 'PC,手游', total_duration_sec: 0, session_count: 0, segment_count: 0 },
  ] })
  expect(matchGamePlatform(parent, '手游')).toBe(true)
  expect(matchGamePlatform(parent, 'PC')).toBe(true)
  expect(matchGamePlatform(parent, 'Steam')).toBe(false)
  expect(matchGamePlatform(parent, 'Switch')).toBe(false)
})
