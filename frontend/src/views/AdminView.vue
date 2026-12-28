<script setup lang="ts">
import { defineAsyncComponent, onMounted, onUnmounted, ref } from 'vue'
import {
  Activity,
  AlertCircle,
  Bell,
  Bot,
  CheckCircle2,
  Download,
  Film,
  Gamepad2,
  Layers,
  LayoutDashboard,
  ListChecks,
  Loader2,
  RefreshCw,
  ShieldAlert,
  Users,
} from 'lucide-vue-next'
import {
  api,
  getAdminToken,
  setAdminToken,
  type AdminOverview,
  type IdentityProfile,
} from '../api/client'
import AdminOpsDashboard from '../components/admin/AdminOpsDashboard.vue'
import AdminGamesManager from '../components/admin/AdminGamesManager.vue'
import AdminAISettings from '../components/admin/AdminAISettings.vue'
import AdminTaskCenter from '../components/admin/AdminTaskCenter.vue'
import AdminCurationPanel, { type CurationSubTab } from '../components/admin/AdminCurationPanel.vue'
import AdminCommunityPanel, { type CommunitySubTab } from '../components/admin/AdminCommunityPanel.vue'
import AdminSessionsManager from '../components/admin/AdminSessionsManager.vue'

const AdminMonitor = defineAsyncComponent(() => import('../components/admin/AdminMonitor.vue'))

type AdminTab = 'overview' | 'monitor' | 'tasks' | 'curation' | 'sessions' | 'games' | 'community'
type OverviewSubTab = 'ops' | 'config'
type TasksSubTab = 'ai_queue' | 'sync_runs' | 'alerts'

const identity = ref<IdentityProfile | null>(null)
const tokenInput = ref(getAdminToken())
const checkingAuth = ref(true)
const authError = ref('')

const activeTab = ref<AdminTab>('overview')
const overviewSubTab = ref<OverviewSubTab>('ops')
const tasksSubTab = ref<TasksSubTab>('ai_queue')
const curationSubTab = ref<CurationSubTab>('conflicts')
const communitySubTab = ref<CommunitySubTab>('feedback')
const overview = ref<AdminOverview | null>(null)
const loading = ref(false)
const reloadNonce = ref(0)
const toast = ref<{ type: 'ok' | 'err'; text: string } | null>(null)

function showToast(type: 'ok' | 'err', text: string) {
  toast.value = { type, text }
  window.setTimeout(() => {
    if (toast.value?.text === text) toast.value = null
  }, 3800)
}

async function refreshOverviewOnly() {
  try {
    overview.value = await api.admin.getOverview()
  } catch {
    // ignore background refresh error
  }
}

async function checkAuthAndLoad() {
  checkingAuth.value = true
  authError.value = ''
  try {
    identity.value = await api.getIdentityMe()
    if (identity.value.is_admin) {
      await loadOverviewAndTab()
    }
  } catch (e: any) {
    authError.value = e.message || '无法连接后端服务'
  } finally {
    checkingAuth.value = false
  }
}

async function unlockAdmin() {
  authError.value = ''
  setAdminToken(tokenInput.value)
  await checkAuthAndLoad()
  if (!identity.value?.is_admin) {
    authError.value = '管理员密钥无效，请核对后端启动日志或数据库 app_settings 中的 ADMIN_TOKEN'
  }
}

async function loadOverviewAndTab() {
  loading.value = true
  try {
    overview.value = await api.admin.getOverview()
    reloadNonce.value++
  } catch (e: any) {
    showToast('err', e.message || '加载后台数据失败')
  } finally {
    loading.value = false
  }
}

function switchTab(tab: AdminTab, sub?: string) {
  activeTab.value = tab
  if (tab === 'overview' && (sub === 'ops' || sub === 'config')) overviewSubTab.value = sub
  if (tab === 'tasks' && (sub === 'ai_queue' || sub === 'sync_runs' || sub === 'alerts')) tasksSubTab.value = sub
  if (tab === 'curation' && (sub === 'conflicts' || sub === 'active' || sub === 'trash' || sub === 'claims')) {
    curationSubTab.value = sub
  }
  if (
    tab === 'community' &&
    (sub === 'feedback' ||
      sub === 'requests' ||
      sub === 'guestbook' ||
      sub === 'users' ||
      sub === 'clusters' ||
      sub === 'radar' ||
      sub === 'votes' ||
      sub === 'audit')
  ) {
    communitySubTab.value = sub
  }
}

