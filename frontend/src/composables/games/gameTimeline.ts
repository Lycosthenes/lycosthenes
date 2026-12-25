import type { GameAppearance } from '../../api/client'
import { buildBiliVideoLink } from '../../utils/biliLink'
import type { SourcePreference } from '../../utils/watchHistory'

export interface PlaybackSource {
  source_type?: string
  variant?: string
  owner_mid?: number
  owner_name?: string
  bvid: string
  aid?: number
  cid?: number
  page?: number
  local_start?: number
  jump_url?: string
  clipped_head?: boolean
}

export interface SessionTimelineNode {
  key: string
  session_id: number
  stream_date: string
  session_title?: string
  year: string
  segments: GameAppearance[]
  totalDuration: number
  minStart: number
  epNo: number
  totalEps: number
}

export interface NextEpisodeTarget {
  epNo: number
  streamDate: string
  appearance: GameAppearance
  source: PlaybackSource
  href: string
}

export interface DetailStickySummary {
  totalSessions: number
  watchedSessions: number
  nextEpisode: NextEpisodeTarget | null
}

// 按直播场次聚合，旧记录缺少场次 ID 时按日期聚合。期号不随筛选、排序变化。
export function groupGameSessions(appearances: GameAppearance[]): SessionTimelineNode[] {
  const map = new Map<string, SessionTimelineNode>()
  for (const ap of appearances) {
    const key = ap.session_id ? `s:${ap.session_id}` : `d:${ap.stream_date}`
    let node = map.get(key)
    if (!node) {
      node = {
        key,
        session_id: ap.session_id || 0,
        stream_date: ap.stream_date || '',
        session_title: ap.session_title,
        year: (ap.stream_date || '').slice(0, 4),
        segments: [],
        totalDuration: 0,
        minStart: 0,
        epNo: 0,
        totalEps: 0,
      }
      map.set(key, node)
    }
    node.segments.push(ap)
  }
  const nodes = Array.from(map.values())
  for (const n of nodes) {
    n.segments.sort((a, b) => a.start_time - b.start_time)
    n.totalDuration = n.segments.reduce((acc, s) => acc + Math.max(0, s.end_time - s.start_time), 0)
    n.minStart = n.segments[0]?.start_time || 0
  }
  nodes.sort((a, b) => a.stream_date.localeCompare(b.stream_date) || a.minStart - b.minStart)
  nodes.forEach((n, idx) => {
    n.epNo = idx + 1
    n.totalEps = nodes.length
  })
  return nodes
}

export function orderSourcesByPref(sources: PlaybackSource[] | undefined, pref: SourcePreference): PlaybackSource[] {
  const list = [...(sources || [])]
  const score = (s: PlaybackSource) => {
    const v = s.source_type === 'official' ? 'official' : s.variant === 'danmaku' ? 'danmaku' : 'clean'
    if (pref !== 'auto' && v === pref) return 100
    if (v === 'official') return 60
    if (v === 'clean') return 40
    return 20
  }
  return list.sort((a, b) => score(b) - score(a))
}

export function makeSourceHref(src: PlaybackSource, opts?: { overrideStartSec?: number; omitProgress?: boolean }): string {
  if (opts?.omitProgress) {
    return buildBiliVideoLink({
      bvid: src.bvid,
      aid: src.aid,
      cid: src.cid,
      page: src.page,
      startSec: 0,
    })
  }
  const sec = opts?.overrideStartSec != null ? opts.overrideStartSec : src.local_start
  return buildBiliVideoLink({
    bvid: src.bvid,
    aid: src.aid,
    cid: src.cid,
    page: src.page,
    startSec: sec,
    fallbackWebUrl: opts?.overrideStartSec != null ? undefined : src.jump_url,
  })
}

export function workbenchRouteForNode(node: SessionTimelineNode) {
  const seg =
    node.segments.find((s) => (s.feedbacks || []).some((f) => f.status !== 'resolved')) ||
    node.segments[0]
  if (!seg?.primary_bvid) return '/videos'
  const query: Record<string, string> = {}
  if (seg.segment_uuid) {
    if (seg.segment_uuid.startsWith('ai-draft-')) {
      query.draft = seg.segment_uuid.slice('ai-draft-'.length)
    } else {
      query.seg = seg.segment_uuid
    }
  }
  const openFb = (seg.feedbacks || []).find((f) => f.status !== 'resolved')
  if (openFb) {
    query.fb = String(openFb.id)
    const targetSec = openFb.category === 'wrong_end' ? seg.end_time : seg.start_time
    query.t = String(Math.floor(targetSec))
  } else if (Number.isFinite(seg.start_time)) {
    query.t = String(Math.floor(seg.start_time))
  }
  return { path: `/workbench/${seg.primary_bvid}`, query }
}
