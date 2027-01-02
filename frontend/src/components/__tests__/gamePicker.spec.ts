import { createApp, h, nextTick, ref, type App } from 'vue'
import { afterEach, expect, it, vi } from 'vitest'
import { api, type GameItem, type SteamCandidate } from '../../api/client'
import * as bridge from '../../lib/biliBridge'
import GamePickerModal from '../GamePickerModal.vue'

const parent: GameItem = { id: 7, name: '我的世界', type: 'non_steam', color: '#123456' }
const catalog = { local: [parent], parents: [parent], steam: [], bangumi: [], modrinth: [] }
const steam = (appid: number, name: string) => ({ appid, name, header_image: '/cover.jpg' })
const root = document.createElement('div')
const choose = vi.fn()
let app: App

async function mount(initialQuery = '') {
  const open = ref(true)
  document.body.appendChild(root)
  app = createApp(() => h(GamePickerModal, {
    open: open.value, initialQuery, titleHints: ['旧提示'], onSelect: choose, onClose: () => { open.value = false },
  }))
  app.mount(root)
  await nextTick()
  await nextTick()
  return open
}

function dialog() {
  return document.querySelector<HTMLDialogElement>('dialog[open]')!
}

async function click(text: string, container: Element = dialog()) {
  const button = Array.from(container.querySelectorAll('button')).find(b => b.textContent?.trim() === text)
  expect(button, text).toBeDefined()
  button!.click()
  await nextTick()
}

async function typeQuery(text: string) {
  const input = dialog().querySelector<HTMLInputElement>('input[autofocus]')!
  input.value = text
  input.dispatchEvent(new Event('input'))
  await nextTick()
}

afterEach(() => {
  app?.unmount()
  root.remove()
  localStorage.clear()
  vi.useRealTimers()
})

function candidate(name: string) {
  return Array.from(dialog().querySelectorAll('button')).find(b => b.textContent?.includes(name))!
}

it('关闭再打开后，旧的 Steam 导入不会选中游戏或重置同一条目的新请求', async () => {
  let finishOld!: (game: GameItem) => void
  let finishNew!: (game: GameItem) => void
  vi.spyOn(api, 'searchGamesForTagging').mockResolvedValue({ ...catalog, steam: [steam(32, '候选游戏')] })
  const save = vi.spyOn(api, 'ensureSteamGame')
    .mockImplementationOnce(() => new Promise(resolve => { finishOld = resolve }))
    .mockImplementationOnce(() => new Promise(resolve => { finishNew = resolve }))
  const open = await mount('候选游戏')
  candidate('候选游戏').click()
  await nextTick()
  dialog().dispatchEvent(new Event('cancel', { cancelable: true }))
  await nextTick()
  open.value = true
  await vi.waitFor(() => expect(candidate('候选游戏').disabled).toBe(false))
  candidate('候选游戏').click()
  await nextTick()
  finishOld({ ...parent, id: 78 })
  await nextTick()
  expect(choose).not.toHaveBeenCalled()
  expect(candidate('候选游戏').disabled).toBe(true)
  finishNew({ ...parent, id: 79 })
  await vi.waitFor(() => expect(choose).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ id: 79 })))
  expect(save).toHaveBeenCalledTimes(2)
})

it('跨平台导入时沿用所选平台，整合包保留父游戏关联', async () => {
  vi.spyOn(api, 'searchGamesForTagging').mockResolvedValue({
    ...catalog,
    bangumi: [{ bangumi_id: 81, name: '主机条目', platforms: ['PC'], air_date: '2021-02-03' }],
    modrinth: [{ project_id: 'test-mod', title: '测试整合包', slug: 'test-pack', downloads: 1 }],
  })
  const save = vi.spyOn(api, 'createCustomGame').mockResolvedValue(parent)
  await mount('测试')
  await click('Switch')
  await vi.waitFor(() => expect(candidate('主机条目')).toBeTruthy())
  candidate('主机条目').click()
  await nextTick()
  expect(save).toHaveBeenCalledWith(expect.objectContaining({
    bangumi_id: 81, platforms: 'Switch,PC', genres: 'Switch 游戏', release_date: '2021-02-03',
  }))
  await click('MC 子项')
  await vi.waitFor(() => expect(candidate('测试整合包')).toBeTruthy())
  candidate('测试整合包').click()
  expect(save).toHaveBeenLastCalledWith(expect.objectContaining({
    modrinth_id: 'test-mod', parent_id: 7, aliases: 'test-pack', platforms: 'PC', sub_kind: 'modpack',
  }))
})

