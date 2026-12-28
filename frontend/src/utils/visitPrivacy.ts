const preferenceKey = 'lyco_visit_stats_disabled'
let disabledInMemory = false

export type VisitPreference = 'enabled' | 'disabled' | 'browser' | 'unavailable'

export function visitPreference(): VisitPreference {
  try {
    if (typeof window === 'undefined') return 'unavailable'
    const browser = window.navigator as Navigator & { globalPrivacyControl?: boolean }
    if (browser.doNotTrack === '1' || browser.globalPrivacyControl === true) return 'browser'
    return disabledInMemory || window.localStorage.getItem(preferenceKey) === '1' ? 'disabled' : 'enabled'
  } catch {
    return 'unavailable'
  }
}

export function canReportVisit() {
  return visitPreference() === 'enabled'
}

export function setVisitReporting(enabled: boolean) {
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
