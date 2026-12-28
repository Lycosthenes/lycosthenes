import type { MonitorTrace } from '../../../api/monitor'
import { toRow } from './records'

// Date.parse 只保留毫秒。补回服务端 RFC 3339 时间中的微秒，避免短调用挤在同一起点。
function unixMicros(timestamp: string) {
  const fraction = timestamp.match(/\.(\d+)/)?.[1] ?? ''
  return Date.parse(timestamp) * 1000 + Number(fraction.padEnd(6, '0').slice(3, 6))
}

export function buildTimeline(trace: MonitorTrace) {
  if (!trace.as_of || !Array.isArray(trace.calls) || !Array.isArray(trace.archive)) {
    throw new Error('链路数据不完整')
  }
  const asOf = unixMicros(trace.as_of)
  if (!Number.isFinite(asOf)) throw new Error('快照时间无效')
  const parent = trace.request ?? trace.active
  const records = [...(parent ? [parent] : []), ...trace.calls, ...trace.archive]
  const events = records.map(record => {
    const row = toRow(record)
    // 归档只记录完成时间，开始时间由耗时倒推，精度受毫秒时间戳限制。
    const archived = 'event_id' in record
    const start = archived
      ? record.finished_ms * 1000 - record.duration_us
      : unixMicros(record.started_at)
    const elapsed = row.duration_us ?? Math.max(0, asOf - start)
    const error = row.status_code === null || (row.status_code ?? 0) >= 400 || !!row.error_kind
    if (!Number.isFinite(start) || !Number.isFinite(elapsed) || elapsed < 0) throw new Error('链路时间无效')
    return { row, start, elapsed, archived, error }
  }).sort((a, b) => a.start - b.start || (a.row.attempt ?? 0) - (b.row.attempt ?? 0))

  // 所有行共用起点及刻度，保留调用之间的重叠和空隙。
  const origin = events[0]?.start ?? asOf
  const span = Math.max(0, ...events.map(event => event.start + event.elapsed - origin))
  const groups = new Map<string, number>()
  const items = events.map(event => {
    const id = event.row.operation_id
    if (id && !groups.has(id)) groups.set(id, groups.size + 1)
    const offset = event.start - origin
    return {
      ...event, offset, group: id ? groups.get(id) : undefined,
      bar: { left: 100 * offset / (span || 1) + '%', width: 100 * event.elapsed / (span || 1) + '%' },
    }
  })
  return {
    items, span, asOf: trace.as_of, truncated: trace.truncated,
    hasParent: items.some(item => item.row.stream === 'inbound'),
    calls: items.filter(item => item.row.stream === 'outbound').length,
    retries: items.filter(item => (item.row.attempt ?? 0) > 1).length,
    errors: items.filter(item => item.error).length,
    archived: trace.archive.length,
  }
}
