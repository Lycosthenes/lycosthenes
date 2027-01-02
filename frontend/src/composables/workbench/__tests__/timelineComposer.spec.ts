import { describe, expect, it, vi } from 'vitest'
import { buildCommentTimeline } from '../commentTimeline'
import type { UnifiedTimelineItem } from '../types'
import { feedbackCategoryLabel } from '../../../utils/feedbackMeta'
import type { AIDraftSegment, TimelineShotsPayload, UnifiedTimelineFrame, VideoItem, VideoPart } from '../../../api/client'
import {
  buildOfficialSlotLabels,
  captureRangeThumbDataURL,
  composeMultiOfficialTimeline,
  confidenceBadgeClass,
  findNearestFrameIndex,
  isDraftUnconfirmed,
  mapStreamTsToTimelineVideo,
  segOverlapRatio,
  shortSlotLabel,
} from '../timelineComposer'

function makeVideo(overrides: Partial<VideoItem> & { bvid: string }): VideoItem {
  return {
    id: 1,
    session_id: 100,
    aid: 10001,
    title: '直播回放 20点场',
    cover: '',
    duration: 3600,
    offset_sec: 0,
    pub_date: '2026-12-20T12:00:00Z',
    stream_date: '2026-12-20',
    owner_mid: 13046,
    owner_name: '官方',
    source_type: 'official',
    variant: 'official',
    parts: [],
    segment_count: 0,
    ...overrides,
  }
}

function makePart(overrides: Partial<VideoPart>): VideoPart {
  return {
    id: 1,
    video_id: 1,
    bvid: 'BV1AAA',
    cid: 101,
    page: 1,
    part_title: 'P1',
    duration: 1800,
    start_offset: 0,
    ...overrides,
  }
}

function makeFrame(overrides: Partial<UnifiedTimelineFrame>): UnifiedTimelineFrame {
  return {
    global_index: 0,
    stream_ts: 0,
    video_ts: 0,
    page: 1,
    cid: 101,
    local_ts: 0,
    sheet_index: 0,
    offset_x: 0,
    offset_y: 0,
    width: 160,
    height: 90,
    img_x_len: 10,
    img_y_len: 10,
    ...overrides,
  }
}

