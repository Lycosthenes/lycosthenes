import { ref } from 'vue'
import type { GameAppearance, GameItem } from '../api/client'
import { isMobileDevice } from './biliLink'

const WATCH_STORAGE_KEY = 'biliup_watch_history_v1'
const MAX_STORED_GAMES = 200
const MAX_UUIDS_PER_GAME = 1200

export interface ExactWatchProgress {
  bvid: string
  page: number
  sec: number
  pct: number
  updated_at: number
  from_import?: boolean
}

export interface GameWatchRecord {
  game_id: number
  game_name: string
  header_image?: string
  total_sessions_snapshot?: number
  /** 当前「上次观看 / 在看」锚点切片 UUID（策略 2：点击后先处于在看，切到下一场时自动升格为已看） */
  last_segment_uuid: string
  last_session_id: number
  last_stream_date: string
  last_start_time: number
  last_end_time: number
  last_source_type: 'official' | 'third_party'
  last_source_variant: 'official' | 'clean' | 'danmaku'
  last_source_owner?: string
  last_bvid: string
  last_page: number
  last_local_start: number
  watched_at: number
  /** 已看完的切片 UUID 列表 */
  watched_uuids: string[]
  /** 可选精准播放秒数（桌面油猴桥接或跨端导入） */
  exact?: ExactWatchProgress | null
}

function safeReadJSON<T>(key: string, fallback: T): T {
  if (typeof window === 'undefined') return fallback
  try {
    const raw = localStorage.getItem(key)
    if (!raw) return fallback
    return JSON.parse(raw) as T
  } catch {
    return fallback
  }
}

function safeWriteJSON(key: string, value: unknown) {
  if (typeof window === 'undefined') return
  try {
    localStorage.setItem(key, JSON.stringify(value))
  } catch {
    // ignore quota errors
  }
}

function loadInitialHistory(): Record<number, GameWatchRecord> {
  const raw = safeReadJSON<Record<string, GameWatchRecord>>(WATCH_STORAGE_KEY, {})
  const out: Record<number, GameWatchRecord> = {}
  if (!raw || typeof raw !== 'object') return out
  for (const [k, rec] of Object.entries(raw)) {
    const id = Number(rec?.game_id || k)
    if (!Number.isFinite(id) || id <= 0) continue
    out[id] = {
      ...rec,
      game_id: id,
      watched_uuids: Array.isArray(rec.watched_uuids)
        ? Array.from(new Set(rec.watched_uuids.filter((u) => typeof u === 'string' && u))).slice(-MAX_UUIDS_PER_GAME)
        : [],
    }
  }
  return out
}

// ==================== 全局响应式状态 ====================
const historyMapRef = ref<Record<number, GameWatchRecord>>(loadInitialHistory())

function pruneHistory(records: Record<number, GameWatchRecord>): Record<number, GameWatchRecord> {
  const entries = Object.values(records)
    .sort((a, b) => (b.watched_at || 0) - (a.watched_at || 0))
    .slice(0, MAX_STORED_GAMES)
  const pruned: Record<number, GameWatchRecord> = {}
  for (const e of entries) {
    pruned[e.game_id] = {
      ...e,
      watched_uuids: e.watched_uuids.slice(-MAX_UUIDS_PER_GAME),
    }
  }
  return pruned
}

function persistHistory() {
  const pruned = pruneHistory(historyMapRef.value)
  historyMapRef.value = pruned
  safeWriteJSON(WATCH_STORAGE_KEY, pruned)
}

export function getWatchHistoryMap(): Record<number, GameWatchRecord> {
  return historyMapRef.value
}

export function getRecentWatchRecords(limit = 8): GameWatchRecord[] {
  return Object.values(historyMapRef.value)
    .filter((r) => r.last_segment_uuid || r.watched_uuids.length > 0)
    .sort((a, b) => (b.watched_at || 0) - (a.watched_at || 0))
    .slice(0, limit)
}

export function getGameWatchRecord(gameId: number): GameWatchRecord | null {
  return historyMapRef.value[gameId] || null
}

/**
 * 获取当前设备下有效可展示的精准断点：
 * - 手机端默认绝不提及油猴；仅在跨端导入携带精准断点时静默生效
 * - 桌面端可同时承接油猴桥接与跨端导入断点
 */
