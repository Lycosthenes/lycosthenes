import { computed, nextTick, onScopeDispose, ref, type Ref } from 'vue'
import { api, getNickname, notifyFeedbackSubmitted, type PublicFeedbackItem, type StreamSession, type VideoItem } from '../../api/client'
import { formatTimestamp } from '../../utils/format'
import type { useToast } from '../useToast'
import { itemSegmentUUID } from './timelineItems'
import type { UnifiedTimelineItem, WorkbenchFeedbackForm, TimelineSelectionOptions } from './types'

interface Options {
  session: Readonly<Ref<StreamSession | null>>
  video: Readonly<Ref<VideoItem | null>>
  bvid: Readonly<Ref<string>>
  isAdminMode: Readonly<Ref<boolean>>
  sessionFeedbacks: Ref<PublicFeedbackItem[]>
  unifiedItems: Readonly<Ref<UnifiedTimelineItem[]>>
  lockedItem: Readonly<Ref<UnifiedTimelineItem | null>>
  showAllVersions: Ref<boolean>
  selectTimelineItem: (item: UnifiedTimelineItem, options: TimelineSelectionOptions) => Promise<void>
  showToast: ReturnType<typeof useToast>['show']
}

export function useWorkbenchFeedback({
  session, video, bvid, isAdminMode, sessionFeedbacks, unifiedItems, lockedItem, showAllVersions, selectTimelineItem, showToast,
}: Options) {
  let loadVersion = 0
  const focusedFeedbackId = ref<number | null>(null)
  const resolveFeedbackNote = ref('')
  const resolvingFeedbackId = ref<number | null>(null)

  const openSessionFeedbacks = computed<PublicFeedbackItem[]>(() =>
    sessionFeedbacks.value.filter((f) => f.status !== 'resolved')
  )

  const feedbackBySegment = computed(() => {
    const grouped = new Map<string, PublicFeedbackItem[]>()
    for (const feedback of openSessionFeedbacks.value) {
      const key = feedback.segment_uuid
      if (!key) continue
      const group = grouped.get(key)
      if (group) group.push(feedback)
      else grouped.set(key, [feedback])
    }
    return grouped
  })

  const activeFeedbackContext = computed(() => {
    if (focusedFeedbackId.value != null) {
      const exact = sessionFeedbacks.value.find(f => f.id === focusedFeedbackId.value)
      if (exact) return exact
    }
    return lockedItem.value ? feedbackBySegment.value.get(itemSegmentUUID(lockedItem.value))?.[0] ?? null : null
  })

  function findItemBySegmentUUID(segUUID?: string): UnifiedTimelineItem | undefined {
    if (!segUUID) return undefined
    if (segUUID.startsWith('ai-draft-')) {
      const did = segUUID.slice('ai-draft-'.length)
      return unifiedItems.value.find((i) => i.key === `ai-${did}` || i.draft?.id === did)
    }
    return unifiedItems.value.find((i) => i.key === `seg-${segUUID}` || i.segment?.uuid === segUUID)
  }

  const activeFeedbackTargetItem = computed<UnifiedTimelineItem | null>(() => {
    const fb = activeFeedbackContext.value
    if (!fb) return null
    return findItemBySegmentUUID(fb.segment_uuid) || null
  })

  function focusFeedback(fb: PublicFeedbackItem) {
    focusedFeedbackId.value = fb.id
    resolveFeedbackNote.value = fb.admin_note || ''
  }

  async function locateSegment(uuid: string, targetEnd: boolean) {
    const version = loadVersion
    let matched = findItemBySegmentUUID(uuid)
    if (!matched && uuid && !showAllVersions.value) {
      showAllVersions.value = true
      await nextTick()
      if (version !== loadVersion) return
      matched = findItemBySegmentUUID(uuid)
    }
    if (!matched) return
    await selectTimelineItem(matched, { toggle: false, scrollSidebar: true, scrollSprites: true, targetEnd })
    if (version === loadVersion) return matched
  }

  async function focusFeedbackInWorkbench(fb: PublicFeedbackItem) {
    focusFeedback(fb)
    if (fb.segment_uuid) await locateSegment(fb.segment_uuid, fb.category === 'wrong_end')
  }

  async function resolveFeedbackInWorkbench(fb: PublicFeedbackItem) {
    if (!isAdminMode.value || resolvingFeedbackId.value !== null) return
    const version = loadVersion
    resolvingFeedbackId.value = fb.id
    const note = resolveFeedbackNote.value.trim()
    try {
      const updated = await api.admin.patchFeedback(fb.id, {
        status: 'resolved',
        admin_note: note,
      })
      if (version !== loadVersion) return
      sessionFeedbacks.value = sessionFeedbacks.value.map((x) =>
        x.id === fb.id
          ? { ...x, status: updated.status || 'resolved', admin_note: updated.admin_note || note }
          : x
      )
      if (focusedFeedbackId.value === fb.id) focusedFeedbackId.value = null
      if (focusedFeedbackId.value == null) resolveFeedbackNote.value = ''
      showToast('已标记该条观众纠错为「已修正」并同步前台', 'success')
    } catch (e: any) {
      if (version === loadVersion) showToast(e?.message || '更新反馈状态失败', 'warn')
    } finally {
      if (version === loadVersion) resolvingFeedbackId.value = null
    }
  }

  // 纠错反馈弹窗（公网严禁任何删除指令，异常/跨人纠错统一上报管理员后台）
  const showFeedbackModal = ref(false)
  const submittingFeedback = ref(false)
  const feedbackForm = ref<WorkbenchFeedbackForm>({
    category: 'wrong_game',
    message: '',
    segment_uuid: '',
    game_id: undefined,
    context_label: '',
  })

  function openFeedbackModal(item?: UnifiedTimelineItem) {
    if (item) {
      feedbackForm.value = {
        category: 'wrong_game',
        message: '',
        segment_uuid: itemSegmentUUID(item),
        game_id: item.game_id || undefined,
        context_label: `${item.game_name} (${formatTimestamp(item.start_time)} ~ ${formatTimestamp(item.end_time)})`,
      }
    } else {
      feedbackForm.value = {
        category: 'other',
        message: '',
        segment_uuid: '',
        game_id: undefined,
        context_label: session.value ? `${session.value.stream_date} · ${session.value.title}` : bvid.value,
      }
    }
    showFeedbackModal.value = true
  }

  async function submitFeedbackReport() {
    if (submittingFeedback.value) return
    const version = loadVersion
    const form = feedbackForm.value
    const msg = form.message.trim()
    if (msg.length < 2) {
      showToast('请简要说明需要管理员处理的问题（至少 2 个字）', 'warn')
      return
    }
    submittingFeedback.value = true
    try {
      const prefix = form.context_label ? `[${form.context_label}] ` : ''
      await api.submitFeedback({
        session_id: session.value && session.value.id > 0 ? session.value.id : undefined,
        game_id: form.game_id || undefined,
        bvid: video.value?.bvid || bvid.value,
        segment_uuid: form.segment_uuid || undefined,
        category: form.category,
        message: prefix + msg,
        nickname: getNickname(),
      })
      notifyFeedbackSubmitted()
      if (version !== loadVersion) return
      if (feedbackForm.value === form) {
        showFeedbackModal.value = false
        form.message = ''
      }
      showToast('✓ 反馈已提交，管理员将在后台看到并及时核查处理', 'success')
    } catch (e: any) {
      if (version === loadVersion) showToast(e.message || '提交反馈失败', 'warn')
    } finally {
      if (version === loadVersion) submittingFeedback.value = false
    }
  }

  function resetFeedback() {
    loadVersion++
    showFeedbackModal.value = false
    submittingFeedback.value = false
    resolvingFeedbackId.value = null
    focusedFeedbackId.value = null
    resolveFeedbackNote.value = ''
  }

  onScopeDispose(resetFeedback)
  return {
    sessionFeedbacks, focusedFeedbackId, resolveFeedbackNote, resolvingFeedbackId, openSessionFeedbacks,
    feedbackBySegment, activeFeedbackContext, activeFeedbackTargetItem, focusFeedback, locateSegment,
    focusFeedbackInWorkbench, resolveFeedbackInWorkbench, showFeedbackModal, submittingFeedback,
    feedbackForm, openFeedbackModal, submitFeedbackReport, resetFeedback,
  }
}
