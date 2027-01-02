import { IDBFactory } from 'fake-indexeddb'
import { beforeEach, afterEach, expect, it, vi } from 'vitest'
import { createApp, nextTick } from 'vue'
import { request } from '../../api/http'
import LocalIdentityPanel from '../../components/LocalIdentityPanel.vue'
import { identityBackup } from '../identityBackup'
import { PRIVATE_ID_KEY, chooseIdentity, currentPrivateID, createIdentity, identityForRequest, identityStatus, refreshIdentity } from '../identity'

beforeEach(async () => {
  vi.stubGlobal('indexedDB', new IDBFactory())
  localStorage.clear()
  await refreshIdentity()
})
afterEach(() => {
  delete window.__BILI_CLIP_BRIDGE__
  vi.unstubAllGlobals()
})

it.each([8, 15, 16, 40])('keeps a %i-character legacy key and restores a missing primary copy', async n => {
  const id = 'a'.repeat(n)
  localStorage.setItem(PRIVATE_ID_KEY,id)
  expect(await refreshIdentity()).toBe(id)
  expect(await identityBackup()).toBe(id)
  localStorage.removeItem(PRIVATE_ID_KEY)
  expect(await identityForRequest()).toBe(id)
  expect(currentPrivateID()).toBe(id)
})

it('creates once for concurrent requests, never while browsing or after cancellation', async () => {
  const confirm = vi.fn(() => false)
  vi.stubGlobal('confirm',confirm)
  expect(await identityForRequest()).toBe('')
  expect(confirm).not.toHaveBeenCalled()
  await expect(identityForRequest(true)).rejects.toThrow('已取消')
  expect(currentPrivateID()).toBe('')
  confirm.mockReturnValue(true)
  const ids = await Promise.all(Array.from({length:5}, () => identityForRequest(true)))
  expect(new Set(ids).size).toBe(1)
  expect(confirm).toHaveBeenCalledTimes(2)
  expect(await identityBackup()).toBe(ids[0])
})

it('does not issue a replacement on storage failure or malformed persisted value', async () => {
  const confirm = vi.fn(() => true)
  vi.stubGlobal('confirm',confirm)
  vi.stubGlobal('indexedDB', {open: () => { throw new Error('blocked') }})
  await expect(identityForRequest(true)).rejects.toThrow('无法确认')
  expect(currentPrivateID()).toBe('')
  localStorage.setItem(PRIVATE_ID_KEY, 'invalid')
  await expect(identityForRequest(true)).rejects.toThrow('异常')
  expect(localStorage.getItem(PRIVATE_ID_KEY)).toBe('invalid')
  expect(confirm).not.toHaveBeenCalled()
})

it('stops a write when the backup conflicts, resolves only by choice, and rejects stale tabs', async () => {
  const old = await createIdentity()
  localStorage.setItem(PRIVATE_ID_KEY,'other-id')
  const fetcher = vi.fn()
  vi.stubGlobal('fetch',fetcher)
  await expect(request('/api/v1/guestbook',{method:'POST'})).rejects.toThrow('请选择')
  expect(fetcher).not.toHaveBeenCalled()
  expect(await identityBackup()).toBe(old)
  expect(currentPrivateID()).toBe('other-id')
  await expect(chooseIdentity('import',old,'stale-id')).rejects.toThrow('其他页面')
  await chooseIdentity('backup','other-id')
  expect(currentPrivateID()).toBe(old)
  expect(identityStatus.conflict).toBe(false)
  localStorage.setItem(PRIVATE_ID_KEY,'other-id')
  await chooseIdentity('local','other-id')
  expect(await identityBackup()).toBe('other-id')
})

