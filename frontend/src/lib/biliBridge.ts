import type {
  BackupSourceInfo,
  PartVideoshotCacheItem,
  SiteInfo,
  SteamCandidate,
  StreamSession,
  TaggedBvidEntry,
  TimelineShotsPayload,
  UnifiedTimelineFrame,
  VideoItem,
  VideoMetaInput,
  VideoPart,
} from '../api/client'
import { proxiedBiliImage } from '../utils/format'
import { cachedFetch, idbDelete, idbGet, idbSet } from './clientCache'

const WORKBENCH_IDB_TTL_MS = 7 * 24 * 60 * 60 * 1000 // 7 天：历史录播分P与雪碧图索引基本不变
const STEAM_BRIDGE_TTL_MS = 24 * 60 * 60 * 1000 // 24 小时：Steam AppID 与搜索结果缓存

export function invalidateLocalWorkbenchCache(bvid: string): Promise<void> {
  return idbDelete(`workbench:${bvid}`)
}

export interface BiliClipBridgeAPI {
  version: string
  biliGetJson: (url: string) => Promise<any>
  steamGetJson?: (url: string) => Promise<any>
  getSyncedConfig?: () => Promise<{ privateUserId?: string; apiBase?: string }>
  syncConfig?: (cfg: { privateUserId?: string; apiBase?: string }) => Promise<boolean>
}

declare global {
  interface Window {
    __BILI_CLIP_BRIDGE__?: BiliClipBridgeAPI
  }
}

export function getBiliBridge(): BiliClipBridgeAPI | null {
  return window.__BILI_CLIP_BRIDGE__ || null
}

export function isBiliBridgeAvailable(): boolean {
  return Boolean(window.__BILI_CLIP_BRIDGE__?.biliGetJson)
}

/**
 * 等待油猴伴侣脚本注入 window.__BILI_CLIP_BRIDGE__，避免首屏加载早于脚本初始化导致误判未安装。
 */
export function waitForBiliBridge(timeoutMs = 1200): Promise<boolean> {
  if (isBiliBridgeAvailable()) return Promise.resolve(true)
  return new Promise((resolve) => {
    let settled = false
    const done = (ok: boolean) => {
      if (settled) return
      settled = true
      window.removeEventListener('biliup:bridge-ready', onReady)
      clearTimeout(timer)
      resolve(ok)
    }
    const onReady = () => done(isBiliBridgeAvailable())
    const timer = window.setTimeout(() => done(isBiliBridgeAvailable()), timeoutMs)
    window.addEventListener('biliup:bridge-ready', onReady)
  })
}

export function isSteamBridgeAvailable(): boolean {
  return Boolean(window.__BILI_CLIP_BRIDGE__?.steamGetJson)
}

/**
 * 从用户输入提取 Steam AppID（支持纯数字 2918500、Steam 商店链接、SteamDB 链接、SteamID 2918500）
 */
