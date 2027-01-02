import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { computed, createApp, effectScope, h, nextTick, reactive, type App } from 'vue'
import type { GameAppearance, GameItem, VideoJumpSource } from '../../../api/client'
import GameDetailContent from '../../../components/games/GameDetailContent.vue'
import MobileGameSessions from '../../../components/games/MobileGameSessions.vue'
import { useSiteStore } from '../../../stores/appStore'
import {
  applyUserscriptExactProgress,
  clearAllWatchHistory,
  getGameWatchRecord,
} from '../../../utils/watchHistory'
import { groupGameSessions, makeSourceHref, orderSources, workbenchRouteForNode } from '../gameTimeline'
import { useGamePlayback } from '../useGamePlayback'
import { useTimelineFilters } from '../useTimelineFilters'

vi.mock('../../../api/client', () => ({ api: {}, notifyFeedbackSubmitted: vi.fn() }))

const game: GameItem = { id: 7, type: 'steam', name: 'Test', color: '#000' }
function source(bvid: string, variant: 'official' | 'danmaku' | 'clean'): VideoJumpSource {
  return {
    bvid, variant, source_type: variant === 'official' ? 'official' : 'third_party',
    owner_name: bvid, video_title: '', offset_sec: 0, cid: 10, page: 2,
    part_title: '', local_start: 25, clipped_head: false,
    jump_url: 'https://www.bilibili.com/video/' + bvid + '/?p=2&t=25',
  }
}

function appearance(id: number, overrides: Partial<GameAppearance> = {}): GameAppearance {
  return {
    session_id: id, segment_uuid: 'seg' + id, stream_date: '2025-02-10',
    session_title: 'Archive', has_official: true, has_third_party: true,
    game_id: game.id, game_name: game.name, start_time: id * 100, end_time: id * 100 + 60,
    note: '', score: 2, locked: false, primary_bvid: 'BV1',
    sources: [source('BV2', 'clean'), source('BV1', 'official'), source('BV3', 'danmaku')],
    ...overrides,
  }
}

const post = vi.fn()
beforeEach(() => {
  vi.stubGlobal('fetch', post.mockResolvedValue({ ok: true }))
})

let mounted: App | undefined
let scope: ReturnType<typeof effectScope> | undefined
afterEach(() => {
  vi.unstubAllGlobals()
  mounted?.unmount()
  useSiteStore().siteInfo.value = null
  mounted = undefined
  scope?.stop()
  scope = undefined
  clearAllWatchHistory()
})

function timeline(appearances: GameAppearance[]) {
  scope = effectScope()
  return scope.run(() => {
    const props = reactive({ game: { ...game }, appearances })
    const nodes = computed(() => groupGameSessions(props.appearances))
    const playback = useGamePlayback(props, nodes)
    const list = useTimelineFilters(() => props.game.id, nodes, playback.watchedNodeKeys, playback.lastWatchedNode)
    return { props, nodes, playback, list }
  })!
}

