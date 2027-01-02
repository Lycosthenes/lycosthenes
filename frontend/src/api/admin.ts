import { invalidateCacheByPrefix } from '../lib/clientCache'
import { identityForRequest } from '../lib/identity'
import { getAdminToken, request } from './http'
import { monitorApi } from './monitor'
import type { AIDraftSegment, AdminUnconfirmedRequestItem, FeedbackItem, SegmentItem } from './collab'
import type { GameItem } from './games'
import type {
  StreamSession,
  SyncPolicy,
  SyncReconcileResult,
  SyncRefreshResult,
  SyncResult,
  SyncStatus,
  VideoItem,
  VideoSyncStatus,
} from './sessions'
import type { GuestbookMessageItem } from './site'

export interface AdminAIConfig {
  provider: 'disabled' | 'openai' | 'anthropic' | 'external'
  base_url: string
  api_key?: string
  has_api_key?: boolean
  api_key_masked?: string
  model: string
  custom_prompt: string
  timeout_sec: number
  assist_provider?: '' | 'disabled' | 'openai' | 'anthropic'
  assist_base_url?: string
  assist_api_key?: string
  has_assist_api_key?: boolean
  assist_api_key_masked?: string
  assist_model?: string
  assist_min_confidence?: number
  assist_on_low_res?: boolean
  auto_tag_enabled: boolean
  auto_tag_max_per_day: number
  daily_max_jobs: number
  monthly_max_jobs: number
  daily_max_tokens: number
  monthly_max_tokens: number
  daily_budget: number
  monthly_budget: number
  currency: '$' | '¥' | '€' | string
  input_price_per_1m: number
  output_price_per_1m: number
  warn_threshold_percent: number
  consecutive_fail_max: number
  circuit_broken?: boolean
  circuit_reason?: string
  circuit_broken_at?: string
  consecutive_failures?: number
}

export interface AIQuotaPeriodUsage {
  jobs: number
  auto_jobs: number
  input_tokens: number
  output_tokens: number
  total_tokens: number
  cost: number
}

export interface AIQuotaSnapshot {
  provider: string
  model: string
  configured: boolean
  currency: string
  status: 'ok' | 'warning' | 'blocked' | 'disabled'
  status_reason?: string
  circuit_broken: boolean
  circuit_reason?: string
  circuit_broken_at?: string
  consecutive_failures: number
  warn_threshold_percent: number
  today: AIQuotaPeriodUsage
  month: AIQuotaPeriodUsage
  limits: {
    daily_max_jobs: number
    monthly_max_jobs: number
    daily_max_tokens: number
    monthly_max_tokens: number
    daily_budget: number
    monthly_budget: number
    auto_tag_enabled: boolean
    auto_tag_max_per_day: number
  }
  percents: {
    daily_jobs: number
    monthly_jobs: number
    daily_tokens: number
    monthly_tokens: number
    daily_budget: number
    monthly_budget: number
    max_percent: number
  }
  server_date: string
}

export interface AITestResult {
  ok: boolean
  provider: string
  model: string
  endpoint: string
  latency_ms: number
  message: string
  error_kind?: string
}

export interface SystemAlertItem {
  id: number
  dedup_key?: string
  category: 'ai_quota' | 'ai_error' | 'bili_risk' | 'sync_error' | string
  severity: 'info' | 'warning' | 'critical' | string
  title: string
  message: string
  acknowledged: boolean
  notified_at?: string
  created_at: string
}

export interface AlertChannelConfig {
  id: string
  type: 'webhook' | 'feishu' | 'dingtalk' | 'wecom' | 'discord' | 'telegram' | 'bark'
  name: string
  enabled: boolean
  url: string
  secret: string
  chat_id: string
  min_sev: 'info' | 'warning' | 'critical'
}

export interface AlertChannelsStore {
  enabled: boolean
  channels: AlertChannelConfig[]
}

export interface AdminTitleRulesConfig {
  include_regex?: string
  exclude_regex?: string
  case_insensitive?: boolean
  date_regex?: string
  variant_clean_regex?: string
  variant_danmaku_regex?: string
  game_extract_regex?: string
  title_clean_regex?: string
}

export interface AdminBackupSourceConfig {
  id: string
  mid: number
  name: string
  short_name: string
  remark?: string
  list_type: number
  biz_id: number
  title_include: string
  title_exclude?: string[]
  title_rules?: AdminTitleRulesConfig
  exclude_series_ids?: number[]
  variant_mode: 'default_danmaku' | 'default_clean' | string
  parser_profile: string
  priority: number
  archived: boolean
  archived_until?: string
  min_duration_sec: number
}

export interface AdminSourcesConfig {
  target_up_mid: number
  target_up_name: string
  official_remark?: string
  official_series_id: number
  official_title_rules?: AdminTitleRulesConfig
  backup_sources: AdminBackupSourceConfig[]
}

export interface AdminPreviewTitleRulesRequest {
  source_kind: 'official' | 'backup'
  mid?: number
  list_type?: number
  biz_id?: number
  variant_mode?: string
  min_duration_sec?: number
  title_include?: string
  title_exclude?: string[]
  title_rules: AdminTitleRulesConfig
  sample_mode: 'local' | 'live' | 'custom'
  custom_titles?: string[]
  limit?: number
}

