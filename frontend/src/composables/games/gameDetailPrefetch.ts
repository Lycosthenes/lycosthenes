import { api } from '../../api/client'

const HOVER_DELAY_MS = 400

// 全部卡片共享一个预取名额，只保留最后一次悬停。点击直接走详情页原有的请求去重。
let activeId: number | undefined
let pending: { id: number; timer?: number } | undefined

async function runPending() {
  if (activeId !== undefined || !pending || pending.timer !== undefined) return
  const { id } = pending
  pending = undefined
  if (api.peekGameDetailCache(id)) return

  activeId = id
  try {
    await api.getGameDetail(id, { prefetch: true })
  } catch {
    // 预取失败不打扰用户，点击时可重新加载。
  } finally {
    activeId = undefined
    void runPending()
  }
}

export function scheduleGameDetailPrefetch(id: number) {
  clearTimeout(pending?.timer)
  pending = undefined
  if (activeId === id || api.peekGameDetailCache(id)) return

  const job = {
    id,
    timer: window.setTimeout(() => {
      if (pending !== job) return
      pending.timer = undefined
      void runPending()
    }, HOVER_DELAY_MS),
  }
  pending = job
  return () => {
    if (pending !== job) return
    clearTimeout(job.timer)
    pending = undefined
  }
}