export function extractSteamAppIdFromText(raw: string): number {
  const s = (raw || '').trim()
  if (!s) return 0
  if (/^\d{2,10}$/.test(s)) return Number(s)
  const urlMatch = s.match(/(?:store\.steampowered\.com|steamdb\.info)\/app\/(\d{2,10})/i)
  if (urlMatch) return Number(urlMatch[1])
  const prefixMatch = s.match(/^(?:steamid|steam_id|appid|app_id|steam)[\s:：#=]+(\d{2,10})$/i)
  if (prefixMatch) return Number(prefixMatch[1])
  return 0
}

function steamHeaderUrl(appid: number): string {
  return `https://shared.akamai.steamstatic.com/store_item_assets/steam/apps/${appid}/header.jpg`
}

/**
 * 通过客户端自己的浏览器网络（油猴 GM_xmlhttpRequest 绕过 CORS）直连 Steam Store (CN+US) 与 SteamCMD / CheapShark 镜像，
 * 即使服务端无法访问 Steam，只要用户本机网络可达，依然可毫秒级搜出游戏并带完整中文名和封面入库！
 */
export async function searchSteamViaClientBridge(rawQuery: string): Promise<SteamCandidate[]> {
  const bridge = getBiliBridge()
  const fetcher = bridge?.steamGetJson
  const q = (rawQuery || '').trim()
  if (!fetcher || !q) return []

  const appid = extractSteamAppIdFromText(q)
  const cacheKey = `steam_client:${appid > 0 ? `app_${appid}` : q.toLowerCase()}`
  return cachedFetch<SteamCandidate[]>({
    key: cacheKey,
    storage: 'session',
    ttlMs: STEAM_BRIDGE_TTL_MS,
    maxStaleMs: STEAM_BRIDGE_TTL_MS,
    shouldCache: (items) => Array.isArray(items) && items.length > 0,
    fetcher: () => fetchSteamViaClientBridgeRaw(fetcher, q, appid),
  })
}

async function fetchSteamViaClientBridgeRaw(
  fetcher: (url: string) => Promise<any>,
  q: string,
  appid: number
): Promise<SteamCandidate[]> {
  if (appid > 0) {
    // AppID 直查：并行 Steam Store CN + SteamCMD 公开镜像（免代理直连）
    const [storeCN, steamcmd] = await Promise.allSettled([
      fetcher(`https://store.steampowered.com/api/appdetails?appids=${appid}&l=schinese&cc=CN`),
      fetcher(`https://api.steamcmd.net/v1/info/${appid}`),
    ])

    let name = ''
    let nameEn = ''
    let headerImage = steamHeaderUrl(appid)
    let genres = ''
    let releaseDate = ''

    if (storeCN.status === 'fulfilled') {
      const entry = storeCN.value?.[String(appid)]
      if (entry?.success && entry.data) {
        name = entry.data.name || ''
        headerImage = entry.data.header_image || headerImage
        if (Array.isArray(entry.data.genres)) {
          genres = entry.data.genres.map((g: any) => g?.description).filter(Boolean).join(',')
        }
        releaseDate = entry.data.release_date?.date || ''
      }
    }

    if (steamcmd.status === 'fulfilled') {
      const common = steamcmd.value?.data?.[String(appid)]?.common
      if (common) {
        const cn = (common.name_localized?.schinese || common.name_localized?.tchinese || '').trim()
        const en = (common.name || '').trim()
        if (!name) name = cn || en
        if (!nameEn && en && en !== name) nameEn = en
        const h = common.header_image?.schinese || common.header_image?.english
        if (headerImage === steamHeaderUrl(appid) && h) {
          headerImage = `https://shared.akamai.steamstatic.com/store_item_assets/steam/apps/${appid}/${h}`
        }
        if (!releaseDate && common.steam_release_date) {
          const ts = Number(common.steam_release_date)
          if (ts > 0) {
            const dt = new Date(ts * 1000)
            releaseDate = `${dt.getFullYear()}-${String(dt.getMonth() + 1).padStart(2, '0')}-${String(dt.getDate()).padStart(2, '0')}`
          }
        }
      }
    }

    if (name) {
      return [
        {
          appid,
          name,
          name_en: nameEn || undefined,
          header_image: headerImage,
          genres: genres || undefined,
          release_date: releaseDate || undefined,
          from_client: true,
        },
      ]
    }
    return []
  }

  // 关键词搜索：并行 Steam Store CN + US（若为英文词，同时查 CheapShark 公开镜像）
  const tasks: Array<Promise<SteamCandidate[]>> = [
    fetcher(`https://store.steampowered.com/api/storesearch/?term=${encodeURIComponent(q)}&l=schinese&cc=CN`)
      .then((res) =>
        (res?.items || [])
          .filter((it: any) => it?.id > 0 && it?.name)
          .map((it: any) => ({
            appid: Number(it.id),
            name: String(it.name),
            header_image: steamHeaderUrl(Number(it.id)),
            from_client: true,
          }))
      )
      .catch(() => []),
    fetcher(`https://store.steampowered.com/api/storesearch/?term=${encodeURIComponent(q)}&l=schinese&cc=US`)
      .then((res) =>
        (res?.items || [])
          .filter((it: any) => it?.id > 0 && it?.name)
          .map((it: any) => ({
            appid: Number(it.id),
            name: String(it.name),
            header_image: steamHeaderUrl(Number(it.id)),
            from_client: true,
          }))
      )
      .catch(() => []),
  ]

  if (!/[\u4e00-\u9fff]/.test(q)) {
    tasks.push(
      fetcher(`https://www.cheapshark.com/api/1.0/games?title=${encodeURIComponent(q)}&limit=8`)
        .then((rows) =>
          (Array.isArray(rows) ? rows : [])
            .filter((r: any) => Number(r?.steamAppID) > 0 && r?.external)
            .map((r: any) => ({
              appid: Number(r.steamAppID),
              name: String(r.external),
              header_image: steamHeaderUrl(Number(r.steamAppID)),
              from_client: true,
            }))
        )
        .catch(() => [])
    )
  }

  const results = await Promise.all(tasks)
  const seen = new Set<number>()
  const merged: SteamCandidate[] = []
  for (const list of results) {
    for (const item of list) {
      if (seen.has(item.appid)) continue
      seen.add(item.appid)
      merged.push(item)
      if (merged.length >= 16) return merged
    }
  }
  return merged
}

export async function syncIdentityToUserscript(privateUserId: string, apiBase?: string): Promise<boolean> {
  const bridge = getBiliBridge()
  if (!bridge?.syncConfig) return false
  try {
    return await bridge.syncConfig({
      privateUserId,
      apiBase: apiBase || window.location.origin,
    })
  } catch {
    return false
  }
}

/**
 * 与后端 InferStreamDateFromTitle + NormalizeBroadcastDate 保持一致的「直播日」提取：
 * 凌晨 00点场~05点场属于前一夜跨零点断播后的续播，自动归并到前一日直播日，避免卡片拆成两场。
 */
export function inferStreamDateFromTitle(title: string, pubTsSec?: number): string {
  const mOfficialClock = title.match(/(20\d{2})年(\d{1,2})月(\d{1,2})日(\d{1,2})点场/)
  if (mOfficialClock) {
    const baseDate = `${mOfficialClock[1]}-${mOfficialClock[2].padStart(2, '0')}-${mOfficialClock[3].padStart(2, '0')}`
    const hour = Number(mOfficialClock[4])
    if (hour >= 0 && hour <= 5) {
      return dateMinusDays(baseDate, 1)
    }
    return baseDate
  }
  const m1 = title.match(/(20\d{2})年(\d{1,2})月(\d{1,2})日/)
  if (m1) {
    return `${m1[1]}-${m1[2].padStart(2, '0')}-${m1[3].padStart(2, '0')}`
  }
  const m2 = title.match(/(20\d{2})[-./](\d{1,2})[-./](\d{1,2})/)
  if (m2) {
    return `${m2[1]}-${m2[2].padStart(2, '0')}-${m2[3].padStart(2, '0')}`
  }
  const m3 = title.match(/(20\d{2})(\d{2})(\d{2})/)
  if (m3) {
    const mo = Number(m3[2])
    const da = Number(m3[3])
    if (mo >= 1 && mo <= 12 && da >= 1 && da <= 31) {
      return `${m3[1]}-${m3[2]}-${m3[3]}`
    }
  }
  // 匹配第三方备份标题常见的 6 位日期，如 261220 -> 2026-12-20
  const m4 = title.match(/(?<!\d)(2[4-9])(0[1-9]|1[0-2])(0[1-9]|[12]\d|3[01])(?!\d)/)
  if (m4) {
    return `20${m4[1]}-${m4[2]}-${m4[3]}`
  }
  if (pubTsSec && pubTsSec > 0) {
    const d = new Date(pubTsSec * 1000)
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
  }
  return ''
}

// 直连 B 站时按后端 ResolveVideoVariant 的内置规则识别，不把房间标题里的“弹幕”当成版本。
const danmakuPartLabel = /^带?弹幕版(?:[Pp]\d+|$)|(?:[-_]\s*带?弹幕版|[（(【\[]\s*带?弹幕版\s*[）)】\]])$/

export function classifyVariant(
  sourceType: 'official' | 'third_party',
  title: string,
  variantMode?: string,
  partTitles: string[] = []
): 'official' | 'danmaku' | 'clean' {
  if (sourceType === 'official') return 'official'
  if (title.includes('纯净') || title.includes('无弹幕')) return 'clean'
  if (variantMode?.trim() !== 'default_clean' || /弹幕版|带弹幕|弹幕(?:SC)?内压|弹幕测试/.test(title)) return 'danmaku'
  const marked = partTitles.filter((pt) => danmakuPartLabel.test(pt.trim())).length
  return marked > 0 && marked * 2 >= partTitles.length ? 'danmaku' : 'clean'
}

function getBackupSourcePriority(_ownerMid?: number): number {
  return 100
}

export interface LocalBackupSourceCursor {
  oid: number
  hasMore: boolean
  oldestDate: string
}

export interface LocalFeedCursor {
  officialOid: number
  officialHasMore: boolean
  backupOid: number
  backupHasMore: boolean
  backupOldestDate: string
  backupSources?: Record<string, LocalBackupSourceCursor>
}

export function createInitialFeedCursor(): LocalFeedCursor {
  return {
    officialOid: 0,
    officialHasMore: true,
    backupOid: 0,
    backupHasMore: true,
    backupOldestDate: '',
    backupSources: {},
  }
}

export interface LocalBatchResult {
  videos: VideoItem[]
  nextCursor: LocalFeedCursor
  fetchedOfficial: number
  fetchedBackup: number
  scannedBackup: number
  officialOldestDate: string
  backupError?: string
}

interface BiliMediaListItem {
  id: number // AID
  bv_id: string
  title: string
  cover: string
  duration: number
  pubtime: number
  upper?: { mid?: number; name?: string }
  pages?: Array<{ id?: number; page?: number; title?: string; duration?: number }>
}

interface BiliMediaListPage {
  items: BiliMediaListItem[]
  nextOid: number
  hasMore: boolean
}

function dateMinusDays(dateStr: string, days: number): string {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(dateStr)) return dateStr
  const [y, m, d] = dateStr.split('-').map(Number)
  const dt = new Date(Date.UTC(y, m - 1, d - days))
  return `${dt.getUTCFullYear()}-${String(dt.getUTCMonth() + 1).padStart(2, '0')}-${String(dt.getUTCDate()).padStart(2, '0')}`
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => window.setTimeout(resolve, ms))
}

