<script setup lang="ts">
import { activeModal } from '../composables/useModal'
import { useToast } from '../composables/useToast'
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ArrowUp, PanelRightOpen } from 'lucide-vue-next'
import { api, type AIDraftSegment, type UnifiedTimelineFrame } from '../api/client'
import { useGamePicker } from '../composables/games/useGamePicker'
import { useWorkbenchPanels } from '../composables/workbench/useWorkbenchPanels'
import { useIdentityStore, useSiteStore } from '../stores/appStore'
import { formatTimestamp } from '../utils/format'
import { useWorkbenchData } from '../composables/workbench/useWorkbenchData'
import { useWorkbenchSessions } from '../composables/workbench/useWorkbenchSessions'
import { useWorkbenchSubmissions } from '../composables/workbench/useWorkbenchSubmissions'
import { useWorkbenchIdentify } from '../composables/workbench/useWorkbenchIdentify'
import { useWorkbenchMarks } from '../composables/workbench/useWorkbenchMarks'
import { useWorkbenchFeedback } from '../composables/workbench/useWorkbenchFeedback'
import { useWorkbenchTimeline } from '../composables/workbench/useWorkbenchTimeline'
import { buildCommentTimeline } from '../composables/workbench/commentTimeline'
import { buildTimelineItems } from '../composables/workbench/timelineItems'
import { useWorkbenchAI } from '../composables/workbench/useWorkbenchAI'
import WorkbenchSampleInterval from '../components/workbench/WorkbenchSampleInterval.vue'
import WorkbenchFocusControls from '../components/workbench/WorkbenchFocusControls.vue'
import WorkbenchToolbar from '../components/workbench/WorkbenchToolbar.vue'
import WorkbenchMarkBar from '../components/workbench/WorkbenchMarkBar.vue'
import WorkbenchPreviewPlayer from '../components/workbench/WorkbenchPreviewPlayer.vue'
import WorkbenchSpriteStatus from '../components/workbench/WorkbenchSpriteStatus.vue'
import WorkbenchSpriteGrid from '../components/workbench/WorkbenchSpriteGrid.vue'
import WorkbenchTimelineTrack from '../components/workbench/WorkbenchTimelineTrack.vue'
import { useWorkbenchLayout } from '../composables/workbench/useWorkbenchLayout'
import { isDraftUnconfirmed } from '../composables/workbench/timelineComposer'
import type { UnifiedTimelineItem } from '../composables/workbench/types'
import GamePickerModal from '../components/GamePickerModal.vue'
import WorkbenchTimelineSidebar from '../components/workbench/WorkbenchTimelineSidebar.vue'
import WorkbenchFinePopover from '../components/workbench/WorkbenchFinePopover.vue'
import WorkbenchFeedbackModal from '../components/workbench/WorkbenchFeedbackModal.vue'
import WorkbenchHelpIdentifyModal from '../components/workbench/WorkbenchHelpIdentifyModal.vue'

const route = useRoute()
const router = useRouter()
const bvid = computed(() => String(route.params.bvid || ''))

const { siteInfo } = useSiteStore()
const { isAdmin: authenticatedAdmin } = useIdentityStore()
const isAdminMode = computed(() => Boolean(siteInfo.value?.admin_enabled && authenticatedAdmin.value))
const canServerSync = computed(() => isAdminMode.value && !siteInfo.value?.pure_data_mode)

const { message: toastMsg, show: showToast, clear: clearToast } = useToast(3200)
const data = useWorkbenchData({
  bvid, onReset: resetWorkspaceUI,
  onReady: current => restoreWorkspaceFocus(route.query, feedback, current),
  loadDrafts: () => fetchSessionAIDrafts(),
})
const {
  video, session, segments, sessionFeedbacks, myPubUserId, timeline, alignTimeline,
  officialVideos, officialSlotLabels, isCompositeOfficial, singleOfficialOnly, canToggleMerged,
  loadingTimeline, loadError, shotFetchDiagnostics, bridgeAvailableNow, sessionTitleGameHints,
  loadWorkspace, reloadSegments, workspaceGuard,
} = data

const sessionNav = useWorkbenchSessions({ session, canServerSync, showToast })
const { refreshAllSessions } = sessionNav
const showAllVersions = ref(false)
const panels = useWorkbenchPanels()

function navigateToVideo(bvid: string) {
  void router.push(`/workbench/${bvid}`)
}

