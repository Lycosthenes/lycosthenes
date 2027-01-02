<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  Activity,
  AlertTriangle,
  Database,
  Download,
  HardDrive,
  HeartPulse,
  Loader2,
  Megaphone,
  RefreshCw,
  ShieldAlert,
  Sparkles,
  Trash2,
} from 'lucide-vue-next'
import {
  api,
  type AdminAnalyticsPayload,
  type AdminHealthCheckReport,
  type AdminSiteSettings,
  type AdminSystemStatus,
  type AdminUIPreferenceStats,
  type SyncPolicy,
  type SyncStatus,
} from '../../api/client'
import { formatTimestamp } from '../../utils/format'

const emit = defineEmits<{
  (e: 'toast', payload: { type: 'ok' | 'err'; text: string }): void
  (e: 'refresh-overview'): void
  (e: 'jump-tab', tab: string): void
}>()

const loading = ref(false)
const savingSettings = ref(false)
const backingUp = ref(false)
const cleaningThumbs = ref(false)
const runningHealth = ref(false)
const autoMerging = ref(false)
const cleaningEmpty = ref(false)

const settings = ref<AdminSiteSettings>({
  readonly_mode: false,
  min_trust_write: 0,
  announcement: '',
  announcement_level: 'info',
  guestbook_mode: 'open',
  site_title: '',
  gallery_title: '',
})
const sysStatus = ref<AdminSystemStatus | null>(null)
const analytics = ref<AdminAnalyticsPayload | null>(null)
const health = ref<AdminHealthCheckReport | null>(null)
const uiPrefStats = ref<AdminUIPreferenceStats | null>(null)

// 主动同步策略与连载追踪状态
const syncPolicy = ref<SyncPolicy>({
  auto_sync_enabled: true,
  scan_interval_minutes: 30,
  updating_refresh_minutes: 25,
  settle_quiet_hours: 8,
  missing_grace_hours: 48,
  duration_mismatch_minutes: 25,
  recent_reconcile_days: 30,
  full_reconcile_enabled: true,
  full_reconcile_interval_days: 7,
})
const syncStatus = ref<SyncStatus | null>(null)
const savingSyncPolicy = ref(false)
const triggeringSyncMode = ref('')