it('重复点击手动创建只提交一次，关闭后不把旧错误带到新弹窗', async () => {
  vi.spyOn(api, 'searchGamesForTagging').mockResolvedValue(catalog)
  let fail!: (error: Error) => void
  const save = vi.spyOn(api, 'createCustomGame').mockImplementationOnce(() => new Promise((_, reject) => { fail = reject }))
  const open = await mount('待创建')
  await click('手动新建游戏、Minecraft 子项或活动')
  const submit = candidate('创建并选中')
  submit.click()
  submit.click()
  await nextTick()
  expect(submit.disabled).toBe(true)
  expect(save).toHaveBeenCalledOnce()
  open.value = false
  await nextTick()
  open.value = true
  await nextTick()
  fail(new Error('旧的创建失败'))
  await nextTick()
  await nextTick()
  expect(dialog().textContent).not.toContain('旧的创建失败')
  expect(choose).not.toHaveBeenCalled()
})

it('shows each Steam source as it arrives and deduplicates against the catalog and server', async () => {
  const local = { ...parent, steam_appid: 11, name: '本地条目' }
  let finish!: (items: SteamCandidate[]) => void
  vi.spyOn(bridge, 'isSteamBridgeAvailable').mockReturnValue(true)
  vi.spyOn(bridge, 'searchSteamViaClientBridge').mockReturnValue(new Promise(resolve => { finish = resolve }))
  vi.spyOn(api, 'searchGamesForTagging')
    .mockResolvedValueOnce({ ...catalog, local: [local] })
    .mockResolvedValueOnce({ ...catalog, steam: [steam(11, '已收录'), steam(12, '服务端结果')] })
  await mount('AppID: 9876')
  expect(dialog().textContent).toContain('服务端结果')
  expect(dialog().textContent).not.toContain('Steam AppID: 11')
  expect(dialog().textContent).toContain('Steam App #9876')
  finish([steam(12, '重复候选'), steam(13, '浏览器结果')])
  await nextTick()
  await nextTick()
  expect(dialog().textContent).toContain('浏览器结果')
  expect(dialog().textContent).not.toContain('重复候选')
})

it('cancels stale searches before the debounce delay and ignores late bridge responses after switching platforms', async () => {
  vi.useFakeTimers()
  let finish!: (items: SteamCandidate[]) => void
  vi.spyOn(bridge, 'isSteamBridgeAvailable').mockReturnValue(true)
  const client = vi.spyOn(bridge, 'searchSteamViaClientBridge').mockReturnValue(new Promise(resolve => { finish = resolve }))
  const search = vi.spyOn(api, 'searchGamesForTagging')
    .mockResolvedValueOnce(catalog)
    .mockResolvedValueOnce({ ...catalog, steam: [steam(11, '旧候选')] })
    .mockResolvedValueOnce({ ...catalog, bangumi: [{ bangumi_id: 10, name: '平台结果' }] })
  await mount('旧关键词')
  expect(dialog().textContent).toContain('旧候选')
  await typeQuery('新关键词')
  expect(search.mock.calls[1]![5]?.signal?.aborted).toBe(true)
  expect(dialog().textContent).not.toContain('旧候选')
  await typeQuery('我的世界')
  expect(dialog().textContent).toContain('我的世界')
  await vi.advanceTimersByTimeAsync(219)
  expect(search).toHaveBeenCalledTimes(2)
  await click('Switch')
  finish([steam(15, '已过期的结果')])
  await vi.advanceTimersByTimeAsync(250)
  expect(search).toHaveBeenCalledTimes(3)
  expect(search.mock.calls[2]!.slice(0, 5)).toEqual(['我的世界', false, undefined, 'Switch', true])
  expect(client).toHaveBeenCalledTimes(1)
  expect(dialog().textContent).toContain('平台结果')
  expect(dialog().textContent).not.toContain('已过期的结果')
})

it('retries a partial result and cancels title matching and pending input when closed', async () => {
  vi.useFakeTimers()
  let finish!: (value: typeof catalog) => void
  const search = vi.spyOn(api, 'searchGamesForTagging')
    .mockResolvedValueOnce(catalog)
    .mockResolvedValueOnce({ ...catalog, degraded_sources: ['Steam'] })
    .mockResolvedValueOnce({ ...catalog, steam: [steam(31, '重试成功')] })
    .mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    .mockResolvedValue(catalog)
  const open = await mount()
  await typeQuery('测试')
  await vi.advanceTimersByTimeAsync(220)
  expect(dialog().textContent).toContain('Steam 检索异常')
  expect(dialog().textContent).not.toContain('直接创建')
  await click('重试')
  await vi.advanceTimersByTimeAsync(0)
  expect(dialog().textContent).toContain('重试成功')
  await typeQuery('取消检索')
  await click('旧提示')
  dialog().dispatchEvent(new Event('cancel', { cancelable: true }))
  await nextTick()
  expect(open.value).toBe(false)
  expect(search.mock.calls[3]![5]?.signal?.aborted).toBe(true)
  open.value = true
  await nextTick()
  finish({ ...catalog, local: [{ ...parent, name: '旧提示' }] })
  await vi.advanceTimersByTimeAsync(500)
  expect(search).toHaveBeenCalledTimes(5)
  expect(choose).not.toHaveBeenCalled()
  expect(dialog().querySelector<HTMLInputElement>('input[autofocus]')?.value).toBe('')
})

