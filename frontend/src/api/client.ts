import {
  cachedFetch,
  idbDelete,
  idbGet,
  idbSet,
  invalidateCacheByPrefix,
  peekCache,
  setCacheValue,
} from '../lib/clientCache'

export interface BackupSourceInfo {
  id: string
  mid: number
  name: string
  short_name?: string
  list_type?: number
  biz_id?: number
  title_include?: string
  title_exclude?: string[]
  variant_mode?: 'default_danmaku' | 'default_clean' | string
  parser_profile?: string
  priority?: number
  archived?: boolean
  archived_until?: string
  min_duration_sec?: number
}

export interface SiteInfo {
  target_up_mid: number
  target_up_name: string
  site_title?: string
  gallery_title?: string
  official_series_id?: number
  backup_up_mid?: number
  backup_up_name?: string
  backup_title_filter?: string
  backup_sources?: BackupSourceInfo[]
  pure_data_mode?: boolean
  admin_enabled?: boolean
  guestbook_mode?: 'open' | 'readonly' | 'hidden'
  readonly_mode?: boolean
  min_trust_write?: number
  announcement?: string
  announcement_level?: 'info' | 'warning' | 'success'
  stats: {
    sessions?: number
    videos: number
    games: number
    segments: number
    unconfirmed_count?: number
  }
}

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
  id: number
  name: string
  color: string
}

