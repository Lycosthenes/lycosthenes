<script setup lang="ts">
import { feedbackCategoryLabel } from '../utils/feedbackMeta'
import { computed, onUnmounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  ShieldCheck, ArrowUpRight, RefreshCw, MessagesSquare, GitCompare, History, CheckCircle2, LockKeyhole, LogOut,
} from 'lucide-vue-next'
import { moderation, type ReviewAction, type ReviewTask, type ReviewConflict, type ReviewEvent } from '../api/moderation'
import { useIdentityStore, useSiteStore } from '../stores/appStore'
import { formatTimestamp } from '../utils/format'
import { isMobileViewport } from '../utils/biliLink'

const { can, identity, loadIdentity } = useIdentityStore()
const { siteInfo, refreshSiteInfo } = useSiteStore()
const router = useRouter()
const tabs = [
  { key: 'tasks', name: '纠错反馈', icon: MessagesSquare, permission: 'feedback.review' },
  { key: 'conflicts', name: '切片冲突', icon: GitCompare, permission: 'segment.inspect' },
  { key: 'history', name: '我的处理记录', icon: History, permission: 'moderation.history' },
] as const
type Tab = typeof tabs[number]['key']
const tab = ref<Tab>('tasks')
const states = { mine: '我正在处理', open: '待处理', busy: '其他人处理中', escalated: '已转交站长' }
const actions: Record<string, string> = {
  moderation_assign: '接手处理', moderation_release: '放回待处理', moderation_resolve: '核验结单', moderation_escalate: '转交站长',
}
const conflictsLabel: Record<string, string> = {
  diff_game: '游戏不同', diff_subtag: '玩法不同', duplicate_range: '区间重复', duplicate_user: '重复标注',
}
const tasks = ref<ReviewTask[]>([])
const conflicts = ref<ReviewConflict[]>([])
const history = ref<ReviewEvent[]>([])
const until = ref('')
const busy = ref(false)
const error = ref('')
const notice = ref('')
const reason = ref('')
const target = ref<number>()
const more = ref(false)
const page = ref(1)
const writable = computed(() => !siteInfo.value?.readonly_mode && !busy.value)
const empty = computed(() => !(tab.value === 'tasks' ? tasks : tab.value === 'conflicts' ? conflicts : history).value.length)
const clock = (iso: string) => new Date(iso).toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' })
const desktop = !isMobileViewport()
function workbench(bvid: string | undefined, uuid?: string, id?: number) {
  if (!desktop || !bvid || !/^BV[a-zA-Z0-9]{10}$/.test(bvid)) return ''
  const query = new URLSearchParams()
  if (uuid) query.set('seg', uuid)
  if (id) query.set('fb', String(id))
  return '/workbench/' + bvid + '?' + query
}

// The session remains in this page's memory only, never in shared browser storage.
let session = ''
let generation = 0
let timer: number | undefined
function reset() {
  generation++
  window.clearTimeout(timer)
  session = ''
  until.value = notice.value = error.value = reason.value = ''
  busy.value = false
  target.value = undefined
  tasks.value = []
  conflicts.value = []
  history.value = []
  page.value = 1
  more.value = false
  tab.value = 'tasks'
}
watch(() => [identity.value?.public_user_id, can('feedback.review')] as const, ([id, allowed], [previous]) => {
  if (!allowed || id !== previous) {
    reset()
    if (!allowed) void router.replace('/identify')
  }
})
onUnmounted(reset)

async function run(fn: (version: number) => Promise<void>) {
  if (busy.value) return
  const version = generation
  busy.value = true
  error.value = notice.value = ''
  try {
    await fn(version)
  } catch (e) {
    if (version !== generation) return
    const status = (e as { status?: number })?.status
    if (status === 401 || status === 403) {
      reset()
      void loadIdentity(true)
    }
    if (status === 409) tasks.value = []
    error.value = e instanceof Error ? e.message : '请稍后重试'
  } finally {
    if (generation === version) busy.value = false
  }
}

async function load(version: number, next: Tab, index: number) {
  target.value = undefined
  reason.value = ''
  if (next === 'tasks') {
    const result = await moderation.tasks(session, index)
    if (version !== generation) return
    tasks.value = result.items
    more.value = result.more
    page.value = index
  } else if (next === 'conflicts') {
    const result = await moderation.conflicts(session)
    if (version !== generation) return
    conflicts.value = result.items
  } else {
    const result = await moderation.history(session)
    if (version !== generation) return
    history.value = result.items
  }
  tab.value = next
}

