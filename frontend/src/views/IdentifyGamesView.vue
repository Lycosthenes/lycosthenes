<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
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
} from 'lucide-vue-next'
import {
  api,
  getNickname,
  type ContributorLeaderboardItem,
  type GameItem,
  type UnconfirmedDraftItem,
  type VideoJumpSource,
} from '../api/client'
import { formatHours, formatTimestamp } from '../utils/format'
import {
  buildBiliVideoLink,
  extractThirdPartyCredits,
  formatThirdPartyShortName,
  getBiliLinkTarget,
  isMobileDevice,
} from '../utils/biliLink'
import GamePickerModal from '../components/GamePickerModal.vue'
import ContributorLeaderboardModal from '../components/ContributorLeaderboardModal.vue'

const items = ref<UnconfirmedDraftItem[]>([])
const months = ref<string[]>([])
const loading = ref(true)
const selectedMonth = ref('')
const minDurSec = ref(0)
const onlyWithThumb = ref(false)

const pickingTarget = ref<UnconfirmedDraftItem | null>(null)
const submittingKey = ref('')
const toastMsg = ref('')
const errorMsg = ref('')
const sessionIdentifiedCount = ref(0)
const lightboxUrl = ref('')

// 社区协作者荣誉榜（B2 ①：嵌入帮认游戏页头部）
const showLeaderboardModal = ref(false)
const leaderboardItems = ref<ContributorLeaderboardItem[]>([])

async function loadLeaderboardPreview(force = false) {
  try {
    const res = await api.getContributorLeaderboard({ force })
    leaderboardItems.value = res.items || []
  } catch {
    // 静默降级，不影响主流程
  }
}

const topContributorsPreview = computed(() => leaderboardItems.value.slice(0, 3))

const isMobile = isMobileDevice()
const canOpenWorkbench = !isMobile
const biliTarget = getBiliLinkTarget()

