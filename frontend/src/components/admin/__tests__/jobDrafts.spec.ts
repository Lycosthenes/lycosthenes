import { createApp, nextTick } from 'vue'
import { expect, it, vi } from 'vitest'
import { api, type AIDraftSegment } from '../../../api/client'
import { useAIJobDrafts } from '../../../composables/admin/useAIJobDrafts'
import AdminClaimsAndConflicts from '../AdminClaimsAndConflicts.vue'
import AIJobDraftList from '../AIJobDraftList.vue'

const draft: AIDraftSegment = {
  id: 'd1', start_time: 0, end_time: 85, kind: 'game', game_name: '原名', suggested_name: '建议名称',
  match_source: 'local', confidence: 85, note: '备注内容', evidence: '画面证据', status: 'adopted',
}
const response = { job_id: 7, session_id: 3, model: '', provider: '', summary: '', drafts: [draft] }

it('reuses a pending request when a job is collapsed and reopened, and caches the log in this panel', async () => {
  vi.spyOn(api.admin, 'listClaims').mockResolvedValue({ items: [], total: 0 })
  vi.spyOn(api.admin, 'listAIJobs').mockResolvedValue({
    items: [{
      job_id: 7, session_id: 3, stream_date: '', session_title: '测试', primary_bvid: '', model: '',
      total_drafts: 1, confirmed_drafts: 1, unconfirmed_count: 0, dismissed_count: 0, updated_at: '',
    }],
    total: 1,
  })
  let finish!: (value: typeof response) => void
  const fetchLog = vi.spyOn(api.admin, 'getAIJobDrafts').mockReturnValue(new Promise(resolve => { finish = resolve }))
  const root = document.createElement('div')
  const app = createApp(AdminClaimsAndConflicts, { mode: 'claims' })
  app.mount(root)
  const click = async (text: string) => {
    Array.from(root.querySelectorAll('button')).find(button => button.textContent?.trim() === text)!.click()
    await nextTick()
    await nextTick()
  }
  try {
    await click('视觉分段 Job 管理')
    await click('日志')
    expect(root.textContent).toContain('加载草稿识别日志')
    await click('日志')
    expect(root.textContent).not.toContain('加载草稿识别日志')
    await click('日志')
    finish(response)
    await vi.waitFor(() => expect(root.textContent).toContain('画面证据'))
    expect(root.textContent).toContain('建议名称')
    expect(root.textContent).toContain('已采纳')
    expect(root.textContent).toContain('备注内容')
    await click('日志')
    await click('日志')
    expect(fetchLog).toHaveBeenCalledExactlyOnceWith(7)
  } finally {
    app.unmount()
  }
})

it('collapses failed jobs and lets a retry return an empty result', async () => {
  const onError = vi.fn()
  const { jobLogs, toggleJobDrafts } = useAIJobDrafts(onError)
  const fetchLog = vi.spyOn(api.admin, 'getAIJobDrafts')
    .mockRejectedValueOnce(new Error('暂不可用'))
    .mockResolvedValueOnce({ ...response, drafts: [] })
  await toggleJobDrafts(7)
  expect(onError).toHaveBeenCalledWith('暂不可用')
  expect(jobLogs[7]).toBeUndefined()
  await toggleJobDrafts(7)
  await toggleJobDrafts(7)
  await toggleJobDrafts(7)
  expect(jobLogs[7]).toEqual({ expanded: true, drafts: [] })
  expect(fetchLog).toHaveBeenCalledTimes(2)
})

it('uses a compact view for the history of earlier attempts', () => {
  const root = document.createElement('div')
  const app = createApp(AIJobDraftList, { compact: true, drafts: [draft] })
  app.mount(root)
  expect(root.textContent).toContain('85%')
  expect(root.textContent).toContain('画面证据')
  expect(root.textContent).not.toContain('备注内容')
  expect(root.textContent).not.toContain('已采纳')
  app.unmount()
})
