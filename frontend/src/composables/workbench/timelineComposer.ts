import type {
  AIDraftSegment,
  MergedTimelineSourceInfo,
  TimelineShotsPayload,
  UnifiedTimelineFrame,
  VideoItem,
  VideoPart,
} from '../../api/client'
import { formatTimestamp } from '../../utils/format'
import type { MappedVideoPosition } from './types'

export function buildOfficialSlotLabels(officialList: VideoItem[]): Map<string, string> {
  const baseLabels = officialList.map((sv, idx) => {
    const m = (sv.title || '').match(/(\d{1,2})点场/)
    return m ? `${m[1]}点场` : `第${idx + 1}段`
  })
  const counts = new Map<string, number>()
  for (const l of baseLabels) counts.set(l, (counts.get(l) || 0) + 1)
  const seen = new Map<string, number>()
  const circled = ['①', '②', '③', '④', '⑤', '⑥', '⑦', '⑧', '⑨']
  const out = new Map<string, string>()
  officialList.forEach((sv, idx) => {
    const base = baseLabels[idx]
    if ((counts.get(base) || 0) > 1) {
      const n = (seen.get(base) || 0) + 1
      seen.set(base, n)
      out.set(sv.bvid, `${base}${circled[n - 1] || `#${n}`}`)
    } else {
      out.set(sv.bvid, base)
    }
  })
  return out
}

export function shortSlotLabel(label?: string): string {
  if (!label) return ''
  return label.replace('点场', '点')
}

export function feedbackCategoryLabel(cat: string): string {
  switch (cat) {
    case 'too_early':
      return '标早了'
    case 'too_late':
      return '标晚了'
    case 'wrong_end':
      return '结束不准'
    case 'wrong_game':
      return '游戏认错了'
    case 'source_issue':
      return '跳转/片源有误'
    case 'wrong_time':
      return '起止时间不准'
    case 'split_session':
      return '断播/场次需合并'
    default:
      return '观众反馈'
  }
}

export function isDraftUnconfirmed(d: AIDraftSegment): boolean {
  if (d.matched_game_id && d.matched_game_id > 0) return false
  if (d.match_source === 'unconfirmed') return true
  const nm = (d.suggested_name || d.game_name || '').toLowerCase()
  return nm.includes('待确认') || nm.startsWith('未知游戏') || nm.startsWith('未知片段')
}

export function confidenceBadgeClass(conf: number): string {
  if (conf >= 80) return 'bg-emerald-500/15 border-emerald-500/40 text-emerald-300'
  if (conf >= 60) return 'bg-amber-500/15 border-amber-500/40 text-amber-300'
  return 'bg-rose-500/15 border-rose-500/40 text-rose-300'
}

export function segOverlapRatio(s1: number, e1: number, s2: number, e2: number): number {
  const start = Math.max(s1, s2)
  const end = Math.min(e1, e2)
  if (end <= start) return 0
  const minLen = Math.min(e1 - s1, e2 - s2)
  return minLen <= 0 ? 1 : (end - start) / minLen
}

// 二分查找最接近某场次秒数 (stream_ts) 的雪碧帧索引 —— O(log N) 丝滑零卡顿
export function findNearestFrameIndex(frames: UnifiedTimelineFrame[], targetStreamTs: number): number {
  if (frames.length === 0) return 0
  let lo = 0
  let hi = frames.length - 1
  while (lo < hi) {
    const mid = (lo + hi) >> 1
    if (frames[mid].stream_ts < targetStreamTs) {
      lo = mid + 1
    } else {
      hi = mid
    }
  }
  if (
    lo > 0 &&
    Math.abs(frames[lo - 1].stream_ts - targetStreamTs) < Math.abs(frames[lo].stream_ts - targetStreamTs)
  ) {
    return lo - 1
  }
  return lo
}

// 将场次时间 (T_stream) 反向映射为当前视频（或串联模式下精确命中的那段官方 BV）的「P几 + 分P内秒数」
export function mapStreamTsToTimelineVideo(
  tl: TimelineShotsPayload | null,
  video: VideoItem | null,
  isCompositeOfficial: boolean,
  streamTs: number
): MappedVideoPosition {
  const fallbackBvid = video?.bvid || ''
  const fallbackAid = video?.aid
  if (!tl || !tl.parts.length) {
    return { bvid: fallbackBvid, aid: fallbackAid, page: 1, cid: 0, localSec: 0, inRange: false }
  }
  const videoTs = streamTs - tl.offset_sec
  if (videoTs < -2 || videoTs > tl.total_duration + 2) {
    return { bvid: fallbackBvid, aid: fallbackAid, page: 1, cid: tl.parts[0].cid, localSec: 0, inRange: false }
  }

  for (let i = 0; i < tl.parts.length; i++) {
    const p = tl.parts[i]
    if (videoTs >= p.start_offset - 2 && videoTs <= p.start_offset + p.duration + 2) {
      const localSec = Math.max(0, Math.min(Math.max(0, p.duration - 1), Math.floor(videoTs - p.start_offset)))
      return {
        bvid: p.source_bvid || fallbackBvid,
        aid: p.source_aid ?? fallbackAid,
        sourceLabel: p.source_label,
        page: p.page,
        cid: p.cid,
        localSec,
        inRange: true,
      }
    }
  }

  const clamped = Math.max(0, Math.min(tl.total_duration, videoTs))
  for (let i = 0; i < tl.parts.length; i++) {
    const p = tl.parts[i]
    if (clamped < p.start_offset + p.duration || i === tl.parts.length - 1) {
      const gapAhead = p.start_offset - clamped
      if (isCompositeOfficial && gapAhead > 120) {
        return { bvid: fallbackBvid, aid: fallbackAid, page: p.page, cid: p.cid, localSec: 0, inRange: false }
      }
      return {
        bvid: p.source_bvid || fallbackBvid,
        aid: p.source_aid ?? fallbackAid,
        sourceLabel: p.source_label,
        page: p.page,
        cid: p.cid,
        localSec: Math.max(0, Math.floor(clamped - p.start_offset)),
        inRange: true,
      }
    }
  }
  return { bvid: fallbackBvid, aid: fallbackAid, page: 1, cid: tl.parts[0].cid, localSec: 0, inRange: false }
}

// 将同场次多段接续官方回放无缝串联为一条贯通总时间轴
export function composeMultiOfficialTimeline(
  primaryVideo: VideoItem,
  officialList: VideoItem[],
  payloadByBvid: Map<string, TimelineShotsPayload>,
  labels: Map<string, string>
): TimelineShotsPayload | null {
  const entries = officialList
    .map((ov) => ({ video: ov, payload: payloadByBvid.get(ov.bvid) || null }))
    .filter((item) => item.payload !== null || (item.video.parts && item.video.parts.length > 0))
  if (entries.length < 2) return null

  let minOffset = Infinity
  let maxEnd = -Infinity
  for (const { video: ov, payload } of entries) {
    const off = ov.offset_sec || 0
    const dur = Math.max(ov.duration || 0, payload?.total_duration || 0)
    if (off < minOffset) minOffset = off
    if (off + dur > maxEnd) maxEnd = off + dur
  }
  if (!Number.isFinite(minOffset)) minOffset = 0
  if (!Number.isFinite(maxEnd) || maxEnd <= minOffset) maxEnd = minOffset + 1

  const allSheets: string[] = []
  const mergedParts: VideoPart[] = []
  const mergedFrames: UnifiedTimelineFrame[] = []
  const mergedSources: MergedTimelineSourceInfo[] = []
  const titleGamesSet = new Set<string>()
  let prevPartEndAbs: number | null = null

  for (const { video: ov, payload } of entries) {
    const off = ov.offset_sec || 0
    const slotLabel = labels.get(ov.bvid) || ov.bvid.slice(-4)
    for (const g of payload?.title_games || ov.title_games || []) {
      titleGamesSet.add(g)
    }

    const srcParts = (payload?.parts && payload.parts.length > 0 ? payload.parts : ov.parts || []).slice()
    srcParts.sort((a, b) => a.page - b.page)
    for (let pi = 0; pi < srcParts.length; pi++) {
      const p = srcParts[pi]
      const absStart = off + (p.start_offset || 0)
      const relStart = absStart - minOffset
      let gapBefore = p.gap_before_sec || 0
      if (pi === 0 && prevPartEndAbs !== null) {
        const crossGap = absStart - prevPartEndAbs
        if (crossGap >= 120) {
          gapBefore = Math.round(crossGap)
        }
      }
      mergedParts.push({
        ...p,
        start_offset: relStart,
        gap_before_sec: gapBefore,
        source_bvid: ov.bvid,
        source_aid: ov.aid,
        source_label: slotLabel,
      })
      const partEndAbs = absStart + (p.duration || 0)
      if (prevPartEndAbs === null || partEndAbs > prevPartEndAbs) {
        prevPartEndAbs = partEndAbs
      }
    }

    let framesCount = 0
    if (payload && payload.frames && payload.frames.length > 0) {
      const sheetBase = allSheets.length
      for (const sh of payload.sheets || []) {
        allSheets.push(sh)
      }
      for (const f of payload.frames) {
        const streamTs = f.video_ts + off
        mergedFrames.push({
          ...f,
          stream_ts: streamTs,
          video_ts: streamTs - minOffset,
          sheet_index: sheetBase + f.sheet_index,
          bvid: ov.bvid,
          aid: ov.aid,
          source_label: slotLabel,
        })
        framesCount++
      }
    }

    mergedSources.push({
      bvid: ov.bvid,
      aid: ov.aid,
      label: slotLabel,
      title: ov.title,
      offset_sec: off,
      duration: Math.max(ov.duration || 0, payload?.total_duration || 0),
      parts_count: srcParts.length,
      frames_count: framesCount,
    })
  }

  mergedFrames.sort((a, b) => a.stream_ts - b.stream_ts)
  for (let i = 0; i < mergedFrames.length; i++) {
    mergedFrames[i].global_index = i
  }

  return {
    bvid: primaryVideo.bvid,
    session_id: primaryVideo.session_id,
    source_type: 'official',
    variant: 'official',
    title_games: Array.from(titleGamesSet),
    owner_name: primaryVideo.owner_name,
    offset_sec: minOffset,
    total_duration: Math.max(1, Math.round(maxEnd - minOffset)),
    parts: mergedParts,
    sheets: allSheets,
    total_frames: mergedFrames.length,
    frames: mergedFrames,
    merged_sources: mergedSources,
  }
}

function toSameOriginSheetUrl(raw: string): string {
  const s = (raw || '').trim()
  if (!s) return ''
  if (s.startsWith('/') || s.startsWith('data:')) return s
  const normalized = s.startsWith('//') ? `https:${s}` : s
  return `/api/v1/proxy/image?url=${encodeURIComponent(normalized)}`
}

function loadImgElement(src: string): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const img = new Image()
    img.crossOrigin = 'anonymous'
    img.onload = () => resolve(img)
    img.onerror = () => reject(new Error('load failed'))
    img.src = src
  })
}

