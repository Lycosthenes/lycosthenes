<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, watch } from 'vue'
import { Calendar, Clock, ExternalLink, Play, Sparkles, X, Boxes, Tag, ArrowUpRight } from 'lucide-vue-next'
import type { GameAppearance, GameChildBrief, GameItem } from '../../api/client'
import { formatHours, formatTimestamp } from '../../utils/format'
import {
  buildBiliVideoLink,
  extractThirdPartyCredits,
  getBiliLinkTarget,
  groupPlaybackSources,
  isMobileDevice,
} from '../../utils/biliLink'
import { parsePlatforms, platformBadgeClass, subKindBadge } from '../../utils/gameMeta'
import AppearanceFeedbackPanel from './AppearanceFeedbackPanel.vue'

const props = withDefaults(
  defineProps<{
    game: GameItem
    children: GameChildBrief[]
    subTags: Array<{ tag: string; count: number }>
    appearances: GameAppearance[]
    loading: boolean
    mode?: 'modal' | 'page'
  }>(),
  {
    mode: 'page',
  },
)

const emit = defineEmits<{
  (e: 'close'): void
}>()

const isMobile = isMobileDevice()
const biliTarget = getBiliLinkTarget()

const detailChildFilter = ref<number | 'all' | 'base'>('all')
const detailSubTagFilter = ref<string>('')
const imgFailed = ref(false)
const rootRef = ref<HTMLElement | null>(null)
const listRef = ref<HTMLElement | null>(null)
let heightAnim: Animation | null = null
let listAnim: Animation | null = null

const prefersReducedMotion =
  typeof window !== 'undefined' && typeof window.matchMedia === 'function'
    ? window.matchMedia('(prefers-reduced-motion: reduce)').matches
    : false

// 根据卡片已知场次/切片数量精准预估骨架卡片数，打开首帧就接近最终尺寸
const skeletonCount = computed(() => {
  const est = Math.max(
    props.game.segment_count || 0,
    props.game.ai_draft_count || 0,
    props.game.session_count || 0
  )
  if (est <= 1) return 1
  if (est === 2) return 2
  if (est === 3) return 3
  return 4
})

const expectFilterBar = computed(
  () =>
    (props.game.children_count || 0) > 0 ||
    (props.game.children && props.game.children.length > 0) ||
    (props.game.sub_tags && props.game.sub_tags.length > 0)
)

watch(
  () => props.game.id,
  () => {
    detailChildFilter.value = 'all'
    detailSubTagFilter.value = ''
    imgFailed.value = false
  },
)

watch(
  () => props.game.header_image,
  () => {
    imgFailed.value = false
  },
)

const filteredAppearances = computed(() => {
  return props.appearances.filter((ap) => {
    if (detailChildFilter.value === 'base' && ap.game_id !== props.game.id) {
      return false
    }
    if (typeof detailChildFilter.value === 'number' && ap.game_id !== detailChildFilter.value) {
      return false
    }
    if (detailSubTagFilter.value && ap.sub_tag !== detailSubTagFilter.value) {
      return false
    }
    return true
  })
})

