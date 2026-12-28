<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import {
  HelpCircle,
  Sparkles,
  ExternalLink,
  Calendar,
  Clock,
  CheckCircle2,
  Loader2,
  Image as ImageIcon,
  Tv,
  Film,
  X,
  PartyPopper,
  AlertCircle,
  Scissors,
  Trophy,
  ThumbsUp,
  Tag,
  Wrench,
  Flame,
  Search,
  Lock,
  Check,
  RefreshCw,
} from 'lucide-vue-next'
import {
  api,
  getNickname,
  type CollabTaskItem,
  type CollabTasksResponse,
  type ContributorLeaderboardItem,
  type GameItem,
  type VideoJumpSource,
} from '../api/client'
import { formatHours, formatTimestamp } from '../utils/format'
import { reportReplay } from '../api/visit'
import {
  buildBiliVideoLink,
  formatThirdPartyShortName,
  getBiliLinkTarget,
  isMobileViewport,
} from '../utils/biliLink'
import GamePickerModal from '../components/GamePickerModal.vue'
import ContributorLeaderboardModal from '../components/ContributorLeaderboardModal.vue'

type TabKey = 'all' | 'identify' | 'wrong_game' | 'time_fix' | 'source_issue'

const items = ref<CollabTaskItem[]>([])
const counts = ref<CollabTasksResponse['counts']>({
  all: 0,
  identify: 0,
  wrong_game: 0,
  time_fix: 0,
  source_issue: 0,
})
const months = ref<string[]>([])
const loading = ref(true)

const activeTab = ref<TabKey>('all')
const selectedMonth = ref('')
const searchQuery = ref('')
const onlyWithThumb = ref(false)

const pickingTarget = ref<CollabTaskItem | null>(null)
const pickingMode = ref<'identify' | 'propose_fix'>('identify')
const submittingKey = ref('')
const agreeingIds = ref<Record<number, boolean>>({})
const agreedIds = ref<Record<number, boolean>>({})
const confirmingIds = ref<Record<number, boolean>>({})

const toastMsg = ref('')
const errorMsg = ref('')
const sessionDoneCount = ref(0)
const lightboxUrl = ref('')

// 社区协作者荣誉榜
const showLeaderboardModal = ref(false)
const leaderboardItems = ref<ContributorLeaderboardItem[]>([])

async function loadLeaderboardPreview(force = false) {
  try {
    const res = await api.getContributorLeaderboard({ force })
    leaderboardItems.value = res.items || []
  } catch {
    // 静默降级
  }
}

const topContributorsPreview = computed(() => leaderboardItems.value.slice(0, 3))

const canOpenWorkbench = ref(!isMobileViewport())
const biliTarget = getBiliLinkTarget()

function updateWorkbenchAccess() {
  canOpenWorkbench.value = !isMobileViewport()
}

function sourceJumpHref(src: VideoJumpSource): string {
  return buildBiliVideoLink({
    bvid: src.bvid,
    aid: src.aid,
    cid: src.cid,
    page: src.page,
    startSec: src.local_start,
    fallbackWebUrl: src.jump_url,
  })
}

function sourceLabel(src: VideoJumpSource): string {
  if (src.source_type === 'official') return '官方源空降'
  const shortName = formatThirdPartyShortName(src.owner_name, src.owner_mid)
  if (src.variant === 'danmaku') return `弹幕版 · ${shortName}`
  if (src.variant === 'clean') return `纯净流 · ${shortName}`
  return `第三方 · ${shortName}`
}

function workbenchBvid(it: CollabTaskItem): string {
  return it.primary_bvid || it.sources?.[0]?.bvid || ''
}

function workbenchRoute(it: CollabTaskItem) {
  const bvid = workbenchBvid(it)
  const query: Record<string, string> = {}
  if (it.task_type === 'identify' && it.draft_id) {
    query.draft = it.draft_id
    query.t = String(Math.round(it.start_time))
  } else {
    if (it.primary_feedback_id) query.fb = String(it.primary_feedback_id)
    if (it.segment_uuid) query.seg = it.segment_uuid
    const isWrongEnd = it.categories?.includes('wrong_end') && it.end_time > 0
    const focusT = isWrongEnd ? it.end_time : it.start_time
    if (focusT > 0) query.t = String(Math.round(focusT))
  }
  return {
    path: `/workbench/${bvid}`,
    query,
  }
}

