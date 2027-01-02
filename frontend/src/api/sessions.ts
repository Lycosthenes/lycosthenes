import type { ReplayCounts, ReplayFilters, ReplayReport } from './replay'
import { cachedFetch, idbDelete, idbGet, idbSet } from '../lib/clientCache'
import { request, TIMELINE_IDB_TTL_MS } from './http'

export interface VideoPart {
  id: number
  video_id: number
  bvid: string
  cid: number
  page: number
  part_title: string
  duration: number
  start_offset: number
  gap_before_sec?: number
  recorded_clock?: string
  room_title?: string
  room_title_changed?: boolean
  // 多段官方回放串联模式下的前端增强元信息
  source_bvid?: string
  source_aid?: number
  source_label?: string
}

export type VideoSyncStatus = 'updating' | 'settled' | 'locked'

export type SessionCompletenessStatus =
  | 'live_updating'
  | 'waiting_official'
  | 'complete'
  | 'historical_archive'
  | 'missing_official'
  | 'missing_third_party'
  | 'duration_mismatch'

export interface SyncPolicy {
  auto_sync_enabled: boolean
  scan_interval_minutes: number
  updating_refresh_minutes: number
  settle_quiet_hours: number
  missing_grace_hours: number
  duration_mismatch_minutes: number
  recent_reconcile_days: number
  full_reconcile_enabled: boolean
  full_reconcile_interval_days: number
}

export interface SyncReconcileResult {
  scope: 'recent' | 'full' | string
  trigger: string
  days?: number
  pages_fetched: number
  scanned_items: number
  imported_videos: number
  updated_parts: number
  skipped_locked: number
  anomaly_checked: number
  anomaly_fixed: number
  aborted_by_risk?: boolean
  duration_sec: number
  errors?: string[]
  details?: string[]
}

export interface SyncRefreshResult {
  checked: number
  updated: number
  settled: number
  failed: number
  details?: string[]
}

export interface VideoItem {
  id: number
  session_id: number
  bvid: string
  aid: number
  title: string
  cover: string
  duration: number
  offset_sec: number
  pub_date: string
  stream_date: string
  owner_mid: number
  owner_name: string
  source_type: 'official' | 'third_party'
  variant?: 'official' | 'danmaku' | 'clean'
  sync_status?: VideoSyncStatus
  last_parts_changed_at?: string
  last_synced_at?: string
  title_games?: string[]
  parts?: VideoPart[]
  parts_count?: number
  segment_count: number
}

export interface SessionGameBadge {
  header_image?: string
  id: number
  name: string
  color: string
}

export interface StreamSession {
  report?: ReplayReport
  id: number
  stream_date: string
  title: string
  completeness_override?: '' | 'complete' | 'missing_official' | 'force_updating'
  completeness_note?: string
  completeness_status?: SessionCompletenessStatus
  completeness_detail?: string
  videos: VideoItem[]
  has_official: boolean
  has_third_party: boolean
  max_duration: number
  segment_count: number
  ai_draft_count?: number
  ai_job_status?: string
  games?: SessionGameBadge[]
}

export interface VideoMetaPartInput {
  cid: number
  page: number
  part_title: string
  duration: number
}

export interface VideoMetaInput {
  bvid: string
  aid?: number
  title: string
  cover?: string
  duration?: number
  pub_date?: string
  stream_date?: string
  owner_mid?: number
  owner_name?: string
  source_type?: 'official' | 'third_party' | string
  parts?: VideoMetaPartInput[]
}

export interface TaggedBvidEntry {
  session_id: number
  segment_count: number
  ai_draft_count?: number
  offset_sec: number
  source_type: string
  games?: SessionGameBadge[]
}

export interface TaggedSessionsIndexResponse {
  by_bvid: Record<string, TaggedBvidEntry>
  pure_data_mode: boolean
}

export interface SessionLookupResponse {
  pure_data_mode: boolean
  by_bvid: Record<string, TaggedBvidEntry>
}

