import { computed, onScopeDispose, ref, watch, type Ref } from 'vue'
import { api, getNickname, notifyUnconfirmedUpdated, type AIAnalysisJob, type AIDraftSegment, type GameItem, type StreamSession, type VideoItem } from '../../api/client'

interface Options {
  session: Readonly<Ref<StreamSession | null>>
  video: Readonly<Ref<VideoItem | null>>
  showToast: (text: string, type?: 'info' | 'success' | 'warn') => void
  refreshAllSessions: () => Promise<void>
  reloadSegments: () => Promise<boolean>
  onDismiss: (draftId: string) => void
}

function isActive(status?: AIAnalysisJob['status']) {
  return status === 'queued' || status === 'running'
}

export function useWorkbenchAI({ session, video, showToast, refreshAllSessions, reloadSegments, onDismiss }: Options) {
  const aiJob = ref<AIAnalysisJob | null>(null)
  const startingAI = ref(false)
  const adoptingAI = ref(false)
  let aiPollTimer: number | undefined
  const draftJobId = computed(() => aiJob.value?.draft_job_id ?? (aiJob.value?.status === 'done' ? aiJob.value.id : undefined))
  const pendingAIDrafts = computed(() =>
    (aiJob.value?.drafts || [])
      .filter((d) => d.status === 'pending' && !d.adopted_segment_uuid)
      .map((d) => ({ ...d, draft_job_id: draftJobId.value }))
  )
  const highConfPendingDrafts = computed(() =>
    pendingAIDrafts.value.filter((d) => d.confidence >= 75)
  )
  const isAIRunning = computed(() => startingAI.value || isActive(aiJob.value?.status))

  let generation = 0
  let poll = 0

  function stopPolling() {
    clearTimeout(aiPollTimer)
    poll++
  }

  function reset() {
    generation++
    stopPolling()
    aiJob.value = null
    startingAI.value = false
    adoptingAI.value = false
  }

  watch(session, reset, { flush: 'sync' })
  onScopeDispose(reset)

  function schedulePoll(delay: number) {
    stopPolling()
    aiPollTimer = window.setTimeout(() => fetchSessionAIDrafts(true), delay)
  }

  async function fetchSessionAIDrafts(polling = false) {
    if (!session.value?.id || session.value.id < 0) return
    stopPolling()
    const request = poll
    try {
      const { job } = await api.getSessionAIDrafts(session.value.id, polling)
      if (request !== poll) return
      const previous = aiJob.value?.status
      aiJob.value = job
      if (isActive(job?.status)) {
        schedulePoll(2000)
      } else if (isActive(previous) && job?.status === 'done') {
        showToast('自动分段完成：已将 ' + job.drafts.length + ' 个分段同步至右侧本场共享时间轴', 'success')
        void refreshAllSessions()
      }
    } catch {
      if (request === poll && isActive(aiJob.value?.status)) schedulePoll(3000)
    }
  }

  async function triggerAIAnalysis(ignoreBudget = false): Promise<void> {
    if (!session.value || isAIRunning.value) return
    startingAI.value = true
    const current = generation
    try {
      const res = await api.startSessionAIAnalysis(session.value.id, video.value?.bvid, ignoreBudget)
      if (current !== generation) return
      stopPolling()
      // 新任务仍在排队或执行时，保留已有成果，直至收到新一轮成功结果。
      const previous = aiJob.value
      aiJob.value = previous && res.job.status !== 'done'
        ? { ...res.job, draft_job_id: draftJobId.value, drafts: previous.drafts }
        : res.job
      if (isActive(res.job.status)) {
        showToast(res.job.status === 'queued' ? 'AI 分析已排队，开始后会自动显示进度' : 'AI 分析已启动，进度显示在右侧时间轴顶部', 'info')
        schedulePoll(1800)
      } else if (res.job.status === 'done') {
        showToast('AI 分析已完成', 'success')
        void refreshAllSessions()
      } else {
        showToast(res.job.error_msg || res.job.stage || 'AI 分析未完成', 'warn')
      }
    } catch (e: any) {
      if (current !== generation) return
      const msg = e?.message || '启动 AI 分析失败'
      if (!ignoreBudget && (msg.includes('上限') || msg.includes('预算') || msg.includes('熔断'))) {
        const confirmed = window.confirm(`${msg}\n\n是否忽略本次预算/熔断限制，强行运行这一场分析？`)
        if (confirmed) {
          startingAI.value = false
          return await triggerAIAnalysis(true)
        }
      }
      showToast(msg, 'warn')
    } finally {
      if (current === generation) startingAI.value = false
    }
  }

  // 写入接口返回实际修改的成功任务。保留正在轮询的任务状态，并按服务器最新覆盖规则刷新。
  function refreshAfterWrite(saved: AIAnalysisJob) {
    const current = aiJob.value
    if (current && draftJobId.value === saved.id) {
      const visible = new Set(current.drafts.map((d) => d.id))
      aiJob.value = { ...current, drafts: saved.drafts.filter((d) => visible.has(d.id) && d.status === 'pending') }
    }
    void fetchSessionAIDrafts()
  }

  async function adoptAIDrafts(draftIds?: string[], minConfidence = 0) {
    if (!session.value || adoptingAI.value) return
    adoptingAI.value = true
    const current = generation
    try {
      const res = await api.adoptSessionAIDrafts(session.value.id, {
        draft_job_id: draftJobId.value,
        draft_ids: draftIds,
        min_confidence: minConfidence,
        nickname: getNickname(),
      })
      if (current !== generation) return
      refreshAfterWrite(res.job)
      const refreshed = await reloadSegments()
      if (current !== generation) return
      refreshAllSessions()
      notifyUnconfirmedUpdated()
      if (!refreshed) {
        const failed = res.failed_draft_ids?.length
        showToast(`已采纳 ${res.adopted_count} 个片段${failed ? `，另有 ${failed} 条未提交` : ''}，时间轴刷新失败，请刷新页面查看`, 'warn')
      } else if (res.failed_draft_ids?.length) {
        showToast(`已采纳 ${res.adopted_count} 个片段，另有 ${res.failed_draft_ids.length} 条未提交，请核对后重试`, 'warn')
      } else if (res.adopted_count > 0) {
        showToast(`✓ 已正式采纳并入库 ${res.adopted_count} 个片段（已同步至本场时间轴与首页陈列馆）`, 'success')
      } else {
        showToast('没有符合条件的待审核草稿可采纳', 'info')
      }
    } catch (e: any) {
      if (current !== generation) return
      showToast(e.message || '采纳草稿失败', 'warn')
    } finally {
      if (current === generation) adoptingAI.value = false
    }
  }

  async function dismissAIDraft(draftId: string) {
    if (!session.value) return
    const current = generation
    try {
      const res = await api.dismissSessionAIDraft(session.value.id, draftId, draftJobId.value)
      if (current !== generation) return
      refreshAfterWrite(res.job)
      onDismiss(draftId)
      refreshAllSessions()
      notifyUnconfirmedUpdated()
    } catch (e: any) {
      if (current !== generation) return
      showToast(e.message || '操作失败', 'warn')
    }
  }

  async function updateDraftGame(draft: AIDraftSegment, game: GameItem) {
    if (!session.value) return
    const current = generation
    try {
      const { job } = await api.updateSessionAIDraft(session.value.id, draft.id, {
        draft_job_id: draft.draft_job_id ?? draftJobId.value,
        game_id: game.id,
      })
      if (current !== generation) return
      refreshAfterWrite(job)
      notifyUnconfirmedUpdated()
      showToast('已将分段游戏更换为「' + game.name + '」', 'success')
    } catch (error: any) {
      if (current === generation) showToast(error.message || '更新分段游戏失败', 'warn')
    }
  }

  return {
    aiJob, startingAI, adoptingAI, pendingAIDrafts, highConfPendingDrafts,
    isAIRunning, fetchSessionAIDrafts, triggerAIAnalysis, adoptAIDrafts, dismissAIDraft, updateDraftGame,
  }
}
