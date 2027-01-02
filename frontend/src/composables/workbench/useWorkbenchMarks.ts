import { computed, ref, watch, type Ref } from 'vue'
import type { GameItem, PublicFeedbackItem, TimelineShotsPayload } from '../../api/client'
import { formatTimestamp } from '../../utils/format'
import { parseGameTags } from '../../utils/gameMeta'
import type { useToast } from '../useToast'
import { itemSegmentUUID } from './timelineItems'
import type { UnifiedTimelineItem } from './types'

interface Options {
  timeline: Readonly<Ref<TimelineShotsPayload | null>>
  effectiveTimelineItems: Readonly<Ref<UnifiedTimelineItem[]>>
  showToast: ReturnType<typeof useToast>['show']
  clearToast: () => void
}

export type WorkbenchDraft = NonNullable<ReturnType<typeof useWorkbenchMarks>['draft']['value']>

// 所有打标入口都使用场次时间，提交时再映射回具体视频和分 P。
export function useWorkbenchMarks({ timeline, effectiveTimelineItems, showToast, clearToast }: Options) {
  const markStart = ref<number | null>(null)
  const markEnd = ref<number | null>(null)
  const pickTarget = ref<'start' | 'end'>('start')
  const activeStreamTs = ref<number>(0)
  const selectedGame = ref<GameItem | null>(null)
  const segmentSubTag = ref('')
  const segmentNote = ref('')
  const editingSegmentUuid = ref<string | null>(null)
  const editingFeedbackId = ref<number | null>(null)

  // 仅在打标内容变化时生成新对象，用于判断异步提交返回时用户是否已开始编辑下一段。
  const draft = computed(() => {
    if (markStart.value === null || markEnd.value === null) return null
    return {
      start: markStart.value, end: markEnd.value, game: selectedGame.value,
      tag: segmentSubTag.value.trim(), note: segmentNote.value.trim(),
      segmentUuid: editingSegmentUuid.value, feedbackId: editingFeedbackId.value,
    }
  })

  const selectedGameQuickTags = computed<string[]>(() => {
    const raw = selectedGame.value?.quick_tags || selectedGame.value?.parent?.quick_tags || ''
    return parseGameTags(raw)
  })

  watch(
    () => selectedGame.value?.id,
    () => {
      if (segmentSubTag.value && !selectedGameQuickTags.value.includes(segmentSubTag.value)) {
        segmentSubTag.value = ''
      }
    },
    { flush: 'sync' }
  )

  function loadMarks(item: UnifiedTimelineItem, feedback?: PublicFeedbackItem) {
    markStart.value = Math.round(item.start_time)
    markEnd.value = Math.round(item.end_time)
    pickTarget.value = 'end'
    editingSegmentUuid.value = item.origin === 'human' && item.segment ? item.segment.uuid : null
    editingFeedbackId.value =
      feedback?.status === 'open' && feedback.segment_uuid && feedback.segment_uuid === itemSegmentUUID(item)
        ? feedback.id
        : null
    if (item.segment?.game) {
      selectedGame.value = item.segment.game
    } else if (item.draft?.matched_game) {
      selectedGame.value = item.draft.matched_game
    }
    segmentSubTag.value = item.sub_tag || ''
    segmentNote.value = item.note || ''
    const tip =
      item.origin === 'human' && item.is_mine && !item.locked
        ? `已载入你提交的「${item.game_name}」：更换游戏或微调时间后提交将原地更新`
        : `已将「${item.game_name}」(${formatTimestamp(item.start_time)}~${formatTimestamp(item.end_time)}) 载入打标栏，可直接微调时间或更换游戏后提交`
    showToast(tip, 'info')
  }

  function setExplicitStart(streamTs: number) {
    const ts = Math.round(streamTs)
    activeStreamTs.value = ts
    markStart.value = ts
    if (markEnd.value !== null && markEnd.value <= ts) {
      markEnd.value = null
    }
    pickTarget.value = 'end'
    showToast(`已设起点 ${formatTimestamp(ts)} → 现在请点选【终点】画面`, 'info')
  }

  function setExplicitEnd(streamTs: number) {
    const ts = Math.round(streamTs)
    activeStreamTs.value = ts
    if (markStart.value === null) {
      // 如果还没设起点就直接设终点，自动将起点设为上一段结尾或本场开头
      const lastEffectiveEnd = previousEnd()
      markStart.value = ts > lastEffectiveEnd ? Math.round(lastEffectiveEnd) : 0
    }
    if (ts < markStart.value) {
      // 逆序点选时保留两个时间点。
      markEnd.value = markStart.value
      markStart.value = ts
    } else if (ts === markStart.value) {
      showToast('终点需要晚于起点时间，请点选更靠后的画面', 'warn')
      return
    } else {
      markEnd.value = ts
    }
    if (!selectedGame.value) {
      showToast(`区间 ${formatTimestamp(markStart.value)} ~ ${formatTimestamp(markEnd.value)} 已就绪 → 请选择游戏并提交`, 'success')
    } else {
      showToast(`区间 ${formatTimestamp(markStart.value)} ~ ${formatTimestamp(markEnd.value)} 已就绪 → 点击【提交此片段】即可`, 'success')
    }
  }

  function selectStreamTimestamp(streamTs: number) {
    if (pickTarget.value === 'start') {
      setExplicitStart(streamTs)
    } else {
      setExplicitEnd(streamTs)
    }
  }

  function clearDraftSelection() {
    clearToast()
    markStart.value = null
    markEnd.value = null
    editingSegmentUuid.value = null
    editingFeedbackId.value = null
    pickTarget.value = 'start'
  }

  function adjustTime(which: 'start' | 'end', delta: number) {
    const point = which === 'start' ? markStart : markEnd
    if (point.value === null) return
    point.value = Math.max(0, point.value + delta)
    // 点选时的提示包含旧时间，调整后以打标栏为准。
    clearToast()
  }

  function previousEnd() {
    return effectiveTimelineItems.value.at(-1)?.end_time ?? Math.max(0, Math.round(timeline.value?.offset_sec || 0))
  }

  function setStartFromBeginningOrLastSeg() {
    setExplicitStart(previousEnd())
  }

  function setEndToStreamEnd() {
    if (timeline.value) setExplicitEnd(timeline.value.offset_sec + timeline.value.total_duration)
  }

  function continueAt(end: number) {
    editingSegmentUuid.value = null
    editingFeedbackId.value = null
    markStart.value = end
    markEnd.value = null
    pickTarget.value = 'end'
    segmentNote.value = ''
  }

  function continueIfUnchanged(submitted: NonNullable<typeof draft.value>) {
    if (draft.value !== submitted) return false
    continueAt(submitted.end)
    return true
  }

  return {
    draft, continueIfUnchanged, markStart, markEnd, pickTarget, activeStreamTs, selectedGame, selectedGameQuickTags,
    segmentSubTag, segmentNote, editingSegmentUuid, editingFeedbackId,
    setExplicitStart, setExplicitEnd, selectStreamTimestamp, clearDraftSelection,
    adjustTime, setStartFromBeginningOrLastSeg, setEndToStreamEnd, loadMarks, continueAt,
  }
}