// 零重排 FLIP：仅做 1 次 DOM 测量，用 WAAPI 纯 GPU clip-path 向下平滑舒展弹窗高度，顶部头图纹丝不动
watch(
  [
    () => props.loading,
    () => filteredAppearances.value.length,
    () => props.children.length,
    () => props.subTags.length,
  ],
  async (newVals, oldVals) => {
    if (props.mode !== 'modal' || prefersReducedMotion) return
    const el = rootRef.value
    if (!el || typeof el.animate !== 'function') return
    const prevHeight = el.offsetHeight
    if (prevHeight <= 0) return

    await nextTick()
    const nextEl = rootRef.value
    if (!nextEl) return
    const nextHeight = nextEl.offsetHeight
    const delta = nextHeight - prevHeight

    // 高度向下增长时，用 clip-path 从旧底边平滑扫到新底边（0 次 Layout 重排）
    if (delta > 8) {
      heightAnim?.cancel()
      heightAnim = nextEl.animate(
        [
          { clipPath: `inset(0 0 ${Math.round(delta)}px 0 round 16px)` },
          { clipPath: 'inset(0 0 0px 0 round 16px)' },
        ],
        {
          duration: Math.min(300, Math.max(190, Math.round(160 + delta * 0.28))),
          easing: 'cubic-bezier(0.22, 1, 0.36, 1)',
        }
      )
      heightAnim.onfinish = () => {
        heightAnim = null
      }
    }

    // 加载态结束切到真实场次时，列表做轻量 GPU 浮入过渡
    const wasLoading = oldVals?.[0] === true
    const nowLoaded = newVals[0] === false
    if (wasLoading && nowLoaded && listRef.value && typeof listRef.value.animate === 'function') {
      listAnim?.cancel()
      listAnim = listRef.value.animate(
        [
          { opacity: 0, transform: 'translate3d(0, 8px, 0)' },
          { opacity: 1, transform: 'translate3d(0, 0, 0)' },
        ],
        {
          duration: 210,
          easing: 'cubic-bezier(0.22, 1, 0.36, 1)',
        }
      )
      listAnim.onfinish = () => {
        listAnim = null
      }
    }
  },
  { flush: 'pre' }
)

onUnmounted(() => {
  heightAnim?.cancel()
  listAnim?.cancel()
})

const totalDurationSec = computed(() => {
  if (props.game.total_duration_sec && props.game.total_duration_sec > 0) {
    return props.game.total_duration_sec
  }
  return props.appearances.reduce((acc, ap) => acc + Math.max(0, ap.end_time - ap.start_time), 0)
})

const sessionCount = computed(() => {
  if (props.game.session_count && props.game.session_count > 0) {
    return props.game.session_count
  }
  return new Set(props.appearances.map((a) => a.session_id || a.stream_date)).size
})

const allThirdPartyCredits = computed(() => {
  const flat = filteredAppearances.value.flatMap((ap) => ap.sources || [])
  return extractThirdPartyCredits(flat)
})
</script>

