import type { BangumiCandidate, ModrinthCandidate, SteamCandidate } from '../api/client'

export type ExternalGameCandidate = SteamCandidate | BangumiCandidate | ModrinthCandidate

export function externalGameKey(item: ExternalGameCandidate) {
  if ('appid' in item) return `steam:${item.appid}`
  if ('bangumi_id' in item) return `bgm:${item.bangumi_id}`
  return `mr:${item.project_id}`
}

export function parseGameTags(raw: string): string[] {
  return raw.split(/[,，、]/).map(tag => tag.trim()).filter(Boolean)
}

export function parsePlatforms(csv?: string, steamAppId?: number): string[] {
  const list = (csv || '')
    .split(',')
    .map((x) => x.trim())
    .filter(Boolean)
  if (list.length === 0 && steamAppId) return ['Steam']
  return list
}

export function platformBadgeClass(platform: string, variant: 'detail' | 'picker' = 'detail'): string {
  const low = platform.toLowerCase()
  const picker = variant === 'picker'
  if (low.includes('switch')) return picker
    ? 'bg-red-500/20 text-red-200 border-red-500/40'
    : 'bg-red-950/90 text-red-200 border-red-500/50'
  if (low.includes('xbox')) return picker
    ? 'bg-emerald-500/20 text-emerald-200 border-emerald-500/40'
    : 'bg-emerald-950/90 text-emerald-200 border-emerald-500/50'
  if (['psv', 'ps5', 'ps4', 'ps3', 'psp'].includes(low)) return picker
    ? 'bg-blue-500/20 text-blue-200 border-blue-500/40'
    : 'bg-blue-950/90 text-blue-200 border-blue-500/50'
  if (['3ds', 'nds', 'gba'].includes(low)) return picker
    ? 'bg-orange-500/20 text-orange-200 border-orange-500/40'
    : 'bg-orange-950/90 text-orange-200 border-orange-500/50'
  if (low === 'steam') return picker
    ? 'bg-sky-500/20 text-sky-200 border-sky-500/40'
    : 'bg-slate-950/85 text-sky-300 border-sky-500/40'
  if (low.includes('手游')) return picker
    ? 'bg-pink-500/20 text-pink-200 border-pink-500/40'
    : 'bg-pink-950/90 text-pink-200 border-pink-500/50'
  return picker ? 'bg-slate-800 text-slate-300 border-slate-700' : 'bg-slate-950/85 text-slate-200 border-slate-700/70'
}

export const childKindLabels: Readonly<Record<string, string>> = {
  modpack: '整合包',
  mod: '模组',
  minigame: '小游戏',
  event: '大型活动',
  spinoff: '衍生模式',
}

export function subKindBadge(kind?: string): string {
  return kind && Object.hasOwn(childKindLabels, kind) ? childKindLabels[kind]! : '子项'
}

export type GameRarityKey = 'legend' | 'epic' | 'rare' | 'common'

export interface GameRarityMeta {
  key: GameRarityKey
  label: string
  short: string
  colorHex: string
  glowRgba: string
  borderRgba: string
  badgeClass: string
  pillActiveClass: string
  dotClass: string
}

export function getGameRarity(durationSec?: number): GameRarityMeta {
  const h = (durationSec || 0) / 3600
  if (h >= 100) {
    return {
      key: 'legend',
      label: '★ 传说 ≥100h',
      short: '★ 传说',
      colorHex: '#fbbf24',
      glowRgba: 'rgba(251, 191, 36, 0.36)',
      borderRgba: 'rgba(251, 191, 36, 0.55)',
      badgeClass: 'text-amber-300 border-amber-400/70 bg-amber-950/85',
      pillActiveClass: 'bg-amber-400 text-slate-950 border-amber-300 shadow-md shadow-amber-500/30',
      dotClass: 'bg-amber-400',
    }
  }
  if (h >= 25) {
    return {
      key: 'epic',
      label: '◆ 史诗 ≥25h',
      short: '◆ 史诗',
      colorHex: '#c084fc',
      glowRgba: 'rgba(192, 132, 252, 0.34)',
      borderRgba: 'rgba(192, 132, 252, 0.52)',
      badgeClass: 'text-purple-300 border-purple-400/70 bg-purple-950/85',
      pillActiveClass: 'bg-purple-400 text-slate-950 border-purple-300 shadow-md shadow-purple-500/30',
      dotClass: 'bg-purple-400',
    }
  }
  if (h >= 5) {
    return {
      key: 'rare',
      label: '● 稀有 ≥5h',
      short: '● 稀有',
      colorHex: '#38bdf8',
      glowRgba: 'rgba(56, 189, 248, 0.30)',
      borderRgba: 'rgba(56, 189, 248, 0.48)',
      badgeClass: 'text-sky-300 border-sky-400/70 bg-sky-950/85',
      pillActiveClass: 'bg-sky-400 text-slate-950 border-sky-300 shadow-md shadow-sky-500/30',
      dotClass: 'bg-sky-400',
    }
  }
  return {
    key: 'common',
    label: '○ 体验 <5h',
    short: '○ 体验',
    colorHex: '#94a3b8',
    glowRgba: 'rgba(148, 163, 184, 0.18)',
    borderRgba: 'rgba(148, 163, 184, 0.28)',
    badgeClass: 'text-slate-300 border-slate-500/60 bg-slate-900/85',
    pillActiveClass: 'bg-slate-200 text-slate-950 border-slate-100',
    dotClass: 'bg-slate-400',
  }
}

export function shuffleWithSeed<T>(items: T[], seed: number): T[] {
  const arr = items.slice()
  let t = seed >>> 0
  const nextRand = () => {
    t += 0x6d2b79f5
    let x = Math.imul(t ^ (t >>> 15), 1 | t)
    x ^= x + Math.imul(x ^ (x >>> 7), 61 | x)
    return ((x ^ (x >>> 14)) >>> 0) / 4294967296
  }
  for (let i = arr.length - 1; i > 0; i--) {
    const j = Math.floor(nextRand() * (i + 1))
    const tmp = arr[i]!
    arr[i] = arr[j]!
    arr[j] = tmp
  }
  return arr
}