function start() {
  void run(async version => {
    const res = await moderation.start()
    if (generation !== version) return
    session = res.session
    until.value = res.expires_at
    timer = window.setTimeout(() => {
      reset()
      notice.value = '管理会话已到期，可以重新开启。'
    }, Math.max(0, Date.parse(res.expires_at) - Date.now()))
    await load(version, 'tasks', 1)
  })
}
function exit() {
  void run(async version => {
    await moderation.exit(session)
    if (version === generation) reset()
  })
}
function show(next: Tab, index = 1) {
  void run(version => load(version, next, index))
}
function act(task: ReviewTask, action: ReviewAction) {
  if (!writable.value) return
  if (action === 'resolve' && !window.confirm('已对照录像核验修正提议？确认后将关闭这条反馈，切片内容和排序保持不变。')) return
  void run(async version => {
    await moderation.act(session, task, action, action === 'escalate' ? reason.value.trim() : undefined)
    if (generation !== version) return
    if (action === 'resolve') void refreshSiteInfo()
    await load(version, 'tasks', page.value)
    if (generation === version) notice.value = '反馈 #' + task.id + ' · 已' + actions['moderation_' + action]
  })
}
</script>

<template>
  <div class="mx-auto max-w-5xl px-4 py-7 sm:py-10">
    <div class="flex flex-wrap items-center justify-between gap-3 mb-6">
      <h1 class="flex items-center gap-3 text-2xl font-semibold"><ShieldCheck class="text-teal-300" />协作管理</h1>
      <div v-if="until" class="flex items-center gap-2 text-xs text-slate-400">
        {{ clock(until) }} 到期
        <button class="control" :disabled="busy" @click="show(tab, page)"><RefreshCw class="size-3.5" :class="{ 'animate-spin': busy }" />刷新</button>
        <button class="control" :disabled="busy" @click="exit"><LogOut class="size-3.5" />退出管理</button>
      </div>
    </div>
    <p v-if="error" role="alert" class="mb-4 rounded-lg bg-rose-500/10 p-3 text-sm text-rose-200">{{ error }}</p>
    <p v-if="notice" role="status" class="mb-4 text-sm text-teal-300">{{ notice }}</p>
    <section v-if="!until" class="panel p-6 sm:p-9">
      <h2 class="font-semibold text-lg mb-2">你好，{{ identity?.nickname || '协作者' }}</h2>
      <p class="text-sm text-slate-300 leading-7">你可以处理观众反馈、核验社区提议和查看冲突。需要改动原切片时，请转交站长。</p>
      <p class="text-sm text-slate-400 leading-7">管理会话有效期为 30 分钟，刷新或离开此页后需要重新开启。处理操作会记入审计日志。</p>
      <button class="control primary mt-6" :disabled="busy || !can('feedback.review')" @click="start">开启管理会话 <ArrowUpRight class="size-4" /></button>
    </section>
    <template v-else>
      <nav class="flex flex-wrap gap-2 mb-5" aria-label="协作管理">
        <button v-for="item in tabs.filter(t => can(t.permission))" :key="item.key"
          class="control" :aria-pressed="tab === item.key" :disabled="busy" @click="show(item.key)">
          <component :is="item.icon" class="size-4" />{{ item.name }}
        </button>
      </nav>
      <p v-if="siteInfo?.readonly_mode" class="mb-4 text-sm text-amber-300">站点处于只读维护状态，暂时无法处理任务。</p>
      <div v-if="tab === 'tasks'" class="space-y-3">
        <article v-for="task in tasks" :key="task.id" class="panel p-4 sm:p-5 space-y-4">
          <div class="flex flex-wrap items-center gap-2 text-xs text-slate-400">
            <strong class="text-teal-300">{{ states[task.state] }}</strong>
            <span v-if="task.until">至 {{ clock(task.until) }}</span>
            <span>#{{ task.id }}</span><span>{{ task.date }}</span>
            <span>{{ feedbackCategoryLabel(task.category, 'moderation') }}</span><span v-if="task.agreements">{{ task.agreements }} 人同感</span>
          </div>
          <p class="text-sm break-words whitespace-pre-wrap">{{ task.message }}</p>
          <div v-if="task.current || task.proposal" class="grid gap-2 sm:grid-cols-2">
            <template v-for="(seg, i) in [task.current, task.proposal]" :key="i">
              <div v-if="seg" class="rounded-lg bg-slate-950/75 px-3 py-2 text-sm">
                <div class="text-xs text-slate-400 mb-1">{{ i ? '修正提议' : '原切片' }} <span v-if="seg.locked">· 已锁定</span></div>
                {{ seg.game }} {{ seg.sub_tag }} <span class="text-slate-400 tabular-nums">{{ formatTimestamp(seg.start) }} – {{ formatTimestamp(seg.end) }}</span>
              </div>
            </template>
          </div>
          <div class="flex flex-wrap gap-2">
            <a v-if="workbench(task.bvid)" :href="workbench(task.bvid, task.current?.uuid, task.id)" target="_blank" rel="noopener" class="control">查看工作台 <ArrowUpRight class="size-3.5" /></a>
            <button v-if="task.state === 'open' && can('feedback.assign')" :disabled="!writable" class="control primary" @click="act(task, 'assign')">接手处理</button>
            <button v-if="task.can_resolve && can('feedback.resolve')" :disabled="!writable" class="control primary" @click="act(task, 'resolve')">核验结单</button>
            <button v-if="task.state === 'mine' && can('feedback.assign')" :disabled="!writable" class="control" @click="act(task, 'release')">放回待处理</button>
            <button v-if="['mine', 'open'].includes(task.state) && can('feedback.escalate')" :disabled="!writable" class="control" @click="target = task.id; reason = ''">转交站长</button>
          </div>
          <p v-if="task.state === 'mine' && !task.can_resolve" class="text-xs text-slate-400">当前没有可由你独立核验的修正提议。需要进一步处理时可转交站长。</p>
          <form v-if="task.id === target" class="flex gap-2 flex-wrap" @submit.prevent="act(task,'escalate')">
            <input v-model="reason" maxlength="300" aria-label="转交原因" placeholder="转交原因（仅站长可见，2 至 300 字）"
              class="min-w-0 basis-64 flex-1 rounded-lg border border-slate-700 bg-slate-950 p-2 text-sm" />
            <button class="control primary" :disabled="!writable || reason.trim().length < 2">确认转交</button>
            <button class="control" type="button" @click="target = undefined">取消</button>
          </form>
        </article>
        <div v-if="page > 1 || more" class="flex gap-3 justify-center items-center text-sm">
          <button class="control" :disabled="busy || page === 1" @click="show('tasks', page-1)">上一页</button>
          第 {{ page }} 页
          <button class="control" :disabled="busy || !more" @click="show('tasks', page+1)">下一页</button>
        </div>
      </div>
      <div v-if="tab === 'conflicts'" class="space-y-3">
        <article v-for="group in conflicts" :key="group.session_id + ':' + group.segments[0]?.uuid" class="panel p-5">
          <div class="flex flex-wrap gap-3 text-sm items-center mb-3">
            <strong>{{ group.date }}</strong>
            <span class="text-amber-300">{{ conflictsLabel[group.reason] || '区间重叠' }}</span>
            <span class="text-slate-400">重叠 {{ formatTimestamp(group.overlap) }}</span>
            <a v-if="workbench(group.bvid)" :href="workbench(group.bvid, group.segments[0]?.uuid)" target="_blank" rel="noopener" class="control ml-auto">查看工作台 <ArrowUpRight class="size-3.5" /></a>
          </div>
          <div v-for="seg in group.segments" :key="seg.uuid" class="border-t border-slate-800 py-2 flex flex-wrap items-center gap-3 text-sm">
            <span class="tabular-nums text-slate-400">{{ formatTimestamp(seg.start) }} – {{ formatTimestamp(seg.end) }}</span>
            {{ seg.game }} {{ seg.sub_tag }} <LockKeyhole v-if="seg.locked" aria-label="已锁定" class="size-3.5 text-amber-300" />
          </div>
        </article>
      </div>
      <div v-if="tab === 'history' && history.length" class="panel px-5 divide-y divide-slate-800">
        <div v-for="(row,i) in history" :key="i" class="flex flex-wrap gap-3 items-center py-3 text-sm">
          <span class="text-teal-300">{{ actions[row.action] }}</span>
          <span>反馈 #{{ row.target_id }}</span>
          <time class="text-slate-400 ml-auto text-xs">{{ new Date(row.created_at).toLocaleString('zh-CN') }}</time>
        </div>
      </div>
      <div v-if="empty && !error" class="panel py-14 text-center text-slate-400 text-sm">
        <CheckCircle2 v-if="!busy" class="mx-auto size-7 text-teal-400 mb-3" />
        {{ busy ? '正在加载…' : tab === 'tasks' ? '暂无待处理的纠错反馈' : tab === 'conflicts' ? '暂无切片冲突' : '暂无处理记录' }}
      </div>
    </template>
  </div>
</template>

<style scoped>
.panel { border: 1px solid #1e293b; border-radius: 1rem; background: #0f172a; }
.control {
  display: inline-flex; align-items: center; justify-content: center; gap: .375rem;
  border: 1px solid #334155; border-radius: .5rem; padding: .5rem .85rem; font-size: .82rem;
  background: #111c31; color: #cbd5e1; cursor: pointer;
}
.control:hover:not(:disabled) { border-color: #5eead4; color: #99f6e4; }
.control[aria-pressed="true"] { background: #0c353c; border-color: #115e59; color: #99f6e4; }
.control.primary { color: #042f2e; background: #5eead4; border-color: transparent; font-weight: 600; }
.control.primary:hover:not(:disabled) { background: #99f6e4; color: #042f2e; }
.control:disabled { opacity: .5; cursor: default; }
</style>