export interface StreamSession {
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

export interface AIStatusInfo {
  configured: boolean
  provider?: 'disabled' | 'openai' | 'anthropic' | 'external' | string
  model: string
  using_proxy: boolean
  running_jobs: number
  quota_status?: 'ok' | 'warning' | 'blocked' | 'disabled' | string
  circuit_broken?: boolean
  circuit_reason?: string
}

export interface AdminAIConfig {
  provider: 'disabled' | 'openai' | 'anthropic' | 'external'
  base_url: string
  api_key?: string
  has_api_key?: boolean
  api_key_masked?: string
  model: string
  custom_prompt: string
  timeout_sec: number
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

export interface AdminBackupSourceConfig {
  id: string
  mid: number
  name: string
  short_name: string
  list_type: number
  biz_id: number
  title_include: string
  title_exclude?: string[]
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
  official_series_id: number
  backup_sources: AdminBackupSourceConfig[]
}

export interface AIDraftSegment {
  id: string
  start_time: number
  end_time: number
  kind: 'game' | 'category' | string
  game_name: string
  platform?: string
  sub_tag?: string
  note?: string
  confidence: number
  evidence: string
  match_source: 'local' | 'steam' | 'bangumi' | 'modrinth' | 'custom' | string
  matched_game_id?: number
  matched_game?: GameItem
  suggested_name?: string
  suggested_name_en?: string
  suggested_steam_appid?: number
  suggested_bangumi_id?: number
  suggested_header_image?: string
  suggested_platforms?: string
  suggested_genres?: string
  suggested_release_date?: string
  status: 'pending' | 'adopted' | 'dismissed'
  adopted_segment_uuid?: string
}

export interface AIAnalysisJob {
  id: number
  session_id: number
  bvid: string
  status: 'running' | 'done' | 'failed'
  stage: string
  progress: number
  model: string
  summary: string
  drafts: AIDraftSegment[]
  frames_analyzed: number
  sheets_count: number
  input_tokens: number
  output_tokens: number
  error_msg?: string
  created_at: string
  updated_at: string
}

export interface GameChildBrief {
  id: number
  name: string
  name_en?: string
  sub_kind?: 'modpack' | 'spinoff' | 'event' | string
  header_image?: string
  color: string
  total_duration_sec: number
  session_count: number
  segment_count: number
  last_stream_date?: string
}

export interface GameMonthStat {
  month: string
  duration_sec: number
  session_count: number
  segment_count: number
  last_date: string
}

export interface ReportBucket {
  dur: number
  sess: number
  segs: number
  months: number
}

export interface ReportGameItem {
  id: number
  name: string
  name_en?: string
  type: 'steam' | 'non_steam' | 'category' | string
  parent_id?: number
  sub_kind?: string
  children_count?: number
  children_names?: string[]
  header_image?: string
  platforms?: string[]
  genres?: string[]
  total: ReportBucket
  '30d': ReportBucket
  '90d': ReportBucket
  years: Record<string, ReportBucket>
  first_date?: string
  last_date?: string
}

export interface ReportMarathonItem {
  game_id: number
  parent_id?: number
  game_name: string
  header_image?: string
  session_id: number
  stream_date: string
  session_title: string
  bvid?: string
  aid?: number
  cid?: number
  page?: number
  local_start?: number
  jump_url?: string
  start_time: number
  end_time: number
  duration_sec: number
  sub_tag?: string
}

export interface AnnualReportData {
  generated_at: string
  anchor_date: string
  default_year: string
  d30_start: string
  d90_start: string
  total_sessions: number
  yearly_sessions: Record<string, number>
  years: string[]
  games: ReportGameItem[]
  marathons: ReportMarathonItem[]
}

export interface ContributorLeaderboardItem {
  short_id: string
  nickname: string
  trust_level: number
  reputation: number
  valid_segments: number
  valid_sessions: number
  claims: number
  total_votes: number
  score: number
  month_segments: number
  month_sessions: number
  month_claims: number
  month_score: number
  joined_at: string
}

export interface GameItem {
  id: number
  type: 'steam' | 'non_steam' | 'category'
  parent_id?: number
  parent?: GameItem
  sub_kind?: 'modpack' | 'spinoff' | 'event' | string
  quick_tags?: string
  platforms?: string
  steam_appid?: number
  bangumi_id?: number
  name: string
  name_en?: string
  aliases?: string
  header_image?: string
  genres?: string
  release_date?: string
  color: string
  total_duration_sec?: number
  session_count?: number
  segment_count?: number
  last_stream_date?: string
  children_count?: number
  children?: GameChildBrief[]
  sub_tags?: string[]
  has_ai_tags?: boolean
  ai_draft_count?: number
  monthly_stats?: GameMonthStat[]
}

export interface SteamCandidate {
  appid: number
  name: string
  name_en?: string
  header_image: string
  genres?: string
  release_date?: string
  from_client?: boolean
}

export interface BangumiCandidate {
  bangumi_id: number
  name: string
  name_en?: string
  header_image?: string
  air_date?: string
  release_date?: string
  platforms?: string[]
  genres?: string[]
}

export interface ModrinthCandidate {
  project_id: string
  slug: string
  title: string
  description?: string
  icon_url?: string
  downloads: number
}

export interface BiliAuthStatus {
  is_login: boolean
  has_cookie: boolean
  has_sessdata: boolean
  mid?: number
  uname?: string
  face?: string
  vip_label?: string
  error?: string
}

export interface BiliQRCodeSession {
  qrcode_key: string
  url: string
  qr_image_data_url: string
}

export interface BiliQRPollResult {
  status: 'waiting' | 'scanned' | 'confirmed' | 'expired'
  code: number
  message: string
  user?: BiliAuthStatus | null
}

export interface SegmentItem {
  uuid: string
  session_id: number
  bvid: string
  cid: number
  start_time: number // 场次基准时间轴秒数 T_stream
  end_time: number
  game_id: number
  game?: GameItem
  sub_tag?: string
  note?: string
  submitter_id: string
  upvotes: number
  downvotes: number
  score: number
  locked: boolean
  shadow_hidden?: boolean
  adopted: boolean
  created_at: string
}

export interface IdentityProfile {
  public_user_id: string
  nickname: string
  trust_level: number
  reputation: number
  total_segments: number
  total_votes: number
  is_admin: boolean
  account_masked?: string
}

export function getTrustLabel(trustLevel: number, isAdmin?: boolean): string {
  if (isAdmin || trustLevel >= 3) return '管理员'
  if (trustLevel === 2) return 'Lv.2 核心协作者'
  if (trustLevel === 1) return 'Lv.1 正式贡献者'
  return 'Lv.0 新手沙盒'
}

export function getVoteWeight(trustLevel: number, isAdmin?: boolean): number {
  if (isAdmin || trustLevel >= 3) return 10
  if (trustLevel === 2) return 6
  if (trustLevel === 1) return 2
  return 1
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

export interface AdminTasksOverview {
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

export interface GuestbookMessageItem {
  id: number
  category: 'bug' | 'suggestion' | 'other' | string
  content: string
  submitter_id?: string
  nickname?: string
  device_type?: 'desktop' | 'mobile' | string
  pinned: boolean
  admin_reply?: string
  admin_reply_at?: string
  hidden?: boolean
  shadow_hidden?: boolean
  trust_level?: number
  is_mine?: boolean
  created_at: string
  updated_at: string
}

export type FeedbackCategory =
  | 'too_early'
  | 'too_late'
  | 'wrong_end'
  | 'wrong_game'
  | 'source_issue'
  | 'wrong_time'
  | 'split_session'
  | 'other'

export interface PublicFeedbackItem {
  id: number
  session_id: number
  bvid?: string
  segment_uuid?: string
  category: FeedbackCategory | string
  message: string
  nickname: string
  agree_count: number
  status: 'open' | 'resolved' | string
  admin_note?: string
  created_at: string
  updated_at: string
}

export interface FeedbackItem {
  id: number
  session_id: number
  bvid: string
  segment_uuid?: string
  category: FeedbackCategory | string
  message: string
  submitter_id?: string
  nickname?: string
  agree_count?: number
  status: 'open' | 'resolved' | 'ignored' | string
  admin_note?: string
  session_date?: string
  session_title?: string
  created_at: string
  updated_at: string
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

export interface GameAppearance {
  segment_uuid: string
  session_id: number
  stream_date: string
  session_title: string
  has_official: boolean
  has_third_party: boolean
  game_id: number
  game_name: string
  sub_kind?: string
  sub_tag?: string
  start_time: number
  end_time: number
  note: string
  score: number
  locked: boolean
  is_ai?: boolean
  is_ai_draft?: boolean
  primary_bvid: string
  sources: VideoJumpSource[]
  feedbacks?: PublicFeedbackItem[]
}

export type RandomClipMode = 'all' | 'rare' | 'classic'

export interface RandomClipDeckItem {
  game: GameItem
  appearance: GameAppearance
}

export interface RandomGameClipResponse {
  mode?: RandomClipMode
  game: GameItem
  appearance: GameAppearance
  pool_games: number
  pool_clips: number
}

export interface RandomGameDeckResponse {
  mode: RandomClipMode
  bucket: number
  pool_games: number
  pool_clips: number
  items: RandomClipDeckItem[]
}

export interface UnconfirmedDraftItem {
  session_id: number
  draft_id: string
  stream_date: string
  session_title: string
  start_time: number
  end_time: number
  duration_sec: number
  label: string
  thumb_url?: string
  primary_bvid: string
  sources: VideoJumpSource[]
}

const PRIVATE_ID_KEY = 'biliup_sb_private_user_id'
const NICKNAME_KEY = 'biliup_sb_nickname'
const ADMIN_TOKEN_KEY = 'biliup_admin_token'

export function getOrCreatePrivateUserID(): string {
  let id = localStorage.getItem(PRIVATE_ID_KEY)
  if (!id || id.length < 16) {
    const arr = new Uint8Array(20)
    crypto.getRandomValues(arr)
    id = Array.from(arr, (b) => b.toString(16).padStart(2, '0')).join('')
    localStorage.setItem(PRIVATE_ID_KEY, id)
  }
  return id
}

export function setPrivateUserID(newId: string) {
  if (newId.trim().length >= 8) {
    localStorage.setItem(PRIVATE_ID_KEY, newId.trim())
  }
}

export function getNickname(): string {
  return localStorage.getItem(NICKNAME_KEY) || ''
}

export function setNickname(name: string) {
  localStorage.setItem(NICKNAME_KEY, name.trim())
}

export function getAdminToken(): string {
  return localStorage.getItem(ADMIN_TOKEN_KEY) || ''
}

export function setAdminToken(token: string) {
  localStorage.setItem(ADMIN_TOKEN_KEY, token.trim())
  window.dispatchEvent(new CustomEvent('biliup:identity-changed'))
}

export function notifyIdentityChanged() {
  window.dispatchEvent(new CustomEvent('biliup:identity-changed'))
}

const TIMELINE_IDB_TTL_MS = 3 * 24 * 60 * 60 * 1000 // 3 天：服务端雪碧图时间轴 IndexedDB LRU 缓存

function invalidateCachesAfterMutation(url: string) {
  if (url.startsWith('/api/v1/sessions/lookup')) return
  if (url.startsWith('/api/v1/guestbook')) return
  if (url.startsWith('/api/v1/feedback')) {
    invalidateCacheByPrefix('game_detail:')
    return
  }
  if (url.startsWith('/api/v1/identity/')) return

  if (url.startsWith('/api/v1/games/')) {
    invalidateCacheByPrefix('games:', 'game_detail:', 'game_search:')
    return
  }
  if (
    url.startsWith('/api/v1/segments') ||
    url.startsWith('/api/v1/unconfirmed-drafts/') ||
    url.includes('/ai-drafts')
  ) {
    invalidateCacheByPrefix('games:', 'game_detail:', 'sessions:', 'unconfirmed:')
    return
  }
  if (url.startsWith('/api/v1/videos/')) {
    invalidateCacheByPrefix('sessions:', 'video_sess:')
    return
  }
  if (url.startsWith('/api/v1/admin/')) {
    invalidateCacheByPrefix('games:', 'game_detail:', 'game_search:', 'sessions:', 'unconfirmed:', 'video_sess:')
  }
}

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  const headers = new Headers(init?.headers || {})
  headers.set('X-Private-User-ID', getOrCreatePrivateUserID())
  const adminToken = getAdminToken()
  if (adminToken) {
    headers.set('X-Admin-Token', adminToken)
  }
  if (init?.body && !headers.has('Content-Type')) {
    headers.set('Content-Type', 'application/json')
  }

  const res = await fetch(url, { ...init, headers })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) {
    throw new Error(data.error || `请求失败 (${res.status})`)
  }
  const method = (init?.method || 'GET').toUpperCase()
  if (method !== 'GET' && method !== 'HEAD') {
    invalidateCachesAfterMutation(url)
  }
  return data as T
}

export const api = {
  getSiteInfo: () => request<SiteInfo>('/api/v1/site/info'),

  // B站账号扫码登录 / 粘贴 Cookie
  getBiliAuthStatus: () => request<BiliAuthStatus>('/api/v1/bili/auth/status'),
  generateBiliQRCode: () => request<BiliQRCodeSession>('/api/v1/bili/auth/qrcode'),
  pollBiliQRCode: (qrcodeKey: string) =>
    request<BiliQRPollResult>(`/api/v1/bili/auth/qrcode/poll?qrcode_key=${encodeURIComponent(qrcodeKey)}`),
  setBiliCookie: (cookie: string) =>
    request<{ saved: boolean; user: BiliAuthStatus }>('/api/v1/bili/auth/cookie', {
      method: 'POST',
      body: JSON.stringify({ cookie }),
    }),
  logoutBili: () =>
    request<{ logged_out: boolean; is_login: boolean }>('/api/v1/bili/auth/logout', {
      method: 'POST',
    }),

  listSessions: (
    params?: { q?: string; mode?: string; tag_status?: string; completeness?: string; page?: number; page_size?: number },
    options?: { force?: boolean; onRevalidated?: (data: { items: StreamSession[]; total?: number; page?: number; page_size?: number; has_more?: boolean }) => void }
  ) => {
    const sp = new URLSearchParams()
    if (params?.q) sp.set('q', params.q)
    if (params?.mode) sp.set('mode', params.mode)
    if (params?.tag_status) sp.set('tag_status', params.tag_status)
    if (params?.completeness) sp.set('completeness', params.completeness)
    if (params?.page) sp.set('page', String(params.page))
    if (params?.page_size) sp.set('page_size', String(params.page_size))
    const qs = sp.toString()
    return cachedFetch<{
      items: StreamSession[]
      total?: number
      page?: number
      page_size?: number
      has_more?: boolean
    }>({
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

  peekGamesCatalogCache: () => peekCache<{ items: GameItem[] }>('games:', 'local', 30 * 60_000),

  listGames: (
    params?: { q?: string; genre?: string; platform?: string; only_played?: boolean },
    options?: { signal?: AbortSignal; force?: boolean; onRevalidated?: (data: { items: GameItem[] }) => void }
  ) => {
    const sp = new URLSearchParams()
    if (params?.q) sp.set('q', params.q)
    if (params?.genre) sp.set('genre', params.genre)
    if (params?.platform) sp.set('platform', params.platform)
    if (params?.only_played) sp.set('only_played', 'true')
    const qs = sp.toString()
    const key = `games:${qs}`
    if (options?.signal) {
      if (!options.force) {
        const hit = peekCache<{ items: GameItem[] }>(key, 'local', 3 * 60_000)
        if (hit) return Promise.resolve(hit)
      }
      return request<{ items: GameItem[] }>(`/api/v1/games?${qs}`, { signal: options.signal }).then((res) => {
        setCacheValue(key, res, 'local')
        return res
      })
    }
    return cachedFetch<{ items: GameItem[] }>({
      key,
      storage: 'local',
      ttlMs: 3 * 60_000,
      maxStaleMs: 30 * 60_000,
      force: options?.force,
      onRevalidated: options?.onRevalidated,
      fetcher: () => request(`/api/v1/games?${qs}`),
    })
  },

  peekGameDetailCache: (id: number) =>
    peekCache<{
      game: GameItem
      children: GameChildBrief[]
      sub_tags: Array<{ tag: string; count: number }>
      appearances: GameAppearance[]
    }>(`game_detail:${id}`, 'memory', 15 * 60_000),

  peekAnnualReportCache: () =>
    peekCache<AnnualReportData>('annual_report:v1', 'local', 30 * 60_000),

  getAnnualReport: (options?: {
    force?: boolean
    onRevalidated?: (data: AnnualReportData) => void
  }) =>
    cachedFetch<AnnualReportData>({
      key: 'annual_report:v1',
      storage: 'local',
      ttlMs: 2 * 60_000,
      maxStaleMs: 30 * 60_000,
      force: options?.force,
      onRevalidated: options?.onRevalidated,
      fetcher: () => request<AnnualReportData>('/api/v1/annual-report'),
    }),

  getContributorLeaderboard: (options?: { force?: boolean }) =>
    cachedFetch<{ total: number; items: ContributorLeaderboardItem[] }>({
      key: 'contrib_leaderboard:v1',
      storage: 'memory',
      ttlMs: 60_000,
      maxStaleMs: 10 * 60_000,
      force: options?.force,
      fetcher: () => request<{ total: number; items: ContributorLeaderboardItem[] }>('/api/v1/contributors/leaderboard'),
    }),

  getGameDetail: (
    id: number,
    options?: {
      force?: boolean
      onRevalidated?: (data: {
        game: GameItem
        children: GameChildBrief[]
        sub_tags: Array<{ tag: string; count: number }>
        appearances: GameAppearance[]
      }) => void
    }
  ) =>
    cachedFetch<{
      game: GameItem
      children: GameChildBrief[]
      sub_tags: Array<{ tag: string; count: number }>
      appearances: GameAppearance[]
    }>({
      key: `game_detail:${id}`,
      storage: 'memory',
      ttlMs: 2 * 60_000,
      maxStaleMs: 15 * 60_000,
      force: options?.force,
      onRevalidated: options?.onRevalidated,
      fetcher: () => request(`/api/v1/games/${id}`),
    }),

  searchGamesForTagging: (
    q: string,
    includeSteam = true,
    parentId?: number,
    platform?: string,
    includeExternal = true,
    options?: { limit?: number; signal?: AbortSignal }
  ) => {
    const sp = new URLSearchParams()
    sp.set('q', q)
    sp.set('steam', String(includeSteam))
    sp.set('external', String(includeExternal))
    if (parentId) sp.set('parent_id', String(parentId))
    if (platform) sp.set('platform', platform)
    if (options?.limit) sp.set('limit', String(options.limit))
    const qs = sp.toString()
    const key = `game_search:${qs}`
    const cached = peekCache<{
      local: GameItem[]
      parents: GameItem[]
      recent_ids?: number[]
      steam: SteamCandidate[]
      bangumi: BangumiCandidate[]
      modrinth: ModrinthCandidate[]
    }>(key, 'session', 10 * 60_000)
    if (cached) {
      return Promise.resolve(cached)
    }
    return request<{
      local: GameItem[]
      parents: GameItem[]
      recent_ids?: number[]
      steam: SteamCandidate[]
      bangumi: BangumiCandidate[]
      modrinth: ModrinthCandidate[]
    }>(`/api/v1/games/search?${qs}`, { signal: options?.signal }).then((res) => {
      if (q.trim().length > 0 || (res.local && res.local.length > 0)) {
        setCacheValue(key, res, 'session')
      }
      return res
    })
  },

  ensureSteamGame: (
    appid: number,
    fallbackName: string,
    extra?: { name_en?: string; header_image?: string; genres?: string; release_date?: string }
  ) =>
    request<GameItem>('/api/v1/games/steam', {
      method: 'POST',
      body: JSON.stringify({
        appid,
        fallback_name: fallbackName,
        name_en: extra?.name_en,
        header_image: extra?.header_image,
        genres: extra?.genres,
        release_date: extra?.release_date,
      }),
    }),

  createCustomGame: (payload: {
    name: string
    name_en?: string
    aliases?: string
    genres?: string
    platforms?: string
    bangumi_id?: number
    release_date?: string
    header_image?: string
    parent_id?: number
    sub_kind?: 'modpack' | 'spinoff' | 'event' | string
    quick_tags?: string
    color?: string
  }) =>
    request<GameItem>('/api/v1/games/custom', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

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

  getSyncStatus: () => request<SyncStatus>('/api/v1/sync/status'),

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

  getSessionSegments: (sessionId: number, includeAll = false) =>
    request<{ segments: SegmentItem[]; my_pub_user_id?: string }>(
      `/api/v1/segments?session_id=${sessionId}&all=${includeAll}`
    ),

  createSegment: (payload: {
    session_id?: number
    bvid: string
    cid?: number
    start_time: number
    end_time: number
    game_id: number
    sub_tag?: string
    note?: string
    nickname?: string
    replace_uuid?: string
    video_meta?: VideoMetaInput
  }) =>
    request<SegmentItem & { updated_in_place?: boolean }>('/api/v1/segments', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  submitFeedback: (payload: {
    session_id?: number
    bvid?: string
    segment_uuid?: string
    category: FeedbackCategory
    message?: string
    nickname?: string
  }) =>
    request<{ ok: boolean; feedback: FeedbackItem; public_feedback?: PublicFeedbackItem }>('/api/v1/feedback', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  agreeFeedback: (id: number) =>
    request<{ ok: boolean; id: number; agree_count: number; already_agreed: boolean }>(
      `/api/v1/feedback/${id}/agree`,
      {
        method: 'POST',
      }
    ),

  getTaggedSessionsIndex: () =>
    request<TaggedSessionsIndexResponse>('/api/v1/sessions/tagged-index'),

  getSegmentsByBVID: (bvid: string, page?: number) => {
    const sp = new URLSearchParams({ bvid })
    if (page && page > 0) sp.set('page', String(page))
    return request<{
      bvid: string
      session_id: number
      registered: boolean
      segments: SegmentItem[]
      page_segments?: Array<{
        uuid: string
        game_id: number
        game_name: string
        game_color: string
        sub_tag?: string
        note?: string
        local_start: number
        local_end: number
        stream_start: number
        stream_end: number
        upvotes: number
        downvotes: number
        score: number
        locked: boolean
        my_vote: number
      }>
    }>(`/api/v1/segments?${sp.toString()}`)
  },

  // 跨设备身份漫游（匿名密钥 + 端到端加密云端保险箱）
  getIdentityMe: () => request<IdentityProfile>('/api/v1/identity/me'),

  bindIdentityVault: (payload: { account_handle: string; passphrase: string; nickname?: string }) =>
    request<{ ok: boolean; public_user_id: string; trust_level: number; account_masked: string; message: string }>(
      '/api/v1/identity/bind',
      {
        method: 'POST',
        body: JSON.stringify(payload),
      }
    ),

  recoverIdentityVault: (payload: { account_handle: string; passphrase: string }) =>
    request<{
      ok: boolean
      private_user_id: string
      public_user_id: string
      nickname?: string
      trust_level: number
      reputation?: number
      total_segments?: number
      account_masked?: string
      message?: string
    }>('/api/v1/identity/recover', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  // 管理员后台 CRUD & 反捣乱治理（全部仅挂在本机管理端口 127.0.0.1:8081）
  admin: {
    getOverview: () => request<AdminOverview>('/api/v1/admin/overview'),

    getAnalytics: () => request<AdminAnalyticsPayload>('/api/v1/admin/analytics'),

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
      headers.set('X-Private-User-ID', getOrCreatePrivateUserID())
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

    patchGuestbookMessage: (
      id: number,
      payload: { admin_reply?: string; pinned?: boolean; hidden?: boolean }
    ) =>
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
      request<{ ok: boolean; result: BatchEnqueueResult; queue: AIQueueState }>(
        '/api/v1/admin/tasks/ai/enqueue',
        {
          method: 'POST',
          body: JSON.stringify(payload),
        }
      ),

    setAIQueuePause: (paused: boolean) =>
      request<{ ok: boolean; queue: AIQueueState }>('/api/v1/admin/tasks/ai/pause', {
        method: 'POST',
        body: JSON.stringify({ paused }),
      }),

    clearQueuedAITasks: () =>
      request<{ ok: boolean; canceled: number; queue: AIQueueState }>(
        '/api/v1/admin/tasks/ai/clear-queued',
        { method: 'POST' }
      ),

    retryFailedAITasks: (payload?: { limit?: number; ignore_budget?: boolean }) =>
      request<{ ok: boolean; result: BatchEnqueueResult; queue: AIQueueState }>(
        '/api/v1/admin/tasks/ai/retry-failed',
        {
          method: 'POST',
          body: JSON.stringify(payload || {}),
        }
      ),

    cancelAITask: (id: number) =>
      request<{ ok: boolean; job: AdminTaskAIJobRow; queue: AIQueueState }>(
        `/api/v1/admin/tasks/ai/${id}/cancel`,
        { method: 'POST' }
      ),

    retryAITask: (id: number, ignoreBudget = false) =>
      request<{ ok: boolean; job: AdminTaskAIJobRow; queue: AIQueueState }>(
        `/api/v1/admin/tasks/ai/${id}/retry`,
        {
          method: 'POST',
          body: JSON.stringify({ ignore_budget: ignoreBudget }),
        }
      ),

    listSyncTaskRuns: (limit = 50) =>
      request<{ items: SyncTaskRunItem[]; status: SyncStatus }>(
        `/api/v1/admin/tasks/sync-runs?limit=${limit}`
      ),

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
      }>(
        '/api/v1/admin/sync/trigger',
        {
          method: 'POST',
          body: JSON.stringify({ mode, count }),
        }
      ),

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
        const headers: Record<string, string> = {}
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
      request<{ scanned: number; suggestions: AdminEnrichSuggestion[] }>('/api/v1/admin/games/enrich/preview', {
        method: 'POST',
        body: JSON.stringify({ game_ids: gameIds || [], limit }),
      }),

    applyEnrichGames: (
      items: Array<{ game_id: number; proposed: Record<string, string>; bangumi_id?: number; overwrite?: boolean }>
    ) =>
      request<{ ok: boolean; updated: number }>('/api/v1/admin/games/enrich/apply', {
        method: 'POST',
        body: JSON.stringify({ items }),
      }),

    listAuditLogs: () => request<{ items: AdminAuditLog[] }>('/api/v1/admin/audit-logs'),

    exportSnapshot: () => request<Record<string, any>>('/api/v1/admin/export'),

    getAIConfig: () =>
      request<{ config: AdminAIConfig; usage: AIQuotaSnapshot }>('/api/v1/admin/ai/config'),

    patchAIConfig: (payload: Partial<AdminAIConfig> & { clear_api_key?: boolean }) =>
      request<{ config: AdminAIConfig; usage: AIQuotaSnapshot }>('/api/v1/admin/ai/config', {
        method: 'PATCH',
        body: JSON.stringify(payload),
      }),

    testAI: (override?: Partial<AdminAIConfig>) =>
      request<AITestResult>('/api/v1/admin/ai/test', {
        method: 'POST',
        body: JSON.stringify(override ? { override } : {}),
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
      request<{ results: Array<{ id: string; name: string; type: string; ok: boolean; error?: string; latency_ms: number }> }>(
        '/api/v1/admin/alerts/test',
        { method: 'POST' }
      ),

    getSourcesConfig: () => request<AdminSourcesConfig>('/api/v1/admin/sources/config'),

    patchSourcesConfig: (payload: AdminSourcesConfig) =>
      request<AdminSourcesConfig>('/api/v1/admin/sources/config', {
        method: 'PATCH',
        body: JSON.stringify(payload),
      }),
  },

  voteSegment: (uuid: string, direction: 1 | -1 | 0) =>
    request<SegmentItem>(`/api/v1/segments/${uuid}/vote`, {
      method: 'POST',
      body: JSON.stringify({ direction }),
    }),

  // AI 视觉自动打标（草稿预览 -> 一键采纳正式入库）
  getAIStatus: () => request<AIStatusInfo>('/api/v1/ai/status'),

  getSessionAIDrafts: (sessionId: number) =>
    request<{ job: AIAnalysisJob | null; status: AIStatusInfo }>(`/api/v1/sessions/${sessionId}/ai-drafts`),

  startSessionAIAnalysis: (sessionId: number, bvid?: string, ignoreBudget = false) =>
    request<{ job: AIAnalysisJob }>(`/api/v1/sessions/${sessionId}/ai-analyze`, {
      method: 'POST',
      body: JSON.stringify({ bvid: bvid || '', ignore_budget: ignoreBudget }),
    }),

  adoptSessionAIDrafts: (
    sessionId: number,
    payload?: { draft_ids?: string[]; min_confidence?: number; nickname?: string }
  ) =>
    request<{ adopted_count: number; segments: SegmentItem[]; job: AIAnalysisJob }>(
      `/api/v1/sessions/${sessionId}/ai-drafts/adopt`,
      {
        method: 'POST',
        body: JSON.stringify(payload || {}),
      }
    ),

  dismissSessionAIDraft: (sessionId: number, draftId: string) =>
    request<{ job: AIAnalysisJob }>(`/api/v1/sessions/${sessionId}/ai-drafts/${encodeURIComponent(draftId)}/dismiss`, {
      method: 'POST',
    }),

  updateSessionAIDraft: (
    sessionId: number,
    draftId: string,
    payload: { start_time?: number; end_time?: number; game_id?: number; sub_tag?: string; note?: string }
  ) =>
    request<{ job: AIAnalysisJob }>(`/api/v1/sessions/${sessionId}/ai-drafts/${encodeURIComponent(draftId)}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),

  // 🎲 随机抽盲盒：随机返回一款游戏的某场精彩片段
  getRandomGameClip: (excludeUuid?: string, mode: RandomClipMode = 'all') => {
    const sp = new URLSearchParams()
    if (excludeUuid) sp.set('exclude_uuid', excludeUuid)
    if (mode && mode !== 'all') sp.set('mode', mode)
    const qs = sp.toString()
    return request<RandomGameClipResponse>(`/api/v1/games/random-clip${qs ? `?${qs}` : ''}`)
  },

  // 🃏 分桶随机盲盒牌堆（走 CDN 边缘缓存，一次发 16 张互不重复游戏的切片，前端洗牌 0ms 连抽）
  getRandomGameDeck: (mode: RandomClipMode = 'all', bucket?: number) => {
    const sp = new URLSearchParams()
    sp.set('mode', mode)
    const b = typeof bucket === 'number' ? bucket : Math.floor(Math.random() * 32)
    sp.set('bucket', String(b))
    return request<RandomGameDeckResponse>(`/api/v1/games/random-deck?${sp.toString()}`)
  },

  peekUnconfirmedDraftsCache: () =>
    peekCache<{ items: UnconfirmedDraftItem[]; total: number; months: string[] }>('unconfirmed:', 'memory', 5 * 60_000),

  // 🔍 众包认领未知游戏草稿列表（短 TTL 内存 SWR，且任何打标/认领写操作立即失效）
  listUnconfirmedDrafts: (
    params?: { month?: string; min_dur?: number },
    options?: {
      force?: boolean
      onRevalidated?: (data: { items: UnconfirmedDraftItem[]; total: number; months: string[] }) => void
    }
  ) => {
    const sp = new URLSearchParams()
    if (params?.month) sp.set('month', params.month)
    if (params?.min_dur) sp.set('min_dur', String(params.min_dur))
    const qs = sp.toString()
    return cachedFetch<{ items: UnconfirmedDraftItem[]; total: number; months: string[] }>({
      key: `unconfirmed:${qs}`,
      storage: 'memory',
      ttlMs: 45_000,
      maxStaleMs: 5 * 60_000,
      force: options?.force,
      onRevalidated: options?.onRevalidated,
      fetcher: () => request(`/api/v1/unconfirmed-drafts${qs ? `?${qs}` : ''}`),
    })
  },

  // 🔍 众包认领指定未知片段为某款游戏
  identifyUnconfirmedDraft: (
    sessionId: number,
    draftId: string,
    payload: { game_id: number; sub_tag?: string; note?: string; nickname?: string }
  ) =>
    request<{ identified: boolean; session_id: number; draft_id: string; game: GameItem }>(
      `/api/v1/unconfirmed-drafts/${sessionId}/${encodeURIComponent(draftId)}/identify`,
      {
        method: 'POST',
        body: JSON.stringify(payload),
      }
    ),

  // 💬 临时公开使用反馈留言区（公网只读+发表，无删除指令）
  listGuestbook: (category?: string) => {
    const qs = category ? `?category=${encodeURIComponent(category)}` : ''
    return request<{ mode: 'open' | 'readonly' | 'hidden'; items: GuestbookMessageItem[]; total: number }>(
      `/api/v1/guestbook${qs}`
    )
  },

  createGuestbookMessage: (payload: {
    category: 'bug' | 'suggestion' | 'other'
    content: string
    nickname?: string
    device_type?: 'desktop' | 'mobile'
  }) =>
    request<{ ok: boolean; item: GuestbookMessageItem }>('/api/v1/guestbook', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
}
