<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { Trophy, X, ShieldCheck, Lock, Sparkles, Loader2, RefreshCw } from 'lucide-vue-next'
import { api, type ContributorLeaderboardItem } from '../api/client'

const props = defineProps<{
  open: boolean
  initialPeriod?: 'all' | 'month'
}>()

const emit = defineEmits<{
  (e: 'close'): void
}>()

const period = ref<'all' | 'month'>(props.initialPeriod || 'all')
const loading = ref(false)
const error = ref('')
const rawItems = ref<ContributorLeaderboardItem[]>([])

async function fetchLeaderboard(force = false) {
  loading.value = true
  error.value = ''
  try {
    const res = await api.getContributorLeaderboard({ force })
    rawItems.value = res.items || []
  } catch (e: any) {
    error.value = e?.message || '加载荣誉榜失败'
  } finally {
    loading.value = false
  }
}

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape' && props.open) {
    emit('close')
  }
}

watch(
  () => props.open,
  (val) => {
    if (typeof document !== 'undefined') {
      document.body.style.overflow = val ? 'hidden' : ''
    }
    if (val) {
      period.value = props.initialPeriod || 'all'
      fetchLeaderboard(false)
      window.addEventListener('keydown', onKeydown)
    } else {
      window.removeEventListener('keydown', onKeydown)
    }
  }
)

onUnmounted(() => {
  window.removeEventListener('keydown', onKeydown)
  if (typeof document !== 'undefined') {
    document.body.style.overflow = ''
  }
})

interface RankedContrib extends ContributorLeaderboardItem {
  displaySegments: number
  displaySessions: number
  displayClaims: number
  displayScore: number
  rank: number
}

const rankedList = computed<RankedContrib[]>(() => {
  const mapped = rawItems.value
    .map((c) => {
      const isMonth = period.value === 'month'
      const displaySegments = isMonth ? c.month_segments : c.valid_segments
      const displaySessions = isMonth ? c.month_sessions : c.valid_sessions
      const displayClaims = isMonth ? c.month_claims : c.claims
      const displayScore = isMonth ? c.month_score : c.score
      return {
        ...c,
        displaySegments,
        displaySessions,
        displayClaims,
        displayScore,
        rank: 0,
      }
    })
    .filter((c) => (period.value === 'month' ? c.displayScore > 0 || c.displaySegments > 0 || c.displayClaims > 0 : true))
    .sort((a, b) => b.displayScore - a.displayScore || b.displaySegments - a.displaySegments || b.displayClaims - a.displayClaims)

  return mapped.map((item, idx) => ({ ...item, rank: idx + 1 }))
})

const podiumOrder = computed<RankedContrib[]>(() => {
  if (rankedList.value.length < 3) return []
  return [rankedList.value[1]!, rankedList.value[0]!, rankedList.value[2]!]
})

const AVATAR_COLORS = ['#fbbf24', '#cbd5e1', '#fb923c', '#38bdf8', '#c084fc', '#34d399', '#f472b6']
function avatarBg(idx: number): string {
  return AVATAR_COLORS[idx % AVATAR_COLORS.length]!
}

function trustBadgeInfo(lv: number): { label: string; cls: string } {
  if (lv >= 3) return { label: 'Lv.3 管理员', cls: 'bg-amber-500/15 text-amber-200 border-amber-400/50' }
  if (lv === 2) return { label: 'Lv.2 认证', cls: 'bg-purple-500/15 text-purple-200 border-purple-400/50' }
  if (lv === 1) return { label: 'Lv.1 常规', cls: 'bg-sky-500/15 text-sky-200 border-sky-400/45' }
  return { label: 'Lv.0 新手', cls: 'bg-slate-700/40 text-slate-300 border-slate-600/60' }
}
</script>