export interface UnifiedTimelineFrame {
  global_index: number
  page: number
  cid: number
  local_ts: number
  video_ts: number
  stream_ts: number
  sheet_index: number
  img_x_len: number
  img_y_len: number
  offset_x: number
  offset_y: number
  width: number
  height: number
  // 多段官方回放串联模式下记录该帧归属的具体 BV 与场次时段标签
  bvid?: string
  aid?: number
  source_label?: string
}

export interface MergedTimelineSourceInfo {
  bvid: string
  aid?: number
  label: string
  title: string
  offset_sec: number
  duration: number
  parts_count: number
  frames_count: number
}

export interface TimelineShotsPayload {
  bvid: string
  session_id: number
  source_type: 'official' | 'third_party'
  variant?: 'official' | 'danmaku' | 'clean'
  title_games?: string[]
  owner_name: string
  offset_sec: number
  total_duration: number
  parts: VideoPart[]
  sheets: string[]
  total_frames: number
  frames: UnifiedTimelineFrame[]
  merged_sources?: MergedTimelineSourceInfo[]
}

export interface PartVideoshotCacheItem {
  cid: number
  data: {
    img_x_len: number
    img_y_len: number
    img_x_size: number
    img_y_size: number
    image: string[]
    index: number[]
  }
}

export interface VisualAlignMatchPair {
  target_page: number
  target_local_ts: number
  target_video_ts: number
  ref_page: number
  ref_local_ts: number
  ref_stream_ts: number
  similarity_pct: number
}

export interface VisualAlignResult {
  suggested_offset_sec: number
  confidence_pct: number
  avg_similarity_pct: number
  matched_frame_count: number
  ref_bvid: string
  target_bvid: string
  best_pairs?: VisualAlignMatchPair[]
}

export interface SyncResult {
  mode: 'latest' | 'older' | 'catchup_backup'
  imported_official: number
  imported_backup: number
  updated_parts?: number
  skipped_short: number
  scanned_official: number
  scanned_backup: number
  new_sessions: number
  target_date?: string
  trigger: string
}

export interface SyncStatus {
  running: boolean
  auto_sync_enabled: boolean
  interval_minutes: number
  policy?: SyncPolicy
  updating_videos?: number
  last_sync_at?: string
  last_refresh_at?: string
  last_full_reconcile_at?: string
  last_reconcile_result?: SyncReconcileResult
  last_error?: string
  last_result?: SyncResult
  official_has_more: boolean
  backup_has_more: boolean
  total_sessions: number
  untagged_sessions: number
  tagged_sessions: number
  missing_backup_sessions: number
  total_videos: number
}

export interface VideoJumpSource {
  bvid: string
  aid?: number
  source_type: 'official' | 'third_party'
  variant?: 'official' | 'danmaku' | 'clean'
  owner_mid?: number
  owner_name: string
  video_title: string
  offset_sec: number
  cid: number
  page: number
  part_title: string
  local_start: number
  clipped_head: boolean
  jump_url: string
}

export interface SessionPage {
  items: StreamSession[]
  total?: number
  page?: number
  page_size?: number
  has_more?: boolean
  issue_counts?: ReplayCounts
}

