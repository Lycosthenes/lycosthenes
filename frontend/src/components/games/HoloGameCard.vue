<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { Sparkles, Boxes, Calendar, Play } from 'lucide-vue-next'
import { api, type GameItem } from '../../api/client'
import { formatHours } from '../../utils/format'
import { getGameRarity, parsePlatforms, subKindBadge } from '../../utils/gameMeta'
import { getGameWatchRecord } from '../../utils/watchHistory'

const props = defineProps<{
  game: GameItem
}>()

const emit = defineEmits<{
  (e: 'select', game: GameItem): void
}>()

const cardRef = ref<HTMLElement | null>(null)
const imgFailed = ref(false)

watch(
  () => props.game.header_image,
  () => {
    imgFailed.value = false
  }
)

const rarity = computed(() => getGameRarity(props.game.total_duration_sec))
const watchRecord = computed(() => getGameWatchRecord(props.game.id))
const platforms = computed(() => parsePlatforms(props.game.platforms, props.game.steam_appid).slice(0, 2))

const genres = computed(() =>
  (props.game.genres || '')
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean)
    .slice(0, 2)
)

const subTags = computed(() => (props.game.sub_tags || []).slice(0, 2))

const activeChildren = computed(() =>
  (props.game.children || []).filter((x) => x.segment_count > 0).slice(0, 1)
)

// 底部时长能量微条进度（对应当前稀有度档位）
const masteryProgress = computed(() => {
  const h = (props.game.total_duration_sec || 0) / 3600
  if (h >= 100) return 100
  if (h >= 25) return Math.round(50 + ((h - 25) / 75) * 50)
  if (h >= 5) return Math.round(25 + ((h - 5) / 20) * 75)
  return Math.max(8, Math.round((h / 5) * 100))
})

const masteryTooltip = computed(() => {
  const h = (props.game.total_duration_sec || 0) / 3600
  if (h >= 100) return `★ 传说级藏品（累计 ${h.toFixed(1)} 小时）`
  if (h >= 25) return `◆ 史诗级 · 距传说还差 ${(100 - h).toFixed(1)} 小时`
  if (h >= 5) return `● 稀有级 · 距史诗还差 ${(25 - h).toFixed(1)} 小时`
  return `○ 体验级 · 距稀有还差 ${(5 - h).toFixed(1)} 小时`
})

const isTouchOnly =
  typeof window !== 'undefined' && typeof window.matchMedia === 'function'
    ? window.matchMedia('(hover: none)').matches
    : false

// 轻盈 3D 倾斜 + 炫彩全息扫光：全程绕开 Vue 响应式，使用缓存 rect + rAF + 原生 CSS 变量
let cachedRect: DOMRect | null = null
let rafId = 0
let prefetchTimer: number | undefined
let pendingX = 0
let pendingY = 0

function schedulePrefetchDetail() {
  if (api.peekGameDetailCache(props.game.id)) return
  clearTimeout(prefetchTimer)
  prefetchTimer = window.setTimeout(() => {
    prefetchTimer = undefined
    if (!api.peekGameDetailCache(props.game.id)) {
      void api.getGameDetail(props.game.id).catch(() => {})
    }
  }, 150)
}

function onPointerEnter(e: PointerEvent) {
  if (isTouchOnly || e.pointerType === 'touch') return
  const el = cardRef.value
  if (!el) return
  cachedRect = el.getBoundingClientRect()
  el.classList.add('is-hovered')
  pendingX = e.clientX
  pendingY = e.clientY
  scheduleFrame()
  schedulePrefetchDetail()
}

function onPointerMove(e: PointerEvent) {
  if (isTouchOnly || e.pointerType === 'touch' || !cachedRect) return
  pendingX = e.clientX
  pendingY = e.clientY
  scheduleFrame()
}

function scheduleFrame() {
  if (rafId) return
  rafId = window.requestAnimationFrame(() => {
    rafId = 0
    const el = cardRef.value
    if (!el || !cachedRect) return
    const px = Math.max(0, Math.min(1, (pendingX - cachedRect.left) / Math.max(1, cachedRect.width)))
    const py = Math.max(0, Math.min(1, (pendingY - cachedRect.top) / Math.max(1, cachedRect.height)))
    const nx = (px - 0.5) * 2
    const ny = (py - 0.5) * 2
    const rx = (-ny * 2.4).toFixed(2)
    const ry = (nx * 2.9).toFixed(2)

    el.style.setProperty('--mx', `${(px * 100).toFixed(1)}%`)
    el.style.setProperty('--my', `${(py * 100).toFixed(1)}%`)
    el.style.setProperty('--nx', nx.toFixed(3))
    el.style.setProperty('--ny', ny.toFixed(3))
    el.style.setProperty('--rx', `${rx}deg`)
    el.style.setProperty('--ry', `${ry}deg`)
    el.style.setProperty('--foil-x', `${(50 + nx * 40).toFixed(1)}%`)
    el.style.setProperty('--foil-y', `${(50 + ny * 40).toFixed(1)}%`)
  })
}