function isValidBackupTitle(title: string, filterKw: string): boolean {
  const t = (title || '').trim()
  if (!t) return false
  if (filterKw && !t.toLowerCase().includes(filterKw.toLowerCase())) return false
  if (t.includes('合集') || t.includes('切片')) return false
  return true
}

/**
 * 免 WBI、严格按发布时间倒序拉取 B站 medialist 单页（与后端 bilibili/medialist.go 参数完全一致）
 * - listType=5: 官方合集/系列 (biz_id = series_id, 如 266150)
 * - listType=1: UP主个人空间全部投稿 (biz_id = mid, 如 1957464 Cyan_Rose_Sea)
 */
async function fetchMediaListPage(
  bridge: BiliClipBridgeAPI,
  listType: 1 | 5,
  bizId: number,
  cursorOid: number,
  ps: number
): Promise<BiliMediaListPage> {
  let url = `https://api.bilibili.com/x/v2/medialist/resource/list?type=${listType}&biz_id=${bizId}&ps=${ps}&direction=false&sort_field=1&tid=0`
  if (cursorOid > 0) {
    url += `&oid=${cursorOid}&otype=2`
  }
  const resp = await bridge.biliGetJson(url)
  if (!resp || resp.code !== 0) {
    throw new Error(resp?.message || `B站 medialist 接口返回异常 (code=${resp?.code ?? 'unknown'})`)
  }
  const rawList: BiliMediaListItem[] = Array.isArray(resp.data?.media_list) ? resp.data.media_list : []
  const items: BiliMediaListItem[] = []
  let lastOid = cursorOid

  for (const m of rawList) {
    if (!m || !m.bv_id) continue
    // 使用 oid 翻页时，B站第一条通常会重复返回游标自身，直接跳过（与后端 medialist.go 一致）
    if (cursorOid > 0 && m.id === cursorOid) continue
    items.push(m)
    if (m.id > 0) lastOid = m.id
  }

  const hasMore = Boolean(resp.data?.has_more) && items.length > 0 && lastOid !== cursorOid
  return { items, nextOid: lastOid, hasMore }
}

function mediaItemToVideo(
  m: BiliMediaListItem,
  sourceType: 'official' | 'third_party',
  fallbackMid: number,
  fallbackName: string,
  variantMode?: string
): VideoItem {
  const streamDate = inferStreamDateFromTitle(m.title || '', m.pubtime)
  const partsCount = Array.isArray(m.pages) && m.pages.length > 0 ? m.pages.length : 1
  const ownerMid = m.upper?.mid || fallbackMid
  return {
    id: 0,
    session_id: 0,
    bvid: m.bv_id,
    aid: m.id || 0,
    title: m.title || m.bv_id,
    cover: proxiedBiliImage(m.cover),
    duration: m.duration || 0,
    offset_sec: 0,
    pub_date: m.pubtime ? new Date(m.pubtime * 1000).toISOString() : '',
    stream_date: streamDate,
    owner_mid: ownerMid,
    owner_name: m.upper?.name || fallbackName,
    source_type: sourceType,
    variant: classifyVariant(sourceType, m.title || '', variantMode, m.pages?.map((p) => p.title || '')),
    parts_count: partsCount,
    segment_count: 0,
  }
}

function resolveBackupSources(site: SiteInfo): BackupSourceInfo[] {
  if (Array.isArray(site.backup_sources) && site.backup_sources.length > 0) {
    return site.backup_sources.filter((s) => s && s.mid > 0)
  }
  const mid = site.backup_up_mid || 0
  if (mid <= 0) return []
  const bName = site.backup_up_name || `录播源 ${mid}`
  return [
    {
      id: 'primary_backup',
      mid,
      name: bName,
      short_name: bName,
      list_type: 1,
      biz_id: mid,
      title_include: site.backup_title_filter || site.target_up_name || '',
      title_exclude: ['合集', '切片'],
      variant_mode: 'default_danmaku',
      priority: 10,
      archived: false,
      min_duration_sec: 300,
    },
  ]
}

function compileSafeTitleRegex(pattern?: string, caseInsensitive?: boolean): RegExp | null {
  let p = (pattern || '').trim()
  if (!p) return null
  let ci = Boolean(caseInsensitive)
  if (p.startsWith('(?i)')) {
    ci = true
    p = p.slice(4)
  }
  try {
    return new RegExp(p, ci ? 'i' : '')
  } catch {
    return null
  }
}

function matchesBackupSourceTitle(title: string, src: BackupSourceInfo): boolean {
  const inc = (src.title_include || '').trim()
  if (inc && !title.includes(inc)) return false
  const excludes = src.title_exclude && src.title_exclude.length > 0 ? src.title_exclude : ['合集', '切片']
  for (const ex of excludes) {
    if (ex && title.includes(ex)) return false
  }
  const rules = src.title_rules
  if (rules) {
    const incRe = compileSafeTitleRegex(rules.include_regex, rules.case_insensitive)
    if (incRe && !incRe.test(title)) return false
    const excRe = compileSafeTitleRegex(rules.exclude_regex, rules.case_insensitive)
    if (excRe && excRe.test(title)) return false
  }
  return true
}

