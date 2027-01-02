import { createApp, defineComponent, h, KeepAlive, nextTick, ref, type App } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, type StreamSession, type SyncStatus } from '../../api/client'
import { localFeedStore } from '../../lib/localFeedStore'
import { useReplaySync } from '../useReplaySync'
import { useWorkbenchSessions } from '../workbench/useWorkbenchSessions'

vi.mock('../../stores/appStore', () => ({
  useSiteStore: () => ({ ensureSiteInfo: async () => ({ pure_data_mode: true }) }),
}))

const running = { running: true, official_has_more: true, backup_has_more: false } as SyncStatus
const idle = { ...running, running: false, official_has_more: false }
const result = {
  mode: 'older', status: idle, imported_official: 1, imported_backup: 1,
  new_sessions: 1, skipped_short: 0, scanned_official: 2, scanned_backup: 2, trigger: 'manual',
} as const

let app: App | undefined
function mount<T>(setup: () => T) {
  const shown = ref(true)
  let state!: T
  const page = defineComponent({
    setup() {
      state = setup()
      return () => h('main')
    },
  })
  app = createApp(() => h(KeepAlive, () => shown.value ? h(page) : null))
  app.mount(document.createElement('div'))
  return { state, shown }
}

beforeEach(() => { vi.useFakeTimers() })
afterEach(() => {
  app?.unmount()
  app = undefined
  localFeedStore.state.sessions = []
  vi.useRealTimers()
})

describe('回放同步', () => {
  it('运行期间短暂断网会重试，结束时只刷新一次', async () => {
    const complete = vi.fn(async () => {})
    const read = vi.spyOn(api, 'getSyncStatus')
      .mockResolvedValueOnce(running).mockRejectedValueOnce(new Error('offline')).mockResolvedValue(idle)
    const { state } = mount(() => useReplaySync(complete))
    await state.fetchSyncStatus()
    expect(state.isAnySyncRunning.value).toBe(true)
    expect(state.hasMoreHistory.value).toBe(true)
    await vi.advanceTimersByTimeAsync(1799)
    expect(read).toHaveBeenCalledOnce()
    await vi.advanceTimersByTimeAsync(6000)
    expect(read).toHaveBeenCalledTimes(3)
    expect(complete).toHaveBeenCalledExactlyOnceWith(idle)
    expect(state.hasMoreHistory.value).toBe(false)
    expect(state.isAnySyncRunning.value).toBe(false)
  })

  it('缓存页面离开时暂停轮询，返回时检查是否完成', async () => {
    const complete = vi.fn(async () => {})
    const read = vi.spyOn(api, 'getSyncStatus').mockResolvedValueOnce(running).mockResolvedValue(idle)
    const { state, shown } = mount(() => useReplaySync(complete))
    await state.fetchSyncStatus()
    shown.value = false
    await nextTick()
    await vi.advanceTimersByTimeAsync(5000)
    expect(read).toHaveBeenCalledOnce()
    shown.value = true
    await nextTick()
    expect(complete).toHaveBeenCalledExactlyOnceWith(idle)
  })

  it('手动补齐只请求备份号，忽略旧状态响应和重复点击', async () => {
    let finish!: (status: SyncStatus) => void
    vi.spyOn(api, 'getSyncStatus').mockImplementation(() => new Promise(resolve => { finish = resolve }))
    const sync = vi.spyOn(api, 'syncDualAccounts').mockResolvedValue({ ...result, mode: 'catchup_backup' })
    const { state } = mount(() => useReplaySync(vi.fn()))
    const pending = state.fetchSyncStatus()
    const refresh = vi.fn(async () => {})
    const manual = state.syncReplays('catchup_backup', refresh)
    expect(state.syncingMode.value).toBe('catchup_backup')
    await state.syncReplays('latest', refresh)
    await manual
    finish(running)
    await pending
    expect(sync).toHaveBeenCalledExactlyOnceWith({
      mode: 'catchup_backup', count: 12, sync_official: false, sync_backup: true,
    })
    expect(refresh).toHaveBeenCalledOnce()
    expect(state.syncStatus.value).toEqual(idle)
    expect(state.isAnySyncRunning.value).toBe(false)
  })

  it('页面卸载后迟到的状态不能重启轮询', async () => {
    const read = vi.spyOn(api, 'getSyncStatus').mockResolvedValue(running)
    const { state } = mount(() => useReplaySync(vi.fn()))
    const pending = state.fetchSyncStatus()
    app!.unmount()
    app = undefined
    await pending
    await vi.advanceTimersByTimeAsync(6000)
    expect(read).toHaveBeenCalledOnce()
    expect(state.syncStatus.value).toBeNull()
  })
})

describe('工作台场次抽屉', () => {
  it('优先复用本地场次，同步时检查权限并强制刷新服务器列表', async () => {
    const local = { id: 1 } as StreamSession
    const older = { id: 2 } as StreamSession
    localFeedStore.state.sessions = [local]
    const canServerSync = ref(false)
    const list = vi.spyOn(api, 'listSessions').mockResolvedValue({ items: [older, local], has_more: false })
    const sync = vi.spyOn(api, 'syncDualAccounts').mockResolvedValue(result)
    const { state } = mount(() => useWorkbenchSessions({ session: ref(local), canServerSync, showToast: vi.fn() }))
    expect(state.currentSessionIndex.value).toBe(0)
    expect(list).not.toHaveBeenCalled()
    await state.fetchOlderSessions()
    expect(sync).not.toHaveBeenCalled()
    canServerSync.value = true
    await state.fetchOlderSessions()
    expect(sync).toHaveBeenCalledExactlyOnceWith({ mode: 'older', count: 12, sync_official: true, sync_backup: true })
    expect(list).toHaveBeenCalledWith({ page: 1, page_size: 30 }, expect.objectContaining({ force: true }))
    expect(state.currentSessionIndex.value).toBe(1)
    expect(state.canLoadOlderInDrawer.value).toBe(false)
    await state.fetchOlderSessions()
    expect(sync).toHaveBeenCalledOnce()
  })

  it('迟到的首屏列表及缓存更新都不能覆盖新列表', async () => {
    let finish!: () => void
    const list = vi.spyOn(api, 'listSessions')
      .mockImplementationOnce(() => new Promise(resolve => {
        finish = () => resolve({ items: [{ id: 1 } as StreamSession], has_more: false })
      }))
      .mockResolvedValue({ items: [{ id: 2 } as StreamSession], has_more: false })
    const { state } = mount(() => useWorkbenchSessions({
      session: ref(null), canServerSync: ref(false), showToast: vi.fn(),
    }))
    await state.refreshAllSessions()
    finish()
    await nextTick()
    list.mock.calls[0][1]?.onRevalidated?.({ items: [], has_more: false })
    expect(state.allSessions.value.map(row => row.id)).toEqual([2])
  })
})
