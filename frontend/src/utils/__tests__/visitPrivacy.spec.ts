import { afterEach, describe, expect, it, vi } from 'vitest'
import { canReportVisit, setVisitReporting, visitPreference } from '../visitPrivacy'

describe('匿名访问偏好', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
    setVisitReporting(true)
    localStorage.clear()
  })

  it('关闭偏好跨刷新保存，每次发送前都能看到其他页面的变更', async () => {
    localStorage.setItem('watch', 'test')
    expect(canReportVisit()).toBe(true)
    expect(setVisitReporting(false)).toBe(true)
    expect(visitPreference()).toBe('disabled')
    vi.resetModules()
    const next = await import('../visitPrivacy')
    expect(next.canReportVisit()).toBe(false)
    expect(next.setVisitReporting(true)).toBe(true)
    expect(canReportVisit()).toBe(true)
    expect(localStorage.getItem('watch')).toBe('test')
    expect(localStorage.length).toBe(1)
  })

  it.each([{ doNotTrack: '1' }, { globalPrivacyControl: true }])('浏览器偏好优先于本地开关 %o', signal => {
    vi.stubGlobal('window', { navigator: signal, localStorage })
    setVisitReporting(true)
    expect(visitPreference()).toBe('browser')
    expect(canReportVisit()).toBe(false)
  })

  it('无法读取本地偏好或缺少浏览器时跳过统计', () => {
    vi.stubGlobal('window', { navigator: {}, get localStorage() { throw new Error('unavailable') } })
    expect(visitPreference()).toBe('unavailable')
    expect(setVisitReporting(true)).toBe(false)
    expect(canReportVisit()).toBe(false)
    vi.stubGlobal('window', undefined)
    expect(canReportVisit()).toBe(false)
  })

  it('本地存储已满时，当前页面仍然可以停止上报', () => {
    vi.stubGlobal('window', { navigator: {}, localStorage: {
      setItem() { throw new Error('full') },
      getItem() { return null },
    } })
    expect(canReportVisit()).toBe(true)
    expect(setVisitReporting(false)).toBe(false)
    expect(canReportVisit()).toBe(false)
  })
})