export function getEffectiveExactProgress(rec: GameWatchRecord | null | undefined): ExactWatchProgress | null {
  if (!rec?.exact) return null
  if (isMobileDevice()) {
    return rec.exact.from_import ? rec.exact : null
  }
  return rec.exact
}

// ==================== 策略 2：自动两步流转 + 手动兜底 ====================

/**
 * 点击播放按钮时触发（策略 2 核心）：
 * 1. 若该游戏此前存在另一个「上次观看 / 在看」切片 P（P !== 当前切片 X），则自动将 P 升格为「✓ 已看」。
 * 2. 当前切片 X 设为新的「▶ 上次观看 / 在看」（若 X 之前尚未标已看，不立刻标为已完成，避免试看/换源/看一半时被藏掉）。
 * 3. 若用户是在同一切片 X 上切换不同片源（官方 -> 纯净/弹幕），仅更新片源信息，不误改完成状态。
 */
export function recordWatchPlay(params: {
  game: Pick<GameItem, 'id' | 'name' | 'header_image'>
  appearance: GameAppearance
  source: {
    source_type?: string
    variant?: string
    owner_name?: string
    bvid: string
    page?: number
    local_start?: number
  }
  totalSessions?: number
}) {
  const { game, appearance, source, totalSessions } = params
  if (!game?.id || !appearance?.segment_uuid) return

  const existing = historyMapRef.value[game.id]
  const watchedSet = new Set<string>(existing?.watched_uuids || [])

  // 策略 2：开启新的一场时，自动把上一场「在看」升格为「已看」
  if (existing?.last_segment_uuid && existing.last_segment_uuid !== appearance.segment_uuid) {
    watchedSet.add(existing.last_segment_uuid)
  }

  const sameSeg = existing?.last_segment_uuid === appearance.segment_uuid
  const srcType: 'official' | 'third_party' = source.source_type === 'official' ? 'official' : 'third_party'
  const srcVariant: 'official' | 'clean' | 'danmaku' =
    srcType === 'official' ? 'official' : source.variant === 'danmaku' ? 'danmaku' : 'clean'

  historyMapRef.value = {
    ...historyMapRef.value,
    [game.id]: {
      game_id: game.id,
      game_name: game.name,
      header_image: game.header_image || existing?.header_image,
      total_sessions_snapshot: totalSessions || existing?.total_sessions_snapshot,
      last_segment_uuid: appearance.segment_uuid,
      last_session_id: appearance.session_id || 0,
      last_stream_date: appearance.stream_date || '',
      last_start_time: appearance.start_time || 0,
      last_end_time: appearance.end_time || 0,
      last_source_type: srcType,
      last_source_variant: srcVariant,
      last_source_owner: source.owner_name || '',
      last_bvid: source.bvid || appearance.primary_bvid || '',
      last_page: source.page || 1,
      last_local_start: source.local_start || 0,
      watched_at: Date.now(),
      watched_uuids: Array.from(watchedSet),
      exact: sameSeg ? (existing?.exact ?? null) : null,
    },
  }
  persistHistory()
}

/**
 * 手动切换某一场（可能含同场多段切片）的「已看 / 未看」状态
 */
