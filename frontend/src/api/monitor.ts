import { request } from './http'

export type MonitorTraffic = 'viewer' | 'admin' | 'asset' | 'health' | 'unmatched' | 'preflight' | 'background' | 'telemetry'
export type MonitorStream = 'inbound' | 'outbound'
export type MonitorRange = '5m' | '1h' | '24h' | '7d'
export type ExceptionRange = MonitorRange | '30d'
type CacheState = 'hit' | 'miss' | 'bypass' | 'unknown'

export interface InFlight {
  purpose?: 'init' | 'prefetch' | 'poll'
  request_id: string
  started_at: string
  listener: 'public' | 'admin' | 'shared'
  traffic: MonitorTraffic
  method: string
  route: string
  client: 'web' | 'admin' | 'userscript' | 'unknown'
  device?: 'desktop' | 'mobile'
  client_tag?: string
}

interface Result {
  finished_at: string
  duration_us: number
  status_code: number | null
  response_bytes: number | null
  error_kind?: string
}

interface RequestTarget {
  session_id?: number
  game_id?: number
  bvid?: string
  page?: number
  page_size?: number
  batch_size?: number
}

export interface RequestRecord extends InFlight, Result {
  target_name?: string
  target?: RequestTarget
  response_cache: CacheState
  snapshot_cache: CacheState
  database: { count: number; total_us: number } | null
  serialize_us: number | null
}

export interface OutboundCall extends Result {
  call_id: string
  operation_id: string
  attempt: number
  parent_request_id?: string
  ai_job_id?: number
  sync_run_id?: number
  started_at: string
  traffic: MonitorTraffic
  provider: string
  method: string
  operation: string
}

export interface HTTPException extends Omit<Result, 'finished_at'> {
  event_id: string
  finished_ms: number
  expires_ms: number
  stream: MonitorStream
  traffic: MonitorTraffic
  method: string
  operation: string
  listener?: InFlight['listener']
  client?: InFlight['client']
  provider?: string
  request_id?: string
  operation_id?: string
  attempt?: number
  ai_job_id?: number
  sync_run_id?: number
  session_id?: number
  game_id?: number
  bvid?: string
  slow: boolean
  response_cache?: CacheState
  snapshot_cache?: CacheState
  query_count: number | null
  query_total_us: number | null
  serialize_us: number | null
}

export type TraceTarget = { request_id: string } | { operation_id: string }

export interface MonitorTrace {
  as_of: string
  active?: InFlight
  request?: RequestRecord
  calls: OutboundCall[]
  archive: HTTPException[]
  truncated: boolean
}

export interface ExceptionCursor {
  before_ms: string
  before_id: string
}

export interface MonitorCursor {
  boot_id: string
  stream: MonitorStream
  sequence: string // uint64，全程按字符串传递
}

export interface ProxyHealth {
  state: 'up' | 'suspect' | 'down'
  checked_at: string
  failed_since?: string
  recovered_at?: string
  consecutive_failures: number
}

export interface MonitorPage<T> {
  proxy_health?: ProxyHealth
  items: T[]
  next_cursor: MonitorCursor
  has_more: boolean
  reset: boolean
  overwritten: number
  dropped_total: number
}

export interface MonitorStats {
  count: number
  qps: number | null
  failures: number
  failure_rate: number | null
  slow: number
  status_1xx: number
  status_2xx: number
  status_3xx: number
  status_4xx: number
  status_5xx: number
  no_response: number
  mean_ms: number | null
  p95_ms: number | null
  p99_ms: number | null
  max_ms: number | null
  cache_hit_rate: number | null
  snapshot_hit_rate: number | null
  response_bytes: number
  measured_sizes: number
  retries: number
}

export interface MonitorOverview {
  as_of: string
  period_sec: number
  boot_id: string
  current_qps: number
  in_flight: number
  dropped_total: number
  archive_dropped: number
  flush_failed: boolean
  summary: MonitorStats
  trend: (MonitorStats & { start_unix: number })[]
  routes: (MonitorStats & { method: string; operation: string; provider: string })[]
}

export interface VisitCounts {
  page_views: number
  game_opens: number
  replay_opens: number
  version_selects: number
  official: number
  clean: number
  danmaku: number
}

export interface Breakdown {
  value: string
  page_views: number
  game_opens: number
  replay_opens: number
}

export interface VisitAudience {
  last_ms: number
  active: number
  today: number
  visits: number
  multiple: number
  unlinked: number
  opened_pairs: number
  converted_pairs: number
  repeated_pairs: number
  entries: Breakdown[]
  devices: Breakdown[]
  actions: Breakdown[]
}