describe('game session timeline', () => {
  it('keeps supplied jump links unless an explicit progress override is requested', () => {
    const src = { ...source('BVoff', 'official'), jump_url: 'https://www.bilibili.com/video/BVoff/?p=2&t=25&from=test' }
    expect(makeSourceHref(src)).toBe(src.jump_url)
    expect(makeSourceHref(src, { overrideStartSec: 100 })).toBe('https://www.bilibili.com/video/BVoff/?p=2&t=100')
  })

  it('shows only the public remark on each playback link while keeping original credits and jump targets', async () => {
    const { siteInfo } = useSiteStore()
    const sources = [
      { ...source('BVoff', 'official'), owner_name: '主播', owner_mid: 10 },
      { ...source('BVclean', 'clean'), owner_name: '录播原名', owner_mid: 20 },
      { ...source('BVchat', 'danmaku'), owner_name: '同名未配置', owner_mid: 30 },
    ]
    const host = document.createElement('div')
    mounted = createApp(GameDetailContent, {
      game, loading: false, children: [], subTags: [],
      appearances: [appearance(1, { sources }), appearance(2, { sources }), appearance(2, { sources, segment_uuid: 'late' })],
    })
    mounted.component('RouterLink', { render: () => h('span') })
    mounted.mount(host)
    const links = () => Array.from(host.querySelectorAll<HTMLAnchorElement>('article a[href*="/video/"]'))
    const names = () => links().map(link => link.querySelector('span')?.textContent)
    const hrefs = links().map(link => link.href)
    const originals = Array(3).fill(['主播', '录播原名', '同名未配置']).flat()
    expect(names()).toEqual(originals)
    siteInfo.value = {
      target_up_mid: 10, target_up_name: '主播', official_remark: ' 官方 ',
      backup_sources: [{ id: 'old', mid: 20, name: '同名未配置', short_name: '简称', remark: ' 旧档 ', archived: true }],
      stats: { videos: 3, games: 1, segments: 3 },
    }
    await nextTick()
    expect(names()).toEqual(Array(3).fill(['官方', '旧档', '同名未配置']).flat())
    expect(links()[1].title).toContain('录播原名 · 旧档 · 纯净版 · BVclean P2')
    expect(links().map(link => link.href)).toEqual(hrefs)
    expect(host.querySelector('a[href="https://space.bilibili.com/20"]')?.textContent).toBe('录播原名')
    siteInfo.value.official_remark = ''
    siteInfo.value.backup_sources![0].remark = '  '
    await nextTick()
    expect(names()).toEqual(originals)
  })

  it('groups missing session ids by date and numbers sessions before display sorting', () => {
    const rows = [
      appearance(2),
      appearance(1, { segment_uuid: 'late', start_time: 500, end_time: 499 }),
      appearance(1),
      appearance(0, { stream_date: '2024-05-03' }),
      appearance(0, { stream_date: '2024-05-03', segment_uuid: 'archive' }),
    ]
    const { nodes, list } = timeline(rows)
    expect(nodes.value.map((n) => n.key)).toEqual(['d:2024-05-03', 's:1', 's:2'])
    expect(nodes.value[1].segments.map((s) => s.segment_uuid)).toEqual(['seg1', 'late'])
    expect(nodes.value[1].totalDuration).toBe(60)
    expect(list.visibleNodes.value.map((n) => n.epNo)).toEqual([3, 2, 1])
    list.setSort('duration')
    expect(list.visibleNodes.value.map((n) => n.epNo)).toEqual([1, 3, 2])
    expect(list.shouldShowYearDivider(0)).toBe(false)
    expect(rows[0].session_id).toBe(2)
  })

  it('filters by child kind and requires the selected tag on the same segment', () => {
    const { list } = timeline([
      appearance(1, { sub_tag: '联机' }),
      appearance(1, { game_id: 8, sub_kind: 'mod', segment_uuid: 'mod1' }),
      appearance(2, { game_id: 9, sub_kind: 'mod', sub_tag: '联机' }),
      appearance(3, { game_id: 10, sub_kind: 'modpack' }),
    ])
    list.updateFilters({ child: 'kind:mod' })
    expect(list.visibleNodes.value.map((n) => n.epNo)).toEqual([2, 1])
    list.updateFilters({ subTag: '联机' })
    expect(list.visibleNodes.value.map((n) => n.epNo)).toEqual([2])
  })

  it('keeps all kind controls available while narrowing the child choices', async () => {
    const host = document.createElement('div')
    const children = ['modpack', 'mod', 'minigame', 'event'].map((kind, i) => ({
      id: 8 + i, name: '子项' + i, sub_kind: kind, color: '#000',
      segment_count: 1, session_count: 1, total_duration_sec: 60,
    }))
    mounted = createApp(GameDetailContent, {
      game, loading: false, children, subTags: [],
      appearances: children.map(ch => appearance(ch.id, { game_id: ch.id, game_name: ch.name, sub_kind: ch.sub_kind })),
    })
    mounted.component('RouterLink', { render: () => h('span') })
    mounted.mount(host)
    const findButton = (label: string) => Array.from(host.querySelectorAll('button')).find(b => b.textContent?.trim() === label)
    for (const [i, label] of ['整合包', '模组', '小游戏', '大型活动'].entries()) {
      findButton(label + ' · 1 项')!.click()
      await nextTick()
      expect(host.querySelectorAll('article')).toHaveLength(1)
      expect(findButton('子项' + i + ' (1)')).toBeDefined()
      expect(findButton('子项' + ((i + 1) % 4) + ' (1)')).toBeUndefined()
    }
    findButton('全部')!.click()
    await nextTick()
    expect(host.querySelectorAll('article')).toHaveLength(4)
  })

  it('reveals an offscreen filtered episode and resets filters when changing games', async () => {
    const rows = Array.from({ length: 85 }, (_, i) => appearance(i + 1))
    rows[0].note = 'Boss'
    rows[0].game_id = 8
    rows[0].sub_tag = 'speedrun'
    const { list, props } = timeline(rows)
    expect(list.visibleNodes.value).toHaveLength(40)
    list.loadMore()
    expect(list.remainingCount.value).toBe(5)
    list.updateFilters({ child: 8, subTag: 'speedrun', keyword: ' BOSS ' })
    expect(list.visibleNodes.value.map((n) => n.epNo)).toEqual([1])
    list.revealNode('s:2')
    expect(list.visibleNodes.value[83].epNo).toBe(2)
    expect(list.filters.value.keyword).toBe('')
    list.setSort('asc')
    list.updateFilters({ child: 'base' })
    expect(list.visibleNodes.value[0].epNo).toBe(2)
    props.game.id = 8
    await nextTick()
    expect(list.filters.value.child).toBe('all')
    expect(list.visibleNodes.value).toHaveLength(40)
    expect(list.sortBy.value).toBe('asc')
  })

  it('resumes the previous source and exact page while using the default order for the next segment', () => {
    const current = appearance(1)
    const { playback } = timeline([current, appearance(1, { segment_uuid: 'later', start_time: 500 }), appearance(2)])
    playback.onPlaySource(current, current.sources[0])
    expect(orderSources(current.sources).map((src) => src.bvid)).toEqual(['BV1', 'BV2', 'BV3'])
    expect(current.sources[0].bvid).toBe('BV2')
    expect(playback.nextEpisodeTarget.value).toMatchObject({
      epNo: 1, appearance: { segment_uuid: 'later' }, source: { bvid: 'BV1' },
    })
    applyUserscriptExactProgress({ bvid: 'BV2', page: 3, sec: 78, pct: 36 })
    expect(playback.resumeHref.value).toContain('BV2/?p=3&t=78')
    expect(playback.mobileNativeResumeHref.value).not.toContain('t=')
  })

  it('keeps the last watched episode visible and restores the full history after undo', () => {
    const rows = [appearance(1), appearance(2), appearance(3)]
    const { playback, nodes, list } = timeline(rows)
    playback.onPlaySource(rows[2], rows[2].sources[0])
    expect(playback.nextEpisodeTarget.value?.epNo).toBe(1)
    playback.onMarkEarlierWatched(nodes.value[2])
    list.updateFilters({ onlyUnwatched: true })
    expect(list.visibleNodes.value.map((n) => n.epNo)).toEqual([3])
    expect(playback.watchedSessionsCount.value).toBe(3)
    playback.applyUndoMarkEarlier()
    expect(playback.watchedSessionsCount.value).toBe(0)
    expect(playback.lastWatchedNode.value?.epNo).toBe(3)
    expect(list.visibleNodes.value).toHaveLength(3)
  })

  it('links to the open feedback on a later draft at its reported end time', () => {
    const draft = appearance(1, {
      start_time: 200, end_time: 501.9, segment_uuid: 'ai-draft-abc', primary_bvid: 'BV7',
      feedbacks: [{
        id: 17, session_id: 1, category: 'wrong_end', status: 'open', message: '', nickname: '',
        agree_count: 0, created_at: '', updated_at: '',
      }],
    })
    const [node] = groupGameSessions([appearance(1), draft])
    expect(workbenchRouteForNode(node)).toEqual({ path: '/workbench/BV7', query: { draft: 'abc', fb: '17', t: '501' } })
  })

  it.each(['page', 'modal'])('toggles time order with one button and keeps duration sorting in %s', async (mode) => {
    const host = document.createElement('div')
    mounted = createApp(mode === 'page' ? MobileGameSessions : GameDetailContent, {
      game, loading: false, children: [], subTags: [],
      appearances: [appearance(1), appearance(2, { end_time: 900 }), appearance(3)],
    })
    mounted.component('RouterLink', { render: () => h('span') })
    mounted.mount(host)
    expect(host.textContent).not.toContain('详情页')
    expect(!!host.querySelector('.game-modal-panel')).toBe(mode === 'modal')
    expect(!!host.querySelector('.mobile-sessions')).toBe(mode === 'page')
    expect(host.querySelector('[aria-label="片源偏好"], [aria-label="场次时间线视图切换"], .heatmap-stage')).toBeNull()
    expect(host.querySelector('article a')?.getAttribute('href')).toContain('/BV1/')
    const sort = host.querySelector('[aria-label="场次排序"]')!
    const buttons = sort.querySelectorAll('button')
    expect(buttons).toHaveLength(2)
    const [time, duration] = buttons
    const activeLabel = () => sort.querySelector('[aria-pressed="true"]')?.textContent
    const order = () => Array.from(host.querySelectorAll<HTMLElement>('[data-node-key]'), node => node.dataset.nodeKey)
    expect(activeLabel()).toBe('按时间排序 ↓')
    expect(order()).toEqual(['s:3', 's:2', 's:1'])
    time.click()
    await nextTick()
    expect(activeLabel()).toBe('按时间排序 ↑')
    expect(order()).toEqual(['s:1', 's:2', 's:3'])
    time.click()
    await nextTick()
    expect(order()).toEqual(['s:3', 's:2', 's:1'])
    duration.click()
    await nextTick()
    expect(activeLabel()).toBe('最长')
    expect(order()).toEqual(['s:2', 's:3', 's:1'])
    time.click()
    await nextTick()
    expect(activeLabel()).toBe('按时间排序 ↓')
    expect(order()).toEqual(['s:3', 's:2', 's:1'])
    expect(post).not.toHaveBeenCalled()
  })

  it('matches the mobile browser tint to the cover, then the sticky bar, and restores the site on exit', async () => {
    const host = document.createElement('div')
    const original = document.body.style.backgroundColor
    const theme = () => document.head.querySelector<HTMLMetaElement>('meta[name="theme-color"]')?.content
    const drawImage = vi.fn()
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({
      drawImage,
      getImageData: (_x: number, _y: number, w: number, h: number) => ({
        data: new Uint8ClampedArray(w * h * 4).map((_, i) => [98, 194, 77, 255][i % 4]),
      }),
    } as unknown as CanvasRenderingContext2D)
    const item = reactive({ ...game, header_image: '/covers/game_7.jpg' })
    mounted = createApp(MobileGameSessions, {
      game: item, loading: false, children: [], subTags: [], appearances: [appearance(1)],
    })
    mounted.mount(host)
    const title = host.querySelector('h1')!
    const scroll = async (top: number) => {
      vi.spyOn(title, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, top, 100, 28))
      window.dispatchEvent(new Event('scroll'))
      await nextTick()
    }
    await scroll(96)
    const loadImage = async () => {
      const image = host.querySelector('img')!
      Object.defineProperties(image, { naturalWidth: { value: 460 }, naturalHeight: { value: 216 } })
      image.dispatchEvent(new Event('load'))
      await nextTick()
    }
    await loadImage()
    expect(theme()).toBe('rgb(50, 100, 50)')
    expect(document.body.style.backgroundColor).toBe(theme())
    expect(host.querySelector<HTMLElement>('.session-nav')?.style.getPropertyValue('--bar-color')).toBe(theme())
    await scroll(-20)
    expect(theme()).toBe('#060e1c')
    await scroll(96)
    expect(theme()).toBe('rgb(50, 100, 50)')
    item.header_image = 'https://example.org/cover.jpg'
    await nextTick()
    await loadImage()
    expect(drawImage).toHaveBeenCalledTimes(1)
    expect(theme()).toBe('#060e1c')
    mounted.unmount()
    mounted = undefined
    expect(theme()).toBeUndefined()
    expect(document.body.style.backgroundColor).toBe(original)
  })

  it('uses a filter sheet with explicit apply, respects cancellation and combines search on mobile', async () => {
    const host = document.body.appendChild(document.createElement('div'))
    mounted = createApp(MobileGameSessions, {
      game, loading: false, children: [], subTags: [{ tag: '联机', count: 1 }],
      appearances: [appearance(1, { stream_date: '2024-02-03' }), appearance(2, { sub_tag: '联机' }), appearance(3)],
    })
    mounted.mount(host)
    const click = async (label: string) => {
      Array.from(host.querySelectorAll('button')).find(b => b.textContent?.trim().startsWith(label))!.click()
      await nextTick()
    }
    expect(host.querySelector('dialog, input')).toBeNull()
    await click('筛选')
    await click('2024(1)')
    host.querySelector('dialog')!.dispatchEvent(new Event('cancel', { cancelable: true }))
    await nextTick()
    expect(host.querySelectorAll('article')).toHaveLength(3)
    await click('筛选')
    await click('2025(2)')
    await click('#联机')
    await click('应用筛选')
    expect(host.querySelector('dialog')).toBeNull()
    expect(host.querySelectorAll('article')).toHaveLength(1)
    expect(host.querySelector('article')?.dataset.nodeKey).toBe('s:2')
    host.querySelector<HTMLButtonElement>('button[aria-label="搜索场次"]')!.click()
    await nextTick()
    const search = host.querySelector('input')!
    search.value = '#1'
    search.dispatchEvent(new Event('input'))
    await nextTick()
    expect(host.querySelectorAll('article')).toHaveLength(0)
    await click('清空筛选和搜索')
    expect(host.querySelectorAll('article')).toHaveLength(3)
    expect(post).not.toHaveBeenCalled()
    host.remove()
  })

  it('expands mobile alternatives and segments, records the chosen source and allows undo from the menu', async () => {
    const host = document.body.appendChild(document.createElement('div'))
    mounted = createApp(MobileGameSessions, {
      game, loading: false, children: [], subTags: [],
      appearances: [appearance(1), appearance(1, { segment_uuid: 'two' }), appearance(2)],
    })
    mounted.mount(host)
    const [latest, earlier] = host.querySelectorAll('article')
    expect(latest.querySelectorAll('a')).toHaveLength(1)
    expect(earlier.querySelector('a')).toBeNull()
    earlier.querySelector<HTMLButtonElement>('button[aria-expanded]')!.click()
    latest.querySelector<HTMLButtonElement>('button[aria-expanded]')!.click()
    await nextTick()
    expect(earlier.querySelectorAll('a')).toHaveLength(2)
    const sources = latest.querySelectorAll('a')
    expect(sources).toHaveLength(3)
    sources[1].addEventListener('click', e => e.preventDefault())
    sources[1].click()
    await nextTick()
    expect(getGameWatchRecord(game.id)?.last_bvid).toBe('BV2')
    expect(host.textContent).toContain('上次看到 #2')
    expect(host.textContent).toContain('下一场 #1')
    latest.querySelector<HTMLButtonElement>('button[aria-label$="更多操作"]')!.click()
    await nextTick()
    Array.from(host.querySelectorAll<HTMLButtonElement>('dialog button')).find(b => b.textContent?.includes('已看至此'))!.click()
    await nextTick()
    expect(getGameWatchRecord(game.id)?.watched_uuids).toHaveLength(3)
    host.querySelector<HTMLButtonElement>('[role="status"] button')!.click()
    await nextTick()
    expect(getGameWatchRecord(game.id)?.watched_uuids).toHaveLength(0)
    expect(post).toHaveBeenCalledTimes(1)
    expect(JSON.parse(post.mock.calls[0][1].body)).toMatchObject({ event_kind: 'version_select', entry: 'game_page', variant: 'clean' })
    host.remove()
  })

  it('keeps both modal filter layouts, watch progress and playback actions synchronized', async () => {
    const host = document.createElement('div')
    mounted = createApp(GameDetailContent, {
      game, loading: false, children: [], subTags: [],
      appearances: [appearance(1), appearance(2, { note: 'bonus' })],
    })
    mounted.component('RouterLink', { render: () => h('span') })
    mounted.mount(host)
    expect(host.textContent).toContain('0/2')
    const inputs = host.querySelectorAll<HTMLInputElement>('input[type="text"]')
    inputs[0].value = 'bonus'
    inputs[0].dispatchEvent(new Event('input'))
    await nextTick()
    expect(inputs[1].value).toBe('bonus')
    expect(host.querySelectorAll('article')).toHaveLength(1)
    expect(post).not.toHaveBeenCalled()
    const primary = host.querySelector<HTMLAnchorElement>('article a')!
    primary.addEventListener('click', (e) => e.preventDefault())
    primary.click()
    await nextTick()
    expect(getGameWatchRecord(game.id)?.last_bvid).toBe('BV1')
    expect(host.textContent).toContain('下一场 #1')
    expect(post).toHaveBeenCalledTimes(1)
    expect(JSON.parse(post.mock.calls[0][1].body)).toMatchObject({ event_kind: 'version_select', session_id: 2, variant: 'official' })
    host.querySelector<HTMLButtonElement>('article button[title="点击手动标记本场已看"]')!.click()
    await nextTick()
    expect(host.textContent).toContain('1/2')
    host.querySelector<HTMLButtonElement>('article button[title^="将 #1"]')!.click()
    await nextTick()
    expect(host.textContent).toContain('2/2')
    Array.from(host.querySelectorAll('button')).find((b) => b.textContent?.trim() === '撤销')!.click()
    await nextTick()
    expect(host.textContent).toContain('1/2')
    expect(post).toHaveBeenCalledTimes(1)
    for (const label of ['重看此场', '下一场 #1']) {
      const link = Array.from(host.querySelectorAll('a')).find(a => a.textContent?.includes(label))!
      link.addEventListener('click', e => e.preventDefault())
      link.click()
      await nextTick()
    }
    expect(post).toHaveBeenCalledTimes(3)
    expect(JSON.parse(post.mock.calls[1][1].body)).toMatchObject({ event_kind: 'replay_open', session_id: 2 })
    expect(JSON.parse(post.mock.calls[2][1].body)).toMatchObject({ event_kind: 'replay_open', session_id: 1 })
  })
})
