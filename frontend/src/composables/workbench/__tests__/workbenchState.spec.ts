import { afterEach, describe, expect, it, vi } from 'vitest'
import { effectScope, ref } from 'vue'
import { api, type AIDraftSegment, type AIAnalysisJob, type GameItem, type SegmentItem, type StreamSession } from '../../../api/client'
import { buildTimelineItems, itemSegmentUUID } from '../timelineItems'
import { useWorkbenchAI } from '../useWorkbenchAI'

const segment = (uuid: string, start: number, end: number, adopted = true) => ({
  uuid, start_time: start, end_time: end, game_id: 7, adopted, submitter_id: 'author',
} as SegmentItem)

const draft = (id: string, start: number, end: number, confidence = 80) => ({
  id, start_time: start, end_time: end, status: 'pending', confidence, game_name: '未知游戏',
} as AIDraftSegment)

describe('工作台的共享时间轴', () => {
  it('按草稿自身时长判断一半覆盖，并保留隐藏的人工备选统计', () => {
    const human = [segment('a', 50, 100), segment('b', 50, 90, false)]
    const ai = [draft('covered', 0, 100), draft('visible', 51, 151)]
    const main = buildTimelineItems(human, ai, false, 'author')
    expect(main.map(itemSegmentUUID)).toEqual(['a', 'ai-draft-visible'])
    expect(main[0]).toMatchObject({ is_mine: true, competing_count: 1 })
    expect(main[1]).toMatchObject({ adopted: true, is_unconfirmed: true })
    const all = buildTimelineItems(human, ai, true, '')
    expect(all.map(itemSegmentUUID)).toEqual(['ai-draft-covered', 'b', 'a', 'ai-draft-visible'])
    expect(all[0]).toMatchObject({ adopted: false, is_superseded: true })
    expect(all.filter((item) => item.adopted).map(itemSegmentUUID)).toEqual(main.map(itemSegmentUUID))
  })

  it('未生效的切片不挤掉 AI，起点相同的人工记录排在前面', () => {
    const list = buildTimelineItems([segment('other', 20, 90, false)], [draft('same', 20, 90)], true, '')
    expect(list.map((item) => item.key)).toEqual(['seg-other', 'ai-same'])
    expect(list[1].adopted).toBe(true)
  })
})

type DraftResponse = Awaited<ReturnType<typeof api.getSessionAIDrafts>>
function response(id: number, status: AIAnalysisJob['status']): DraftResponse {
  return {
    job: { id, status, drafts: [draft('a', 0, 60, 74), draft('b', 60, 120, 75)] },
    status: {},
  } as DraftResponse
}

const scopes: ReturnType<typeof effectScope>[] = []
function setup() {
  vi.useFakeTimers()
  const scope = effectScope()
  scopes.push(scope)
  const session = ref({ id: 1 } as StreamSession)
  const showToast = vi.fn()
  const refreshAllSessions = vi.fn(async () => {})
  const reloadSegments = vi.fn(async () => true)
  const ai = scope.run(() => useWorkbenchAI({
    session, video: ref(null), showToast, refreshAllSessions, reloadSegments, onDismiss: vi.fn(),
  }))!
  return { ai, scope, session, showToast, refreshAllSessions, reloadSegments }
}

afterEach(() => {
  for (const scope of scopes.splice(0)) scope.stop()
  vi.useRealTimers()
})

