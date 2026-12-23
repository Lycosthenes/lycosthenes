<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  MessageSquareText,
  Send,
  Pin,
  Loader2,
  Bug,
  Lightbulb,
  MessageCircle,
  Smartphone,
  Monitor,
  ShieldCheck,
  AlertCircle,
  CheckCircle2,
  Lock,
} from 'lucide-vue-next'
import { api, getNickname, setNickname, type GuestbookMessageItem } from '../api/client'
import { isMobileDevice } from '../utils/biliLink'

const mode = ref<'open' | 'readonly' | 'hidden'>('open')
const items = ref<GuestbookMessageItem[]>([])
const loading = ref(true)
const filterCategory = ref<'all' | 'bug' | 'suggestion' | 'other'>('all')

const formCategory = ref<'bug' | 'suggestion' | 'other'>('suggestion')
const formNickname = ref(getNickname() || '')
const formContent = ref('')
const submitting = ref(false)
const submitErr = ref('')
const submitOk = ref('')

const isMobile = isMobileDevice()
const charCount = computed(() => [...formContent.value.trim()].length)

const filteredItems = computed(() => {
  if (filterCategory.value === 'all') return items.value
  return items.value.filter((m) => m.category === filterCategory.value)
})

function categoryMeta(cat: string) {
  if (cat === 'bug') {
    return { label: '体验问题 / Bug', cls: 'bg-rose-500/15 text-rose-300 border-rose-500/35' }
  }
  if (cat === 'suggestion') {
    return { label: '功能建议', cls: 'bg-emerald-500/15 text-emerald-300 border-emerald-500/35' }
  }
  return { label: '其他留言', cls: 'bg-sky-500/15 text-sky-300 border-sky-500/35' }
}

function formatTime(iso: string): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso.slice(0, 16).replace('T', ' ')
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

async function loadMessages() {
  loading.value = true
  try {
    const res = await api.listGuestbook()
    mode.value = res.mode
    items.value = res.items || []
  } catch (e: any) {
    submitErr.value = e?.message || '加载留言失败'
  } finally {
    loading.value = false
  }
}

async function handleSubmit() {
  submitErr.value = ''
  submitOk.value = ''
  const text = formContent.value.trim()
  if ([...text].length < 2) {
    submitErr.value = '留言内容至少输入 2 个字'
    return
  }
  if ([...text].length > 400) {
    submitErr.value = '请控制在 400 字以内'
    return
  }
  submitting.value = true
  try {
    const nick = formNickname.value.trim()
    if (nick) setNickname(nick)
    const res = await api.createGuestbookMessage({
      category: formCategory.value,
      content: text,
      nickname: nick || undefined,
      device_type: isMobile ? 'mobile' : 'desktop',
    })
    formContent.value = ''
    submitOk.value = '感谢反馈！留言已发布。'
    if (res.item) {
      // 插入到所有置顶消息之后
      const firstNonPinned = items.value.findIndex((x) => !x.pinned)
      if (firstNonPinned === -1) {
        items.value.push(res.item)
      } else {
        items.value.splice(firstNonPinned, 0, res.item)
      }
    } else {
      await loadMessages()
    }
    window.setTimeout(() => {
      submitOk.value = ''
    }, 4500)
  } catch (e: any) {
    submitErr.value = e?.message || '提交失败，请稍后重试'
  } finally {
    submitting.value = false
  }
}

onMounted(loadMessages)
</script>