// ========== 工作台用户自定义布局设置（持久化至 localStorage） ==========
const {
  layoutPrefs,
  resetLayoutPrefs,
  isDenseSpriteGrid,
  spriteGridColsClass,
  spriteGridGapClass,
  sidebarWidthClass,
} = useWorkbenchLayout(() => showToast('已恢复默认布局设置', 'info'))

// ========== 核心交互 4：AI/视觉自动分段与人工切片统一并轨（右侧共享时间轴 + 三方联动） ==========
const {
  aiJob, startingAI, adoptingAI, pendingAIDrafts, highConfPendingDrafts,
  isAIRunning, fetchSessionAIDrafts, triggerAIAnalysis, adoptAIDrafts, dismissAIDraft, updateDraftGame,
} = useWorkbenchAI({
  session, video, showToast, refreshAllSessions, reloadSegments,
  onDismiss: (draftId) => {
    if (selectedItemKey.value === 'ai-' + draftId) clearFocusedItem()
  },
})

// 被共识折叠的重叠/备选人工记录数（始终可见统计，杜绝“提交了却看起来没效果”的困惑）
const hiddenCompetingCount = computed(() => segments.value.filter((s) => !s.adopted).length)

// 将人工切片与 AI/视觉分段合并为同类条目：同一时间段若已有生效人工切片（重叠 >= 50%），人类胜出、AI 自动降为备选版本
const unifiedItems = computed(() =>
  buildTimelineItems(segments.value, pendingAIDrafts.value, showAllVersions.value, myPubUserId.value)
)
// 在顶部总时间轴、雪碧图角标、本源指路轴上生效的唯一主轨（人工优先，空档由 AI 补齐）
const effectiveTimelineItems = computed<UnifiedTimelineItem[]>(() =>
  unifiedItems.value.filter((i) => i.adopted)
)

const marks = useWorkbenchMarks({ timeline, effectiveTimelineItems, showToast, clearToast })
const {
  markStart, markEnd, pickTarget, activeStreamTs, selectedGame, selectedGameQuickTags,
  segmentSubTag, segmentNote,
  setExplicitStart, setExplicitEnd, selectStreamTimestamp, clearDraftSelection,
  adjustTime, setStartFromBeginningOrLastSeg, setEndToStreamEnd,
} = marks

const { submitting, submitSegment, handleVote } = useWorkbenchSubmissions({
  data, marks, showAllVersions, showToast, openGamePicker, fetchSessionAIDrafts, refreshAllSessions,
})
const {
  helpForm, submittingHelpIdentify, openHelpIdentifyModal, openReturnSegmentModal, submitHelpIdentifyRequest,
} = useWorkbenchIdentify({ data, marks, showToast })

const {
  selectedItemKey, hoveredItemKey, lockedItem, focusedItem, viewport,
  timelineCollapsed, timelineGaps, streamAxisStart, streamAxisEnd, streamAxisSpan,
  toggleTimelineCollapsed, toggleSingleOfficialOnly, jumpToMergedSource, isMergedSourceActive, scrollToPart,
  selectTimelineItem, clearFocusedItem, loadItemToManualEditor, restoreWorkspaceFocus, resetTimeline,
} = useWorkbenchTimeline({ data, marks, unifiedItems, showToast })

const {
  sampleIntervalSec, quickMarkBarRef, spriteScrollRef, isSpritesScrolled, thumbGridRef,
  anchorFlashFrameIdx, viewportStreamTs, hoveredCardIdx, popoverStyle, focusOnlySelected,
  coarseFrames, visibleCoarseFrames, focusFrameBounds,
  scrollSpritesToTop, scrollToTimestampFrame, switchSampleInterval, toggleFocusOnlySelected,
  handleSpritePaneScroll, getFineNeighborhood, onCardMouseEnter,
  cancelClosePopover, scheduleClosePopover, closePopoverImmediately,
} = viewport

const feedback = useWorkbenchFeedback({
  session, video, bvid, isAdminMode, sessionFeedbacks, unifiedItems, lockedItem, showAllVersions, selectTimelineItem, showToast,
})
const {
  focusedFeedbackId, resolveFeedbackNote, resolvingFeedbackId, openSessionFeedbacks,
  feedbackBySegment, activeFeedbackContext, activeFeedbackTargetItem,
  focusFeedbackInWorkbench, resolveFeedbackInWorkbench, showFeedbackModal, submittingFeedback,
  feedbackForm, openFeedbackModal, submitFeedbackReport, resetFeedback,
} = feedback

