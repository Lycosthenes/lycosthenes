import type { VisitDetail, VisitPath, VisitQuery, VisitRank } from '../../../api/monitor'
import { deviceLabels } from './records'

export const sections = { overview: '概览', events: '访问流水', rankings: '完整排行', paths: '会话路径', history: '日周对比' }
export const groups = { games: '游戏详情', sessions: '直播场次', sources: '回放片源' }
export const kinds = { page_view: '浏览页面', game_open: '打开游戏', replay_open: '直接跳转', version_select: '主动选版' }
export const variants = { official: '官方原流', clean: '无弹幕', danmaku: '有弹幕' }
export const entries = {
  games: '游戏列表', game_page: '游戏独立页', game_modal: '游戏弹窗', videos: '回放列表',
  random: '随机切片', identify: '协作广场', report: '年度报告', guestbook: '留言板',
}
export const actions = { select: '选版', default: '默认播放', resume: '续播 / 重看', native_resume: 'B 站续播', next: '下一场' }
export const filters = {
  event_kind: { title: '行为', labels: kinds }, entry: { title: '入口', labels: entries },
  device: { title: '设备', labels: deviceLabels }, action: { title: '跳转方式', labels: actions }, variant: { title: '版本', labels: variants },
}
export type VisitFilter = keyof typeof filters
export function label(field: VisitFilter, value: string) {
  return (filters[field].labels as Record<string, string>)[value] || '未知'
}
export const pageSize = 50
export function visitDate(ms: number) {
  return new Date(ms + 8 * 3600_000).toISOString().slice(0, 10)
}
export function visitTime(ms: number) {
  return new Date(ms + 8 * 3600_000).toISOString().slice(5, 19).replace('T', ' ')
}
export function since(ms: number, now: number) {
  const seconds = Math.max(0, Math.floor((now - ms) / 1000))
  if (seconds < 60) return seconds < 10 ? '刚刚' : seconds + ' 秒前'
  if (seconds < 3600) return Math.floor(seconds / 60) + ' 分钟前'
  if (seconds < 86400) return Math.floor(seconds / 3600) + ' 小时前'
  return Math.floor(seconds / 86400) + ' 天前'
}

export function drill(row: VisitRank): Partial<VisitQuery> {
  if (row.bvid) return { bvid: row.bvid }
  if (row.game_id) return { game_id: String(row.game_id), event_kind: 'game_open' }
  return { session_id: String(row.session_id) }
}

// 每页显式选择导出字段，排除临时会话标识、筛选关键词和后端新增字段。
export function exportVisits(rows: (VisitDetail | VisitRank | VisitPath)[]) {
  return JSON.stringify(rows.map(row => {
    if ('first_ms' in row) {
      const { first_ms, last_ms, page_views, game_opens, replay_opens, games } = row
      return { first_ms, last_ms, page_views, game_opens, replay_opens, games }
    }
    const { game_id, session_id, name, stream_date, bvid, owner_name } = row
    const target = { game_id, session_id, name, stream_date, bvid, owner_name }
    if ('count' in row) {
      const { count, last_ms, official, clean, danmaku } = row
      return { ...target, count, last_ms, official, clean, danmaku }
    }
    const { title, occurred_ms, event_kind, entry, device, action, variant, part, start_sec } = row
    return { ...target, title, occurred_ms, event_kind, entry, device, action, variant, part, start_sec }
  }), null, 2)
}