function onPointerLeave() {
  clearTimeout(prefetchTimer)
  prefetchTimer = undefined
  if (rafId) {
    cancelAnimationFrame(rafId)
    rafId = 0
  }
  cachedRect = null
  const el = cardRef.value
  if (!el) return
  el.classList.remove('is-hovered')
  el.style.removeProperty('--rx')
  el.style.removeProperty('--ry')
  el.style.removeProperty('--nx')
  el.style.removeProperty('--ny')
}

onUnmounted(() => {
  clearTimeout(prefetchTimer)
  if (rafId) cancelAnimationFrame(rafId)
})
</script>

<template>
  <article
    ref="cardRef"
    @click="emit('select', game)"
    @pointerenter="onPointerEnter"
    @pointermove="onPointerMove"
    @pointerleave="onPointerLeave"
    class="holo-card group relative rounded-2xl cursor-pointer flex flex-col select-none"
    :class="`rarity-${rarity.key}`"
  >
    <!-- 纯中性深黑悬浮投影层：无外圈彩光，仅 GPU opacity 过渡 -->
    <div class="holo-card-shadow pointer-events-none absolute inset-0 rounded-2xl" aria-hidden="true" />

    <!-- 主体卡面（纯中性细边 + 零 backdrop-blur） -->
    <div class="holo-card-surface relative z-10 flex-1 flex flex-col rounded-2xl overflow-hidden bg-[#090d16] border">
      <!-- 悬停卡面内部炫彩全息扫光 + 细腻光泽点 -->
      <div class="holo-card-foil pointer-events-none absolute inset-0 z-20" aria-hidden="true" />
      <div class="holo-card-glare pointer-events-none absolute inset-0 z-20" aria-hidden="true" />

      <!-- 1. 完整 460:215 原画海报（左右 0% 裁切）+ 底边暗影压标题 -->
      <div class="relative aspect-[460/215] bg-[#090d16] overflow-hidden shrink-0">
        <img
          v-if="game.header_image && !imgFailed"
          :src="game.header_image"
          :alt="game.name"
          loading="lazy"
          decoding="async"
          @error="imgFailed = true"
          class="w-full h-full object-cover transition-transform duration-500 ease-out group-hover:scale-[1.05]"
        />
        <div
          v-else
          class="w-full h-full flex items-center justify-center text-base font-bold text-white/90 px-4 text-center"
          :style="{ backgroundColor: game.color || '#1e293b' }"
        >
          {{ game.name }}
        </div>

        <!-- 顶部轻暗角 + 底部无缝溶黑过渡带 -->
        <div class="pointer-events-none absolute inset-x-0 top-0 h-10 bg-gradient-to-b from-black/45 to-transparent" />
        <div class="pointer-events-none absolute inset-x-0 bottom-0 h-16 bg-gradient-to-t from-[#090d16] via-[#090d16]/75 to-transparent" />

        <!-- 左上角：稀有度铭牌 + AI 标识 -->
        <div class="holo-card-parallax absolute top-2 left-2.5 z-10 flex items-center gap-1.5">
          <span
            class="px-2 py-0.5 rounded-full border text-[10px] font-bold tracking-wide"
            :class="rarity.badgeClass"
          >
            {{ rarity.short }}
          </span>
          <span
            v-if="game.has_ai_tags"
            class="px-1.5 py-0.5 rounded-full bg-slate-950/90 text-[10px] font-semibold text-violet-200 border border-white/12 inline-flex items-center gap-0.5"
            :title="game.ai_draft_count ? `含 ${game.ai_draft_count} 条 AI 自动识别切片` : '含 AI 自动打标切片'"
          >
            <Sparkles class="w-2.5 h-2.5 text-violet-300" />
            <span>AI</span>
          </span>
        </div>

        <!-- 右上角：上次观看本地徽标 / 子项归属 -->
        <div
          v-if="watchRecord || (game.children_count && game.children_count > 0) || game.parent"
          class="absolute top-2 right-2.5 z-10 flex items-center gap-1 max-w-[62%]"
        >
          <span
            v-if="watchRecord"
            class="px-1.5 py-0.5 rounded bg-sky-950/92 text-[10px] font-semibold text-sky-200 border border-sky-400/45 inline-flex items-center gap-0.5 shrink-0 shadow-sm"
            :title="`上次看到 ${watchRecord.last_stream_date}`"
          >
            <Play class="w-2.5 h-2.5 fill-current text-sky-300" />
            <span class="font-mono">{{ watchRecord.last_stream_date.slice(5) }}</span>
          </span>
          <span
            v-if="game.children_count && game.children_count > 0"
            class="px-1.5 py-0.5 rounded bg-slate-950/88 text-[10px] font-medium text-emerald-300 border border-white/12 inline-flex items-center gap-0.5 shrink-0"
          >
            <Boxes class="w-2.5 h-2.5" />{{ game.children_count }}子项
          </span>
          <span
            v-else-if="game.parent"
            class="px-1.5 py-0.5 rounded bg-slate-950/88 text-[10px] text-emerald-300 border border-white/12 truncate"
            :title="`${game.parent.name} · ${subKindBadge(game.sub_kind)}`"
          >
            {{ game.parent.name }}·{{ subKindBadge(game.sub_kind) }}
          </span>
        </div>

        <!-- 封面最底暗边：左侧直接落标题，右侧精简平台 -->
        <div class="absolute inset-x-3 bottom-1.5 z-10 flex items-end justify-between gap-2">
          <h3
            class="font-bold text-[14.5px] leading-tight text-white drop-shadow truncate min-w-0 flex-1"
            :title="game.name"
          >
            {{ game.name }}
          </h3>
          <div v-if="platforms.length > 0" class="flex items-center gap-1 shrink-0">
            <span
              v-for="pf in platforms"
              :key="pf"
              class="px-1.5 py-0.5 rounded bg-slate-950/88 text-[9.5px] font-medium text-slate-200 border border-white/12"
            >
              {{ pf }}
            </span>
          </div>
        </div>
      </div>

      <!-- 2. 极紧凑深黑底栏：单行标签 + 能量微条 + 时长/场次/日期 -->
      <div class="px-3 pt-1.5 pb-2.5 flex-1 flex flex-col justify-between gap-1.5 bg-[#090d16]">
        <div class="h-[19px] flex items-center gap-1 overflow-hidden flex-nowrap">
          <template v-if="genres.length > 0 || subTags.length > 0 || activeChildren.length > 0">
            <span
              v-for="tag in genres"
              :key="'g-' + tag"
              class="px-1.5 py-0.2 rounded bg-white/[0.07] text-[10px] text-slate-300 shrink-0 whitespace-nowrap"
            >
              {{ tag }}
            </span>
            <span
              v-for="st in subTags"
              :key="'st-' + st"
              class="px-1.5 py-0.2 rounded bg-sky-500/16 text-[10px] text-sky-300 shrink-0 whitespace-nowrap"
            >
              #{{ st }}
            </span>
            <span
              v-for="ch in activeChildren"
              :key="'ch-' + ch.id"
              class="px-1.5 py-0.2 rounded bg-emerald-500/16 text-[10px] text-emerald-300 truncate min-w-0"
            >
              ↳ {{ ch.name }}
            </span>
          </template>
          <span v-else-if="game.name_en" class="text-[10.5px] text-slate-500 truncate">
            {{ game.name_en }}
          </span>
          <span v-else class="text-[10.5px] text-slate-600">直播游玩藏品</span>
        </div>

        <div
          class="h-[2px] w-full rounded-full bg-white/[0.08] overflow-hidden"
          :title="masteryTooltip"
        >
          <div class="holo-card-bar h-full rounded-full" :style="{ width: `${masteryProgress}%` }" />
        </div>

        <div class="flex items-center justify-between gap-2 text-xs">
          <span class="inline-flex items-center gap-1.5 text-slate-100 font-bold tabular-nums">
            <span class="holo-card-dot w-1.5 h-1.5 rounded-full shrink-0" />
            <span>{{ formatHours(game.total_duration_sec || 0) }}</span>
          </span>
          <div class="flex items-center gap-2 text-[11px] text-slate-400 tabular-nums shrink-0">
            <span>{{ game.session_count || 0 }}场·{{ game.segment_count || 0 }}段</span>
            <span
              v-if="game.last_stream_date"
              class="hidden sm:inline-flex items-center gap-0.5 text-slate-500 font-mono"
              :title="`最近直播：${game.last_stream_date}`"
            >
              <Calendar class="w-2.5 h-2.5" />{{ game.last_stream_date.slice(5) }}
            </span>
          </div>
        </div>
      </div>
    </div>
  </article>
