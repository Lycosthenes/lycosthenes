import { computed, effectScope, nextTick, ref } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  api, type AIDraftSegment, type GameItem, type PublicFeedbackItem, type SegmentItem,
  type StreamSession, type TimelineShotsPayload,
} from '../../../api/client'
import { buildTimelineItems } from '../timelineItems'
import type { UnifiedTimelineItem } from '../types'
import { useWorkbenchMarks } from '../useWorkbenchMarks'
import { useWorkbenchFeedback } from '../useWorkbenchFeedback'

const game: GameItem = { id: 3, name: '游戏甲', type: 'steam', color: '#123456', quick_tags: '单人，双人、联机' }
const [human, draft] = buildTimelineItems(
  [{ uuid: 'a', game_id: 3, game, start_time: 20.3, end_time: 50.8, adopted: true, sub_tag: '挑战', note: '备注' } as SegmentItem],
  [{ id: 'b', start_time: 60, end_time: 90, matched_game: { ...game, id: 4 } } as AIDraftSegment],
  true, ''
)
const report = {
  id: 1, session_id: 4, bvid: 'BV1', segment_uuid: 'a', category: 'wrong_end', message: '请核对时间',
  status: 'open', nickname: '观众', agree_count: 0, created_at: '', updated_at: '', admin_note: '复查',
} satisfies PublicFeedbackItem

let scope: ReturnType<typeof effectScope>
afterEach(() => scope.stop())

function setupMarks() {
  scope = effectScope()
  const showToast = vi.fn()
  const clearToast = vi.fn()
  const timeline = ref({ offset_sec: 10, total_duration: 120 } as TimelineShotsPayload)
  const effectiveTimelineItems = ref<UnifiedTimelineItem[]>([])
  const marks = scope.run(() => useWorkbenchMarks({ timeline, effectiveTimelineItems, showToast, clearToast }))!
  return { ...marks, effectiveTimelineItems, showToast, clearToast }
}

describe('工作台打标', () => {
  it('相同时间提示重选，逆序自动换序，微调不会减至负数', () => {
    const m = setupMarks()
    m.selectStreamTimestamp(19.8)
    expect(m.pickTarget.value).toBe('end')
    m.selectStreamTimestamp(20)
    expect(m.showToast).toHaveBeenLastCalledWith(expect.stringContaining('晚于起点'), 'warn')
    expect(m.markEnd.value).toBeNull()
    m.selectStreamTimestamp(3)
    expect([m.markStart.value, m.markEnd.value]).toEqual([3, 20])
    m.adjustTime('start', -5)
    m.adjustTime('end', 5)
    expect([m.markStart.value, m.markEnd.value]).toEqual([0, 25])
    m.setExplicitStart(25)
    expect(m.markEnd.value).toBeNull()
  })

  it('从源偏移或上一段结尾续接，结尾按场次时间计算', () => {
    const m = setupMarks()
    m.setStartFromBeginningOrLastSeg()
    m.setEndToStreamEnd()
    expect([m.markStart.value, m.markEnd.value]).toEqual([10, 130])
    m.clearDraftSelection()
    m.effectiveTimelineItems.value = [human]
    m.setExplicitEnd(70)
    expect([m.markStart.value, m.markEnd.value]).toEqual([51, 70])
    m.clearDraftSelection()
    m.setExplicitEnd(30)
    expect(m.markStart.value).toBe(0)
  })

  it('载入时保留自定义标签，提交后清除编辑关联并衔接下一段', async () => {
    const m = setupMarks()
    m.loadMarks(human, report)
    await nextTick()
    expect(m.selectedGameQuickTags.value).toEqual(['单人', '双人', '联机'])
    expect([m.segmentSubTag.value, m.segmentNote.value]).toEqual(['挑战', '备注'])
    expect([m.editingSegmentUuid.value, m.editingFeedbackId.value]).toEqual(['a', 1])
    m.continueAt(m.markEnd.value!)
    expect([m.markStart.value, m.markEnd.value, m.pickTarget.value]).toEqual([51, null, 'end'])
    expect([m.editingSegmentUuid.value, m.editingFeedbackId.value]).toEqual([null, null])
    expect([m.segmentSubTag.value, m.segmentNote.value]).toEqual(['挑战', ''])
    m.selectedGame.value = { ...game, id: 5, quick_tags: '', parent: game }
    expect(m.segmentSubTag.value).toBe('')
    expect(m.selectedGameQuickTags.value).toContain('联机')
  })

  it('仅绑定与人工片段或 AI 草稿匹配的未结单反馈', () => {
    const m = setupMarks()
    m.loadMarks(human, { ...report, status: 'resolved' })
    expect(m.editingFeedbackId.value).toBeNull()
    m.loadMarks(draft, report)
    expect(m.editingFeedbackId.value).toBeNull()
    m.loadMarks(draft, { ...report, segment_uuid: 'ai-draft-b' })
    expect([m.editingSegmentUuid.value, m.editingFeedbackId.value]).toEqual([null, 1])
    m.clearDraftSelection()
    expect([m.markStart.value, m.markEnd.value, m.editingFeedbackId.value]).toEqual([null, null, null])
    expect(m.pickTarget.value).toBe('start')
    expect(m.selectedGame.value?.id).toBe(4)
    expect(m.clearToast).toHaveBeenCalledOnce()
  })
})