function fallbackBiliHref(it: CollabTaskItem): string {
  const bvid = workbenchBvid(it)
  if (!bvid) return ''
  return buildBiliVideoLink({
    bvid,
    startSec: Math.round(it.start_time),
  })
}

function categoryBadgeText(cat: string): string {
  switch (cat) {
    case 'wrong_game':
      return '游戏认错'
    case 'too_early':
      return '标早了'
    case 'too_late':
      return '标晚了'
    case 'wrong_end':
      return '结尾不准'
    case 'wrong_time':
      return '时间偏移'
    case 'source_issue':
      return '片源异常'
    case 'split_session':
      return '场次拆分'
    default:
      return '其他问题'
  }
}

function taskTypeMeta(it: CollabTaskItem) {
  if (it.task_type === 'identify') {
    if (it.source_kind === 'community') {
      return { label: '🙋 观众求助帮认', cls: 'bg-violet-500/25 text-violet-200 border-violet-400/45' }
    }
    if (it.source_kind === 'returned') {
      return { label: '↩️ 打回重认', cls: 'bg-fuchsia-500/25 text-fuchsia-200 border-fuchsia-400/45' }
    }
    return { label: '🤖 视觉待认游戏', cls: 'bg-indigo-500/25 text-indigo-200 border-indigo-400/45' }
  }
  if (it.task_type === 'wrong_game') {
    return { label: '🏷️ 游戏认错了', cls: 'bg-rose-500/25 text-rose-200 border-rose-400/45' }
  }
  if (it.task_type === 'time_fix') {
    return { label: '🎯 时间点纠错', cls: 'bg-amber-500/25 text-amber-200 border-amber-400/45' }
  }
  return { label: '🔧 片源 / 场次', cls: 'bg-sky-500/25 text-sky-200 border-sky-400/45' }
}

const canFilterByThumb = computed(() => activeTab.value === 'all' || activeTab.value === 'identify')
const filteredItems = computed(() => {
  const q = searchQuery.value.trim().toLowerCase()
  return items.value.filter((it) => {
    if (activeTab.value !== 'all' && it.task_type !== activeTab.value) return false
    if (selectedMonth.value && !String(it.stream_date || '').startsWith(selectedMonth.value)) return false
    if (canFilterByThumb.value && onlyWithThumb.value && !it.thumb_url && !it.game_header_image) return false
    if (q) {
      const hay = [
        it.stream_date,
        it.session_title,
        it.game_name || '',
        it.clue_note || '',
        it.proposed_game_name || '',
        ...(it.messages || []),
      ]
        .join(' ')
        .toLowerCase()
      if (!hay.includes(q)) return false
    }
    return true
  })
})

let toastTimer: number | undefined

function showToast(msg: string) {
  window.clearTimeout(toastTimer)
  toastMsg.value = msg
  toastTimer = window.setTimeout(() => {
    toastMsg.value = ''
  }, 5200)
}

async function loadTasks() {
  errorMsg.value = ''
  loading.value = true
  try {
    const res = await api.listCollabTasks()
    items.value = res.items || []
    counts.value = res.counts || {
      all: items.value.length,
      identify: 0,
      wrong_game: 0,
      time_fix: 0,
      source_issue: 0,
    }
    months.value = res.months || []
  } catch (e: any) {
    errorMsg.value = e?.message || '加载协作广场任务失败'
    items.value = []
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  window.addEventListener('resize', updateWorkbenchAccess)
  loadTasks()
  loadLeaderboardPreview(false)
})

onUnmounted(() => {
  window.removeEventListener('resize', updateWorkbenchAccess)
  window.clearTimeout(toastTimer)
})

function openIdentifyPicker(it: CollabTaskItem) {
  errorMsg.value = ''
  pickingMode.value = 'identify'
  pickingTarget.value = it
}

function openProposeFixPicker(it: CollabTaskItem) {
  errorMsg.value = ''
  pickingMode.value = 'propose_fix'
  pickingTarget.value = it
}