</template>

<style scoped>
/* 静止状态零常驻 GPU 合成层 + 视口外自动跳过布局绘制 */
.holo-card {
  --mx: 50%;
  --my: 50%;
  --nx: 0;
  --ny: 0;
  --rx: 0deg;
  --ry: 0deg;
  --foil-x: 50%;
  --foil-y: 50%;

  content-visibility: auto;
  contain-intrinsic-size: auto 198px;
  transform: perspective(900px) rotateX(0deg) rotateY(0deg) translateY(0) scale(1);
  transition: transform 0.28s cubic-bezier(0.22, 1, 0.36, 1);
}

/* 仅当前悬停的 1 张卡开启 GPU 合成与轻盈跟手倾斜 */
.holo-card.is-hovered {
  z-index: 20;
  will-change: transform;
  transform: perspective(900px) rotateX(var(--rx)) rotateY(var(--ry)) translateY(-5px) scale(1.016);
  transition: transform 0.08s linear;
}

/* 纯中性暗边 + 纯黑悬浮投影（绝无外圈彩框） */
.holo-card-surface {
  border-color: rgba(255, 255, 255, 0.08);
  box-shadow: 0 6px 18px rgba(0, 0, 0, 0.36);
  transition: border-color 0.22s ease;
}

.holo-card.is-hovered .holo-card-surface {
  border-color: rgba(255, 255, 255, 0.22);
}