/**
 * 浏览器本地经由油猴 GM_xmlhttpRequest 按游标分批拉取：
 * 1) 官方回放系列 (medialist type=5, biz_id=266150) 拉取 1 批（默认 15 条）
 * 2) 多第三方录播号（如 1957464 Cyan_Rose_Sea、7026006 少年Pi的奇妙录播）各自独立游标按时间窗口对齐追齐，
 *    已停更历史归档源 (archived=true) 仅在翻页进入其覆盖历史区间后才按需激活。
 * 服务器全程 0 请求 B站。
 */
export async function fetchLocalBiliBatch(
  site: SiteInfo,
  cursor: LocalFeedCursor,
  opts?: { officialPs?: number; backupPs?: number; maxBackupPages?: number }
): Promise<LocalBatchResult> {
  const bridge = getBiliBridge()
  if (!bridge) {
    throw new Error('未检测到油猴伴侣脚本，请先安装 BiliUP 直播回放助手脚本')
  }

  const officialMid = site.target_up_mid || 0
  const officialName = site.target_up_name || '官方回放'
  const seriesId = site.official_series_id || 0
  const backupSources = resolveBackupSources(site)

  if ((officialMid <= 0 || seriesId <= 0) && backupSources.length === 0) {
    throw new Error('站点尚未配置目标主播或第三方录播源，请先在管理后台添加数据源')
  }

  const officialPs = opts?.officialPs ?? 15
  const backupPs = opts?.backupPs ?? 20
  const maxBackupPages = opts?.maxBackupPages ?? 5

  const nextCursor: LocalFeedCursor = {
    ...cursor,
    backupSources: { ...(cursor.backupSources || {}) },
  }
  const videos: VideoItem[] = []
  let fetchedOfficial = 0
  let fetchedBackup = 0
  let scannedBackup = 0
  let officialOldestDate = ''
  let officialError = ''
  let backupError = ''

  // Step 1: 拉取一批官方回放系列（若已配置且仍有更早页）
  if (officialMid > 0 && seriesId > 0 && nextCursor.officialHasMore) {
    try {
      const offPage = await fetchMediaListPage(bridge, 5, seriesId, nextCursor.officialOid, officialPs)
      nextCursor.officialOid = offPage.nextOid
      nextCursor.officialHasMore = offPage.hasMore

      for (const m of offPage.items) {
        if ((m.duration || 0) < 300) continue
        const v = mediaItemToVideo(m, 'official', officialMid, officialName)
        videos.push(v)
        fetchedOfficial++
        if (v.stream_date && (!officialOldestDate || v.stream_date < officialOldestDate)) {
          officialOldestDate = v.stream_date
        }
      }
    } catch (e: any) {
      officialError = e?.message || '拉取官方回放系列失败'
    }
  }

  // Step 2: 逐个拉取第三方录播源，按官方本批最老日期 - 1 天自动日期对齐追齐
  const targetStopDate = officialOldestDate ? dateMinusDays(officialOldestDate, 1) : ''
  let anyBackupHasMore = false

  const legacyBackupMid = site.backup_up_mid || 0
  for (const src of backupSources) {
    const key = String(src.mid)
    const prevState: LocalBackupSourceCursor = nextCursor.backupSources?.[key] || {
      oid: legacyBackupMid > 0 && src.mid === legacyBackupMid ? nextCursor.backupOid : 0,
      hasMore: legacyBackupMid > 0 && src.mid === legacyBackupMid ? nextCursor.backupHasMore : true,
      oldestDate: legacyBackupMid > 0 && src.mid === legacyBackupMid ? nextCursor.backupOldestDate : '',
    }
    const state: LocalBackupSourceCursor = { ...prevState }

    // 已停更历史归档源（如 7026006 停更于 2025-03-09）：尚未翻到该日期区间时跳过，避免浪费配额
    if (src.archived && src.archived_until && targetStopDate && targetStopDate > src.archived_until) {
      nextCursor.backupSources![key] = state
      if (state.hasMore) anyBackupHasMore = true
      continue
    }

    const alreadyCoveredTarget =
      Boolean(targetStopDate) && Boolean(state.oldestDate) && state.oldestDate < targetStopDate
    const minDur = Math.max(300, src.min_duration_sec || 300)

    if (state.hasMore && !alreadyCoveredTarget) {
      let pagesFetched = 0
      let fetchedForSrc = 0
      while (state.hasMore && pagesFetched < maxBackupPages) {
        if (pagesFetched > 0) {
          await sleep(180)
        }
        try {
          const bakPage = await fetchMediaListPage(
            bridge,
            src.list_type === 5 ? 5 : 1,
            src.biz_id || src.mid,
            state.oid,
            backupPs
          )
          state.oid = bakPage.nextOid
          state.hasMore = bakPage.hasMore
          pagesFetched++
          scannedBackup += bakPage.items.length

          let pageOldestDate = ''
          for (const m of bakPage.items) {
            const rawDate = inferStreamDateFromTitle(m.title || '', m.pubtime)
            if (rawDate && (!pageOldestDate || rawDate < pageOldestDate)) {
              pageOldestDate = rawDate
            }
            if ((m.duration || 0) < minDur) continue
            if (!matchesBackupSourceTitle(m.title || '', src)) continue
            const v = mediaItemToVideo(m, 'third_party', src.mid, src.name, src.variant_mode)
            videos.push(v)
            fetchedBackup++
            fetchedForSrc++
          }

          if (pageOldestDate && (!state.oldestDate || pageOldestDate < state.oldestDate)) {
            state.oldestDate = pageOldestDate
          }

          if (!targetStopDate) {
            if (pagesFetched >= 2 || fetchedForSrc >= 10) break
          } else if (state.oldestDate && state.oldestDate < targetStopDate) {
            break
          }
        } catch (e: any) {
          backupError = e?.message || `拉取第三方备份号 ${src.name} 投稿失败`
          break
        }
      }
    }

    nextCursor.backupSources![key] = state
    if (state.hasMore) anyBackupHasMore = true
    if (legacyBackupMid > 0 && src.mid === legacyBackupMid) {
      nextCursor.backupOid = state.oid
      nextCursor.backupOldestDate = state.oldestDate
    }
  }
  nextCursor.backupHasMore = anyBackupHasMore

  if (fetchedOfficial === 0 && fetchedBackup === 0 && (officialError || backupError)) {
    throw new Error(officialError || backupError)
  }

  return {
    videos,
    nextCursor,
    fetchedOfficial,
    fetchedBackup,
    scannedBackup,
    officialOldestDate,
    backupError: backupError || undefined,
  }
}