<template>
  <div class="max-w-3xl mx-auto px-4 py-6 sm:py-8 space-y-6">
    <!-- 顶部说明 -->
    <div class="rounded-2xl bg-gradient-to-br from-slate-900 via-slate-900 to-emerald-950/35 border border-slate-800 p-5 sm:p-6 shadow-xl">
      <div class="flex items-start justify-between gap-3">
        <div>
          <h1 class="text-xl sm:text-2xl font-bold text-white tracking-tight flex items-center gap-2">
            <MessageSquareText class="w-6 h-6 text-emerald-400 shrink-0" />
            <span>临时使用反馈留言区</span>
            <span class="px-2 py-0.5 rounded-full text-[11px] font-semibold bg-emerald-500/15 text-emerald-300 border border-emerald-500/35">
              临时收集
            </span>
          </h1>
          <p class="text-xs sm:text-sm text-slate-400 mt-1.5 leading-relaxed">
            站点持续迭代中，欢迎留下你遇到的卡顿/报错、操作不顺手的地方，或希望新增的功能想法。大家也可以直接看到站长回复进度，避免重复提单。
          </p>
        </div>
      </div>
    </div>

    <!-- 关闭/只读提示 -->
    <div
      v-if="mode === 'hidden'"
      class="rounded-2xl bg-slate-900 border border-slate-800 p-10 text-center space-y-2"
    >
      <Lock class="w-8 h-8 text-slate-500 mx-auto" />
      <p class="text-sm font-semibold text-slate-200">本轮临时反馈收集已结束</p>
      <p class="text-xs text-slate-500">如需报告切片或游戏名称错误，仍可在对应场次工作台点击「反馈纠错」。</p>
    </div>

    <template v-else>
      <div
        v-if="mode === 'readonly'"
        class="rounded-xl bg-amber-500/10 border border-amber-500/30 px-4 py-3 text-xs text-amber-200 flex items-center gap-2"
      >
        <Lock class="w-4 h-4 shrink-0 text-amber-400" />
        <span>本轮临时使用反馈已结束收集，当前为只读归档展示，感谢大家的建议！</span>
      </div>

      <!-- 极简发帖框（仅开放状态显示） -->
      <div
        v-if="mode === 'open'"
        class="rounded-2xl bg-slate-900 border border-slate-800 p-4 sm:p-5 space-y-3.5 shadow-lg"
      >
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex flex-wrap items-center gap-1.5">
            <button
              type="button"
              @click="formCategory = 'bug'"
              class="px-3 py-1.5 rounded-lg text-xs font-medium border inline-flex items-center gap-1.5 transition cursor-pointer"
              :class="
                formCategory === 'bug'
                  ? 'bg-rose-500/20 text-rose-200 border-rose-500/50'
                  : 'bg-slate-950 text-slate-400 border-slate-800 hover:text-slate-200'
              "
            >
              <Bug class="w-3.5 h-3.5" />
              体验问题 / Bug
            </button>
            <button
              type="button"
              @click="formCategory = 'suggestion'"
              class="px-3 py-1.5 rounded-lg text-xs font-medium border inline-flex items-center gap-1.5 transition cursor-pointer"
              :class="
                formCategory === 'suggestion'
                  ? 'bg-emerald-500/20 text-emerald-200 border-emerald-500/50'
                  : 'bg-slate-950 text-slate-400 border-slate-800 hover:text-slate-200'
              "
            >
              <Lightbulb class="w-3.5 h-3.5" />
              功能建议
            </button>
            <button
              type="button"
              @click="formCategory = 'other'"
              class="px-3 py-1.5 rounded-lg text-xs font-medium border inline-flex items-center gap-1.5 transition cursor-pointer"
              :class="
                formCategory === 'other'
                  ? 'bg-sky-500/20 text-sky-200 border-sky-500/50'
                  : 'bg-slate-950 text-slate-400 border-slate-800 hover:text-slate-200'
              "
            >
              <MessageCircle class="w-3.5 h-3.5" />
              其他留言
            </button>
          </div>

          <input
            v-model="formNickname"
            type="text"
            maxlength="24"
            placeholder="称呼（可选，留空匿名）"
            class="w-full sm:w-44 px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-xs text-slate-100 placeholder:text-slate-500 focus:outline-none focus:border-emerald-500/60"
          />
        </div>

        <textarea
          v-model="formContent"
          rows="3"
          maxlength="400"
          placeholder="说说你用起来哪里不顺手、遇到了什么问题，或者希望加什么功能？（支持直接写 BV 号或日期，最多 400 字）"
          class="w-full px-3.5 py-2.5 rounded-xl bg-slate-950 border border-slate-800 text-sm text-slate-100 placeholder:text-slate-500 focus:outline-none focus:border-emerald-500/60 resize-y leading-relaxed"
        />

        <div v-if="submitErr" class="flex items-center gap-1.5 text-xs text-rose-300 bg-rose-950/40 border border-rose-500/30 rounded-lg px-3 py-2">
          <AlertCircle class="w-3.5 h-3.5 shrink-0" />
          <span>{{ submitErr }}</span>
        </div>
        <div v-if="submitOk" class="flex items-center gap-1.5 text-xs text-emerald-300 bg-emerald-950/40 border border-emerald-500/30 rounded-lg px-3 py-2">
          <CheckCircle2 class="w-3.5 h-3.5 shrink-0" />
          <span>{{ submitOk }}</span>
        </div>

        <div class="flex items-center justify-between gap-3">
          <div class="text-[11px] text-slate-500 flex items-center gap-2">
            <span class="inline-flex items-center gap-1">
              <Smartphone v-if="isMobile" class="w-3 h-3" />
              <Monitor v-else class="w-3 h-3" />
              自动标注为{{ isMobile ? '手机端' : '桌面端' }}
            </span>
            <span>·</span>
            <span :class="charCount > 400 ? 'text-rose-400' : ''">{{ charCount }}/400</span>
          </div>

          <button
            type="button"
            :disabled="submitting || charCount < 2"
            @click="handleSubmit"
            class="px-4 py-2 rounded-xl bg-emerald-600 hover:bg-emerald-500 disabled:opacity-45 disabled:cursor-not-allowed text-xs font-semibold text-white inline-flex items-center gap-1.5 transition cursor-pointer shadow"
          >
            <Loader2 v-if="submitting" class="w-3.5 h-3.5 animate-spin" />
            <Send v-else class="w-3.5 h-3.5" />
            <span>提交留言</span>
          </button>
        </div>
      </div>

      <!-- 分类筛选栏 -->
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="flex flex-wrap items-center gap-1.5">
          <button
            v-for="tab in [
              { k: 'all', label: `全部 (${items.length})` },
              { k: 'bug', label: '体验问题 / Bug' },
              { k: 'suggestion', label: '功能建议' },
              { k: 'other', label: '其他留言' },
            ]"
            :key="tab.k"
            @click="filterCategory = tab.k as any"
            class="px-3 py-1 rounded-full text-xs border transition cursor-pointer"
            :class="
              filterCategory === tab.k
                ? 'bg-slate-100 text-slate-950 border-slate-100 font-semibold'
                : 'bg-slate-900 text-slate-400 border-slate-800 hover:text-slate-200'
            "
          >
            {{ tab.label }}
          </button>
        </div>
      </div>

      <!-- 留言列表 -->
      <div v-if="loading" class="py-16 text-center text-slate-400 flex flex-col items-center gap-2">
        <Loader2 class="w-6 h-6 animate-spin text-emerald-400" />
        <span class="text-xs">正在加载留言...</span>
      </div>

      <div v-else-if="filteredItems.length === 0" class="rounded-2xl bg-slate-900 border border-slate-800 py-14 text-center text-xs text-slate-500">
        还没有留言，欢迎成为第一个提建议的人！
      </div>

      <div v-else class="space-y-3">
        <article
          v-for="msg in filteredItems"
          :key="msg.id"
          class="rounded-2xl bg-slate-900 border p-4 sm:p-5 space-y-3 transition"
          :class="msg.pinned ? 'border-amber-500/45 bg-amber-950/10' : 'border-slate-800'"
        >
          <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
            <div class="flex flex-wrap items-center gap-1.5">
              <span
                v-if="msg.pinned"
                class="px-2 py-0.5 rounded bg-amber-500/20 text-amber-300 border border-amber-500/40 text-[11px] font-semibold inline-flex items-center gap-1"
              >
                <Pin class="w-3 h-3" />
                置顶
              </span>
              <span
                class="px-2 py-0.5 rounded border text-[11px] font-medium"
                :class="categoryMeta(msg.category).cls"
              >
                {{ categoryMeta(msg.category).label }}
              </span>
              <span class="font-semibold text-slate-200">
                {{ msg.nickname || '热心观众' }}
              </span>
              <span
                v-if="msg.trust_level !== undefined && msg.trust_level > 0"
                class="px-1.5 py-0.5 rounded bg-sky-500/15 text-sky-300 border border-sky-500/30 text-[10px] font-semibold"
              >
                Lv.{{ msg.trust_level }}
              </span>
              <span
                v-if="msg.is_mine"
                class="px-1.5 py-0.5 rounded bg-emerald-500/15 text-emerald-300 text-[10px]"
              >
                我
              </span>
            </div>

            <div class="flex items-center gap-2 text-[11px] text-slate-500">
              <span v-if="msg.device_type === 'mobile'" class="inline-flex items-center gap-0.5">
                <Smartphone class="w-3 h-3" /> 手机端
              </span>
              <span v-else-if="msg.device_type === 'desktop'" class="inline-flex items-center gap-0.5">
                <Monitor class="w-3 h-3" /> 桌面端
              </span>
              <span class="font-mono">{{ formatTime(msg.created_at) }}</span>
            </div>
          </div>

          <!-- 纯文本渲染防 XSS -->
          <p class="text-sm text-slate-100 whitespace-pre-wrap break-words leading-relaxed">
            {{ msg.content }}
          </p>

          <!-- 站长回复 -->
          <div
            v-if="msg.admin_reply"
            class="rounded-xl bg-amber-500/10 border border-amber-500/30 px-3.5 py-2.5 space-y-1"
          >
            <div class="flex items-center justify-between gap-2 text-[11px]">
              <span class="font-semibold text-amber-300 inline-flex items-center gap-1">
                <ShieldCheck class="w-3.5 h-3.5" />
                站长回复
              </span>
              <span v-if="msg.admin_reply_at" class="font-mono text-amber-300/60">
                {{ formatTime(msg.admin_reply_at) }}
              </span>
            </div>
            <p class="text-xs sm:text-sm text-amber-100/95 whitespace-pre-wrap break-words leading-relaxed">
              {{ msg.admin_reply }}
            </p>
          </div>
        </article>
      </div>
    </template>
  </div>
</template>