function setupFeedback() {
  scope = effectScope()
  const showAllVersions = ref(false)
  const selectTimelineItem = vi.fn(async () => {})
  const showToast = vi.fn()
  const isAdminMode = ref(false)
  const feedback = scope.run(() => useWorkbenchFeedback({
    session: ref({ id: 4, stream_date: '2026-12-20', title: '回放' } as StreamSession),
    video: ref(null), bvid: ref('BV1'), isAdminMode, lockedItem: ref(human), sessionFeedbacks: ref([]),
    unifiedItems: computed(() => showAllVersions.value ? [human, draft] : [draft]),
    showAllVersions, selectTimelineItem, showToast,
  }))!
  feedback.sessionFeedbacks.value = [report, { ...report, id: 2, status: 'resolved' }]
  return { ...feedback, showAllVersions, selectTimelineItem, showToast, isAdminMode }
}

describe('工作台纠错', () => {
  it('展开折叠片段并定位到报错段尾，草稿可通过对应标识定位', async () => {
    const f = setupFeedback()
    expect(f.feedbackBySegment.value.get('a')).toEqual([report])
    expect(f.activeFeedbackContext.value).toEqual(report)
    await f.focusFeedbackInWorkbench(report)
    expect(f.showAllVersions.value).toBe(true)
    expect(f.activeFeedbackTargetItem.value).toEqual(human)
    expect(f.resolveFeedbackNote.value).toBe('复查')
    expect(f.selectTimelineItem).toHaveBeenCalledWith(human, {
      targetEnd: true, scrollSidebar: true, scrollSprites: true, toggle: false,
    })
    await f.locateSegment('ai-draft-b', false)
    expect(f.selectTimelineItem).toHaveBeenLastCalledWith(draft, expect.objectContaining({ targetEnd: false }))
  })

  it('提交时拦截空白、重复请求，旧请求不关闭刚打开的表单', async () => {
    const f = setupFeedback()
    let finish!: () => void
    const submit = vi.spyOn(api, 'submitFeedback').mockImplementation(() => new Promise(resolve => {
      finish = () => resolve({ ok: true, feedback: report })
    }))
    f.openFeedbackModal(human)
    await f.submitFeedbackReport()
    expect(submit).not.toHaveBeenCalled()
    f.feedbackForm.value.message = ' 请核对 '
    const first = f.submitFeedbackReport()
    await f.submitFeedbackReport()
    expect(submit).toHaveBeenCalledOnce()
    expect(submit).toHaveBeenCalledWith(expect.objectContaining({
      session_id: 4, bvid: 'BV1', segment_uuid: 'a', game_id: 3, message: '[游戏甲 (00:20 ~ 00:50)] 请核对',
    }))
    f.openFeedbackModal()
    f.feedbackForm.value.message = '另一条'
    finish()
    await first
    expect(f.showFeedbackModal.value).toBe(true)
    expect(f.feedbackForm.value).toMatchObject({ category: 'other', segment_uuid: '', message: '另一条' })
  })

  it('仅管理员可结单，更新后从未处理索引移除', async () => {
    const f = setupFeedback()
    const patch = vi.spyOn(api.admin, 'patchFeedback').mockResolvedValue({ ...report, status: 'resolved' })
    f.focusFeedback(report)
    await f.resolveFeedbackInWorkbench(report)
    expect(patch).not.toHaveBeenCalled()
    f.isAdminMode.value = true
    await f.resolveFeedbackInWorkbench(report)
    expect(patch).toHaveBeenCalledWith(1, { status: 'resolved', admin_note: '复查' })
    expect(f.feedbackBySegment.value.size).toBe(0)
    expect(f.activeFeedbackContext.value).toBeNull()
  })

  it('切换场次后忽略未完成的定位和结单回调', async () => {
    const f = setupFeedback()
    f.isAdminMode.value = true
    let finish!: () => void
    vi.spyOn(api.admin, 'patchFeedback').mockImplementation(() => new Promise(resolve => {
      finish = () => resolve({ ...report, status: 'resolved' })
    }))
    const locate = f.focusFeedbackInWorkbench(report)
    const resolve = f.resolveFeedbackInWorkbench(report)
    f.resetFeedback()
    f.sessionFeedbacks.value = [{ ...report, session_id: 5 }]
    finish()
    await Promise.all([locate, resolve])
    expect(f.selectTimelineItem).not.toHaveBeenCalled()
    expect(f.showToast).not.toHaveBeenCalled()
    expect(f.openSessionFeedbacks.value[0].session_id).toBe(5)
    expect(f.focusedFeedbackId.value).toBeNull()
  })
})
