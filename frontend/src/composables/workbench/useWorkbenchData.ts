import { computed, onMounted, onScopeDispose, ref, watch, type Ref } from 'vue'
import {
  api, type PublicFeedbackItem, type SegmentItem, type StreamSession,
  type TimelineShotsPayload, type VideoItem, type VideoMetaInput,
} from '../../api/client'
import {
  fetchLocalVideoWorkbench, isBiliBridgeAvailable, waitForBiliBridge, type VideoshotFetchDiagnostics,
} from '../../lib/biliBridge'
import { localFeedStore } from '../../lib/localFeedStore'
import { useSiteStore } from '../../stores/appStore'
import { buildOfficialSlotLabels, mapStreamTsToTimelineVideo } from './timelineComposer'
import { loadWorkbenchTimelines } from './timelineSources'

type Current = () => boolean
export interface SubmissionRange {
  session_id?: number
  bvid: string
  start_time: number
  end_time: number
}

interface Options {
  bvid: Readonly<Ref<string>>
  onReset: () => void
  onReady: (current: Current) => Promise<void>
  loadDrafts: () => Promise<void>
}

export function useWorkbenchData({ bvid, onReset, onReady, loadDrafts }: Options) {
  const { siteInfo, ensureSiteInfo } = useSiteStore()
  const video = ref<VideoItem | null>(null)
  const session = ref<StreamSession | null>(null)
  const segments = ref<SegmentItem[]>([])
  const sessionFeedbacks = ref<PublicFeedbackItem[]>([])
  const myPubUserId = ref('')
  const loadingTimeline = ref(false)
  const loadError = ref('')
  const localVideoMeta = ref<VideoMetaInput | null>(null)
  const bridgeAvailableNow = ref(isBiliBridgeAvailable())
  const shotFetchDiagnostics = ref<VideoshotFetchDiagnostics | null>(null)

  // 对齐始终使用当前 BV 的单源时间轴，打标和导出才跟随显示模式切换。
  const singleVideoTimeline = ref<TimelineShotsPayload | null>(null)
  const compositeOfficialTimeline = ref<TimelineShotsPayload | null>(null)
  const singleOfficialOnly = ref(false)
  const officialVideos = computed(() => (session.value?.videos || []).filter(v => v.source_type === 'official'))
  const officialSlotLabels = computed(() => buildOfficialSlotLabels(officialVideos.value))
  const timeline = computed(() => singleOfficialOnly.value
    ? singleVideoTimeline.value
    : compositeOfficialTimeline.value ?? singleVideoTimeline.value)
  const isCompositeOfficial = computed(() => (timeline.value?.merged_sources?.length ?? 0) > 1)
  const canToggleMerged = computed(() => !!singleVideoTimeline.value && !!compositeOfficialTimeline.value)
  const sessionTitleGameHints = computed(() => {
    const names = new Set(timeline.value?.title_games)
    for (const source of session.value?.videos ?? []) {
      for (const name of source.title_games ?? []) names.add(name)
    }
    return [...names]
  })

  let disposed = false
  let loadVersion = 0
  let segmentVersion = 0
  let pendingBridgeReload = false

  // 切换视频、同一视频重试和离开页面都会使旧请求失效。
  function workspaceGuard(): Current {
    const version = loadVersion
    const target = bvid.value
    return () => !disposed && version === loadVersion && bvid.value === target
  }

  // 打标与求帮认提交场次时间，但来源 BV 取起点实际命中的官方回放。
  function getSubmissionRange(start: number, end: number): SubmissionRange | null {
    if (!session.value || !video.value || loadingTimeline.value) return null
    const source = mapStreamTsToTimelineVideo(timeline.value, video.value, isCompositeOfficial.value, start)
    return {
      session_id: session.value.id > 0 ? session.value.id : undefined,
      bvid: (source.inRange && source.bvid) || video.value.bvid,
      start_time: start,
      end_time: end,
    }
  }

  function reset() {
    loadVersion++
    segmentVersion++
    pendingBridgeReload = false
    video.value = null
    session.value = null
    segments.value = []
    sessionFeedbacks.value = []
    myPubUserId.value = ''
    singleVideoTimeline.value = null
    compositeOfficialTimeline.value = null
    singleOfficialOnly.value = false
    localVideoMeta.value = null
    shotFetchDiagnostics.value = null
    bridgeAvailableNow.value = isBiliBridgeAvailable()
    loadingTimeline.value = true
    loadError.value = ''
    onReset()
  }

  async function loadSegments(current: Current) {
    const active = session.value
    const target = video.value
    if (!active || !target) return
    const version = ++segmentVersion
    const latest = () => current() && version === segmentVersion
    let result
    try {
      result = active.id > 0
        ? await api.getSessionSegments(active.id, true)
        : await api.getSegmentsByBVID(target.bvid)
    } catch (error) {
      if (latest()) throw error
      return
    }
    if (!latest()) return
    segments.value = result.segments || []
    sessionFeedbacks.value = result.feedbacks || []
    if ('my_pub_user_id' in result && result.my_pub_user_id) myPubUserId.value = result.my_pub_user_id
    if ('session_id' in result && result.session_id) {
      active.id = result.session_id
      target.session_id = result.session_id
    }
  }

  // 片段已经写入，单独返回刷新结果，避免把刷新失败当作提交失败。
  async function reloadSegments(): Promise<boolean> {
    if (disposed || !session.value) return false
    localFeedStore.markDirty()
    try {
      await loadSegments(workspaceGuard())
      return true
    } catch {
      return false
    }
  }

  async function loadLocalVideo(target: string, force: boolean, current: Current) {
    const info = siteInfo.value ?? await ensureSiteInfo()
    if (!current()) return null
    return fetchLocalVideoWorkbench(target, info, { force })
  }

  async function loadViaBridge(target: string, force: boolean, current: Current, error: unknown) {
    const available = isBiliBridgeAvailable() || await waitForBiliBridge(1200)
    if (!current()) return
    if (!available) {
      const reason = error instanceof Error ? error.message : '该视频尚未被收录'
      throw new Error(`${reason}。请安装「油猴伴侣脚本」后在本地直接拉取任意 B站回放并参与打标。`)
    }
    const bundle = await loadLocalVideo(target, force, current)
    if (!bundle || !current()) return
    video.value = bundle.video
    session.value = bundle.session
    segments.value = []
    sessionFeedbacks.value = []
    myPubUserId.value = ''
    singleVideoTimeline.value = bundle.timeline
    localVideoMeta.value = bundle.videoMeta
    shotFetchDiagnostics.value = bundle.diagnostics ?? null
    // 未入库的视频也可能已有观众提交，查不到记录时仍能使用本地画面。
    await loadSegments(current).catch(() => {})
    if (current() && session.value.id > 0) await loadDrafts()
  }

  async function loadData(target: string, force: boolean, current: Current) {
    let fromServer = true
    const currentServer = () => fromServer && current()
    let sources
    try {
      const data = await api.getVideoWithSession(target, { force })
      if (!current()) return
      video.value = data.video
      session.value = data.session
      const [timelines] = await Promise.all([
        loadWorkbenchTimelines(data.video, officialVideos.value, officialSlotLabels.value, {
          force, current: currentServer, loadLocalVideo: id => loadLocalVideo(id, force, currentServer),
        }),
        loadSegments(currentServer),
        data.session.id > 0 ? loadDrafts() : undefined,
      ])
      sources = timelines
    } catch (error) {
      // 转到本地数据后，忽略并行请求里迟到的服务端响应。
      fromServer = false
      if (current()) await loadViaBridge(target, force, current, error)
      return
    }
    if (!sources || !current()) return
    if (!sources.single && !sources.merged) {
      throw new Error(sources.diagnostics?.lastError || '无法加载该视频的雪碧图时间轴（请安装并启用油猴助手后本地直连拉取）')
    }
    singleVideoTimeline.value = sources.single
    compositeOfficialTimeline.value = sources.merged
    shotFetchDiagnostics.value = sources.diagnostics
    localVideoMeta.value = sources.videoMeta
  }

  async function loadWorkspace(force = false): Promise<void> {
    if (disposed || !bvid.value) return
    reset()
    const current = workspaceGuard()
    try {
      await loadData(bvid.value, force, current)
    } catch (error) {
      if (!current()) return
      loadError.value = error instanceof Error ? error.message : '加载场次时间轴失败'
    }
    if (!current()) return
    loadingTimeline.value = false
    bridgeAvailableNow.value = isBiliBridgeAvailable()
    // 等待脚本期间可能已经成功补拉，避免同一 ready 事件触发第二次整场加载。
    if (pendingBridgeReload && bridgeAvailableNow.value && !timeline.value?.frames.length &&
      !shotFetchDiagnostics.value && !localVideoMeta.value) {
      return loadWorkspace()
    }
    await onReady(current)
  }

  function handleBridgeReady() {
    bridgeAvailableNow.value = isBiliBridgeAvailable()
    if (!bridgeAvailableNow.value || timeline.value?.frames.length) return
    if (loadingTimeline.value) pendingBridgeReload = true
    else void loadWorkspace()
  }

  onMounted(() => {
    window.addEventListener('biliup:bridge-ready', handleBridgeReady)
    void loadWorkspace()
  })
  watch(bvid, () => { void loadWorkspace() })
  onScopeDispose(() => {
    disposed = true
    window.removeEventListener('biliup:bridge-ready', handleBridgeReady)
  })

  return {
    video, session, segments, sessionFeedbacks, myPubUserId, timeline, alignTimeline: singleVideoTimeline,
    officialVideos, officialSlotLabels, isCompositeOfficial, singleOfficialOnly, canToggleMerged, sessionTitleGameHints,
    loadingTimeline, loadError, shotFetchDiagnostics, bridgeAvailableNow, localVideoMeta,
    loadWorkspace, reloadSegments, workspaceGuard, getSubmissionRange,
  }
}
