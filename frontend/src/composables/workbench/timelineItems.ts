import type { AIDraftSegment, SegmentItem } from '../../api/client'
import { isDraftUnconfirmed, segOverlapRatio } from './timelineComposer'
import type { UnifiedTimelineItem } from './types'

// 保留备选版本的统计，主轨只显示生效的手工切片和未被覆盖的 AI 草稿。
export function buildTimelineItems(
  segments: SegmentItem[],
  pendingAIDrafts: AIDraftSegment[],
  showAllVersions: boolean,
  myPubUserId: string
): UnifiedTimelineItem[] {
  const humanAdopted = segments.filter((s) => s.adopted)
  const items: UnifiedTimelineItem[] = []

  for (const seg of segments) {
    if (!seg.adopted && !showAllVersions) continue
    const competingCount = segments.filter(
      (other) => other.uuid !== seg.uuid && segOverlapRatio(seg.start_time, seg.end_time, other.start_time, other.end_time) >= 0.35
    ).length
    items.push({
      key: `seg-${seg.uuid}`,
      origin: 'human',
      start_time: seg.start_time,
      end_time: seg.end_time,
      game_id: seg.game_id,
      game_name: seg.game?.name || `Game #${seg.game_id}`,
      parent_name: seg.game?.parent?.name,
      game_color: seg.game?.color || '#3b82f6',
      header_image: seg.game?.header_image,
      sub_tag: seg.sub_tag,
      note: seg.note,
      adopted: seg.adopted,
      is_unconfirmed: false,
      locked: seg.locked,
      upvotes: seg.upvotes,
      downvotes: seg.downvotes,
      competing_count: competingCount,
      is_mine: Boolean(myPubUserId && seg.submitter_id === myPubUserId),
      segment: seg,
    })
  }

  for (const d of pendingAIDrafts) {
    const dur = Math.max(1, d.end_time - d.start_time)
    const isSuperseded = humanAdopted.some((s) => {
      const overlap = Math.max(0, Math.min(d.end_time, s.end_time) - Math.max(d.start_time, s.start_time))
      return overlap / dur >= 0.5
    })
    if (isSuperseded && !showAllVersions) continue
    const unconfirmed = isDraftUnconfirmed(d)
    items.push({
      key: `ai-${d.id}`,
      origin: 'ai',
      start_time: d.start_time,
      end_time: d.end_time,
      game_id: d.matched_game_id || 0,
      game_name: d.matched_game?.name || d.suggested_name || d.game_name || '未知游戏（待确认）',
      parent_name: d.matched_game?.parent?.name,
      game_color: unconfirmed ? '#d97706' : d.matched_game?.color || '#8b5cf6',
      header_image: d.matched_game?.header_image || d.suggested_header_image,
      sub_tag: d.sub_tag,
      note: d.note,
      adopted: !isSuperseded,
      is_unconfirmed: unconfirmed,
      is_superseded: isSuperseded,
      confidence: d.confidence,
      kind: d.kind,
      draft: d,
    })
  }

  items.sort((a, b) => {
    if (a.start_time !== b.start_time) return a.start_time - b.start_time
    if (a.origin !== b.origin) return a.origin === 'human' ? -1 : 1
    return a.end_time - b.end_time
  })
  return items
}

export function itemSegmentUUID(item: UnifiedTimelineItem): string {
  if (item.origin === 'human' && item.segment) return item.segment.uuid
  if (item.origin === 'ai' && item.draft) return 'ai-draft-' + item.draft.id
  return ''
}
