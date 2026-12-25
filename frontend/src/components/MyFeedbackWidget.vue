<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import {
  ArrowRight,
  Bell,
  CheckCircle2,
  Clock,
  ExternalLink,
  Loader2,
  RefreshCw,
  X,
  XCircle,
} from 'lucide-vue-next'
import { api, type MyFeedbackItem } from '../api/client'

const SEEN_STORAGE_KEY = 'biliup_my_feedback_seen_v1'
const TOASTED_STORAGE_KEY = 'biliup_my_feedback_toasted_v1'

const router = useRouter()

const items = ref<MyFeedbackItem[]>([])
const loading = ref(false)
const showModal = ref(false)
const showToast = ref(false)

function loadVersionMap(key: string): Record<string, string> {
  try {
    const raw = localStorage.getItem(key)
    if (!raw) return {}
    const parsed = JSON.parse(raw)
    if (parsed && typeof parsed === 'object') return parsed as Record<string, string>
  } catch {
    // ignore storage errors
  }
  return {}
}

function saveVersionMap(key: string, map: Record<string, string>) {
  try {
    localStorage.setItem(key, JSON.stringify(map))
  } catch {
    // ignore storage quota errors
  }
}

const seenMap = ref<Record<string, string>>(loadVersionMap(SEEN_STORAGE_KEY))
const toastedMap = ref<Record<string, string>>(loadVersionMap(TOASTED_STORAGE_KEY))

function versionKey(item: MyFeedbackItem): string {
  return `${item.status}|${item.updated_at}|${item.admin_note || ''}`
}

const unreadHandledItems = computed(() =>
  items.value.filter(
    (it) => it.status !== 'open' && seenMap.value[String(it.id)] !== versionKey(it)
  )
)

const newlyResolvedItems = computed(() =>
  items.value.filter(
    (it) =>
      it.status === 'resolved' &&
      seenMap.value[String(it.id)] !== versionKey(it) &&
      toastedMap.value[String(it.id)] !== versionKey(it)
  )
)

const latestToastItem = computed(() => newlyResolvedItems.value[0] || null)

function markAllHandledAsToasted() {
  const next = { ...toastedMap.value }
  for (const it of items.value) {
    if (it.status !== 'open') {
      next[String(it.id)] = versionKey(it)
    }
  }
  toastedMap.value = next
  saveVersionMap(TOASTED_STORAGE_KEY, next)
}

function markAllHandledAsSeen() {
  const nextSeen = { ...seenMap.value }
  const nextToasted = { ...toastedMap.value }
  for (const it of items.value) {
    if (it.status !== 'open') {
      const vk = versionKey(it)
      nextSeen[String(it.id)] = vk
      nextToasted[String(it.id)] = vk
    }
  }
  seenMap.value = nextSeen
  toastedMap.value = nextToasted
  saveVersionMap(SEEN_STORAGE_KEY, nextSeen)
  saveVersionMap(TOASTED_STORAGE_KEY, nextToasted)
}

async function fetchMyFeedback(silent = false) {
  if (!silent) loading.value = true
  try {
    const res = await api.listMyFeedback()
    items.value = res.items || []
    if (!showModal.value && newlyResolvedItems.value.length > 0) {
      showToast.value = true
    }
  } catch {
    // non-fatal background check
  } finally {
    if (!silent) loading.value = false
  }
}

function openModal() {
  showToast.value = false
  showModal.value = true
  markAllHandledAsSeen()
  void fetchMyFeedback(true)
}

function dismissToast(markSeen = true) {
  showToast.value = false
  if (markSeen) {
    markAllHandledAsSeen()
  } else {
    markAllHandledAsToasted()
  }
}

function goGame(gameId?: number) {
  if (!gameId) return
  showModal.value = false
  showToast.value = false
  markAllHandledAsSeen()
  router.push(`/games/${gameId}`)
}

function categoryLabel(cat: string): string {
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
      return '同场断播/合并'
    default:
      return '其他补充'
  }
}

function formatTime(iso?: string): string {
  if (!iso) return ''
  const t = new Date(iso).getTime()
  if (Number.isNaN(t)) return ''
  const diffMin = Math.max(0, Math.floor((Date.now() - t) / 60000))
  if (diffMin < 1) return '刚刚'
  if (diffMin < 60) return `${diffMin} 分钟前`
  const diffH = Math.floor(diffMin / 60)
  if (diffH < 24) return `${diffH} 小时前`
  const diffD = Math.floor(diffH / 24)
  if (diffD < 30) return `${diffD} 天前`
  return iso.slice(0, 10)
}

function onFeedbackEvent() {
  void fetchMyFeedback(true)
}

onMounted(() => {
  void fetchMyFeedback(true)
  window.addEventListener('biliup:feedback-submitted', onFeedbackEvent)
  window.addEventListener('biliup:identity-changed', onFeedbackEvent)
})

onUnmounted(() => {
  window.removeEventListener('biliup:feedback-submitted', onFeedbackEvent)
  window.removeEventListener('biliup:identity-changed', onFeedbackEvent)
})
</script>

