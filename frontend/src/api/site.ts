import { cachedFetch } from '../lib/clientCache'
import { request } from './http'

export interface TitleRulesConfig {
  include_regex?: string
  exclude_regex?: string
  case_insensitive?: boolean
  date_regex?: string
  variant_clean_regex?: string
  variant_danmaku_regex?: string
  game_extract_regex?: string
  title_clean_regex?: string
}

export interface BackupSourceInfo {
  id: string
  mid: number
  name: string
  short_name?: string
  list_type?: number
  biz_id?: number
  title_include?: string
  title_exclude?: string[]
  title_rules?: TitleRulesConfig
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
  official_title_rules?: TitleRulesConfig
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
    collab_task_count?: number
  }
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

export const siteApi = {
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

  getContributorLeaderboard: (options?: { force?: boolean }) =>
    cachedFetch<{ total: number; items: ContributorLeaderboardItem[] }>({
      key: 'contrib_leaderboard:v1',
      storage: 'memory',
      ttlMs: 60_000,
      maxStaleMs: 10 * 60_000,
      force: options?.force,
      fetcher: () => request<{ total: number; items: ContributorLeaderboardItem[] }>('/api/v1/contributors/leaderboard'),
    }),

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

  // 匿名去重 UI 视图偏好统计（光轨 vs 热力尺，静默上报、绝不阻塞界面）
  reportUIPreference: (payload: {
    client_id: string
    feature?: string
    choice: 'rail' | 'heatmap'
    initial_choice?: 'rail' | 'heatmap'
    device: 'desktop' | 'mobile'
    is_manual_switch: boolean
  }) => {
    try {
      void fetch('/api/v1/telemetry/ui-preference', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'X-Lyco-Client': 'web' },
        body: JSON.stringify({
          feature: 'game_timeline_view',
          ...payload,
        }),
        keepalive: true,
      }).catch(() => {})
    } catch {
      // ignore network errors silently
    }
  },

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
