import { createApp, h, nextTick, type App } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api } from '../../api/client'
import { setVisitReporting } from '../../utils/visitPrivacy'
import NavBar from '../NavBar.vue'
import SiteFooter from '../SiteFooter.vue'

const emptyPage = { render: () => null }
let app: App | undefined
let host: HTMLElement | undefined

beforeEach(() => {
  setVisitReporting(true)
  vi.spyOn(api, 'getSiteInfo').mockResolvedValue({
    target_up_mid: 1, target_up_name: '测试', pure_data_mode: true, guestbook_mode: 'open',
    stats: { videos: 1, games: 1, segments: 1 },
  })
  vi.spyOn(api, 'getIdentityMe').mockResolvedValue({
    public_user_id: '', nickname: '', trust_level: 0, reputation: 0,
    total_segments: 0, total_votes: 0, is_admin: false,
  })
  vi.spyOn(api, 'listMyFeedback').mockResolvedValue({ items: [] })
})

afterEach(() => {
  app?.unmount()
  vi.unstubAllGlobals()
  host?.remove()
  app = undefined
  host = undefined
  setVisitReporting(true)
})

async function mount() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: ['/', '/videos', '/identify', '/guestbook', '/games/:id'].map(path => ({ path, component: emptyPage })),
  })
  await router.push('/')
  host = document.body.appendChild(document.createElement('div'))
  app = createApp({ render: () => [h(NavBar), h(SiteFooter)] })
  app.use(router).mount(host)

  const trigger = host.querySelector<HTMLButtonElement>('button[aria-controls="site-faq-dialog"]')!
  const dialog = host.querySelector<HTMLDialogElement>('#site-faq-dialog')!
  return { router, trigger, dialog }
}

describe('site FAQ', () => {
  it('keeps feedback and help icon-only across navigation', async () => {
    vi.mocked(api.listMyFeedback).mockResolvedValue({ items: [{
      id: 15, session_id: 4, category: 'wrong_game', message: '测试反馈', status: 'ignored',
      agree_count: 0, game_changed: false, created_at: '2026-12-01', updated_at: '2026-12-02',
    }] })
    const { router, trigger } = await mount()
    const feedback = await vi.waitUntil(() => host!.querySelector<HTMLButtonElement>('header button[aria-label="我的反馈"]'))
    for (const path of ['/', '/videos', '/identify', '/guestbook']) {
      if (router.currentRoute.value.path !== path) await router.push(path)
      for (const button of [feedback, trigger]) {
        expect(host!.contains(button)).toBe(true)
        expect(button.textContent?.trim()).toBe('')
        expect(button.querySelector('svg')).toBeTruthy()
        expect(button.title).toContain(button.getAttribute('aria-label'))
      }
      expect(feedback.title).toContain('1 条未读')
    }
  })

  it.each([390, 1200])('opens game sessions from feedback at %i px', async width => {
    vi.stubGlobal('innerWidth', width)
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: true }))
    vi.spyOn(api, 'peekGameDetailCache').mockReturnValue(null)
    vi.spyOn(api, 'getGameDetail').mockResolvedValue({
      game: { id: 7, name: '测试', type: 'steam', color: '#000' }, children: [], sub_tags: [], appearances: [],
    })
    vi.spyOn(api, 'listMyFeedback').mockResolvedValue({ items: [{
      id: 15, session_id: 4, category: 'wrong_game', message: '测试反馈', status: 'open',
      agree_count: 0, game_changed: false, target_game_id: 7, target_game_name: '测试', created_at: '', updated_at: '',
    }] })
    const { router } = await mount()
    const trigger = await vi.waitUntil(() => host!.querySelector<HTMLButtonElement>('button[aria-label="我的反馈"]'))
    trigger.click()
    await nextTick()
    const link = Array.from(document.querySelectorAll<HTMLButtonElement>('dialog button')).find(b => b.textContent?.includes('查看《测试》'))
    link!.click()
    if (width === 390) {
      await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/games/7'))
      expect(document.querySelector('dialog[open]')).toBeNull()
    } else {
      await vi.waitFor(() => expect(document.querySelector('dialog[open] .game-modal-panel')).toBeTruthy())
      expect(router.currentRoute.value.path).toBe('/')
    }
  })

  it('opens from the navbar, keeps the privacy switch in the dialog only and handles keys locally', async () => {
    const { trigger, dialog } = await mount()
    const onPageKey = vi.fn()
    window.addEventListener('keydown', onPageKey)
    try {
      expect(dialog.open).toBe(false)
      trigger.click()
      await nextTick()
      expect(dialog.open).toBe(true)
      expect(trigger.getAttribute('aria-expanded')).toBe('true')
      expect(document.activeElement?.id).toBe('site-faq-title')

      const privacySwitch = '[role="switch"][aria-label="匿名访问统计"]'
      expect(host!.querySelectorAll(privacySwitch)).toHaveLength(1)
      const modalSwitch = dialog.querySelector<HTMLButtonElement>(privacySwitch)!
      expect(modalSwitch.getAttribute('aria-checked')).toBe('true')
      modalSwitch.click()
      await nextTick()
      expect(modalSwitch.getAttribute('aria-checked')).toBe('false')

      const key = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true })
      modalSwitch.dispatchEvent(key)
      expect(onPageKey).not.toHaveBeenCalled()
      expect(key.defaultPrevented).toBe(false)

      dialog.querySelector<HTMLButtonElement>('button[aria-label="关闭常见问题"]')!.click()
      await vi.waitFor(() => expect(trigger.getAttribute('aria-expanded')).toBe('false'))
      expect(document.activeElement).toBe(trigger)
    } finally {
      window.removeEventListener('keydown', onPageKey)
    }
  })

  it('follows an internal answer link and closes the dialog', async () => {
    const { trigger, dialog, router } = await mount()
    trigger.click()
    await nextTick()
    dialog.querySelector('details')!.open = true
    dialog.querySelector<HTMLAnchorElement>('a[href="/videos"]')!.click()
    await vi.waitFor(() => {
      expect(router.currentRoute.value.path).toBe('/videos')
      expect(dialog.open).toBe(false)
    })
  })
})
