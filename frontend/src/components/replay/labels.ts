import type { StreamSession } from '../../api/sessions'
import { formatUpdatingSession } from '../../utils/format'
export function mainVideo(s: StreamSession) {
  const first = s.report?.broadcasts?.[0]?.sources[0]
  const primary = first && s.videos.find((v) => v.bvid === first.bvid)
  if (primary) return { ...primary, page: first.from }
  const eligible = s.videos.filter((v) => !s.report?.excluded?.includes(v.bvid))
  const official = eligible.filter((v) => v.source_type === 'official')
  const videos = official.length ? official : eligible.length ? eligible : s.videos
  return videos.reduce((a, b) => (a.duration >= b.duration ? a : b))
}
export function replayDuration(s: StreamSession) {
  const broadcasts = s.report?.broadcasts
  if (!broadcasts?.length) return s.max_duration
  return broadcasts.reduce((total, b) => total + b.end - b.start, 0)
}
export function sessionTitle(s: StreamSession) {
  const raw = mainVideo(s)?.title || s.title || ''
  return (
    raw
      .replace(/^【直播回放】\s*/, '')
      .replace(/\s*20\d\d年\d+月\d+日\d+点场\s*$/, '')
      .trim() || raw
  )
}
export function dateLabel(s: StreamSession, long = false) {
  const iso = s.stream_date
  const week = '日一二三四五六'[new Date(iso + 'T00:00:00Z').getUTCDay()]
  if (!week) return iso
  return (long ? iso.slice(0, 4) + '.' : '') + iso.slice(5).replace('-', '.') + '  周' + week
}
export function slotLabel(s: StreamSession) {
  const count = s.report?.broadcasts?.length || 0
  if (count > 1) return `同日 ${count} 场`
  return mainVideo(s)?.title?.match(/\d{1,2}点场/)?.[0] || ''
}
export function statusInfo(s: StreamSession) {
  switch (s.completeness_status) {
    case 'live_updating':
      return [formatUpdatingSession(s), 'updating']
    case 'waiting_official':
      return ['待官方发布', 'warn']
    case 'historical_archive':
      return ['历史归档', 'muted']
    case 'missing_official':
      return ['仅第三方留档', 'warn']
    case 'missing_third_party':
      return ['仅官方回放', 'warn']
    case 'duration_mismatch':
      return ['时长差异', 'warn']
    default:
      if (!s.has_official && s.has_third_party && s.stream_date < '2021-09-02') return ['历史归档', 'muted']
      return [s.has_official && s.has_third_party ? '多源齐全' : s.has_official ? '官方回放' : '第三方录播', 'ok']
  }
}
export function gameText(s: StreamSession) {
  return (
    s.games?.map((g) => g.name).join('  ·  ') ||
    (s.segment_count ? '已收录 ' + s.segment_count + ' 段' : '暂无游戏标签')
  )
}
export function workbench(s: StreamSession) {
  return '/workbench/' + s.videos[0].bvid
}
