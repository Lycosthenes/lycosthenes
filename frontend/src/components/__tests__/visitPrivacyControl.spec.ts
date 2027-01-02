import { createApp, h, nextTick, type App } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { canReportVisit, setVisitReporting } from '../../utils/visitPrivacy'
import VisitPrivacyControl from '../VisitPrivacyControl.vue'

let app: App | undefined
let host: HTMLDivElement | undefined

function mountControls() {
  host = document.body.appendChild(document.createElement('div'))
  app = createApp({ render: () => h('main', [h(VisitPrivacyControl), h(VisitPrivacyControl)]) })
  app.mount(host)
  return Array.from(host.querySelectorAll<HTMLButtonElement>('[role="switch"]'))
}

beforeEach(() => {
  setVisitReporting(true)
})

afterEach(() => {
  vi.unstubAllGlobals()
  app?.unmount()
  app = undefined
  host?.remove()
  host = undefined
  vi.restoreAllMocks()
  setVisitReporting(true)
})

describe('VisitPrivacyControl', () => {
  it('shows only the switch label and state and keeps both switches in sync', async () => {
    const switches = mountControls()
    expect(switches.map(button => button.getAttribute('aria-checked'))).toEqual(['true', 'true'])
    for (const button of switches) {
      expect(button.hasAttribute('aria-describedby')).toBe(false)
      expect(button.parentElement?.textContent?.trim()).toBe('匿名访问统计 · 已开启')
    }

    switches[0].click()
    await nextTick()
    expect(switches.map(button => button.getAttribute('aria-checked'))).toEqual(['false', 'false'])
    expect(canReportVisit()).toBe(false)

    switches[1].click()
    await nextTick()
    expect(switches.map(button => button.getAttribute('aria-checked'))).toEqual(['true', 'true'])
    expect(canReportVisit()).toBe(true)
  })

  it('rechecks the preference on storage changes and restored pages', async () => {
    const switches = mountControls()

    setVisitReporting(false)
    window.dispatchEvent(new Event('storage'))
    await nextTick()
    expect(switches.map(button => button.getAttribute('aria-checked'))).toEqual(['false', 'false'])

    setVisitReporting(true)
    window.dispatchEvent(new Event('pageshow'))
    await nextTick()
    expect(switches.map(button => button.getAttribute('aria-checked'))).toEqual(['true', 'true'])
  })

  it('disables both switches when the browser signal disallows tracking', async () => {
    vi.spyOn(window.navigator, 'doNotTrack', 'get').mockReturnValue('1')
    const switches = mountControls()
    await nextTick()
    expect(switches.map(button => button.disabled)).toEqual([true, true])
    expect(switches.map(button => button.getAttribute('aria-checked'))).toEqual(['false', 'false'])
    expect(switches.every(button => button.textContent?.includes('浏览器已禁止'))).toBe(true)
  })

  it('applies an in-memory opt-out and displays a warning if storage cannot save it', async () => {
    const switches = mountControls()
    vi.stubGlobal('window', {
      navigator: {},
      localStorage: {
        getItem: () => null,
        setItem: () => { throw new Error('Storage is full') },
      },
    })
    switches[0].click()
    await nextTick()
    expect(switches.map(button => button.getAttribute('aria-checked'))).toEqual(['false', 'false'])
    expect(canReportVisit()).toBe(false)
    expect(host?.querySelector('[role="status"]')?.textContent).toContain('偏好保存失败')

    vi.unstubAllGlobals()
    switches[1].click()
    await nextTick()
    expect(canReportVisit()).toBe(true)
    expect(host?.querySelector('[role="status"]')).toBeNull()
  })
})