<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="fixed inset-0 z-50 bg-slate-950/80 backdrop-blur-xs flex items-center justify-center p-3 sm:p-4"
      @click.self="emit('close')"
    >
      <div class="w-full max-w-3xl max-h-[88vh] flex flex-col rounded-2xl bg-slate-900 border border-sky-500/35 shadow-2xl overflow-hidden">
        <!-- 头部 -->
        <div class="px-5 py-4 border-b border-slate-800 flex flex-wrap items-center justify-between gap-3 bg-slate-900/95">
          <div>
            <h2 class="text-base sm:text-lg font-extrabold text-white flex items-center gap-2">
              <Trophy class="w-5 h-5 text-amber-400 shrink-0" />
              <span>社区协作者荣誉榜</span>
            </h2>
            <p class="text-[11.5px] text-slate-400 mt-0.5">
              仅统计有效切片（score &gt; 0）与帮认采纳记录，自动过滤异常刷分
            </p>
          </div>

          <div class="flex items-center gap-2">
            <div class="inline-flex bg-slate-950 p-0.5 rounded-lg border border-slate-800 text-xs">
              <button
                @click="period = 'all'"
                class="px-2.5 py-1 rounded-md font-semibold transition cursor-pointer"
                :class="period === 'all' ? 'bg-sky-500/20 text-sky-200' : 'text-slate-400 hover:text-slate-200'"
              >
                历史总榜
              </button>
              <button
                @click="period = 'month'"
                class="px-2.5 py-1 rounded-md font-semibold transition cursor-pointer"
                :class="period === 'month' ? 'bg-sky-500/20 text-sky-200' : 'text-slate-400 hover:text-slate-200'"
              >
                近 30 天
              </button>
            </div>
            <button
              @click="fetchLeaderboard(true)"
              :disabled="loading"
              class="p-1.5 rounded-lg border border-slate-800 bg-slate-950 hover:bg-slate-800 text-slate-400 hover:text-white transition cursor-pointer disabled:opacity-50"
              title="刷新榜单"
            >
              <RefreshCw class="w-3.5 h-3.5" :class="loading ? 'animate-spin' : ''" />
            </button>
            <button
              @click="emit('close')"
              class="p-1.5 rounded-lg border border-slate-800 bg-slate-950 hover:bg-slate-800 text-slate-400 hover:text-white transition cursor-pointer"
              aria-label="关闭"
            >
              <X class="w-4 h-4" />
            </button>
          </div>
        </div>

        <!-- 主体滚动区 -->
        <div class="flex-1 overflow-y-auto p-4 sm:p-5 space-y-4">
          <div v-if="loading && rawItems.length === 0" class="py-12 flex items-center justify-center gap-2 text-sm text-slate-400">
            <Loader2 class="w-5 h-5 animate-spin text-sky-400" />
            <span>正在加载协作者荣誉榜…</span>
          </div>

          <div v-else-if="error" class="py-10 text-center text-sm text-rose-300">
            {{ error }}
          </div>

          <template v-else>
            <!-- Top 3 领奖台（满 3 人展示） -->
            <div v-if="podiumOrder.length === 3" class="grid grid-cols-1 sm:grid-cols-3 gap-3 items-end">
              <div
                v-for="c in podiumOrder"
                :key="c.short_id"
                class="rounded-2xl p-3.5 border bg-slate-950/80"
                :class="
                  c.rank === 1
                    ? 'sm:order-none order-first border-amber-400/60 shadow-lg shadow-amber-500/10'
                    : c.rank === 2
                      ? 'border-slate-400/45'
                      : 'border-orange-400/45'
                "
              >
                <div class="flex items-center justify-between gap-2 mb-2.5">
                  <span
                    class="text-xs font-extrabold"
                    :class="c.rank === 1 ? 'text-amber-300' : c.rank === 2 ? 'text-slate-200' : 'text-orange-300'"
                  >
                    {{ c.rank === 1 ? '👑 NO.1' : c.rank === 2 ? '🥈 NO.2' : '🥉 NO.3' }}
                  </span>
                  <span class="px-1.5 py-0.5 rounded-full text-[10px] font-bold border" :class="trustBadgeInfo(c.trust_level).cls">
                    {{ trustBadgeInfo(c.trust_level).label }}
                  </span>
                </div>
                <div class="flex items-center gap-2.5 min-w-0">
                  <div
                    class="w-9 h-9 rounded-full flex items-center justify-center font-extrabold text-sm text-slate-950 shrink-0"
                    :style="{ backgroundColor: avatarBg(c.rank - 1) }"
                  >
                    {{ c.nickname.slice(0, 1) }}
                  </div>
                  <div class="min-w-0">
                    <div class="text-sm font-bold text-white truncate">{{ c.nickname }}</div>
                    <div class="text-[11px] text-slate-500 font-mono">#{{ c.short_id }}</div>
                  </div>
                </div>
                <div class="mt-3 pt-2.5 border-t border-slate-800/80 flex items-baseline justify-between tabular-nums">
                  <span
                    class="text-xl font-black"
                    :class="c.rank === 1 ? 'text-amber-300' : 'text-slate-100'"
                  >
                    {{ c.displayScore }}
                  </span>
                  <span class="text-[11px] text-slate-400">
                    切片 {{ c.displaySegments }} · 帮认 {{ c.displayClaims }}
                  </span>
                </div>
              </div>
            </div>

            <!-- 完整榜单表 -->
            <div class="rounded-xl border border-slate-800 bg-slate-950/75 overflow-hidden">
              <div class="grid grid-cols-[44px_1fr_68px_68px] sm:grid-cols-[48px_1.5fr_76px_76px_76px_78px] items-center gap-2 px-3.5 py-2.5 bg-slate-900/90 border-b border-slate-800 text-[11.5px] font-bold text-slate-400">
                <div class="text-center">排名</div>
                <div>协作者</div>
                <div class="text-right">有效切片</div>
                <div class="hidden sm:block text-right">覆盖场次</div>
                <div class="hidden sm:block text-right">帮认游戏</div>
                <div class="text-right">声望分</div>
              </div>

              <div v-if="rankedList.length === 0" class="py-10 text-center text-sm text-slate-400">
                {{ period === 'month' ? '近 30 天暂无新提交记录，快去帮认一段或切分一场直播成为本月第一吧！' : '暂无上榜协作者' }}
              </div>

              <div
                v-for="(c, idx) in rankedList"
                :key="c.short_id"
                class="grid grid-cols-[44px_1fr_68px_68px] sm:grid-cols-[48px_1.5fr_76px_76px_76px_78px] items-center gap-2 px-3.5 py-2.5 border-b border-slate-800/60 last:border-b-0 text-xs sm:text-sm tabular-nums hover:bg-sky-500/5 transition"
              >
                <div class="text-center font-extrabold" :class="idx < 3 ? 'text-amber-300' : 'text-slate-400'">
                  #{{ c.rank }}
                </div>
                <div class="flex items-center gap-2.5 min-w-0">
                  <div
                    class="w-7 h-7 rounded-full flex items-center justify-center font-extrabold text-xs text-slate-950 shrink-0"
                    :style="{ backgroundColor: avatarBg(idx) }"
                  >
                    {{ c.nickname.slice(0, 1) }}
                  </div>
                  <div class="min-w-0">
                    <div class="flex items-center gap-1.5 flex-wrap">
                      <span class="font-bold text-slate-100 truncate">{{ c.nickname }}</span>
                      <span class="px-1.5 py-0.2 rounded-full text-[10px] font-semibold border" :class="trustBadgeInfo(c.trust_level).cls">
                        {{ trustBadgeInfo(c.trust_level).label }}
                      </span>
                    </div>
                  </div>
                </div>
                <div class="text-right font-semibold text-slate-200">{{ c.displaySegments }}</div>
                <div class="hidden sm:block text-right text-slate-400">{{ c.displaySessions }}</div>
                <div class="hidden sm:block text-right text-emerald-300 font-semibold">{{ c.displayClaims }}</div>
                <div class="text-right font-extrabold text-amber-300">{{ c.displayScore }}</div>
              </div>
            </div>

            <!-- 冷启动招募引导（人数 < 5 时展示） -->
            <div
              v-if="rankedList.length < 5"
              class="rounded-xl border border-dashed border-sky-500/40 bg-sky-950/20 px-4 py-3.5 flex flex-wrap items-center justify-between gap-3"
            >
              <div class="flex items-start gap-2.5 text-xs text-slate-300">
                <Sparkles class="w-4 h-4 text-amber-300 shrink-0 mt-0.5" />
                <div>
                  <strong class="text-amber-200">首批共建协作者席位虚位以待</strong>
                  <span class="text-slate-400"> — 认领 1 个未知游戏片段，或在任意直播工作台提交 1 条有效时间轴切片即可自动登榜！</span>
                </div>
              </div>
              <button
                @click="emit('close')"
                class="px-3 py-1.5 rounded-lg bg-sky-500/20 hover:bg-sky-500/30 border border-sky-400/45 text-sky-200 text-xs font-bold transition cursor-pointer shrink-0"
              >
                去参与贡献 →
              </button>
            </div>

            <!-- 口径与隐私说明 -->
            <div class="flex flex-wrap items-center justify-between gap-2 text-[11px] text-slate-500 pt-1">
              <span class="inline-flex items-center gap-1">
                <Lock class="w-3 h-3" />
                仅展示公开昵称或脱敏短 ID，不暴露任何私钥与 IP
              </span>
              <span class="inline-flex items-center gap-1">
                <ShieldCheck class="w-3 h-3" />
                总榜声望分 = 有效声望 + 帮认采纳 × 3
              </span>
            </div>
          </template>
        </div>
      </div>
    </div>
  </Teleport>
</template>