export interface AdminPreviewTitleRuleItem {
  bvid?: string
  title: string
  duration?: number
  pub_date?: string
  included: boolean
  matched_rule: string
  reason: string
  extracted_date?: string
  effective_date?: string
  extracted_hour: number
  extracted_variant?: string
  effective_variant?: string
  extracted_games?: string[]
  effective_games?: string[]
  cleaned_title?: string
}

export interface AdminPreviewTitleRulesResponse {
  sample_mode: string
  summary: {
    total: number
    included: number
    excluded: number
    date_extracted: number
    games_extracted: number
  }
  items: AdminPreviewTitleRuleItem[]
}

export interface AdminOverview {
  ok: boolean
  pure_data_mode: boolean
  readonly_mode?: boolean
  stats: {
    total_sessions: number
    tagged_sessions: number
    total_videos: number
    total_games: number
    total_segments: number
    locked_segments: number
    disputed_segments: number
    shadow_segments: number
    trash_segments?: number
    overlap_conflicts?: number
    total_contributors: number
    shadowbanned_users: number
    total_votes: number
    pending_ai_sessions: number
    active_unconfirmed?: number
    recent_claims_24h?: number
    recent_segments_24h?: number
    open_feedback?: number
    guestbook_unreplied?: number
    unacked_alerts?: number
    ai_circuit_broken?: boolean
    ai_running_jobs?: number
    ai_queued_jobs?: number
    sync_running?: boolean
  }
}

export interface AIQueueState {
  paused: boolean
  max_concurrency: number
  running_count: number
  queued_count: number
  done_24h: number
  failed_24h: number
  unresolved_failed?: number
}

export interface AdminTaskAIJobAttempt {
  id: number
  attempt: number
  retry_of_job_id?: number
  bvid: string
  provider: string
  model: string
  status: 'queued' | 'running' | 'done' | 'failed' | 'canceled' | string
  stage: string
  trigger: string
  summary?: string
  drafts_count: number
  input_tokens: number
  output_tokens: number
  estimated_cost: number
  error_kind?: string
  error_msg?: string
  started_at?: string
  finished_at?: string
  created_at: string
  updated_at: string
}

export interface AdminTaskAIJobRow {
  id: number
  session_id: number
  stream_date: string
  session_title: string
  bvid: string
  provider: string
  model: string
  status: 'queued' | 'running' | 'done' | 'failed' | 'canceled' | string
  stage: string
  progress: number
  trigger: string
  retry_of_job_id?: number
  attempt: number
  superseded_by?: number
  superseded_status?: string
  history?: AdminTaskAIJobAttempt[]
  summary?: string
  drafts_count: number
  frames_analyzed: number
  input_tokens: number
  output_tokens: number
  estimated_cost: number
  error_kind?: string
  error_msg?: string
  started_at?: string
  finished_at?: string
  created_at: string
  updated_at: string
}

export interface SyncTaskRunItem {
  id: number
  kind: string
  trigger: string
  status: 'running' | 'done' | 'failed' | string
  summary: string
  imported: number
  updated: number
  scanned: number
  error_msg?: string
  started_at: string
  finished_at?: string
  duration_ms: number
}

interface RecentTaskMetrics {
  done: number
  failed: number
  interrupted: number
  canceled: number
  failure_rate: number | null
  mean_run_ms: number | null
  mean_queue_ms: number | null
}

interface SessionLatency {
  samples: number
  p95_ms: number | null
}

export interface TaskDiagnostics {
  tasks_24h: { as_of: string; ai: RecentTaskMetrics; sync: RecentTaskMetrics }
  cache: {
    hit_rate: number | null
    hits: number
    misses: number
    evictions: number
    entries: number
    bytes: number
    max_entries: number
    max_bytes: number
    session_builds: number
    session_build_failures: number
  }
  sessions_hit: SessionLatency
  sessions_miss: SessionLatency
  db_driver: string
  queries: {
    enabled: boolean
    slow_threshold_ms: number
    slow_count: number
    slow_total_ms: number
    sqlite_busy_count: number
    sqlite_locked_count: number
    sqlite_contention_total_ms: number
  }
  pool: { in_use: number; idle: number; wait_count: number; wait_ms: number }
}

export interface AdminTasksOverview {
  diagnostics?: TaskDiagnostics
  ai_status: {
    configured: boolean
    provider: string
    model: string
    running_jobs: number
    quota_status: string
    circuit_broken: boolean
    circuit_reason?: string
  }
  ai_queue: AIQueueState
  ai_quota: AIQuotaSnapshot | null
  sync_status: (SyncStatus & { current_task_kind?: string; current_task_trigger?: string }) | null
  sync_runs: SyncTaskRunItem[]
  unacked_alerts: number
}

export interface BatchEnqueueResult {
  enqueued: number
  skipped: number
  job_ids: number[]
  skip_reason?: string
}

export interface AdminSiteSettings {
  readonly_mode: boolean
  min_trust_write: number
  announcement: string
  announcement_level: 'info' | 'warning' | 'success'
  guestbook_mode: 'open' | 'readonly' | 'hidden'
  site_title: string
  gallery_title: string
}

