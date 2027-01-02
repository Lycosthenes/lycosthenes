import type { AIDraftSegment, SegmentItem } from '../../api/client'

export interface UnifiedTimelineItem {
  key: string
  origin: 'human' | 'ai'
  start_time: number
  end_time: number
  game_id: number
  game_name: string
  parent_name?: string
  game_color: string
  header_image?: string
  sub_tag?: string
  note?: string
  adopted: boolean
  is_unconfirmed: boolean
  is_superseded?: boolean
  confidence?: number
  kind?: string
  locked?: boolean
  upvotes?: number
  downvotes?: number
  competing_count?: number
  is_mine?: boolean
  segment?: SegmentItem
  draft?: AIDraftSegment
}

export interface MappedVideoPosition {
  bvid: string
  aid?: number
  sourceLabel?: string
  page: number
  cid: number
  localSec: number
  inRange: boolean
}

export interface WorkbenchFeedbackForm {
  category: 'wrong_game' | 'wrong_time' | 'split_session' | 'other'
  message: string
  segment_uuid: string
  game_id?: number
  context_label: string
}

export interface TimelineSelectionOptions {
  toggle?: boolean
  scrollSprites?: boolean
  scrollSidebar?: boolean
  targetEnd?: boolean
}