const { picker, openPicker, closePicker, selectGame } = useGamePicker()

function openGamePicker() {
  openPicker(game => { selectedGame.value = game }, '')
}

function openPickerForDraft(draft: AIDraftSegment) {
  const query = isDraftUnconfirmed(draft) ? '' : draft.suggested_name || draft.game_name || ''
  openPicker(game => updateDraftGame(draft, game), query)
}

const previewFrame = ref<UnifiedTimelineFrame | null>(null)

function resetWorkspaceUI() {
  // 导入关联源后会切换到新视频并接着对齐，保留该面板。
  if (!panels.isOpen('align')) panels.close()
  clearDraftSelection()
  resetFeedback()
  helpForm.value = null
  closePicker()
  previewFrame.value = null
  submitting.value = false
  submittingHelpIdentify.value = false
  resetTimeline()
}

onMounted(() => {
  window.addEventListener('keydown', handleKeydown)
})

onUnmounted(() => {
  window.removeEventListener('keydown', handleKeydown)
  clearTimeout(copyTimer)
})

function handleKeydown(e: KeyboardEvent) {
  if (activeModal.value || e.isComposing) return
  if (e.key === 'Escape' && panels.close()) return
  const tag = (e.target as HTMLElement)?.tagName
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return
  if (e.key === 'i' || e.key === 'I') {
    setExplicitStart(activeStreamTs.value)
  } else if (e.key === 'o' || e.key === 'O') {
    setExplicitEnd(activeStreamTs.value)
  } else if (e.key === 'Escape') {
    if (markStart.value !== null || markEnd.value !== null) {
      clearDraftSelection()
    } else if (selectedItemKey.value) {
      clearFocusedItem()
    }
  }
}

function previewFrameInPlayer(f: UnifiedTimelineFrame) {
  previewFrame.value = f
  scrollSpritesToTop(true)
}

async function toggleVideoSourceType() {
  if (!video.value) return
  const current = workspaceGuard()
  try {
    await api.alignVideo(video.value.bvid, {
      offset_sec: video.value.offset_sec || 0,
      source_type: video.value.source_type === 'official' ? 'third_party' : 'official',
    })
    if (current()) await loadWorkspace(true)
  } catch (e: any) {
    if (current()) alert(e.message || '切换来源身份失败')
  }
}

const copiedTimeline = ref(false)
let copyTimer: number | undefined
watch(timeline, () => {
  clearTimeout(copyTimer)
  copiedTimeline.value = false
})

async function copyCurrentVideoCommentTimeline() {
  const current = workspaceGuard()
  const source = timeline.value
  if (!source || !video.value) return
  const text = buildCommentTimeline(source, video.value, effectiveTimelineItems.value)
  if (!text) {
    showToast('当前视频范围内没有可复制的切点', 'info')
    return
  }
  try {
    await navigator.clipboard.writeText(text)
    if (!current() || source !== timeline.value) return
    clearTimeout(copyTimer)
    copiedTimeline.value = true
    copyTimer = window.setTimeout(() => { copiedTimeline.value = false }, 1800)
  } catch {
    if (!current() || source !== timeline.value) return
    copiedTimeline.value = false
    showToast('复制指路轴失败，请检查浏览器的剪贴板权限', 'warn')
  }
}
</script>