async function handleSelectGame(game: GameItem) {
  const target = pickingTarget.value
  const mode = pickingMode.value
  pickingTarget.value = null
  if (!target) return

  submittingKey.value = target.task_key
  errorMsg.value = ''
  try {
    if (mode === 'identify' && target.draft_id) {
      await api.identifyUnconfirmedDraft(target.session_id, target.draft_id, {
        draft_job_id: target.draft_job_id,
        game_id: game.id,
        nickname: getNickname() || undefined,
      })
      sessionDoneCount.value += 1
      showToast(
        `已将 ${target.stream_date}（${formatTimestamp(target.start_time)}~${formatTimestamp(target.end_time)}）认领为《${game.name}》，感谢贡献！`
      )
      await loadTasks()
    } else if (mode === 'propose_fix' && target.primary_feedback_id) {
      const res = await api.proposeFeedbackFix(target.primary_feedback_id, {
        game_id: game.id,
        nickname: getNickname() || undefined,
      })
      sessionDoneCount.value += 1
      if (res.auto_resolved) {
        showToast(`✓ 已直接修正为《${game.name}》并自动结单，感谢纠错！`)
      } else {
        showToast(`✓ 已提交修正方案《${game.name}》，等待社区投票共识或原报错者确认生效！`)
      }
      await loadTasks()
    }
    loadLeaderboardPreview(true)
    window.dispatchEvent(new CustomEvent('biliup-unconfirmed-updated'))
  } catch (e: any) {
    errorMsg.value = e?.message || '提交失败，请稍后重试'
  } finally {
    submittingKey.value = ''
  }
}

async function handleAgreeTask(it: CollabTaskItem) {
  const fid = it.primary_feedback_id
  if (!fid || agreeingIds.value[fid]) return
  agreeingIds.value[fid] = true
  errorMsg.value = ''
  try {
    const res = await api.agreeFeedback(fid)
    agreedIds.value[fid] = true
    if (!res.already_agreed) {
      it.total_agree_count = (it.total_agree_count || 0) + 1
      it.heat_score = (it.heat_score || 0) + 3
      showToast('已 +1 同感，该纠错优先级已提升！')
    } else {
      showToast('你已经给这条纠错点过同感啦')
    }
  } catch (e: any) {
    errorMsg.value = e?.message || '同感提交失败'
  } finally {
    agreeingIds.value[fid] = false
  }
}

async function handleConfirmResolved(it: CollabTaskItem) {
  const fid = it.primary_feedback_id
  if (!fid || confirmingIds.value[fid]) return
  confirmingIds.value[fid] = true
  errorMsg.value = ''
  try {
    await api.confirmFeedbackResolved(fid)
    sessionDoneCount.value += 1
    showToast('✓ 已确认修正生效并结单，感谢核验！')
    await loadTasks()
    loadLeaderboardPreview(true)
    window.dispatchEvent(new CustomEvent('biliup-unconfirmed-updated'))
  } catch (e: any) {
    errorMsg.value = e?.message || '确认结单失败'
  } finally {
    confirmingIds.value[fid] = false
  }
}

const tabs = computed<Array<{ key: TabKey; label: string; count: number; accent: string }>>(() => [
  { key: 'all', label: '全部待处理', count: counts.value.all, accent: 'violet' },
  { key: 'identify', label: '帮认游戏', count: counts.value.identify, accent: 'indigo' },
  { key: 'wrong_game', label: '游戏认错了', count: counts.value.wrong_game, accent: 'rose' },
  { key: 'time_fix', label: '时间点纠错', count: counts.value.time_fix, accent: 'amber' },
  { key: 'source_issue', label: '片源 / 场次', count: counts.value.source_issue, accent: 'sky' },
])
</script>

