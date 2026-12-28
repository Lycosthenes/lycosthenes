import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { computed, createApp, effectScope, h, nextTick, reactive, type App } from 'vue'
import type { GameAppearance, GameItem, VideoJumpSource } from '../../../api/client'
import GameDetailContent, { type DetailStickySummary } from '../../../components/games/GameDetailContent.vue'
import {
  applyUserscriptExactProgress,
  clearAllWatchHistory,
  getGameWatchRecord,
  setPreferredSource,
} from '../../../utils/watchHistory'
import { groupGameSessions, orderSourcesByPref, workbenchRouteForNode } from '../gameTimeline'
import { useGamePlayback } from '../useGamePlayback'
import { useTimelineFilters } from '../useTimelineFilters'

vi.mock('../../../api/client', () => ({ api: { reportUIPreference: vi.fn() }, notifyFeedbackSubmitted: vi.fn() }))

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
  mounted = undefined
  scope?.stop()
  scope = undefined
  clearAllWatchHistory()
  setPreferredSource('auto')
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

  it('preserves the previous source and exact page while applying preference to the next unwatched segment', () => {
    const current = appearance(1)
    const { playback } = timeline([current, appearance(1, { segment_uuid: 'later', start_time: 500 }), appearance(2)])
    playback.onPlaySource(current, current.sources[0])
    setPreferredSource('danmaku')
    expect(orderSourcesByPref(current.sources, 'auto').map((src) => src.bvid)).toEqual(['BV1', 'BV2', 'BV3'])
    expect(current.sources[0].bvid).toBe('BV2')
    expect(playback.nextEpisodeTarget.value).toMatchObject({
      epNo: 1, appearance: { segment_uuid: 'later' }, source: { bvid: 'BV3' },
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

  it('keeps modal and narrow filters synchronized and forwards card actions to the sticky summary', async () => {
    const host = document.createElement('div')
    const summaries: DetailStickySummary[] = []
    mounted = createApp(GameDetailContent, {
      game, mode: 'modal', loading: false, children: [], subTags: [],
      appearances: [appearance(1), appearance(2, { note: 'bonus' })],
      onSummaryChange: (value: DetailStickySummary) => summaries.push(value),
    })
    mounted.component('RouterLink', { render: () => h('span') })
    mounted.mount(host)
    expect(summaries.at(-1)).toMatchObject({ totalSessions: 2, watchedSessions: 0 })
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
    expect(summaries.at(-1)?.nextEpisode?.epNo).toBe(1)
    expect(post).toHaveBeenCalledTimes(1)
    expect(JSON.parse(post.mock.calls[0][1].body)).toMatchObject({ event_kind: 'version_select', session_id: 2, variant: 'official' })
    host.querySelector<HTMLButtonElement>('article button[title="点击手动标记本场已看"]')!.click()
    await nextTick()
    expect(summaries.at(-1)?.watchedSessions).toBe(1)
    host.querySelector<HTMLButtonElement>('article button[title^="将 #1"]')!.click()
    await nextTick()
    expect(summaries.at(-1)?.watchedSessions).toBe(2)
    Array.from(host.querySelectorAll('button')).find((b) => b.textContent?.trim() === '撤销')!.click()
    await nextTick()
    expect(summaries.at(-1)?.watchedSessions).toBe(1)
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