/**
 * 将新拉取的视频列表 + 服务端 /api/v1/sessions/lookup 返回的轻量打标信息
 * 合并到现有场次列表：
 * - 优先按服务端权威 session_id 合并（即使官方与第三方跨午夜相差1天，也能自动归并到同一卡片）
 * - 其次按 stream_date 合并
 * - 自动更新 segment_count / ai_draft_count / games / offset_sec，并保持官方原流排在首位
 */
export function mergeVideosIntoSessions(
  existingSessions: StreamSession[],
  newVideos: VideoItem[],
  lookupByBvid: Record<string, TaggedBvidEntry>
): StreamSession[] {
  // 深拷贝顶层结构，避免就地突变引起 Vue 响应混乱
  const sessions: StreamSession[] = existingSessions.map((s) => ({
    ...s,
    videos: s.videos.map((v) => ({ ...v })),
    games: s.games ? [...s.games] : undefined,
  }))

  let minSynthId = -1
  for (const s of sessions) {
    if (s.id <= minSynthId) minSynthId = s.id - 1
  }

  const bySessionId = new Map<number, StreamSession>()
  const byDate = new Map<string, StreamSession>()

  const indexSession = (s: StreamSession) => {
    if (s.id > 0) bySessionId.set(s.id, s)
    if (s.stream_date) byDate.set(s.stream_date, s)
  }

  const applyLookupMeta = (s: StreamSession, entry?: TaggedBvidEntry) => {
    if (!entry) return
    if (entry.session_id > 0) {
      s.id = entry.session_id
      bySessionId.set(s.id, s)
    }
    s.segment_count = Math.max(s.segment_count || 0, entry.segment_count || 0)
    s.ai_draft_count = Math.max(s.ai_draft_count || 0, entry.ai_draft_count || 0)
    if (entry.games && entry.games.length > 0) {
      const merged = new Map<string, { id: number; name: string; color: string }>()
      for (const g of s.games || []) merged.set(g.name.toLowerCase(), g)
      for (const g of entry.games) merged.set(g.name.toLowerCase(), g)
      s.games = Array.from(merged.values()).slice(0, 6)
    }
  }

  // 先用最新 lookup 刷新已有场次上的所有视频打标元数据
  for (const s of sessions) {
    for (const v of s.videos) {
      const entry = lookupByBvid[v.bvid]
      if (entry) {
        v.offset_sec = entry.offset_sec || v.offset_sec || 0
        applyLookupMeta(s, entry)
        v.session_id = s.id
        v.segment_count = s.segment_count
      }
    }
    indexSession(s)
  }

  // 把两个不同 session 对象合并（当新视频通过 server session_id 发现两个按日期拆开的场次其实属于同一场时）
  const absorbSession = (target: StreamSession, donor: StreamSession) => {
    if (target === donor) return
    for (const dv of donor.videos) {
      if (!target.videos.some((x) => x.bvid === dv.bvid)) {
        dv.session_id = target.id
        target.videos.push(dv)
      }
    }
    target.has_official = target.has_official || donor.has_official
    target.has_third_party = target.has_third_party || donor.has_third_party
    target.max_duration = Math.max(target.max_duration || 0, donor.max_duration || 0)
    target.segment_count = Math.max(target.segment_count || 0, donor.segment_count || 0)
    target.ai_draft_count = Math.max(target.ai_draft_count || 0, donor.ai_draft_count || 0)
    if (donor.games?.length) {
      const merged = new Map<string, { id: number; name: string; color: string }>()
      for (const g of target.games || []) merged.set(g.name.toLowerCase(), g)
      for (const g of donor.games) merged.set(g.name.toLowerCase(), g)
      target.games = Array.from(merged.values()).slice(0, 6)
    }
    const idx = sessions.indexOf(donor)
    if (idx >= 0) sessions.splice(idx, 1)
    indexSession(target)
  }

  // 合并新拉取的视频
  for (const raw of newVideos) {
    const v: VideoItem = { ...raw }
    const entry = lookupByBvid[v.bvid]
    if (entry) {
      v.offset_sec = entry.offset_sec || 0
    }

    let target: StreamSession | undefined
    if (entry?.session_id && entry.session_id > 0) {
      target = bySessionId.get(entry.session_id)
    }
    const dateTarget = v.stream_date ? byDate.get(v.stream_date) : undefined
    if (target && dateTarget && target !== dateTarget && dateTarget.id < 0) {
      absorbSession(target, dateTarget)
    } else if (!target && dateTarget) {
      // 如果 dateTarget 是本地临时场次，或双方没有冲突的真实 session_id，则归并
      if (!entry?.session_id || dateTarget.id < 0 || dateTarget.id === entry.session_id) {
        target = dateTarget
      }
    }

    if (!target) {
      target = {
        id: entry?.session_id && entry.session_id > 0 ? entry.session_id : minSynthId--,
        stream_date: v.stream_date || '未知日期',
        title: v.title,
        videos: [],
        has_official: false,
        has_third_party: false,
        max_duration: 0,
        segment_count: entry?.segment_count || 0,
        ai_draft_count: entry?.ai_draft_count || 0,
        games: entry?.games ? [...entry.games] : undefined,
      }
      sessions.push(target)
    }

    applyLookupMeta(target, entry)
    v.session_id = target.id
    v.segment_count = target.segment_count

    const existIdx = target.videos.findIndex((ex) => ex.bvid === v.bvid)
    if (existIdx >= 0) {
      target.videos[existIdx] = {
        ...target.videos[existIdx],
        ...v,
        parts_count: v.parts_count || target.videos[existIdx].parts_count,
      }
    } else {
      target.videos.push(v)
    }

    if (v.source_type === 'official') target.has_official = true
    else target.has_third_party = true
    if (v.duration > target.max_duration) target.max_duration = v.duration
    indexSession(target)
  }

  // 每个场次内部：官方原流排第一，其次第三方按源优先级（Cyan_Rose_Sea > 奇妙录播 > 其它）、同源纯净流 > 弹幕版、时长从长到短
  for (const s of sessions) {
    s.videos.sort((a, b) => {
      if (a.source_type !== b.source_type) {
        return a.source_type === 'official' ? -1 : 1
      }
      if (a.source_type !== 'official') {
        const prioDiff = getBackupSourcePriority(a.owner_mid) - getBackupSourcePriority(b.owner_mid)
        if (prioDiff !== 0) return prioDiff
        const aClean = a.variant === 'clean' ? 0 : 1
        const bClean = b.variant === 'clean' ? 0 : 1
        if (aClean !== bClean) return aClean - bClean
      }
      return (b.duration || 0) - (a.duration || 0)
    })
    if (s.videos[0]?.title) {
      s.title = s.videos[0].title
    }
  }

  sessions.sort((a, b) => (b.stream_date || '').localeCompare(a.stream_date || ''))
  return sessions
}