export interface AdminConflictSegment {
  uuid: string
  session_id: number
  bvid: string
  start_time: number
  end_time: number
  game_id: number
  game_name: string
  game_color: string
  sub_tag?: string
  note?: string
  submitter_id: string
  submitter_nickname?: string
  submitter_trust_level: number
  upvotes: number
  downvotes: number
  score: number
  locked: boolean
  created_at: string
}

export interface AdminConflictGroup {
  session_id: number
  stream_date: string
  session_title: string
  primary_bvid: string
  overlap_sec: number
  reason: string
  segments: AdminConflictSegment[]
}

export interface AdminTrashSegment extends SegmentItem {
  session_date?: string
  session_title?: string
  submitter_nickname?: string
  deleted_at_iso?: string
}

export interface AdminClaimItem {
  id: number
  session_id: number
  draft_id: string
  prev_label: string
  start_time: number
  end_time: number
  game_id: number
  game_name: string
  sub_tag?: string
  adopted_segment_uuid?: string
  submitter_id: string
  nickname?: string
  ip_hash?: string
  status: 'active' | 'reverted' | string
  reverted_at?: string
  created_at: string
  session_date?: string
  session_title?: string
  primary_bvid?: string
  thumb_url?: string
  submitter_trust_level?: number
  submitter_shadowbanned?: boolean
}

export interface AdminAIJobSummary {
  job_id: number
  session_id: number
  stream_date: string
  session_title: string
  primary_bvid: string
  model: string
  total_drafts: number
  confirmed_drafts: number
  unconfirmed_count: number
  dismissed_count: number
  updated_at: string
}

export interface CoverMeta {
  exists: boolean
  is_local: boolean
  width?: number
  height?: number
  file_size?: number
  orientation?: 'landscape' | 'portrait' | 'square' | ''
  low_res?: boolean
}

export interface AdminGameSummary {
  total: number
  steam: number
  non_steam: number
  category: number
  no_cover: number
  portrait_or_low_res: number
  missing_platforms: number
  missing_genres: number
  missing_release: number
  missing_name_en: number
  missing_ext_id: number
  english_only_name: number
  orphans: number
  has_parent: number
}

export interface AdminGameItem extends GameItem {
  cover_meta?: CoverMeta
  missing_flags?: string[]
  is_orphan?: boolean
}

export interface AdminDuplicateGamePair {
  game_a: GameItem
  count_a: number
  ai_count_a?: number
  sessions_a?: number
  game_b: GameItem
  count_b: number
  ai_count_b?: number
  sessions_b?: number
  reason: string
  confidence?: 'high' | 'medium' | 'low' | string
}

export interface AdminMergePreview {
  source_game: GameItem
  target_game: GameItem
  moved_segments: number
  moved_children: number
  updated_ai_jobs: number
  updated_ai_drafts: number
  result_aliases: string
  will_inherit_cover: boolean
}

export interface AdminEnrichSuggestion {
  origins?: Record<string, string>
  bound_ids?: Record<string, string>
  game_id: number
  game_name: string
  source: 'steam' | 'bangumi_id' | 'bangumi_exact' | string
  confidence: 'high' | 'medium' | string
  current: Record<string, string>
  proposed: Record<string, string>
  bangumi_id?: number
  header_image?: string
}

export interface AdminHealthCheckReport {
  checked_at: string
  overlap_conflicts: number
  abnormal_segments: Array<{
    uuid: string
    session_id: number
    bvid: string
    game_name: string
    start_time: number
    end_time: number
    duration: number
    issue: string
  }>
  empty_sessions: Array<{ id: number; stream_date: string; title: string }>
  same_day_multi: Array<{ stream_date: string; count: number; session_ids: number[]; titles: string[] }>
  unaligned_videos: Array<{
    session_id: number
    stream_date: string
    bvid: string
    title: string
    duration: number
    official_duration: number
  }>
  no_cover_games: GameItem[]
  zero_seg_games: number
}

export interface AdminContributor {
  user_id: string
  nickname?: string
  reputation: number
  total_segments: number
  total_votes: number
  trust_level: number
  shadowbanned: boolean
  account_masked?: string
  last_ip_hash?: string
  created_at: string
  updated_at: string
}

export interface ContributorMergePlan {
  source_id: string
  target_id: string
  counts: Record<string, number>
  reputation: number
  revision: string
}

export interface AdminIPClustersPayload {
  clusters: Array<{
    ip_hash: string
    account_count: number
    shadowban_count: number
    total_segments: number
    accounts: AdminContributor[]
  }>
  radar: Array<
    AdminContributor & {
      live_segments: number
      total_downvotes: number
      neg_segments: number
      risk_reason: string
    }
  >
}

export interface AdminSystemStatus {
  pure_data_mode: boolean
  started_at: string
  uptime_sec: number
  go_version: string
  goroutines: number
  heap_alloc_bytes: number
  sqlite_path: string
  sqlite_size_bytes: number
  sqlite_wal_bytes: number
  thumbs_total_files: number
  thumbs_total_bytes: number
  thumbs_orphan_files: number
  thumbs_orphan_bytes: number
  server_time: string
}

