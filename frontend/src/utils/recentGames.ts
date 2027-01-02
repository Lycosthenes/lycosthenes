import type { GameItem } from '../api/client'
import { extractSteamAppIdFromText } from '../lib/biliBridge'

const RECENT_GAMES_STORAGE_KEY = 'biliup_recent_games_v1'
const MAX_RECENT_GAMES = 30

export interface RecentGameEntry {
  id: number
  usedAt: number
  name?: string
}

export function loadRecentGames(): RecentGameEntry[] {
  try {
    const raw = localStorage.getItem(RECENT_GAMES_STORAGE_KEY)
    if (!raw) return []
    const parsed = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    const seen = new Set<number>()
    const out: RecentGameEntry[] = []
    for (const item of parsed) {
      const id = Number(item?.id)
      const usedAt = Number(item?.usedAt) || 0
      if (!Number.isFinite(id) || id <= 0 || seen.has(id)) continue
      seen.add(id)
      out.push({
        id,
        usedAt,
        name: typeof item?.name === 'string' ? item.name : undefined,
      })
      if (out.length >= MAX_RECENT_GAMES) break
    }
    return out
  } catch {
    return []
  }
}

export function recordRecentGame(game: Pick<GameItem, 'id' | 'name'> | null | undefined): RecentGameEntry[] {
  if (!game || !game.id || game.id <= 0) return loadRecentGames()
  const existing = loadRecentGames().filter((e) => e.id !== game.id)
  const next: RecentGameEntry[] = [
    { id: game.id, usedAt: Date.now(), name: game.name },
    ...existing,
  ].slice(0, MAX_RECENT_GAMES)
  try {
    localStorage.setItem(RECENT_GAMES_STORAGE_KEY, JSON.stringify(next))
  } catch {
    // ignore storage quota errors
  }
  return next
}

export function getRecentGameRankMap(entries?: RecentGameEntry[]): Map<number, number> {
  const list = entries ?? loadRecentGames()
  const map = new Map<number, number>()
  list.forEach((entry, idx) => {
    map.set(entry.id, idx)
  })
  return map
}