export interface VideoshotFetchDiagnostics {
  totalParts: number
  okParts: number
  failedParts: number
  rateLimited412: boolean
  lastError: string
}

export interface LocalVideoWorkbenchBundle {
  video: VideoItem
  session: StreamSession
  timeline: TimelineShotsPayload
  videoMeta: VideoMetaInput
  diagnostics?: VideoshotFetchDiagnostics
  rawPartShots?: PartVideoshotCacheItem[]
}

export interface LocalTimelineShotsResult {
  timeline: TimelineShotsPayload
  diagnostics: VideoshotFetchDiagnostics
  rawPartShots: PartVideoshotCacheItem[]
}

function sleepMs(ms: number): Promise<void> {
  return new Promise((resolve) => window.setTimeout(resolve, ms))
}

function isHttp412Error(err: unknown): boolean {
  const msg = String((err as any)?.message || err || '')
  return /\b412\b/.test(msg)
}

function normalizeRawShotData(data: any): PartVideoshotCacheItem['data'] | null {
  if (!data || !Array.isArray(data.image) || data.image.length === 0) return null
  const images = data.image
    .map((u: any) => proxiedBiliImage(String(u || '')))
    .filter((u: string) => Boolean(u))
  if (images.length === 0) return null
  const index = Array.isArray(data.index) ? data.index.map((n: any) => Number(n) || 0) : []
  return {
    img_x_len: Number(data.img_x_len) || 10,
    img_y_len: Number(data.img_y_len) || 10,
    img_x_size: Number(data.img_x_size) || 160,
    img_y_size: Number(data.img_y_size) || 90,
    image: images,
    index,
  }
}

function assembleFramesFromPartShots(
  parts: VideoPart[],
  shotsByCid: Map<number, PartVideoshotCacheItem['data']>,
  offsetSec = 0
): { sheets: string[]; frames: UnifiedTimelineFrame[] } {
  const sheets: string[] = []
  const frames: UnifiedTimelineFrame[] = []
  let globalIdx = 0

  for (const part of parts) {
    const data = shotsByCid.get(part.cid)
    if (!data || !Array.isArray(data.image) || data.image.length === 0) continue
    const xLen = Number(data.img_x_len) || 10
    const yLen = Number(data.img_y_len) || 10
    const xSize = Number(data.img_x_size) || 160
    const ySize = Number(data.img_y_size) || 90
    const perSheet = Math.max(1, xLen * yLen)
    const sheetStartIdx = sheets.length
    for (const imgUrl of data.image) {
      sheets.push(proxiedBiliImage(String(imgUrl)))
    }
    const indices: number[] = Array.isArray(data.index) ? data.index : []
    const totalFramesForPart = indices.length > 0 ? indices.length : data.image.length * perSheet
    for (let f = 0; f < totalFramesForPart; f++) {
      const localSheet = Math.floor(f / perSheet)
      if (localSheet >= data.image.length) break
      if (indices.length > f && f > 0 && indices[f] === indices[f - 1]) {
        continue
      }
      const inSheet = f % perSheet
      const col = inSheet % xLen
      const row = Math.floor(inSheet / xLen)
      const localTs =
        indices.length > f
          ? Number(indices[f])
          : Math.round((f / Math.max(1, totalFramesForPart)) * part.duration)
      const videoTs = part.start_offset + localTs
      frames.push({
        global_index: globalIdx++,
        page: part.page,
        cid: part.cid,
        local_ts: localTs,
        video_ts: videoTs,
        stream_ts: videoTs + offsetSec,
        sheet_index: sheetStartIdx + localSheet,
        img_x_len: xLen,
        img_y_len: yLen,
        offset_x: col * xSize,
        offset_y: row * ySize,
        width: xSize,
        height: ySize,
      })
    }
  }
  return { sheets, frames }
}

/**
 * 温和节流 + 412 退避重试 + 分P断点续传缓存（IndexedDB）拉取全分P videoshot 元数据，
 * 同时返回可供回写服务端的 rawPartShots 以及准确的失败诊断信息（不再吞错）。
 */