function fmtBytes(n?: number): string {
  if (!n || n <= 0) return '0 B'
  if (n < 1024) return `${n} B`
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`
  return `${(n / (1024 * 1024)).toFixed(2)} MB`
}

function fmtUptime(sec?: number): string {
  if (!sec || sec < 60) return `${sec || 0} 秒`
  const h = Math.floor(sec / 3600)
  const m = Math.floor((sec % 3600) / 60)
  if (h >= 24) return `${Math.floor(h / 24)} 天 ${h % 24} 小时`
  if (h > 0) return `${h} 小时 ${m} 分`
  return `${m} 分钟`
}

const maxDailyActivity = computed(() => {
  const list = analytics.value?.daily || []
  let max = 1
  for (const d of list) {
    const total = d.segments + d.claims + d.votes + d.guestbook
    if (total > max) max = total
  }
  return max
})

async function loadAll() {
  loading.value = true
  try {
    const [cfg, st, an, sp, pref] = await Promise.all([
      api.admin.getSiteSettings(),
      api.admin.getSystemStatus(),
      api.admin.getAnalytics(),
      api.admin.getSyncPolicy(),
      api.admin.getUIPreferenceStats('game_timeline_view').catch(() => null),
    ])
    settings.value = cfg
    sysStatus.value = st
    analytics.value = an
    syncPolicy.value = sp.policy
    syncStatus.value = sp.status
    uiPrefStats.value = pref
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '加载运维面板失败' })
  } finally {
    loading.value = false
  }
}

async function saveSyncPolicy() {
  savingSyncPolicy.value = true
  try {
    const res = await api.admin.patchSyncPolicy(syncPolicy.value)
    syncPolicy.value = res.policy
    syncStatus.value = res.status
    emit('toast', { type: 'ok', text: '主动同步与连载状态机策略已保存并立即生效' })
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '保存同步策略失败' })
  } finally {
    savingSyncPolicy.value = false
  }
}

async function runSyncTrigger(
  mode: 'latest' | 'refresh_updating' | 'catchup_backup' | 'reconcile_recent' | 'reconcile_full'
) {
  if (
    mode === 'reconcile_full' &&
    !confirm('全量对账将通过 B站列表接口低速分页扫描全部活跃源（约 1~2 分钟，仅更新有差异的未锁定视频分P）。确定开始？')
  ) {
    return
  }
  triggeringSyncMode.value = mode
  try {
    const res = await api.admin.triggerSync(mode, 12)
    syncStatus.value = res.status
    if ((mode === 'reconcile_recent' || mode === 'reconcile_full') && res.reconcile) {
      const r = res.reconcile
      const riskNote = r.aborted_by_risk ? '（⚠️触发风控已提前安全中止）' : ''
      emit('toast', {
        type: r.aborted_by_risk ? 'err' : 'ok',
        text: `${mode === 'reconcile_full' ? '全量' : `近${r.days || 30}天`}列表与分P对账完成${riskNote}：扫描 ${r.scanned_items} 条 (${r.pages_fetched}页)，新增 +${r.imported_videos}，补全分P ${r.updated_parts}，自愈异常 ${r.anomaly_fixed}，耗时 ${r.duration_sec}s`,
      })
    } else if (mode === 'refresh_updating' && res.refresh) {
      emit('toast', {
        type: 'ok',
        text: `连载分P复查完成：检查 ${res.refresh.checked} 条，追更 +${res.refresh.updated} 条，封口 ${res.refresh.settled} 条`,
      })
    } else if (res.result) {
      const upNote = res.result.updated_parts ? `，免费补P ${res.result.updated_parts}` : ''
      emit('toast', {
        type: 'ok',
        text: `同步完成：官方 +${res.result.imported_official} 条，第三方 +${res.result.imported_backup} 条（新建 ${res.result.new_sessions} 场${upNote}）`,
      })
    }
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '触发同步失败' })
  } finally {
    triggeringSyncMode.value = ''
  }
}

async function saveSiteSettings() {
  savingSettings.value = true
  try {
    settings.value = await api.admin.updateSiteSettings(settings.value)
    window.dispatchEvent(new CustomEvent('biliup:site-info-updated'))
    emit('toast', { type: 'ok', text: '站点标题、应急开关与公告配置已实时生效' })
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '保存配置失败' })
  } finally {
    savingSettings.value = false
  }
}

async function downloadSQLiteBackup() {
  backingUp.value = true
  try {
    const { blob, filename } = await api.admin.downloadSQLiteBackup()
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = filename
    a.click()
    URL.revokeObjectURL(url)
    emit('toast', { type: 'ok', text: `SQLite 热备份已导出：${filename}` })
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || 'SQLite 备份失败' })
  } finally {
    backingUp.value = false
  }
}

async function cleanupOrphanThumbs() {
  if (!confirm('确认清理已认领完/失效的孤儿预览图？（近 30 天认领审核图与当前待认领图会自动保留）')) return
  cleaningThumbs.value = true
  try {
    const res = await api.admin.cleanupOrphanThumbs()
    emit('toast', { type: 'ok', text: `已清理 ${res.removed} 张孤儿截图，释放 ${fmtBytes(res.freed_bytes)}` })
    sysStatus.value = await api.admin.getSystemStatus()
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '清理失败' })
  } finally {
    cleaningThumbs.value = false
  }
}

async function runHealthCheck() {
  runningHealth.value = true
  try {
    health.value = await api.admin.getHealthCheck()
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '体检失败' })
  } finally {
    runningHealth.value = false
  }
}

async function runAutoMergeSplitSessions() {
  autoMerging.value = true
  try {
    const res = await api.admin.autoMergeSessions()
    emit('toast', { type: 'ok', text: `自动合并完成：合并 ${res.merged_count} 场，更新偏移 ${res.offset_updated} 个视频` })
    emit('refresh-overview')
    await runHealthCheck()
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '自动合并失败' })
  } finally {
    autoMerging.value = false
  }
}

async function cleanupEmptySessions() {
  cleaningEmpty.value = true
  try {
    const res = await api.admin.cleanupEmptySessions()
    emit('toast', { type: 'ok', text: `已清理 ${res.deleted} 个孤儿空场次` })
    emit('refresh-overview')
    await runHealthCheck()
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '清理空场次失败' })
  } finally {
    cleaningEmpty.value = false
  }
}

onMounted(loadAll)
</script>

<template>
  <div class="space-y-5">
    <!-- 0. 本地主动同步策略 & 连载分P追踪控制台 -->
    <div class="rounded-2xl bg-slate-900 border border-emerald-500/25 p-5 space-y-4">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h3 class="text-sm font-bold text-white flex items-center gap-2">
            <Activity class="w-4 h-4 text-emerald-400" />
            本地主动同步策略 &amp; 两级生命周期状态机
          </h3>
          <p class="text-[11px] text-slate-400 mt-0.5">
            本机后端主动拉取官方/第三方回放并整理权威场次；雪碧图目录仅在打开工作台时按需懒缓存（0 图片代理流量）。参数改完即热生效。
          </p>
        </div>
        <div class="flex flex-wrap items-center gap-2 text-xs">
          <button
            @click="runSyncTrigger('latest')"
            :disabled="Boolean(triggeringSyncMode)"
            class="px-3 py-1.5 rounded-lg bg-emerald-600/20 hover:bg-emerald-600/35 border border-emerald-500/40 text-emerald-200 disabled:opacity-50 inline-flex items-center gap-1.5 cursor-pointer"
          >
            <RefreshCw class="w-3.5 h-3.5" :class="triggeringSyncMode === 'latest' ? 'animate-spin' : ''" />
            <span>{{ triggeringSyncMode === 'latest' ? '同步最新中...' : '立即同步最新场次' }}</span>
          </button>
          <button
            @click="runSyncTrigger('refresh_updating')"
            :disabled="Boolean(triggeringSyncMode)"
            class="px-3 py-1.5 rounded-lg bg-sky-600/20 hover:bg-sky-600/35 border border-sky-500/40 text-sky-200 disabled:opacity-50 inline-flex items-center gap-1.5 cursor-pointer"
          >
            <Sparkles class="w-3.5 h-3.5" :class="triggeringSyncMode === 'refresh_updating' ? 'animate-spin' : ''" />
            <span>
              {{ triggeringSyncMode === 'refresh_updating' ? '复查连载中...' : `复查连载分P (${syncStatus?.updating_videos ?? 0})` }}
            </span>
          </button>
          <button
            @click="runSyncTrigger('reconcile_recent')"
            :disabled="Boolean(triggeringSyncMode)"
            class="px-3 py-1.5 rounded-lg bg-amber-600/20 hover:bg-amber-600/35 border border-amber-500/40 text-amber-200 disabled:opacity-50 inline-flex items-center gap-1.5 cursor-pointer"
            title="L2: 通过 medialist 扫描近 N 天列表做分P Diff 补漏并自愈异常时长"
          >
            <RefreshCw class="w-3.5 h-3.5" :class="triggeringSyncMode === 'reconcile_recent' ? 'animate-spin' : ''" />
            <span>{{ triggeringSyncMode === 'reconcile_recent' ? '对账近30天中...' : `对账近${syncPolicy.recent_reconcile_days || 30}天分P` }}</span>
          </button>
          <button
            @click="runSyncTrigger('reconcile_full')"
            :disabled="Boolean(triggeringSyncMode)"
            class="px-3 py-1.5 rounded-lg bg-violet-600/20 hover:bg-violet-600/35 border border-violet-500/40 text-violet-200 disabled:opacity-50 inline-flex items-center gap-1.5 cursor-pointer"
            title="L3: 低速分页扫描全部活跃源列表与分P做 Diff 对账（跳过 locked，不挪动已有场次）"
          >
            <Database class="w-3.5 h-3.5" :class="triggeringSyncMode === 'reconcile_full' ? 'animate-pulse' : ''" />
            <span>{{ triggeringSyncMode === 'reconcile_full' ? '全量对账中...' : '全量列表与分P对账' }}</span>
          </button>
          <button
            @click="saveSyncPolicy"
            :disabled="savingSyncPolicy"
            class="px-3.5 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 disabled:opacity-50 font-semibold text-white inline-flex items-center gap-1.5 cursor-pointer"
          >
            <Loader2 v-if="savingSyncPolicy" class="w-3.5 h-3.5 animate-spin" />
            保存同步策略
          </button>
        </div>
      </div>

      <div class="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-6 gap-2.5 text-xs">
        <label
          class="p-2.5 rounded-xl border cursor-pointer flex items-center gap-2"
          :class="syncPolicy.auto_sync_enabled ? 'bg-emerald-500/10 border-emerald-500/35 text-emerald-200' : 'bg-slate-950 border-slate-800 text-slate-400'"
        >
          <input v-model="syncPolicy.auto_sync_enabled" type="checkbox" class="accent-emerald-500" />
          <span class="font-semibold">后台自动巡检</span>
        </label>
        <label class="p-2.5 rounded-xl bg-slate-950 border border-slate-800 space-y-1">
          <span class="text-[11px] text-slate-400 block">扫新场间隔 (分)</span>
          <input v-model.number="syncPolicy.scan_interval_minutes" type="number" min="5" max="1440" class="w-full px-2 py-1 rounded bg-slate-900 border border-slate-700 text-white font-mono" />
        </label>
        <label class="p-2.5 rounded-xl bg-slate-950 border border-slate-800 space-y-1">
          <span class="text-[11px] text-slate-400 block">连载追更间隔 (分)</span>
          <input v-model.number="syncPolicy.updating_refresh_minutes" type="number" min="5" max="720" class="w-full px-2 py-1 rounded bg-slate-900 border border-slate-700 text-white font-mono" />
        </label>
        <label class="p-2.5 rounded-xl bg-slate-950 border border-slate-800 space-y-1">
          <span class="text-[11px] text-slate-400 block">静默封口窗口 (小时)</span>
          <input v-model.number="syncPolicy.settle_quiet_hours" type="number" min="1" max="168" class="w-full px-2 py-1 rounded bg-slate-900 border border-slate-700 text-white font-mono" />
        </label>
        <label class="p-2.5 rounded-xl bg-slate-950 border border-slate-800 space-y-1">
          <span class="text-[11px] text-slate-400 block">缺源宽限期 (小时)</span>
          <input v-model.number="syncPolicy.missing_grace_hours" type="number" min="6" max="336" class="w-full px-2 py-1 rounded bg-slate-900 border border-slate-700 text-white font-mono" />
        </label>
        <label class="p-2.5 rounded-xl bg-slate-950 border border-slate-800 space-y-1">
          <span class="text-[11px] text-slate-400 block">时长差异告警 (分)</span>
          <input v-model.number="syncPolicy.duration_mismatch_minutes" type="number" min="5" max="300" class="w-full px-2 py-1 rounded bg-slate-900 border border-slate-700 text-white font-mono" />
        </label>
        <label
          class="p-2.5 rounded-xl border cursor-pointer flex items-center gap-2"
          :class="syncPolicy.full_reconcile_enabled ? 'bg-violet-500/10 border-violet-500/35 text-violet-200' : 'bg-slate-950 border-slate-800 text-slate-400'"
        >
          <input v-model="syncPolicy.full_reconcile_enabled" type="checkbox" class="accent-violet-500" />
          <span class="font-semibold">L3 定时全量对账</span>
        </label>
        <label class="p-2.5 rounded-xl bg-slate-950 border border-slate-800 space-y-1">
          <span class="text-[11px] text-slate-400 block">L2 每日回扫 (天)</span>
          <input v-model.number="syncPolicy.recent_reconcile_days" type="number" min="3" max="90" class="w-full px-2 py-1 rounded bg-slate-900 border border-slate-700 text-white font-mono" />
        </label>
        <label class="p-2.5 rounded-xl bg-slate-950 border border-slate-800 space-y-1">
          <span class="text-[11px] text-slate-400 block">L3 全量周期 (天)</span>
          <input v-model.number="syncPolicy.full_reconcile_interval_days" type="number" min="1" max="30" class="w-full px-2 py-1 rounded bg-slate-900 border border-slate-700 text-white font-mono" />
        </label>
      </div>

      <p class="text-xs leading-relaxed text-slate-400">
        静默时间从每个录像源最后一次增长算起。缺源宽限期从预计开播时间算起，三源齐全后无需等待宽限期结束。
      </p>
      <div v-if="syncStatus" class="flex flex-wrap items-center gap-3 text-[11px] text-slate-400">
        <span>共 <strong class="text-white">{{ syncStatus.total_sessions }}</strong> 场 / <strong class="text-white">{{ syncStatus.total_videos }}</strong> 个视频</span>
        <span>·</span>
        <span>连载追踪中：<strong class="text-sky-300">{{ syncStatus.updating_videos ?? 0 }}</strong> 个 BV</span>
        <span>·</span>
        <span>上次扫新：{{ syncStatus.last_sync_at ? new Date(syncStatus.last_sync_at).toLocaleString() : '尚未执行' }}</span>
        <span>·</span>
        <span>上次复查连载：{{ syncStatus.last_refresh_at ? new Date(syncStatus.last_refresh_at).toLocaleString() : '尚未执行' }}</span>
        <span>·</span>
        <span>上次全量对账：{{ syncStatus.last_full_reconcile_at ? new Date(syncStatus.last_full_reconcile_at).toLocaleString() : '尚未执行' }}</span>
        <span v-if="syncStatus.last_error" class="text-rose-400">异常：{{ syncStatus.last_error }}</span>
      </div>
    </div>

    <!-- 1. 站点级应急开关 + 顶部公告横幅配置 -->
    <div class="grid grid-cols-1 lg:grid-cols-2 gap-4">
      <div class="rounded-2xl bg-slate-900 border border-slate-800 p-5 space-y-4">
        <div class="flex items-center justify-between">
          <h3 class="text-sm font-bold text-white flex items-center gap-2">
            <ShieldAlert class="w-4 h-4 text-rose-400" />
            站点名称、应急开关 & 公告横幅
          </h3>
          <button
            @click="saveSiteSettings"
            :disabled="savingSettings"
            class="px-3.5 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 disabled:opacity-50 text-xs font-semibold text-white inline-flex items-center gap-1.5 cursor-pointer"
          >
            <Loader2 v-if="savingSettings" class="w-3.5 h-3.5 animate-spin" />
            保存并实时生效
          </button>
        </div>

        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <div class="p-3 rounded-xl bg-slate-950 border border-slate-800 space-y-1.5">
            <label class="text-xs font-semibold text-slate-200 block">
              站点标题（顶栏 & 浏览器标签页）
            </label>
            <input
              v-model="settings.site_title"
              type="text"
              maxlength="60"
              placeholder="默认为主播名（留空即恢复默认）"
              class="w-full px-2.5 py-1.5 rounded-lg bg-slate-900 border border-slate-700 text-xs text-white focus:outline-none focus:border-sky-500"
            />
          </div>

          <div class="p-3 rounded-xl bg-slate-950 border border-slate-800 space-y-1.5">
            <label class="text-xs font-semibold text-slate-200 block">
              首页主标题（陈列馆标题）
            </label>
            <input
              v-model="settings.gallery_title"
              type="text"
              maxlength="60"
              placeholder="默认：直播游戏陈列馆（留空即恢复默认）"
              class="w-full px-2.5 py-1.5 rounded-lg bg-slate-900 border border-slate-700 text-xs text-white focus:outline-none focus:border-sky-500"
            />
          </div>
        </div>

        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <label
            class="flex items-start gap-2.5 p-3 rounded-xl border cursor-pointer transition"
            :class="settings.readonly_mode ? 'bg-rose-500/15 border-rose-500/40' : 'bg-slate-950 border-slate-800'"
          >
            <input v-model="settings.readonly_mode" type="checkbox" class="mt-0.5 accent-rose-500" />
            <div>
              <div class="text-xs font-semibold text-white">全站只读维护模式</div>
              <div class="text-[11px] text-slate-400 mt-0.5">开启后暂停所有匿名打标/投票/认领/留言，管理员不受影响</div>
            </div>
          </label>

          <div class="p-3 rounded-xl bg-slate-950 border border-slate-800 space-y-1.5">
            <label class="text-xs font-semibold text-slate-200 block">写操作最低信任等级门槛</label>
            <select
              v-model.number="settings.min_trust_write"
              class="w-full px-2.5 py-1.5 rounded-lg bg-slate-900 border border-slate-700 text-xs text-white"
            >
              <option :value="0">Lv.0+（全部观众开放）</option>
              <option :value="1">Lv.1+（临时防刷：仅常规/绑定贡献者）</option>
              <option :value="2">Lv.2+（严格模式：仅认证协作者）</option>
            </select>
          </div>
        </div>

        <div class="space-y-2">
          <div class="flex items-center justify-between gap-2">
            <label class="text-xs font-semibold text-slate-300 flex items-center gap-1.5">
              <Megaphone class="w-3.5 h-3.5 text-amber-400" />
              首页顶部公告横幅（留空即关闭）
            </label>
            <select
              v-model="settings.announcement_level"
              class="px-2 py-1 rounded bg-slate-950 border border-slate-800 text-[11px] text-slate-200"
            >
              <option value="info">蓝色通知</option>
              <option value="warning">琥珀警告</option>
              <option value="success">绿色喜报</option>
            </select>
          </div>
          <input
            v-model="settings.announcement"
            type="text"
            maxlength="200"
            placeholder="例如：正在持续补充 2022 年老回放分段，欢迎点击「帮认游戏」一起完善档案库~"
            class="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-xs text-white focus:outline-none focus:border-sky-500"
          />
        </div>
      </div>

      <!-- 2. 系统运行状态 + SQLite 一致性热备份 + 孤儿缩略图清理 -->
      <div class="rounded-2xl bg-slate-900 border border-slate-800 p-5 space-y-4">
        <div class="flex items-center justify-between">
          <h3 class="text-sm font-bold text-white flex items-center gap-2">
            <HardDrive class="w-4 h-4 text-emerald-400" />
            运行状态与 SQLite 热备份
          </h3>
          <button
            @click="loadAll"
            :disabled="loading"
            class="px-2.5 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-200 inline-flex items-center gap-1 cursor-pointer"
          >
            <RefreshCw class="w-3 h-3" :class="{ 'animate-spin': loading }" />
            刷新
          </button>
        </div>

        <div v-if="sysStatus" class="grid grid-cols-2 sm:grid-cols-3 gap-2.5 text-xs">
          <div class="p-2.5 rounded-xl bg-slate-950 border border-slate-800">
            <div class="text-[11px] text-slate-400">SQLite 主库 / WAL</div>
            <div class="font-mono font-bold text-white mt-0.5">
              {{ fmtBytes(sysStatus.sqlite_size_bytes) }}
              <span class="text-[10px] text-slate-400 font-normal">/ {{ fmtBytes(sysStatus.sqlite_wal_bytes) }}</span>
            </div>
          </div>
          <div class="p-2.5 rounded-xl bg-slate-950 border border-slate-800">
            <div class="text-[11px] text-slate-400">已连续运行 / 内存</div>
            <div class="font-mono font-bold text-sky-300 mt-0.5">
              {{ fmtUptime(sysStatus.uptime_sec) }}
              <span class="text-[10px] text-slate-400 font-normal">· {{ fmtBytes(sysStatus.heap_alloc_bytes) }}</span>
            </div>
          </div>
          <div class="p-2.5 rounded-xl bg-slate-950 border border-slate-800">
            <div class="text-[11px] text-slate-400">待认预览图 / 孤儿图</div>
            <div class="font-mono font-bold text-amber-300 mt-0.5">
              {{ sysStatus.thumbs_total_files }} 张
              <span class="text-[10px] text-slate-400 font-normal">({{ sysStatus.thumbs_orphan_files }} 孤儿)</span>
            </div>
          </div>
        </div>

        <div class="flex flex-wrap items-center gap-2 pt-1">
          <button
            @click="downloadSQLiteBackup"
            :disabled="backingUp"
            class="px-3.5 py-2 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-xs font-semibold text-white inline-flex items-center gap-1.5 cursor-pointer"
          >
            <Loader2 v-if="backingUp" class="w-3.5 h-3.5 animate-spin" />
            <Database v-else class="w-3.5 h-3.5" />
            下载 SQLite 热备份 (.db)
          </button>
          <button
            @click="cleanupOrphanThumbs"
            :disabled="cleaningThumbs || !sysStatus?.thumbs_orphan_files"
            class="px-3 py-2 rounded-lg bg-slate-800 hover:bg-slate-700 disabled:opacity-40 text-xs text-slate-200 inline-flex items-center gap-1.5 cursor-pointer"
          >
            <Trash2 class="w-3.5 h-3.5 text-amber-400" />
            清理孤儿截图 ({{ fmtBytes(sysStatus?.thumbs_orphan_bytes) }})
          </button>
          <span
            v-if="sysStatus?.pure_data_mode"
            class="ml-auto px-2 py-1 rounded bg-emerald-500/15 border border-emerald-500/30 text-[11px] text-emerald-300"
          >
            PURE_DATA_MODE=true
          </span>
        </div>
      </div>
    </div>

    <!-- 3. 异常数据体检中心 -->
    <div class="rounded-2xl bg-slate-900 border border-slate-800 p-5 space-y-4">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 class="text-sm font-bold text-white flex items-center gap-2">
            <HeartPulse class="w-4 h-4 text-sky-400" />
            全库异常数据体检
          </h3>
          <p class="text-[11px] text-slate-400 mt-0.5">
            扫描超短/越界片段、孤儿空场次、同日断播重复场次、疑似未对齐第三方回放与无封面游戏
          </p>
        </div>
        <div class="flex items-center gap-2">
          <button
            @click="runAutoMergeSplitSessions"
            :disabled="autoMerging"
            class="px-3 py-1.5 rounded-lg bg-indigo-600/90 hover:bg-indigo-500 disabled:opacity-50 text-xs font-medium text-white inline-flex items-center gap-1.5 cursor-pointer"
          >
            <Sparkles class="w-3.5 h-3.5" />
            一键合并断播场次
          </button>
          <button
            @click="runHealthCheck"
            :disabled="runningHealth"
            class="px-3.5 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 disabled:opacity-50 text-xs font-semibold text-white inline-flex items-center gap-1.5 cursor-pointer"
          >
            <Loader2 v-if="runningHealth" class="w-3.5 h-3.5 animate-spin" />
            <Activity v-else class="w-3.5 h-3.5" />
            {{ health ? '重新体检' : '立即开始体检' }}
          </button>
        </div>
      </div>

      <div v-if="health" class="space-y-4">
        <div class="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-6 gap-2.5 text-xs">
          <button
            @click="emit('jump-tab', 'conflicts')"
            class="p-3 rounded-xl bg-slate-950 border border-slate-800 hover:border-rose-500/40 text-left cursor-pointer"
          >
            <div class="text-[11px] text-slate-400">重叠冲突组</div>
            <div class="text-lg font-bold mt-0.5" :class="health.overlap_conflicts > 0 ? 'text-rose-400' : 'text-emerald-400'">
              {{ health.overlap_conflicts }}
            </div>
          </button>
          <div class="p-3 rounded-xl bg-slate-950 border border-slate-800">
            <div class="text-[11px] text-slate-400">异常时长/越界片段</div>
            <div class="text-lg font-bold mt-0.5" :class="health.abnormal_segments.length > 0 ? 'text-amber-400' : 'text-emerald-400'">
              {{ health.abnormal_segments.length }}
            </div>
          </div>
          <div class="p-3 rounded-xl bg-slate-950 border border-slate-800">
            <div class="text-[11px] text-slate-400">孤儿空场次</div>
            <div class="text-lg font-bold mt-0.5 flex items-center justify-between" :class="health.empty_sessions.length > 0 ? 'text-amber-400' : 'text-emerald-400'">
              <span>{{ health.empty_sessions.length }}</span>
              <button
                v-if="health.empty_sessions.length > 0"
                @click="cleanupEmptySessions"
                :disabled="cleaningEmpty"
                class="px-2 py-0.5 rounded bg-amber-500/20 text-amber-200 text-[10px] hover:bg-amber-500/30 cursor-pointer"
              >
                清理
              </button>
            </div>
          </div>
          <div class="p-3 rounded-xl bg-slate-950 border border-slate-800">
            <div class="text-[11px] text-slate-400">同日多场次</div>
            <div class="text-lg font-bold mt-0.5" :class="health.same_day_multi.length > 0 ? 'text-indigo-300' : 'text-emerald-400'">
              {{ health.same_day_multi.length }}
            </div>
          </div>
          <div class="p-3 rounded-xl bg-slate-950 border border-slate-800">
            <div class="text-[11px] text-slate-400">第三方疑似未对齐</div>
            <div class="text-lg font-bold mt-0.5" :class="health.unaligned_videos.length > 0 ? 'text-amber-300' : 'text-emerald-400'">
              {{ health.unaligned_videos.length }}
            </div>
          </div>
          <div class="p-3 rounded-xl bg-slate-950 border border-slate-800">
            <div class="text-[11px] text-slate-400">缺封面 / 0切片游戏</div>
            <div class="text-lg font-bold mt-0.5 text-slate-200">
              {{ health.no_cover_games.length }} <span class="text-xs text-slate-500 font-normal">/ {{ health.zero_seg_games }}</span>
            </div>
          </div>
        </div>

        <div v-if="health.abnormal_segments.length > 0" class="rounded-xl bg-slate-950 border border-amber-500/25 p-3 space-y-1.5">
          <div class="text-xs font-semibold text-amber-300 flex items-center gap-1.5">
            <AlertTriangle class="w-3.5 h-3.5" /> 异常时长 / 越界片段（前 15 条）
          </div>
          <div class="divide-y divide-slate-800/70 text-xs">
            <div
              v-for="sg in health.abnormal_segments.slice(0, 15)"
              :key="sg.uuid"
              class="py-1.5 flex items-center justify-between gap-2"
            >
              <div class="min-w-0 truncate">
                <span class="text-amber-300 font-medium mr-2">[{{ sg.issue }}]</span>
                <span class="text-white">{{ sg.game_name }}</span>
                <span class="text-slate-400 font-mono ml-2">{{ formatTimestamp(sg.start_time) }}~{{ formatTimestamp(sg.end_time) }}</span>
              </div>
              <a
                v-if="sg.bvid"
                :href="`/workbench/${sg.bvid}?t=${Math.floor(sg.start_time)}`"
                target="_blank"
                class="text-sky-400 hover:underline shrink-0"
              >
                打开工作台
              </a>
            </div>
          </div>
        </div>

        <div v-if="health.same_day_multi.length > 0" class="rounded-xl bg-slate-950 border border-indigo-500/25 p-3 space-y-1.5">
          <div class="text-xs font-semibold text-indigo-300">同日多场次（疑似断播拆场，前 10 组）</div>
          <div class="divide-y divide-slate-800/70 text-xs">
            <div v-for="g in health.same_day_multi.slice(0, 10)" :key="g.stream_date" class="py-1.5 flex items-center justify-between gap-2">
              <span class="font-mono text-indigo-300 shrink-0">{{ g.stream_date }} ({{ g.count }} 场)</span>
              <span class="text-slate-400 truncate">IDs: {{ g.session_ids.join(', ') }} · {{ g.titles.join(' / ') }}</span>
            </div>
          </div>
        </div>

        <div v-if="health.unaligned_videos.length > 0" class="rounded-xl bg-slate-950 border border-slate-800 p-3 space-y-1.5">
          <div class="text-xs font-semibold text-slate-300">第三方源 offset=0 且与官方时长差 &gt;5m（前 10 条）</div>
          <div class="divide-y divide-slate-800/70 text-xs">
            <div v-for="v in health.unaligned_videos.slice(0, 10)" :key="v.bvid" class="py-1.5 flex items-center justify-between gap-2">
              <div class="truncate">
                <span class="font-mono text-slate-400 mr-2">{{ v.stream_date }}</span>
                <span class="text-slate-200">{{ v.bvid }}</span>
                <span class="text-slate-500 ml-2">第三方 {{ Math.round(v.duration / 60) }}m vs 官方 {{ Math.round(v.official_duration / 60) }}m</span>
              </div>
              <a :href="`/workbench/${v.bvid}`" target="_blank" class="text-sky-400 hover:underline shrink-0">去对齐</a>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- 4.5 游戏场次时间线 50/50 A/B 视图偏好统计 -->
    <div v-if="uiPrefStats" class="rounded-2xl bg-slate-900 border border-sky-500/25 p-5 space-y-4">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h3 class="text-sm font-bold text-white flex items-center gap-2">
            <Sparkles class="w-4 h-4 text-sky-400" />
            游戏场次时间线 50/50 A/B 视图偏好统计
          </h3>
          <p class="text-[11px] text-slate-400 mt-0.5">
            按匿名去重浏览器（ClientHash）统计首次冷启 50/50 随机落点与用户最终偏好，判断真实观众更爱「🌌 光轨」还是「🎛️ 热力尺」。
          </p>
        </div>
        <div class="text-xs font-mono text-slate-300 flex items-center gap-3">
          <span>累计去重 UV：<strong class="text-white">{{ uiPrefStats.overall.total_uv }}</strong></span>
          <span>近7日活跃：<strong class="text-sky-300">{{ uiPrefStats.overall.recent_7d_uv }}</strong></span>
          <span>主动切换：<strong class="text-amber-300">{{ uiPrefStats.overall.manual_switch_uv }}</strong></span>
        </div>
      </div>

      <div class="grid grid-cols-1 md:grid-cols-3 gap-3 text-xs">
        <div
          v-for="row in [
            { label: '全站汇总', data: uiPrefStats.overall },
            { label: '桌面端 Desktop', data: uiPrefStats.desktop },
            { label: '手机端 Mobile', data: uiPrefStats.mobile },
          ]"
          :key="row.label"
          class="p-3.5 rounded-xl bg-slate-950 border border-slate-800 space-y-2.5"
        >
          <div class="flex items-center justify-between">
            <span class="font-semibold text-slate-200">{{ row.label }}</span>
            <span class="font-mono text-[11px] text-slate-400">{{ row.data.total_uv }} UV</span>
          </div>

          <div class="h-2.5 rounded-full bg-slate-800 overflow-hidden flex">
            <div
              class="bg-sky-400 h-full transition-all"
              :style="{ width: `${row.data.total_uv > 0 ? row.data.rail_pct : 50}%` }"
            />
            <div
              class="bg-emerald-400 h-full transition-all"
              :style="{ width: `${row.data.total_uv > 0 ? row.data.heatmap_pct : 50}%` }"
            />
          </div>

          <div class="flex items-center justify-between font-mono text-[11.5px]">
            <span class="text-sky-300">
              光轨 {{ row.data.rail_uv }} ({{ row.data.rail_pct.toFixed(1) }}%)
            </span>
            <span class="text-emerald-300">
              热力尺 {{ row.data.heatmap_uv }} ({{ row.data.heatmap_pct.toFixed(1) }}%)
            </span>
          </div>

          <div class="pt-2 border-t border-slate-800/80 flex items-center justify-between text-[11px] text-slate-400 font-mono">
            <span>光轨→热力: <strong class="text-emerald-300">{{ row.data.rail_to_heatmap }}</strong></span>
            <span>热力→光轨: <strong class="text-sky-300">{{ row.data.heatmap_to_rail }}</strong></span>
          </div>
        </div>
      </div>
    </div>

    <!-- 4. 近 14 天活跃趋势 + 按月回放覆盖率 -->
    <div v-if="analytics" class="grid grid-cols-1 lg:grid-cols-2 gap-4">
      <div class="rounded-2xl bg-slate-900 border border-slate-800 p-5 space-y-3">
        <div class="flex items-center justify-between">
          <h3 class="text-sm font-bold text-white">近 14 天众包活跃趋势</h3>
          <div class="flex items-center gap-3 text-[11px] text-slate-400">
            <span class="inline-flex items-center gap-1"><i class="w-2 h-2 rounded-sm bg-sky-400 inline-block"></i>切片</span>
            <span class="inline-flex items-center gap-1"><i class="w-2 h-2 rounded-sm bg-violet-400 inline-block"></i>认领</span>
            <span class="inline-flex items-center gap-1"><i class="w-2 h-2 rounded-sm bg-emerald-400 inline-block"></i>投票</span>
            <span class="inline-flex items-center gap-1"><i class="w-2 h-2 rounded-sm bg-amber-400 inline-block"></i>留言</span>
          </div>
        </div>
        <div class="flex items-end gap-1.5 h-36 pt-2">
          <div
            v-for="d in analytics.daily"
            :key="d.date"
            class="flex-1 flex flex-col items-center gap-1 h-full justify-end group"
            :title="`${d.date}：切片 ${d.segments} / 认领 ${d.claims} / 投票 ${d.votes} / 留言 ${d.guestbook}`"
          >
            <div class="w-full flex flex-col-reverse gap-0.5 items-stretch justify-start flex-1">
              <div
                v-if="d.segments > 0"
                class="w-full bg-sky-400/90 rounded-t-sm"
                :style="{ height: `${Math.max(4, (d.segments / maxDailyActivity) * 100)}%` }"
              ></div>
              <div
                v-if="d.claims > 0"
                class="w-full bg-violet-400/90"
                :style="{ height: `${Math.max(4, (d.claims / maxDailyActivity) * 100)}%` }"
              ></div>
              <div
                v-if="d.votes > 0"
                class="w-full bg-emerald-400/90"
                :style="{ height: `${Math.max(4, (d.votes / maxDailyActivity) * 100)}%` }"
              ></div>
              <div
                v-if="d.guestbook > 0"
                class="w-full bg-amber-400/90"
                :style="{ height: `${Math.max(4, (d.guestbook / maxDailyActivity) * 100)}%` }"
              ></div>
            </div>
            <span class="text-[9px] font-mono text-slate-500">{{ d.date.slice(5) }}</span>
          </div>
        </div>
      </div>

      <div class="rounded-2xl bg-slate-900 border border-slate-800 p-5 space-y-3">
        <div class="flex items-center justify-between">
          <h3 class="text-sm font-bold text-white">按月直播回放覆盖进度</h3>
          <div class="flex items-center gap-2.5 text-[11px] text-slate-400">
            <span class="text-emerald-400">■ 人工已标</span>
            <span class="text-violet-400">■ 仅视觉分段</span>
            <span class="text-slate-600">■ 未覆盖</span>
          </div>
        </div>
        <div class="space-y-2 max-h-60 overflow-y-auto pr-1">
          <div v-for="m in analytics.month_coverage" :key="m.month" class="space-y-1">
            <div class="flex items-center justify-between text-[11px]">
              <span class="font-mono text-slate-200 font-semibold">{{ m.month }}</span>
              <span class="text-slate-400">
                共 {{ m.total_sessions }} 场 ·
                <span class="text-emerald-400">人工 {{ m.manual_covered }}</span> ·
                <span class="text-violet-400">视觉 {{ m.ai_only_covered }}</span>
                <span v-if="m.unconfirmed_count > 0" class="text-amber-300 ml-1.5">(待认 {{ m.unconfirmed_count }})</span>
              </span>
            </div>
            <div class="h-2 rounded-full bg-slate-800 overflow-hidden flex">
              <div
                class="bg-emerald-500 h-full"
                :style="{ width: `${(m.manual_covered / Math.max(1, m.total_sessions)) * 100}%` }"
              ></div>
              <div
                class="bg-violet-500 h-full"
                :style="{ width: `${(m.ai_only_covered / Math.max(1, m.total_sessions)) * 100}%` }"
              ></div>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