export function toggleSessionWatched(params: {
  game: Pick<GameItem, 'id' | 'name' | 'header_image'>
  segments: GameAppearance[]
  totalSessions?: number
}) {
  const { game, segments, totalSessions } = params
  if (!game?.id || !segments.length) return

  const existing = historyMapRef.value[game.id]
  const watchedSet = new Set<string>(existing?.watched_uuids || [])
  const segUuids = segments.map((s) => s.segment_uuid)
  const allWatched = segUuids.every((u) => watchedSet.has(u))

  if (allWatched) {
    for (const u of segUuids) watchedSet.delete(u)
    if (!existing) return
    const nextLast = segUuids.includes(existing.last_segment_uuid) ? '' : existing.last_segment_uuid
    if (!nextLast && watchedSet.size === 0) {
      const nextMap = { ...historyMapRef.value }
      delete nextMap[game.id]
      historyMapRef.value = nextMap
    } else {
      historyMapRef.value = {
        ...historyMapRef.value,
        [game.id]: {
          ...existing,
          last_segment_uuid: nextLast,
          watched_uuids: Array.from(watchedSet),
          exact: nextLast ? existing.exact : null,
        },
      }
    }
    persistHistory()
    return
  }

  for (const u of segUuids) watchedSet.add(u)
  const anchor = segments[segments.length - 1]
  const firstSrc = anchor.sources?.[0]
  if (!existing) {
    const srcType: 'official' | 'third_party' = firstSrc?.source_type === 'official' ? 'official' : 'third_party'
    const srcVariant: 'official' | 'clean' | 'danmaku' =
      srcType === 'official' ? 'official' : firstSrc?.variant === 'danmaku' ? 'danmaku' : 'clean'
    historyMapRef.value = {
      ...historyMapRef.value,
      [game.id]: {
        game_id: game.id,
        game_name: game.name,
        header_image: game.header_image,
        total_sessions_snapshot: totalSessions,
        last_segment_uuid: anchor.segment_uuid,
        last_session_id: anchor.session_id || 0,
        last_stream_date: anchor.stream_date || '',
        last_start_time: anchor.start_time || 0,
        last_end_time: anchor.end_time || 0,
        last_source_type: srcType,
        last_source_variant: srcVariant,
        last_source_owner: firstSrc?.owner_name || '',
        last_bvid: firstSrc?.bvid || anchor.primary_bvid || '',
        last_page: firstSrc?.page || 1,
        last_local_start: firstSrc?.local_start || 0,
        watched_at: Date.now(),
        watched_uuids: Array.from(watchedSet),
        exact: null,
      },
    }
  } else {
    historyMapRef.value = {
      ...historyMapRef.value,
      [game.id]: {
        ...existing,
        total_sessions_snapshot: totalSessions || existing.total_sessions_snapshot,
        watched_uuids: Array.from(watchedSet),
      },
    }
  }
  persistHistory()
}

/**
 * 批量将「此场及所有更早场次」标为已看（老观众从中间补档神器），返回快照供一键撤销
 */
export function markEarlierSessionsWatched(params: {
  game: Pick<GameItem, 'id' | 'name' | 'header_image'>
  segmentsUpTo: GameAppearance[]
  anchor: GameAppearance
  totalSessions?: number
}): GameWatchRecord | null {
  const { game, segmentsUpTo, anchor, totalSessions } = params
  const existing = historyMapRef.value[game.id]
  const snapshot: GameWatchRecord | null = existing ? JSON.parse(JSON.stringify(existing)) : null

  const watchedSet = new Set<string>(existing?.watched_uuids || [])
  for (const seg of segmentsUpTo) watchedSet.add(seg.segment_uuid)

  const firstSrc = anchor.sources?.[0]
  const srcType: 'official' | 'third_party' = firstSrc?.source_type === 'official' ? 'official' : 'third_party'
  const srcVariant: 'official' | 'clean' | 'danmaku' =
    srcType === 'official' ? 'official' : firstSrc?.variant === 'danmaku' ? 'danmaku' : 'clean'

  historyMapRef.value = {
    ...historyMapRef.value,
    [game.id]: {
      game_id: game.id,
      game_name: game.name,
      header_image: game.header_image || existing?.header_image,
      total_sessions_snapshot: totalSessions || existing?.total_sessions_snapshot,
      last_segment_uuid: anchor.segment_uuid,
      last_session_id: anchor.session_id || 0,
      last_stream_date: anchor.stream_date || '',
      last_start_time: anchor.start_time || 0,
      last_end_time: anchor.end_time || 0,
      last_source_type: srcType,
      last_source_variant: srcVariant,
      last_source_owner: firstSrc?.owner_name || '',
      last_bvid: firstSrc?.bvid || anchor.primary_bvid || '',
      last_page: firstSrc?.page || 1,
      last_local_start: firstSrc?.local_start || 0,
      watched_at: Date.now(),
      watched_uuids: Array.from(watchedSet),
      exact: null,
    },
  }
  persistHistory()
  return snapshot
}

export function restoreGameWatchSnapshot(gameId: number, snapshot: GameWatchRecord | null) {
  const next = { ...historyMapRef.value }
  if (snapshot) {
    next[gameId] = snapshot
  } else {
    delete next[gameId]
  }
  historyMapRef.value = next
  persistHistory()
}

export function removeGameWatchRecord(gameId: number) {
  const next = { ...historyMapRef.value }
  delete next[gameId]
  historyMapRef.value = next
  persistHistory()
}