.holo-card-shadow {
  opacity: 0;
  box-shadow:
    0 22px 44px -8px rgba(0, 0, 0, 0.8),
    0 8px 18px -4px rgba(0, 0, 0, 0.58);
  transition: opacity 0.22s ease;
}

.holo-card.is-hovered .holo-card-shadow {
  opacity: 1;
}

/* 炫彩卡内全息扫光 + 细腻光泽点 */
.holo-card-foil {
  opacity: 0;
  background-image: var(--rarity-foil-gradient);
  background-size: 240% 240%;
  background-position: var(--foil-x) var(--foil-y);
  mix-blend-mode: color-dodge;
  transition: opacity 0.22s ease;
}

.holo-card.is-hovered .holo-card-foil {
  opacity: 0.74;
}

.holo-card-glare {
  opacity: 0;
  background: radial-gradient(
    260px circle at var(--mx) var(--my),
    rgba(255, 255, 255, 0.22) 0%,
    rgba(226, 232, 240, 0.08) 38%,
    transparent 72%
  );
  mix-blend-mode: screen;
  transition: opacity 0.2s ease;
}

.holo-card.is-hovered .holo-card-glare {
  opacity: 0.85;
}

.holo-card-parallax {
  transition: transform 0.22s ease-out;
}
.holo-card.is-hovered .holo-card-parallax {
  transform: translate3d(calc(var(--nx) * -3px), calc(var(--ny) * -2px), 0);
  transition: transform 0.08s linear;
}

.holo-card-bar {
  background: var(--rarity-bar);
}

.holo-card-dot {
  background: var(--rarity-dot);
}

/* 4 档稀有度独立内部光谱与点缀色 */
.rarity-legend {
  --rarity-foil-gradient: linear-gradient(
    118deg,
    transparent 16%,
    rgba(253, 224, 71, 0.48) 32%,
    rgba(251, 146, 60, 0.42) 43%,
    rgba(244, 114, 182, 0.34) 54%,
    rgba(56, 189, 248, 0.38) 65%,
    rgba(253, 224, 71, 0.42) 76%,
    transparent 88%
  );
  --rarity-bar: linear-gradient(90deg, #f59e0b, #fde047, #fb923c);
  --rarity-dot: #fbbf24;
}

.rarity-epic {
  --rarity-foil-gradient: linear-gradient(
    120deg,
    transparent 18%,
    rgba(192, 132, 252, 0.46) 35%,
    rgba(232, 121, 249, 0.42) 48%,
    rgba(56, 189, 248, 0.38) 62%,
    rgba(167, 139, 250, 0.36) 74%,
    transparent 86%
  );
  --rarity-bar: linear-gradient(90deg, #a855f7, #e879f9);
  --rarity-dot: #c084fc;
}

.rarity-rare {
  --rarity-foil-gradient: linear-gradient(
    122deg,
    transparent 20%,
    rgba(56, 189, 248, 0.42) 38%,
    rgba(129, 140, 248, 0.36) 52%,
    rgba(45, 212, 191, 0.34) 66%,
    transparent 82%
  );
  --rarity-bar: linear-gradient(90deg, #0284c7, #38bdf8);
  --rarity-dot: #38bdf8;
}

.rarity-common {
  --rarity-foil-gradient: linear-gradient(
    120deg,
    transparent 26%,
    rgba(226, 232, 240, 0.22) 48%,
    rgba(148, 163, 184, 0.16) 58%,
    transparent 76%
  );
  --rarity-bar: linear-gradient(90deg, #475569, #94a3b8);
  --rarity-dot: #94a3b8;
}

@media (prefers-reduced-motion: reduce) {
  .holo-card,
  .holo-card.is-hovered {
    transform: none !important;
    transition: none !important;
  }
}
</style>
