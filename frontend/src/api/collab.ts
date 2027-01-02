import { cachedFetch, peekCache } from '../lib/clientCache'
import { request } from './http'
import type { GameItem } from './games'
import type { VideoJumpSource, VideoMetaInput } from './sessions'

export interface AIStatusInfo {
  configured: boolean
  provider?: 'disabled' | 'openai' | 'anthropic' | 'external' | string
  model: string
  assist_provider?: string
  assist_model?: string
  using_proxy: boolean
  running_jobs: number
  quota_status?: 'ok' | 'warning' | 'blocked' | 'disabled' | string
  circuit_broken?: boolean
  circuit_reason?: string
}

export interface AIDraftSegment {
  draft_job_id?: number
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
  draft_job_id?: number
  id: number
  session_id: number
  bvid: string
  status: 'queued' | 'running' | 'done' | 'failed' | 'canceled'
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

export type CollabTaskType = 'identify' | 'wrong_game' | 'time_fix' | 'source_issue'

export interface CollabTaskItem {
  draft_job_id?: number
  task_key: string
  task_type: CollabTaskType
  source_kind?: 'ai' | 'community' | 'returned' | 'feedback' | string
  session_id: number
  stream_date: string
  session_title: string
  start_time: number
  end_time: number
  duration_sec: number
  primary_bvid: string
  sources: VideoJumpSource[]
  thumb_url?: string
  draft_id?: string
  request_id?: number
  segment_uuid?: string
  game_id?: number
  game_name?: string
  game_header_image?: string
  locked?: boolean
  clue_note?: string
  nickname?: string
  heat_score: number
  feedback_count?: number
  total_agree_count?: number
  primary_feedback_id?: number
  feedback_ids?: number[]
  categories?: string[]
  messages?: string[]
  proposed_segment_uuid?: string
  proposed_game_name?: string
  can_confirm_resolved?: boolean
  created_at: string
}

export interface CollabTasksResponse {
  items: CollabTaskItem[]
  counts: {
    all: number
    identify: number
    wrong_game: number
    time_fix: number
    source_issue: number
  }
  months: string[]
}

export interface AdminUnconfirmedRequestItem {
  id: number
  draft_id: string
  session_id: number
  bvid: string
  start_time: number
  end_time: number
  clue_note: string
  thumb_file?: string
  thumb_url?: string
  source_kind: 'community' | 'returned' | string
  origin_segment_uuid?: string
  submitter_id: string
  nickname?: string
  status: 'open' | 'claimed' | 'dismissed' | 'covered' | string
  claimed_game_id?: number
  claimed_game_name?: string
  claimed_segment_uuid?: string
  claimed_by?: string
  claimed_at?: string
  created_at: string
  updated_at: string
  stream_date?: string
  session_title?: string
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
  escalation_note?: string
  id: number
  session_id: number
  game_id?: number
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
  game_name?: string
  start_time?: number
  end_time?: number
  created_at: string
  updated_at: string
}

export interface MyFeedbackItem {
  id: number
  session_id: number
  session_date?: string
  session_title?: string
  bvid?: string
  segment_uuid?: string
  category: FeedbackCategory | string
  message: string
  status: 'open' | 'resolved' | 'ignored' | string
  admin_note?: string
  agree_count: number
  original_game_id?: number
  original_game_name?: string
  current_game_id?: number
  current_game_name?: string
  target_game_id?: number
  target_game_name?: string
  game_changed: boolean
  created_at: string
  updated_at: string
}

export interface UnconfirmedDraftItem {
  draft_job_id?: number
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

export const collabApi = {
  getSessionSegments: (sessionId: number, includeAll = false) =>
    request<{ segments: SegmentItem[]; feedbacks?: PublicFeedbackItem[]; my_pub_user_id?: string }>(
      `/api/v1/segments?session_id=${sessionId}&all=${includeAll}`
    ),

  getSegmentsByBVID: (bvid: string, page?: number) => {
    const sp = new URLSearchParams({ bvid })
    if (page && page > 0) sp.set('page', String(page))
    return request<{
      bvid: string
      session_id: number
      registered: boolean
      segments: SegmentItem[]
      feedbacks?: PublicFeedbackItem[]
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
    resolves_feedback_id?: number
    video_meta?: VideoMetaInput
  }) =>
    request<SegmentItem & { updated_in_place?: boolean; feedback_status?: string }>('/api/v1/segments', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  voteSegment: (uuid: string, direction: 1 | -1 | 0) =>
    request<SegmentItem>(`/api/v1/segments/${uuid}/vote`, {
      method: 'POST',
      body: JSON.stringify({ direction }),
    }),

  listCollabTasks: (params?: { tab?: string; month?: string; q?: string; with_thumb?: boolean }) => {
    const sp = new URLSearchParams()
    if (params?.tab && params.tab !== 'all') sp.set('tab', params.tab)
    if (params?.month) sp.set('month', params.month)
    if (params?.q) sp.set('q', params.q)
    if (params?.with_thumb) sp.set('with_thumb', 'true')
    const qs = sp.toString()
    return request<CollabTasksResponse>(`/api/v1/collab/tasks${qs ? `?${qs}` : ''}`)
  },

  createUnconfirmedRequest: (payload: {
    session_id?: number
    bvid?: string
    start_time: number
    end_time: number
    clue_note?: string
    nickname?: string
    thumb_data_url?: string
  }) =>
    request<{ ok: boolean; draft_id: string; thumb_url?: string; request?: AdminUnconfirmedRequestItem }>(
      '/api/v1/unconfirmed-requests',
      {
        method: 'POST',
        body: JSON.stringify(payload),
      }
    ),

  returnSegmentToIdentify: (
    uuid: string,
    payload?: { clue_note?: string; nickname?: string; thumb_data_url?: string }
  ) =>
    request<{ ok: boolean; draft_id: string; request?: AdminUnconfirmedRequestItem }>(
      `/api/v1/segments/${encodeURIComponent(uuid)}/return-to-identify`,
      {
        method: 'POST',
        body: JSON.stringify(payload || {}),
      }
    ),

  proposeFeedbackFix: (
    feedbackId: number,
    payload: {
      game_id: number
      sub_tag?: string
      note?: string
      nickname?: string
      start_time?: number
      end_time?: number
    }
  ) =>
    request<{
      ok: boolean
      segment_uuid: string
      game_id: number
      game_name: string
      auto_resolved: boolean
      status: string
    }>(`/api/v1/feedback/${feedbackId}/propose-fix`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  confirmFeedbackResolved: (feedbackId: number) =>
    request<{ ok: boolean; status: string; admin_note?: string }>(
      `/api/v1/feedback/${feedbackId}/confirm-resolved`,
      { method: 'POST' }
    ),

  listMyFeedback: (silent = false) =>
    request<{ items: MyFeedbackItem[] }>('/api/v1/feedback/mine', silent ? { headers: { 'X-Lyco-Purpose': 'init' } } : undefined),

  submitFeedback: (payload: {
    session_id?: number
    game_id?: number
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

  // AI 视觉自动打标（草稿预览 -> 一键采纳正式入库）
  getAIStatus: () => request<AIStatusInfo>('/api/v1/ai/status'),

  getSessionAIDrafts: (sessionId: number, polling = false) =>
    request<{ job: AIAnalysisJob | null; status: AIStatusInfo }>(`/api/v1/sessions/${sessionId}/ai-drafts`, polling ? { headers: { 'X-Lyco-Purpose': 'poll' } } : undefined),

  startSessionAIAnalysis: (sessionId: number, bvid?: string, ignoreBudget = false) =>
    request<{ job: AIAnalysisJob }>(`/api/v1/sessions/${sessionId}/ai-analyze`, {
      method: 'POST',
      body: JSON.stringify({ bvid: bvid || '', ignore_budget: ignoreBudget }),
    }),

  adoptSessionAIDrafts: (
    sessionId: number,
    payload?: { draft_job_id?: number; draft_ids?: string[]; min_confidence?: number; nickname?: string }
  ) =>
    request<{ adopted_count: number; failed_draft_ids?: string[]; segments: SegmentItem[]; job: AIAnalysisJob }>(
      `/api/v1/sessions/${sessionId}/ai-drafts/adopt`,
      {
        method: 'POST',
        body: JSON.stringify(payload || {}),
      }
    ),

  dismissSessionAIDraft: (sessionId: number, draftId: string, draftJobId?: number) =>
    request<{ job: AIAnalysisJob }>(`/api/v1/sessions/${sessionId}/ai-drafts/${encodeURIComponent(draftId)}/dismiss`, {
      method: 'POST',
      body: JSON.stringify({ draft_job_id: draftJobId }),
    }),

  updateSessionAIDraft: (
    sessionId: number,
    draftId: string,
    payload: { draft_job_id?: number; start_time?: number; end_time?: number; game_id?: number; sub_tag?: string; note?: string }
  ) =>
    request<{ job: AIAnalysisJob }>(`/api/v1/sessions/${sessionId}/ai-drafts/${encodeURIComponent(draftId)}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),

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
    payload: { draft_job_id?: number; game_id: number; sub_tag?: string; note?: string; nickname?: string }
  ) =>
    request<{ identified: boolean; session_id: number; draft_id: string; game: GameItem }>(
      `/api/v1/unconfirmed-drafts/${sessionId}/${encodeURIComponent(draftId)}/identify`,
      {
        method: 'POST',
        body: JSON.stringify(payload),
      }
    ),
}
