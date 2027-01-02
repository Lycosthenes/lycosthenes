import { createApp, nextTick } from 'vue'
import { afterEach, expect, it, vi } from 'vitest'
import AdminGamesManager from '../AdminGamesManager.vue'

const mocks = vi.hoisted(() => ({
  listGames: vi.fn(), patchGame: vi.fn(), previewEnrichGames: vi.fn(),
  createGame: vi.fn(), batchGames: vi.fn(), search: vi.fn(),
}))
vi.mock('../../../api/client', () => ({ api: { admin: mocks, searchGamesForTagging: mocks.search } }))

it('edits attached sources and locks and requires review for title-only matches', async () => {
  const game = {
    id: 5, name: '示例', type: 'steam', steam_appid: 10, bangumi_id: 20, platforms: 'PC',
    locked_fields: 'aliases',
    sources: [{ source: 'steam', external_id: '10' }, { source: 'bangumi', external_id: '20' }],
  }
  mocks.listGames.mockResolvedValue({ items: [game, { id: 6, name: '单来源', type: 'non_steam' }] })
  mocks.patchGame.mockResolvedValue({ game })
  mocks.previewEnrichGames.mockResolvedValue({
    scanned: 1, suggestions: [{game_id: 5, game_name: '示例', bangumi_id: 35, confidence: 'medium', current: { platforms: 'PC' }, proposed: { platforms: 'Switch' }}],
  })
  const root = document.createElement('div')
  const app = createApp(AdminGamesManager)
  app.mount(root)
  const settle = async () => { await Promise.resolve(); await nextTick() }
  const click = async (label: string) => {
    const button = Array.from(root.querySelectorAll('button')).find(b => b.textContent?.includes(label))
    expect(button, label).toBeDefined()
    button!.click()
    await settle()
  }
  try {
    await settle()
    await click('多来源 (1)')
    expect(root.textContent).not.toContain('单来源')
    await click('编辑')
    expect(root.querySelector<HTMLInputElement>('input[value="aliases"]')?.checked).toBe(true)
    await click('关联其他来源')
    for (const [label, value] of [['来源名称','gog'],['外部条目 ID','abc123']]) {
      const input = root.querySelector<HTMLInputElement>('input[aria-label="' + label + '"]')!
      input.value = value!
      input.dispatchEvent(new Event('input'))
    }
    await click('保存修改')
    expect(mocks.patchGame).toHaveBeenCalledWith(5, expect.objectContaining({
      locked_fields: ['aliases'], extra_sources: [{source:'gog', external_id:'abc123'}],
    }))
    await click('核对来源')
    expect(root.textContent).toContain('应用已勾选 (0)')
    expect(root.textContent).toContain('核对同名候选')
  } finally {
    app.unmount()
  }
})

const steam = { appid: 12, name: 'Steam 候选', name_en: 'Example', header_image: '/steam.jpg', genres: '冒险' }
const bangumi = { bangumi_id: 36, name: '主机候选', platforms: ['PS5', 'Switch'], genres: ['动作', '解谜'], air_date: '2025-01-01' }
const game = { id: 5, name: '原名', type: 'non_steam', platforms: 'Switch，pc', genres: '动作', parent_id: 7, sub_kind: 'event' }
const toast = vi.fn()
let manager: ReturnType<typeof createApp> | undefined
const host = document.createElement('div')
const field = (name: string) => Array.from(host.querySelectorAll('label'))
  .find(label => label.querySelector('span')?.textContent?.trim().startsWith(name))!
  .querySelector<HTMLInputElement | HTMLSelectElement>('input,select')!

async function mountManager() {
  mocks.listGames.mockResolvedValue({ items: [game, { id: 7, name: '父条目', type: 'non_steam' }] })
  manager = createApp(AdminGamesManager, { onToast: toast })
  document.body.appendChild(host)
  manager.mount(host)
  await nextTick()
  await nextTick()
}
afterEach(() => {
  manager?.unmount()
  manager = undefined
  host.remove()
})

async function click(text: string, root: Element = host) {
  const button = Array.from(root.querySelectorAll('button')).find(b => b.textContent?.trim() === text)
  expect(button, text).toBeDefined()
  button!.click()
  await nextTick()
  await nextTick()
}