export interface VisitDetail {
  occurred_ms: number
  event_kind: string
  visit_key: string
  entry: string
  device: string
  action: string
  game_id: number
  name: string
  session_id: number
  title: string
  stream_date: string
  bvid: string
  owner_name: string
  variant: string
  part: number
  start_sec: number | null
}

export interface VisitRank {
  name: string
  game_id?: number
  session_id?: number
  stream_date?: string
  bvid?: string
  owner_name?: string
  count: number
  last_ms: number
  official: number
  clean: number
  danmaku: number
}

export interface VisitPath {
  visit_key: string
  first_ms: number
  last_ms: number
  games: number
  page_views: number
  game_opens: number
  replay_opens: number
}

export interface VisitHistory {
  trend: MonitorVisits['trend']
  today: VisitCounts
  yesterday: VisitCounts
  week: VisitCounts
  previous_week: VisitCounts
}

interface VisitPage<T> {
  items: T[]
  as_of_ms: number
  has_more: boolean
}

export type VisitResult =
  | { section: 'overview'; data: MonitorVisits }
  | { section: 'events'; data: VisitPage<VisitDetail> }
  | { section: 'rankings'; data: VisitPage<VisitRank> }
  | { section: 'paths'; data: VisitPage<VisitPath> }
  | { section: 'history'; data: VisitHistory }

export interface VisitQuery {
  section: VisitResult['section']
  range: MonitorRange | '30d' | '90d'
  group?: 'games' | 'sessions' | 'sources'
  date?: string
  q?: string
  event_kind?: string
  device?: string
  entry?: string
  action?: string
  variant?: string
  game_id?: string
  session_id?: string
  bvid?: string
  visit_key?: string
  offset?: string
  as_of_ms?: string
}

export interface MonitorVisits {
  audience?: VisitAudience
  as_of: string
  period_sec: number
  summary: VisitCounts
  trend: (VisitCounts & { start_unix: number })[]
  games: { game_id: number; name: string; count: number }[]
  sessions: (Pick<VisitCounts, 'official' | 'clean' | 'danmaku'> & {
    session_id: number; title: string; stream_date: string; count: number
  })[]
}

export type TrafficFilter = MonitorTraffic | 'all'
export interface MonitorFilters {
  hide_auto?: string
  traffic: TrafficFilter
  method?: string
  operation?: string
  provider?: string
  status?: string
  kind?: '' | 'slow' | 'error' | 'write'
  q?: string
}

function read<T>(path: string, params: Record<string, string | undefined>, signal?: AbortSignal) {
  const query = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value) query.set(key, value)
  }
  return request<T>(`/api/v1/admin/monitor/${path}?${query}`, { signal, cache: 'no-store' })
}

function readPage<T>(path: 'requests' | 'calls') {
  return (filters: MonitorFilters, cursor?: MonitorCursor, signal?: AbortSignal) => {
    const { traffic, method, status, kind, q, operation, provider } = filters
    return read<MonitorPage<T>>(path, {
      traffic, method, status, kind, q, operation, provider, hide_auto: filters.hide_auto, limit: '100',
      boot_id: cursor?.boot_id, stream: cursor?.stream, sequence: cursor?.sequence,
    }, signal)
  }
}

export const monitorApi = {
  requests: readPage<RequestRecord>('requests'),
  calls: readPage<OutboundCall>('calls'),
  active: (traffic: TrafficFilter, signal?: AbortSignal) =>
    read<{ items: InFlight[]; total: number }>('active', { traffic }, signal),
  exceptions: (filters: MonitorFilters & { stream: MonitorStream | 'all'; kind: '' | 'slow' | 'error'; range: ExceptionRange }, signal?: AbortSignal, cursor?: ExceptionCursor) =>
    read<{ items: HTTPException[]; has_more: boolean }>('exceptions', { ...filters, ...cursor, limit: '100' }, signal),
  trace: (target: TraceTarget, signal?: AbortSignal) =>
    read<MonitorTrace>('trace', target, signal),
  overview: (filters: { traffic: TrafficFilter; stream: MonitorStream; range: MonitorRange }, signal?: AbortSignal) =>
    read<MonitorOverview>('overview', filters, signal),
  async visits({ section, ...params }: VisitQuery, signal?: AbortSignal): Promise<VisitResult> {
    switch (section) {
      case 'overview': return { section, data: await read<MonitorVisits>('visits', params, signal) }
      case 'history': return { section, data: await read<VisitHistory>('visits/history', {}, signal) }
      case 'events': return { section, data: await read<VisitPage<VisitDetail>>('visits/events', params, signal) }
      case 'paths': return { section, data: await read<VisitPage<VisitPath>>('visits/paths', params, signal) }
      case 'rankings': return { section, data: await read<VisitPage<VisitRank>>('visits/rankings', params, signal) }
    }
  },
}