describe('工作台 AI 请求生命周期', () => {
  it('切换场次后丢弃旧请求结果，不再启动旧轮询', async () => {
    const { ai, session } = setup()
    let finish!: (data: DraftResponse) => void
    const request = vi.spyOn(api, 'getSessionAIDrafts')
      .mockImplementationOnce(() => new Promise((resolve) => { finish = resolve }))
      .mockResolvedValueOnce(response(2, 'done'))
    const first = ai.fetchSessionAIDrafts()
    session.value = { id: 2 } as StreamSession
    await ai.fetchSessionAIDrafts()
    finish(response(1, 'running'))
    await first
    await vi.advanceTimersByTimeAsync(5000)
    expect(request).toHaveBeenCalledTimes(2)
    expect(ai.aiJob.value?.id).toBe(2)
    expect(ai.highConfPendingDrafts.value.map((d) => d.id)).toEqual(['b'])
  })

  it('轮询遇到临时错误后重试，完成时仅刷新一次', async () => {
    const { ai, showToast, refreshAllSessions } = setup()
    const request = vi.spyOn(api, 'getSessionAIDrafts')
      .mockResolvedValueOnce(response(1, 'running'))
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValueOnce(response(1, 'done'))
    await ai.fetchSessionAIDrafts()
    await vi.advanceTimersByTimeAsync(8000)
    expect(request).toHaveBeenCalledTimes(3)
    expect(ai.isAIRunning.value).toBe(false)
    expect(showToast).toHaveBeenCalledTimes(1)
    expect(refreshAllSessions).toHaveBeenCalledTimes(1)
  })

  it('排队期间阻止重复提交，轮询从排队经过短暂断网到执行完成', async () => {
    const { ai, showToast, refreshAllSessions } = setup()
    const start = vi.spyOn(api, 'startSessionAIAnalysis').mockResolvedValueOnce({ job: response(1, 'queued').job! })
    const request = vi.spyOn(api, 'getSessionAIDrafts')
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValueOnce(response(1, 'running'))
      .mockResolvedValueOnce(response(1, 'done'))
    await ai.triggerAIAnalysis()
    expect(showToast).toHaveBeenCalledWith(expect.stringContaining('排队'), 'info')
    expect(ai.isAIRunning.value).toBe(true)
    await ai.triggerAIAnalysis()
    expect(start).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(5000)
    expect(ai.aiJob.value?.status).toBe('running')
    await vi.advanceTimersByTimeAsync(5000)
    expect(request).toHaveBeenCalledTimes(3)
    expect(ai.isAIRunning.value).toBe(false)
    expect(refreshAllSessions).toHaveBeenCalledTimes(1)
  })

  it.each(['done', 'canceled'] as const)('排队后直接变为 %s 时停止轮询', async (status) => {
    const { ai, refreshAllSessions } = setup()
    const request = vi.spyOn(api, 'getSessionAIDrafts')
      .mockResolvedValueOnce(response(1, 'queued'))
      .mockResolvedValueOnce(response(1, status))
    await ai.fetchSessionAIDrafts()
    expect(ai.isAIRunning.value).toBe(true)
    await vi.advanceTimersByTimeAsync(6000)
    expect(request).toHaveBeenCalledTimes(2)
    expect(ai.isAIRunning.value).toBe(false)
    expect(ai.aiJob.value?.status).toBe(status)
    expect(refreshAllSessions).toHaveBeenCalledTimes(status === 'done' ? 1 : 0)
  })

  it('重新分析时保留旧草稿，修改旧草稿后继续轮询新任务', async () => {
    const { ai } = setup()
    const old = response(10, 'done')
    const retry = response(11, 'running')
    retry.job!.draft_job_id = 10
    vi.spyOn(api, 'getSessionAIDrafts')
      .mockResolvedValueOnce(old)
      .mockResolvedValueOnce(retry)
      .mockResolvedValueOnce(response(11, 'done'))
    vi.spyOn(api, 'startSessionAIAnalysis').mockResolvedValueOnce({ job: { ...retry.job!, drafts: [] } })
    const update = vi.spyOn(api, 'updateSessionAIDraft').mockResolvedValueOnce({ job: old.job! })
    await ai.fetchSessionAIDrafts()
    await ai.triggerAIAnalysis()
    expect(ai.pendingAIDrafts.value).toHaveLength(2)
    await ai.updateDraftGame(ai.pendingAIDrafts.value[0]!, { id: 3 } as GameItem)
    expect(update).toHaveBeenCalledWith(1, 'a', { draft_job_id: 10, game_id: 3 })
    expect(ai.aiJob.value).toMatchObject({ id: 11, status: 'running', draft_job_id: 10 })
    await vi.advanceTimersByTimeAsync(2400)
    expect(ai.aiJob.value).toMatchObject({ id: 11, status: 'done' })
    expect(ai.pendingAIDrafts.value[0]?.draft_job_id).toBe(11)
  })

  it('打开选游戏弹窗后新结果完成，仍按弹窗原来的任务 ID 提交', async () => {
    const { ai } = setup()
    const old = response(1, 'done')
    const newer = response(2, 'done')
    vi.spyOn(api, 'getSessionAIDrafts')
      .mockResolvedValueOnce(old)
      .mockResolvedValueOnce(newer)
    const update = vi.spyOn(api, 'updateSessionAIDraft').mockRejectedValueOnce(new Error('草稿状态已变更'))
    await ai.fetchSessionAIDrafts()
    const selected = ai.pendingAIDrafts.value[0]!
    await ai.fetchSessionAIDrafts()
    await ai.updateDraftGame(selected, { id: 8 } as GameItem)
    expect(update).toHaveBeenCalledWith(1, 'a', { draft_job_id: 1, game_id: 8 })
    expect(ai.aiJob.value?.id).toBe(2)
  })

  it('任务失败后忽略和采纳都指向上一次成功的任务', async () => {
    const { ai } = setup()
    const failed = response(9, 'failed')
    failed.job!.draft_job_id = 8
    vi.spyOn(api, 'getSessionAIDrafts').mockResolvedValue(failed)
    const dismiss = vi.spyOn(api, 'dismissSessionAIDraft').mockResolvedValueOnce({ job: response(8, 'done').job! })
    const adopt = vi.spyOn(api, 'adoptSessionAIDrafts').mockResolvedValueOnce({
      job: response(8, 'done').job!, adopted_count: 1, segments: [],
    })
    await ai.fetchSessionAIDrafts()
    await ai.dismissAIDraft('b')
    await ai.adoptAIDrafts()
    expect(dismiss).toHaveBeenCalledWith(1, 'b', 8)
    expect(adopt).toHaveBeenCalledWith(1, expect.objectContaining({ draft_job_id: 8 }))
    expect(ai.aiJob.value).toMatchObject({ id: 9, status: 'failed', draft_job_id: 8 })
  })

  it('部分采纳后刷新失败也能看见实际成功与失败数量', async () => {
    const { ai, showToast, reloadSegments } = setup()
    reloadSegments.mockResolvedValueOnce(false)
    vi.spyOn(api, 'getSessionAIDrafts').mockResolvedValue(response(1, 'done'))
    vi.spyOn(api, 'adoptSessionAIDrafts').mockResolvedValueOnce({
      job: response(1, 'done').job!, adopted_count: 1, failed_draft_ids: ['b'], segments: [],
    })
    await ai.adoptAIDrafts(['a', 'b'])
    expect(showToast).toHaveBeenCalledWith(expect.stringContaining('已采纳 1 个片段，另有 1 条未提交，时间轴刷新失败'), 'warn')
  })

  it('离开工作台时清理定时器', async () => {
    const { ai, scope } = setup()
    const request = vi.spyOn(api, 'getSessionAIDrafts').mockResolvedValue(response(1, 'running'))
    await ai.fetchSessionAIDrafts()
    scope.stop()
    await vi.advanceTimersByTimeAsync(6000)
    expect(request).toHaveBeenCalledTimes(1)
  })
})