<template>
  <div class="max-w-7xl mx-auto px-4 py-5 sm:py-8">
    <!-- 顶部总览与荣誉榜条 -->
    <div class="rounded-2xl bg-gradient-to-br from-slate-900 via-slate-900 to-violet-950/45 border border-slate-800/90 p-5 sm:p-6 mb-5 shadow-xl">
      <div class="flex flex-col lg:flex-row lg:items-center justify-between gap-4">
        <div>
          <h1 class="text-xl sm:text-2xl font-bold text-white tracking-tight flex flex-wrap items-center gap-2.5">
            <Sparkles class="w-6 h-6 text-violet-400 shrink-0" />
            <span>协作广场 · 社区共建任务池</span>
            <span class="px-2.5 py-0.5 rounded-full text-xs font-semibold bg-violet-500/20 text-violet-200 border border-violet-500/40 tabular-nums">
              待处理 {{ counts.all }} 项
            </span>
          </h1>
          <p class="text-xs sm:text-sm text-slate-400 mt-1.5 leading-relaxed">
            看截图认领游戏，提议正确的游戏名称，或为遇到的同一问题点「同感」。
            <template v-if="canOpenWorkbench">需要调整时间点时，可从任务卡进入工作台。</template>
            <template v-else>发布求助和调整时间点请使用桌面宽屏工作台。</template>
          </p>
        </div>

        <div class="flex flex-wrap items-center gap-2 shrink-0">
          <div
            v-if="sessionDoneCount > 0"
            class="inline-flex items-center gap-1.5 px-3 py-2 rounded-xl bg-emerald-500/15 border border-emerald-500/40 text-emerald-200 text-xs font-semibold"
          >
            <PartyPopper class="w-4 h-4 text-emerald-400" />
            <span>本次已完成 {{ sessionDoneCount }} 项！</span>
          </div>
          <RouterLink
            v-if="canOpenWorkbench"
            to="/videos"
            class="px-3 py-2 rounded-xl bg-slate-950/80 hover:bg-slate-800 border border-slate-700 text-xs font-medium text-sky-300 inline-flex items-center gap-1.5 transition"
            title="在工作台切好未知片段边界后，可点击「求帮认」自动截图发布到这里"
          >
            <Scissors class="w-3.5 h-3.5" />
            <span>去工作台发布帮认</span>
          </RouterLink>
          <button
            @click="loadTasks"
            :disabled="loading"
            class="p-2 rounded-xl bg-slate-950/80 hover:bg-slate-800 border border-slate-700 text-slate-300 hover:text-white cursor-pointer transition"
            title="刷新协作池"
          >
            <RefreshCw class="w-4 h-4" :class="loading ? 'animate-spin' : ''" />
          </button>
        </div>
      </div>

      <!-- 社区贡献之星激励条 -->
      <div class="mt-4 rounded-xl bg-amber-500/8 border border-amber-400/25 px-3.5 py-2.5 flex flex-wrap items-center justify-between gap-2.5">
        <div class="flex flex-wrap items-center gap-2 text-xs min-w-0">
          <span class="inline-flex items-center gap-1 font-extrabold text-amber-300 shrink-0">
            <Trophy class="w-3.5 h-3.5" />
            <span>协作者贡献榜</span>
          </span>
          <template v-if="topContributorsPreview.length > 0">
            <span
              v-for="(c, idx) in topContributorsPreview"
              :key="c.short_id"
              class="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-slate-950/75 border border-slate-800 text-slate-200 tabular-nums"
            >
              <span>{{ idx === 0 ? '👑' : idx === 1 ? '🥈' : '🥉' }}</span>
              <span class="font-semibold">{{ c.nickname }}</span>
              <span class="text-amber-300 font-bold">{{ c.score }}分</span>
            </span>
          </template>
          <span v-else class="text-slate-400">
            帮认 1 个未知游戏、发布有效帮认求助或修正 1 条纠错即可上榜！
          </span>
        </div>
        <button
          @click="showLeaderboardModal = true"
          class="text-xs font-semibold text-amber-300 hover:text-amber-200 underline underline-offset-2 cursor-pointer shrink-0"
        >
          查看完整榜单 →
        </button>
      </div>

      <!-- 5 分类任务 Tab + 紧凑筛选 -->
      <div class="mt-4 pt-4 border-t border-slate-800/80 flex flex-col gap-3">
        <div class="flex flex-wrap items-center gap-1.5">
          <button
            v-for="tab in tabs"
            :key="tab.key"
            @click="activeTab = tab.key"
            class="px-3 py-1.5 rounded-xl text-xs font-semibold border transition cursor-pointer inline-flex items-center gap-1.5"
            :class="
              activeTab === tab.key
                ? 'bg-violet-500/20 border-violet-400/60 text-white shadow-sm'
                : 'bg-slate-950/70 border-slate-800 text-slate-400 hover:text-slate-200 hover:border-slate-700'
            "
          >
            <Flame v-if="tab.key === 'all'" class="w-3.5 h-3.5 text-amber-400" />
            <HelpCircle v-else-if="tab.key === 'identify'" class="w-3.5 h-3.5 text-violet-400" />
            <Tag v-else-if="tab.key === 'wrong_game'" class="w-3.5 h-3.5 text-rose-400" />
            <Clock v-else-if="tab.key === 'time_fix'" class="w-3.5 h-3.5 text-amber-400" />
            <Wrench v-else class="w-3.5 h-3.5 text-sky-400" />
            <span>{{ tab.label }}</span>
            <span
              class="px-1.5 py-0.2 rounded-full text-[10px] font-mono tabular-nums"
              :class="activeTab === tab.key ? 'bg-violet-400/25 text-violet-100' : 'bg-slate-800 text-slate-400'"
            >
              {{ tab.count }}
            </span>
          </button>
        </div>

        <div class="flex flex-wrap items-center gap-2 text-xs">
          <div class="relative flex-1 min-w-[180px] max-w-xs">
            <Search class="w-3.5 h-3.5 text-slate-500 absolute left-2.5 top-1/2 -translate-y-1/2" />
            <input
              v-model="searchQuery"
              type="text"
              placeholder="搜日期 / 游戏名 / 线索说明..."
              class="w-full pl-8 pr-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-xs text-slate-200 focus:outline-none focus:border-violet-500"
            />
          </div>

          <select
            v-if="months.length > 0"
            v-model="selectedMonth"
            class="px-2.5 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-xs text-slate-200 focus:outline-none focus:border-violet-500"
          >
            <option value="">全部月份</option>
            <option v-for="m in months" :key="m" :value="m">{{ m }}</option>
          </select>

          <label
            v-if="canFilterByThumb"
            class="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-slate-300 cursor-pointer select-none"
          >
            <input v-model="onlyWithThumb" type="checkbox" class="rounded border-slate-600 bg-slate-900 text-violet-500" />
            <span>仅看有画面预览</span>
          </label>

          <span class="ml-auto text-[11px] text-slate-500">
            显示 {{ filteredItems.length }} / {{ counts.all }} 项（按热度优先排序）
          </span>
        </div>
      </div>
    </div>

    <!-- 提示条 -->
    <div
      v-if="toastMsg"
      class="mb-4 px-4 py-3 rounded-xl bg-emerald-500/15 border border-emerald-500/40 text-emerald-200 text-xs sm:text-sm flex items-center gap-2"
    >
      <CheckCircle2 class="w-4 h-4 text-emerald-400 shrink-0" />
      <span>{{ toastMsg }}</span>
    </div>

    <div
      v-if="errorMsg"
      class="mb-4 px-4 py-3 rounded-xl bg-rose-500/15 border border-rose-500/40 text-rose-200 text-xs sm:text-sm flex items-center gap-2"
    >
      <AlertCircle class="w-4 h-4 text-rose-400 shrink-0" />
      <span>{{ errorMsg }}</span>
    </div>

    <!-- 加载骨架 -->
    <div v-if="loading" class="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4">
      <div
        v-for="i in 6"
        :key="i"
        class="rounded-2xl bg-slate-900/90 border border-slate-800 overflow-hidden animate-pulse"
      >
        <div class="h-40 bg-slate-800/80" />
        <div class="p-4 space-y-2.5">
          <div class="h-4 w-2/3 bg-slate-800 rounded" />
          <div class="h-3 w-full bg-slate-800/70 rounded" />
          <div class="h-8 w-full bg-slate-800 rounded-xl mt-3" />
        </div>
      </div>
    </div>

    <!-- 空状态 -->
    <div
      v-else-if="filteredItems.length === 0"
      class="rounded-2xl bg-slate-900/80 border border-slate-800 p-12 text-center space-y-3"
    >
      <CheckCircle2 class="w-10 h-10 text-emerald-400 mx-auto" />
      <div class="text-base font-bold text-white">当前分类下已全部清空啦！</div>
      <p class="text-xs sm:text-sm text-slate-400">
        所有待认领游戏与纠错反馈都已处理完毕，感谢每一位社区协作者。
      </p>
    </div>

    <!-- 协作任务卡片网格 -->
    <div v-else class="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4">
      <article
        v-for="it in filteredItems"
        :key="it.task_key"
        class="rounded-2xl bg-slate-900/95 border border-slate-800/95 hover:border-slate-700 overflow-hidden flex flex-col justify-between shadow-lg transition"
      >
        <div>
          <!-- 顶部视觉预览区 -->
          <div
            v-if="it.task_type === 'identify'"
            class="relative aspect-[16/9] bg-slate-950 border-b border-slate-800/90 overflow-hidden"
          >
            <img
              v-if="it.thumb_url"
              :src="it.thumb_url"
              loading="lazy"
              @click="lightboxUrl = it.thumb_url"
              class="w-full h-full object-cover cursor-zoom-in hover:scale-[1.02] transition-transform duration-300"
              alt="4帧实景拼图"
            />
            <div
              v-else
              class="w-full h-full flex flex-col items-center justify-center gap-1.5 text-slate-500 px-4 text-center"
            >
              <ImageIcon class="w-7 h-7 text-slate-600" />
              <span class="text-xs">暂无本地截图预览 · 可点下方 B站空降查看</span>
            </div>

            <span
              class="absolute top-2 left-2 px-2 py-0.5 rounded-lg text-[10.5px] font-bold border backdrop-blur-sm"
              :class="taskTypeMeta(it).cls"
            >
              {{ taskTypeMeta(it).label }}
            </span>
            <span class="absolute bottom-2 right-2 px-2 py-0.5 rounded-md bg-slate-950/85 border border-slate-700/80 text-[10.5px] font-mono text-slate-200">
              {{ formatHours(it.duration_sec) }}
            </span>
          </div>

          <!-- 纠错卡片顶部横幅 -->
          <div
            v-else
            class="relative h-28 bg-slate-950 border-b border-slate-800/90 overflow-hidden flex flex-col justify-between p-3"
          >
            <img
              v-if="it.game_header_image"
              :src="it.game_header_image"
              loading="lazy"
              class="absolute inset-0 w-full h-full object-cover opacity-35"
              alt=""
            />
            <div class="absolute inset-0 bg-gradient-to-t from-slate-950 via-slate-950/75 to-slate-950/40" />

            <div class="relative z-10 flex items-center justify-between gap-2">
              <span
                class="px-2 py-0.5 rounded-lg text-[10.5px] font-bold border backdrop-blur-sm"
                :class="taskTypeMeta(it).cls"
              >
                {{ taskTypeMeta(it).label }}
              </span>
              <div class="flex items-center gap-1.5">
                <span
                  v-if="it.locked"
                  class="px-1.5 py-0.5 rounded bg-amber-500/20 border border-amber-400/40 text-[10px] text-amber-200 inline-flex items-center gap-0.5"
                >
                  <Lock class="w-2.5 h-2.5" /> 已锁定
                </span>
                <span
                  v-if="(it.feedback_count || 0) > 1 || (it.total_agree_count || 0) > 0"
                  class="px-2 py-0.5 rounded-md bg-slate-950/85 border border-slate-700 text-[10.5px] font-mono text-amber-300"
                >
                  {{ (it.feedback_count || 1) > 1 ? `${it.feedback_count}条合并 · ` : '' }}👍{{ it.total_agree_count || 0 }}
                </span>
              </div>
            </div>

            <div class="relative z-10 flex items-baseline justify-between gap-2">
              <div class="text-sm font-bold text-white truncate">
                {{ it.game_name || '整场 / 未关联具体游戏' }}
              </div>
              <span v-if="it.duration_sec > 0" class="text-[11px] font-mono text-sky-300 shrink-0">
                {{ formatTimestamp(it.start_time) }}~{{ formatTimestamp(it.end_time) }}
              </span>
            </div>
          </div>

          <!-- 卡片正文 -->
          <div class="p-4 space-y-2.5">
            <div class="flex items-center justify-between gap-2 text-[11px] text-slate-400">
              <span class="inline-flex items-center gap-1 font-mono text-sky-300 font-semibold">
                <Calendar class="w-3 h-3" />
                {{ it.stream_date }}
              </span>
              <span v-if="it.task_type === 'identify'" class="inline-flex items-center gap-1 font-mono">
                <Clock class="w-3 h-3" />
                {{ formatTimestamp(it.start_time) }} ~ {{ formatTimestamp(it.end_time) }}
              </span>
              <span v-else-if="it.nickname" class="truncate text-slate-400">
                报错：{{ it.nickname }}
              </span>
            </div>

            <div class="text-xs font-medium text-slate-200 line-clamp-1" :title="it.session_title">
              {{ it.session_title }}
            </div>

            <!-- 帮认线索 -->
            <div
              v-if="it.task_type === 'identify' && it.clue_note"
              class="text-xs text-violet-100/90 bg-violet-950/35 border border-violet-500/25 rounded-xl px-3 py-2 leading-relaxed break-words"
            >
              <span v-if="it.nickname" class="text-violet-300 font-semibold">{{ it.nickname }}：</span>
              {{ it.clue_note }}
            </div>

            <!-- 观众纠错原话列表 -->
            <div v-if="it.task_type !== 'identify'" class="space-y-1.5">
              <div v-if="it.categories && it.categories.length > 0" class="flex flex-wrap gap-1">
                <span
                  v-for="cat in it.categories"
                  :key="cat"
                  class="px-1.5 py-0.5 rounded bg-slate-800/90 text-[10px] text-slate-300"
                >
                  #{{ categoryBadgeText(cat) }}
                </span>
              </div>
              <div
                v-for="(msg, mIdx) in (it.messages || []).slice(0, 2)"
                :key="mIdx"
                class="text-xs text-amber-50/95 bg-slate-950/75 border border-slate-800 rounded-xl px-3 py-2 leading-relaxed break-words"
              >
                “{{ msg }}”
              </div>
            </div>

            <!-- 已有社区修正方案待核验提示 -->
            <div
              v-if="it.proposed_game_name"
              class="rounded-xl bg-emerald-950/40 border border-emerald-500/35 px-3 py-2 text-xs text-emerald-200 flex flex-wrap items-center justify-between gap-2"
            >
              <span class="min-w-0 break-words">
                🔄 已提议修正：<strong>《{{ it.proposed_game_name }}》</strong>（待核验）
              </span>
              <button
                v-if="it.can_confirm_resolved && it.primary_feedback_id"
                @click="handleConfirmResolved(it)"
                :disabled="confirmingIds[it.primary_feedback_id]"
                class="px-2 py-1 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-[11px] font-bold text-white inline-flex items-center gap-1 shrink-0 cursor-pointer"
              >
                <Check class="w-3 h-3" />
                <span>确认修好</span>
              </button>
            </div>

            <!-- B站快速空降源（桌面网页 / 手机直唤 bilibili:// App） -->
            <div v-if="it.sources && it.sources.length > 0" class="flex flex-wrap gap-1.5 pt-0.5">
              <a
                v-for="src in it.sources.slice(0, 2)"
                :key="`${src.bvid}-${src.page}`"
                :href="sourceJumpHref(src)"
                @click="reportReplay('version_select', it.session_id, src)"
                :target="biliTarget"
                rel="noopener noreferrer"
                referrerpolicy="no-referrer"
                class="px-2 py-1 rounded-lg bg-slate-950 hover:bg-slate-800 border border-slate-800 text-[11px] text-sky-300 inline-flex items-center gap-1 transition"
              >
                <Tv v-if="src.source_type === 'official'" class="w-3 h-3 text-emerald-400" />
                <Film v-else class="w-3 h-3 text-amber-400" />
                <span>{{ sourceLabel(src) }} · P{{ src.page }}</span>
                <ExternalLink class="w-2.5 h-2.5 opacity-70" />
              </a>
            </div>
            <div v-else-if="fallbackBiliHref(it)" class="pt-0.5">
              <a
                :href="fallbackBiliHref(it)"
                :target="biliTarget"
                rel="noopener noreferrer"
                referrerpolicy="no-referrer"
                class="px-2 py-1 rounded-lg bg-slate-950 hover:bg-slate-800 border border-slate-800 text-[11px] text-sky-300 inline-flex items-center gap-1"
              >
                <ExternalLink class="w-3 h-3" />
                <span>打开 B站核实画面</span>
              </a>
            </div>
          </div>
        </div>

        <!-- 底部行动条（按任务类型自动匹配最佳操作） -->
        <div class="px-4 py-3 bg-slate-950/60 border-t border-slate-800/80 flex items-center gap-2">
          <!-- 类型 1：帮认游戏 -->
          <template v-if="it.task_type === 'identify'">
            <button
              @click="openIdentifyPicker(it)"
              :disabled="submittingKey === it.task_key"
              class="flex-1 px-3 py-2 rounded-xl bg-violet-600 hover:bg-violet-500 disabled:opacity-50 text-xs font-bold text-white inline-flex items-center justify-center gap-1.5 cursor-pointer shadow-md shadow-violet-600/20 transition"
            >
              <Loader2 v-if="submittingKey === it.task_key" class="w-3.5 h-3.5 animate-spin" />
              <Sparkles v-else class="w-3.5 h-3.5" />
              <span>{{ submittingKey === it.task_key ? '提交中...' : '我认得！指定游戏' }}</span>
            </button>
            <RouterLink
              v-if="canOpenWorkbench && workbenchBvid(it)"
              :to="workbenchRoute(it)"
              class="px-2.5 py-2 rounded-xl bg-slate-900 hover:bg-slate-800 border border-slate-700 text-xs text-slate-300 hover:text-white inline-flex items-center gap-1 shrink-0 transition"
              title="前往工作台查看前后雪碧图并微调边界"
            >
              <Scissors class="w-3.5 h-3.5" />
              <span>工作台</span>
            </RouterLink>
          </template>

          <!-- 类型 2：游戏认错了 -->
          <template v-else-if="it.task_type === 'wrong_game'">
            <button
              v-if="!it.locked && it.primary_feedback_id"
              @click="openProposeFixPicker(it)"
              :disabled="submittingKey === it.task_key"
              class="flex-1 px-3 py-2 rounded-xl bg-rose-600/90 hover:bg-rose-500 disabled:opacity-50 text-xs font-bold text-white inline-flex items-center justify-center gap-1.5 cursor-pointer transition"
            >
              <Loader2 v-if="submittingKey === it.task_key" class="w-3.5 h-3.5 animate-spin" />
              <Tag v-else class="w-3.5 h-3.5" />
              <span>{{ it.proposed_game_name ? '另提正确游戏' : '提议正确游戏' }}</span>
            </button>
            <button
              v-if="it.primary_feedback_id"
              @click="handleAgreeTask(it)"
              :disabled="agreeingIds[it.primary_feedback_id]"
              class="px-2.5 py-2 rounded-xl border text-xs font-semibold inline-flex items-center gap-1 shrink-0 cursor-pointer transition"
              :class="
                agreedIds[it.primary_feedback_id]
                  ? 'bg-sky-500/20 border-sky-400/50 text-sky-200'
                  : 'bg-slate-900 hover:bg-slate-800 border-slate-700 text-slate-300'
              "
            >
              <ThumbsUp class="w-3.5 h-3.5" />
              <span>同感</span>
            </button>
            <RouterLink
              v-if="canOpenWorkbench && workbenchBvid(it)"
              :to="workbenchRoute(it)"
              class="px-2.5 py-2 rounded-xl bg-slate-900 hover:bg-slate-800 border border-slate-700 text-xs text-sky-300 hover:text-white inline-flex items-center gap-1 shrink-0 transition"
              title="带着该纠错上下文进入工作台"
            >
              <Scissors class="w-3.5 h-3.5" />
            </RouterLink>
          </template>

          <!-- 类型 3 & 4：时间点纠错 / 片源问题 -->
          <template v-else>
            <RouterLink
              v-if="canOpenWorkbench && workbenchBvid(it)"
              :to="workbenchRoute(it)"
              class="flex-1 px-3 py-2 rounded-xl bg-amber-600/90 hover:bg-amber-500 text-xs font-bold text-white inline-flex items-center justify-center gap-1.5 transition"
            >
              <Scissors class="w-3.5 h-3.5" />
              <span>带上下文去工作台精修</span>
            </RouterLink>
            <button
              v-if="it.primary_feedback_id"
              @click="handleAgreeTask(it)"
              :disabled="agreeingIds[it.primary_feedback_id]"
              class="px-3 py-2 rounded-xl border text-xs font-semibold inline-flex items-center justify-center gap-1 cursor-pointer transition"
              :class="[
                !canOpenWorkbench ? 'flex-1' : 'shrink-0',
                agreedIds[it.primary_feedback_id]
                  ? 'bg-sky-500/20 border-sky-400/50 text-sky-200'
                  : 'bg-slate-900 hover:bg-slate-800 border-slate-700 text-slate-200',
              ]"
            >
              <ThumbsUp class="w-3.5 h-3.5" />
              <span>同感 +1 ({{ it.total_agree_count || 0 }})</span>
            </button>
          </template>
        </div>
      </article>
    </div>

    <!-- 4 帧实景放大灯箱 -->
    <Teleport to="body">
      <div
        v-if="lightboxUrl"
        @click="lightboxUrl = ''"
        class="fixed inset-0 z-50 bg-black/85 backdrop-blur-xs flex items-center justify-center p-4"
      >
        <div class="relative max-w-4xl w-full" @click.stop>
          <button
            @click="lightboxUrl = ''"
            class="absolute -top-10 right-0 text-slate-300 hover:text-white inline-flex items-center gap-1 text-xs cursor-pointer"
          >
            <X class="w-5 h-5" /> 关闭预览
          </button>
          <img :src="lightboxUrl" class="w-full rounded-2xl border border-slate-700 shadow-2xl" alt="放大预览" />
        </div>
      </div>
    </Teleport>

    <!-- 游戏选择弹窗（复用于 帮认游戏 + 提议正确游戏） -->
    <GamePickerModal
      :open="Boolean(pickingTarget)"
      @close="pickingTarget = null"
      @select="handleSelectGame"
    />

    <!-- 社区协作者荣誉榜弹窗 -->
    <ContributorLeaderboardModal :open="showLeaderboardModal" @close="showLeaderboardModal = false" />
  </div>
</template>
