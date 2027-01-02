const sessionKey = 'lyco_visit_session'
const idleLimit = 30 * 60_000
let memorySession: { id: string; at: number } | undefined

function forgetSession() {
  memorySession = undefined
  try { window.sessionStorage.removeItem(sessionKey) } catch { /* 禁用存储时仅用内存 */ }
}

export function visitSessionID(generate: () => string) {
  const now = Date.now()
  let previous = memorySession
  try {
    const raw = window.sessionStorage.getItem(sessionKey)
    if (raw) previous = JSON.parse(raw)
  } catch { /* 使用内存 */ }
  const valid = previous && typeof previous.id === 'string' && /^[\da-f]{8}-[\da-f]{4}-4[\da-f]{3}-[89ab][\da-f]{3}-[\da-f]{12}$/i.test(previous.id)
    && Number.isSafeInteger(previous.at) && now >= previous.at && now - previous.at < idleLimit
  const id = valid && previous ? previous.id : generate()
  memorySession = { id, at: now }
  try { window.sessionStorage.setItem(sessionKey, JSON.stringify(memorySession)) } catch { /* 使用内存 */ }
  return id
}

const preferenceKey = 'lyco_visit_stats_disabled'
let disabledInMemory = false

export type VisitPreference = 'enabled' | 'disabled' | 'browser' | 'unavailable' | 'local'

export function isLoopbackPage() {
  const host = window.location?.hostname?.toLowerCase().replace(/\.$/, '') ?? ''
  // 浏览器会将 IP 规范化，IPv6 的 hostname 包含方括号。
  return host === 'localhost' || host === '[::1]' || /^127(?:\.\d{1,3}){3}$/.test(host)
}

export function visitPreference(): VisitPreference {
  try {
    if (typeof window === 'undefined') return 'unavailable'
    if (isLoopbackPage()) return 'local'
    const browser = window.navigator as Navigator & { globalPrivacyControl?: boolean }
    if (browser.doNotTrack === '1' || browser.globalPrivacyControl === true) return 'browser'
    return disabledInMemory || window.localStorage.getItem(preferenceKey) === '1' ? 'disabled' : 'enabled'
  } catch {
    return 'unavailable'
  }
}

export function canReportVisit() {
  const allowed = visitPreference() === 'enabled'
  if (!allowed) forgetSession()
  return allowed
}

export function setVisitReporting(enabled: boolean) {
  if (!enabled) forgetSession()
  disabledInMemory = !enabled
  try {
    if (enabled) window.localStorage.removeItem(preferenceKey)
    else window.localStorage.setItem(preferenceKey, '1')
    disabledInMemory = false
    return true
  } catch {
    // 写入受限时，关闭操作仍在当前页面生效。
    return false
  }
}