<template>
  <div
    class="w-full max-w-[1640px] mx-auto flex flex-col xl:flex-1 xl:min-h-0 xl:overflow-hidden"
    :class="layoutPrefs.outerSpacing === 'compact' ? 'px-3 py-1.5 gap-1.5' : 'px-4 py-3 gap-2.5'"
  >
    <WorkbenchToolbar
      :panels="panels"
      :session-nav="sessionNav"
      :video="video"
      :session="session"
      :timeline="timeline"
      :align-timeline="alignTimeline"
      :official-slot-labels="officialSlotLabels"
      :official-count="officialVideos.length"
      :can-toggle-merged="canToggleMerged"
      :single-official-only="singleOfficialOnly"
      :layout-prefs="layoutPrefs"
      :timeline-collapsed="timelineCollapsed"
      :is-admin-mode="isAdminMode"
      :can-server-sync="canServerSync"
      :ai-job="aiJob"
      :starting-ai="startingAI"
      :ai-running="isAIRunning"
      @navigate="navigateToVideo"
      @toggle-merged="toggleSingleOfficialOnly"
      @trigger-ai="triggerAIAnalysis()"
      @feedback="openFeedbackModal()"
      @reset-layout="resetLayoutPrefs"
      @expand-timeline="toggleTimelineCollapsed"
      @toggle-source-type="toggleVideoSourceType"
      @reload="loadWorkspace"
    />

    <!-- 2. 固定·全分P贯通一体式总时间轴（人工与 AI/视觉分段统一并轨 + 断流空档标注 + 三方高亮联动） -->
    <div
      v-if="timeline"
      class="sticky top-14 xl:static shrink-0 z-30 rounded-2xl bg-slate-900/95 backdrop-blur-md border border-slate-700/80 shadow-xl select-none relative transition-all"
      :class="layoutPrefs.timelineDensity === 'normal' ? 'px-3.5 py-2' : 'px-3 py-1.5'"
    >
      <div
        class="flex items-center justify-between text-xs text-slate-400 gap-2 flex-nowrap"
        :class="timelineCollapsed ? '' : layoutPrefs.timelineDensity === 'normal' ? 'mb-1.5' : 'mb-1'"
      >
        <div class="flex items-center gap-2 min-w-0 flex-1 overflow-hidden">
          <span class="font-semibold text-slate-200 shrink-0 whitespace-nowrap">
            总时间轴 · {{ timeline.parts.length }}P
          </span>
          <!-- 多段官方回放串联胶囊导航：一目了然展示合并的全部官方场次，点击直达对应场次位置 -->
          <div
            v-if="isCompositeOfficial && timeline.merged_sources"
            class="hidden md:inline-flex items-center gap-1 min-w-0 overflow-hidden"
          >
            <button
              v-for="src in timeline.merged_sources"
              :key="src.bvid"
              @click="jumpToMergedSource(src)"
              class="px-1.5 py-0.5 rounded border text-[10px] font-mono transition cursor-pointer shrink-0 whitespace-nowrap"
              :class="
                isMergedSourceActive(src)
                  ? 'bg-emerald-500/25 border-emerald-400/70 text-emerald-100 font-semibold'
                  : 'bg-slate-950/80 border-slate-700/80 text-slate-300 hover:border-emerald-400/60 hover:text-emerald-200'
              "
              :title="`${src.title} (${src.bvid}) · 场次轴 ${formatTimestamp(src.offset_sec)} ~ ${formatTimestamp(src.offset_sec + src.duration)} · 共 ${src.parts_count}P，点击滚动定位`"
            >
              {{ src.label }}·{{ src.parts_count }}P
            </button>
          </div>
          <button
            v-else-if="canToggleMerged && singleOfficialOnly"
            @click="toggleSingleOfficialOnly"
            class="px-1.5 py-0.5 rounded bg-emerald-500/15 hover:bg-emerald-500/25 border border-emerald-500/40 text-[10px] font-medium text-emerald-200 cursor-pointer shrink-0 whitespace-nowrap"
            title="当前仅展示单个官方 BV，点击恢复显示合并后的全部官方场次"
          >
            恢复全官方串联 ({{ officialVideos.length }}场)
          </button>
          <span
            v-if="timelineGaps.length > 0"
            class="px-1.5 py-0.5 rounded bg-amber-500/15 border border-amber-500/35 text-[10px] font-medium text-amber-200 shrink-0 whitespace-nowrap"
            :title="timelineGaps.map((g) => `在 ${formatTimestamp(g.start)} 处断播约 ${g.minutes} 分钟`).join('；')"
          >
            含 {{ timelineGaps.length }} 处断播空档
          </span>
          <WorkbenchFocusControls
            v-if="layoutPrefs.markBarMode === 'single_row' && lockedItem"
            compact
            :item="lockedItem"
            :filtered="focusOnlySelected"
            @seek="scrollToTimestampFrame"
            @toggle="toggleFocusOnlySelected"
            @clear="clearFocusedItem"
          />
          <span
            v-else-if="focusedItem"
            class="inline-flex items-center gap-1.5 px-2 py-0.5 rounded-md text-[11px] font-medium text-white min-w-0 max-w-[180px] sm:max-w-[260px] lg:max-w-[340px]"
            :style="{ backgroundColor: `${focusedItem.game_color}cc` }"
            :title="`${focusedItem.game_name} (${formatTimestamp(focusedItem.start_time)}~${formatTimestamp(focusedItem.end_time)})`"
          >
            <span class="truncate min-w-0">{{ focusedItem.game_name }}</span>
            <span class="font-mono text-[10px] opacity-90 shrink-0 whitespace-nowrap">
              {{ formatTimestamp(focusedItem.start_time) }}~{{ formatTimestamp(focusedItem.end_time) }}
            </span>
          </span>
        </div>
        <div class="flex items-center gap-2 shrink-0">
          <WorkbenchSampleInterval
            v-if="layoutPrefs.markBarMode === 'single_row'"
            compact
            :seconds="sampleIntervalSec"
            @change="switchSampleInterval"
          />

          <span class="hidden 2xl:inline-flex items-center gap-2 text-[11px] text-slate-500">
            <span class="inline-flex items-center gap-1">
              <span class="w-2.5 h-2.5 rounded-xs bg-sky-500 inline-block" />人工
            </span>
            <span class="inline-flex items-center gap-1">
              <span
                class="w-2.5 h-2.5 rounded-xs inline-block border border-dashed border-violet-300/80"
                style="background: repeating-linear-gradient(-45deg, #7c3aed, #7c3aed 3px, rgba(124,58,237,0.45) 3px, rgba(124,58,237,0.45) 6px)"
              />视觉/AI
            </span>
          </span>
          <span class="hidden md:inline font-mono text-[11px]">
            {{ formatTimestamp(Math.max(0, streamAxisStart)) }} ~ {{ formatTimestamp(streamAxisEnd) }}
          </span>
          <button
            v-if="isSpritesScrolled"
            @click="scrollSpritesToTop(true)"
            class="px-2 py-0.5 rounded-md bg-sky-500/20 hover:bg-sky-500/30 border border-sky-500/40 text-[11px] font-medium text-sky-200 inline-flex items-center gap-0.5 cursor-pointer transition"
            title="回到缩略图顶部"
          >
            <ArrowUp class="w-3 h-3" />
            <span>顶部</span>
          </button>
          <button
            v-if="layoutPrefs.sidebarWidth === 'hidden'"
            @click="layoutPrefs.sidebarWidth = '22%'"
            class="px-2 py-0.5 rounded-md bg-slate-800/90 hover:bg-slate-700 border border-slate-700 text-[11px] text-sky-300 inline-flex items-center gap-1 cursor-pointer"
            title="重新展开右侧共享时间轴"
          >
            <PanelRightOpen class="w-3 h-3" />
            <span>共享轴</span>
          </button>
          <button
            @click="toggleTimelineCollapsed"
            class="px-2 py-0.5 rounded-md bg-slate-800/90 hover:bg-slate-700 border border-slate-700 text-[11px] text-slate-300 cursor-pointer"
          >
            {{ timelineCollapsed ? '展开轨道' : '收起' }}
          </button>
        </div>
      </div>

      <WorkbenchTimelineTrack
        v-if="!timelineCollapsed"
        :timeline="timeline"
        :density="layoutPrefs.timelineDensity"
        :stream-axis-start="streamAxisStart"
        :stream-axis-span="streamAxisSpan"
        :timeline-gaps="timelineGaps"
        :effective-timeline-items="effectiveTimelineItems"
        :focused-item="focusedItem"
        :mark-start="markStart"
        :mark-end="markEnd"
        :pick-target="pickTarget"
        :viewport-stream-ts="viewportStreamTs"
        @mark="selectStreamTimestamp"
        @cursor="(ts) => (activeStreamTs = ts)"
        @part="scrollToPart"
        @select="(item) => selectTimelineItem(item, { scrollSidebar: true })"
        @hover="(key) => (hoveredItemKey = key)"
      />
    </div>

    <!-- 3. 主工作区：桌面端锁定视口，左侧打标栏固定 + 雪碧图独立滚动，右侧共享时间轴动态宽列独立滚动 -->
    <div
      class="flex flex-col xl:flex-row items-stretch xl:flex-1 xl:min-h-0 xl:overflow-hidden"
      :class="layoutPrefs.outerSpacing === 'compact' ? 'gap-2.5' : 'gap-4'"
    >
      <div
        class="flex-1 min-w-0 flex flex-col xl:min-h-0 xl:overflow-hidden [overflow-anchor:none]"
        :class="layoutPrefs.outerSpacing === 'compact' ? 'gap-2' : 'gap-3'"
      >
        <!-- 固定打标动作台（桌面端常驻在雪碧图滚区上方，小屏退化为吸顶） -->
        <div
          ref="quickMarkBarRef"
          class="sticky xl:static shrink-0 z-20 relative rounded-2xl bg-slate-900/95 backdrop-blur-md border border-slate-700/80 shadow-xl transition-colors"
          :class="[
            timeline ? (timelineCollapsed ? 'top-[106px]' : 'top-[168px]') : 'top-16',
            layoutPrefs.markBarMode === 'single_row' ? 'px-3 py-2' : 'p-3 space-y-2',
          ]"
        >
          <WorkbenchMarkBar
            v-model:target="pickTarget"
            v-model:tag="segmentSubTag"
            v-model:note="segmentNote"
            :panels="panels"
            :start="markStart"
            :end="markEnd"
            :has-segments="effectiveTimelineItems.length > 0"
            :game="selectedGame"
            :quick-tags="selectedGameQuickTags"
            :layout-prefs="layoutPrefs"
            :loading="loadingTimeline"
            :submitting="submitting"
            :message="toastMsg"
            @adjust="adjustTime"
            @resume="setStartFromBeginningOrLastSeg"
            @finish="setEndToStreamEnd"
            @clear="clearDraftSelection"
            @pick-game="openGamePicker"
            @identify="openHelpIdentifyModal"
            @submit="submitSegment"
          >
            <WorkbenchSampleInterval :seconds="sampleIntervalSec" @change="switchSampleInterval" />
            <WorkbenchFocusControls
              v-if="lockedItem"
              :item="lockedItem"
              :filtered="focusOnlySelected"
              @seek="scrollToTimestampFrame"
              @toggle="toggleFocusOnlySelected"
              @clear="clearFocusedItem"
            />
          </WorkbenchMarkBar>
        </div>

        <!-- 缩略图独立滚动容器（桌面端内部滚动，顶部场次栏/总时间轴/打标栏常驻不滚走） -->
        <div
          ref="spriteScrollRef"
          @scroll.passive="handleSpritePaneScroll"
          class="space-y-4 xl:flex-1 xl:min-h-0 xl:overflow-y-auto xl:pr-1 [overflow-anchor:none]"
        >
          <WorkbenchPreviewPlayer
            v-if="previewFrame && video"
            :frame="previewFrame"
            :video="video"
            @close="previewFrame = null"
          />

          <WorkbenchSpriteStatus
            :loading="loadingTimeline"
            :error="loadError"
            :has-timeline="!!timeline"
            :has-frames="coarseFrames.length > 0"
            :bridge-available="bridgeAvailableNow"
            :diagnostics="shotFetchDiagnostics"
            :bvid="video?.bvid"
            @retry="loadWorkspace(true)"
          />

          <!-- 全分P连续全景缩略图网格（与右侧共享时间轴 & 顶部总时间轴三方高亮联动） -->
          <div
            v-if="timeline && coarseFrames.length > 0 && !loadingTimeline && !loadError"
            ref="thumbGridRef"
            class="grid [overflow-anchor:none]"
            :class="[spriteGridColsClass, spriteGridGapClass]"
          >
            <WorkbenchSpriteGrid
              :frames="visibleCoarseFrames"
              :sheets="timeline.sheets"
              :items="effectiveTimelineItems"
              :dense="isDenseSpriteGrid"
              :merged="isCompositeOfficial"
              :focused-bounds="focusFrameBounds"
              :dim-unfocused="!!lockedItem && !focusOnlySelected"
              :hovered="hoveredCardIdx"
              :flash="anchorFlashFrameIdx"
              :start="markStart"
              :end="markEnd"
              :can-zoom="sampleIntervalSec > 20"
              @hover="onCardMouseEnter"
              @leave="scheduleClosePopover"
              @mark="selectStreamTimestamp"
              @start="setExplicitStart"
              @end="setExplicitEnd"
              @zoom="(ts, event) => switchSampleInterval(20, ts, event)"
              @preview="previewFrameInPlayer"
            />
          </div>
        </div>
      </div>

      <!-- 右侧栏：统一本场共享时间轴（动态宽列，封面做渐变背景，仅列表区单层滚动） -->
      <WorkbenchTimelineSidebar
        v-if="layoutPrefs.sidebarWidth !== 'hidden'"
        :sidebar-width-class="sidebarWidthClass"
        :card-padding="layoutPrefs.cardPadding"
        :unified-items="unifiedItems"
        :effective-count="effectiveTimelineItems.length"
        :copied-timeline="copiedTimeline"
        :ai-job="aiJob"
        :is-admin-mode="isAdminMode"
        :pending-a-i-drafts-count="pendingAIDrafts.length"
        :high-conf-pending-drafts-count="highConfPendingDrafts.length"
        :adopting-a-i="adoptingAI"
        :is-a-i-running="isAIRunning"
        :active-feedback-context="activeFeedbackContext"
        :active-feedback-target-item="activeFeedbackTargetItem"
        :focused-feedback-id="focusedFeedbackId"
        :resolve-feedback-note="resolveFeedbackNote"
        :resolving-feedback-id="resolvingFeedbackId"
        :open-session-feedbacks="openSessionFeedbacks"
        :feedback-by-segment="feedbackBySegment"
        :hidden-competing-count="hiddenCompetingCount"
        :show-all-versions="showAllVersions"
        :locked-item="lockedItem"
        :selected-item-key="selectedItemKey"
        :hovered-item-key="hoveredItemKey"
        :video="video"
        :timeline="timeline"
        :is-composite-official="isCompositeOfficial"
        @copy-timeline="copyCurrentVideoCommentTimeline"
        @adopt-ai="(p) => adoptAIDrafts(p.draftIds, p.minConfidence ?? 0)"
        @trigger-ai="triggerAIAnalysis()"
        @update:focused-feedback-id="(v) => (focusedFeedbackId = v)"
        @update:resolve-feedback-note="(v) => (resolveFeedbackNote = v)"
        @resolve-feedback="resolveFeedbackInWorkbench"
        @focus-feedback="focusFeedbackInWorkbench"
        @update:show-all-versions="(v) => (showAllVersions = v)"
        @clear-focus="clearFocusedItem"
        @select-item="(p) => selectTimelineItem(p.item, p.opts)"
        @hover-item="(k) => (hoveredItemKey = k)"
        @load-editor="loadItemToManualEditor"
        @load-feedback-editor="(p) => loadItemToManualEditor(p.item, p.feedback)"
        @open-feedback="openFeedbackModal"
        @open-return="openReturnSegmentModal"
        @vote="(p) => handleVote(p.seg, p.dir)"
        @pick-draft="openPickerForDraft"
        @dismiss-draft="dismissAIDraft"
      />
    </div>

    <!-- 鼠标放上去自动浮现的「周边 9 帧精细选择器」（Teleport 到 body + 智能防边缘截断定位） -->
    <WorkbenchFinePopover
      :hovered-card-idx="hoveredCardIdx"
      :timeline="timeline"
      :popover-style="popoverStyle"
      :pick-target="pickTarget"
      :frames="hoveredCardIdx !== null ? getFineNeighborhood(hoveredCardIdx) : []"
      @mouseenter="cancelClosePopover"
      @mouseleave="scheduleClosePopover"
      @select-ts="(ts) => { selectStreamTimestamp(ts); closePopoverImmediately() }"
      @set-start="(ts) => { setExplicitStart(ts); closePopoverImmediately() }"
      @set-end="(ts) => { setExplicitEnd(ts); closePopoverImmediately() }"
    />

    <GamePickerModal
      :open="!!picker"
      :initial-query="picker?.initialQuery"
      :title-hints="sessionTitleGameHints"
      :selected-game-name="selectedGame?.name"
      @close="closePicker"
      @select="selectGame"
    />

    <!-- 纠错反馈弹窗（提交至管理员后台收件箱，不开放任何前端删除接口） -->
    <WorkbenchFeedbackModal
      :open="showFeedbackModal"
      :form="feedbackForm"
      :submitting="submittingFeedback"
      @close="showFeedbackModal = false"
      @submit="submitFeedbackReport"
    />

    <!-- 发布到协作广场「帮认游戏」 / 打回帮认 确认弹窗（附带自动生成的 4 帧实景预览） -->
    <WorkbenchHelpIdentifyModal
      v-if="helpForm"
      v-model:clue="helpForm.clue"
      :mode="helpForm.mode"
      :range="helpForm.range"
      :thumb="helpForm.thumb"
      :generating="helpForm.generating"
      :submitting="submittingHelpIdentify"
      @close="helpForm = null"
      @submit="submitHelpIdentifyRequest"
    />
  </div>
</template>