function itemKey(it: UnconfirmedDraftItem): string {
  return `${it.session_id}:${it.draft_id}`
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

function workbenchBvid(it: UnconfirmedDraftItem): string {
  return it.primary_bvid || it.sources?.[0]?.bvid || ''
}

function workbenchRoute(it: UnconfirmedDraftItem) {
  const bvid = workbenchBvid(it)
  return {
    path: `/workbench/${bvid}`,
    query: {
      draft: it.draft_id,
      t: String(Math.round(it.start_time)),
    },
  }
}

function fallbackBiliHref(it: UnconfirmedDraftItem): string {
  const bvid = workbenchBvid(it)
  if (!bvid) return ''
  return buildBiliVideoLink({
    bvid,
    startSec: Math.round(it.start_time),
  })
}

const monthAndDurFiltered = computed(() => {
  return items.value.filter((it) => {
    if (selectedMonth.value && !String(it.stream_date || '').startsWith(selectedMonth.value)) {
      return false
    }
    if (minDurSec.value > 0 && (it.duration_sec || 0) < minDurSec.value) {
      return false
    }
    return true
  })
})

const filteredItems = computed(() => {
  if (!onlyWithThumb.value) return monthAndDurFiltered.value
  return monthAndDurFiltered.value.filter((it) => Boolean(it.thumb_url))
})

const withThumbCount = computed(() => monthAndDurFiltered.value.filter((it) => Boolean(it.thumb_url)).length)

async function loadDrafts(force = false) {
  errorMsg.value = ''
  const cached = force ? null : api.peekUnconfirmedDraftsCache()
  if (cached) {
    items.value = cached.items || []
    if (cached.months && cached.months.length > 0) {
      months.value = cached.months
    }
    loading.value = false
  } else {
    loading.value = true
  }
  try {
    const res = await api.listUnconfirmedDrafts(undefined, {
      force,
      onRevalidated: (fresh) => {
        items.value = fresh.items || []
        if (fresh.months && fresh.months.length > 0) {
          months.value = fresh.months
        }
      },
    })
    items.value = res.items || []
    if (res.months && res.months.length > 0) {
      months.value = res.months
    }
  } catch (e: any) {
    if (!cached) {
      errorMsg.value = e?.message || '加载待认领片段失败'
      items.value = []
    }
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  loadDrafts(false)
  loadLeaderboardPreview(false)
})

function openPicker(it: UnconfirmedDraftItem) {
  errorMsg.value = ''
  pickingTarget.value = it
}

async function handleSelectGame(game: GameItem) {
  const target = pickingTarget.value
  pickingTarget.value = null
  if (!target) return

  const key = itemKey(target)
  submittingKey.value = key
  errorMsg.value = ''
  try {
    await api.identifyUnconfirmedDraft(target.session_id, target.draft_id, {
      game_id: game.id,
      nickname: getNickname() || undefined,
    })
    items.value = items.value.filter((x) => itemKey(x) !== key)
    sessionIdentifiedCount.value += 1
    loadLeaderboardPreview(true)
    toastMsg.value = `已将 ${target.stream_date}（${formatTimestamp(target.start_time)}~${formatTimestamp(target.end_time)}）认领为《${game.name}》，感谢贡献！`
    window.dispatchEvent(new CustomEvent('biliup-unconfirmed-updated'))
    window.setTimeout(() => {
      if (toastMsg.value.includes(game.name)) toastMsg.value = ''
    }, 5000)
  } catch (e: any) {
    errorMsg.value = e?.message || '提交认领失败，请稍后重试'
  } finally {
    submittingKey.value = ''
  }
}
</script>

<template>
  <div class="max-w-7xl mx-auto px-4 py-6 sm:py-8">
    <!-- 顶部介绍与筛选条 -->
    <div class="rounded-2xl bg-gradient-to-br from-slate-900 via-slate-900 to-violet-950/45 border border-slate-800/90 p-5 sm:p-6 mb-6 shadow-xl">
      <div class="flex flex-col lg:flex-row lg:items-center justify-between gap-4">
        <div>
          <h1 class="text-xl sm:text-2xl font-bold text-white tracking-tight flex items-center gap-2.5">
            <HelpCircle class="w-6 h-6 text-violet-400 shrink-0" />
            <span>帮主播认游戏 · 众包补全计划</span>
            <span class="px-2.5 py-0.5 rounded-full text-xs font-semibold bg-violet-500/20 text-violet-200 border border-violet-500/40">
              待认领 {{ filteredItems.length }} 段
            </span>
          </h1>
          <p class="text-xs sm:text-sm text-slate-400 mt-1">
            对照 4 帧实景预览或点空降核实画面，认出后一键指定游戏。
          </p>
        </div>

        <div
          v-if="sessionIdentifiedCount > 0"
          class="inline-flex items-center gap-2 px-3.5 py-2 rounded-xl bg-emerald-500/15 border border-emerald-500/40 text-emerald-200 text-xs font-semibold shrink-0"
        >
          <PartyPopper class="w-4 h-4 text-emerald-400" />
          <span>本次已成功认领 {{ sessionIdentifiedCount }} 段！</span>
        </div>
      </div>

      <!-- 社区贡献之星激励条（B2 ①） -->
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
            认领 1 个未知游戏片段即可上榜，成为首批社区共建协作者！
          </span>
        </div>
        <button
          @click="showLeaderboardModal = true"
          class="px-3 py-1 rounded-lg bg-amber-500/15 hover:bg-amber-500/25 border border-amber-400/40 text-amber-200 text-xs font-bold transition cursor-pointer shrink-0"
        >
          查看完整荣誉榜 →
        </button>
      </div>

      <!-- 筛选控制行 -->
      <div class="flex flex-wrap items-center justify-between gap-3 mt-4 pt-4 border-t border-slate-800/80">
        <!-- 月份筛选 -->
        <div class="flex flex-wrap items-center gap-1.5">
          <button
            @click="selectedMonth = ''"
            class="px-2.5 py-1 rounded-full text-xs border transition cursor-pointer"
            :class="
              selectedMonth === ''
                ? 'bg-violet-500 text-white border-violet-400 font-semibold'
                : 'bg-slate-950/75 text-slate-300 border-slate-800 hover:border-slate-600'
            "
          >
            全部月份
          </button>
          <button
            v-for="m in months"
            :key="m"
            @click="selectedMonth = selectedMonth === m ? '' : m"
            class="px-2.5 py-1 rounded-full text-xs font-mono border transition cursor-pointer"
            :class="
              selectedMonth === m
                ? 'bg-violet-500 text-white border-violet-400 font-semibold'
                : 'bg-slate-950/75 text-slate-300 border-slate-800 hover:border-slate-600'
            "
          >
            {{ m }}
          </button>
        </div>

        <!-- 时长与预览图筛选 -->
        <div class="flex flex-wrap items-center gap-2 text-xs">
          <div class="flex items-center gap-0.5 bg-slate-950 p-1 rounded-xl border border-slate-800">
            <button
              @click="minDurSec = 0"
              class="px-2.5 py-1 rounded-lg transition cursor-pointer"
              :class="minDurSec === 0 ? 'bg-slate-800 text-violet-300 font-semibold' : 'text-slate-400 hover:text-slate-200'"
            >
              全部时长
            </button>
            <button
              @click="minDurSec = 600"
              class="px-2.5 py-1 rounded-lg transition cursor-pointer"
              :class="minDurSec === 600 ? 'bg-slate-800 text-violet-300 font-semibold' : 'text-slate-400 hover:text-slate-200'"
            >
              ≥10 分钟
            </button>
            <button
              @click="minDurSec = 1800"
              class="px-2.5 py-1 rounded-lg transition cursor-pointer"
              :class="minDurSec === 1800 ? 'bg-slate-800 text-violet-300 font-semibold' : 'text-slate-400 hover:text-slate-200'"
            >
              ≥30 分钟
            </button>
          </div>

          <button
            @click="onlyWithThumb = !onlyWithThumb"
            class="px-3 py-1.5 rounded-xl border transition inline-flex items-center gap-1.5 cursor-pointer"
            :class="
              onlyWithThumb
                ? 'bg-sky-500/20 border-sky-400/50 text-sky-200 font-semibold'
                : 'bg-slate-950/75 border-slate-800 text-slate-400 hover:text-slate-200'
            "
          >
            <ImageIcon class="w-3.5 h-3.5" />
            <span>仅看有预览图 ({{ withThumbCount }})</span>
          </button>
        </div>
      </div>
    </div>

    <!-- Toast 提示 -->
    <div
      v-if="toastMsg"
      class="mb-4 px-4 py-3 rounded-xl bg-emerald-950/80 border border-emerald-500/50 text-emerald-200 text-sm flex items-center justify-between gap-2 shadow-lg"
    >
      <div class="flex items-center gap-2">
        <CheckCircle2 class="w-4 h-4 text-emerald-400 shrink-0" />
        <span>{{ toastMsg }}</span>
      </div>
      <button @click="toastMsg = ''" class="text-emerald-300/70 hover:text-emerald-100 cursor-pointer">
        <X class="w-4 h-4" />
      </button>
    </div>

    <div
      v-if="errorMsg"
      class="mb-4 px-4 py-3 rounded-xl bg-rose-950/80 border border-rose-500/50 text-rose-200 text-sm flex items-center justify-between gap-2"
    >
      <div class="flex items-center gap-2">
        <AlertCircle class="w-4 h-4 text-rose-400 shrink-0" />
        <span>{{ errorMsg }}</span>
      </div>
      <button @click="errorMsg = ''" class="text-rose-300/70 hover:text-rose-100 cursor-pointer">
        <X class="w-4 h-4" />
      </button>
    </div>

    <!-- 加载状态 -->
    <div v-if="loading" class="grid grid-cols-1 lg:grid-cols-2 gap-4">
      <div
        v-for="i in 6"
        :key="i"
        class="h-56 rounded-2xl bg-slate-900/70 border border-slate-800 animate-pulse"
      />
    </div>

    <!-- 空状态 -->
    <div
      v-else-if="filteredItems.length === 0"
      class="rounded-2xl border border-dashed border-slate-800 bg-slate-900/40 p-14 text-center"
    >
      <Sparkles class="w-10 h-10 text-emerald-400 mx-auto mb-3" />
      <h3 class="text-lg font-bold text-slate-200">当前筛选下已全部认领完毕！</h3>
      <p class="text-sm text-slate-400 mt-1">
        感谢每一位火眼金睛的水友，试试切换到其他月份或取消筛选条件看看吧～
      </p>
      <button
        v-if="selectedMonth || minDurSec > 0 || onlyWithThumb"
        @click="selectedMonth = ''; minDurSec = 0; onlyWithThumb = false"
        class="mt-4 px-4 py-2 rounded-xl bg-violet-600 hover:bg-violet-500 text-xs font-semibold text-white cursor-pointer"
      >
        重置筛选条件
      </button>
    </div>

    <!-- 待认领片段卡片列表 -->
    <div v-else class="grid grid-cols-1 lg:grid-cols-2 gap-4">
      <article
        v-for="it in filteredItems"
        :key="itemKey(it)"
        class="rounded-2xl bg-slate-900/90 border border-slate-800/90 hover:border-violet-500/45 transition p-4 flex flex-col gap-3 shadow-md"
      >
        <!-- 4 帧实景预览条 -->
        <div
          v-if="it.thumb_url"
          @click="lightboxUrl = it.thumb_url"
          class="relative rounded-xl overflow-hidden bg-slate-950 border border-slate-800 cursor-zoom-in group"
          title="点击查看大图"
        >
          <img
            :src="it.thumb_url"
            :alt="`${it.stream_date} 直播预览`"
            loading="lazy"
            class="w-full h-24 sm:h-28 object-cover group-hover:scale-[1.015] transition duration-300"
          />
          <span class="absolute bottom-1.5 right-2 px-1.5 py-0.5 rounded bg-black/70 text-[10px] text-slate-200 backdrop-blur-xs">
            4 帧关键实景 · 点击放大
          </span>
        </div>
        <div
          v-else
          class="rounded-xl bg-slate-950/70 border border-dashed border-slate-800 h-20 flex items-center justify-center gap-2 text-xs text-slate-500"
        >
          <ImageIcon class="w-4 h-4" />
          <span>该场次暂无本地预览条，可直接点下方按钮空降 B站查看画面</span>
        </div>

        <!-- 时间与场次信息（点击标题/场次号可直接跳进该场工作台定位到本段） -->
        <div class="space-y-1">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex flex-wrap items-center gap-2 text-xs">
              <RouterLink
                v-if="canOpenWorkbench && workbenchBvid(it)"
                :to="workbenchRoute(it)"
                class="inline-flex items-center gap-1 font-mono font-bold text-sky-300 hover:text-sky-200 hover:underline transition"
                title="进入该场直播工作台并自动定位到该待确认片段"
              >
                <Calendar class="w-3.5 h-3.5" />
                {{ it.stream_date }}
              </RouterLink>
              <span v-else class="inline-flex items-center gap-1 font-mono font-bold text-sky-300">
                <Calendar class="w-3.5 h-3.5" />
                {{ it.stream_date }}
              </span>
              <span class="inline-flex items-center gap-1 font-mono text-slate-200">
                <Clock class="w-3.5 h-3.5 text-amber-400" />
                {{ formatTimestamp(it.start_time) }} ~ {{ formatTimestamp(it.end_time) }}
              </span>
              <span class="px-2 py-0.5 rounded-md bg-violet-500/15 border border-violet-500/30 text-violet-200 font-semibold">
                {{ formatHours(it.duration_sec) }}
              </span>
            </div>
            <RouterLink
              v-if="canOpenWorkbench && workbenchBvid(it)"
              :to="workbenchRoute(it)"
              class="text-[11px] text-slate-400 hover:text-sky-300 font-mono transition"
              title="跳转到该场直播工作台"
            >
              #{{ it.session_id }} ↗
            </RouterLink>
            <span v-else class="text-[11px] text-slate-500 font-mono">#{{ it.session_id }}</span>
          </div>
          <RouterLink
            v-if="canOpenWorkbench && workbenchBvid(it)"
            :to="workbenchRoute(it)"
            class="block text-xs text-slate-400 hover:text-slate-200 truncate transition"
            :title="`点击进入本场工作台：${it.session_title}`"
          >
            {{ it.session_title }}
          </RouterLink>
          <p v-else class="text-xs text-slate-400 truncate" :title="it.session_title">
            {{ it.session_title }}
          </p>
        </div>

        <!-- 操作按钮行：站内本场工作台 + B站各源空降 + 一键认领 -->
        <div class="flex flex-wrap items-center justify-between gap-2 pt-2 border-t border-slate-800/80 mt-auto">
          <div class="flex flex-wrap items-center gap-1.5">
            <RouterLink
              v-if="canOpenWorkbench && workbenchBvid(it)"
              :to="workbenchRoute(it)"
              class="hidden md:inline-flex px-2.5 py-1.5 rounded-lg text-xs font-medium items-center gap-1 transition border bg-indigo-500/15 hover:bg-indigo-500/25 border-indigo-400/40 text-indigo-200"
              title="进入对应场次的时间轴工作台，查看前后雪碧图或重新调整切段边界"
            >
              <Scissors class="w-3.5 h-3.5 text-indigo-300" />
              <span>进本场工作台</span>
            </RouterLink>

            <a
              v-for="src in it.sources"
              :key="`${src.bvid}-${src.page}`"
              :href="sourceJumpHref(src)"
              :target="biliTarget"
              rel="noopener"
              class="px-2.5 py-1.5 rounded-lg text-xs font-medium inline-flex items-center gap-1 transition border"
              :class="
                src.source_type === 'official'
                  ? 'bg-sky-500/15 hover:bg-sky-500/25 border-sky-500/40 text-sky-200'
                  : 'bg-slate-800/80 hover:bg-slate-800 border-slate-700 text-slate-300'
              "
              :title="`${isMobile ? '唤起 B站 App ' : ''}空降至 P${src.page} ${formatTimestamp(src.local_start)}`"
            >
              <Tv v-if="src.source_type === 'official'" class="w-3.5 h-3.5 text-sky-400" />
              <Film v-else class="w-3.5 h-3.5 text-emerald-400" />
              <span>{{ sourceLabel(src) }}</span>
              <ExternalLink class="w-3 h-3 opacity-70" />
            </a>

            <a
              v-if="it.sources.length === 0 && fallbackBiliHref(it)"
              :href="fallbackBiliHref(it)"
              :target="biliTarget"
              rel="noopener"
              class="px-2.5 py-1.5 rounded-lg text-xs font-medium inline-flex items-center gap-1 transition border bg-slate-800/80 hover:bg-slate-800 border-slate-700 text-slate-300"
            >
              <Tv class="w-3.5 h-3.5 text-sky-400" />
              <span>B站空降</span>
              <ExternalLink class="w-3 h-3 opacity-70" />
            </a>

            <!-- 第三方录播来源署名与 UP 主页跳转 -->
            <div
              v-if="extractThirdPartyCredits(it.sources).length > 0"
              class="w-full flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] text-slate-400 pt-0.5"
            >
              <span class="text-slate-500">第三方录播来源：</span>
              <template v-for="(credit, idx) in extractThirdPartyCredits(it.sources)" :key="credit.owner_mid || credit.owner_name">
                <span v-if="idx > 0" class="text-slate-700">·</span>
                <a
                  v-if="credit.space_url"
                  :href="credit.space_url"
                  target="_blank"
                  rel="noopener noreferrer"
                  referrerpolicy="no-referrer"
                  class="inline-flex items-center gap-1 text-sky-300/90 hover:text-sky-200 hover:underline transition"
                >
                  <span>UP {{ credit.owner_name }}</span>
                  <ExternalLink class="w-3 h-3 opacity-75" />
                </a>
                <span v-else class="text-slate-300">UP {{ credit.owner_name }}</span>
              </template>
            </div>
          </div>

          <button
            @click="openPicker(it)"
            :disabled="submittingKey === itemKey(it)"
            class="px-3.5 py-1.5 rounded-xl bg-gradient-to-r from-violet-600 to-sky-600 hover:from-violet-500 hover:to-sky-500 disabled:opacity-60 text-xs font-bold text-white shadow-md shadow-violet-500/20 inline-flex items-center gap-1.5 transition active:scale-95 cursor-pointer"
          >
            <Loader2 v-if="submittingKey === itemKey(it)" class="w-3.5 h-3.5 animate-spin" />
            <CheckCircle2 v-else class="w-3.5 h-3.5" />
            <span>我认识这款游戏！</span>
          </button>
        </div>
      </article>
    </div>

    <!-- 复用 GamePickerModal 搜索/创建目标游戏 -->
    <GamePickerModal
      :open="Boolean(pickingTarget)"
      @close="pickingTarget = null"
      @select="handleSelectGame"
    />

    <!-- 社区协作者荣誉榜弹窗（B2 ①） -->
    <ContributorLeaderboardModal
      :open="showLeaderboardModal"
      @close="showLeaderboardModal = false"
    />

    <!-- 预览条全屏放大查看 -->
    <Teleport to="body">
      <div
        v-if="lightboxUrl"
        class="fixed inset-0 z-50 bg-black/85 backdrop-blur-xs flex items-center justify-center p-4 cursor-zoom-out"
        @click="lightboxUrl = ''"
      >
        <div class="max-w-5xl w-full space-y-2">
          <img
            :src="lightboxUrl"
            alt="放大预览"
            class="w-full rounded-xl border border-slate-700 shadow-2xl"
          />
          <p class="text-center text-xs text-slate-400">点击任意位置关闭预览</p>
        </div>
      </div>
    </Teleport>
  </div>
</template>