export function normalizeGameSearchKey(raw?: string): string {
  if (!raw) return ''
  return raw
    .toLowerCase()
    .trim()
    .replace(/[\s:：\-_·—–/\\()（）[\]【】'’"“”。.,，、!！?？&+~]+/g, '')
}

export function isMinecraftRoot(g: GameItem): boolean {
  if (g.parent_id || g.type !== 'non_steam' || g.steam_appid) return false
  if (g.catalog_key) return g.catalog_key === 'minecraft'
  return [g.name, g.name_en].some((n) => ['minecraft', '我的世界'].includes(n?.trim().toLowerCase() || ''))
}

export function matchGamePlatform(g: GameItem, platform: string): boolean {
  const pLow = (platform || '').trim().toLowerCase()
  if (!pLow || pLow === 'all') return true
  const gPlat = (g.platforms || '').toLowerCase()
  if (pLow === 'steam') {
    return Boolean(g.steam_appid) || gPlat.includes('steam')
  }
  if (pLow === 'minecraft') {
    return Boolean(g.parent_id && g.parent && g.parent.id === g.parent_id && isMinecraftRoot(g.parent))
  }
  // 陈列馆按父卡片聚合运行平台，子项的渠道和专属分类仍归子项。
  const deviceList = g.children?.length
    ? [gPlat, ...g.children.map(ch => ch.platforms?.toLowerCase() || '')].join(',')
    : gPlat
  const platforms = deviceList.split(',').map(p => p.trim())
  if (pLow === 'nintendo_handheld') {
    return platforms.some(p => ['3ds', 'nds', 'gba'].includes(p))
  }
  if (pLow === 'playstation') {
    return platforms.some(p => ['ps5', 'ps4', 'ps3'].includes(p))
  }
  if (pLow === 'pc' && g.steam_appid) return true
  if (pLow === '手游' && platforms.some(p => ['android', 'ios', 'mobile'].includes(p))) return true
  return platforms.includes(pLow)
}

/**
 * 本地游戏与搜索词相关度评分（0=不匹配，100~450 越高越精准），与后端 matchLocalGameScore 保持一致
 */
export function matchLocalGameScore(g: GameItem, rawQuery: string): number {
  const q = (rawQuery || '').trim()
  if (!q) return 1

  const appId = extractSteamAppIdFromText(q)
  if (appId > 0 && g.steam_appid === appId) {
    return 450
  }

  const qLow = q.toLowerCase()
  const qNorm = normalizeGameSearchKey(q)

  const nameLow = (g.name || '').toLowerCase().trim()
  const nameEnLow = (g.name_en || '').toLowerCase().trim()
  const nameNorm = normalizeGameSearchKey(g.name)
  const nameEnNorm = normalizeGameSearchKey(g.name_en)

  if (
    nameLow === qLow ||
    (nameEnLow && nameEnLow === qLow) ||
    (qNorm && (nameNorm === qNorm || (nameEnNorm && nameEnNorm === qNorm)))
  ) {
    return 400
  }

  const aliasParts = (g.aliases || '')
    .split(',')
    .map((x) => x.trim().toLowerCase())
    .filter(Boolean)

  for (const a of aliasParts) {
    if (a === qLow || (qNorm && normalizeGameSearchKey(a) === qNorm)) {
      return 380
    }
  }

  if (qLow === 'mc' && g.parent && isMinecraftRoot(g.parent)) return 130
  if (qLow === 'mc' && !nameLow.startsWith('mc') && !nameEnLow.startsWith('mc')) return 0

  if (
    nameLow.startsWith(qLow) ||
    (nameEnLow && nameEnLow.startsWith(qLow)) ||
    (qNorm && (nameNorm.startsWith(qNorm) || (nameEnNorm && nameEnNorm.startsWith(qNorm))))
  ) {
    return 300
  }

  for (const a of aliasParts) {
    if (a.startsWith(qLow) || (qNorm && normalizeGameSearchKey(a).startsWith(qNorm))) {
      return 280
    }
  }

  if (
    nameLow.includes(qLow) ||
    (nameEnLow && nameEnLow.includes(qLow)) ||
    (qNorm && (nameNorm.includes(qNorm) || (nameEnNorm && nameEnNorm.includes(qNorm))))
  ) {
    return 220
  }

  const aliasesLow = (g.aliases || '').toLowerCase()
  if (aliasesLow.includes(qLow) || (qNorm && normalizeGameSearchKey(aliasesLow).includes(qNorm))) {
    return 190
  }

  const quickLow = (g.quick_tags || '').toLowerCase()
  const platLow = (g.platforms || '').toLowerCase()
  const parentLow = g.parent
    ? `${g.parent.name || ''} ${g.parent.name_en || ''} ${g.parent.aliases || ''}`.toLowerCase()
    : ''

  if (quickLow.includes(qLow) || platLow.includes(qLow) || parentLow.includes(qLow)) {
    return 130
  }

  const tokens = qLow.split(/\s+/).filter(Boolean)
  if (tokens.length > 1) {
    const haystack = `${nameLow} ${nameEnLow} ${aliasesLow} ${quickLow} ${platLow} ${parentLow}`
    const haystackNorm = normalizeGameSearchKey(haystack)
    const allHit = tokens.every((tok) => {
      const tNorm = normalizeGameSearchKey(tok)
      return haystack.includes(tok) || (Boolean(tNorm) && haystackNorm.includes(tNorm))
    })
    if (allHit) return 150
  }

  // 兼容首页卡片子整合包命中父卡片
  if (g.children && g.children.length > 0) {
    for (const ch of g.children) {
      const chName = (ch.name || '').toLowerCase()
      const chEn = (ch.name_en || '').toLowerCase()
      if (
        chName.includes(qLow) ||
        chEn.includes(qLow) ||
        (ch.aliases || '').toLowerCase().includes(qLow) ||
        (qNorm && (normalizeGameSearchKey(chName).includes(qNorm) || normalizeGameSearchKey(chEn).includes(qNorm)))
      ) {
        return 140
      }
    }
  }

  return 0
}