// 兼容子组件内部发出的旧 Tab 跳转名
function jumpLegacyTab(target: string) {
  switch (target) {
    case 'dashboard':
    case 'overview':
      return switchTab('overview', 'ops')
    case 'ai_alerts':
      return switchTab('overview', 'config')
    case 'tasks':
      return switchTab('tasks', 'ai_queue')
    case 'conflicts':
      return switchTab('curation', 'conflicts')
    case 'segments':
      return switchTab('curation', 'active')
    case 'claims':
      return switchTab('curation', 'claims')
    case 'inbox':
      return switchTab('community', 'feedback')
    case 'contributors':
      return switchTab('community', 'users')
    case 'audit':
      return switchTab('community', 'audit')
    case 'games':
      return switchTab('games')
    case 'sessions':
      return switchTab('sessions')
    default:
      return switchTab('overview', 'ops')
  }
}

async function handleExportBackup() {
  try {
    const data = await api.admin.exportSnapshot()
    const blob = new Blob([JSON.stringify(data, null, 2)], { type: 'application/json' })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `biliup-datacenter-backup-${new Date().toISOString().slice(0, 10)}.json`
    a.click()
    URL.revokeObjectURL(url)
    showToast('ok', '全库 JSON 备份已生成并开始下载')
  } catch (e: any) {
    showToast('err', e.message || '导出备份失败')
  }
}

function handleIdentityEvent() {
  void checkAuthAndLoad()
}

onMounted(() => {
  window.addEventListener('biliup:identity-changed', handleIdentityEvent)
  void checkAuthAndLoad()
})

onUnmounted(() => {
  window.removeEventListener('biliup:identity-changed', handleIdentityEvent)
})
</script>

