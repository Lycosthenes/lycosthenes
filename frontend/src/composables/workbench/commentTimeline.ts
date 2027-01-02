import type { TimelineShotsPayload, VideoItem } from '../../api/client'
import { formatTimestamp } from '../../utils/format'
import { mapStreamTsToTimelineVideo } from './timelineComposer'
import type { UnifiedTimelineItem } from './types'

// 按视频源顺序输出评论区指路轴。断播空档没有对应的视频时间，跳过这些切点。
export function buildCommentTimeline(timeline: TimelineShotsPayload, video: VideoItem, items: UnifiedTimelineItem[]): string {
  const sources = timeline.merged_sources
  const merged = !!sources && sources.length > 1
  const groups = new Map<string, { title: string; multiPart: boolean; lines: string[] }>()
  if (merged) {
    for (const source of sources) {
      groups.set(source.bvid, {
        title: `【官方回放 · ${source.label} (${source.bvid})】`,
        multiPart: source.parts_count > 1,
        lines: [],
      })
    }
  } else {
    const label = video.source_type === 'official' ? '官方回放' : `录播(${video.owner_name})`
    groups.set(video.bvid, {
      title: `【本场直播指路时间轴 · 适配${label}】`,
      multiPart: timeline.parts.length > 1,
      lines: [],
    })
  }

  for (const item of items) {
    const position = mapStreamTsToTimelineVideo(timeline, video, merged, item.start_time)
    if (!position.inRange) continue
    const group = groups.get(merged ? position.bvid : video.bvid)
    if (!group) continue
    const part = group.multiPart ? `P${position.page} ` : ''
    const name = item.parent_name ? `${item.parent_name} · ${item.game_name}` : item.game_name
    const tag = item.sub_tag ? ` [${item.sub_tag}]` : ''
    const note = item.note && item.origin === 'human' ? ` (${item.note})` : ''
    group.lines.push(`${part}${formatTimestamp(position.localSec)} ${name}${tag}${note}`)
  }

  return Array.from(groups.values())
    .filter(group => group.lines.length > 0)
    .map(group => [group.title, ...group.lines].join('\n'))
    .join('\n\n')
}