it('keeps the Minecraft parent, subkind and platform selections when creating a child', async () => {
  vi.spyOn(api, 'searchGamesForTagging').mockResolvedValue(catalog)
  const create = vi.spyOn(api, 'createCustomGame').mockRejectedValue(new Error('测试回执'))
  await mount('新子项')
  await click('+ 新建 MC 子项')
  const [parentField, kind] = dialog().querySelectorAll('select')
  expect(parentField!.value).toBe('7')
  expect(kind!.value).toBe('modpack')
  kind!.value = 'mod'
  kind!.dispatchEvent(new Event('change'))
  const platforms = dialog().querySelector('[role=group][aria-label^="所属主机"]')!
  expect(platforms.querySelector('[aria-pressed=true]')?.textContent?.trim()).toBe('PC')
  await click('Switch', platforms)
  await click('创建并选中')
  expect(create).toHaveBeenCalledWith(expect.objectContaining({ name: '新子项', platforms: 'PC,Switch', parent_id: 7, sub_kind: 'mod' }))
  expect(dialog().textContent).toContain('测试回执')
  expect(choose).not.toHaveBeenCalled()
})

it('空关键词只加载完整目录，重复选择同一平台保持选中且不重复检索', async () => {
  const search = vi.spyOn(api, 'searchGamesForTagging').mockResolvedValue(catalog)
  await mount('   ')
  expect(search).toHaveBeenCalledTimes(1)
  expect(search.mock.calls[0]![5]?.fullCatalog).toBe(true)
  await click('Steam')
  expect(search).toHaveBeenCalledTimes(1)
  await click('Switch')
  await click('Switch')
  expect(search).toHaveBeenCalledTimes(2)
  expect(search.mock.calls[1]!.slice(0, 5)).toEqual(['', false, undefined, 'Switch', true])
  expect(dialog().querySelector('[aria-label="平台库"] [aria-pressed=true]')?.textContent?.trim()).toBe('Switch')
  expect(dialog().textContent).not.toContain('直接创建')
})

it('取消活动子项再手动创建时，只沿用当前平台和搜索词', async () => {
  const league = { ...parent, id: 8, name: '英雄联盟', genres: '竞技', platforms: 'PC,手游' }
  vi.spyOn(api, 'searchGamesForTagging').mockResolvedValue({ ...catalog, local: [league], parents: [league, parent] })
  const create = vi.spyOn(api, 'createCustomGame').mockResolvedValue(league)
  await mount()
  await click('+ 子项')
  expect(choose).not.toHaveBeenCalled()
  expect(Array.from(dialog().querySelectorAll('select'), field => field.value)).toEqual(['8', 'event'])
  const field = (label: string) => dialog().querySelector<HTMLInputElement>(`input[aria-label="${label}"]`)!
  expect(field('类型标签').value).toBe('竞技')
  expect(candidate('创建并选中').disabled).toBe(true)
  field('常见俗称别名').value = '旧别名'
  field('常见俗称别名').dispatchEvent(new Event('input'))
  await click('取消')
  await click('Switch')
  await typeQuery('  独立条目  ')
  await click('手动新建游戏、Minecraft 子项或活动')
  expect(dialog().querySelectorAll('select')).toHaveLength(1)
  expect(dialog().querySelector('select')?.value).toBe('')
  expect(field('标准名称').value).toBe('独立条目')
  expect(field('常见俗称别名').value).toBe('')
  expect(field('类型标签').value).toBe('')
  await click('创建并选中')
  expect(create).toHaveBeenCalledExactlyOnceWith({
    name: '独立条目', aliases: '', genres: 'Switch 游戏', platforms: 'Switch', parent_id: undefined, sub_kind: undefined,
  })
})