export function clearAllWatchHistory(): Record<number, GameWatchRecord> {
  const backup = JSON.parse(JSON.stringify(historyMapRef.value)) as Record<number, GameWatchRecord>
  historyMapRef.value = {}
  persistHistory()
  return backup
}

export function restoreAllWatchHistory(backup: Record<number, GameWatchRecord>) {
  historyMapRef.value = backup
  persistHistory()
}

/**
 * 桌面油猴精准进度桥接（被动监听，播到 >=85% 自动按策略 2 升格为「✓ 已看」）
 */
export function applyUserscriptExactProgress(payload: {
  bvid: string
  page: number
  sec: number
  pct: number
}) {
  if (!payload.bvid) return
  const bvid = payload.bvid.trim()
  let changed = false
  const next = { ...historyMapRef.value }
  for (const [k, rec] of Object.entries(next)) {
    if (rec.last_bvid !== bvid || !rec.last_segment_uuid) continue
    const watchedSet = new Set(rec.watched_uuids)
    const pct = Math.max(0, Math.min(100, Math.round(payload.pct || 0)))
    if (pct >= 85) {
      watchedSet.add(rec.last_segment_uuid)
    }
    next[Number(k)] = {
      ...rec,
      watched_at: Date.now(),
      watched_uuids: Array.from(watchedSet),
      exact: {
        bvid,
        page: Math.max(1, Math.floor(payload.page || 1)),
        sec: Math.max(0, Math.floor(payload.sec || 0)),
        pct,
        updated_at: Date.now(),
        from_import: false,
      },
    }
    changed = true
  }
  if (changed) {
    historyMapRef.value = next
    persistHistory()
  }
}

if (typeof window !== 'undefined') {
  window.addEventListener('lycosthenes:watch-progress', (ev: Event) => {
    const detail = (ev as CustomEvent)?.detail
    if (detail && typeof detail.bvid === 'string') {
      applyUserscriptExactProgress(detail)
    }
  })
}

// ==================== 跨设备导出 / 导入（支持微信短码 LYCO1: + 明文 JSON） ====================
export interface WatchExportPayload {
  version: 1
  exported_at: string
  games: Record<number, GameWatchRecord>
}

export function buildWatchExportPayload(): WatchExportPayload {
  return {
    version: 1,
    exported_at: new Date().toISOString(),
    games: historyMapRef.value,
  }
}

export function encodeWatchShareCode(): string {
  const json = JSON.stringify(buildWatchExportPayload())
  const bytes = new TextEncoder().encode(json)
  let bin = ''
  for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i])
  return 'LYCO1:' + btoa(bin)
}

function isObject(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
}

function isPositiveInteger(value: unknown): value is number {
  return typeof value === 'number' && Number.isSafeInteger(value) && value > 0
}

function isFiniteNumber(value: unknown): value is number {
  return typeof value === 'number' && Number.isFinite(value)
}

function isNonnegativeNumber(value: unknown): value is number {
  return isFiniteNumber(value) && value >= 0
}

function isExactWatchProgress(value: unknown): value is ExactWatchProgress {
  return isObject(value) &&
    typeof value.bvid === 'string' && value.bvid.trim().length > 0 &&
    isPositiveInteger(value.page) && isNonnegativeNumber(value.sec) &&
    isNonnegativeNumber(value.pct) && value.pct <= 100 &&
    isNonnegativeNumber(value.updated_at) &&
    (value.from_import === undefined || typeof value.from_import === 'boolean')
}

function isWatchRecord(value: unknown): value is GameWatchRecord {
  return isObject(value) &&
    isPositiveInteger(value.game_id) && typeof value.game_name === 'string' &&
    (value.header_image === undefined || typeof value.header_image === 'string') &&
    (value.total_sessions_snapshot === undefined || isNonnegativeNumber(value.total_sessions_snapshot)) &&
    typeof value.last_segment_uuid === 'string' &&
    isNonnegativeNumber(value.last_session_id) && typeof value.last_stream_date === 'string' &&
    isFiniteNumber(value.last_start_time) && isFiniteNumber(value.last_end_time) &&
    (value.last_source_type === 'official' || value.last_source_type === 'third_party') &&
    (value.last_source_variant === 'official' || value.last_source_variant === 'clean' || value.last_source_variant === 'danmaku') &&
    (value.last_source_owner === undefined || typeof value.last_source_owner === 'string') &&
    typeof value.last_bvid === 'string' && isPositiveInteger(value.last_page) &&
    isNonnegativeNumber(value.last_local_start) && isNonnegativeNumber(value.watched_at) &&
    Array.isArray(value.watched_uuids) && value.watched_uuids.every((uuid) => typeof uuid === 'string' && uuid.trim()) &&
    (value.last_segment_uuid.trim().length > 0 || value.watched_uuids.length > 0) &&
    (value.exact == null || isExactWatchProgress(value.exact))
}

