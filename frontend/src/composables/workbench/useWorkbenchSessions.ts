import { computed, onMounted, onScopeDispose, ref, type Ref } from 'vue'
import { api, type StreamSession } from '../../api/client'
import { localFeedStore } from '../../lib/localFeedStore'
import { useSiteStore } from '../../stores/appStore'
import { useReplaySync } from '../useReplaySync'
import type { useToast } from '../useToast'

interface Options {
  session: Readonly<Ref<StreamSession | null>>
  canServerSync: Readonly<Ref<boolean>>
  showToast: ReturnType<typeof useToast>['show']
}

export function useWorkbenchSessions({ session, canServerSync, showToast }: Options) {
  const { ensureSiteInfo } = useSiteStore()
  const allSessions = ref<StreamSession[]>([])
  const currentSessionIndex = computed(() =>
    session.value ? allSessions.value.findIndex(s => s.id === session.value!.id) : -1
  )
  let revision = 0
  let disposed = false

  async function refreshAllSessions(forceRemote = false) {
    if (disposed) return
    const request = ++revision
    // 从回放列表进入时复用油猴已拉取的场次；服务端同步完成后直接刷新档案。
    if (!forceRemote && localFeedStore.state.sessions.length) {
      allSessions.value = localFeedStore.state.sessions
      return
    }
    try {
      const page = await api.listSessions({ page: 1, page_size: 30 }, {
        force: forceRemote,
        onRevalidated: data => {
          if (request === revision) allSessions.value = data.items
        },
      })
      if (request === revision) allSessions.value = page.items
    } catch {
      // 刷新失败时仍允许从之前的列表切换场次。
    }
  }

  const { syncStatus, syncingMode, hasMoreHistory, fetchSyncStatus, syncReplays } = useReplaySync(async status => {
    await refreshAllSessions(true)
    const result = status.last_result
    if (!disposed && result && (result.imported_official > 0 || result.imported_backup > 0)) {
      showToast(
        `后台自动获取到新直播：官方 +${result.imported_official}，备份 +${result.imported_backup}（共 ${status.total_sessions} 场可切换）`,
        'success'
      )
    }
  })

  async function fetchOlderSessions() {
    if (!canServerSync.value || !hasMoreHistory.value) return
    try {
      await syncReplays('older', async result => {
        await refreshAllSessions(true)
        if (disposed) return
        if (result.imported_official === 0 && result.imported_backup === 0) {
          showToast('已到达合集最早期，暂无更多历史直播', 'info')
        } else {
          showToast(
            `已自动获取新直播：官方 +${result.imported_official}，备份 +${result.imported_backup}（新增 ${result.new_sessions} 场）`,
            'success'
          )
        }
      })
    } catch (error) {
      showToast(error instanceof Error ? error.message : '自动获取直播失败', 'warn')
    }
  }

  onMounted(async () => {
    void refreshAllSessions()
    const info = await ensureSiteInfo()
    if (!disposed && info && !info.pure_data_mode) void fetchSyncStatus()
  })
  onScopeDispose(() => {
    disposed = true
    revision++
  })

  return {
    allSessions, currentSessionIndex, refreshAllSessions, fetchOlderSessions,
    syncStatus, fetchingMoreMode: syncingMode, canLoadOlderInDrawer: hasMoreHistory,
  }
}
