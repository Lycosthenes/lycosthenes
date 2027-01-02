<script setup lang="ts">
import {
  ArrowLeftRight, Bot, ChevronDown, ListVideo, Loader2, MessageSquareWarning, Plus, SlidersHorizontal,
} from 'lucide-vue-next'
import type { AIAnalysisJob, StreamSession, TimelineShotsPayload, VideoItem } from '../../api/client'
import type { WorkbenchLayoutPrefs } from '../../composables/workbench/useWorkbenchLayout'
import type { WorkbenchPanels } from '../../composables/workbench/useWorkbenchPanels'
import type { useWorkbenchSessions } from '../../composables/workbench/useWorkbenchSessions'
import WorkbenchAlignPanel from './WorkbenchAlignPanel.vue'
import WorkbenchLayoutPopover from './WorkbenchLayoutPopover.vue'
import WorkbenchSessionDrawer from './WorkbenchSessionDrawer.vue'
import WorkbenchSourcePicker from './WorkbenchSourcePicker.vue'

const props = defineProps<{
  panels: WorkbenchPanels
  sessionNav: ReturnType<typeof useWorkbenchSessions>
  video: VideoItem | null
  session: StreamSession | null
  timeline: TimelineShotsPayload | null
  alignTimeline: TimelineShotsPayload | null
  officialSlotLabels: Map<string, string>
  officialCount: number
  canToggleMerged: boolean
  singleOfficialOnly: boolean
  layoutPrefs: WorkbenchLayoutPrefs
  timelineCollapsed: boolean
  isAdminMode: boolean
  canServerSync: boolean
  aiJob: AIAnalysisJob | null
  startingAi: boolean
  aiRunning: boolean
}>()

const emit = defineEmits<{
  navigate: [bvid: string]
  'toggle-merged': []
  'trigger-ai': []
  feedback: []
  'reset-layout': []
  'expand-timeline': []
  'toggle-source-type': []
  reload: [force?: boolean]
}>()

const {
  allSessions, currentSessionIndex, fetchOlderSessions, syncStatus, fetchingMoreMode, canLoadOlderInDrawer,
} = props.sessionNav

function navigate(bvid: string) {
  props.panels.close()
  if (bvid !== props.video?.bvid) emit('navigate', bvid)
}

function jumpToSession(target: StreamSession) {
  const first = target.videos?.[0]
  if (first) navigate(first.bvid)
}
</script>

