import { reactive } from 'vue'
import { api, type SiteInfo, type StreamSession, type TaggedBvidEntry } from '../api/client'
import {
  createInitialFeedCursor,
  fetchLocalBiliBatch,
  mergeVideosIntoSessions,
  type LocalFeedCursor,
} from './biliBridge'

export interface LocalFeedState {
  sessions: StreamSession[]
  cursor: LocalFeedCursor
  batchCount: number
  totalFetchedOfficial: number
  totalFetchedBackup: number
  loading: boolean
  error: string
  lastStatusMsg: string
  dirty: boolean
}

const LOCAL_FEED_STORAGE_KEY = 'biliup_local_feed_v1'
const LOCAL_FEED_TTL_MS = 15 * 60 * 1000 // 15 分钟：刷新页面或从工作台返回时秒还原油猴直拉列表

interface PersistedLocalFeed {
  sessions: StreamSession[]
  cursor: LocalFeedCursor
  batchCount: number
  totalFetchedOfficial: number
  totalFetchedBackup: number
  lastStatusMsg: string
  savedAt: number
}

function loadPersistedFeed(): PersistedLocalFeed | null {
  if (typeof window === 'undefined') return null
  try {
    const raw = window.sessionStorage.getItem(LOCAL_FEED_STORAGE_KEY)
    if (!raw) return null
    const parsed = JSON.parse(raw) as PersistedLocalFeed
    if (!parsed || typeof parsed.savedAt !== 'number' || !Array.isArray(parsed.sessions)) return null
    if (Date.now() - parsed.savedAt > LOCAL_FEED_TTL_MS) {
      window.sessionStorage.removeItem(LOCAL_FEED_STORAGE_KEY)
      return null
    }
    return parsed
  } catch {
    return null
  }
}

function persistFeed() {
  if (typeof window === 'undefined') return
  try {
    const payload: PersistedLocalFeed = {
      sessions: state.sessions,
      cursor: state.cursor,
      batchCount: state.batchCount,
      totalFetchedOfficial: state.totalFetchedOfficial,
      totalFetchedBackup: state.totalFetchedBackup,
      lastStatusMsg: state.lastStatusMsg,
      savedAt: Date.now(),
    }
    window.sessionStorage.setItem(LOCAL_FEED_STORAGE_KEY, JSON.stringify(payload))
  } catch {
    // 忽略 sessionStorage 空间满，内存态继续生效
  }
}

function clearPersistedFeed() {
  if (typeof window === 'undefined') return
  try {
    window.sessionStorage.removeItem(LOCAL_FEED_STORAGE_KEY)
  } catch {
    // ignore
  }
}

const initialPersisted = loadPersistedFeed()

const state = reactive<LocalFeedState>({
  sessions: initialPersisted?.sessions || [],
  cursor: initialPersisted?.cursor || createInitialFeedCursor(),
  batchCount: initialPersisted?.batchCount || 0,
  totalFetchedOfficial: initialPersisted?.totalFetchedOfficial || 0,
  totalFetchedBackup: initialPersisted?.totalFetchedBackup || 0,
  loading: false,
  error: '',
  lastStatusMsg: initialPersisted?.lastStatusMsg || '',
  dirty: Boolean(initialPersisted && initialPersisted.sessions.length > 0),
})

async function lookupBvidsInChunks(bvids: string[]): Promise<Record<string, TaggedBvidEntry>> {
  const unique = Array.from(new Set(bvids.filter(Boolean)))
  if (unique.length === 0) return {}
  const merged: Record<string, TaggedBvidEntry> = {}
  const CHUNK_SIZE = 120
  for (let i = 0; i < unique.length; i += CHUNK_SIZE) {
    const chunk = unique.slice(i, i + CHUNK_SIZE)
    try {
      const res = await api.lookupSessionsByBVIDs(chunk)
      Object.assign(merged, res.by_bvid || {})
    } catch {
      // 服务端查询短暂异常时不阻塞已拉到的 B站视频展示
    }
  }
  return merged
}

