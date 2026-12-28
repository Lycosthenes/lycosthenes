import { invalidateCacheByPrefix } from '../lib/clientCache'

const PRIVATE_ID_KEY = 'biliup_sb_private_user_id'
const NICKNAME_KEY = 'biliup_sb_nickname'
const ADMIN_TOKEN_KEY = 'biliup_admin_token'

export const TIMELINE_IDB_TTL_MS = 3 * 24 * 60 * 60 * 1000 // 3 天：服务端雪碧图时间轴 IndexedDB LRU 缓存

export function getTrustLabel(trustLevel: number, isAdmin?: boolean): string {
  if (isAdmin || trustLevel >= 3) return '管理员'
  if (trustLevel === 2) return 'Lv.2 核心协作者'
  if (trustLevel === 1) return 'Lv.1 正式贡献者'
  return 'Lv.0 新手沙盒'
}

export function getVoteWeight(trustLevel: number, isAdmin?: boolean): number {
  if (isAdmin || trustLevel >= 3) return 10
  if (trustLevel === 2) return 6
  if (trustLevel === 1) return 2
  return 1
}

export function getOrCreatePrivateUserID(): string {
  let id = localStorage.getItem(PRIVATE_ID_KEY)
  if (!id || id.length < 16) {
    const arr = new Uint8Array(20)
    crypto.getRandomValues(arr)
    id = Array.from(arr, (b) => b.toString(16).padStart(2, '0')).join('')
    localStorage.setItem(PRIVATE_ID_KEY, id)
  }
  return id
}

export function setPrivateUserID(newId: string) {
  if (newId.trim().length >= 8) {
    localStorage.setItem(PRIVATE_ID_KEY, newId.trim())
  }
}

export function getNickname(): string {
  return localStorage.getItem(NICKNAME_KEY) || ''
}

export function setNickname(name: string) {
  localStorage.setItem(NICKNAME_KEY, name.trim())
}

export function getAdminToken(): string {
  return localStorage.getItem(ADMIN_TOKEN_KEY) || ''
}

export function setAdminToken(token: string) {
  localStorage.setItem(ADMIN_TOKEN_KEY, token.trim())
  window.dispatchEvent(new CustomEvent('biliup:identity-changed'))
}

export function notifyIdentityChanged() {
  window.dispatchEvent(new CustomEvent('biliup:identity-changed'))
}

export function notifyFeedbackSubmitted() {
  window.dispatchEvent(new CustomEvent('biliup:feedback-submitted'))
}

export function invalidateCachesAfterMutation(url: string) {
  if (url.startsWith('/api/v1/sessions/lookup')) return
  if (url.startsWith('/api/v1/guestbook')) return
  if (url.startsWith('/api/v1/feedback')) {
    invalidateCacheByPrefix('game_detail:')
    return
  }
  if (url.startsWith('/api/v1/identity/')) return

  if (url.startsWith('/api/v1/games/')) {
    invalidateCacheByPrefix('games:', 'game_detail:', 'game_search:')
    return
  }
  if (
    url.startsWith('/api/v1/segments') ||
    url.startsWith('/api/v1/unconfirmed-drafts/') ||
    url.includes('/ai-drafts')
  ) {
    invalidateCacheByPrefix('games:', 'game_detail:', 'sessions:', 'unconfirmed:')
    return
  }
  if (url.startsWith('/api/v1/videos/')) {
    invalidateCacheByPrefix('sessions:', 'video_sess:')
    return
  }
  if (url.startsWith('/api/v1/admin/')) {
    invalidateCacheByPrefix('games:', 'game_detail:', 'game_search:', 'sessions:', 'unconfirmed:', 'video_sess:')
  }
}

export async function request<T>(url: string, init?: RequestInit): Promise<T> {
  const headers = new Headers(init?.headers || {})
  const adminPage = /^\/admin(?:\/|$)/.test(window.location.pathname)
  headers.set('X-Lyco-Client', adminPage || url.startsWith('/api/v1/admin/') ? 'admin' : 'web')
  headers.set('X-Private-User-ID', getOrCreatePrivateUserID())
  const adminToken = getAdminToken()
  if (adminToken) {
    headers.set('X-Admin-Token', adminToken)
  }
  if (init?.body && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json')
  }

  const res = await fetch(url, { ...init, headers })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) {
    throw new Error(data.error || `请求失败 (${res.status})`)
  }
  const method = (init?.method || 'GET').toUpperCase()
  if (method !== 'GET' && method !== 'HEAD') {
    invalidateCachesAfterMutation(url)
  }
  return data as T
}