<template>
  <div
    class="relative z-40 shrink-0 rounded-2xl bg-slate-900/95 border border-slate-800 px-3"
    :class="layoutPrefs.outerSpacing === 'compact' ? 'py-1.5' : 'py-2'"
  >
    <div class="flex items-center justify-between gap-2 min-w-0 flex-nowrap">
      <!-- 左侧：切换场次 + 日期/标题（超出自动省略） -->
      <div class="flex items-center gap-2 min-w-0 flex-1 overflow-hidden">
        <button
          @click="panels.toggle('sessions')"
          aria-label="切换场次"
          :aria-expanded="panels.isOpen('sessions')"
          class="px-2.5 py-1.5 rounded-xl border text-xs font-semibold inline-flex items-center gap-1.5 transition cursor-pointer shrink-0 whitespace-nowrap"
          :class="
            panels.isOpen('sessions')
              ? 'bg-sky-600 border-sky-500 text-white'
              : 'bg-slate-950 border-slate-700 text-slate-100 hover:border-sky-500'
          "
        >
          <ListVideo class="w-3.5 h-3.5 text-sky-400" :class="panels.isOpen('sessions') ? 'text-white' : ''" />
          <span>切换场次</span>
          <span class="px-1.5 py-0.2 rounded bg-slate-800/90 text-[11px] font-mono text-sky-300">
            {{ currentSessionIndex >= 0 ? `${currentSessionIndex + 1}/${allSessions.length}` : `${allSessions.length}` }}
          </span>
          <ChevronDown
            class="w-3.5 h-3.5 transition-transform"
            :class="panels.isOpen('sessions') ? 'rotate-180' : ''"
          />
        </button>

        <template v-if="video && session">
          <span class="px-2 py-0.5 rounded-md bg-sky-500/15 text-sky-300 text-xs font-mono font-semibold border border-sky-500/30 shrink-0 whitespace-nowrap">
            {{ session.stream_date }}
          </span>
          <span
            v-if="!session.has_official && session.has_third_party"
            class="hidden lg:inline-flex px-1.5 py-0.5 rounded-md bg-amber-500/15 text-amber-300 text-[11px] border border-amber-500/30 shrink-0 whitespace-nowrap"
          >
            仅第三方
          </span>
          <h1
            class="text-sm font-semibold text-slate-100 truncate min-w-0 flex-1"
            :title="video.title"
          >
            {{ video.title }}
          </h1>
        </template>
      </div>

      <!-- 右侧：多源下拉选择器 + 工具按钮 -->
      <div class="flex items-center gap-1.5 shrink-0">
        <!-- 多源下拉选择器 -->
        <div
          v-if="video && session && session.videos && session.videos.length > 0"
          data-workbench-popover="source"
          class="relative"
        >
          <WorkbenchSourcePicker
            :open="panels.isOpen('source')"
            :video="video"
            :videos="session.videos"
            :slot-labels="officialSlotLabels"
            :official-count="officialCount"
            :timeline="timeline"
            :can-toggle-merged="canToggleMerged"
            :single-official-only="singleOfficialOnly"
            @toggle="panels.toggle('source')"
            @select="navigate($event.bvid)"
            @toggle-merged="panels.close(); emit('toggle-merged')"
          />
        </div>

        <button
          v-if="isAdminMode"
          @click="emit('trigger-ai')"
          :disabled="startingAi || aiRunning"
          class="px-2.5 py-1.5 rounded-lg border text-xs font-medium inline-flex items-center gap-1 transition cursor-pointer disabled:opacity-60 whitespace-nowrap"
          :class="
            aiRunning
              ? 'bg-violet-600/30 border-violet-400 text-violet-100'
              : 'bg-slate-950 border-slate-700 hover:border-violet-400 text-violet-200'
          "
        >
          <Loader2 v-if="aiRunning" class="w-3.5 h-3.5 animate-spin" />
          <Bot v-else class="w-3.5 h-3.5" />
          <span v-if="startingAi">提交中</span>
          <span v-else-if="aiJob?.status === 'queued'">AI 排队中</span>
          <span v-else-if="aiJob?.status === 'running'">分析中 {{ aiJob.progress }}%</span>
          <span v-else>AI 分析</span>
        </button>

        <button
          @click="emit('feedback')"
          class="px-2.5 py-1.5 rounded-lg border border-amber-500/35 bg-amber-500/10 hover:bg-amber-500/20 text-xs font-medium text-amber-200 inline-flex items-center gap-1 transition cursor-pointer whitespace-nowrap"
          title="发现游戏误标、时间轴错位或断播需合并？点击一键反馈给管理员"
        >
          <MessageSquareWarning class="w-3.5 h-3.5 text-amber-300" />
          <span>反馈纠错</span>
        </button>

        <!-- 工作台布局自定义设置（持久化到本地浏览器） -->
        <div data-workbench-popover="layout">
          <WorkbenchLayoutPopover
            :open="panels.isOpen('layout')"
            :layout-prefs="layoutPrefs"
            :timeline-collapsed="timelineCollapsed"
            @toggle="panels.toggle('layout')"
            @reset="emit('reset-layout')"
            @expand-timeline="emit('expand-timeline')"
          />
        </div>

        <template v-if="isAdminMode && video">
          <button
            @click="emit('toggle-source-type')"
            class="px-2.5 py-1.5 rounded-lg border border-slate-700 bg-slate-950 hover:bg-slate-800 text-xs text-slate-300 inline-flex items-center gap-1 cursor-pointer whitespace-nowrap"
            title="切换官方/第三方源身份"
          >
            <ArrowLeftRight class="w-3.5 h-3.5 text-amber-400" />
            <span>{{ video.source_type === 'official' ? '官方' : '第三方' }}</span>
          </button>

          <button
            @click="panels.toggle('align')"
            :aria-expanded="panels.isOpen('align')"
            class="px-2.5 py-1.5 rounded-lg border text-xs inline-flex items-center gap-1 transition cursor-pointer whitespace-nowrap"
            :class="
              panels.isOpen('align')
                ? 'bg-sky-600 border-sky-500 text-white'
                : 'bg-slate-950 border-slate-700 text-sky-300 hover:border-sky-500'
            "
          >
            <SlidersHorizontal class="w-3.5 h-3.5" />
            <span>对齐 {{ video.offset_sec !== 0 ? `(${video.offset_sec > 0 ? `+${video.offset_sec}s` : `${video.offset_sec}s`})` : '' }}</span>
          </button>

          <button
            @click="panels.toggle('add')"
            :aria-expanded="panels.isOpen('add')"
            class="px-2.5 py-1.5 rounded-lg border text-xs inline-flex items-center gap-1 cursor-pointer transition whitespace-nowrap"
            :class="
              panels.isOpen('add')
                ? 'bg-indigo-600 border-indigo-500 text-white'
                : 'bg-indigo-600/20 border-indigo-500/35 hover:bg-indigo-600/30 text-indigo-300'
            "
          >
            <Plus class="w-3.5 h-3.5" />
            <span>关联源</span>
          </button>
        </template>
      </div>
    </div>

    <!-- 展开式多场直播快速切换抽屉（桌面端浮层展示，不挤压下方视口高度） -->
    <WorkbenchSessionDrawer
      :open="panels.isOpen('sessions')"
      :sessions="allSessions"
      :current-session-id="session?.id"
      :can-server-sync="canServerSync"
      :can-load-older="canLoadOlderInDrawer"
      :fetching-more-mode="fetchingMoreMode"
      :sync-running="Boolean(syncStatus?.running)"
      @select="jumpToSession"
      @fetch-older="fetchOlderSessions"
    />

    <!-- 内联添加同场其他视频源 & 多源对齐面板（桌面端浮层展开） -->
    <WorkbenchAlignPanel
      v-if="isAdminMode && video && session"
      :show-add-source-box="panels.isOpen('add')"
      :show-align-panel="panels.isOpen('align')"
      :video="video"
      :session="session"
      :all-sessions="allSessions"
      :timeline="timeline"
      :align-timeline="alignTimeline"
      @close-add-source="panels.close()"
      @open-align-panel="panels.open('align')"
      @navigate-bvid="navigate"
      @reload-workspace="emit('reload', $event)"
    />
  </div>
</template>