describe('timelineComposer', () => {
  it('builds unique official slot labels with circled suffixes on duplicate hours', () => {
    const videos = [
      makeVideo({ bvid: 'BV1', title: '2026-12-20 19点场 直播回放' }),
      makeVideo({ bvid: 'BV2', title: '2026-12-20 19点场 续播' }),
      makeVideo({ bvid: 'BV3', title: '2026-12-20 22点场' }),
      makeVideo({ bvid: 'BV4', title: '无时间场次' }),
    ]
    const labels = buildOfficialSlotLabels(videos)
    expect(labels.get('BV1')).toBe('19点场①')
    expect(labels.get('BV2')).toBe('19点场②')
    expect(labels.get('BV3')).toBe('22点场')
    expect(labels.get('BV4')).toBe('第4段')
    expect(shortSlotLabel(labels.get('BV1'))).toBe('19点①')
    expect(shortSlotLabel(undefined)).toBe('')
  })

  it('classifies feedback labels, unconfirmed drafts, confidence classes, and overlap ratios', () => {
    expect(feedbackCategoryLabel('wrong_game')).toBe('游戏认错了')
    expect(feedbackCategoryLabel('split_session')).toBe('断播/场次需合并')
    expect(feedbackCategoryLabel('unknown')).toBe('观众反馈')

    const baseDraft: AIDraftSegment = {
      id: 'd1',
      start_time: 0,
      end_time: 100,
      kind: 'game',
      game_name: '未知游戏',
      confidence: 85,
      evidence: 'hud',
      match_source: 'custom',
      status: 'pending',
    }
    expect(isDraftUnconfirmed(baseDraft)).toBe(true)
    expect(isDraftUnconfirmed({ ...baseDraft, matched_game_id: 42 })).toBe(false)
    expect(isDraftUnconfirmed({ ...baseDraft, game_name: 'Slay the Spire', match_source: 'unconfirmed' })).toBe(true)
    expect(isDraftUnconfirmed({ ...baseDraft, game_name: 'Slay the Spire', suggested_name: '待确认游戏' })).toBe(true)
    expect(isDraftUnconfirmed({ ...baseDraft, game_name: 'Slay the Spire', suggested_name: '' })).toBe(false)

    expect(confidenceBadgeClass(85)).toContain('emerald')
    expect(confidenceBadgeClass(65)).toContain('amber')
    expect(confidenceBadgeClass(40)).toContain('rose')

    expect(segOverlapRatio(0, 100, 100, 200)).toBe(0)
    expect(segOverlapRatio(0, 100, 50, 150)).toBeCloseTo(0.5)
    expect(segOverlapRatio(0, 100, 20, 40)).toBeCloseTo(1)
  })

  it('finds nearest frame index via binary search', () => {
    expect(findNearestFrameIndex([], 50)).toBe(0)
    const frames = [10, 30, 60, 100].map((ts, idx) => makeFrame({ global_index: idx, stream_ts: ts, video_ts: ts }))
    expect(findNearestFrameIndex(frames, 0)).toBe(0)
    expect(findNearestFrameIndex(frames, 19)).toBe(0)
    expect(findNearestFrameIndex(frames, 21)).toBe(1)
    expect(findNearestFrameIndex(frames, 45)).toBe(2)
    expect(findNearestFrameIndex(frames, 500)).toBe(3)
  })

  it('帮认预览直连 CDN 并复用同一张雪碧图生成四帧', async () => {
    const sheet = 'https://bimp.hdslb.com/sheet.jpg'
    const frames = [15, 38, 62, 85].map((stream_ts, index) => makeFrame({ stream_ts, offset_x: 160 * index }))
    const timeline = {
      ...makeVideo({ bvid: 'BV1' }), parts: [], total_duration: 100, total_frames: frames.length, frames,
      sheets: ['/api/v1/proxy/image?url=' + encodeURIComponent(sheet)],
    }
    const load = vi.spyOn(HTMLImageElement.prototype, 'src', 'set').mockImplementation(function (this: HTMLImageElement) {
      Object.defineProperties(this, { naturalWidth: { value: 1600 }, naturalHeight: { value: 900 } })
      this.dispatchEvent(new Event('load'))
    })
    const drawImage = vi.fn()
    vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({
      drawImage, fillText: vi.fn(), fillRect: vi.fn(),
    } as unknown as CanvasRenderingContext2D)
    vi.spyOn(HTMLCanvasElement.prototype, 'toDataURL').mockReturnValue('data:image/jpeg;base64,AAAA')
    expect(await captureRangeThumbDataURL(timeline, 0, 100)).toBe('data:image/jpeg;base64,AAAA')
    expect(load).toHaveBeenCalledExactlyOnceWith(sheet)
    expect(drawImage.mock.calls[0][0]).toMatchObject({
      crossOrigin: 'anonymous', referrerPolicy: 'no-referrer', fetchPriority: 'high',
    })
    expect(drawImage.mock.calls.map(call => call[1])).toEqual([0, 160, 320, 480])
  })

  it('maps stream timestamp to local part and handles offsets & composite gaps', () => {
    const video = makeVideo({ bvid: 'BV1MAIN', aid: 555 })
    const tl: TimelineShotsPayload = {
      bvid: 'BV1MAIN',
      session_id: 100,
      source_type: 'official',
      owner_name: '官方',
      offset_sec: 100,
      total_duration: 4000,
      parts: [
        makePart({ page: 1, cid: 11, start_offset: 0, duration: 1000, source_bvid: 'BV1A', source_aid: 111, source_label: '19点场' }),
        makePart({ page: 1, cid: 22, start_offset: 2000, duration: 1500, source_bvid: 'BV1B', source_aid: 222, source_label: '21点场' }),
      ],
      sheets: [],
      total_frames: 0,
      frames: [],
    }

    // Outside timeline range
    expect(mapStreamTsToTimelineVideo(tl, video, true, 50).inRange).toBe(false)
    expect(mapStreamTsToTimelineVideo(null, video, false, 150).inRange).toBe(false)

    // Inside first part: videoTs = 350 - 100 = 250
    const hit1 = mapStreamTsToTimelineVideo(tl, video, true, 350)
    expect(hit1).toMatchObject({
      bvid: 'BV1A',
      aid: 111,
      sourceLabel: '19点场',
      page: 1,
      cid: 11,
      localSec: 250,
      inRange: true,
    })

    // Inside large inter-video gap (> 120s) under composite official mode
    const inGap = mapStreamTsToTimelineVideo(tl, video, true, 1600) // videoTs = 1500, next part starts at 2000 (gapAhead = 500)
    expect(inGap.inRange).toBe(false)

    expect(mapStreamTsToTimelineVideo(tl, video, false, 2099).inRange).toBe(false)
    const reordered = {
      ...tl,
      parts: [makePart({ page: 20, cid: 200 }), makePart({ page: 3, cid: 30, start_offset: 1800 })],
    }
    expect(mapStreamTsToTimelineVideo(reordered, video, false, 50)).toMatchObject({ page: 20, cid: 200, inRange: false })
    expect(mapStreamTsToTimelineVideo(reordered, video, false, 1899)).toMatchObject({ page: 20, localSec: 1799 })
    expect(mapStreamTsToTimelineVideo(reordered, video, false, 1900)).toMatchObject({ page: 3, cid: 30, localSec: 0 })

    // Inside second part: videoTs = 2400 - 100 = 2300 => localSec = 300
    const hit2 = mapStreamTsToTimelineVideo(tl, video, true, 2400)
    expect(hit2).toMatchObject({
      bvid: 'BV1B',
      aid: 222,
      cid: 22,
      localSec: 300,
      inRange: true,
    })
  })

  it('exports only reachable third-party cuts and excludes internal AI notes', () => {
    const video = makeVideo({ bvid: 'BV1', source_type: 'third_party', owner_name: '录播组', offset_sec: 80 })
    const timeline: TimelineShotsPayload = {
      ...video, total_duration: 1800, parts: [makePart({ bvid: video.bvid })], sheets: [], total_frames: 0, frames: [],
    }
    const item: UnifiedTimelineItem = {
      key: 'ai-1', origin: 'ai', start_time: 150, end_time: 200, game_id: 3,
      game_name: '游戏甲', game_color: '#abcdef', adopted: true, is_unconfirmed: false, note: '模型判断依据',
    }
    expect(buildCommentTimeline(timeline, video, [item])).toBe('【本场直播指路时间轴 · 适配录播(录播组)】\n01:10 游戏甲')
    expect(buildCommentTimeline(timeline, video, [{ ...item, start_time: 10 }])).toBe('')
  })

  it('composes multi-official timelines with shifted sheet indices, cross-video gaps, and sorted global frames', () => {
    const v1 = makeVideo({ bvid: 'BV1A', aid: 101, title: '19点场', offset_sec: 100, duration: 1000, title_games: ['杀戮尖塔'] })
    const v2 = makeVideo({ bvid: 'BV1B', aid: 102, title: '21点场', offset_sec: 1500, duration: 1200, title_games: ['蔚蓝', '杀戮尖塔'] })

    const p1: TimelineShotsPayload = {
      bvid: 'BV1A',
      session_id: 100,
      source_type: 'official',
      owner_name: '官方',
      offset_sec: 100,
      total_duration: 1000,
      parts: [makePart({ bvid: 'BV1A', page: 1, cid: 1, start_offset: 0, duration: 1000 })],
      sheets: ['https://sheet/a0.jpg', 'https://sheet/a1.jpg'],
      total_frames: 2,
      frames: [
        makeFrame({ video_ts: 100, stream_ts: 200, sheet_index: 0, cid: 1 }),
        makeFrame({ video_ts: 900, stream_ts: 1000, sheet_index: 1, cid: 1 }),
      ],
    }
    const p2: TimelineShotsPayload = {
      bvid: 'BV1B',
      session_id: 100,
      source_type: 'official',
      owner_name: '官方',
      offset_sec: 1500,
      total_duration: 1200,
      parts: [makePart({ bvid: 'BV1B', page: 1, cid: 2, start_offset: 0, duration: 1200 })],
      sheets: ['https://sheet/b0.jpg'],
      total_frames: 1,
      frames: [makeFrame({ video_ts: 50, stream_ts: 1550, sheet_index: 0, cid: 2 })],
    }

    const payloads = new Map<string, TimelineShotsPayload>([
      ['BV1A', p1],
      ['BV1B', p2],
    ])
    const labels = buildOfficialSlotLabels([v1, v2])

    // Single source returns null
    expect(composeMultiOfficialTimeline(v1, [v1], payloads, labels)).toBeNull()

    const merged = composeMultiOfficialTimeline(v1, [v1, v2], payloads, labels)
    expect(merged).not.toBeNull()
    expect(merged!.offset_sec).toBe(100)
    expect(merged!.total_duration).toBe(2600) // (1500 + 1200) - 100
    expect(merged!.sheets).toEqual(['https://sheet/a0.jpg', 'https://sheet/a1.jpg', 'https://sheet/b0.jpg'])
    expect(merged!.title_games).toEqual(['杀戮尖塔', '蔚蓝'])
    expect(merged!.parts).toHaveLength(2)
    expect(merged!.parts[0].start_offset).toBe(0)
    expect(merged!.parts[1].start_offset).toBe(1400) // 1500 - 100
    expect(merged!.parts[1].gap_before_sec).toBe(400) // 1500 - (100 + 1000)
    expect(merged!.frames.map((f) => f.global_index)).toEqual([0, 1, 2])
    expect(merged!.frames[2].sheet_index).toBe(2)
    expect(merged!.frames[2].stream_ts).toBe(1550)
    expect(merged!.frames[2].video_ts).toBe(1450)
    expect(merged!.merged_sources).toHaveLength(2)
  })
})
