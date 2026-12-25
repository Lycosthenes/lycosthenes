<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  AlertTriangle,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Flag,
  Loader2,
  Send,
  ThumbsUp,
} from 'lucide-vue-next'
import {
  api,
  notifyFeedbackSubmitted,
  type FeedbackCategory,
  type GameAppearance,
  type PublicFeedbackItem,
} from '../../api/client'

const props = defineProps<{
  appearance: GameAppearance
}>()

const AGREED_STORAGE_KEY = 'biliup_agreed_feedback_ids'
const NICKNAME_STORAGE_KEY = 'biliup_feedback_nickname'

const CATEGORY_OPTIONS: Array<{
  key: FeedbackCategory
  label: string
  placeholder: string
  badgeClass: string
}> = [
  {
    key: 'too_early',
    label: '标早了',
    placeholder: '可选补充：大概早了几分钟？实际大概从几分几秒开始玩？',
    badgeClass: 'bg-amber-500/20 text-amber-200 border-amber-500/35',
  },
  {
    key: 'too_late',
    label: '标晚了',
    placeholder: '可选补充：开头漏了多少？实际大概从几分几秒就开始玩了？',
    badgeClass: 'bg-orange-500/20 text-orange-200 border-orange-500/35',
  },
  {
    key: 'wrong_end',
    label: '结束不准',
    placeholder: '可选补充：实际大约在什么时间点换游戏或结束？',
    badgeClass: 'bg-sky-500/20 text-sky-200 border-sky-500/35',
  },
  {
    key: 'wrong_game',
    label: '游戏认错了',
    placeholder: '可选补充：这段实际玩的是哪款游戏？',
    badgeClass: 'bg-rose-500/20 text-rose-200 border-rose-500/35',
  },
  {
    key: 'source_issue',
    label: '跳转/片源有误',
    placeholder: '可选补充：哪个视频源偏移错位、缺P或跳转不对？',
    badgeClass: 'bg-violet-500/20 text-violet-200 border-violet-500/35',
  },
  {
    key: 'other',
    label: '其他补充',
    placeholder: '请简述遇到的问题或补充线索（至少 2 个字）',
    badgeClass: 'bg-slate-700/70 text-slate-200 border-slate-600/70',
  },
]

function loadAgreedSet(): Set<number> {
  try {
    const raw = localStorage.getItem(AGREED_STORAGE_KEY)
    const arr = raw ? JSON.parse(raw) : []
    return new Set(Array.isArray(arr) ? arr.filter((n) => typeof n === 'number') : [])
  } catch {
    return new Set()
  }
}

function saveAgreedSet(set: Set<number>) {
  try {
    localStorage.setItem(AGREED_STORAGE_KEY, JSON.stringify(Array.from(set).slice(-300)))
  } catch {
    // ignore storage errors
  }
}

function loadSavedNickname(): string {
  try {
    return localStorage.getItem(NICKNAME_STORAGE_KEY) || ''
  } catch {
    return ''
  }
}

const localFeedbacks = ref<PublicFeedbackItem[]>([...(props.appearance.feedbacks || [])])
const expanded = ref(false)
const showForm = ref(false)
const agreedIds = ref<Set<number>>(loadAgreedSet())
const agreeingId = ref<number | null>(null)

const selectedCategory = ref<FeedbackCategory>('too_early')
const messageInput = ref('')
const nicknameInput = ref(loadSavedNickname())
const submitting = ref(false)
const submitNotice = ref<{ type: 'ok' | 'err'; text: string } | null>(null)

watch(
  () => props.appearance.feedbacks,
  (val) => {
    localFeedbacks.value = [...(val || [])]
  },
  { deep: true }
)

watch(
  () => props.appearance.segment_uuid,
  () => {
    expanded.value = false
    showForm.value = false
    submitNotice.value = null
    localFeedbacks.value = [...(props.appearance.feedbacks || [])]
  }
)

const openFeedbacks = computed(() => localFeedbacks.value.filter((f) => f.status !== 'resolved'))
const resolvedFeedbacks = computed(() => localFeedbacks.value.filter((f) => f.status === 'resolved'))
const topOpenFeedback = computed(() => openFeedbacks.value[0] || null)

const activeCategoryOption = computed(
  () => CATEGORY_OPTIONS.find((o) => o.key === selectedCategory.value) || CATEGORY_OPTIONS[0]
)

function categoryLabel(cat: string): string {
  const hit = CATEGORY_OPTIONS.find((o) => o.key === cat)
  if (hit) return hit.label
  if (cat === 'wrong_time') return '时间不准'
  if (cat === 'split_session') return '场次需合并'
  return '其他反馈'
}