export const sessionsApi = {
  listSessions: (
    params?: { replay?: ReplayFilters; q?: string; mode?: string; tag_status?: string; completeness?: string; page?: number; page_size?: number },
    options?: {
      force?: boolean
      onRevalidated?: (data: SessionPage) => void
    }
  ) => {
    const sp = new URLSearchParams()
    if (params?.q) sp.set('q', params.q)
    if (params?.mode) sp.set('mode', params.mode)
    if (params?.tag_status) sp.set('tag_status', params.tag_status)
    if (params?.completeness) sp.set('completeness', params.completeness)
    if (params?.replay) {
      const { issue, variant, seconds } = params.replay
      sp.set('replay', '1')
      if (issue) sp.set('issue', issue)
      if (variant) sp.set('variant', variant)
      sp.set('min_gap', String(seconds))
    }
    if (params?.page) sp.set('page', String(params.page))
    if (params?.page_size) sp.set('page_size', String(params.page_size))
    const qs = sp.toString()
    return cachedFetch<SessionPage>({
      key: `sessions:${qs}`,
      storage: 'session',
      ttlMs: 60_000,
      maxStaleMs: 10 * 60_000,
      force: options?.force,
      onRevalidated: options?.onRevalidated,
      fetcher: () => request(`/api/v1/sessions?${qs}`),
    })
  },

  lookupSessionsByBVIDs: (bvids: string[]) =>
    request<SessionLookupResponse>('/api/v1/sessions/lookup', {
      method: 'POST',
      body: JSON.stringify({ bvids }),
    }),

  getSession: (id: number) => request<StreamSession>(`/api/v1/sessions/${id}`),

  getTaggedSessionsIndex: () =>
    request<TaggedSessionsIndexResponse>('/api/v1/sessions/tagged-index'),

  getVideoWithSession: (bvid: string, options?: { force?: boolean }) =>
    cachedFetch<{ video: VideoItem; session: StreamSession }>({
      key: `video_sess:${bvid}`,
      storage: 'memory',
      ttlMs: 60_000,
      maxStaleMs: 5 * 60_000,
      force: options?.force,
      fetcher: () => request(`/api/v1/videos/${bvid}`),
    }),

  importVideo: (payload: {
    input: string
    source_type?: string
    stream_date?: string
    session_id?: number
    force_new_session?: boolean
    offset_sec?: number
  }) =>
    request<VideoItem>('/api/v1/videos/import', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  alignVideo: (
    bvid: string,
    payload: {
      offset_sec?: number
      source_type?: 'official' | 'third_party'
      target_session_id?: number
      split_new_session?: boolean
    }
  ) =>
    request<{ video: VideoItem; session: StreamSession }>(`/api/v1/videos/${bvid}/align`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  autoVisualAlign: (bvid: string, payload?: { ref_bvid?: string; auto_apply?: boolean }) =>
    request<{ result: VisualAlignResult; applied: boolean }>(`/api/v1/videos/${bvid}/auto-align`, {
      method: 'POST',
      body: JSON.stringify(payload || {}),
    }),

  getSyncStatus: () => request<SyncStatus>('/api/v1/sync/status', { headers: { 'X-Lyco-Purpose': 'poll' } }),

  syncDualAccounts: (payload?: {
    mode?: 'latest' | 'older' | 'catchup_backup'
    count?: number
    sync_official?: boolean
    sync_backup?: boolean
  }) =>
    request<SyncResult & { status: SyncStatus }>('/api/v1/videos/sync-up', {
      method: 'POST',
      body: JSON.stringify({
        mode: 'latest',
        count: 12,
        sync_official: true,
        sync_backup: true,
        ...payload,
      }),
    }),

  invalidateTimelineCache: (bvid: string) => idbDelete(`timeline:${bvid}`),

  getVideoTimelineShots: async (bvid: string, options?: { force?: boolean }) => {
    const key = `timeline:${bvid}`
    if (!options?.force) {
      const cached = await idbGet<TimelineShotsPayload>(key, TIMELINE_IDB_TTL_MS)
      if (cached && Array.isArray(cached.frames) && cached.frames.length > 0) {
        return {
          ...cached,
          frames: cached.frames.map((f) => ({ ...f })),
        }
      }
    }
    const fresh = await request<TimelineShotsPayload>(`/api/v1/videos/${bvid}/timeline-shots`)
    if (fresh && Array.isArray(fresh.frames) && fresh.frames.length > 0) {
      void idbSet(key, fresh)
    }
    return fresh
  },

  cacheVideoShots: (bvid: string, parts: PartVideoshotCacheItem[]) =>
    request<{ bvid: string; cached_parts: number; skipped_parts: number }>(
      `/api/v1/videos/${encodeURIComponent(bvid)}/videoshot-cache`,
      {
        method: 'POST',
        body: JSON.stringify({ parts }),
      }
    ),
}