async function change(input: HTMLInputElement | HTMLSelectElement, value: string) {
  input.value = value
  input.dispatchEvent(new Event(input.tagName === 'SELECT' ? 'change' : 'input'))
  await nextTick()
}

it('discards old lookups on query change and close and submits only the latest selection on create', async () => {
  let finish!: (value: unknown) => void
  let fail!: (error: Error) => void
  mocks.search
    .mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    .mockResolvedValueOnce({ bangumi: [bangumi], degraded_sources: ['Modrinth', 'Steam'] })
    .mockReturnValueOnce(new Promise((_, reject) => { fail = reject }))
  mocks.createGame.mockResolvedValue({ id: 8, name: bangumi.name })
  await mountManager()
  await click('新建游戏')
  const query = host.querySelector<HTMLInputElement>('input[aria-label="搜索 Steam / Bangumi"]')!
  await change(query, '旧词')
  await click('检索')
  const old = mocks.search.mock.calls[0]![5].signal
  await change(query, '新词')
  expect(old.aborted).toBe(true)
  await click('检索')
  finish({ steam: [steam] })
  await nextTick()
  await nextTick()
  expect(host.textContent).not.toContain(steam.name)
  expect(toast).toHaveBeenCalledWith('err', 'Steam 检索异常，结果可能不完整，请稍后重试。')
  await click('选用')
  expect(field('中文主名').value).toBe(bangumi.name)
  await change(field('父游戏'), '7')
  await change(field('子项目形态'), 'modpack')
  await change(field('Modrinth'), 'PackageID')
  await click('立即创建')
  expect(mocks.createGame).toHaveBeenCalledWith(expect.objectContaining({
    name: bangumi.name, platforms: 'PS5,Switch', genres: '动作,解谜', release_date: bangumi.air_date,
    bangumi_id: 36, parent_id: 7, sub_kind: 'modpack', modrinth_id: 'PackageID',
  }))
  await click('编辑')
  expect(host.querySelector<HTMLInputElement>('input[aria-label="搜索 Steam / Bangumi"]')!.value).toBe('原名')
  await click('检索')
  await click('取消')
  expect(mocks.search.mock.calls[2]![5].signal.aborted).toBe(true)
  fail(new Error('过期错误'))
  await nextTick()
  await nextTick()
  expect(toast).not.toHaveBeenCalledWith('err', '过期错误')
})

it('preserves filled fields when requested and submits changed tags and explicit clears on edit', async () => {
  mocks.search.mockResolvedValue({ steam: [steam], bangumi: [bangumi] })
  mocks.patchGame.mockResolvedValue({ game })
  await mountManager()
  await click('编辑')
  await click('检索')
  await click('补空')
  expect(field('中文主名').value).toBe('原名')
  expect(field('英文 / 原名').value).toBe('Example')
  expect(field('Steam AppID').value).toBe('12')
  expect(field('所属平台').value).toBe('Switch，pc')
  const platforms = host.querySelector('[role="group"][aria-label="所属平台"]')!
  await click('PC', platforms)
  expect(field('所属平台').value).toBe('Switch')
  await click('覆盖')
  expect(field('中文主名').value).toBe(steam.name)
  expect(field('所属平台').value).toBe('Switch,PC')
  await click('解谜', host.querySelector('[role="group"][aria-label="游戏类型（Genres）"]')!)
  await change(field('父游戏'), '')
  expect(field('子项目形态').disabled).toBe(true)
  await change(field('Steam AppID'), '')
  await click('保存修改')
  expect(mocks.patchGame).toHaveBeenCalledWith(5, expect.objectContaining({
    type: 'non_steam', name: steam.name, platforms: 'Switch,PC', genres: '冒险,解谜',
    clear_parent: true, clear_steam_appid: true, clear_bangumi_id: true,
  }))
})

it('keeps the existing child type as the default for batch reassignment', async () => {
  mocks.batchGames.mockResolvedValue({ affected: 1 })
  await mountManager()
  host.querySelector<HTMLInputElement>('tbody input[type="checkbox"]')!.click()
  await nextTick()
  await change(field('批量父游戏'), '7')
  expect(field('批量子项类型').value).toBe('')
  await click('设父级')
  expect(mocks.batchGames).toHaveBeenCalledWith(expect.objectContaining({ action: 'set_parent', parent_id: 7, sub_kind: '' }))
})
