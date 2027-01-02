import { createApp, h, nextTick } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { expect, it, vi, afterEach } from 'vitest'
import { moderation, type ReviewTask } from '../../api/moderation'
import { api, type IdentityProfile } from '../../api/client'
import { useIdentityStore } from '../../stores/appStore'
import { router as site } from '../../router'

vi.mock('../GamesGalleryView.vue', () => ({ default: { render: () => null } }))
vi.mock('../IdentifyGamesView.vue', () => ({ default: { render: () => null } }))

const profile: IdentityProfile = {
  public_user_id: 'moderator', nickname: '协作者', trust_level: 3, is_admin: false, total_segments: 1,
  reputation: 1, total_votes: 0, capabilities: ['feedback.review','feedback.assign','feedback.escalate','feedback.resolve','segment.inspect','moderation.history'],
}
const task: ReviewTask = { id: 10, session_id: 5, category: 'wrong_game', agreements: 1, message: '这个游戏名称有误',
  revision: 'version1', state: 'open', can_resolve: false, bvid: 'BV1000000000' }

function setup(me: IdentityProfile) {
  const router = createRouter({ history: createMemoryHistory(), routes: site.options.routes })
  vi.spyOn(api, 'getIdentityMe').mockResolvedValue(me)
  return router
}
function button(name: string) {
  const btn = Array.from(document.querySelectorAll('button')).find(el => el.textContent?.includes(name))
  if (!btn) throw new Error('未找到按钮 ' + name)
  return btn
}
afterEach(() => {
  document.body.replaceChildren()
  vi.restoreAllMocks()
})
it('uses capabilities rather than inferring from trust_level or site mode', async () => {
  const router = setup({ ...profile, capabilities: [], trust_level: 4 })
  await router.push('/moderation')
  expect(router.currentRoute.value.path).toBe('/identify')
})
it('requires an explicit session, renders safe actions and clears results on revocation', async () => {
  const router = setup(profile)
  const start = vi.spyOn(moderation, 'start').mockResolvedValue({ session: 'web-session', expires_at: new Date(Date.now()+1800000).toISOString() })
  const list = vi.spyOn(moderation, 'tasks').mockResolvedValue({ items: [task], more: false })
  const act = vi.spyOn(moderation, 'act').mockResolvedValue({})
  const app = createApp({ render: () => h(RouterView) })
  app.use(router)
  await router.push('/moderation')
  app.mount(document.body.appendChild(document.createElement('div')))
  try {
    await nextTick()
    expect(list).not.toHaveBeenCalled()
    button('开启管理会话').click()
    await vi.waitFor(() => expect(document.body.textContent).toContain(task.message))
    expect(start).toHaveBeenCalledOnce()
    expect(document.body.textContent).not.toMatch(/删除|强制|核验结单|锁定|批量/)
    expect(document.querySelector('a[href*="/admin"]')).toBeNull()
    list.mockResolvedValue({ items: [{ ...task, state: 'mine', can_resolve: true, revision: 'version2' }], more: false })
    button('接手处理').click()
    await vi.waitFor(() => expect(document.body.textContent).toContain('核验结单'))
    expect(act).toHaveBeenCalledWith('web-session', task, 'assign', undefined)
    button('转交站长').click()
    await nextTick()
    const input = document.querySelector('input')!
    input.value = '需要站长复核'
    input.dispatchEvent(new Event('input'))
    await nextTick()
    button('确认转交').click()
    await vi.waitFor(() => expect(act).toHaveBeenCalledWith('web-session', expect.objectContaining({ revision: 'version2' }), 'escalate', '需要站长复核'))
    useIdentityStore().identity.value = { ...profile, capabilities: [] }
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/identify'))
    expect(document.body.textContent).not.toContain(task.message)
  } finally { app.unmount() }
})