async function fetchPartsVideoshots(
  bridge: BiliClipBridgeAPI,
  bvid: string,
  parts: VideoPart[],
  opts?: { force?: boolean }
): Promise<{
  shotsByCid: Map<number, PartVideoshotCacheItem['data']>
  rawPartShots: PartVideoshotCacheItem[]
  diagnostics: VideoshotFetchDiagnostics
}> {
  const partCacheKey = `part_shots:${bvid}`
  const shotsByCid = new Map<number, PartVideoshotCacheItem['data']>()

  if (!opts?.force) {
    const cachedMap = await idbGet<Record<string, PartVideoshotCacheItem['data']>>(
      partCacheKey,
      WORKBENCH_IDB_TTL_MS
    )
    if (cachedMap && typeof cachedMap === 'object') {
      for (const [cidStr, val] of Object.entries(cachedMap)) {
        const cid = Number(cidStr)
        const norm = normalizeRawShotData(val)
        if (cid > 0 && norm) shotsByCid.set(cid, norm)
      }
    }
  }

  let rateLimited412 = false
  let lastError = ''
  let failedParts = 0
  let consecutive412 = 0
  const missingParts = parts.filter((p) => !shotsByCid.has(p.cid))

  // 默认低并发 2 + 批次间 180ms 间隔，降低 B站 /x/player/videoshot 412 频控概率；
  // 一旦撞到 412 自动降级为单并发并拉大间隔，避免雪崩。
  let idx = 0
  while (idx < missingParts.length) {
    const concurrency = rateLimited412 ? 1 : 2
    const batch = missingParts.slice(idx, idx + concurrency)
    idx += batch.length

    const settled = await Promise.all(
      batch.map(async (part) => {
        const url = `https://api.bilibili.com/x/player/videoshot?bvid=${encodeURIComponent(bvid)}&cid=${part.cid}&index=1`
        const maxAttempts = consecutive412 >= 2 ? 1 : 3
        let partErr = ''
        let hit412 = false
        for (let attempt = 1; attempt <= maxAttempts; attempt++) {
          try {
            const resp = await bridge.biliGetJson(url)
            if (resp?.code === 0) {
              const norm = normalizeRawShotData(resp.data)
              return { part, data: norm, err: '', hit412: false }
            }
            partErr = resp?.message || `B站接口返回异常 (code=${resp?.code ?? '?'})`
            return { part, data: null, err: partErr, hit412: false }
          } catch (e: any) {
            partErr = String(e?.message || e || '请求失败')
            if (isHttp412Error(e)) {
              hit412 = true
              if (attempt < maxAttempts) {
                await sleepMs(attempt === 1 ? 900 : 2200)
                continue
              }
            }
            return { part, data: null, err: partErr, hit412 }
          }
        }
        return { part, data: null, err: partErr, hit412 }
      })
    )

    let batchSaw412 = false
    for (const item of settled) {
      if (item.data) {
        shotsByCid.set(item.part.cid, item.data)
        consecutive412 = 0
      } else {
        failedParts++
        if (item.err) lastError = item.err
        if (item.hit412) {
          rateLimited412 = true
          batchSaw412 = true
        }
      }
    }
    if (batchSaw412) {
      consecutive412++
      // 连续多个分P均被 412 拦截说明当前处于 WAF 冷却窗口，及时止损，避免继续空打加重风控
      if (consecutive412 >= 3) {
        failedParts += missingParts.length - idx
        break
      }
    }
    if (idx < missingParts.length) {
      await sleepMs(rateLimited412 ? 480 : 180)
    }
  }

  const rawPartShots: PartVideoshotCacheItem[] = []
  const persistObj: Record<string, PartVideoshotCacheItem['data']> = {}
  for (const part of parts) {
    const shot = shotsByCid.get(part.cid)
    if (shot) {
      rawPartShots.push({ cid: part.cid, data: shot })
      persistObj[String(part.cid)] = shot
    }
  }
  if (rawPartShots.length > 0) {
    void idbSet(partCacheKey, persistObj)
  }

  return {
    shotsByCid,
    rawPartShots,
    diagnostics: {
      totalParts: parts.length,
      okParts: rawPartShots.length,
      failedParts,
      rateLimited412,
      lastError,
    },
  }
}

/**
 * 针对已入库但服务端尚未缓存 videoshot_json 的视频：直接复用服务端已返回的 parts (含 cid/start_offset)，
 * 无需额外调用 x/web-interface/view，通过油猴温和拉取雪碧图元数据并返回 rawPartShots 供众包回写数据库。
 */
export async function fetchLocalTimelineShotsForExistingVideo(
  basePayload: TimelineShotsPayload,
  opts?: { force?: boolean }
): Promise<LocalTimelineShotsResult> {
  const bridge = getBiliBridge()
  if (!bridge) {
    throw new Error('未检测到油猴伴侣脚本')
  }
  const parts = basePayload.parts || []
  const { shotsByCid, rawPartShots, diagnostics } = await fetchPartsVideoshots(
    bridge,
    basePayload.bvid,
    parts,
    opts
  )
  const offset = basePayload.offset_sec || 0
  const { sheets, frames } = assembleFramesFromPartShots(parts, shotsByCid, offset)
  const timeline: TimelineShotsPayload = {
    ...basePayload,
    sheets,
    total_frames: frames.length,
    frames,
  }
  return { timeline, diagnostics, rawPartShots }
}

/**
 * 浏览器本地经由油猴拉取任意未入库 BV 的详情 + 全分P雪碧图，
 * 构造出与后端 API 完全一致的数据结构，直接渲染极速时间轴工作台（提交打标时 Lazy Upsert 入库）。
 */
