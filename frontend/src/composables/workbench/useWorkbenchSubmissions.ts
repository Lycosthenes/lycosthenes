import { ref, type Ref } from 'vue'
import { api, getNickname, notifyUnconfirmedUpdated, type SegmentItem } from '../../api/client'
import { formatTimestamp } from '../../utils/format'
import { recordRecentGame } from '../../utils/recentGames'
import type { useToast } from '../useToast'
import type { useWorkbenchData } from './useWorkbenchData'
import type { useWorkbenchMarks } from './useWorkbenchMarks'

interface Options {
  data: Pick<ReturnType<typeof useWorkbenchData>,
    'video' | 'session' | 'segments' | 'sessionFeedbacks' | 'localVideoMeta' |
    'getSubmissionRange' | 'workspaceGuard' | 'reloadSegments'>
  marks: Pick<ReturnType<typeof useWorkbenchMarks>, 'draft' | 'continueIfUnchanged'>
  showAllVersions: Ref<boolean>
  showToast: ReturnType<typeof useToast>['show']
  openGamePicker: () => void
  fetchSessionAIDrafts: () => Promise<void>
  refreshAllSessions: () => Promise<void>
}

export function useWorkbenchSubmissions({
  data, marks, showAllVersions, showToast, openGamePicker, fetchSessionAIDrafts, refreshAllSessions,
}: Options) {
  const submitting = ref(false)

  async function submitSegment() {
    if (submitting.value) return
    const draft = marks.draft.value
    if (!draft || draft.end <= draft.start) {
      alert('请先在总时间轴或缩略图上点击选择起点和终点')
      return
    }
    const range = data.getSubmissionRange(draft.start, draft.end)
    const session = data.session.value
    const video = data.video.value
    if (!range || !session || !video) return
    if (!draft.game) {
      openGamePicker()
      return
    }

    const current = data.workspaceGuard()
    submitting.value = true
    try {
      const created = await api.createSegment({
        ...range,
        game_id: draft.game.id,
        sub_tag: draft.tag || undefined,
        note: draft.note,
        nickname: getNickname(),
        replace_uuid: draft.segmentUuid || undefined,
        resolves_feedback_id: data.sessionFeedbacks.value.find(
          feedback => feedback.id === draft.feedbackId && feedback.status === 'open'
        )?.id,
        video_meta: data.localVideoMeta.value || undefined,
      })
      if (!current()) return
      if (created.session_id && session.id <= 0) {
        session.id = created.session_id
        video.session_id = created.session_id
      }
      recordRecentGame(draft.game)
      const continued = marks.continueIfUnchanged(draft)
      const label = draft.game.name + (draft.tag ? ' #' + draft.tag : '')
      notifyUnconfirmedUpdated()

      const refreshed = await data.reloadSegments()
      if (!current()) return
      if (session.id > 0) void fetchSessionAIDrafts()
      void refreshAllSessions()
      if (!refreshed) {
        showToast(`「${label}」已提交，时间轴刷新失败，请刷新页面查看`, 'warn')
      } else if (created.feedback_status === 'resolved') {
        showToast(`✓ 已修正「${label}」并自动结单关联纠错反馈！`, 'success')
      } else if (created.feedback_status === 'proposed') {
        showToast(`✓ 已提交修正方案「${label}」，已挂入协作广场等待核验！`, 'success')
      } else if (created.updated_in_place) {
        showToast(`✓ 已原地更新你提交的「${label}」片段！`, 'success')
      } else if (data.segments.value.find(item => item.uuid === created.uuid)?.adopted === false) {
        showAllVersions.value = true
        showToast(`已提交「${label}」为重叠备选记录（本区间已存在多条记录，已自动展开供投票对比或反馈给管理员）`, 'warn')
      } else {
        const hint = continued ? `下一段起点已自动衔接在 ${formatTimestamp(draft.end)}，继续点选下一段终点即可` : ''
        showToast(`✓ 已提交「${label}」！${hint}`, 'success')
      }
    } catch (error) {
      if (current()) alert(error instanceof Error ? error.message : '提交失败')
    } finally {
      if (current()) submitting.value = false
    }
  }

  async function handleVote(segment: SegmentItem, direction: 1 | -1) {
    const current = data.workspaceGuard()
    try {
      await api.voteSegment(segment.uuid, direction)
    } catch (error) {
      if (current()) alert(error instanceof Error ? error.message : '投票失败')
      return
    }
    if (!current()) return
    const refreshed = await data.reloadSegments()
    if (current() && !refreshed) showToast('投票已记录，时间轴刷新失败，请刷新页面查看', 'warn')
  }

  return { submitting, submitSegment, handleVote }
}
