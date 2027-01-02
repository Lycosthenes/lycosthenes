import { reactive } from 'vue'
import { api, type AIDraftSegment } from '../../api/client'

interface JobLog {
  expanded: boolean
  drafts?: AIDraftSegment[]
}

export function useAIJobDrafts(onError: (message: string) => void) {
  const jobLogs = reactive<Record<number, JobLog>>({})

  async function toggleJobDrafts(jobId: number) {
    const log = jobLogs[jobId]
    if (log) {
      log.expanded = !log.expanded
      return
    }

    // 请求中保留该条目，快速收起再展开时沿用同一次请求。
    jobLogs[jobId] = { expanded: true }
    try {
      const { drafts } = await api.admin.getAIJobDrafts(jobId)
      jobLogs[jobId].drafts = drafts || []
    } catch (error) {
      delete jobLogs[jobId]
      onError((error instanceof Error && error.message) || '加载草稿日志失败')
    }
  }

  return { jobLogs, toggleJobDrafts }
}
