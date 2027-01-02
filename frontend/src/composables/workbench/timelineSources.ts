import {
  api, type PartVideoshotCacheItem, type TimelineShotsPayload, type VideoItem, type VideoMetaInput,
} from '../../api/client'
import {
  fetchLocalTimelineShotsForExistingVideo, isBiliBridgeAvailable, waitForBiliBridge,
  type LocalVideoWorkbenchBundle, type VideoshotFetchDiagnostics,
} from '../../lib/biliBridge'
import { composeMultiOfficialTimeline } from './timelineComposer'

interface SourceOptions {
  current: () => boolean
  force?: boolean
  primary?: boolean
  loadLocalVideo?: (bvid: string) => Promise<LocalVideoWorkbenchBundle | null>
}

interface SourceResult {
  timeline: TimelineShotsPayload | null
  diagnostics?: VideoshotFetchDiagnostics
  videoMeta?: VideoMetaInput
}

function applySourceOffset(timeline: TimelineShotsPayload, video: VideoItem): TimelineShotsPayload {
  const offset = video.offset_sec || 0
  const frames = timeline.frames ?? []
  return {
    ...timeline,
    offset_sec: offset,
    parts: timeline.parts ?? [],
    sheets: timeline.sheets ?? [],
    frames: timeline.offset_sec === offset
      ? frames
      : frames.map(frame => ({ ...frame, stream_ts: frame.video_ts + offset })),
  }
}

async function cacheShots(bvid: string, shots?: PartVideoshotCacheItem[]) {
  if (!shots?.length) return
  try {
    await api.cacheVideoShots(bvid, shots)
    await api.invalidateTimelineCache(bvid)
  } catch {
    // 缓存回写失败不影响本地已取得的分 P。
  }
}

// 工作台主源和对齐参照源都先读站内缓存，已知分 P 时直接补帧，无需再取视频详情。
export async function loadSourceTimeline(
  video: VideoItem, { current, force = false, primary, loadLocalVideo }: SourceOptions
): Promise<SourceResult> {
  const payload = await api.getVideoTimelineShots(video.bvid, { force }).catch(() => null)
  if (!current()) return { timeline: null }
  const timeline = payload ? applySourceOffset(payload, video) : null
  if (timeline?.frames.length) return { timeline }
  const hasBridge = isBiliBridgeAvailable() || (primary && await waitForBiliBridge(1200))
  if (!hasBridge || !current()) return { timeline }

  try {
    if (timeline?.parts.length) {
      // 重试时保留分 P 缓存，只补缺失的部分。
      const local = await fetchLocalTimelineShotsForExistingVideo(timeline)
      if (!current()) return { timeline: null }
      void cacheShots(video.bvid, local.rawPartShots)
      return { timeline: local.timeline, diagnostics: local.diagnostics }
    }
    const bundle = await loadLocalVideo?.(video.bvid)
    if (!bundle || !current()) return { timeline }
    void cacheShots(video.bvid, bundle.rawPartShots)
    return {
      timeline: {
        ...applySourceOffset(bundle.timeline, video),
        session_id: video.session_id,
        source_type: video.source_type,
      },
      diagnostics: bundle.diagnostics,
      videoMeta: bundle.videoMeta,
    }
  } catch (error) {
    const lastError = error instanceof Error ? error.message : String(error || '油猴直连 B 站失败')
    return {
      timeline,
      diagnostics: {
        totalParts: timeline?.parts.length || 0, okParts: 0, failedParts: timeline?.parts.length || 1,
        rateLimited412: /\b412\b/.test(lastError), lastError,
      },
    }
  }
}

export async function loadWorkbenchTimelines(
  video: VideoItem, officials: VideoItem[], labels: Map<string, string>, options: SourceOptions
) {
  const merge = video.source_type === 'official' && officials.length > 1
  const sources = merge ? officials : [video]
  const results = await Promise.all(sources.map(async source => {
    const result = await loadSourceTimeline(source, { ...options, primary: source.bvid === video.bvid })
    return { bvid: source.bvid, ...result }
  }))
  if (!options.current()) return null
  const primary = results.find(result => result.bvid === video.bvid)
  const timelines = new Map<string, TimelineShotsPayload>()
  for (const result of results) {
    if (result.timeline) timelines.set(result.bvid, result.timeline)
  }
  return {
    single: primary?.timeline ?? null,
    merged: merge ? composeMultiOfficialTimeline(video, officials, timelines, labels) : null,
    diagnostics: primary?.diagnostics ?? null,
    videoMeta: primary?.videoMeta ?? null,
  }
}
