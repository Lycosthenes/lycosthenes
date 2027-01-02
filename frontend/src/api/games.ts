import { cachedFetch, peekCache, setCacheValue } from '../lib/clientCache'
import { request } from './http'
import type { VideoJumpSource } from './sessions'
import type { PublicFeedbackItem } from './collab'

export interface GameChildBrief {
  platforms?: string
  aliases?: string
  id: number
  name: string
  name_en?: string
  sub_kind?: string
  header_image?: string
  color: string
  total_duration_sec: number
  session_count: number
  segment_count: number
  last_stream_date?: string
}

export interface GameMonthStat {
  month: string
  duration_sec: number
  session_count: number
  segment_count: number
  last_date: string
}

export interface ReportBucket {
  dur: number
  sess: number
  segs: number
  months: number
}

export interface ReportGameItem {
  id: number
  name: string
  name_en?: string
  type: 'steam' | 'non_steam' | 'category' | string
  parent_id?: number
  sub_kind?: string
  children_count?: number
  children_names?: string[]
  header_image?: string
  platforms?: string[]
  genres?: string[]
  total: ReportBucket
  '30d': ReportBucket
  '90d': ReportBucket
  years: Record<string, ReportBucket>
  first_date?: string
  last_date?: string
}

export interface ReportMarathonItem {
  game_id: number
  parent_id?: number
  game_name: string
  header_image?: string
  session_id: number
  stream_date: string
  session_title: string
  bvid?: string
  aid?: number
  cid?: number
  page?: number
  local_start?: number
  jump_url?: string
  start_time: number
  end_time: number
  duration_sec: number
  sub_tag?: string
}

export interface AnnualReportData {
  generated_at: string
  anchor_date: string
  default_year: string
  d30_start: string
  d90_start: string
  total_sessions: number
  yearly_sessions: Record<string, number>
  years: string[]
  games: ReportGameItem[]
  marathons: ReportMarathonItem[]
}

export interface GameSource {
  source: string
  external_id: string
  match_method: string
  verified: boolean
  last_synced_at?: string
}

export interface GameItem {
  sources?: GameSource[]
  channels?: string[]
  entity_type?: string
  locked_fields?: string
  catalog_key?: string
  modrinth_id?: string
  id: number
  type: 'steam' | 'non_steam' | 'category'
  parent_id?: number
  parent?: GameItem
  sub_kind?: string
  quick_tags?: string
  platforms?: string
  steam_appid?: number
  bangumi_id?: number
  name: string
  name_en?: string
  aliases?: string
  header_image?: string
  genres?: string
  release_date?: string
  color: string
  total_duration_sec?: number
  session_count?: number
  segment_count?: number
  last_stream_date?: string
  children_count?: number
  children?: GameChildBrief[]
  sub_tags?: string[]
  has_ai_tags?: boolean
  ai_draft_count?: number
  monthly_stats?: GameMonthStat[]
}

export interface SteamCandidate {
  appid: number
  name: string
  name_en?: string
  header_image: string
  genres?: string
  release_date?: string
  from_client?: boolean
}

export interface BangumiCandidate {
  bangumi_id: number
  name: string
  name_en?: string
  header_image?: string
  air_date?: string
  release_date?: string
  platforms?: string[]
  genres?: string[]
}

export interface ModrinthCandidate {
  project_id: string
  slug: string
  title: string
  description?: string
  icon_url?: string
  downloads: number
}

export interface GameAppearance {
  segment_uuid: string
  session_id: number
  stream_date: string
  session_title: string
  has_official: boolean
  has_third_party: boolean
  game_id: number
  game_name: string
  sub_kind?: string
  sub_tag?: string
  start_time: number
  end_time: number
  note: string
  score: number
  locked: boolean
  is_ai?: boolean
  is_ai_draft?: boolean
  primary_bvid: string
  sources: VideoJumpSource[]
  feedbacks?: PublicFeedbackItem[]
}

export type RandomClipMode = 'all' | 'rare' | 'classic'

export interface RandomClipDeckItem {
  game: GameItem
  appearance: GameAppearance
}

export interface RandomGameClipResponse {
  mode?: RandomClipMode
  game: GameItem
  appearance: GameAppearance
  pool_games: number
  pool_clips: number
}

export interface RandomGameDeckResponse {
  mode: RandomClipMode
  bucket: number
  pool_games: number
  pool_clips: number
  items: RandomClipDeckItem[]
}

interface GameDetailResponse {
  game: GameItem
  redirected_from?: number
  children: GameChildBrief[]
  sub_tags: Array<{ tag: string; count: number }>
  appearances: GameAppearance[]
}

interface GameSearchResult {
  local: GameItem[]
  parents: GameItem[]
  recent_ids?: number[]
  steam: SteamCandidate[]
  bangumi: BangumiCandidate[]
  modrinth: ModrinthCandidate[]
  degraded_sources?: string[]
}