function writeImportedHistory(records: Record<number, GameWatchRecord>) {
  const pruned = pruneHistory(records)
  try {
    localStorage.setItem(WATCH_STORAGE_KEY, JSON.stringify(pruned))
  } catch {
    throw new Error('无法保存观看进度，请检查浏览器存储空间或设置。原有记录已保留。')
  }
  historyMapRef.value = pruned
}

export function restoreBeforeWatchImport(backup: WatchExportPayload, importedGames: Record<number, GameWatchRecord>) {
  if (historyMapRef.value !== importedGames) {
    throw new Error('观看记录在导入后已更新，无法直接撤销覆盖。')
  }
  writeImportedHistory(backup.games)
}

export function importWatchProgressText(rawText: string, mode: 'merge' | 'replace' = 'merge'): number {
  let txt = (rawText || '').trim()
  if (!txt) throw new Error('粘贴内容为空')
  if (txt.startsWith('LYCO1:')) {
    const bin = atob(txt.slice(6).trim())
    const bytes = new Uint8Array(bin.length)
    for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i)
    txt = new TextDecoder().decode(bytes)
  }
  const parsed: unknown = JSON.parse(txt)
  if (!isObject(parsed)) {
    throw new Error('格式不符合观看进度数据结构')
  }
  const hasEnvelope = 'version' in parsed || 'games' in parsed
  if (hasEnvelope && parsed.version !== 1) {
    throw new Error('不支持此观看进度备份版本')
  }
  const incoming = hasEnvelope ? parsed.games : parsed
  if (!isObject(incoming)) {
    throw new Error('格式不符合观看进度数据结构')
  }
  const entries = Object.entries(incoming)
  if (entries.length === 0) {
    throw new Error('备份没有可导入的观看记录')
  }

  const next: Record<number, GameWatchRecord> = mode === 'replace' ? {} : { ...historyMapRef.value }
  for (const [key, rec] of entries) {
    if (!isWatchRecord(rec) || key !== String(rec.game_id)) {
      throw new Error('备份包含无效的游戏观看记录，未导入任何数据')
    }
    const gid = rec.game_id
    const cleanUuids = Array.from(new Set(rec.watched_uuids))
    const importedExact = rec.exact
      ? { ...rec.exact, from_import: true }
      : null
    const cur = next[gid]
    if (!cur) {
      next[gid] = {
        ...rec,
        game_id: gid,
        watched_uuids: cleanUuids,
        exact: importedExact,
      }
    } else {
      const mergedUuids = Array.from(new Set([...cur.watched_uuids, ...cleanUuids]))
      const newer = (rec.watched_at || 0) >= (cur.watched_at || 0) ? rec : cur
      const mergedExact =
        importedExact && (!cur.exact || (importedExact.updated_at || 0) >= (cur.exact.updated_at || 0))
          ? importedExact
          : cur.exact ?? null
      next[gid] = {
        ...newer,
        game_id: gid,
        watched_uuids: mergedUuids,
        exact: mergedExact,
      }
    }
  }

  writeImportedHistory(next)
  return entries.length
}

export function formatRelativeWatchTime(ts?: number): string {
  if (!ts) return ''
  const diff = Math.max(0, Date.now() - ts)
  const mins = Math.floor(diff / 60000)
  if (mins < 1) return '刚刚'
  if (mins < 60) return `${mins}分钟前`
  const hours = Math.floor(mins / 60)
  if (hours < 24) return `${hours}小时前`
  const days = Math.floor(hours / 24)
  if (days < 30) return `${days}天前`
  return `${Math.floor(days / 30)}个月前`
}