<template>
  <!-- 顶栏入口：仅对提交过反馈的用户展示，普通游客零打扰 -->
  <button
    v-if="items.length > 0"
    type="button"
    @click="openModal"
    class="relative px-2.5 py-1.5 rounded-lg border text-xs flex items-center gap-1.5 transition cursor-pointer"
    :class="
      unreadHandledItems.length > 0
        ? 'border-emerald-500/45 bg-emerald-950/50 hover:bg-emerald-950/80 text-emerald-200'
        : 'border-slate-800 bg-slate-900 hover:bg-slate-800 text-slate-300'
    "
    title="查看我提交的纠错反馈及站长处理进度"
  >
    <Bell class="w-3.5 h-3.5" :class="unreadHandledItems.length > 0 ? 'text-emerald-400' : 'text-slate-400'" />
    <span class="hidden sm:inline">我的反馈</span>
    <span
      v-if="unreadHandledItems.length > 0"
      class="px-1.5 py-0.5 rounded-full text-[10px] font-bold bg-emerald-500 text-slate-950 leading-none"
    >
      {{ unreadHandledItems.length }}
    </span>
    <span
      v-else
      class="text-[10px] text-slate-500 font-mono"
    >
      {{ items.length }}
    </span>
  </button>

  <!-- 右下角非阻塞轻提示卡片：发现新的已修正反馈时自动浮出（每条仅提示一次） -->
  <Teleport to="body">
    <div
      v-if="showToast && latestToastItem"
      class="fixed bottom-4 right-4 z-[85] w-[calc(100vw-2rem)] max-w-sm rounded-2xl bg-slate-900/95 backdrop-blur-md border border-emerald-500/40 shadow-2xl shadow-black/60 p-4 space-y-2.5"
    >
      <div class="flex items-start justify-between gap-2">
        <div class="flex items-center gap-2 text-sm font-bold text-emerald-300">
          <CheckCircle2 class="w-4 h-4 shrink-0 text-emerald-400" />
          <span>
            站长已修正你的
            {{ newlyResolvedItems.length > 1 ? `${newlyResolvedItems.length} 条` : '1 条' }}
            纠错反馈
          </span>
        </div>
        <button
          type="button"
          @click="dismissToast(true)"
          class="text-slate-500 hover:text-slate-200 cursor-pointer shrink-0"
          title="关闭提示"
        >
          <X class="w-4 h-4" />
        </button>
      </div>

      <div class="text-xs text-slate-300 space-y-1.5">
        <div class="line-clamp-2 text-slate-200">
          「{{ latestToastItem.message }}」
        </div>
        <div
          v-if="latestToastItem.game_changed && latestToastItem.current_game_name"
          class="inline-flex flex-wrap items-center gap-1 px-2 py-1 rounded-md bg-sky-500/15 border border-sky-500/30 text-[11px] text-sky-200"
        >
          <span v-if="latestToastItem.original_game_name" class="text-slate-400 line-through">
            {{ latestToastItem.original_game_name }}
          </span>
          <ArrowRight class="w-3 h-3 text-sky-400 shrink-0" />
          <span class="font-semibold text-sky-200">{{ latestToastItem.current_game_name }}</span>
        </div>
        <div
          v-if="latestToastItem.admin_note"
          class="text-[11px] text-emerald-200/90 bg-emerald-950/50 border border-emerald-500/25 rounded-md px-2 py-1"
        >
          站长说明：{{ latestToastItem.admin_note }}
        </div>
      </div>

      <div class="flex items-center justify-end gap-2 pt-0.5">
        <button
          type="button"
          @click="dismissToast(true)"
          class="px-2.5 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-300 cursor-pointer"
        >
          知道了
        </button>
        <button
          type="button"
          @click="openModal"
          class="px-3 py-1 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-xs font-medium text-white cursor-pointer"
        >
          查看详情
        </button>
      </div>
    </div>

    <!-- 「我的反馈回执」弹窗 -->
    <div
      v-if="showModal"
      class="fixed inset-0 z-[90] flex items-center justify-center bg-black/70 backdrop-blur-sm p-4"
      @click.self="showModal = false"
    >
      <div class="w-full max-w-xl max-h-[85vh] flex flex-col rounded-2xl bg-slate-900 border border-slate-700 shadow-2xl overflow-hidden">
        <div class="px-5 py-4 border-b border-slate-800 flex items-center justify-between gap-3">
          <div class="flex items-center gap-2">
            <Bell class="w-4 h-4 text-emerald-400" />
            <h3 class="text-sm font-bold text-white">我的纠错反馈回执</h3>
            <span class="text-xs text-slate-500">({{ items.length }})</span>
          </div>
          <div class="flex items-center gap-2">
            <button
              type="button"
              @click="fetchMyFeedback(false)"
              :disabled="loading"
              class="p-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-300 cursor-pointer"
              title="刷新进度"
            >
              <RefreshCw class="w-3.5 h-3.5" :class="{ 'animate-spin': loading }" />
            </button>
            <button
              type="button"
              @click="showModal = false"
              class="p-1.5 rounded-lg text-slate-400 hover:text-white cursor-pointer"
            >
              <X class="w-4 h-4" />
            </button>
          </div>
        </div>

        <div class="p-4 overflow-y-auto space-y-3">
          <div v-if="loading && items.length === 0" class="py-10 text-center text-xs text-slate-400">
            <Loader2 class="w-4 h-4 inline animate-spin mr-1" />正在加载反馈记录...
          </div>
          <div v-else-if="items.length === 0" class="py-10 text-center text-xs text-slate-500">
            暂未提交过纠错反馈
          </div>

          <div
            v-for="fb in items"
            :key="fb.id"
            class="rounded-xl border p-3.5 space-y-2 text-xs"
            :class="
              fb.status === 'resolved'
                ? 'bg-slate-950/75 border-emerald-500/30'
                : fb.status === 'ignored'
                  ? 'bg-slate-950/50 border-slate-800 opacity-80'
                  : 'bg-slate-950/80 border-amber-500/25'
            "
          >
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="flex flex-wrap items-center gap-1.5">
                <span
                  v-if="fb.status === 'resolved'"
                  class="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-emerald-500/20 text-emerald-300 border border-emerald-500/35 text-[11px] font-semibold"
                >
                  <CheckCircle2 class="w-3 h-3" /> 已修正
                </span>
                <span
                  v-else-if="fb.status === 'ignored'"
                  class="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-slate-800 text-slate-400 border border-slate-700 text-[11px]"
                >
                  <XCircle class="w-3 h-3" /> 未采纳 / 忽略
                </span>
                <span
                  v-else
                  class="inline-flex items-center gap-1 px-2 py-0.5 rounded-full bg-amber-500/15 text-amber-300 border border-amber-500/30 text-[11px] font-medium"
                >
                  <Clock class="w-3 h-3" /> 待站长核实
                </span>

                <span class="px-1.5 py-0.5 rounded bg-slate-800 text-slate-300 text-[10px]">
                  {{ categoryLabel(fb.category) }}
                </span>
                <span v-if="fb.session_date" class="font-mono text-sky-300 text-[11px]">
                  {{ fb.session_date }}
                </span>
              </div>

              <span class="text-[11px] text-slate-500">
                {{ formatTime(fb.updated_at || fb.created_at) }}
              </span>
            </div>

            <p class="text-slate-200 leading-relaxed whitespace-pre-wrap break-words">
              {{ fb.message }}
            </p>

            <!-- 游戏变更追踪（A 游戏 -> B 游戏） -->
            <div
              v-if="fb.game_changed && fb.current_game_name"
              class="px-2.5 py-2 rounded-lg bg-sky-950/50 border border-sky-500/30 flex flex-wrap items-center justify-between gap-2"
            >
              <div class="flex flex-wrap items-center gap-1.5 text-[11px]">
                <span class="text-slate-400">游戏归属已更正：</span>
                <span v-if="fb.original_game_name" class="text-slate-400 line-through">
                  {{ fb.original_game_name }}
                </span>
                <ArrowRight class="w-3 h-3 text-sky-400 shrink-0" />
                <span class="font-semibold text-sky-200">{{ fb.current_game_name }}</span>
              </div>
              <button
                v-if="fb.current_game_id"
                type="button"
                @click="goGame(fb.current_game_id)"
                class="inline-flex items-center gap-1 px-2 py-0.5 rounded bg-sky-500/20 hover:bg-sky-500/35 text-sky-200 text-[11px] font-medium cursor-pointer"
              >
                前往查看 <ArrowRight class="w-3 h-3" />
              </button>
            </div>

            <!-- 站长公开处理说明 -->
            <div
              v-if="fb.admin_note"
              class="px-2.5 py-1.5 rounded-lg bg-emerald-950/55 border border-emerald-500/30 text-[11px] text-emerald-200"
            >
              <span class="font-semibold text-emerald-300">站长处理说明：</span>{{ fb.admin_note }}
            </div>

            <!-- 底部快捷直达 -->
            <div class="flex flex-wrap items-center justify-between gap-2 pt-1 text-[11px] text-slate-400">
              <div class="truncate max-w-xs" :title="fb.session_title">
                {{ fb.session_title || '' }}
              </div>
              <div class="flex items-center gap-3 shrink-0">
                <button
                  v-if="!fb.game_changed && fb.target_game_id"
                  type="button"
                  @click="goGame(fb.target_game_id)"
                  class="text-sky-400 hover:text-sky-300 hover:underline inline-flex items-center gap-0.5 cursor-pointer"
                >
                  {{ fb.target_game_name ? `查看《${fb.target_game_name}》` : '查看游戏页' }}
                  <ArrowRight class="w-3 h-3" />
                </button>
                <RouterLink
                  v-if="fb.bvid"
                  :to="`/workbench/${fb.bvid}`"
                  @click="showModal = false"
                  class="text-slate-400 hover:text-sky-300 inline-flex items-center gap-0.5"
                >
                  时间轴 <ExternalLink class="w-3 h-3" />
                </RouterLink>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  </Teleport>
</template>