export async function fetchLocalVideoWorkbench(
  bvid: string,
  site?: SiteInfo | null,
  opts?: { force?: boolean }
): Promise<LocalVideoWorkbenchBundle> {
  const cacheKey = `workbench:${bvid}`
  if (!opts?.force) {
    const cached = await idbGet<LocalVideoWorkbenchBundle>(cacheKey, WORKBENCH_IDB_TTL_MS)
    if (cached && cached.timeline?.frames?.length > 0) {
      // 返回浅拷贝后的 timeline，避免调用方按 offset_sec 原地改写 stream_ts 污染缓存对象
      return {
        ...cached,
        timeline: {
          ...cached.timeline,
          frames: cached.timeline.frames.map((f) => ({ ...f })),
        },
      }
    }
  }

  const bridge = getBiliBridge()
  if (!bridge) {
    throw new Error('未检测到油猴伴侣脚本，无法在本地拉取未入库的 B站视频')
  }

  const viewResp = await bridge.biliGetJson(
    `https://api.bilibili.com/x/web-interface/view?bvid=${encodeURIComponent(bvid)}`
  )
  if (!viewResp || viewResp.code !== 0 || !viewResp.data) {
    throw new Error(viewResp?.message || `无法读取视频 ${bvid} 的信息`)
  }
  const d = viewResp.data
  const ownerMid = d.owner?.mid || 0
  const ownerName = d.owner?.name || ''
  const targetMid = site?.target_up_mid || 0
  const sourceType: 'official' | 'third_party' = targetMid > 0 && ownerMid === targetMid ? 'official' : 'third_party'
  const streamDate = inferStreamDateFromTitle(d.title || '', d.pubdate)

  const rawPages: Array<{ cid: number; page: number; part: string; duration: number }> = d.pages || []
  // 与后端 service.EnrichVideoTimeline 保持一致：支持 Cyan_Rose_Sea (YYMMDD_HHMMSS_标题) 与 7026006 (MM月DD日HH点mm分-标题)
  const reRecorder = /^(\d{2})(\d{2})(\d{2})_(\d{2})(\d{2})(\d{2})(?:_\d{1,3})?_(.*)$/
  const reCNMonthDay = /^(\d{1,2})月(\d{1,2})日(\d{1,2})点(\d{1,2})分(?:[-_\s]*(.*))?$/
  const baseYear = streamDate && /^\d{4}/.test(streamDate)
    ? Number(streamDate.slice(0, 4))
    : d.pubdate
      ? new Date(d.pubdate * 1000).getFullYear()
      : 0
  let baseWallSec: number | null = null
  let prevWallSec: number | null = null
  let prevEndWallSec: number | null = null
  let prevRoomTitle = ''
  let accOffset = 0
  const parts: VideoPart[] = rawPages.map((p, idx) => {
    const title = p.part || `P${idx + 1}`
    const dur = p.duration || 0
    const trimmedTitle = title.trim()
    const m = trimmedTitle.match(reRecorder)
    const mCN = !m && baseYear >= 2015 ? trimmedTitle.match(reCNMonthDay) : null
    let startOffset = accOffset
    let gapBeforeSec: number | undefined
    let recordedClock: string | undefined
    let roomTitle: string | undefined
    let roomTitleChanged: boolean | undefined

    let wallSec: number | null = null
    if (m) {
      const wallMs = Date.UTC(
        2000 + Number(m[1]),
        Number(m[2]) - 1,
        Number(m[3]),
        Number(m[4]),
        Number(m[5]),
        Number(m[6])
      )
      wallSec = Math.floor(wallMs / 1000)
      recordedClock = `${m[4]}:${m[5]}:${m[6]}`
      roomTitle = m[7].trim().replace(/(?:-弹幕版|-纯净版|（弹幕版）|\(弹幕版\)|（纯净版）|\(纯净版\))$/, '').trim()
    } else if (mCN) {
      const mo = Number(mCN[1])
      const da = Number(mCN[2])
      const hh = String(Number(mCN[3])).padStart(2, '0')
      const mm = String(Number(mCN[4])).padStart(2, '0')
      let yr = baseYear
      let candidate = Math.floor(Date.UTC(yr, mo - 1, da, Number(mCN[3]), Number(mCN[4]), 0) / 1000)
      if (prevWallSec !== null && mo === 1 && candidate < prevWallSec - 86400 * 30) {
        yr += 1
        candidate = Math.floor(Date.UTC(yr, mo - 1, da, Number(mCN[3]), Number(mCN[4]), 0) / 1000)
      }
      wallSec = candidate
      recordedClock = `${hh}:${mm}:00`
      roomTitle = (mCN[5] || '').trim().replace(/(?:-弹幕版|-纯净版|（弹幕版）|\(弹幕版\)|（纯净版）|\(纯净版\))$/, '').trim()
    }

    if (wallSec !== null) {
      prevWallSec = wallSec
      if (prevRoomTitle && roomTitle && roomTitle !== prevRoomTitle) {
        roomTitleChanged = true
      }
      if (roomTitle) prevRoomTitle = roomTitle

      if (baseWallSec === null) {
        baseWallSec = wallSec
        startOffset = 0
      } else {
        const wallOffset = wallSec - baseWallSec
        if (prevEndWallSec !== null) {
          const gap = wallSec - prevEndWallSec
          if (gap > 20) gapBeforeSec = gap
        }
        if (wallOffset > accOffset + 20) {
          accOffset = wallOffset
        }
        startOffset = accOffset
      }
      prevEndWallSec = wallSec + dur
      accOffset = startOffset + dur
    } else {
      startOffset = accOffset
      accOffset += dur
    }

    return {
      id: idx + 1,
      video_id: 0,
      bvid: d.bvid || bvid,
      cid: p.cid,
      page: p.page || idx + 1,
      part_title: title,
      duration: dur,
      start_offset: startOffset,
      gap_before_sec: gapBeforeSec,
      recorded_clock: recordedClock,
      room_title: roomTitle,
      room_title_changed: roomTitleChanged,
    }
  })
  const totalDuration = accOffset || d.duration || 0

  // 逐分 P 拉取 videoshot 雪碧图（温和节流 + 412 退避重试 + IndexedDB 分P缓存）
  const { shotsByCid, rawPartShots, diagnostics } = await fetchPartsVideoshots(
    bridge,
    d.bvid || bvid,
    parts,
    opts
  )
  const { sheets, frames } = assembleFramesFromPartShots(parts, shotsByCid, 0)

  const pubIso = d.pubdate ? new Date(d.pubdate * 1000).toISOString() : ''
  const video: VideoItem = {
    id: 0,
    session_id: 0,
    bvid: d.bvid || bvid,
    aid: d.aid || 0,
    title: d.title || bvid,
    cover: proxiedBiliImage(d.pic),
    duration: totalDuration,
    offset_sec: 0,
    pub_date: pubIso,
    stream_date: streamDate,
    owner_mid: ownerMid,
    owner_name: ownerName,
    source_type: sourceType,
    variant: classifyVariant(
      sourceType,
      d.title || '',
      site?.backup_sources?.find((src) => src.mid === ownerMid)?.variant_mode,
      parts.map((p) => p.part_title)
    ),
    parts,
    segment_count: 0,
  }

  const session: StreamSession = {
    id: 0,
    stream_date: streamDate || '未入库场次',
    title: video.title,
    videos: [video],
    has_official: sourceType === 'official',
    has_third_party: sourceType === 'third_party',
    max_duration: totalDuration,
    segment_count: 0,
  }

  const timeline: TimelineShotsPayload = {
    bvid: video.bvid,
    session_id: 0,
    source_type: sourceType,
    variant: video.variant,
    owner_name: ownerName,
    offset_sec: 0,
    total_duration: totalDuration,
    parts,
    sheets,
    total_frames: frames.length,
    frames,
  }

  const videoMeta: VideoMetaInput = {
    bvid: video.bvid,
    aid: video.aid,
    title: video.title,
    cover: video.cover,
    duration: totalDuration,
    pub_date: pubIso,
    stream_date: streamDate,
    owner_mid: ownerMid,
    owner_name: ownerName,
    source_type: sourceType,
    parts: parts.map((p) => ({
      cid: p.cid,
      page: p.page,
      part_title: p.part_title,
      duration: p.duration,
    })),
  }

  const bundle: LocalVideoWorkbenchBundle = {
    video,
    session,
    timeline,
    videoMeta,
    diagnostics,
    rawPartShots,
  }
  if (timeline.frames.length > 0 && diagnostics.failedParts === 0) {
    // 仅全部分P均成功时写入整场 IndexedDB LRU，后续重进同场次 0.1s 秒开且免重复请求 B站 videoshot
    void idbSet(cacheKey, bundle)
  }
  return bundle
}