<template>
  <div
    ref="rootRef"
    :class="
      mode === 'modal'
        ? 'game-modal-panel w-full max-w-3xl rounded-2xl bg-slate-900 border border-slate-800 shadow-2xl overflow-hidden max-h-[88vh] flex flex-col'
        : 'rounded-2xl bg-slate-900 border border-slate-800/90 shadow-xl overflow-hidden flex flex-col'
    "
  >
    <!-- 顶部海报头图 -->
    <div
      class="relative bg-slate-950 shrink-0"
      :class="mode === 'modal' ? 'h-40 sm:h-48' : 'h-44 sm:h-56'"
    >
      <img
        v-if="game.header_image && !imgFailed"
        :src="game.header_image"
        :alt="game.name"
        decoding="async"
        @error="imgFailed = true"
        class="w-full h-full object-cover opacity-55"
      />
      <div
        v-else
        class="w-full h-full opacity-40"
        :style="{ backgroundColor: game.color || '#1e3a8a' }"
      />
      <div class="absolute inset-0 bg-gradient-to-t from-slate-900 via-slate-900/65 to-transparent" />

      <div v-if="mode === 'modal'" class="absolute top-4 right-4 flex items-center gap-2">
        <RouterLink
          :to="`/games/${game.id}`"
          title="独立详情页打开"
          class="px-2.5 h-8 rounded-full bg-slate-950/75 text-slate-300 hover:text-white text-xs inline-flex items-center gap-1 border border-slate-700/70 transition"
        >
          <span>详情页</span>
          <ArrowUpRight class="w-3.5 h-3.5" />
        </RouterLink>
        <button
          @click="emit('close')"
          aria-label="关闭"
          class="w-8 h-8 rounded-full bg-slate-950/75 text-slate-300 hover:text-white flex items-center justify-center cursor-pointer border border-slate-700/70"
        >
          <X class="w-4 h-4" />
        </button>
      </div>

      <div
        class="absolute bottom-4 flex items-end justify-between gap-4"
        :class="mode === 'modal' ? 'left-6 right-6' : 'left-4 right-4 sm:left-6 sm:right-6'"
      >
        <div class="min-w-0">
          <div v-if="game.parent" class="text-xs text-emerald-300 mb-0.5">
            隶属 {{ game.parent.name }} · {{ subKindBadge(game.sub_kind) }}
          </div>
          <h1
            v-if="mode === 'page'"
            class="text-xl sm:text-2xl font-bold text-white leading-snug break-words"
          >
            {{ game.name }}
          </h1>
          <h2 v-else class="text-xl sm:text-2xl font-bold text-white leading-snug">
            {{ game.name }}
          </h2>
          <div class="text-xs text-slate-300 mt-1.5 flex flex-wrap items-center gap-2">
            <span
              v-for="pf in parsePlatforms(game.platforms, game.steam_appid)"
              :key="pf"
              class="px-2 py-0.5 rounded border text-[10px] font-semibold"
              :class="platformBadgeClass(pf)"
            >
              {{ pf }}
            </span>
            <span v-if="game.name_en && game.name_en !== game.name" class="text-slate-300/90">
              {{ game.name_en }}
            </span>
            <span v-if="game.release_date">发行于 {{ game.release_date }}</span>
            <a
              v-if="game.steam_appid"
              :href="`https://store.steampowered.com/app/${game.steam_appid}`"
              target="_blank"
              rel="noopener noreferrer"
              referrerpolicy="no-referrer"
              class="text-sky-400 hover:underline inline-flex items-center gap-1"
            >
              Steam 商店页 <ExternalLink class="w-3 h-3" />
            </a>
            <a
              v-if="game.bangumi_id"
              :href="`https://bgm.tv/subject/${game.bangumi_id}`"
              target="_blank"
              rel="noopener noreferrer"
              referrerpolicy="no-referrer"
              class="text-indigo-300 hover:underline inline-flex items-center gap-1"
            >
              Bangumi 条目 <ExternalLink class="w-3 h-3" />
            </a>
          </div>
        </div>
      </div>
    </div>

    <!-- 详情页汇总统计条（手机端一眼看到总时长 / 场次 / 段数） -->
    <div
      v-if="mode === 'page'"
      class="px-4 sm:px-6 py-3 bg-slate-950/60 border-b border-slate-800/80 flex flex-wrap items-center justify-between gap-2 text-xs text-slate-300"
    >
      <div class="flex flex-wrap items-center gap-3">
        <span class="inline-flex items-center gap-1 font-semibold text-slate-100">
          <Clock class="w-3.5 h-3.5 text-sky-400" />
          累计 {{ formatHours(totalDurationSec) }}
        </span>
        <span class="text-slate-400">
          共 <strong class="text-slate-200">{{ sessionCount }}</strong> 场 ·
          <strong class="text-sky-400">{{ appearances.length }}</strong> 段切片
        </span>
      </div>
      <div v-if="game.genres" class="flex flex-wrap gap-1">
        <span
          v-for="tag in game.genres.split(',').slice(0, 4)"
          :key="tag"
          class="px-2 py-0.5 rounded bg-slate-800 text-[11px] text-slate-300"
        >
          {{ tag }}
        </span>
      </div>
    </div>

    <!-- 子整合包/衍生模式 & 快捷玩法模式标签筛选条（加载态下按预期提前占位，防止高度突变） -->
    <div
      v-if="children.length > 0 || subTags.length > 0"
      class="py-3 bg-slate-950/80 border-b border-slate-800 space-y-2 shrink-0"
      :class="mode === 'modal' ? 'px-6' : 'px-4 sm:px-6'"
    >
      <div v-if="children.length > 0" class="flex flex-wrap items-center gap-1.5 text-xs">
        <span class="text-slate-400 inline-flex items-center gap-1 mr-1">
          <Boxes class="w-3.5 h-3.5 text-emerald-400" /> 整合包/子项：
        </span>
        <button
          @click="detailChildFilter = 'all'"
          class="px-2.5 py-1 rounded-full transition cursor-pointer"
          :class="
            detailChildFilter === 'all'
              ? 'bg-emerald-500 text-slate-950 font-bold'
              : 'bg-slate-800 text-slate-300 hover:bg-slate-700'
          "
        >
          全部 ({{ appearances.length }})
        </button>
        <button
          @click="detailChildFilter = 'base'"
          class="px-2.5 py-1 rounded-full transition cursor-pointer"
          :class="
            detailChildFilter === 'base'
              ? 'bg-emerald-500 text-slate-950 font-bold'
              : 'bg-slate-800 text-slate-300 hover:bg-slate-700'
          "
        >
          {{ game.name }} 本体
        </button>
        <button
          v-for="ch in children"
          :key="ch.id"
          @click="detailChildFilter = ch.id"
          class="px-2.5 py-1 rounded-full transition cursor-pointer"
          :class="
            detailChildFilter === ch.id
              ? 'bg-emerald-500 text-slate-950 font-bold'
              : 'bg-slate-800 text-emerald-200 hover:bg-slate-700'
          "
        >
          ↳ {{ ch.name }} ({{ ch.segment_count }})
        </button>
      </div>

      <div v-if="subTags.length > 0" class="flex flex-wrap items-center gap-1.5 text-xs">
        <span class="text-slate-400 inline-flex items-center gap-1 mr-1">
          <Tag class="w-3.5 h-3.5 text-sky-400" /> 玩法模式：
        </span>
        <button
          @click="detailSubTagFilter = ''"
          class="px-2.5 py-1 rounded-full transition cursor-pointer"
          :class="
            detailSubTagFilter === ''
              ? 'bg-sky-500 text-white font-semibold'
              : 'bg-slate-800 text-slate-300 hover:bg-slate-700'
          "
        >
          全部模式
        </button>
        <button
          v-for="st in subTags"
          :key="st.tag"
          @click="detailSubTagFilter = detailSubTagFilter === st.tag ? '' : st.tag"
          class="px-2.5 py-1 rounded-full transition cursor-pointer"
          :class="
            detailSubTagFilter === st.tag
              ? 'bg-sky-500 text-white font-semibold'
              : 'bg-slate-800 text-sky-200 hover:bg-slate-700'
          "
        >
          #{{ st.tag }} ({{ st.count }})
        </button>
      </div>
    </div>

    <!-- 预估筛选条骨架占位（仅冷缓存加载且卡片已知含子项/模式标签时出现） -->
    <div
      v-else-if="loading && expectFilterBar"
      class="py-3 bg-slate-950/80 border-b border-slate-800 shrink-0 flex items-center gap-2 animate-pulse"
      :class="mode === 'modal' ? 'px-6' : 'px-4 sm:px-6'"
    >
      <div class="h-5 w-20 rounded bg-slate-800/80" />
      <div class="h-6 w-16 rounded-full bg-slate-800/90" />
      <div class="h-6 w-20 rounded-full bg-slate-800/75" />
      <div class="h-6 w-16 rounded-full bg-slate-800/75" />
    </div>

    <!-- 出场场次 & 多源空降列表 -->
    <div
      ref="listRef"
      class="space-y-3.5"
      :class="mode === 'modal' ? 'flex-1 overflow-y-auto p-6' : 'p-4 sm:p-6'"
    >
      <!-- 按已知场次数渲染精准骨架卡，避免弹窗从一行字突然暴涨 -->
      <template v-if="loading">
        <div
          v-for="n in skeletonCount"
          :key="'sk-' + n"
          class="p-3.5 sm:p-4 rounded-xl bg-slate-950/75 border border-slate-800/90 space-y-3 animate-pulse"
        >
          <div class="flex items-center justify-between gap-2">
            <div class="flex items-center gap-2">
              <div class="h-3.5 w-24 rounded bg-slate-800" />
              <div class="h-3.5 w-32 rounded bg-slate-800/80" />
            </div>
            <div class="h-3 w-16 rounded bg-slate-800/60 hidden sm:block" />
          </div>
          <div class="flex items-center gap-3">
            <div class="h-3.5 w-16 rounded bg-slate-800/70 shrink-0" />
            <div class="h-8 w-44 rounded-lg bg-slate-800/85" />
          </div>
          <div class="pt-2.5 border-t border-slate-800/60 flex items-center gap-2.5">
            <div class="h-3.5 w-24 rounded bg-slate-800/65 shrink-0" />
            <div class="h-7 w-28 rounded-md bg-slate-800/75" />
            <div class="h-7 w-28 rounded-md bg-slate-800/75" />
          </div>
        </div>
      </template>
      <div v-else-if="filteredAppearances.length === 0" class="text-center py-10 text-sm text-slate-400">
        暂无符合条件的已采纳直播时间段记录
      </div>

      <div
        v-for="ap in filteredAppearances"
        :key="ap.segment_uuid"
        class="p-3.5 sm:p-4 rounded-xl bg-slate-950/75 border border-slate-800 hover:border-slate-700/90 space-y-3 transition"
      >
        <!-- 场次元信息栏（精简去噪） -->
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-1.5 sm:gap-2 flex-wrap">
            <span class="text-xs font-semibold text-slate-100 inline-flex items-center gap-1">
              <Calendar class="w-3.5 h-3.5 text-sky-400" />
              {{ ap.stream_date }}
            </span>

            <span class="text-xs font-mono text-sky-400/95">
              {{ formatTimestamp(ap.start_time) }} ~ {{ formatTimestamp(ap.end_time) }}
              <span class="text-slate-400">({{ formatHours(ap.end_time - ap.start_time) }})</span>
            </span>

            <span
              v-if="ap.game_id !== game.id"
              class="px-2 py-0.5 rounded text-[11px] bg-emerald-500/20 text-emerald-300 border border-emerald-500/35 font-medium"
            >
              ↳ {{ ap.game_name }}
            </span>

            <span
              v-if="ap.sub_tag"
              class="px-2 py-0.5 rounded text-[11px] bg-indigo-500/20 text-indigo-200 border border-indigo-500/35 font-medium"
            >
              #{{ ap.sub_tag }}
            </span>

            <span
              v-if="ap.is_ai"
              class="px-2 py-0.5 rounded text-[11px] bg-violet-500/20 text-violet-200 border border-violet-400/45 font-medium inline-flex items-center gap-1"
            >
              <Sparkles class="w-3 h-3" />
              {{ ap.is_ai_draft ? 'AI 识别草稿' : 'AI 打标' }}
            </span>

            <span
              v-if="!ap.has_official && ap.has_third_party"
              class="px-1.5 py-0.5 rounded text-[10px] bg-amber-500/15 text-amber-300 border border-amber-500/30"
            >
              无官方回放
            </span>

            <span v-if="ap.note" class="text-xs text-amber-300">· {{ ap.note }}</span>
          </div>

          <RouterLink
            v-if="ap.primary_bvid && !isMobile"
            :to="`/workbench/${ap.primary_bvid}`"
            class="hidden md:inline text-xs text-slate-400 hover:text-sky-400 shrink-0"
          >
            进入时间轴 →
          </RouterLink>
        </div>

        <!-- 片源分层：官方回放（高亮主入口） + 第三方录播（按 UP 归行，行首直达 UP 主页） -->
        <template v-for="grouped in [groupPlaybackSources(ap.sources)]" :key="`${ap.segment_uuid}-sources`">
          <!-- 1. 官方回放区 -->
          <div
            v-if="grouped.official.length > 0"
            class="flex flex-col sm:flex-row sm:items-center gap-1.5 sm:gap-3"
          >
            <span class="sm:w-20 shrink-0 inline-flex items-center gap-1.5 text-[11px] font-medium text-emerald-400">
              <span class="w-1.5 h-1.5 rounded-full bg-emerald-400 shrink-0" />
              官方回放
            </span>
            <div class="flex flex-wrap items-center gap-2 flex-1">
              <a
                v-for="(src, idx) in grouped.official"
                :key="src.bvid"
                :href="
                  buildBiliVideoLink({
                    bvid: src.bvid,
                    aid: src.aid,
                    cid: src.cid,
                    page: src.page,
                    startSec: src.local_start,
                    fallbackWebUrl: src.jump_url,
                  })
                "
                :target="biliTarget"
                rel="noopener noreferrer"
                referrerpolicy="no-referrer"
                class="px-3.5 py-2 sm:py-1.5 rounded-lg text-xs font-semibold inline-flex items-center gap-1.5 transition bg-emerald-600 hover:bg-emerald-500 active:bg-emerald-700 text-white shadow-sm shadow-emerald-600/25"
                :class="mode === 'page' && grouped.official.length === 1 ? 'w-full sm:w-auto justify-center sm:justify-start' : ''"
                :title="`前往官方回放 ${src.bvid} P${src.page} ${formatTimestamp(src.local_start)}`"
              >
                <Play class="w-3.5 h-3.5 fill-current shrink-0" />
                <span>{{ grouped.official.length > 1 ? `立即观看 (${idx + 1})` : '立即观看' }}</span>
                <span class="font-mono text-[11px] opacity-90">
                  · P{{ src.page }} {{ formatTimestamp(src.local_start) }}
                </span>
                <span
                  v-if="isMobile"
                  class="px-1 py-0.5 rounded bg-black/25 text-[10px] leading-none font-semibold"
                >
                  App
                </span>
                <span v-if="src.clipped_head" class="text-[10px] opacity-80">(开头切入)</span>
              </a>
            </div>
          </div>

          <!-- 2. 第三方录播区（按 UP 主分行） -->
          <div
            v-if="grouped.thirdPartyGroups.length > 0"
            class="space-y-1.5"
            :class="grouped.official.length > 0 ? 'pt-2.5 border-t border-slate-800/70' : ''"
          >
            <div class="text-[11px] font-medium text-slate-500 flex items-center justify-between gap-2">
              <span class="inline-flex items-center gap-1.5">
                <span class="w-1.5 h-1.5 rounded-full bg-sky-400/80 shrink-0" />
                第三方录播
              </span>
              <span class="text-[10px] text-slate-600 hidden sm:inline">点击 UP 名称可前往 B站主页</span>
            </div>

            <div class="space-y-1.5">
              <div
                v-for="group in grouped.thirdPartyGroups"
                :key="group.key"
                class="flex flex-col sm:flex-row sm:items-center gap-1.5 sm:gap-3 px-2.5 py-2 rounded-lg bg-slate-900/70 border border-slate-800/75"
              >
                <!-- UP 署名 + 主页外链 -->
                <div class="sm:w-36 shrink-0 flex items-center justify-between sm:justify-start gap-1.5 min-w-0">
                  <a
                    v-if="group.space_url"
                    :href="group.space_url"
                    target="_blank"
                    rel="noopener noreferrer"
                    referrerpolicy="no-referrer"
                    class="inline-flex items-center gap-1 text-xs font-medium text-slate-200 hover:text-sky-300 hover:underline min-w-0 transition"
                    :title="`前往第三方录播 UP「${group.owner_name}」的 B站主页`"
                  >
                    <span class="truncate">{{ group.owner_name }}</span>
                    <ExternalLink class="w-3 h-3 shrink-0 text-slate-500" />
                  </a>
                  <span v-else class="text-xs font-medium text-slate-300 truncate">{{ group.owner_name }}</span>
                </div>

                <!-- 该 UP 的纯净/弹幕版本播放按钮 -->
                <div
                  class="gap-1.5 flex-1"
                  :class="group.items.length > 1 ? 'grid grid-cols-2 sm:flex sm:flex-wrap sm:items-center' : 'flex flex-wrap items-center'"
                >
                  <a
                    v-for="src in group.items"
                    :key="src.bvid"
                    :href="
                      buildBiliVideoLink({
                        bvid: src.bvid,
                        aid: src.aid,
                        cid: src.cid,
                        page: src.page,
                        startSec: src.local_start,
                        fallbackWebUrl: src.jump_url,
                      })
                    "
                    :target="biliTarget"
                    rel="noopener noreferrer"
                    referrerpolicy="no-referrer"
                    class="px-2.5 py-1.5 rounded-md text-xs font-medium inline-flex items-center justify-center sm:justify-start gap-1.5 transition"
                    :class="
                      src.variant === 'clean'
                        ? 'bg-sky-500/12 hover:bg-sky-500/22 active:bg-sky-500/30 text-sky-200 border border-sky-500/35'
                        : 'bg-amber-500/10 hover:bg-amber-500/20 active:bg-amber-500/28 text-amber-200 border border-amber-500/30'
                    "
                    :title="`${group.owner_name} · ${src.variant === 'clean' ? '纯净流' : '弹幕SC版'} · ${src.bvid} P${src.page} ${formatTimestamp(src.local_start)}`"
                  >
                    <Play class="w-3 h-3 fill-current shrink-0" />
                    <span class="shrink-0">{{ src.variant === 'clean' ? '纯净版' : '弹幕版' }}</span>
                    <span class="font-mono text-[11px] opacity-80 truncate">
                      P{{ src.page }} {{ formatTimestamp(src.local_start) }}
                    </span>
                    <span
                      v-if="isMobile"
                      class="px-1 py-0.5 rounded bg-black/25 text-[9px] leading-none font-semibold shrink-0"
                    >
                      App
                    </span>
                    <span v-if="src.clipped_head" class="text-[10px] opacity-75 shrink-0">(开头)</span>
                  </a>
                </div>
              </div>
            </div>
          </div>
        </template>

        <!-- 公开观众纠错 / 避坑反馈（所有人可见、可点同感+1、可随时补充） -->
        <AppearanceFeedbackPanel :appearance="ap" />
      </div>

      <!-- 本游戏第三方录播汇总致谢 -->
      <div
        v-if="!loading && allThirdPartyCredits.length > 0"
        class="px-3.5 py-2.5 rounded-xl bg-slate-950/50 border border-slate-800/70 flex flex-wrap items-center justify-between gap-2 text-[11px] text-slate-400"
      >
        <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
          <span class="text-slate-500">本页第三方录播由以下 B站 UP 主录制留档：</span>
          <template v-for="(credit, idx) in allThirdPartyCredits" :key="credit.owner_mid || credit.owner_name">
            <span v-if="idx > 0" class="text-slate-700">·</span>
            <a
              v-if="credit.space_url"
              :href="credit.space_url"
              target="_blank"
              rel="noopener noreferrer"
              referrerpolicy="no-referrer"
              class="inline-flex items-center gap-1 text-sky-300 hover:text-sky-200 hover:underline font-medium"
            >
              <span>{{ credit.owner_name }}</span>
              <ExternalLink class="w-3 h-3 opacity-80" />
            </a>
            <span v-else class="text-slate-300">{{ credit.owner_name }}</span>
          </template>
        </div>
        <span class="text-slate-500">点击直达 UP 主页</span>
      </div>
    </div>
  </div>
</template>