function categoryBadgeClass(cat: string): string {
  const hit = CATEGORY_OPTIONS.find((o) => o.key === cat)
  if (hit) return hit.badgeClass
  if (cat === 'wrong_time') return 'bg-amber-500/20 text-amber-200 border-amber-500/35'
  if (cat === 'split_session') return 'bg-indigo-500/20 text-indigo-200 border-indigo-500/35'
  return 'bg-slate-700/70 text-slate-200 border-slate-600/70'
}

function formatRelativeTime(iso: string): string {
  const ms = Date.parse(iso)
  if (!Number.isFinite(ms)) return ''
  const diffSec = Math.max(0, Math.floor((Date.now() - ms) / 1000))
  if (diffSec < 60) return '刚刚'
  if (diffSec < 3600) return `${Math.floor(diffSec / 60)} 分钟前`
  if (diffSec < 86400) return `${Math.floor(diffSec / 3600)} 小时前`
  if (diffSec < 86400 * 30) return `${Math.floor(diffSec / 86400)} 天前`
  return iso.slice(0, 10)
}

function openFeedbackBox(focusForm = false) {
  expanded.value = true
  if (focusForm || localFeedbacks.value.length === 0) {
    showForm.value = true
  }
}

async function handleAgree(fb: PublicFeedbackItem) {
  if (agreeingId.value !== null || agreedIds.value.has(fb.id)) return
  agreeingId.value = fb.id
  try {
    const res = await api.agreeFeedback(fb.id)
    fb.agree_count = res.agree_count
    const next = new Set(agreedIds.value)
    next.add(fb.id)
    agreedIds.value = next
    saveAgreedSet(next)
  } catch (e: any) {
    submitNotice.value = { type: 'err', text: e?.message || '操作失败，请稍后重试' }
  } finally {
    agreeingId.value = null
  }
}

