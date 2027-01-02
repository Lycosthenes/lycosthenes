import type {
  HTTPException, InFlight, MonitorStream, OutboundCall, RequestRecord, TrafficFilter,
} from '../../../api/monitor'

export const trafficLabels: Record<TrafficFilter, string> = {
  viewer: '观众', admin: '管理', background: '后台任务', asset: '静态资源',
  telemetry: '统计上报', health: '健康检查', preflight: '预检', unmatched: '未匹配', all: '全部流量',
}

export const clientLabels = { web: '网页', userscript: '油猴', admin: '管理后台', unknown: '未知' }
export const listenerLabels = { public: '观众端口', admin: '管理端口', shared: '共用端口' }
export const cacheLabels = { hit: '命中', miss: '未命中', bypass: '跳过', unknown: '未知' }
export const deviceLabels = { desktop: '桌面端', mobile: '移动端' }

export function duration(ms?: number | null) {
  if (ms == null) return '—'
  if (ms >= 1000) return `${Number((ms / 1000).toFixed(2))} s`
  if (ms > 0 && ms < 1) return `${Math.round(ms * 1000)} μs`
  return `${Number(ms.toFixed(2))} ms`
}

export function micros(us?: number | null) {
  return us == null ? '—' : duration(us / 1000)
}

export function bytes(n?: number | null) {
  if (n == null) return '—'
  if (n < 1024) return `${n} B`
  const unit = Math.min(Math.floor(Math.log(n) / Math.log(1024)), 4)
  return `${(n / 1024 ** unit).toFixed(1)} ${['B', 'KiB', 'MiB', 'GiB', 'TiB'][unit]}`
}

const timeFormat = new Intl.DateTimeFormat('zh-CN', {
  month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23',
})

export function localTime(value?: string | number) {
  return value == null ? '—' : timeFormat.format(new Date(value))
}

// 视图与导出均只读取约定的字段，忽略新增的服务端字段。明细中保留原单位与空值。
export function toRow(record: InFlight | RequestRecord | OutboundCall | HTTPException) {
  const archived = 'event_id' in record ? record : undefined
  const call = 'call_id' in record ? record : undefined
  const inbound = 'route' in record ? record : undefined
  const request = 'database' in record ? record : undefined
  const result = 'finished_at' in record ? record : archived
  const target = request?.target
  const stream: MonitorStream = archived?.stream ?? (call ? 'outbound' : 'inbound')
  return {
    event_id: 'event_id' in record ? record.event_id : 'call_id' in record ? record.call_id : record.request_id,
    stream,
    request_id: inbound?.request_id ?? call?.parent_request_id ?? archived?.request_id,
    started_at: 'started_at' in record ? record.started_at : undefined,
    finished_at: 'finished_at' in record ? record.finished_at : archived && new Date(archived.finished_ms).toISOString(),
    traffic: record.traffic,
    method: record.method,
    operation: 'operation' in record ? record.operation : record.route,
    listener: inbound?.listener ?? archived?.listener,
    client: inbound?.client ?? archived?.client,
    device: inbound?.device,
    purpose: inbound?.purpose,
    target_name: request?.target_name,
    client_tag: inbound?.client_tag,
    session_id: target?.session_id ?? archived?.session_id,
    game_id: target?.game_id ?? archived?.game_id,
    bvid: target?.bvid ?? archived?.bvid,
    page: target?.page,
    page_size: target?.page_size,
    batch_size: target?.batch_size,
    provider: call?.provider ?? archived?.provider,
    operation_id: call?.operation_id ?? archived?.operation_id,
    attempt: call?.attempt ?? archived?.attempt,
    ai_job_id: call?.ai_job_id ?? archived?.ai_job_id,
    sync_run_id: call?.sync_run_id ?? archived?.sync_run_id,
    duration_us: result?.duration_us,
    status_code: result?.status_code,
    response_bytes: result?.response_bytes,
    error_kind: result?.error_kind,
    slow: archived?.slow ?? (result && result.duration_us >= 1_000_000),
    response_cache: request?.response_cache ?? archived?.response_cache,
    snapshot_cache: request?.snapshot_cache ?? archived?.snapshot_cache,
    query_count: request ? request.database?.count ?? null : archived?.query_count,
    query_total_us: request ? request.database?.total_us ?? null : archived?.query_total_us,
    serialize_us: request ? request.serialize_us : archived?.serialize_us,
  }
}

export type MonitorRow = ReturnType<typeof toRow>

export function exportRows(rows: MonitorRow[]) {
  // 匿名标签仅在内存里用于临时关联。
  return JSON.stringify(rows.map(({ client_tag, ...record }) => record), null, 2)
}
