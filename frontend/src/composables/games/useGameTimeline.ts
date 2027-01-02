import { computed, nextTick, onScopeDispose, ref, watch } from 'vue'
import type { GameAppearance, GameChildBrief, GameItem } from '../../api/client'
import { extractThirdPartyCredits } from '../../utils/biliLink'
import { groupGameSessions } from './gameTimeline'
import { useGamePlayback } from './useGamePlayback'
import { useTimelineFilters } from './useTimelineFilters'

export interface GameTimelineProps {
  game: GameItem
  children: GameChildBrief[]
  subTags: Array<{ tag: string; count: number }>
  appearances: GameAppearance[]
  loading: boolean
  autoLocateLast?: boolean
}

export function useGameTimeline(props: GameTimelineProps, mode: 'modal' | 'page') {
  const allNodes = computed(() => groupGameSessions(props.appearances))
  const playback = useGamePlayback(props, allNodes, mode)
  const list = useTimelineFilters(() => props.game.id, allNodes, playback.watchedNodeKeys, playback.lastWatchedNode)
  const totalDurationSec = computed(() =>
    props.game.total_duration_sec || allNodes.value.reduce((sum, node) => sum + node.totalDuration, 0)
  )
  const allThirdPartyCredits = computed(() => extractThirdPartyCredits(
    list.filteredNodes.value.flatMap(n => n.segments.flatMap(ap => ap.sources || []))
  ))

  function selectSort(option: 'time' | 'duration') {
    if (option === 'duration') list.setSort('duration')
    else list.setSort(list.sortBy.value === 'desc' ? 'asc' : 'desc')
  }

  const rootRef = ref<HTMLElement | null>(null)
  const flashingKey = ref<string | null>(null)
  let flashTimer: number | undefined
  async function locateLastWatched() {
    const key = playback.lastWatchedNode.value?.key
    if (!key) return
    list.revealNode(key)
    await nextTick()
    // 首次导航时路由也会恢复滚动位置。等它完成再定位到上次观看的场次。
    await new Promise<void>(resolve => requestAnimationFrame(() => resolve()))
    const el = rootRef.value?.querySelector<HTMLElement>(`[data-node-key="${CSS.escape(key)}"]`)
    if (!el) return
    const reduce = window.matchMedia('(prefers-reduced-motion: reduce)').matches
    el.scrollIntoView({ behavior: reduce ? 'auto' : 'smooth', block: 'center' })
    flashingKey.value = key
    window.clearTimeout(flashTimer)
    flashTimer = window.setTimeout(() => { flashingKey.value = null }, 2200)
  }
  onScopeDispose(() => window.clearTimeout(flashTimer))

  // 缓存命中时首帧就有数据，后台刷新后不要再次改变用户的滚动位置。
  watch(
    () => props.autoLocateLast && !props.loading && props.game.id,
    id => { if (id) void locateLastWatched() },
    { immediate: true, flush: 'post' }
  )

  return {
    ...playback, ...list, allNodes, totalDurationSec, allThirdPartyCredits,
    rootRef, flashingKey, locateLastWatched, selectSort,
  }
}