it('restores a linked script, syncs explicit switches, and leaves conflicts for the user', async () => {
  let script = 'restored'
  const linkIdentity = vi.fn(async (id?:string) => {
    if (id) script = id
    return {state:'linked' as const,privateUserId:script}
  })
  window.__BILI_CLIP_BRIDGE__ = {
    version:'test', biliGetJson:vi.fn(), linkIdentity,
    readIdentity:async () => ({state:'linked',privateUserId:script}),
  }
  expect(await refreshIdentity()).toBe(script)
  expect(await identityBackup()).toBe(script)
  expect(linkIdentity).not.toHaveBeenCalled()
  await chooseIdentity('import',script,'my-new-id')
  expect(script).toBe('my-new-id')
  script = 'different'
  await expect(identityForRequest(true)).rejects.toThrow('同步方向')
  expect(currentPrivateID()).toBe('my-new-id')
  expect(script).toBe('different')
  await chooseIdentity('script','my-new-id')
  expect(await identityBackup()).toBe(script)
})

it('does not auto-create against an unlinked or unreadable script', async () => {
  const readIdentity = vi.fn().mockResolvedValue({state:'available'})
  window.__BILI_CLIP_BRIDGE__ = {version:'test',biliGetJson:vi.fn(),readIdentity}
  await expect(identityForRequest(true)).rejects.toThrow('有脚本身份')
  readIdentity.mockRejectedValue(new Error())
  await expect(identityForRequest(true)).rejects.toThrow('无法确认')
  expect(currentPrivateID()).toBe('')
})

it('a stale nickname dialog cannot overwrite a new identity or sync its old key', async () => {
  const old = await createIdentity()
  const root = document.createElement('div')
  const app = createApp(LocalIdentityPanel)
  app.mount(root)
  try {
    await refreshIdentity()
    await chooseIdentity('import',old,'switched')
    await nextTick()
    const button = Array.from(root.querySelectorAll('button')).find(b => b.textContent === '保存昵称')
    button!.click()
    await vi.waitFor(() => expect(root.textContent).toContain('其他页面变更'))
    expect(currentPrivateID()).toBe('switched')
    expect(await identityBackup()).toBe('switched')
  } finally { app.unmount() }
})

it('waits for a late authorized bridge before the first contribution', async () => {
  const confirm = vi.fn(() => true)
  vi.stubGlobal('confirm', confirm)
  const pending = identityForRequest(true)
  await new Promise(r => setTimeout(r, 50))
  window.__BILI_CLIP_BRIDGE__ = {
    version:'1.5.0', biliGetJson:vi.fn(),
    readIdentity:async () => ({state:'linked',privateUserId:'late-authorized'}),
  }
  window.dispatchEvent(new CustomEvent('biliup:bridge-ready'))
  expect(await pending).toBe('late-authorized')
  expect(await identityBackup()).toBe('late-authorized')
  expect(confirm).not.toHaveBeenCalled()
})

it('does not lose a local key when the browser denies indexedDB, and allows explicit repair', async () => {
  localStorage.setItem(PRIVATE_ID_KEY,'existing')
  vi.stubGlobal('indexedDB',{open(){throw new Error('denied')}})
  expect(await identityForRequest(true)).toBe('existing')
  expect(identityStatus.backup).toBe(false)
  expect(identityStatus.warning).toContain('不可用')
  localStorage.setItem(PRIVATE_ID_KEY,'bad')
  await chooseIdentity('import','','repaired')
  expect(currentPrivateID()).toBe('repaired')
})

it('refuses to replace a backup if another tab already wrote it', async () => {
  await identityBackup({ expected:'', next:'first-key' })
  await expect(identityBackup({ expected:'', next:'stale-key' })).rejects.toThrow()
  expect(await identityBackup()).toBe('first-key')
})

it('preserves both copies and reports a conflict when the user declines a script switch', async () => {
  const before = 'already-linked'
  const linkIdentity = vi.fn().mockRejectedValue(new Error('cancelled'))
  window.__BILI_CLIP_BRIDGE__ = {
    version:'1.5.0', biliGetJson:vi.fn(), linkIdentity,
    readIdentity:async () => ({state:'linked',privateUserId:before}),
  }
  await refreshIdentity()
  await chooseIdentity('import', before, 'replacement')
  expect(currentPrivateID()).toBe('replacement')
  expect(await identityBackup()).toBe('replacement')
  expect(identityStatus.script).toBe('conflict')
  await expect(identityForRequest(true)).rejects.toThrow('同步方向')
})