export function hasMoreLocalBatches(): boolean {
  return state.cursor.officialHasMore || state.cursor.backupHasMore
}

export function markLocalFeedDirty() {
  state.dirty = true
}

/**
 * 拉取下一批 B站双号直播回放（油猴直连 B站 medialist → 仅把本批 BV 发给服务端 /api/v1/sessions/lookup）
 */
export async function loadNextLocalBatch(
  site: SiteInfo,
  opts?: { officialPs?: number; backupPs?: number; maxBackupPages?: number }
): Promise<{ addedVideos: number; fetchedOfficial: number; fetchedBackup: number }> {
  if (state.loading) {
    return { addedVideos: 0, fetchedOfficial: 0, fetchedBackup: 0 }
  }
  if (state.batchCount > 0 && !hasMoreLocalBatches()) {
    return { addedVideos: 0, fetchedOfficial: 0, fetchedBackup: 0 }
  }

  state.loading = true
  state.error = ''
  try {
    const batch = await fetchLocalBiliBatch(site, state.cursor, opts)
    state.cursor = batch.nextCursor
    state.batchCount += 1
    state.totalFetchedOfficial += batch.fetchedOfficial
    state.totalFetchedBackup += batch.fetchedBackup

    const batchBvids = batch.videos.map((v) => v.bvid)
    const lookupByBvid = await lookupBvidsInChunks(batchBvids)

    state.sessions = mergeVideosIntoSessions(state.sessions, batch.videos, lookupByBvid)
    state.dirty = false

    const matchedTagged = Object.values(lookupByBvid).filter(
      (e) => (e.segment_count || 0) > 0 || (e.ai_draft_count || 0) > 0
    ).length
    const backupNote = batch.backupError ? `（第三方拉取提示：${batch.backupError}）` : ''
    state.lastStatusMsg = `第 ${state.batchCount} 批直拉完成：官方 ${batch.fetchedOfficial} 条 · 第三方 ${batch.fetchedBackup} 条 · 命中服务端打标 ${matchedTagged} 条${backupNote}`
    persistFeed()

    return {
      addedVideos: batch.videos.length,
      fetchedOfficial: batch.fetchedOfficial,
      fetchedBackup: batch.fetchedBackup,
    }
  } catch (e: any) {
    state.error = e?.message || '油猴直连 B站拉取失败，请确认已启用油猴脚本并在浏览器登录 B站'
    throw e
  } finally {
    state.loading = false
  }
}

/**
 * 从头重新拉取第 1 批（用户手动点「刷新最新回放」时使用）
 */
export async function resetAndLoadFirstLocalBatch(site: SiteInfo) {
  state.sessions = []
  state.cursor = createInitialFeedCursor()
  state.batchCount = 0
  state.totalFetchedOfficial = 0
  state.totalFetchedBackup = 0
  state.error = ''
  state.lastStatusMsg = ''
  state.dirty = false
  clearPersistedFeed()
  return loadNextLocalBatch(site)
}

/**
 * 轻量刷新已拉取场次的服务端打标进度（不重拉 B站，仅发一次 POST /api/v1/sessions/lookup）
 */
export async function refreshLookupForLoadedSessions() {
  if (state.sessions.length === 0) return
  const allBvids: string[] = []
  for (const s of state.sessions) {
    for (const v of s.videos || []) {
      if (v.bvid) allBvids.push(v.bvid)
    }
  }
  if (allBvids.length === 0) return
  const lookupByBvid = await lookupBvidsInChunks(allBvids)
  state.sessions = mergeVideosIntoSessions(state.sessions, [], lookupByBvid)
  state.dirty = false
  persistFeed()
}

export const localFeedStore = {
  state,
  hasMore: hasMoreLocalBatches,
  loadNextBatch: loadNextLocalBatch,
  resetAndLoadFirstBatch: resetAndLoadFirstLocalBatch,
  refreshLookup: refreshLookupForLoadedSessions,
  markDirty: markLocalFeedDirty,
}