<template>
  <div class="max-w-7xl mx-auto px-4 py-6 space-y-5">
    <!-- Toast -->
    <div
      v-if="toast"
      class="fixed bottom-5 right-5 z-50 px-4 py-3 rounded-xl border shadow-2xl text-xs font-medium flex items-center gap-2 max-w-md"
      :class="
        toast.type === 'ok'
          ? 'bg-emerald-950/95 border-emerald-500/50 text-emerald-200'
          : 'bg-rose-950/95 border-rose-500/50 text-rose-200'
      "
    >
      <CheckCircle2 v-if="toast.type === 'ok'" class="w-4 h-4 shrink-0 text-emerald-400" />
      <AlertCircle v-else class="w-4 h-4 shrink-0 text-rose-400" />
      <span>{{ toast.text }}</span>
    </div>

    <!-- 未验证 / 非管理员解锁页 -->
    <div v-if="checkingAuth" class="py-20 flex flex-col items-center gap-3 text-slate-400">
      <Loader2 class="w-8 h-8 animate-spin text-amber-400" />
      <span class="text-sm">正在校验管理员权限...</span>
    </div>

    <div
      v-else-if="!identity?.is_admin"
      class="max-w-md mx-auto my-12 p-6 rounded-2xl bg-slate-900 border border-slate-800 shadow-2xl space-y-4"
    >
      <div class="flex items-center gap-2.5 text-amber-300 font-bold text-lg">
        <ShieldAlert class="w-6 h-6" />
        <span>管理员后台访问验证</span>
      </div>
      <p class="text-xs text-slate-400 leading-relaxed">
        此页面仅限本机管理端口（127.0.0.1:8081）站长使用，用于冲突裁决、众包认领审核撤回、切片批量治理与回收站、反捣乱风控、游戏与场次维护以及 SQLite 热备份。
      </p>
      <div class="space-y-2">
        <label class="block text-xs text-slate-300">请输入管理员密钥 (ADMIN_TOKEN)</label>
        <input
          v-model="tokenInput"
          type="password"
          placeholder="粘贴后端 ADMIN_TOKEN"
          @keyup.enter="unlockAdmin"
          class="w-full px-3 py-2.5 rounded-xl bg-slate-950 border border-slate-700 text-sm font-mono text-slate-100 focus:outline-none focus:border-amber-500"
        />
      </div>
      <div v-if="authError" class="text-xs text-rose-400 flex items-center gap-1.5">
        <AlertCircle class="w-4 h-4 shrink-0" />
        <span>{{ authError }}</span>
      </div>
      <button
        @click="unlockAdmin"
        class="w-full py-2.5 rounded-xl bg-amber-600 hover:bg-amber-500 text-sm font-semibold text-white cursor-pointer transition"
      >
        解锁后台管理中心
      </button>
    </div>

    <!-- 已认证管理员控制台 -->
    <template v-else>
      <div class="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 class="text-2xl font-bold text-slate-100 flex flex-wrap items-center gap-2.5">
            <ShieldAlert class="w-6 h-6 text-amber-400" />
            <span>管理员数据治理后台</span>
            <span
              v-if="overview?.pure_data_mode"
              class="px-2 py-0.5 rounded-full text-xs bg-emerald-500/20 text-emerald-300 border border-emerald-500/40"
            >
              纯数据中心模式
            </span>
            <span
              v-if="overview?.readonly_mode"
              class="px-2 py-0.5 rounded-full text-xs bg-rose-500/20 text-rose-300 border border-rose-500/40"
            >
              🔒 只读维护中
            </span>
          </h1>
          <p class="text-xs text-slate-400 mt-1">
            冲突裁决 · 众包认领审核撤回 · 切片批量治理与回收站 · IP 关联风控 · 异常体检 · SQLite 热备份
          </p>
        </div>

        <div class="flex items-center gap-2">
          <button
            @click="loadOverviewAndTab"
            :disabled="loading"
            class="px-3 py-2 rounded-xl border border-slate-700 bg-slate-900 hover:bg-slate-800 text-xs text-slate-200 inline-flex items-center gap-1.5 cursor-pointer"
          >
            <RefreshCw class="w-3.5 h-3.5" :class="loading ? 'animate-spin' : ''" />
            刷新全部
          </button>
          <button
            @click="handleExportBackup"
            class="px-3.5 py-2 rounded-xl bg-sky-600 hover:bg-sky-500 text-xs font-semibold text-white inline-flex items-center gap-1.5 cursor-pointer"
          >
            <Download class="w-3.5 h-3.5" />
            导出 JSON 快照
          </button>
        </div>
      </div>

      <!-- AI 熔断 / 系统未读告警全局横幅 -->
      <div
        v-if="overview?.stats?.ai_circuit_broken || (overview?.stats?.unacked_alerts || 0) > 0"
        class="rounded-2xl border px-4 py-3 flex flex-wrap items-center justify-between gap-3 text-xs"
        :class="
          overview?.stats?.ai_circuit_broken
            ? 'bg-rose-500/15 border-rose-500/40 text-rose-100'
            : 'bg-amber-500/12 border-amber-500/35 text-amber-100'
        "
      >
        <div class="flex items-center gap-2.5">
          <Bell class="w-4 h-4 shrink-0" :class="overview?.stats?.ai_circuit_broken ? 'text-rose-400' : 'text-amber-400'" />
          <span>
            <strong v-if="overview?.stats?.ai_circuit_broken">AI 识别已触发熔断保护</strong>
            <strong v-else>收到 {{ overview?.stats?.unacked_alerts }} 条未读系统告警</strong>
            <span class="opacity-85 ml-1.5">
              {{
                overview?.stats?.ai_circuit_broken
                  ? `（当前未读告警 ${overview?.stats?.unacked_alerts || 0} 条，请检查 API 额度/余额或外部引擎状态）`
                  : '（包含 AI 额度预警、上游异常或 B 站风控退避事件）'
              }}
            </span>
          </span>
        </div>
        <button
          @click="switchTab('tasks', 'alerts')"
          class="px-3 py-1.5 rounded-lg bg-slate-950/70 hover:bg-slate-900 border border-white/15 font-semibold cursor-pointer"
        >
          立即前往任务与告警中心 →
        </button>
      </div>

      <!-- 今日待办 & 全库 KPI 卡片（点击卡片直达对应治理模块） -->
      <div v-if="overview?.stats" class="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-6 gap-3">
        <button
          @click="switchTab('curation', 'conflicts')"
          class="p-3.5 rounded-xl bg-slate-900 border border-slate-800 hover:border-rose-500/40 text-left transition cursor-pointer"
        >
          <div class="text-[11px] text-slate-400">重叠冲突待裁决</div>
          <div
            class="text-xl font-bold mt-1"
            :class="(overview.stats.overlap_conflicts || 0) > 0 ? 'text-rose-400' : 'text-emerald-400'"
          >
            {{ overview.stats.overlap_conflicts || 0 }}
          </div>
          <div class="text-[11px] text-slate-500 mt-0.5">争议低分 {{ overview.stats.disputed_segments }}</div>
        </button>

        <button
          @click="switchTab('curation', 'active')"
          class="p-3.5 rounded-xl bg-slate-900 border border-slate-800 hover:border-sky-500/40 text-left transition cursor-pointer"
        >
          <div class="text-[11px] text-slate-400">人工切片 / 24h 新增</div>
          <div class="text-xl font-bold text-sky-400 mt-1">
            {{ overview.stats.total_segments }}
            <span class="text-xs font-normal text-emerald-400">+{{ overview.stats.recent_segments_24h || 0 }}</span>
          </div>
          <div class="text-[11px] text-slate-500 mt-0.5">已锁 {{ overview.stats.locked_segments }} · 回收站 {{ overview.stats.trash_segments || 0 }}</div>
        </button>

        <button
          @click="switchTab('curation', 'claims')"
          class="p-3.5 rounded-xl bg-slate-900 border border-slate-800 hover:border-violet-500/40 text-left transition cursor-pointer"
        >
          <div class="text-[11px] text-slate-400">帮认游戏待认 / 24h 认领</div>
          <div class="text-xl font-bold text-violet-300 mt-1">
            {{ overview.stats.active_unconfirmed || 0 }}
            <span class="text-xs font-normal text-emerald-400">+{{ overview.stats.recent_claims_24h || 0 }}</span>
          </div>
          <div class="text-[11px] text-slate-500 mt-0.5">视觉草稿场次 {{ overview.stats.pending_ai_sessions }}</div>
        </button>

        <button
          @click="switchTab('community', 'feedback')"
          class="p-3.5 rounded-xl bg-slate-900 border border-slate-800 hover:border-amber-500/40 text-left transition cursor-pointer"
        >
          <div class="text-[11px] text-slate-400">待处理反馈 / 未回留言</div>
          <div
            class="text-xl font-bold mt-1"
            :class="(overview.stats.open_feedback || 0) + (overview.stats.guestbook_unreplied || 0) > 0 ? 'text-amber-300' : 'text-emerald-400'"
          >
            {{ overview.stats.open_feedback || 0 }} <span class="text-slate-600 text-sm">/</span> {{ overview.stats.guestbook_unreplied || 0 }}
          </div>
          <div class="text-[11px] text-slate-500 mt-0.5">点击进入社区收件箱</div>
        </button>

        <button
          @click="switchTab('community', 'users')"
          class="p-3.5 rounded-xl bg-slate-900 border border-slate-800 hover:border-rose-500/40 text-left transition cursor-pointer"
        >
          <div class="text-[11px] text-slate-400">贡献者 / 已影封</div>
          <div class="text-xl font-bold text-slate-100 mt-1">
            {{ overview.stats.total_contributors }}
            <span class="text-xs font-normal text-rose-400">/ {{ overview.stats.shadowbanned_users }}</span>
          </div>
          <div class="text-[11px] text-slate-500 mt-0.5">总投票 {{ overview.stats.total_votes }}</div>
        </button>

        <button
          @click="switchTab('sessions')"
          class="p-3.5 rounded-xl bg-slate-900 border border-slate-800 hover:border-indigo-500/40 text-left transition cursor-pointer"
        >
          <div class="text-[11px] text-slate-400">场次 / 视频 / 游戏</div>
          <div class="text-xl font-bold text-indigo-300 mt-1">
            {{ overview.stats.total_sessions }}
            <span class="text-xs font-normal text-slate-400">/ {{ overview.stats.total_games }} 款</span>
          </div>
          <div class="text-[11px] text-slate-500 mt-0.5">已人工打标 {{ overview.stats.tagged_sessions }} 场 · {{ overview.stats.total_videos }} 源</div>
        </button>
      </div>

      <!-- 主功能导航 Tab -->
      <div class="flex items-center gap-1.5 overflow-x-auto bg-slate-900/90 p-1.5 rounded-2xl border border-slate-800">
        <button
          @click="switchTab('overview')"
          class="px-3.5 py-2 rounded-xl text-xs font-semibold inline-flex items-center gap-1.5 whitespace-nowrap shrink-0 transition cursor-pointer"
          :class="activeTab === 'overview' ? 'bg-sky-500/20 text-sky-300 border border-sky-500/40' : 'text-slate-400 hover:text-slate-200 border border-transparent'"
        >
          <LayoutDashboard class="w-3.5 h-3.5" /> 概览与配置
        </button>

        <button
          @click="switchTab('monitor')"
          class="px-3.5 py-2 rounded-xl text-xs font-semibold inline-flex items-center gap-1.5 whitespace-nowrap shrink-0 transition cursor-pointer"
          :class="activeTab === 'monitor' ? 'bg-teal-500/20 text-teal-200 border border-teal-500/40' : 'text-slate-400 hover:text-slate-200 border border-transparent'"
        >
          <Activity class="w-3.5 h-3.5" /> 运行监控
        </button>

        <button
          @click="switchTab('tasks')"
          class="px-3.5 py-2 rounded-xl text-xs font-semibold inline-flex items-center gap-1.5 whitespace-nowrap shrink-0 transition cursor-pointer"
          :class="activeTab === 'tasks' ? 'bg-violet-500/20 text-violet-200 border border-violet-500/40' : 'text-slate-400 hover:text-slate-200 border border-transparent'"
        >
          <ListChecks class="w-3.5 h-3.5" /> 任务中心
          <span
            v-if="overview?.stats?.ai_circuit_broken"
            class="px-1.5 py-0.5 rounded-full text-[10px] font-bold bg-rose-500 text-white leading-none"
          >
            熔断
          </span>
          <span
            v-else-if="(overview?.stats?.ai_running_jobs || 0) + (overview?.stats?.ai_queued_jobs || 0) > 0 || overview?.stats?.sync_running"
            class="px-1.5 py-0.5 rounded-full text-[10px] font-bold bg-sky-500 text-slate-950 leading-none inline-flex items-center gap-1"
          >
            <Loader2 class="w-2.5 h-2.5 animate-spin" />
            {{ (overview?.stats?.ai_running_jobs || 0) + (overview?.stats?.ai_queued_jobs || 0) + (overview?.stats?.sync_running ? 1 : 0) }}
          </span>
          <span
            v-if="!overview?.stats?.ai_circuit_broken && overview?.stats?.unacked_alerts"
            class="px-1.5 py-0.5 rounded-full text-[10px] font-bold bg-amber-500 text-slate-950 leading-none"
          >
            {{ overview.stats.unacked_alerts }}
          </span>
        </button>

        <button
          @click="switchTab('curation')"
          class="px-3.5 py-2 rounded-xl text-xs font-semibold inline-flex items-center gap-1.5 whitespace-nowrap shrink-0 transition cursor-pointer"
          :class="activeTab === 'curation' ? 'bg-sky-500/20 text-sky-300 border border-sky-500/40' : 'text-slate-400 hover:text-slate-200 border border-transparent'"
        >
          <Layers class="w-3.5 h-3.5" /> 切片治理
          <span
            v-if="overview?.stats?.overlap_conflicts"
            class="px-1.5 py-0.5 rounded-full text-[10px] font-bold bg-rose-500 text-white leading-none"
          >
            {{ overview.stats.overlap_conflicts }}
          </span>
          <span
            v-else-if="overview?.stats?.active_unconfirmed"
            class="px-1.5 py-0.5 rounded-full text-[10px] bg-violet-500/25 text-violet-200 leading-none"
          >
            {{ overview.stats.active_unconfirmed }}
          </span>
        </button>

        <button
          @click="switchTab('sessions')"
          class="px-3.5 py-2 rounded-xl text-xs font-semibold inline-flex items-center gap-1.5 whitespace-nowrap shrink-0 transition cursor-pointer"
          :class="activeTab === 'sessions' ? 'bg-indigo-500/20 text-indigo-300 border border-indigo-500/40' : 'text-slate-400 hover:text-slate-200 border border-transparent'"
        >
          <Film class="w-3.5 h-3.5" /> 场次视频
        </button>

        <button
          @click="switchTab('games')"
          class="px-3.5 py-2 rounded-xl text-xs font-semibold inline-flex items-center gap-1.5 whitespace-nowrap shrink-0 transition cursor-pointer"
          :class="activeTab === 'games' ? 'bg-emerald-500/20 text-emerald-300 border border-emerald-500/40' : 'text-slate-400 hover:text-slate-200 border border-transparent'"
        >
          <Gamepad2 class="w-3.5 h-3.5" /> 游戏库
        </button>

        <button
          @click="switchTab('community')"
          class="px-3.5 py-2 rounded-xl text-xs font-semibold inline-flex items-center gap-1.5 whitespace-nowrap shrink-0 transition cursor-pointer"
          :class="activeTab === 'community' ? 'bg-amber-500/20 text-amber-200 border border-amber-500/40' : 'text-slate-400 hover:text-slate-200 border border-transparent'"
        >
          <Users class="w-3.5 h-3.5" /> 社区与风控
          <span
            v-if="(overview?.stats?.open_feedback || 0) + (overview?.stats?.guestbook_unreplied || 0) > 0"
            class="px-1.5 py-0.5 rounded-full text-[10px] font-bold bg-amber-500 text-slate-950 leading-none"
          >
            {{ (overview?.stats?.open_feedback || 0) + (overview?.stats?.guestbook_unreplied || 0) }}
          </span>
        </button>
      </div>

      <!-- TAB 1: 概览与配置（运行策略 + AI/预算/告警渠道/B站数据源） -->
      <div v-if="activeTab === 'overview'" class="space-y-4">
        <div class="inline-flex rounded-xl bg-slate-900 border border-slate-800 p-1 text-xs">
          <button
            @click="overviewSubTab = 'ops'"
            class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1.5 cursor-pointer"
            :class="overviewSubTab === 'ops' ? 'bg-sky-500/20 text-sky-300' : 'text-slate-400 hover:text-white'"
          >
            <LayoutDashboard class="w-3.5 h-3.5" /> 运行与同步策略
          </button>
          <button
            @click="overviewSubTab = 'config'"
            class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1.5 cursor-pointer"
            :class="overviewSubTab === 'config' ? 'bg-violet-500/20 text-violet-200' : 'text-slate-400 hover:text-white'"
          >
            <Bot class="w-3.5 h-3.5" /> AI 引擎 / 预算 / 告警 / B站数据源
          </button>
        </div>

        <AdminOpsDashboard
          v-if="overviewSubTab === 'ops'"
          @toast="(p) => showToast(p.type, p.text)"
          @refresh-overview="refreshOverviewOnly"
          @jump-tab="jumpLegacyTab"
        />

        <AdminAISettings
          v-else
          @toast="(p) => showToast(p.type, p.text)"
          @changed="refreshOverviewOnly"
        />
      </div>

      <AdminMonitor v-else-if="activeTab === 'monitor'" :reload-nonce="reloadNonce" />

      <!-- TAB 2: 任务中心（AI 视觉队列 + 同步/对账流水 + 系统告警） -->
      <AdminTaskCenter
        v-else-if="activeTab === 'tasks'"
        :initial-sub-tab="tasksSubTab"
        @toast="(p) => showToast(p.type, p.text)"
        @refresh-overview="refreshOverviewOnly"
        @jump-config="(sub) => switchTab('overview', sub === 'ai' ? 'config' : 'ops')"
      />

      <!-- TAB 3: 切片治理（冲突裁决 / 线上切片 / 回收站 / 帮认审核与历史草稿） -->
      <AdminCurationPanel
        v-else-if="activeTab === 'curation'"
        v-model:sub-tab="curationSubTab"
        :overview="overview"
        :reload-nonce="reloadNonce"
        @toast="(p) => showToast(p.type, p.text)"
        @refresh-overview="refreshOverviewOnly"
      />

      <!-- TAB 4: 场次与视频精细管理 -->
      <AdminSessionsManager
        v-else-if="activeTab === 'sessions'"
        :reload-nonce="reloadNonce"
        @toast="(p) => showToast(p.type, p.text)"
        @refresh-overview="refreshOverviewOnly"
      />

      <!-- TAB 5: 游戏库全维管理工作台 -->
      <AdminGamesManager
        v-else-if="activeTab === 'games'"
        @toast="showToast"
        @changed="refreshOverviewOnly"
      />

      <!-- TAB 6: 社区与风控 -->
      <AdminCommunityPanel
        v-else-if="activeTab === 'community'"
        v-model:sub-tab="communitySubTab"
        :overview="overview"
        :reload-nonce="reloadNonce"
        @toast="(p) => showToast(p.type, p.text)"
        @refresh-overview="refreshOverviewOnly"
      />
    </template>
  </div>
</template>