it('外部检索先返回时，完整目录补齐后保留额外候选并按 ID 去重', async () => {
  let finish!: (value: typeof catalog) => void
  const extra = { ...parent, id: 9, name: '世界新条目', steam_appid: 88 }
  vi.spyOn(api, 'searchGamesForTagging')
    .mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    .mockResolvedValueOnce({ ...catalog, local: [extra, parent], steam: [steam(88, '已入库')] })
  await mount('世界')
  expect(dialog().querySelector('button[aria-label="选择世界新条目"]')).toBeTruthy()
  finish(catalog)
  await nextTick()
  await nextTick()
  expect(dialog().querySelectorAll('button[aria-label="选择我的世界"]')).toHaveLength(1)
  expect(dialog().textContent).not.toContain('已入库')
  const button = dialog().querySelector<HTMLButtonElement>('button[aria-label="选择世界新条目"]')
  expect(button).toBeTruthy()
  button!.click()
  expect(choose).toHaveBeenCalledExactlyOnceWith(extra)
})

it('本地结果优先精确匹配，同分按本机最近、服务端最近和目录顺序排列', async () => {
  const local = ['游戏甲', '游戏乙', '游戏丙', '游戏丁', '游戏', '游戏戊', '游戏己'].map((name, id) => ({ ...parent, id: id + 1, name }))
  localStorage.setItem('biliup_recent_games_v1', JSON.stringify([{ id: 3 }, { id: 2 }]))
  vi.spyOn(api, 'searchGamesForTagging').mockResolvedValue({ ...catalog, local, recent_ids: [2, 4, 3, 5, 6] })
  await mount('游戏')
  const recent = Array.from(dialog().querySelectorAll('button[title^="一键选中"]'), el => el.textContent?.trim())
  expect(recent).toEqual(['游戏丙', '游戏乙', '游戏丁', '游戏', '游戏戊'])
  const choices = dialog().querySelectorAll('button[aria-label^="选择"]')
  expect(Array.from(choices, button => button.getAttribute('aria-label'))).toEqual([
    '选择游戏', '选择游戏丙', '选择游戏乙', '选择游戏丁', '选择游戏戊', '选择游戏甲', '选择游戏己',
  ])
  await click('游戏丙')
  expect(choose).toHaveBeenCalledExactlyOnceWith(local[2])
})

it('完整检索无结果时可以一键创建 Minecraft 整合包并关联本体', async () => {
  vi.spyOn(api, 'searchGamesForTagging').mockResolvedValue(catalog)
  const create = vi.spyOn(api, 'createCustomGame').mockResolvedValue(parent)
  await mount('  未收录整合包  ')
  await vi.waitFor(() => expect(candidate('作为 Minecraft 整合包创建')).toBeDefined())
  await click('作为 Minecraft 整合包创建')
  expect(create).toHaveBeenCalledExactlyOnceWith({
    name: '未收录整合包', genres: 'Minecraft 整合包', platforms: 'PC', parent_id: 7, sub_kind: 'modpack', color: '#22c55e',
  })
})

it('切换检索词时立即清除上次检索补充的本地游戏，保留完整目录', async () => {
  vi.useFakeTimers()
  const extra = { ...parent, id: 9, name: '世界新条目' }
  vi.spyOn(api, 'searchGamesForTagging')
    .mockResolvedValueOnce(catalog)
    .mockResolvedValueOnce({ ...catalog, local: [extra] })
  await mount('世界')
  expect(dialog().textContent).toContain(extra.name)
  await typeQuery('世')
  expect(dialog().textContent).not.toContain(extra.name)
  expect(dialog().textContent).toContain(parent.name)
})

it('更换父游戏时重置子项表单，检索刷新不覆盖正在填写的内容', async () => {
  vi.useFakeTimers()
  const league = { ...parent, id: 8, name: '英雄联盟', genres: '竞技', platforms: 'PC,手游' }
  vi.spyOn(api, 'searchGamesForTagging').mockResolvedValue({ ...catalog, local: [league], parents: [league, parent] })
  await mount()
  await click('+ 子项')
  const name = dialog().querySelector<HTMLInputElement>('input[aria-label="标准名称"]')!
  name.value = '正在编辑'
  name.dispatchEvent(new Event('input'))
  await typeQuery('新搜索词')
  await vi.advanceTimersByTimeAsync(220)
  expect(name.value).toBe('正在编辑')
  await click('+ 新建 MC 子项')
  expect(name.value).toBe('新搜索词')
  expect(Array.from(dialog().querySelectorAll('select'), field => field.value)).toEqual(['7', 'modpack'])
  expect(dialog().querySelector<HTMLInputElement>('input[aria-label="类型标签"]')?.value).toBe('')
  expect(choose).not.toHaveBeenCalled()
})
