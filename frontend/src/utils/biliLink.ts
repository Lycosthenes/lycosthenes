/**
 * 识别当前是否为手机 / 平板移动端访问，并在移动端统一生成 bilibili:// App 深度跳转链接。
 *
 * 兼容性说明：
 * - 优先使用数字 AV 号 `bilibili://video/{aid}`（兼容全版本 iOS / Android / iPad HD / Google Play 版客户端）；
 *   若无 aid 则自动回退为 `bilibili://video/{bvid}`。
 * - 分P 参数为 `page`（从 1 开始）+ 可选 `cid`，精准空降进度参数为 `start_progress`（单位：毫秒）。
 * - 移动端跳转不加 `target="_blank"`，避免 Safari / Chrome 拉起 App 前残留空白标签页。
 */

let cachedIsMobile: boolean | null = null

export function isMobileDevice(): boolean {
  if (cachedIsMobile !== null) return cachedIsMobile
  if (typeof navigator === 'undefined') return false
  const ua = navigator.userAgent || ''
  const mobileUA =
    /Android|webOS|iPhone|iPad|iPod|BlackBerry|IEMobile|Opera Mini|Mobile|HarmonyOS|MicroMessenger|QQ\//i.test(ua)
  // 识别 iPadOS 13+ 桌面模式 Safari（UA 报 Macintosh 但支持多点触控）
  const isIPadDesktopMode = navigator.platform === 'MacIntel' && (navigator.maxTouchPoints || 0) > 1
  cachedIsMobile = mobileUA || isIPadDesktopMode
  return cachedIsMobile
}

/**
 * 综合判断当前是否为手机/窄屏移动端视图（真实手机/平板 UA 或视口宽度 < 768px）。
 * 用于统一隐藏桌面端雪碧图打标/油猴功能并启用移动端极简观影布局。
 */
export function isMobileViewport(): boolean {
  if (isMobileDevice()) return true
  if (typeof window !== 'undefined' && window.innerWidth < 768) return true
  return false
}

export interface BiliVideoLinkOptions {
  bvid: string
  aid?: number
  cid?: number
  page?: number
  startSec?: number
  fallbackWebUrl?: string
}

export function buildBiliVideoLink(opts: BiliVideoLinkOptions): string {
  const bvid = (opts.bvid || '').trim()
  const aid = opts.aid && opts.aid > 0 ? Math.floor(opts.aid) : 0
  const cid = opts.cid && opts.cid > 0 ? Math.floor(opts.cid) : 0
  const page = opts.page && opts.page > 0 ? Math.floor(opts.page) : 0
  const startSec = opts.startSec && opts.startSec > 0 ? Math.floor(opts.startSec) : 0

  if (isMobileDevice()) {
    const targetId = aid > 0 ? String(aid) : bvid
    const params = new URLSearchParams()
    if (page > 0) params.set('page', String(page))
    if (cid > 0) params.set('cid', String(cid))
    if (startSec > 0) params.set('start_progress', String(startSec * 1000))
    const qs = params.toString()
    return qs ? `bilibili://video/${targetId}?${qs}` : `bilibili://video/${targetId}`
  }

  if (opts.fallbackWebUrl) return opts.fallbackWebUrl
  const webParams = new URLSearchParams()
  if (page > 0) webParams.set('p', String(page))
  if (startSec > 0) webParams.set('t', String(startSec))
  const qs = webParams.toString()
  return qs ? `https://www.bilibili.com/video/${bvid}/?${qs}` : `https://www.bilibili.com/video/${bvid}/`
}

export function getBiliLinkTarget(): '_blank' | undefined {
  return isMobileDevice() ? undefined : '_blank'
}

export function resolveOwnerMid(ownerMid?: number, _ownerName?: string): number {
  if (ownerMid && ownerMid > 0) return Math.floor(ownerMid)
  return 0
}

export function buildBiliSpaceLink(ownerMid?: number, ownerName?: string): string {
  const mid = resolveOwnerMid(ownerMid, ownerName)
  return mid > 0 ? `https://space.bilibili.com/${mid}` : ''
}

export function formatThirdPartyShortName(ownerName?: string, _ownerMid?: number): string {
  const name = (ownerName || '').trim()
  return name || '第三方录播'
}

export interface ThirdPartyOwnerCredit {
  owner_mid: number
  owner_name: string
  short_name: string
  space_url: string
}

export function extractThirdPartyCredits(
  sources?: Array<{
    source_type?: string
    owner_mid?: number
    owner_name?: string
  }>
): ThirdPartyOwnerCredit[] {
  if (!sources || sources.length === 0) return []
  const seen = new Set<string>()
  const result: ThirdPartyOwnerCredit[] = []
  for (const s of sources) {
    if (s.source_type === 'official') continue
    const name = (s.owner_name || '').trim()
    const mid = resolveOwnerMid(s.owner_mid, name)
    if (!name && !mid) continue
    const key = mid > 0 ? `mid:${mid}` : `name:${name}`
    if (seen.has(key)) continue
    seen.add(key)
    result.push({
      owner_mid: mid,
      owner_name: name || `UP(${mid})`,
      short_name: formatThirdPartyShortName(name, mid),
      space_url: buildBiliSpaceLink(mid, name),
    })
  }
  return result
}

export interface GroupedThirdPartySource<T> {
  key: string
  owner_mid: number
  owner_name: string
  short_name: string
  space_url: string
  items: T[]
}

export interface GroupedPlaybackSources<T> {
  official: T[]
  thirdPartyGroups: GroupedThirdPartySource<T>[]
}

export function groupPlaybackSources<
  T extends { source_type?: string; owner_mid?: number; owner_name?: string }
>(sources?: T[]): GroupedPlaybackSources<T> {
  const official: T[] = []
  const thirdPartyGroups: GroupedThirdPartySource<T>[] = []
  if (!sources || sources.length === 0) {
    return { official, thirdPartyGroups }
  }

  const groupMap = new Map<string, GroupedThirdPartySource<T>>()
  for (const src of sources) {
    if (src.source_type === 'official') {
      official.push(src)
      continue
    }
    const name = (src.owner_name || '').trim()
    const mid = resolveOwnerMid(src.owner_mid, name)
    const key = mid > 0 ? `mid:${mid}` : `name:${name || 'unknown'}`
    let group = groupMap.get(key)
    if (!group) {
      group = {
        key,
        owner_mid: mid,
        owner_name: name || (mid > 0 ? `UP(${mid})` : '第三方录播'),
        short_name: formatThirdPartyShortName(name, mid),
        space_url: buildBiliSpaceLink(mid, name),
        items: [],
      }
      groupMap.set(key, group)
      thirdPartyGroups.push(group)
    }
    group.items.push(src)
  }

  return { official, thirdPartyGroups }
}