export async function captureRangeThumbDataURL(
  tl: TimelineShotsPayload | null,
  startSec: number,
  endSec: number
): Promise<string> {
  if (!tl || !tl.frames.length || !tl.sheets.length || endSec <= startSec) return ''
  const dur = endSec - startSec
  const sampleFracs = [0.15, 0.38, 0.62, 0.85]
  const pickedFrames: UnifiedTimelineFrame[] = sampleFracs.map((f) => {
    const ts = startSec + dur * f
    const idx = findNearestFrameIndex(tl.frames, ts)
    return tl.frames[idx]
  })

  const sheetCache = new Map<number, HTMLImageElement | null>()

  const uniqueSheetIndices = Array.from(new Set(pickedFrames.map((fr) => fr.sheet_index)))
  await Promise.all(
    uniqueSheetIndices.map(async (si) => {
      const rawUrl = tl.sheets[si]
      if (!rawUrl) {
        sheetCache.set(si, null)
        return
      }
      try {
        const img = await loadImgElement(toSameOriginSheetUrl(rawUrl))
        sheetCache.set(si, img)
      } catch {
        sheetCache.set(si, null)
      }
    })
  )

  const canvas = document.createElement('canvas')
  canvas.width = 640
  canvas.height = 360
  const ctx = canvas.getContext('2d')
  if (!ctx) return ''
  ctx.fillStyle = '#0f172a'
  ctx.fillRect(0, 0, 640, 360)

  let drawn = 0
  const coords = [
    [0, 0],
    [320, 0],
    [0, 180],
    [320, 180],
  ]
  for (let i = 0; i < 4; i++) {
    const fr = pickedFrames[i]
    const img = sheetCache.get(fr.sheet_index)
    const [dx, dy] = coords[i]
    if (img && img.naturalWidth > 0 && img.naturalHeight > 0) {
      const xLen = Math.max(1, fr.img_x_len || 10)
      const yLen = Math.max(1, fr.img_y_len || 10)
      const col = fr.width > 0 ? Math.round(fr.offset_x / fr.width) : 0
      const row = fr.height > 0 ? Math.round(fr.offset_y / fr.height) : 0
      const cellW = img.naturalWidth / xLen
      const cellH = img.naturalHeight / yLen
      ctx.drawImage(img, col * cellW, row * cellH, cellW, cellH, dx, dy, 320, 180)
      drawn++
    }
    ctx.fillStyle = 'rgba(2, 6, 23, 0.78)'
    ctx.fillRect(dx + 6, dy + 154, 72, 20)
    ctx.fillStyle = '#e2e8f0'
    ctx.font = 'bold 12px ui-monospace, monospace'
    ctx.fillText(formatTimestamp(fr.stream_ts), dx + 12, dy + 168)
  }
  if (drawn === 0) return ''
  try {
    return canvas.toDataURL('image/jpeg', 0.82)
  } catch {
    return ''
  }
}