export const gamesApi = {
  peekGamesCatalogCache: () => peekCache<{ items: GameItem[] }>('games:catalog4:', 'local', 30 * 60_000),

  listGames: (
    params?: { q?: string; genre?: string; platform?: string; only_played?: boolean },
    options?: { signal?: AbortSignal; force?: boolean; onRevalidated?: (data: { items: GameItem[] }) => void }
  ) => {
    const sp = new URLSearchParams()
    if (params?.q) sp.set('q', params.q)
    if (params?.genre) sp.set('genre', params.genre)
    if (params?.platform) sp.set('platform', params.platform)
    if (params?.only_played) sp.set('only_played', 'true')
    const qs = sp.toString()
    const key = `games:catalog4:${qs}`
    if (options?.signal) {
      if (!options.force) {
        const hit = peekCache<{ items: GameItem[] }>(key, 'local', 3 * 60_000)
        if (hit) return Promise.resolve(hit)
      }
      return request<{ items: GameItem[] }>(`/api/v1/games?${qs}`, { signal: options.signal }).then((res) => {
        setCacheValue(key, res, 'local')
        return res
      })
    }
    return cachedFetch<{ items: GameItem[] }>({
      key,
      storage: 'local',
      ttlMs: 3 * 60_000,
      maxStaleMs: 30 * 60_000,
      force: options?.force,
      onRevalidated: options?.onRevalidated,
      fetcher: () => request(`/api/v1/games?${qs}`),
    })
  },

  peekGameDetailCache: (id: number) =>
    peekCache<GameDetailResponse>(`game_detail:${id}`, 'memory', 15 * 60_000),

  peekAnnualReportCache: () =>
    peekCache<AnnualReportData>('annual_report:v2', 'local', 30 * 60_000),

  getAnnualReport: (options?: {
    force?: boolean
    onRevalidated?: (data: AnnualReportData) => void
  }) =>
    cachedFetch<AnnualReportData>({
      key: 'annual_report:v2',
      storage: 'local',
      ttlMs: 2 * 60_000,
      maxStaleMs: 30 * 60_000,
      force: options?.force,
      onRevalidated: options?.onRevalidated,
      fetcher: () => request<AnnualReportData>('/api/v1/annual-report'),
    }),

  getGameDetail: (
    id: number,
    options?: {
      prefetch?: boolean
      force?: boolean
      onRevalidated?: (data: GameDetailResponse) => void
    }
  ) =>
    cachedFetch<GameDetailResponse>({
      key: `game_detail:${id}`,
      storage: 'memory',
      ttlMs: 2 * 60_000,
      maxStaleMs: 15 * 60_000,
      force: options?.force,
      onRevalidated: options?.onRevalidated,
      fetcher: () => request(`/api/v1/games/${id}`, options?.prefetch ? { headers: { 'X-Lyco-Purpose': 'prefetch' } } : undefined),
    }),

  searchGamesForTagging: (
    q: string,
    includeSteam = true,
    parentId?: number,
    platform?: string,
    includeExternal = true,
    options?: { limit?: number; fullCatalog?: boolean; signal?: AbortSignal }
  ) => {
    const sp = new URLSearchParams()
    sp.set('q', q)
    sp.set('steam', String(includeSteam))
    sp.set('external', String(includeExternal))
    if (parentId) sp.set('parent_id', String(parentId))
    if (platform) sp.set('platform', platform)
    if (options?.limit) sp.set('limit', String(options.limit))
    if (options?.fullCatalog) sp.set('full_catalog', 'true')
    const qs = sp.toString()
    const key = `game_search:catalog4:${qs}`
    const cached = peekCache<GameSearchResult>(key, 'session', 10 * 60_000)
    if (cached) {
      return Promise.resolve(cached)
    }
    return request<GameSearchResult>(`/api/v1/games/search?${qs}`, { signal: options?.signal }).then((res) => {
      if (!res.degraded_sources?.length && (q.trim() || res.local?.length)) {
        setCacheValue(key, res, 'session')
      }
      return res
    })
  },

  ensureSteamGame: (
    appid: number,
    fallbackName: string,
    extra?: { name_en?: string; header_image?: string; genres?: string; release_date?: string }
  ) =>
    request<GameItem>('/api/v1/games/steam', {
      method: 'POST',
      body: JSON.stringify({
        appid,
        fallback_name: fallbackName,
        name_en: extra?.name_en,
        header_image: extra?.header_image,
        genres: extra?.genres,
        release_date: extra?.release_date,
      }),
    }),

  createCustomGame: (payload: {
    modrinth_id?: string
    name: string
    name_en?: string
    aliases?: string
    genres?: string
    platforms?: string
    bangumi_id?: number
    release_date?: string
    header_image?: string
    parent_id?: number
    sub_kind?: string
    quick_tags?: string
    color?: string
  }) =>
    request<GameItem>('/api/v1/games/custom', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  // 🎲 随机抽盲盒：随机返回一款游戏的某场精彩片段
  getRandomGameClip: (excludeUuid?: string, mode: RandomClipMode = 'all') => {
    const sp = new URLSearchParams()
    if (excludeUuid) sp.set('exclude_uuid', excludeUuid)
    if (mode && mode !== 'all') sp.set('mode', mode)
    const qs = sp.toString()
    return request<RandomGameClipResponse>(`/api/v1/games/random-clip${qs ? `?${qs}` : ''}`)
  },

  // 🃏 分桶随机盲盒牌堆（走 CDN 边缘缓存，一次发 16 张互不重复游戏的切片，前端洗牌 0ms 连抽）
  getRandomGameDeck: (mode: RandomClipMode = 'all', bucket?: number, prefetch = false) => {
    const sp = new URLSearchParams()
    sp.set('mode', mode)
    const b = typeof bucket === 'number' ? bucket : Math.floor(Math.random() * 32)
    sp.set('bucket', String(b))
    return request<RandomGameDeckResponse>(`/api/v1/games/random-deck?${sp.toString()}`, prefetch ? { headers: { 'X-Lyco-Purpose': 'prefetch' } } : undefined)
  },
}
