import { createApp, h, nextTick } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { expect, it, vi } from 'vitest'
import { api } from '../../api/client'
import MyFeedbackWidget from '../MyFeedbackWidget.vue'
import NavLinks from '../NavLinks.vue'
import { useIdentityStore, useSiteStore } from '../../stores/appStore'

it('returns focus to the navigation feedback button after closing a receipt', async () => {
  vi.spyOn(api, 'listMyFeedback').mockResolvedValue({ items: [{
    id: 1, session_id: 42, category: 'wrong_game', message: '示例反馈', status: 'open',
    agree_count: 0, game_changed: false, created_at: '2026-10-01', updated_at: '2026-10-01',
  }] })
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/', component: { render: () => null } }],
  })
  await router.push('/')
  const root = document.body.appendChild(document.createElement('div'))
  const app = createApp(MyFeedbackWidget)
  app.use(router).mount(root)
  try {
    await vi.waitFor(() => expect(root.querySelector('button')).toBeTruthy())
    const trigger = root.querySelector('button')!
    trigger.focus()
    trigger.click()
    await nextTick()
    const dialog = document.querySelector('dialog[open][aria-label="我的纠错反馈回执"]')!
    expect(dialog.textContent).toContain('示例反馈')
    dialog.dispatchEvent(new Event('cancel', { cancelable: true }))
    await nextTick()
    expect(document.activeElement).toBe(trigger)
    expect(document.querySelector('dialog[open]')).toBeNull()
  } finally {
    app.unmount()
    root.remove()
  }
})

it('shares links, permissions and task count between desktop and narrow screens', async () => {
  const { siteInfo } = useSiteStore()
  const { identity } = useIdentityStore()
  const router = createRouter({
    history: createMemoryHistory(),
    routes: ['/', '/videos', '/identify', '/guestbook', '/moderation', '/admin'].map(path => ({
      path, component: { render: () => null },
    })),
  })
  await router.push('/identify')
  siteInfo.value = {
    target_up_mid: 1, target_up_name: 'Test', guestbook_mode: 'hidden', admin_enabled: true,
    stats: { games: 1, videos: 2, segments: 3, unconfirmed_count: 4 },
  }
  identity.value = {
    public_user_id: 'id', nickname: '', trust_level: 3, is_admin: false, reputation: 0, total_votes: 0, total_segments: 0,
  }
  const root = document.createElement('div')
  const app = createApp(() => [h(NavLinks), h(NavLinks, { mobile: true })])
  app.use(router).mount(root)
  function check(paths: string[], count: string) {
    const menus = root.querySelectorAll('nav')
    expect(menus).toHaveLength(2)
    for (const menu of menus) {
      expect(Array.from(menu.querySelectorAll('a'), a => a.getAttribute('href'))).toEqual(paths)
      expect(menu.querySelector('[aria-current="page"]')?.textContent).toBe('协作广场' + count)
    }
  }
  try {
    check(['/', '/videos', '/identify'], '4')
    identity.value.capabilities = ['feedback.review']
    siteInfo.value.guestbook_mode = 'readonly'
    siteInfo.value.stats.collab_task_count = 0
    await nextTick()
    check(['/', '/videos', '/identify', '/guestbook', '/moderation'], '')
    identity.value.is_admin = true
    siteInfo.value.stats.collab_task_count = 7
    await nextTick()
    check(['/', '/videos', '/identify', '/guestbook', '/moderation', '/admin'], '7')
    siteInfo.value.admin_enabled = false
    identity.value.capabilities = []
    await nextTick()
    check(['/', '/videos', '/identify', '/guestbook'], '7')
  } finally {
    app.unmount()
    siteInfo.value = null
    identity.value = null
  }
})
