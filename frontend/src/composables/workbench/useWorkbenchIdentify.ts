import { ref, shallowReactive, shallowRef } from 'vue'
import { api, getNickname, notifyUnconfirmedUpdated } from '../../api/client'
import type { useToast } from '../useToast'
import { captureRangeThumbDataURL } from './timelineComposer'
import type { UnifiedTimelineItem } from './types'
import type { SubmissionRange, useWorkbenchData } from './useWorkbenchData'
import type { WorkbenchDraft, useWorkbenchMarks } from './useWorkbenchMarks'

interface Options {
  data: Pick<ReturnType<typeof useWorkbenchData>, 'timeline' | 'getSubmissionRange' | 'workspaceGuard' | 'reloadSegments'>
  marks: Pick<ReturnType<typeof useWorkbenchMarks>, 'draft' | 'continueIfUnchanged'>
  showToast: ReturnType<typeof useToast>['show']
}

type HelpForm = {
  clue: string
  thumb: string
  generating: boolean
} & (
  | { mode: 'create'; draft: WorkbenchDraft; range: SubmissionRange }
  | { mode: 'return'; uuid: string; range: Pick<SubmissionRange, 'start_time' | 'end_time'> }
)

export function useWorkbenchIdentify({ data, marks, showToast }: Options) {
  // 每次打开创建独立表单，保留提交时的打标对象，防止旧预览和请求覆盖新表单。
  const helpForm = shallowRef<HelpForm | null>(null)
  const submittingHelpIdentify = ref(false)

  async function preview(form: HelpForm) {
    const active = shallowReactive(form)
    helpForm.value = active
    const { start_time, end_time } = active.range
    try {
      active.thumb = await captureRangeThumbDataURL(data.timeline.value, start_time, end_time)
    } catch {
      // 截图不可用时，仍可附带时间区间和文字线索发布。
      active.thumb = ''
    } finally {
      active.generating = false
    }
  }

  function openHelpIdentifyModal() {
    const draft = marks.draft.value
    const range = draft && data.getSubmissionRange(draft.start, draft.end)
    if (!draft || !range) {
      showToast('请先在雪碧图上点选未知片段的【起点】和【终点】', 'warn')
      return
    }
    if (draft.end - draft.start < 30) {
      showToast('帮认片段时长至少需要 30 秒', 'warn')
      return
    }
    return preview({
      mode: 'create', draft, range,
      clue: draft.note, thumb: '', generating: true,
    })
  }

  function openReturnSegmentModal(item: UnifiedTimelineItem) {
    if (!item.segment?.uuid) return
    return preview({
      mode: 'return', uuid: item.segment.uuid, range: { start_time: item.start_time, end_time: item.end_time },
      clue: `原标《${item.game_name}》拿不准，打回协作广场求大佬帮认`, thumb: '', generating: true,
    })
  }

  async function submitHelpIdentifyRequest() {
    const form = helpForm.value
    if (!form || form.generating || submittingHelpIdentify.value) return
    const current = data.workspaceGuard()
    const details = {
      clue_note: form.clue.trim() || undefined,
      nickname: getNickname() || undefined,
      thumb_data_url: form.thumb || undefined,
    }
    submittingHelpIdentify.value = true
    try {
      if (form.mode === 'return') {
        await api.returnSegmentToIdentify(form.uuid, details)
      } else {
        await api.createUnconfirmedRequest({ ...form.range, ...details })
      }
      if (!current()) return
      notifyUnconfirmedUpdated()
      const active = helpForm.value === form
      if (active) helpForm.value = null
      if (form.mode === 'return') {
        const refreshed = await data.reloadSegments()
        if (!current() || helpForm.value) return
        if (!refreshed) {
          showToast('已打回帮认池，时间轴刷新失败，请刷新页面查看', 'warn')
        } else {
          showToast('✓ 已将该片段打回「协作广场 · 帮认游戏」，其他观众认出后将自动入库！', 'success')
        }
      } else if (active) {
        marks.continueIfUnchanged(form.draft)
        showToast('✓ 已发布到「协作广场 · 帮认游戏」！认出后你与认领者都将获得贡献积分！', 'success')
      }
    } catch (error) {
      if (current() && helpForm.value === form) showToast(error instanceof Error ? error.message : '发布帮认求助失败', 'warn')
    } finally {
      if (current()) submittingHelpIdentify.value = false
    }
  }

  return { helpForm, submittingHelpIdentify, openHelpIdentifyModal, openReturnSegmentModal, submitHelpIdentifyRequest }
}