export interface AdminAnalyticsPayload {
  daily: Array<{ date: string; segments: number; claims: number; votes: number; guestbook: number }>
  month_coverage: Array<{
    month: string
    total_sessions: number
    manual_covered: number
    ai_only_covered: number
    uncovered: number
    unconfirmed_count: number
  }>
}

export interface AdminAuditLog {
  id: number
  actor_id: string
  action: string
  target_type: string
  target_id: string
  detail?: string
  detail_json?: string
  created_at: string
}

export interface AdminVoteItem {
  id: number
  segment_uuid: string
  user_id: string
  direction: number
  weight: number
  ip_hash?: string
  shadow_hidden?: boolean
  created_at: string
}

export interface UIPreferenceBucket {
  total_uv: number
  rail_uv: number
  heatmap_uv: number
  rail_pct: number
  heatmap_pct: number
  initial_rail_uv: number
  initial_heatmap_uv: number
  rail_to_heatmap: number
  heatmap_to_rail: number
  manual_switch_uv: number
  recent_7d_uv: number
}

export interface AdminUIPreferenceStats {
  feature: string
  generated_at: string
  overall: UIPreferenceBucket
  desktop: UIPreferenceBucket
  mobile: UIPreferenceBucket
}

// 管理员后台 CRUD & 反捣乱治理（全部仅挂在本机管理端口 127.0.0.1:8081）
export const adminApi = {
  monitor: monitorApi,
  getOverview: () => request<AdminOverview>('/api/v1/admin/overview'),

  getAnalytics: () => request<AdminAnalyticsPayload>('/api/v1/admin/analytics'),

  getUIPreferenceStats: (feature = 'game_timeline_view') =>
    request<AdminUIPreferenceStats>(`/api/v1/admin/telemetry/ui-preference?feature=${encodeURIComponent(feature)}`),

  getHealthCheck: () => request<AdminHealthCheckReport>('/api/v1/admin/health-check'),

  getSiteSettings: () => request<AdminSiteSettings>('/api/v1/admin/site-settings'),

  updateSiteSettings: (payload: Partial<AdminSiteSettings>) =>
    request<AdminSiteSettings>('/api/v1/admin/site-settings', {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),

  getSystemStatus: () => request<AdminSystemStatus>('/api/v1/admin/system/status'),

  cleanupOrphanThumbs: () =>
    request<{ ok: boolean; removed: number; freed_bytes: number }>('/api/v1/admin/system/cleanup-thumbs', {
      method: 'POST',
    }),

  downloadSQLiteBackup: async () => {
    const headers = new Headers()
    headers.set('X-Lyco-Client', 'admin')
    const privateID = await identityForRequest()
    if (privateID) headers.set('X-Private-User-ID', privateID)
    const token = getAdminToken()
    if (token) headers.set('X-Admin-Token', token)
    const res = await fetch('/api/v1/admin/backup/sqlite', { headers })
    if (!res.ok) {
      const d = await res.json().catch(() => ({}))
      throw new Error(d.error || `备份下载失败 (${res.status})`)
    }
    const blob = await res.blob()
    const cd = res.headers.get('Content-Disposition') || ''
    const m = cd.match(/filename="([^"]+)"/)
    const filename = m?.[1] || `biliup-clip-db-${new Date().toISOString().slice(0, 10)}.db`
    return { blob, filename }
  },

  listConflicts: () => request<{ items: AdminConflictGroup[]; total: number }>('/api/v1/admin/conflicts'),

  resolveConflict: (payload: { keep_uuid?: string; lock_kept?: boolean; delete_uuids?: string[] }) =>
    request<{ ok: boolean; keep_uuid: string; deleted_count: number }>('/api/v1/admin/conflicts/resolve', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  listSegments: (params?: { status?: string; q?: string; session_id?: number; submitter?: string; limit?: number }) => {
    const sp = new URLSearchParams()
    if (params?.status) sp.set('filter', params.status)
    if (params?.q) sp.set('q', params.q)
    if (params?.session_id) sp.set('session_id', String(params.session_id))
    if (params?.submitter) sp.set('submitter', params.submitter)
    if (params?.limit) sp.set('limit', String(params.limit))
    return request<{ items: SegmentItem[]; total: number }>(`/api/v1/admin/segments?${sp.toString()}`)
  },

  batchSegments: (payload: {
    uuids: string[]
    action: 'lock' | 'unlock' | 'shadow_hide' | 'shadow_show' | 'delete' | 'set_game'
    game_id?: number
  }) =>
    request<{ ok: boolean; affected: number }>('/api/v1/admin/segments/batch', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  listTrashSegments: (limit = 100) =>
    request<{ items: AdminTrashSegment[]; total: number }>(`/api/v1/admin/segments/trash?limit=${limit}`),

  restoreSegment: (uuid: string) =>
    request<{ ok: boolean; uuid: string }>(`/api/v1/admin/segments/${encodeURIComponent(uuid)}/restore`, {
      method: 'POST',
    }),

  purgeTrash: (olderThanDays = 0) =>
    request<{ ok: boolean; purged: number }>(`/api/v1/admin/segments/trash/purge?older_than_days=${olderThanDays}`, {
      method: 'DELETE',
    }),

  patchSegment: (
    uuid: string,
    payload: {
      start_time?: number
      end_time?: number
      game_id?: number
      sub_tag?: string
      note?: string
      locked?: boolean
      shadow_hidden?: boolean
    }
  ) =>
    request<SegmentItem>(`/api/v1/admin/segments/${encodeURIComponent(uuid)}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),

  deleteSegment: (uuid: string, hard = false) =>
    request<{ deleted: boolean; hard?: boolean }>(
      `/api/v1/admin/segments/${encodeURIComponent(uuid)}${hard ? '?hard=true' : ''}`,
      { method: 'DELETE' }
    ),

  listClaims: (status: 'active' | 'reverted' | 'all' = 'active', limit = 100) =>
    request<{ items: AdminClaimItem[]; total: number }>(
      `/api/v1/admin/claims?status=${encodeURIComponent(status)}&limit=${limit}`
    ),

  revertClaim: (id: number, shadowbanUser = false) =>
    request<{ ok: boolean }>(`/api/v1/admin/claims/${id}/revert`, {
      method: 'POST',
      body: JSON.stringify({ shadowban_user: shadowbanUser }),
    }),

  listAIJobs: (params?: { only_unconfirmed?: boolean; q?: string; limit?: number }) => {
    const sp = new URLSearchParams()
    if (params?.only_unconfirmed) sp.set('only_unconfirmed', 'true')
    if (params?.q) sp.set('q', params.q)
    if (params?.limit) sp.set('limit', String(params.limit))
    return request<{ items: AdminAIJobSummary[]; total: number }>(`/api/v1/admin/ai-jobs?${sp.toString()}`)
  },

  dismissUnconfirmedDraft: (sessionId: number, draftId: string) =>
    request<{ ok: boolean }>(`/api/v1/admin/ai-jobs/${sessionId}/drafts/${encodeURIComponent(draftId)}/dismiss`, {
      method: 'POST',
    }),

  listUnconfirmedRequests: (status: 'open' | 'claimed' | 'dismissed' | 'covered' | 'all' = 'open') =>
    request<{ items: AdminUnconfirmedRequestItem[]; open_count: number }>(
      `/api/v1/admin/unconfirmed-requests?status=${encodeURIComponent(status)}`
    ),

  dismissUnconfirmedRequest: (id: number) =>
    request<{ ok: boolean; id: number; status: string }>(`/api/v1/admin/unconfirmed-requests/${id}/dismiss`, {
      method: 'POST',
    }),

  deleteSessionAIJobs: (sessionId: number) =>
    request<{ ok: boolean; deleted: number }>(`/api/v1/admin/ai-jobs/${sessionId}`, {
      method: 'DELETE',
    }),

  listIPClusters: () => request<AdminIPClustersPayload>('/api/v1/admin/ip-clusters'),

  shadowbanIPCluster: (ipHash: string, shadowbanned: boolean) =>
    request<{ ok: boolean; affected: number }>(`/api/v1/admin/ip-clusters/${encodeURIComponent(ipHash)}/shadowban`, {
      method: 'POST',
      body: JSON.stringify({ shadowbanned }),
    }),

  autoMergeSessions: () =>
    request<{ ok: boolean; merged_count: number; offset_updated: number; details?: string[] }>(
      '/api/v1/admin/sessions/auto-merge',
      { method: 'POST' }
    ),

  splitVideoToNewSession: (bvid: string) =>
    request<{ ok: boolean; new_session: StreamSession }>('/api/v1/admin/sessions/split', {
      method: 'POST',
      body: JSON.stringify({ bvid }),
    }),

  cleanupEmptySessions: () =>
    request<{ ok: boolean; deleted: number }>('/api/v1/admin/sessions/cleanup-empty', {
      method: 'POST',
    }),

  deleteVideo: (bvid: string) =>
    request<{ ok: boolean; bvid: string }>(`/api/v1/admin/videos/${encodeURIComponent(bvid)}`, {
      method: 'DELETE',
    }),

  detectDuplicateGames: () =>
    request<{ items: AdminDuplicateGamePair[]; total: number }>('/api/v1/admin/games/duplicates'),

  listFeedback: (status = 'open', limit = 100) =>
    request<{ items: FeedbackItem[]; open_count: number }>(
      `/api/v1/admin/feedback?status=${encodeURIComponent(status)}&limit=${limit}`
    ),

  patchFeedback: (id: number, payload: { status?: 'open' | 'resolved' | 'ignored'; admin_note?: string }) =>
    request<FeedbackItem>(`/api/v1/admin/feedback/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),

  listGuestbook: (limit = 150) =>
    request<{ mode: 'open' | 'readonly' | 'hidden'; items: GuestbookMessageItem[]; unreplied_count: number }>(
      `/api/v1/admin/guestbook?limit=${limit}`
    ),

  setGuestbookMode: (mode: 'open' | 'readonly' | 'hidden') =>
    request<{ ok: boolean; mode: 'open' | 'readonly' | 'hidden' }>('/api/v1/admin/guestbook/settings', {
      method: 'PATCH',
      body: JSON.stringify({ mode }),
    }),

  patchGuestbookMessage: (id: number, payload: { admin_reply?: string; pinned?: boolean; hidden?: boolean }) =>
    request<GuestbookMessageItem>(`/api/v1/admin/guestbook/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),

  deleteGuestbookMessage: (id: number) =>
    request<{ ok: boolean; deleted_id: number }>(`/api/v1/admin/guestbook/${id}`, {
      method: 'DELETE',
    }),

  listVotes: (segmentUuid?: string) => {
    const sp = new URLSearchParams()
    if (segmentUuid) sp.set('segment_uuid', segmentUuid)
    return request<{ items: AdminVoteItem[] }>(`/api/v1/admin/votes?${sp.toString()}`)
  },

  listContributors: (q?: string) => {
    const sp = new URLSearchParams()
    if (q) sp.set('q', q)
    return request<{ items: AdminContributor[] }>(`/api/v1/admin/contributors?${sp.toString()}`)
  },

  previewContributorMerge: (source_id: string, target_id: string) =>
    request<ContributorMergePlan>('/api/v1/admin/contributors/merge/preview', {
      method: 'POST', body: JSON.stringify({ source_id, target_id }),
    }),

  mergeContributors: ({ source_id, target_id, revision }: ContributorMergePlan) =>
    request<ContributorMergePlan>('/api/v1/admin/contributors/merge', {
      method: 'POST', body: JSON.stringify({ source_id, target_id, revision, confirm: true }),
    }),

  patchContributor: (
    userId: string,
    payload: { trust_level?: number; shadowbanned?: boolean; nickname?: string; reputation?: number }
  ) =>
    request<AdminContributor>(`/api/v1/admin/contributors/${encodeURIComponent(userId)}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),

  nukeContributor: (userId: string, reason?: string) =>
    request<{
      nuked_user_id: string
      hidden_segments: number
      hidden_votes: number
      affected_segments: number
    }>(`/api/v1/admin/contributors/${encodeURIComponent(userId)}/nuke`, {
      method: 'POST',
      body: JSON.stringify({ reason: reason || 'vandalism' }),
    }),

  mergeSessions: (sourceSessionId: number, targetSessionId: number) =>
    request<{ merged_into: number; deleted_session: number }>('/api/v1/admin/sessions/merge', {
      method: 'POST',
      body: JSON.stringify({ source_session_id: sourceSessionId, target_session_id: targetSessionId }),
    }),

  patchSession: (
    sessionId: number,
    payload: {
      stream_date?: string
      title?: string
      completeness_override?: '' | 'complete' | 'missing_official' | 'force_updating'
      completeness_note?: string
    }
  ) =>
    request<StreamSession>(`/api/v1/admin/sessions/${sessionId}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),

  refreshSession: (sessionId: number) =>
    request<{ ok: boolean; session_id: number; refresh: SyncRefreshResult }>(
      `/api/v1/admin/sessions/${sessionId}/refresh`,
      { method: 'POST' }
    ),

  recomputeSessionOffsets: (sessionId: number) =>
    request<{
      ok: boolean
      session_id: number
      offset_updated: number
      changes: { bvid: string; old_offset: number; new_offset: number }[]
    }>(`/api/v1/admin/sessions/${sessionId}/recompute-offsets`, {
      method: 'POST',
    }),

  bindVideoToSession: (
    sessionId: number,
    payload: { input: string; source_type?: string; variant?: string; offset_sec?: number }
  ) =>
    request<{ ok: boolean; action: 'rebound' | 'imported'; video: VideoItem }>(
      `/api/v1/admin/sessions/${sessionId}/bind-video`,
      {
        method: 'POST',
        body: JSON.stringify(payload),
      }
    ),

  patchVideo: (
    bvid: string,
    payload: {
      offset_sec?: number
      source_type?: string
      variant?: string
      sync_status?: VideoSyncStatus
      title?: string
      stream_date?: string
      session_id?: number
    }
  ) =>
    request<VideoItem>(`/api/v1/admin/videos/${encodeURIComponent(bvid)}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),

  refreshVideo: (bvid: string) =>
    request<{ ok: boolean; old_parts: number; new_parts: number; video: VideoItem }>(
      `/api/v1/admin/videos/${encodeURIComponent(bvid)}/refresh`,
      { method: 'POST' }
    ),

  getSyncPolicy: () =>
    request<{ policy: SyncPolicy; status: SyncStatus }>('/api/v1/admin/sync/policy'),

  getTasksOverview: () =>
    request<AdminTasksOverview>('/api/v1/admin/tasks/overview'),

  listTaskAIJobs: (params?: { status?: string; q?: string; limit?: number; group?: 'session' | 'flat' }) => {
    const sp = new URLSearchParams()
    if (params?.status) sp.set('status', params.status)
    if (params?.q) sp.set('q', params.q)
    if (params?.limit) sp.set('limit', String(params.limit))
    if (params?.group) sp.set('group', params.group)
    return request<{ items: AdminTaskAIJobRow[]; queue: AIQueueState; group?: 'session' | 'flat' }>(
      `/api/v1/admin/tasks/ai?${sp.toString()}`
    )
  },

  getAIJobDrafts: (jobId: number) =>
    request<{
      job_id: number
      session_id: number
      model: string
      provider: string
      summary: string
      drafts: AIDraftSegment[]
    }>(`/api/v1/admin/tasks/ai/${jobId}/drafts`),

  enqueueAITasks: (payload: {
    session_ids?: number[]
    recent_untagged?: number
    only_settled?: boolean
    skip_with_ai_drafts?: boolean
    ignore_budget?: boolean
    trigger?: string
  }) =>
    request<{ ok: boolean; result: BatchEnqueueResult; queue: AIQueueState }>('/api/v1/admin/tasks/ai/enqueue', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  setAIQueuePause: (paused: boolean) =>
    request<{ ok: boolean; queue: AIQueueState }>('/api/v1/admin/tasks/ai/pause', {
      method: 'POST',
      body: JSON.stringify({ paused }),
    }),

  clearQueuedAITasks: () =>
    request<{ ok: boolean; canceled: number; queue: AIQueueState }>('/api/v1/admin/tasks/ai/clear-queued', {
      method: 'POST',
    }),

  retryFailedAITasks: (payload?: { limit?: number; ignore_budget?: boolean }) =>
    request<{ ok: boolean; result: BatchEnqueueResult; queue: AIQueueState }>('/api/v1/admin/tasks/ai/retry-failed', {
      method: 'POST',
      body: JSON.stringify(payload || {}),
    }),

  cancelAITask: (id: number) =>
    request<{ ok: boolean; job: AdminTaskAIJobRow; queue: AIQueueState }>(`/api/v1/admin/tasks/ai/${id}/cancel`, {
      method: 'POST',
    }),

  retryAITask: (id: number, ignoreBudget = false) =>
    request<{ ok: boolean; job: AdminTaskAIJobRow; queue: AIQueueState }>(`/api/v1/admin/tasks/ai/${id}/retry`, {
      method: 'POST',
      body: JSON.stringify({ ignore_budget: ignoreBudget }),
    }),

  listSyncTaskRuns: (limit = 50) =>
    request<{ items: SyncTaskRunItem[]; status: SyncStatus }>(`/api/v1/admin/tasks/sync-runs?limit=${limit}`),

  patchSyncPolicy: (payload: Partial<SyncPolicy>) =>
    request<{ ok: boolean; policy: SyncPolicy; status: SyncStatus }>('/api/v1/admin/sync/policy', {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),

  triggerSync: (
    mode: 'latest' | 'older' | 'catchup_backup' | 'refresh_updating' | 'reconcile_recent' | 'reconcile_full',
    count = 12
  ) =>
    request<{
      ok: boolean
      mode: string
      result?: SyncResult
      refresh?: SyncRefreshResult
      reconcile?: SyncReconcileResult
      status: SyncStatus
    }>('/api/v1/admin/sync/trigger', {
      method: 'POST',
      body: JSON.stringify({ mode, count }),
    }),

  listGames: (q?: string) => {
    const sp = new URLSearchParams()
    if (q) sp.set('q', q)
    return request<{
      items: AdminGameItem[]
      summary: AdminGameSummary
      standard_platforms: string[]
      standard_genres: string[]
    }>(`/api/v1/admin/games?${sp.toString()}`)
  },

  createGame: (payload: {
    modrinth_id?: string
    type?: 'steam' | 'non_steam' | 'category'
    name?: string
    name_en?: string
    aliases?: string
    steam_appid?: number
    bangumi_id?: number
    platforms?: string
    genres?: string
    release_date?: string
    header_image?: string
    quick_tags?: string
    sub_kind?: string
    color?: string
    parent_id?: number
  }) =>
    request<GameItem>('/api/v1/admin/games', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  patchGame: (
    id: number,
    payload: {
      type?: 'steam' | 'non_steam' | 'category'
      name?: string
      name_en?: string
      aliases?: string
      genres?: string
      platforms?: string
      release_date?: string
      header_image?: string
      color?: string
      parent_id?: number
      clear_parent?: boolean
      locked_fields?: string[]
      extra_sources?: Array<{ source: string; external_id: string }>
      modrinth_id?: string
      sub_kind?: string
      quick_tags?: string
      steam_appid?: number
      clear_steam_appid?: boolean
      bangumi_id?: number
      clear_bangumi_id?: boolean
    }
  ) =>
    request<{ game: GameItem; cover_meta: CoverMeta }>(`/api/v1/admin/games/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),

  uploadGameCover: async (id: number, input: File | { data_url: string; filename?: string }) => {
    if (input instanceof File) {
      const fd = new FormData()
      fd.append('file', input)
      const headers: Record<string, string> = { 'X-Lyco-Client': 'admin' }
      const adm = getAdminToken()
      if (adm) headers['X-Admin-Token'] = adm
      const resp = await fetch(`/api/v1/admin/games/${id}/cover`, {
        method: 'POST',
        headers,
        body: fd,
      })
      const data = await resp.json().catch(() => ({}))
      if (!resp.ok) throw new Error(data.error || `HTTP ${resp.status}`)
      invalidateCacheByPrefix('games:', 'game_detail:', 'game_search:')
      return data as { header_image: string; cover_meta: CoverMeta; game: GameItem }
    }
    return request<{ header_image: string; cover_meta: CoverMeta; game: GameItem }>(`/api/v1/admin/games/${id}/cover`, {
      method: 'POST',
      body: JSON.stringify(input),
    })
  },

  deleteGame: (id: number) =>
    request<{ ok: boolean; deleted_id: number }>(`/api/v1/admin/games/${id}`, {
      method: 'DELETE',
    }),

  previewMergeGames: (sourceGameId: number, targetGameId: number) =>
    request<AdminMergePreview>('/api/v1/admin/games/merge/preview', {
      method: 'POST',
      body: JSON.stringify({ source_game_id: sourceGameId, target_game_id: targetGameId }),
    }),

  mergeGames: (sourceGameId: number, targetGameId: number) =>
    request<{
      ok: boolean
      merged_into: number
      deleted_game: number
      moved_segments: number
      moved_children: number
      updated_ai_jobs: number
      updated_ai_drafts: number
      target_game: GameItem
    }>('/api/v1/admin/games/merge', {
      method: 'POST',
      body: JSON.stringify({ source_game_id: sourceGameId, target_game_id: targetGameId }),
    }),

  batchGames: (payload: {
    action:
      | 'add_platforms'
      | 'set_platforms'
      | 'add_genres'
      | 'set_genres'
      | 'set_parent'
      | 'normalize_vocab'
      | 'delete_orphans'
    game_ids?: number[]
    value?: string
    parent_id?: number | null
    sub_kind?: string
  }) =>
    request<{ ok: boolean; action: string; affected: number; details?: string[] }>('/api/v1/admin/games/batch', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  previewEnrichGames: (gameIds?: number[], limit = 20) =>
    request<{ scanned: number; suggestions: AdminEnrichSuggestion[]; warnings?: string[] }>('/api/v1/admin/games/enrich/preview', {
      method: 'POST',
      body: JSON.stringify({ game_ids: gameIds || [], limit }),
    }),

  applyEnrichGames: (
    items: Array<{ game_id: number; proposed: Record<string, string>; bound_ids?: Record<string, string>; bangumi_id?: number; overwrite?: boolean }>
  ) =>
    request<{ ok: boolean; updated: number }>('/api/v1/admin/games/enrich/apply', {
      method: 'POST',
      body: JSON.stringify({ items }),
    }),

  listAuditLogs: () => request<{ items: AdminAuditLog[] }>('/api/v1/admin/audit-logs'),

  exportSnapshot: () => request<Record<string, any>>('/api/v1/admin/export'),

  getAIConfig: () => request<{ config: AdminAIConfig; usage: AIQuotaSnapshot }>('/api/v1/admin/ai/config'),

  patchAIConfig: (payload: Partial<AdminAIConfig> & { clear_api_key?: boolean; clear_assist_api_key?: boolean }) =>
    request<{ config: AdminAIConfig; usage: AIQuotaSnapshot }>('/api/v1/admin/ai/config', {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),

  testAI: (override?: Partial<AdminAIConfig>, target?: 'primary' | 'assist') =>
    request<AITestResult>('/api/v1/admin/ai/test', {
      method: 'POST',
      body: JSON.stringify({
        ...(target ? { target } : {}),
        ...(override ? { override } : {}),
      }),
    }),

  getAIUsage: () => request<AIQuotaSnapshot>('/api/v1/admin/ai/usage'),

  resetAIBreaker: () =>
    request<{ config: AdminAIConfig; usage: AIQuotaSnapshot }>('/api/v1/admin/ai/reset-breaker', {
      method: 'POST',
    }),

  listAlerts: (limit = 50, unackedOnly = false) =>
    request<{ alerts: SystemAlertItem[]; unacked_count: number }>(
      `/api/v1/admin/alerts?limit=${limit}&unacked_only=${unackedOnly}`
    ),

  ackAlert: (id: number) =>
    request<{ ok: boolean; unacked_count: number }>(`/api/v1/admin/alerts/${id}/ack`, {
      method: 'POST',
    }),

  ackAllAlerts: () =>
    request<{ ok: boolean; acked: number; unacked_count: number }>('/api/v1/admin/alerts/ack-all', {
      method: 'POST',
    }),

  getAlertChannels: () => request<AlertChannelsStore>('/api/v1/admin/alerts/channels'),

  patchAlertChannels: (payload: AlertChannelsStore) =>
    request<AlertChannelsStore>('/api/v1/admin/alerts/channels', {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),

  testAlertChannels: () =>
    request<{
      results: Array<{ id: string; name: string; type: string; ok: boolean; error?: string; latency_ms: number }>
    }>('/api/v1/admin/alerts/test', { method: 'POST' }),

  getSourcesConfig: () => request<AdminSourcesConfig>('/api/v1/admin/sources/config'),

  patchSourcesConfig: (payload: AdminSourcesConfig) =>
    request<AdminSourcesConfig>('/api/v1/admin/sources/config', {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),

  previewSourceTitleRules: (payload: AdminPreviewTitleRulesRequest) =>
    request<AdminPreviewTitleRulesResponse>('/api/v1/admin/sources/preview-rules', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
}
