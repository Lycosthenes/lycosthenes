import { computed, onActivated, onDeactivated, onScopeDispose, ref } from 'vue'
import { api, type SyncResult, type SyncStatus } from '../api/client'

type CompletedSync = SyncResult & { status: SyncStatus }

// 回放列表和工作台共用同步请求与轮询，各自决定完成后刷新哪些数据。
export function useReplaySync(onBackgroundComplete: (status: SyncStatus) => Promise<void>) {
  const syncStatus = ref<SyncStatus | null>(null)
  const syncingMode = ref<SyncResult['mode'] | null>(null)
  const isAnySyncRunning = computed(() => syncingMode.value !== null || !!syncStatus.value?.running)
  const hasMoreHistory = computed(() => {
    const status = syncStatus.value
    return !status || status.official_has_more || status.backup_has_more
  })

  let timer: number | undefined
  let revision = 0
  let enabled = false
  let paused = false
  let disposed = false

  function stopPolling() {
    clearTimeout(timer)
    revision++
  }

  function schedulePoll() {
    if (disposed || paused || !syncStatus.value?.running) return
    clearTimeout(timer)
    timer = window.setTimeout(fetchSyncStatus, 1800)
  }

  async function fetchSyncStatus() {
    enabled = true
    if (disposed || paused || syncingMode.value) return
    stopPolling()
    const request = revision
    let status: SyncStatus
    try {
      status = await api.getSyncStatus()
    } catch {
      // 已知有任务运行时，短暂断网后继续检查，避免按钮一直停在同步中。
      if (request === revision) schedulePoll()
      return
    }
    if (request !== revision) return
    const wasRunning = syncStatus.value?.running
    syncStatus.value = status
    if (status.running) schedulePoll()
    else if (wasRunning) await onBackgroundComplete(status)
  }

  async function syncReplays(mode: SyncResult['mode'], onSuccess: (result: CompletedSync) => Promise<void>) {
    if (disposed || paused || isAnySyncRunning.value) return
    stopPolling()
    syncingMode.value = mode
    try {
      const result = await api.syncDualAccounts({
        mode, count: 12, sync_official: mode !== 'catchup_backup', sync_backup: true,
      })
      if (disposed) return
      syncStatus.value = result.status
      await onSuccess(result)
    } catch (error) {
      if (!disposed) throw error
    } finally {
      syncingMode.value = null
      schedulePoll()
    }
  }

  onDeactivated(() => {
    paused = true
    stopPolling()
  })
  onActivated(() => {
    if (!paused) return
    paused = false
    if (enabled) void fetchSyncStatus()
  })
  onScopeDispose(() => {
    disposed = true
    stopPolling()
  })

  return { syncStatus, syncingMode, isAnySyncRunning, hasMoreHistory, fetchSyncStatus, syncReplays }
}
