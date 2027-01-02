<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import {
  Activity,
  AlertTriangle,
  Bell,
  Bot,
  Check,
  CheckCheck,
  FlaskConical,
  Loader2,
  Plug,
  Plus,
  Radio,
  RefreshCw,
  RotateCcw,
  Save,
  Send,
  ShieldAlert,
  SlidersHorizontal,
  Trash2,
} from 'lucide-vue-next'
import {
  api,
  type AdminAIConfig,
  type AdminBackupSourceConfig,
  type AdminSourcesConfig,
  type AdminTitleRulesConfig,
  type AIQuotaSnapshot,
  type AITestResult,
  type AlertChannelConfig,
  type AlertChannelsStore,
  type SystemAlertItem,
} from '../../api/client'
import TitleRulesPreviewModal, { type TitleRulesPreviewTarget } from './TitleRulesPreviewModal.vue'

const emit = defineEmits<{
  (e: 'toast', payload: { type: 'ok' | 'err'; text: string }): void
  (e: 'changed'): void
}>()

const loading = ref(true)
const savingAI = ref(false)
const testingAI = ref(false)
const testingAssistAI = ref(false)
const resettingBreaker = ref(false)
const savingChannels = ref(false)
const testingChannels = ref(false)
const savingSources = ref(false)

const aiForm = ref<AdminAIConfig>({
  provider: 'disabled',
  base_url: 'https://api.openai.com/v1',
  api_key: '',
  model: 'gpt-4o-mini',
  custom_prompt: '',
  timeout_sec: 360,
  assist_provider: '',
  assist_base_url: '',
  assist_api_key: '',
  assist_model: '',
  assist_min_confidence: 65,
  assist_on_low_res: true,
  auto_tag_enabled: false,
  auto_tag_max_per_day: 3,
  daily_max_jobs: 5,
  monthly_max_jobs: 60,
  daily_max_tokens: 0,
  monthly_max_tokens: 0,
  daily_budget: 0,
  monthly_budget: 0,
  currency: '$',
  input_price_per_1m: 0.15,
  output_price_per_1m: 0.6,
  warn_threshold_percent: 80,
  consecutive_fail_max: 3,
})
const hasAPIKey = ref(false)
const apiKeyMasked = ref('')
const hasAssistAPIKey = ref(false)
const assistAPIKeyMasked = ref('')
const usage = ref<AIQuotaSnapshot | null>(null)
const aiTestResult = ref<AITestResult | null>(null)
const assistTestResult = ref<AITestResult | null>(null)

const alerts = ref<SystemAlertItem[]>([])
const unackedCount = ref(0)
const channelsForm = ref<AlertChannelsStore>({ enabled: false, channels: [] })
const channelTestResults = ref<
  Array<{ id: string; name: string; type: string; ok: boolean; error?: string; latency_ms: number }>
>([])

const sourcesForm = ref<AdminSourcesConfig>({
  target_up_mid: 0,
  target_up_name: '',
  official_remark: '',
  official_series_id: 0,
  official_title_rules: {},
  backup_sources: [],
})

const expandedRuleKeys = ref<Record<string, boolean>>({})
const previewOpen = ref(false)
const previewTarget = ref<TitleRulesPreviewTarget | null>(null)

function emptyTitleRules(): AdminTitleRulesConfig {
  return {
    include_regex: '',
    exclude_regex: '',
    case_insensitive: false,
    date_regex: '',
    variant_clean_regex: '',
    variant_danmaku_regex: '',
    game_extract_regex: '',
    title_clean_regex: '',
  }
}

function normalizeTitleRules(r?: AdminTitleRulesConfig): AdminTitleRulesConfig {
  return { ...emptyTitleRules(), ...(r || {}) }
}

function countActiveTitleRules(r?: AdminTitleRulesConfig): number {
  if (!r) return 0
  return [
    r.include_regex,
    r.exclude_regex,
    r.date_regex,
    r.variant_clean_regex,
    r.variant_danmaku_regex,
    r.game_extract_regex,
    r.title_clean_regex,
  ].filter((x) => Boolean(x && x.trim())).length
}

function toggleRulePanel(key: string) {
  expandedRuleKeys.value[key] = !expandedRuleKeys.value[key]
}

function openOfficialPreview() {
  previewTarget.value = {
    label: `官方源 (${sourcesForm.value.target_up_name || sourcesForm.value.target_up_mid || '未命名'})`,
    source_kind: 'official',
    mid: sourcesForm.value.target_up_mid,
    biz_id: sourcesForm.value.official_series_id,
    title_rules: normalizeTitleRules(sourcesForm.value.official_title_rules),
  }
  previewOpen.value = true
}

function openBackupPreview(src: AdminBackupSourceConfig) {
  previewTarget.value = {
    label: `第三方源 (${src.name || src.mid || '未命名'})`,
    source_kind: 'backup',
    mid: src.mid,
    list_type: src.list_type,
    biz_id: src.biz_id || src.mid,
    variant_mode: src.variant_mode,
    min_duration_sec: src.min_duration_sec,
    title_include: src.title_include,
    title_exclude: src.title_exclude,
    title_rules: normalizeTitleRules(src.title_rules),
  }
  previewOpen.value = true
}

const MODEL_PRESETS = [
  { label: 'GPT-4o-mini ($0.15/$0.6)', provider: 'openai' as const, base_url: 'https://api.openai.com/v1', model: 'gpt-4o-mini', inPrice: 0.15, outPrice: 0.6, currency: '$' },
  { label: 'GPT-4o ($2.5/$10)', provider: 'openai' as const, base_url: 'https://api.openai.com/v1', model: 'gpt-4o', inPrice: 2.5, outPrice: 10, currency: '$' },
  { label: 'Gemini 2.5 Flash ($0.15/$0.6)', provider: 'openai' as const, base_url: 'https://generativelanguage.googleapis.com/v1beta/openai', model: 'gemini-2.5-flash', inPrice: 0.15, outPrice: 0.6, currency: '$' },
  { label: 'Qwen-VL-Plus (¥1.5/¥4.5)', provider: 'openai' as const, base_url: 'https://dashscope.aliyuncs.com/compatible-mode/v1', model: 'qwen-vl-plus', inPrice: 1.5, outPrice: 4.5, currency: '¥' },
  { label: 'Claude Sonnet ($3/$15)', provider: 'anthropic' as const, base_url: '', model: 'claude-sonnet-5-5', inPrice: 3, outPrice: 15, currency: '$' },
  { label: '本地外部引擎 (External $0)', provider: 'external' as const, base_url: 'http://host.docker.internal:9001', model: 'external-vision', inPrice: 0, outPrice: 0, currency: '$' },
]

function applyPreset(p: (typeof MODEL_PRESETS)[number]) {
  aiForm.value.provider = p.provider
  aiForm.value.base_url = p.base_url
  aiForm.value.model = p.model
  aiForm.value.input_price_per_1m = p.inPrice
  aiForm.value.output_price_per_1m = p.outPrice
  aiForm.value.currency = p.currency
}

const ASSIST_PRESETS = MODEL_PRESETS.filter((p) => p.provider === 'openai' || p.provider === 'anthropic')

function applyAssistPreset(p: (typeof ASSIST_PRESETS)[number]) {
  aiForm.value.assist_provider = p.provider as 'openai' | 'anthropic'
  aiForm.value.assist_base_url = p.base_url
  aiForm.value.assist_model = p.model
  aiForm.value.assist_min_confidence = aiForm.value.assist_min_confidence || 65
  aiForm.value.assist_on_low_res = true
  aiForm.value.input_price_per_1m = p.inPrice
  aiForm.value.output_price_per_1m = p.outPrice
  aiForm.value.currency = p.currency
}

