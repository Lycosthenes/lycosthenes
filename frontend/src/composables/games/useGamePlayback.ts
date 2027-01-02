import { computed, onScopeDispose, ref, watch, type ComputedRef } from 'vue'
import type { GameAppearance, GameItem } from '../../api/client'
import { reportReplay, type ReplayAction } from '../../api/visit'
import {
  getEffectiveExactProgress,
  getGameWatchRecord,
  markEarlierSessionsWatched,
  recordWatchPlay,
  restoreGameWatchSnapshot,
  toggleSessionWatched,
  type GameWatchRecord,
} from '../../utils/watchHistory'
import {
  makeSourceHref,
  orderSources,
  type NextEpisodeTarget,
  type PlaybackSource,
  type SessionTimelineNode,
} from './gameTimeline'

export function useGamePlayback(
  props: { game: GameItem; appearances: GameAppearance[] },
  allNodes: ComputedRef<SessionTimelineNode[]>,
  mode: 'page' | 'modal' = 'page',
) {
  const watchRecord = computed<GameWatchRecord | null>(() => getGameWatchRecord(props.game.id))
  const effectiveExact = computed(() => getEffectiveExactProgress(watchRecord.value))

  const watchedUuidSet = computed<Set<string>>(() => {
    return new Set(watchRecord.value?.watched_uuids || [])
  })

  // 「上次观看」和「已看」可以同时成立。筛选时仍要保留上次观看的场次。
  const watchedNodeKeys = computed(() => {
    const watched = watchedUuidSet.value
    return new Set(
      allNodes.value
        .filter((n) => n.segments.length && n.segments.every((s) => watched.has(s.segment_uuid)))
        .map((n) => n.key)
    )
  })
  const watchedSessionsCount = computed(() => watchedNodeKeys.value.size)

  const lastWatchedNode = computed<SessionTimelineNode | null>(() => {
    const lastUuid = watchRecord.value?.last_segment_uuid
    if (!lastUuid) return null
    return allNodes.value.find((n) => n.segments.some((s) => s.segment_uuid === lastUuid)) || null
  })

  const lastWatchedAppearance = computed<GameAppearance | null>(() => {
    const lastUuid = watchRecord.value?.last_segment_uuid
    if (!lastUuid) return null
    return props.appearances.find((a) => a.segment_uuid === lastUuid) || null
  })

  const resumePrimarySource = computed<PlaybackSource | null>(() => {
    const ap = lastWatchedAppearance.value
    if (!ap) return null
    const rec = watchRecord.value
    const matched = rec?.last_bvid ? (ap.sources || []).find((s) => s.bvid === rec.last_bvid) : undefined
    return matched || orderSources(ap.sources)[0] || null
  })

  const resumeHref = computed(() => {
    const src = resumePrimarySource.value
    if (!src) return ''
    const ex = effectiveExact.value
    if (ex && ex.bvid === src.bvid) {
      return makeSourceHref({ ...src, page: ex.page }, { overrideStartSec: ex.sec })
    }
    return makeSourceHref(src)
  })

  // 手机端专用「B站续播」：不传 start_progress，交给 B站 App 自动接上次播放进度
  const mobileNativeResumeHref = computed(() => {
    const src = resumePrimarySource.value
    if (!src) return ''
    return makeSourceHref(src, { omitProgress: true })
  })

  // 计算正序下一场未看切片
  const nextEpisodeTarget = computed<NextEpisodeTarget | null>(() => {
    const rec = watchRecord.value
    if (!rec) return null
    const set = watchedUuidSet.value
    const flat: Array<{ node: SessionTimelineNode; seg: GameAppearance }> = []
    for (const n of allNodes.value) {
      for (const s of n.segments) flat.push({ node: n, seg: s })
    }
    const curIdx = flat.findIndex((x) => x.seg.segment_uuid === rec.last_segment_uuid)
    let hit: { node: SessionTimelineNode; seg: GameAppearance } | undefined
    if (curIdx >= 0) {
      for (let i = curIdx + 1; i < flat.length; i++) {
        if (!set.has(flat[i].seg.segment_uuid)) {
          hit = flat[i]
          break
        }
      }
    }
    if (!hit) {
      hit = flat.find((x) => !set.has(x.seg.segment_uuid) && x.seg.segment_uuid !== rec.last_segment_uuid)
    }
    if (!hit) return null
    const src = orderSources(hit.seg.sources)[0]
    if (!src) return null
    return {
      epNo: hit.node.epNo,
      streamDate: hit.node.stream_date,
      appearance: hit.seg,
      source: src,
      href: makeSourceHref(src),
    }
  })

  function onPlaySource(ap: GameAppearance, src: PlaybackSource, action: ReplayAction = 'default') {
    // 仅按实际跳转链接调整统计位置，保留观看记录中的原始切片起点。
    const useProgress = action === 'resume' || (action === 'select' && ap.segment_uuid === watchRecord.value?.last_segment_uuid)
    const exact = useProgress ? effectiveExact.value : null
    const target = exact && exact.bvid === src.bvid
      ? { ...src, page: action === 'resume' ? exact.page : src.page, local_start: exact.sec }
      : src
    reportReplay(action === 'select' ? 'version_select' : 'replay_open', ap.session_id, target,
      mode === 'modal' ? 'game_modal' : 'game_page', props.game.id, action)
    recordWatchPlay({
      game: props.game,
      appearance: ap,
      source: src,
      totalSessions: allNodes.value.length,
    })
  }

  function onToggleNodeWatched(node: SessionTimelineNode) {
    toggleSessionWatched({
      game: props.game,
      segments: node.segments,
      totalSessions: allNodes.value.length,
    })
  }

  const undoNotice = ref<{ text: string; snapshot: GameWatchRecord | null } | null>(null)
  let undoTimer: number | undefined

  function clearUndo() {
    window.clearTimeout(undoTimer)
    undoNotice.value = null
  }
  watch(() => props.game.id, clearUndo)
  onScopeDispose(clearUndo)

  function onMarkEarlierWatched(node: SessionTimelineNode) {
    const earlierNodes = allNodes.value.filter((n) => n.epNo <= node.epNo)
    const segmentsUpTo = earlierNodes.flatMap((n) => n.segments)
    const anchor = node.segments[node.segments.length - 1]
    if (!anchor) return
    const snapshot = markEarlierSessionsWatched({
      game: props.game,
      segmentsUpTo,
      anchor,
      totalSessions: allNodes.value.length,
    })
    window.clearTimeout(undoTimer)
    undoNotice.value = {
      text: `已将 #1 ~ #${node.epNo}（共 ${earlierNodes.length} 场）标为已看`,
      snapshot,
    }
    undoTimer = window.setTimeout(() => {
      undoNotice.value = null
    }, 6000)
  }

  function applyUndoMarkEarlier() {
    if (!undoNotice.value) return
    restoreGameWatchSnapshot(props.game.id, undoNotice.value.snapshot)
    clearUndo()
  }

  return {
    watchRecord, effectiveExact, watchedUuidSet, watchedNodeKeys,
    watchedSessionsCount, lastWatchedNode, lastWatchedAppearance,
    resumePrimarySource, resumeHref, mobileNativeResumeHref, nextEpisodeTarget,
    onPlaySource, onToggleNodeWatched, onMarkEarlierWatched, undoNotice, applyUndoMarkEarlier,
  }
}