async function handleSubmit() {
  submitNotice.value = null
  const trimmedMsg = messageInput.value.trim()
  if (selectedCategory.value === 'other' && trimmedMsg.length < 2) {
    submitNotice.value = { type: 'err', text: '选择「其他补充」时请填写至少 2 个字的说明' }
    return
  }

  submitting.value = true
  try {
    const nick = nicknameInput.value.trim()
    if (nick) {
      try {
        localStorage.setItem(NICKNAME_STORAGE_KEY, nick)
      } catch {
        // ignore
      }
    }
    const res = await api.submitFeedback({
      session_id: props.appearance.session_id,
      game_id: props.appearance.game_id || undefined,
      bvid: props.appearance.primary_bvid || '',
      segment_uuid: props.appearance.segment_uuid,
      category: selectedCategory.value,
      message: trimmedMsg,
      nickname: nick,
    })
    notifyFeedbackSubmitted()

    const created: PublicFeedbackItem = res.public_feedback || {
      id: res.feedback.id,
      session_id: res.feedback.session_id,
      bvid: res.feedback.bvid,
      segment_uuid: res.feedback.segment_uuid,
      category: res.feedback.category,
      message: res.feedback.message,
      nickname: res.feedback.nickname || '热心观众',
      agree_count: 0,
      status: 'open',
      created_at: res.feedback.created_at || new Date().toISOString(),
      updated_at: res.feedback.updated_at || new Date().toISOString(),
    }
    localFeedbacks.value = [created, ...localFeedbacks.value]
    messageInput.value = ''
    showForm.value = false
    expanded.value = true
    submitNotice.value = { type: 'ok', text: '感谢纠错！所有观众现在都能看到这条提示，站长后台也会同步收到。' }
  } catch (e: any) {
    submitNotice.value = { type: 'err', text: e?.message || '提交失败，请稍后重试' }
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <div class="pt-2 border-t border-slate-800/70 space-y-2">
    <!-- 顶部状态条：平时极度克制，有报错时清晰预警 -->
    <div class="flex flex-wrap items-center justify-between gap-2 text-[11px]">
      <div class="flex flex-wrap items-center gap-1.5 min-w-0">
        <!-- 有待核实报错：醒目琥珀色胶囊 -->
        <button
          v-if="openFeedbacks.length > 0"
          type="button"
          @click="expanded = !expanded"
          class="inline-flex items-center gap-1.5 px-2 py-1 rounded-md bg-amber-500/15 hover:bg-amber-500/25 border border-amber-500/35 text-amber-200 font-medium transition cursor-pointer"
        >
          <AlertTriangle class="w-3.5 h-3.5 text-amber-400 shrink-0" />
          <span>{{ openFeedbacks.length }} 条观众纠错</span>
          <span v-if="topOpenFeedback" class="text-amber-300/90">· {{ categoryLabel(topOpenFeedback.category) }}</span>
          <ChevronUp v-if="expanded" class="w-3 h-3 opacity-80" />
          <ChevronDown v-else class="w-3 h-3 opacity-80" />
        </button>

        <!-- 仅有已修正历史：低调绿色徽章 -->
        <button
          v-else-if="resolvedFeedbacks.length > 0"
          type="button"
          @click="expanded = !expanded"
          class="inline-flex items-center gap-1 px-2 py-1 rounded-md bg-emerald-500/10 hover:bg-emerald-500/20 border border-emerald-500/30 text-emerald-300 transition cursor-pointer"
        >
          <CheckCircle2 class="w-3 h-3 shrink-0" />
          <span>已根据观众反馈修正 ({{ resolvedFeedbacks.length }})</span>
          <ChevronUp v-if="expanded" class="w-3 h-3 opacity-80" />
          <ChevronDown v-else class="w-3 h-3 opacity-80" />
        </button>

        <span v-else class="text-slate-500">
          时间点不准或游戏有误？
        </span>
      </div>

      <button
        type="button"
        @click="expanded && showForm ? (showForm = false) : openFeedbackBox(true)"
        class="inline-flex items-center gap-1 px-2 py-1 rounded-md text-[11px] font-medium text-slate-400 hover:text-amber-200 hover:bg-slate-800/80 transition cursor-pointer shrink-0"
      >
        <Flag class="w-3 h-3" />
        <span>{{ expanded && showForm ? '收起表单' : '纠错 / 反馈' }}</span>
      </button>
    </div>

    <!-- 折叠态单行避坑预览：让观众点「立即观看」前一眼就能看到最新高赞报错 -->
    <button
      v-if="!expanded && topOpenFeedback"
      type="button"
      @click="expanded = true"
      class="w-full text-left px-2.5 py-1.5 rounded-lg bg-amber-950/35 hover:bg-amber-950/55 border border-amber-500/25 text-xs text-amber-100/95 flex items-center justify-between gap-2 transition cursor-pointer"
    >
      <div class="flex items-center gap-1.5 min-w-0">
        <span
          class="px-1.5 py-0.5 rounded border text-[10px] font-semibold shrink-0"
          :class="categoryBadgeClass(topOpenFeedback.category)"
        >
          {{ categoryLabel(topOpenFeedback.category) }}
        </span>
        <span class="truncate text-slate-200">{{ topOpenFeedback.message }}</span>
      </div>
      <span class="text-[10px] text-amber-300/90 shrink-0">
        {{ topOpenFeedback.agree_count > 0 ? `👍 ${topOpenFeedback.agree_count} · ` : '' }}查看详情
      </span>
    </button>

    <!-- 展开后的公开纠错面板 -->
    <div
      v-if="expanded"
      class="rounded-xl bg-slate-900/90 border border-slate-800 p-3 space-y-3"
    >
      <!-- 提交提示条 -->
      <div
        v-if="submitNotice"
        class="px-3 py-2 rounded-lg text-xs border"
        :class="
          submitNotice.type === 'ok'
            ? 'bg-emerald-950/70 border-emerald-500/40 text-emerald-200'
            : 'bg-rose-950/70 border-rose-500/40 text-rose-200'
        "
      >
        {{ submitNotice.text }}
      </div>

      <!-- 已有公开反馈列表 -->
      <div v-if="localFeedbacks.length > 0" class="space-y-2">
        <div
          v-for="fb in localFeedbacks"
          :key="fb.id"
          class="p-2.5 rounded-lg border text-xs space-y-1.5"
          :class="
            fb.status === 'resolved'
              ? 'bg-slate-950/50 border-emerald-500/25 opacity-85'
              : 'bg-slate-950/85 border-slate-800'
          "
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="flex flex-wrap items-center gap-1.5">
              <span
                class="px-1.5 py-0.5 rounded border text-[10px] font-semibold"
                :class="categoryBadgeClass(fb.category)"
              >
                {{ categoryLabel(fb.category) }}
              </span>
              <span
                v-if="fb.status === 'resolved'"
                class="px-1.5 py-0.5 rounded bg-emerald-500/20 text-emerald-300 text-[10px] font-medium inline-flex items-center gap-0.5"
              >
                <CheckCircle2 class="w-3 h-3" /> 已修正
              </span>
              <span class="text-slate-300 font-medium">{{ fb.nickname || '热心观众' }}</span>
              <span class="text-slate-500 text-[10px]">{{ formatRelativeTime(fb.created_at) }}</span>
            </div>

            <button
              type="button"
              :disabled="agreedIds.has(fb.id) || agreeingId === fb.id"
              @click="handleAgree(fb)"
              class="inline-flex items-center gap-1 px-2 py-0.5 rounded-md border text-[11px] transition"
              :class="
                agreedIds.has(fb.id)
                  ? 'bg-sky-500/20 border-sky-500/40 text-sky-300 cursor-default'
                  : 'bg-slate-900 border-slate-700 text-slate-300 hover:border-amber-500/50 hover:text-amber-200 cursor-pointer'
              "
              :title="agreedIds.has(fb.id) ? '已标记同感' : '我也遇到了同样的问题 (+1)'"
            >
              <ThumbsUp class="w-3 h-3" />
              <span>同感{{ fb.agree_count > 0 ? ` ${fb.agree_count}` : '' }}</span>
            </button>
          </div>

          <p class="text-slate-200 leading-relaxed whitespace-pre-wrap break-words">
            {{ fb.message }}
          </p>

          <!-- 站长公开回复条 -->
          <div
            v-if="fb.admin_note"
            class="px-2.5 py-1.5 rounded-md bg-emerald-950/60 border border-emerald-500/30 text-[11px] text-emerald-200"
          >
            <span class="font-semibold text-emerald-300">站长处理说明：</span>{{ fb.admin_note }}
          </div>
        </div>

        <div v-if="!showForm" class="pt-0.5 flex justify-end">
          <button
            type="button"
            @click="showForm = true"
            class="text-[11px] text-sky-400 hover:text-sky-300 cursor-pointer"
          >
            + 我也要补充一条纠错
          </button>
        </div>
      </div>

      <!-- 3 秒极速公开纠错表单 -->
      <form v-if="showForm" @submit.prevent="handleSubmit" class="space-y-2.5 pt-1 border-t border-slate-800/80">
        <div class="text-[11px] text-slate-400">
          提交后将<span class="text-amber-300 font-medium">公开展示在这条直播场次下</span>，帮助后面观看的观众避坑，也会推送给站长处理：
        </div>

        <!-- 一键预设问题标签 -->
        <div class="flex flex-wrap gap-1.5">
          <button
            v-for="opt in CATEGORY_OPTIONS"
            :key="opt.key"
            type="button"
            @click="selectedCategory = opt.key"
            class="px-2.5 py-1 rounded-lg border text-xs font-medium transition cursor-pointer"
            :class="
              selectedCategory === opt.key
                ? 'bg-amber-500 text-slate-950 border-amber-400 font-bold'
                : 'bg-slate-950 text-slate-300 border-slate-800 hover:border-slate-600'
            "
          >
            {{ opt.label }}
          </button>
        </div>

        <textarea
          v-model="messageInput"
          rows="2"
          maxlength="300"
          :placeholder="activeCategoryOption.placeholder"
          class="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 focus:border-amber-500/60 focus:outline-none text-xs text-slate-100 placeholder-slate-500 resize-none"
        />

        <div class="flex flex-wrap items-center justify-between gap-2">
          <input
            v-model="nicknameInput"
            type="text"
            maxlength="24"
            placeholder="你的昵称（可选，默认热心观众）"
            class="flex-1 min-w-[140px] sm:max-w-[220px] px-2.5 py-1.5 rounded-lg bg-slate-950 border border-slate-800 focus:border-sky-500/60 focus:outline-none text-xs text-slate-200 placeholder-slate-500"
          />

          <div class="flex items-center gap-2 ml-auto">
            <button
              v-if="localFeedbacks.length > 0"
              type="button"
              @click="showForm = false"
              class="px-2.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-300 cursor-pointer"
            >
              取消
            </button>
            <button
              type="submit"
              :disabled="submitting"
              class="px-3.5 py-1.5 rounded-lg bg-amber-500 hover:bg-amber-400 disabled:opacity-60 text-xs font-bold text-slate-950 inline-flex items-center gap-1.5 transition cursor-pointer"
            >
              <Loader2 v-if="submitting" class="w-3.5 h-3.5 animate-spin" />
              <Send v-else class="w-3.5 h-3.5" />
              <span>公开提交反馈</span>
            </button>
          </div>
        </div>
      </form>
    </div>
  </div>
</template>