const hasActiveAssist = computed(() => {
  return aiForm.value.provider === 'external' && (aiForm.value.assist_provider === 'openai' || aiForm.value.assist_provider === 'anthropic')
})

const statusBadge = computed(() => {
  const st = usage.value?.status || 'disabled'
  if (st === 'blocked') return { label: '已熔断 / 达上限', cls: 'bg-rose-500/20 border-rose-500/40 text-rose-300' }
  if (st === 'warning') return { label: '接近预算预警线', cls: 'bg-amber-500/20 border-amber-500/40 text-amber-300' }
  if (st === 'ok') return { label: '运行正常', cls: 'bg-emerald-500/20 border-emerald-500/40 text-emerald-300' }
  return { label: '未启用', cls: 'bg-slate-800 border-slate-700 text-slate-400' }
})

function barColor(pct: number): string {
  if (pct >= 100) return 'bg-rose-500'
  if (pct >= (aiForm.value.warn_threshold_percent || 80)) return 'bg-amber-400'
  return 'bg-sky-500'
}

function fmtTokens(n: number): string {
  if (!n) return '0'
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}K`
  return String(n)
}

async function loadAll() {
  loading.value = true
  try {
    const [aiRes, alertRes, chRes, srcRes] = await Promise.all([
      api.admin.getAIConfig(),
      api.admin.listAlerts(60, false),
      api.admin.getAlertChannels(),
      api.admin.getSourcesConfig(),
    ])
    aiForm.value = {
      ...aiRes.config,
      api_key: '',
      assist_api_key: '',
      assist_provider: aiRes.config.assist_provider || '',
      assist_base_url: aiRes.config.assist_base_url || '',
      assist_model: aiRes.config.assist_model || '',
      assist_min_confidence: aiRes.config.assist_min_confidence || 65,
      assist_on_low_res: Boolean(aiRes.config.assist_on_low_res),
    }
    hasAPIKey.value = Boolean(aiRes.config.has_api_key)
    apiKeyMasked.value = aiRes.config.api_key_masked || ''
    hasAssistAPIKey.value = Boolean(aiRes.config.has_assist_api_key)
    assistAPIKeyMasked.value = aiRes.config.assist_api_key_masked || ''
    usage.value = aiRes.usage
    alerts.value = alertRes.alerts || []
    unackedCount.value = alertRes.unacked_count || 0
    channelsForm.value = {
      enabled: Boolean(chRes.enabled),
      channels: (chRes.channels || []).map((c) => ({ ...c })),
    }
    sourcesForm.value = {
      target_up_mid: srcRes.target_up_mid || 0,
      target_up_name: srcRes.target_up_name || '',
      official_remark: srcRes.official_remark || '',
      official_series_id: srcRes.official_series_id || 0,
      official_title_rules: normalizeTitleRules(srcRes.official_title_rules),
      backup_sources: (srcRes.backup_sources || []).map((b) => ({
        ...b,
        title_rules: normalizeTitleRules(b.title_rules),
      })),
    }
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '加载 AI 与告警配置失败' })
  } finally {
    loading.value = false
  }
}

async function saveAIConfig(clearKey = false, clearAssistKey = false) {
  savingAI.value = true
  try {
    const res = await api.admin.patchAIConfig({
      ...aiForm.value,
      clear_api_key: clearKey,
      clear_assist_api_key: clearAssistKey,
    })
    aiForm.value = {
      ...res.config,
      api_key: '',
      assist_api_key: '',
      assist_provider: res.config.assist_provider || '',
      assist_base_url: res.config.assist_base_url || '',
      assist_model: res.config.assist_model || '',
      assist_min_confidence: res.config.assist_min_confidence || 65,
      assist_on_low_res: Boolean(res.config.assist_on_low_res),
    }
    hasAPIKey.value = Boolean(res.config.has_api_key)
    apiKeyMasked.value = res.config.api_key_masked || ''
    hasAssistAPIKey.value = Boolean(res.config.has_assist_api_key)
    assistAPIKeyMasked.value = res.config.assist_api_key_masked || ''
    usage.value = res.usage
    emit('toast', {
      type: 'ok',
      text: clearKey
        ? '已清除主引擎 API Key 并保存配置'
        : clearAssistKey
          ? '已清除辅助 LLM API Key 并保存配置'
          : 'AI 引擎与协同配置已保存并热生效',
    })
    emit('changed')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '保存 AI 配置失败' })
  } finally {
    savingAI.value = false
  }
}

async function runAITest() {
  testingAI.value = true
  aiTestResult.value = null
  try {
    aiTestResult.value = await api.admin.testAI({ ...aiForm.value }, 'primary')
    emit('toast', {
      type: aiTestResult.value.ok ? 'ok' : 'err',
      text: aiTestResult.value.ok ? `主引擎连通成功 (${aiTestResult.value.latency_ms}ms)` : aiTestResult.value.message,
    })
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '测试请求失败' })
  } finally {
    testingAI.value = false
  }
}

async function runAssistAITest() {
  testingAssistAI.value = true
  assistTestResult.value = null
  try {
    assistTestResult.value = await api.admin.testAI({ ...aiForm.value }, 'assist')
    emit('toast', {
      type: assistTestResult.value.ok ? 'ok' : 'err',
      text: assistTestResult.value.ok
        ? `辅助 LLM 连通成功 (${assistTestResult.value.latency_ms}ms)`
        : assistTestResult.value.message,
    })
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '测试辅助 LLM 失败' })
  } finally {
    testingAssistAI.value = false
  }
}

async function resetBreaker() {
  resettingBreaker.value = true
  try {
    const res = await api.admin.resetAIBreaker()
    aiForm.value = { ...res.config, api_key: '' }
    usage.value = res.usage
    emit('toast', { type: 'ok', text: '已解除 AI 熔断保护并清零失败计数' })
    emit('changed')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '解除熔断失败' })
  } finally {
    resettingBreaker.value = false
  }
}

async function ackOne(id: number) {
  try {
    const res = await api.admin.ackAlert(id)
    unackedCount.value = res.unacked_count
    const item = alerts.value.find((a) => a.id === id)
    if (item) item.acknowledged = true
    emit('changed')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '操作失败' })
  }
}

async function ackAll() {
  try {
    await api.admin.ackAllAlerts()
    unackedCount.value = 0
    alerts.value.forEach((a) => {
      a.acknowledged = true
    })
    emit('toast', { type: 'ok', text: '已将所有系统告警标为已读' })
    emit('changed')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '操作失败' })
  }
}

function addChannel() {
  const ch: AlertChannelConfig = {
    id: `ch_${Date.now().toString(36)}`,
    type: 'bark',
    name: '新推送渠道',
    enabled: true,
    url: '',
    secret: '',
    chat_id: '',
    min_sev: 'warning',
  }
  channelsForm.value.channels.push(ch)
}

function removeChannel(idx: number) {
  channelsForm.value.channels.splice(idx, 1)
}

async function saveChannels() {
  savingChannels.value = true
  try {
    channelsForm.value = await api.admin.patchAlertChannels(channelsForm.value)
    emit('toast', { type: 'ok', text: '告警推送渠道已保存' })
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '保存告警渠道失败' })
  } finally {
    savingChannels.value = false
  }
}

async function testChannels() {
  testingChannels.value = true
  channelTestResults.value = []
  try {
    // 先自动保存当前修改再测，避免测的是旧配置
    channelsForm.value = await api.admin.patchAlertChannels(channelsForm.value)
    const res = await api.admin.testAlertChannels()
    channelTestResults.value = res.results || []
    if (channelTestResults.value.length === 0) {
      emit('toast', { type: 'err', text: '没有已启用的推送渠道' })
    } else {
      const okCnt = channelTestResults.value.filter((r) => r.ok).length
      emit('toast', {
        type: okCnt === channelTestResults.value.length ? 'ok' : 'err',
        text: `测试推送完成：${okCnt}/${channelTestResults.value.length} 个渠道成功`,
      })
    }
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '测试推送失败' })
  } finally {
    testingChannels.value = false
  }
}

function addBackupSource() {
  const item: AdminBackupSourceConfig = {
    id: `backup_${Date.now().toString(36)}`,
    mid: 0,
    name: '',
    short_name: '',
    remark: '',
    list_type: 1,
    biz_id: 0,
    title_include: '',
    title_exclude: ['合集', '切片'],
    title_rules: emptyTitleRules(),
    variant_mode: 'default_danmaku',
    parser_profile: 'recorder_ymd_hms',
    priority: (sourcesForm.value.backup_sources.length + 1) * 10,
    archived: false,
    min_duration_sec: 60,
  }
  sourcesForm.value.backup_sources.push(item)
}

function removeBackupSource(idx: number) {
  sourcesForm.value.backup_sources.splice(idx, 1)
}

function excludeStr(src: AdminBackupSourceConfig): string {
  return (src.title_exclude || []).join(',')
}

function setExcludeStr(src: AdminBackupSourceConfig, val: string) {
  src.title_exclude = val
    .split(/[,，]/)
    .map((x) => x.trim())
    .filter(Boolean)
}

async function saveSources() {
  savingSources.value = true
  try {
    const saved = await api.admin.patchSourcesConfig(sourcesForm.value)
    sourcesForm.value = {
      ...saved,
      official_title_rules: normalizeTitleRules(saved.official_title_rules),
      backup_sources: (saved.backup_sources || []).map((b) => ({
        ...b,
        title_rules: normalizeTitleRules(b.title_rules),
      })),
    }
    window.dispatchEvent(new CustomEvent('biliup:site-info-updated'))
    emit('toast', { type: 'ok', text: '主播与第三方录播数据源已保存并热生效' })
    emit('changed')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '保存数据源失败' })
  } finally {
    savingSources.value = false
  }
}

onMounted(() => {
  loadAll()
})
</script>

<template>
  <div class="space-y-5">
    <div v-if="loading" class="rounded-2xl bg-slate-900 border border-slate-800 p-8 text-center text-sm text-slate-400">
      <Loader2 class="w-5 h-5 animate-spin inline mr-2 text-sky-400" />正在加载 AI 引擎、额度账本与告警配置...
    </div>

    <template v-else>
      <!-- 1. AI 用量仪表盘 & 熔断控制 -->
      <section class="rounded-2xl bg-slate-900 border border-slate-800 p-5 space-y-4">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div class="flex items-center gap-2.5">
            <Activity class="w-5 h-5 text-violet-400" />
            <div>
              <h3 class="text-sm font-bold text-white">AI 识别用量与额度护栏</h3>
              <p class="text-[11px] text-slate-400">
                实时统计今日 / 本月分析场次、Token 与估算费用；支持软预警（{{ aiForm.warn_threshold_percent }}%）与 100% / 欠费自动熔断
              </p>
            </div>
          </div>

          <div class="flex items-center gap-2">
            <span class="px-2.5 py-1 rounded-full text-xs font-semibold border" :class="statusBadge.cls">
              {{ statusBadge.label }}
            </span>
            <button
              @click="loadAll"
              class="px-2.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-300 inline-flex items-center gap-1 cursor-pointer"
            >
              <RefreshCw class="w-3.5 h-3.5" /> 刷新
            </button>
          </div>
        </div>

        <!-- 熔断器紧急提示条 -->
        <div
          v-if="usage?.circuit_broken"
          class="rounded-xl bg-rose-500/15 border border-rose-500/40 p-3.5 flex flex-wrap items-center justify-between gap-3"
        >
          <div class="flex items-start gap-2.5 text-xs text-rose-200">
            <ShieldAlert class="w-4 h-4 text-rose-400 shrink-0 mt-0.5" />
            <div>
              <p class="font-bold text-rose-100">AI 自动识别已触发熔断暂停</p>
              <p class="text-rose-200/90 mt-0.5">{{ usage.circuit_reason || '上游返回额度不足、鉴权错误或连续失败' }}</p>
            </div>
          </div>
          <button
            @click="resetBreaker"
            :disabled="resettingBreaker"
            class="px-3 py-1.5 rounded-lg bg-rose-600 hover:bg-rose-500 text-xs font-semibold text-white inline-flex items-center gap-1.5 cursor-pointer"
          >
            <RotateCcw class="w-3.5 h-3.5" />
            {{ resettingBreaker ? '重置中...' : '一键解除熔断' }}
          </button>
        </div>

        <!-- 今日 / 本月统计卡 -->
        <div v-if="usage" class="grid grid-cols-1 md:grid-cols-3 gap-3">
          <div class="rounded-xl bg-slate-950/70 border border-slate-800 p-3.5 space-y-2">
            <div class="flex items-center justify-between text-xs">
              <span class="text-slate-400">分析场次（今日 / 本月）</span>
              <span class="font-mono text-white font-semibold">
                {{ usage.today.jobs }}<span v-if="usage.limits.daily_max_jobs">/{{ usage.limits.daily_max_jobs }}</span>
                ·
                {{ usage.month.jobs }}<span v-if="usage.limits.monthly_max_jobs">/{{ usage.limits.monthly_max_jobs }}</span>
              </span>
            </div>
            <div class="h-1.5 rounded-full bg-slate-800 overflow-hidden">
              <div
                class="h-full transition-all"
                :class="barColor(Math.max(usage.percents.daily_jobs, usage.percents.monthly_jobs))"
                :style="{ width: Math.min(100, Math.max(usage.percents.daily_jobs, usage.percents.monthly_jobs)) + '%' }"
              />
            </div>
            <p class="text-[11px] text-slate-500">
              日占比 {{ usage.percents.daily_jobs }}% · 月占比 {{ usage.percents.monthly_jobs }}%
            </p>
          </div>

          <div class="rounded-xl bg-slate-950/70 border border-slate-800 p-3.5 space-y-2">
            <div class="flex items-center justify-between text-xs">
              <span class="text-slate-400">Token 消耗（今日 / 本月）</span>
              <span class="font-mono text-white font-semibold">
                {{ fmtTokens(usage.today.total_tokens) }} · {{ fmtTokens(usage.month.total_tokens) }}
              </span>
            </div>
            <div class="h-1.5 rounded-full bg-slate-800 overflow-hidden">
              <div
                class="h-full transition-all"
                :class="barColor(Math.max(usage.percents.daily_tokens, usage.percents.monthly_tokens))"
                :style="{ width: Math.min(100, Math.max(usage.percents.daily_tokens, usage.percents.monthly_tokens)) + '%' }"
              />
            </div>
            <p class="text-[11px] text-slate-500">
              {{ usage.provider === 'external' && !hasActiveAssist ? 'External 外部引擎免计 Token 限额' : `日占比 ${usage.percents.daily_tokens}% · 月占比 ${usage.percents.monthly_tokens}%` }}
            </p>
          </div>

          <div class="rounded-xl bg-slate-950/70 border border-slate-800 p-3.5 space-y-2">
            <div class="flex items-center justify-between text-xs">
              <span class="text-slate-400">估算费用（今日 / 本月）</span>
              <span class="font-mono text-white font-semibold">
                {{ usage.currency }}{{ usage.today.cost.toFixed(4) }} · {{ usage.currency }}{{ usage.month.cost.toFixed(3) }}
              </span>
            </div>
            <div class="h-1.5 rounded-full bg-slate-800 overflow-hidden">
              <div
                class="h-full transition-all"
                :class="barColor(Math.max(usage.percents.daily_budget, usage.percents.monthly_budget))"
                :style="{ width: Math.min(100, Math.max(usage.percents.daily_budget, usage.percents.monthly_budget)) + '%' }"
              />
            </div>
            <p class="text-[11px] text-slate-500">
              {{ usage.provider === 'external' && !hasActiveAssist ? 'External 外部引擎免计费用限额' : `日预算占比 ${usage.percents.daily_budget}% · 月预算占比 ${usage.percents.monthly_budget}%` }}
            </p>
          </div>
        </div>
      </section>

      <!-- 2. 识别引擎配置与三维度预算 -->
      <section class="rounded-2xl bg-slate-900 border border-slate-800 p-5 space-y-4">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-2">
            <Bot class="w-5 h-5 text-sky-400" />
            <div>
              <h3 class="text-sm font-bold text-white">自动识别引擎 & 预算配置（热生效，无需重启）</h3>
              <p class="text-[11px] text-slate-400">
                支持 OpenAI 兼容多模态（GPT-4o / Gemini / Qwen-VL / OneAPI / Ollama）、Anthropic Claude 及 External 外部视觉服务
              </p>
            </div>
          </div>

          <div class="flex flex-wrap gap-1.5">
            <button
              v-for="p in MODEL_PRESETS"
              :key="p.label"
              @click="applyPreset(p)"
              class="px-2 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-[11px] text-slate-300 cursor-pointer"
            >
              {{ p.label }}
            </button>
          </div>
        </div>

        <div class="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-4 gap-3 text-xs">
          <label class="space-y-1">
            <span class="text-slate-400">识别引擎 Provider</span>
            <select
              v-model="aiForm.provider"
              class="w-full rounded-xl bg-slate-950 border border-slate-700 px-3 py-2 text-slate-100"
            >
              <option value="disabled">禁用 (仅人工打标)</option>
              <option value="openai">OpenAI 兼容多模态 (推荐开源)</option>
              <option value="anthropic">Anthropic Claude</option>
              <option value="external">External 外部识别引擎 (免 Prompt)</option>
            </select>
          </label>

          <label class="space-y-1 md:col-span-2">
            <span class="text-slate-400">
              {{ aiForm.provider === 'external' ? '外部识别服务根地址（调用 POST /analyze & GET /health）' : 'API Base URL（留空使用官方默认地址）' }}
            </span>
            <input
              v-model="aiForm.base_url"
              type="text"
              :placeholder="aiForm.provider === 'external' ? 'http://host.docker.internal:9001' : 'https://api.openai.com/v1'"
              class="w-full rounded-xl bg-slate-950 border border-slate-700 px-3 py-2 text-slate-100 font-mono"
            />
          </label>

          <label class="space-y-1">
            <span class="text-slate-400">模型名称 Model</span>
            <input
              v-model="aiForm.model"
              type="text"
              placeholder="gpt-4o-mini"
              class="w-full rounded-xl bg-slate-950 border border-slate-700 px-3 py-2 text-slate-100 font-mono"
            />
          </label>

          <label class="space-y-1 md:col-span-2">
            <span class="text-slate-400">
              API Key / Bearer Token
              <span v-if="hasAPIKey" class="text-emerald-400 ml-1">（已保存：{{ apiKeyMasked }}，留空保持不变）</span>
            </span>
            <div class="flex gap-1.5">
              <input
                v-model="aiForm.api_key"
                type="password"
                autocomplete="new-password"
                :placeholder="hasAPIKey ? '留空保留现有密钥，输入新值覆盖' : 'sk-... 或外部服务 Bearer Token'"
                class="flex-1 rounded-xl bg-slate-950 border border-slate-700 px-3 py-2 text-slate-100 font-mono"
              />
              <button
                v-if="hasAPIKey"
                @click="saveAIConfig(true)"
                type="button"
                class="px-2.5 py-2 rounded-xl bg-slate-800 hover:bg-rose-900/50 text-slate-300 hover:text-rose-200 cursor-pointer"
                title="清空已保存的 API Key"
              >
                清空
              </button>
            </div>
          </label>

          <label class="space-y-1">
            <span class="text-slate-400">单次超时（秒）</span>
            <input
              v-model.number="aiForm.timeout_sec"
              type="number"
              min="30"
              max="1800"
              class="w-full rounded-xl bg-slate-950 border border-slate-700 px-3 py-2 text-slate-100 font-mono"
            />
          </label>

          <label class="space-y-1">
            <span class="text-slate-400">连续失败熔断阈值（次）</span>
            <input
              v-model.number="aiForm.consecutive_fail_max"
              type="number"
              min="1"
              max="20"
              class="w-full rounded-xl bg-slate-950 border border-slate-700 px-3 py-2 text-slate-100 font-mono"
            />
          </label>
        </div>

        <!-- 引擎 + LLM 级联协同配置（当主引擎为 external 时可选挂接辅助视觉模型） -->
        <div
          v-if="aiForm.provider === 'external'"
          class="rounded-xl bg-violet-950/20 border border-violet-500/30 p-4 space-y-3 text-xs"
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div>
              <p class="font-bold text-violet-200">⚡ 引擎 + LLM 级联协同（辅助视觉大模型，可选）</p>
              <p class="text-[11px] text-slate-400 mt-0.5">
                本地引擎全高置信时 $0 直出；遇到未知/低置信段仅抽 4~5 帧交辅助 LLM 定向补盲（保留 ±5s 边界）；遇到 160×90 低清老录播可自动直连辅助 LLM 防误判。
              </p>
            </div>
            <div class="flex flex-wrap gap-1.5">
              <button
                v-for="p in ASSIST_PRESETS"
                :key="p.label"
                @click="applyAssistPreset(p)"
                type="button"
                class="px-2 py-1 rounded-lg bg-slate-800/90 hover:bg-violet-900/50 text-[11px] text-slate-300 cursor-pointer"
              >
                {{ p.label }}
              </button>
            </div>
          </div>

          <div class="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-4 gap-3">
            <label class="space-y-1">
              <span class="text-slate-400">辅助视觉 LLM</span>
              <select
                v-model="aiForm.assist_provider"
                class="w-full rounded-xl bg-slate-950 border border-slate-700 px-3 py-2 text-slate-100"
              >
                <option value="">关闭（仅本地引擎 $0）</option>
                <option value="openai">OpenAI 兼容多模态</option>
                <option value="anthropic">Anthropic Claude</option>
              </select>
            </label>

            <label v-if="hasActiveAssist" class="space-y-1 md:col-span-2">
              <span class="text-slate-400">辅助 LLM Base URL（留空使用官方默认）</span>
              <input
                v-model="aiForm.assist_base_url"
                type="text"
                placeholder="https://api.openai.com/v1"
                class="w-full rounded-xl bg-slate-950 border border-slate-700 px-3 py-2 text-slate-100 font-mono"
              />
            </label>

            <label v-if="hasActiveAssist" class="space-y-1">
              <span class="text-slate-400">辅助模型 Model</span>
              <input
                v-model="aiForm.assist_model"
                type="text"
                placeholder="gpt-4o-mini"
                class="w-full rounded-xl bg-slate-950 border border-slate-700 px-3 py-2 text-slate-100 font-mono"
              />
            </label>

            <label v-if="hasActiveAssist" class="space-y-1 md:col-span-2">
              <span class="text-slate-400">
                辅助 LLM API Key
                <span v-if="hasAssistAPIKey" class="text-emerald-400 ml-1">（已保存：{{ assistAPIKeyMasked }}，留空保持不变）</span>
              </span>
              <div class="flex gap-1.5">
                <input
                  v-model="aiForm.assist_api_key"
                  type="password"
                  autocomplete="new-password"
                  :placeholder="hasAssistAPIKey ? '留空保留现有密钥，输入新值覆盖' : 'sk-...'"
                  class="flex-1 rounded-xl bg-slate-950 border border-slate-700 px-3 py-2 text-slate-100 font-mono"
                />
                <button
                  v-if="hasAssistAPIKey"
                  @click="saveAIConfig(false, true)"
                  type="button"
                  class="px-2.5 py-2 rounded-xl bg-slate-800 hover:bg-rose-900/50 text-slate-300 hover:text-rose-200 cursor-pointer"
                  title="清空已保存的辅助 LLM Key"
                >
                  清空
                </button>
              </div>
            </label>

            <label v-if="hasActiveAssist" class="space-y-1">
              <span class="text-slate-400">触发补盲置信度阈值 (&lt; N)</span>
              <input
                v-model.number="aiForm.assist_min_confidence"
                type="number"
                min="30"
                max="95"
                class="w-full rounded-xl bg-slate-950 border border-slate-700 px-3 py-2 text-slate-100 font-mono"
              />
            </label>

            <div v-if="hasActiveAssist" class="flex items-end">
              <button
                @click="runAssistAITest"
                :disabled="testingAssistAI"
                type="button"
                class="w-full px-3 py-2 rounded-xl bg-violet-900/40 hover:bg-violet-800/60 border border-violet-500/40 disabled:opacity-50 text-xs font-semibold text-violet-200 inline-flex items-center justify-center gap-1.5 cursor-pointer"
              >
                <Loader2 v-if="testingAssistAI" class="w-3.5 h-3.5 animate-spin" />
                <Plug v-else class="w-3.5 h-3.5 text-violet-300" />
                测试辅助 LLM
              </button>
            </div>
          </div>

          <div v-if="hasActiveAssist" class="flex flex-wrap items-center justify-between gap-2 pt-1">
            <label class="inline-flex items-center gap-2 text-slate-200 cursor-pointer">
              <input v-model="aiForm.assist_on_low_res" type="checkbox" class="rounded accent-violet-500" />
              <span>检测到 160×90 低清历史录播雪碧图时，自动直连辅助 LLM（避免跨分辨率域偏移误判）</span>
            </label>
            <div
              v-if="assistTestResult"
              class="text-xs px-2.5 py-1 rounded-lg border"
              :class="assistTestResult.ok ? 'bg-emerald-500/10 border-emerald-500/30 text-emerald-300' : 'bg-rose-500/10 border-rose-500/30 text-rose-300'"
            >
              {{ assistTestResult.ok ? '✓' : '✗' }} {{ assistTestResult.message }} ({{ assistTestResult.latency_ms }}ms)
            </div>
          </div>
        </div>

        <label v-if="aiForm.provider === 'openai' || aiForm.provider === 'anthropic' || hasActiveAssist" class="block space-y-1 text-xs">
          <span class="text-slate-400">可选：自定义 Prompt 补充（主播常用黑话、特定整合包名、常玩小众游戏提示）</span>
          <textarea
            v-model="aiForm.custom_prompt"
            rows="2"
            placeholder="例如：主播常把《杀戮尖塔》简称塔塔，每周五固定和朋友联机玩 Minecraft 整合包..."
            class="w-full rounded-xl bg-slate-950 border border-slate-700 px-3 py-2 text-slate-100"
          />
        </label>

        <!-- 自动分析开关 & 三维度预算表单 -->
        <div class="border-t border-slate-800 pt-4 space-y-3">
          <div class="flex flex-wrap items-center justify-between gap-3">
            <label class="inline-flex items-center gap-2 text-xs text-slate-200 cursor-pointer">
              <input v-model="aiForm.auto_tag_enabled" type="checkbox" class="rounded accent-violet-500" />
              <span class="font-semibold">封口后自动识别</span>
              <span class="text-slate-500">补传后自动更新草稿。跳过已有人工分段的场次，缺源等待中或时长异常时暂缓识别。</span>
            </label>

            <div class="flex items-center gap-2 text-xs">
              <span class="text-slate-400">预警比例 (%)</span>
              <input
                v-model.number="aiForm.warn_threshold_percent"
                type="number"
                min="10"
                max="99"
                class="w-20 rounded-lg bg-slate-950 border border-slate-700 px-2.5 py-1 text-slate-100 font-mono"
              />
            </div>
          </div>

          <div class="grid grid-cols-2 md:grid-cols-4 lg:grid-cols-6 gap-2.5 text-xs">
            <label class="space-y-1">
              <span class="text-slate-400">每日最大场次 (0不限)</span>
              <input v-model.number="aiForm.daily_max_jobs" type="number" min="0" class="w-full rounded-lg bg-slate-950 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100" />
            </label>
            <label class="space-y-1">
              <span class="text-slate-400">每月最大场次</span>
              <input v-model.number="aiForm.monthly_max_jobs" type="number" min="0" class="w-full rounded-lg bg-slate-950 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100" />
            </label>
            <label class="space-y-1">
              <span class="text-slate-400">自动触发每日上限</span>
              <input v-model.number="aiForm.auto_tag_max_per_day" type="number" min="0" class="w-full rounded-lg bg-slate-950 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100" />
            </label>
            <label class="space-y-1">
              <span class="text-slate-400">每日 Token 上限</span>
              <input v-model.number="aiForm.daily_max_tokens" type="number" min="0" step="10000" class="w-full rounded-lg bg-slate-950 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100" />
            </label>
            <label class="space-y-1">
              <span class="text-slate-400">每月 Token 上限</span>
              <input v-model.number="aiForm.monthly_max_tokens" type="number" min="0" step="100000" class="w-full rounded-lg bg-slate-950 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100" />
            </label>
            <label class="space-y-1">
              <span class="text-slate-400">货币符号</span>
              <select v-model="aiForm.currency" class="w-full rounded-lg bg-slate-950 border border-slate-700 px-2.5 py-1.5 text-slate-100">
                <option value="$">美元 ($)</option>
                <option value="¥">人民币 (¥)</option>
                <option value="€">欧元 (€)</option>
              </select>
            </label>
            <label class="space-y-1">
              <span class="text-slate-400">每日金额预算</span>
              <input v-model.number="aiForm.daily_budget" type="number" min="0" step="0.1" class="w-full rounded-lg bg-slate-950 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100" />
            </label>
            <label class="space-y-1">
              <span class="text-slate-400">每月金额预算</span>
              <input v-model.number="aiForm.monthly_budget" type="number" min="0" step="0.5" class="w-full rounded-lg bg-slate-950 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100" />
            </label>
            <label class="space-y-1 col-span-2">
              <span class="text-slate-400">输入单价 (每 1M Input Tokens)</span>
              <input v-model.number="aiForm.input_price_per_1m" type="number" min="0" step="0.01" class="w-full rounded-lg bg-slate-950 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100" />
            </label>
            <label class="space-y-1 col-span-2">
              <span class="text-slate-400">输出单价 (每 1M Output Tokens)</span>
              <input v-model.number="aiForm.output_price_per_1m" type="number" min="0" step="0.01" class="w-full rounded-lg bg-slate-950 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100" />
            </label>
          </div>
        </div>

        <div class="flex flex-wrap items-center justify-between gap-2 pt-2">
          <div v-if="aiTestResult" class="text-xs px-3 py-1.5 rounded-lg border" :class="aiTestResult.ok ? 'bg-emerald-500/10 border-emerald-500/30 text-emerald-300' : 'bg-rose-500/10 border-rose-500/30 text-rose-300'">
            {{ aiTestResult.ok ? '✓' : '✗' }} {{ aiTestResult.message }} ({{ aiTestResult.latency_ms }}ms)
          </div>
          <div v-else />

          <div class="flex items-center gap-2">
            <button
              @click="runAITest"
              :disabled="testingAI || aiForm.provider === 'disabled'"
              class="px-3.5 py-2 rounded-xl bg-slate-800 hover:bg-slate-700 disabled:opacity-50 text-xs font-semibold text-slate-200 inline-flex items-center gap-1.5 cursor-pointer"
            >
              <Loader2 v-if="testingAI" class="w-3.5 h-3.5 animate-spin" />
              <Plug v-else class="w-3.5 h-3.5 text-sky-400" />
              测试连通性
            </button>
            <button
              @click="saveAIConfig(false)"
              :disabled="savingAI"
              class="px-4 py-2 rounded-xl bg-sky-600 hover:bg-sky-500 disabled:opacity-50 text-xs font-semibold text-white inline-flex items-center gap-1.5 cursor-pointer"
            >
              <Loader2 v-if="savingAI" class="w-3.5 h-3.5 animate-spin" />
              <Save v-else class="w-3.5 h-3.5" />
              保存 AI 配置
            </button>
          </div>
        </div>
      </section>

      <!-- 3. 系统告警记录 & 站外推送渠道 -->
      <section class="rounded-2xl bg-slate-900 border border-slate-800 p-5 space-y-4">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-2">
            <Bell class="w-5 h-5 text-amber-400" />
            <div>
              <h3 class="text-sm font-bold text-white">
                系统告警中心 & 站外推送
                <span v-if="unackedCount > 0" class="ml-1.5 px-2 py-0.5 rounded-full bg-rose-500/20 text-rose-300 text-[11px] font-mono">
                  {{ unackedCount }} 条未读
                </span>
              </h3>
              <p class="text-[11px] text-slate-400">
                统一接收 AI 额度预警/熔断、上游欠费/鉴权失败、外部引擎失联及 B 站风控退避告警，内置同周期防轰炸去重
              </p>
            </div>
          </div>

          <button
            v-if="unackedCount > 0"
            @click="ackAll"
            class="px-3 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-200 inline-flex items-center gap-1 cursor-pointer"
          >
            <CheckCheck class="w-3.5 h-3.5 text-emerald-400" /> 全部标为已读
          </button>
        </div>

        <!-- 告警列表 -->
        <div v-if="alerts.length === 0" class="rounded-xl bg-slate-950/60 border border-slate-800 p-4 text-xs text-slate-500 text-center">
          暂无系统告警记录，一切运行平稳。
        </div>
        <div v-else class="space-y-2 max-h-64 overflow-y-auto pr-1">
          <div
            v-for="a in alerts"
            :key="a.id"
            class="rounded-xl border p-3 flex items-start justify-between gap-3 text-xs"
            :class="
              a.acknowledged
                ? 'bg-slate-950/40 border-slate-800/80 text-slate-400'
                : a.severity === 'critical'
                  ? 'bg-rose-500/10 border-rose-500/35 text-rose-100'
                  : 'bg-amber-500/10 border-amber-500/35 text-amber-100'
            "
          >
            <div class="space-y-0.5 min-w-0">
              <div class="flex flex-wrap items-center gap-2">
                <AlertTriangle class="w-3.5 h-3.5 shrink-0" :class="a.severity === 'critical' ? 'text-rose-400' : 'text-amber-400'" />
                <span class="font-semibold">{{ a.title }}</span>
                <span class="px-1.5 py-0.5 rounded bg-slate-800 text-[10px] font-mono text-slate-300">{{ a.category }}</span>
                <span class="text-[10px] text-slate-500 font-mono">{{ new Date(a.created_at).toLocaleString() }}</span>
              </div>
              <p class="text-[11px] opacity-90 break-words">{{ a.message }}</p>
            </div>
            <button
              v-if="!a.acknowledged"
              @click="ackOne(a.id)"
              class="px-2 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-[11px] text-slate-200 shrink-0 inline-flex items-center gap-1 cursor-pointer"
            >
              <Check class="w-3 h-3" /> 已读
            </button>
          </div>
        </div>

        <!-- 站外推送渠道配置 -->
        <div class="border-t border-slate-800 pt-4 space-y-3">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <label class="inline-flex items-center gap-2 text-xs text-slate-200 cursor-pointer">
              <input v-model="channelsForm.enabled" type="checkbox" class="rounded accent-amber-500" />
              <span class="font-semibold">启用站外推送通知</span>
              <span class="text-slate-500">（Bark / 飞书 / 钉钉 / 企业微信 / Discord / Telegram / Webhook）</span>
            </label>

            <button
              @click="addChannel"
              class="px-2.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-200 inline-flex items-center gap-1 cursor-pointer"
            >
              <Plus class="w-3.5 h-3.5" /> 添加推送渠道
            </button>
          </div>

          <div v-for="(ch, idx) in channelsForm.channels" :key="ch.id" class="rounded-xl bg-slate-950/70 border border-slate-800 p-3 space-y-2 text-xs">
            <div class="grid grid-cols-1 md:grid-cols-6 gap-2">
              <select v-model="ch.type" class="rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 text-slate-100">
                <option value="bark">Bark (iOS/Mac)</option>
                <option value="feishu">飞书机器人</option>
                <option value="dingtalk">钉钉机器人</option>
                <option value="wecom">企业微信</option>
                <option value="discord">Discord</option>
                <option value="telegram">Telegram Bot</option>
                <option value="webhook">通用 Webhook</option>
              </select>
              <input v-model="ch.name" type="text" placeholder="名称" class="rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 text-slate-100" />
              <input
                v-model="ch.url"
                type="text"
                :placeholder="ch.type === 'telegram' ? '可选代理 (默认 api.telegram.org)' : 'Webhook / Bark URL'"
                class="md:col-span-2 rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100"
              />
              <select v-model="ch.min_sev" class="rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 text-slate-100">
                <option value="info">全部 (Info+)</option>
                <option value="warning">预警及紧急 (Warning+)</option>
                <option value="critical">仅紧急熔断 (Critical)</option>
              </select>
              <div class="flex items-center justify-end gap-2">
                <label class="inline-flex items-center gap-1 text-slate-300 cursor-pointer">
                  <input v-model="ch.enabled" type="checkbox" class="rounded accent-emerald-500" /> 启用
                </label>
                <button @click="removeChannel(idx)" class="p-1.5 rounded-lg text-slate-400 hover:text-rose-400 hover:bg-slate-800 cursor-pointer">
                  <Trash2 class="w-3.5 h-3.5" />
                </button>
              </div>
            </div>

            <div v-if="ch.type === 'telegram' || ch.type === 'webhook'" class="grid grid-cols-1 md:grid-cols-2 gap-2">
              <input
                v-model="ch.secret"
                type="password"
                autocomplete="new-password"
                :placeholder="ch.type === 'telegram' ? 'Telegram Bot Token' : '可选 Authorization Bearer Token'"
                class="rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100"
              />
              <input
                v-if="ch.type === 'telegram'"
                v-model="ch.chat_id"
                type="text"
                placeholder="Telegram Chat ID"
                class="rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100"
              />
            </div>
          </div>

          <div v-if="channelTestResults.length > 0" class="flex flex-wrap gap-2 text-xs">
            <span
              v-for="r in channelTestResults"
              :key="r.id"
              class="px-2.5 py-1 rounded-lg border"
              :class="r.ok ? 'bg-emerald-500/10 border-emerald-500/30 text-emerald-300' : 'bg-rose-500/10 border-rose-500/30 text-rose-300'"
            >
              {{ r.name }}: {{ r.ok ? `成功 (${r.latency_ms}ms)` : r.error }}
            </span>
          </div>

          <div class="flex justify-end gap-2">
            <button
              @click="testChannels"
              :disabled="testingChannels || channelsForm.channels.length === 0"
              class="px-3.5 py-2 rounded-xl bg-slate-800 hover:bg-slate-700 disabled:opacity-50 text-xs font-semibold text-slate-200 inline-flex items-center gap-1.5 cursor-pointer"
            >
              <Loader2 v-if="testingChannels" class="w-3.5 h-3.5 animate-spin" />
              <Send v-else class="w-3.5 h-3.5 text-amber-400" />
              发送测试推送
            </button>
            <button
              @click="saveChannels"
              :disabled="savingChannels"
              class="px-4 py-2 rounded-xl bg-amber-600 hover:bg-amber-500 disabled:opacity-50 text-xs font-semibold text-white inline-flex items-center gap-1.5 cursor-pointer"
            >
              <Loader2 v-if="savingChannels" class="w-3.5 h-3.5 animate-spin" />
              <Save v-else class="w-3.5 h-3.5" />
              保存推送渠道
            </button>
          </div>
        </div>
      </section>

      <!-- 4. 目标主播与第三方录播源热配置 -->
      <section class="rounded-2xl bg-slate-900 border border-slate-800 p-5 space-y-4">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-2">
            <Radio class="w-5 h-5 text-emerald-400" />
            <div>
              <h3 class="text-sm font-bold text-white">主播官方源 & 第三方录播源配置（热生效）</h3>
              <p class="text-[11px] text-slate-400">
                公开备注最多 20 个字符。游戏场次的播放按钮将只显示备注，留空显示 UP 主原名。
              </p>
            </div>
          </div>
          <button
            @click="addBackupSource"
            class="px-2.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-200 inline-flex items-center gap-1 cursor-pointer"
          >
            <Plus class="w-3.5 h-3.5" /> 添加第三方录播源
          </button>
        </div>

        <div class="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-3 text-xs">
          <label class="space-y-1">
            <span class="text-slate-400">目标主播 UID (TARGET_UP_MID)</span>
            <input v-model.number="sourcesForm.target_up_mid" type="number" class="w-full rounded-xl bg-slate-950 border border-slate-700 px-3 py-2 font-mono text-slate-100" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">目标主播名称</span>
            <input v-model="sourcesForm.target_up_name" type="text" class="w-full rounded-xl bg-slate-950 border border-slate-700 px-3 py-2 text-slate-100" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">官方源公开备注</span>
            <input v-model.trim="sourcesForm.official_remark" type="text" maxlength="20" placeholder="留空显示原名" class="w-full rounded-xl bg-slate-950 border border-slate-700 px-3 py-2 text-slate-100" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">官方直播回放系列 ID (Series ID)</span>
            <input v-model.number="sourcesForm.official_series_id" type="number" class="w-full rounded-xl bg-slate-950 border border-slate-700 px-3 py-2 font-mono text-slate-100" />
          </label>
        </div>

        <!-- 官方源标题正则与信息提取规则 -->
        <div v-if="sourcesForm.official_title_rules" class="rounded-xl bg-slate-950/60 border border-slate-800 p-3 space-y-2.5 text-xs">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <button
              type="button"
              @click="toggleRulePanel('official')"
              class="inline-flex items-center gap-1.5 text-slate-300 hover:text-sky-300 font-medium cursor-pointer"
            >
              <SlidersHorizontal class="w-3.5 h-3.5 text-sky-400" />
              <span>官方源标题正则与提取规则</span>
              <span
                v-if="countActiveTitleRules(sourcesForm.official_title_rules) > 0"
                class="px-1.5 py-0.5 rounded bg-sky-500/20 text-sky-300 text-[10px]"
              >
                已配 {{ countActiveTitleRules(sourcesForm.official_title_rules) }} 项
              </span>
              <span class="text-[11px] text-slate-500">{{ expandedRuleKeys['official'] ? '收起' : '展开配置' }}</span>
            </button>
            <button
              type="button"
              @click="openOfficialPreview"
              class="px-2.5 py-1 rounded-lg bg-sky-500/15 hover:bg-sky-500/25 border border-sky-500/30 text-sky-300 inline-flex items-center gap-1 cursor-pointer"
            >
              <FlaskConical class="w-3.5 h-3.5" /> 测试规则
            </button>
          </div>
          <div v-if="expandedRuleKeys['official']" class="grid grid-cols-1 md:grid-cols-2 gap-2.5 pt-1 border-t border-slate-800/80">
            <label class="space-y-1">
              <span class="text-slate-400">包含正则 (include_regex，命中才收录)</span>
              <input v-model="sourcesForm.official_title_rules.include_regex" type="text" placeholder="例：直播回放|20\d{2}年\d{1,2}月" class="w-full rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100" />
            </label>
            <label class="space-y-1">
              <span class="text-slate-400">排除正则 (exclude_regex，命中即排除)</span>
              <input v-model="sourcesForm.official_title_rules.exclude_regex" type="text" placeholder="例：【(?:切片|精华|预告)】" class="w-full rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100" />
            </label>
            <label class="space-y-1">
              <span class="text-slate-400">日期提取正则 (需含 (?P&lt;month&gt;) (?P&lt;day&gt;))</span>
              <input v-model="sourcesForm.official_title_rules.date_regex" type="text" placeholder="例：(?P<year>\d{4})年(?P<month>\d{1,2})月(?P<day>\d{1,2})日" class="w-full rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100" />
            </label>
            <label class="space-y-1">
              <span class="text-slate-400">游戏线索提取正则 (优先 (?P&lt;game&gt;...))</span>
              <input v-model="sourcesForm.official_title_rules.game_extract_regex" type="text" placeholder="例：】(?P<game>[^（(【]+)" class="w-full rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100" />
            </label>
            <label class="space-y-1">
              <span class="text-slate-400">标题清洗正则 (去除匹配到的固定模板前缀/后缀)</span>
              <input v-model="sourcesForm.official_title_rules.title_clean_regex" type="text" placeholder="例：^【直播回放】\s*" class="w-full rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100" />
            </label>
            <div class="flex items-end pb-1">
              <label class="inline-flex items-center gap-2 text-slate-300 cursor-pointer">
                <input v-model="sourcesForm.official_title_rules.case_insensitive" type="checkbox" class="rounded accent-sky-500" />
                忽略大小写 (Case-Insensitive，Go 与 JS 统一生效)
              </label>
            </div>
          </div>
        </div>

        <div v-if="sourcesForm.backup_sources.length > 0" class="space-y-2.5">
          <div
            v-for="(src, idx) in sourcesForm.backup_sources"
            :key="src.id || idx"
            class="rounded-xl bg-slate-950/70 border border-slate-800 p-3 space-y-2.5 text-xs"
          >
            <div class="grid grid-cols-1 md:grid-cols-3 gap-2">
              <label class="space-y-1">
                <span class="text-slate-400">录播号 UID</span>
                <input v-model.number="src.mid" type="number" placeholder="录播号 UID" class="w-full rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100" />
              </label>
              <label class="space-y-1">
                <span class="text-slate-400">录播号名称</span>
                <input v-model="src.name" type="text" placeholder="录播号名称" class="w-full rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 text-slate-100" />
              </label>
              <label class="space-y-1">
                <span class="text-slate-400">第三方源公开备注</span>
                <input v-model.trim="src.remark" type="text" maxlength="20" placeholder="留空显示原名" class="w-full rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 text-slate-100" />
              </label>
            </div>
            <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-[1fr_1fr_auto_auto] gap-2">
              <input v-model="src.title_include" type="text" placeholder="标题必须包含词(可选)" class="rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 text-slate-100" />
              <input
                :value="excludeStr(src)"
                @input="setExcludeStr(src, ($event.target as HTMLInputElement).value)"
                type="text"
                placeholder="标题排除词(逗号分隔)"
                class="rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 text-slate-100"
              />
              <select v-model="src.variant_mode" class="rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 text-slate-100">
                <option value="default_danmaku">默认弹幕版</option>
                <option value="default_clean">默认纯净流</option>
              </select>
              <div class="flex items-center justify-end gap-1.5">
                <label class="inline-flex items-center gap-1 text-slate-300 cursor-pointer">
                  <input v-model="src.archived" type="checkbox" class="rounded accent-slate-500" /> 已归档
                </label>
                <button
                  type="button"
                  @click="toggleRulePanel(src.id || String(idx))"
                  class="px-2 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-200 inline-flex items-center gap-1 cursor-pointer"
                  title="展开标题正则与信息提取规则"
                >
                  <SlidersHorizontal class="w-3 h-3 text-sky-400" />
                  <span>正则</span>
                  <span
                    v-if="countActiveTitleRules(src.title_rules) > 0"
                    class="px-1 rounded bg-sky-500/25 text-sky-300 text-[10px]"
                  >
                    {{ countActiveTitleRules(src.title_rules) }}
                  </span>
                </button>
                <button
                  type="button"
                  @click="openBackupPreview(src)"
                  class="p-1.5 rounded-lg bg-sky-500/15 hover:bg-sky-500/25 text-sky-300 cursor-pointer"
                  title="沙盒测试此录播源的筛选与提取规则"
                >
                  <FlaskConical class="w-3.5 h-3.5" />
                </button>
                <button @click="removeBackupSource(idx)" class="p-1.5 rounded-lg text-slate-400 hover:text-rose-400 hover:bg-slate-800 cursor-pointer">
                  <Trash2 class="w-3.5 h-3.5" />
                </button>
              </div>
            </div>

            <!-- 第三方源展开的正则与提取规则 -->
            <div
              v-if="src.title_rules && expandedRuleKeys[src.id || String(idx)]"
              class="grid grid-cols-1 md:grid-cols-2 gap-2.5 pt-2.5 border-t border-slate-800/80"
            >
              <label class="space-y-1">
                <span class="text-slate-400">包含正则 (include_regex，命中才收录)</span>
                <input v-model="src.title_rules.include_regex" type="text" placeholder="例：少年\s*pi|pi神" class="w-full rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100" />
              </label>
              <label class="space-y-1">
                <span class="text-slate-400">排除正则 (exclude_regex，命中即排除)</span>
                <input v-model="src.title_rules.exclude_regex" type="text" placeholder="例：【(?:切片|合集|精华)】" class="w-full rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100" />
              </label>
              <label class="space-y-1">
                <span class="text-slate-400">日期提取正则 (需含 (?P&lt;month&gt;) (?P&lt;day&gt;))</span>
                <input v-model="src.title_rules.date_regex" type="text" placeholder="例：【(?P<year>\d{4})\.(?P<month>\d{1,2})\.(?P<day>\d{1,2})】" class="w-full rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100" />
              </label>
              <label class="space-y-1">
                <span class="text-slate-400">游戏线索提取正则 (优先 (?P&lt;game&gt;...))</span>
                <input v-model="src.title_rules.game_extract_regex" type="text" placeholder="例：】(?P<game>[^（(【]+)" class="w-full rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100" />
              </label>
              <label class="space-y-1">
                <span class="text-slate-400">纯净流变体正则 (variant_clean_regex)</span>
                <input v-model="src.title_rules.variant_clean_regex" type="text" placeholder="例：纯净|无弹幕" class="w-full rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100" />
              </label>
              <label class="space-y-1">
                <span class="text-slate-400">弹幕版变体正则 (variant_danmaku_regex)</span>
                <input v-model="src.title_rules.variant_danmaku_regex" type="text" placeholder="例：弹幕版|带弹幕" class="w-full rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100" />
              </label>
              <label class="space-y-1">
                <span class="text-slate-400">标题清洗正则 (title_clean_regex)</span>
                <input v-model="src.title_rules.title_clean_regex" type="text" placeholder="例：^【直播录像】\s*" class="w-full rounded-lg bg-slate-900 border border-slate-700 px-2.5 py-1.5 font-mono text-slate-100" />
              </label>
              <div class="flex items-end justify-between pb-1 gap-2">
                <label class="inline-flex items-center gap-2 text-slate-300 cursor-pointer">
                  <input v-model="src.title_rules.case_insensitive" type="checkbox" class="rounded accent-sky-500" />
                  忽略大小写
                </label>
                <button
                  type="button"
                  @click="openBackupPreview(src)"
                  class="px-2.5 py-1 rounded-lg bg-sky-500/15 hover:bg-sky-500/25 border border-sky-500/30 text-sky-300 inline-flex items-center gap-1 cursor-pointer"
                >
                  <FlaskConical class="w-3.5 h-3.5" /> 沙盒测试规则
                </button>
              </div>
            </div>
          </div>
        </div>

        <div class="flex justify-end">
          <button
            @click="saveSources"
            :disabled="savingSources"
            class="px-4 py-2 rounded-xl bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-xs font-semibold text-white inline-flex items-center gap-1.5 cursor-pointer"
          >
            <Loader2 v-if="savingSources" class="w-3.5 h-3.5 animate-spin" />
            <Save v-else class="w-3.5 h-3.5" />
            保存数据源配置
          </button>
        </div>
      </section>

      <TitleRulesPreviewModal
        :open="previewOpen"
        :target="previewTarget"
        @close="previewOpen = false"
      />
    </template>
  </div>
</template>
