<script setup lang="ts">
import BaseModal from '../ui/BaseModal.vue'
import { computed, ref, watch } from 'vue'
import {
  CheckCircle2,
  FlaskConical,
  Loader2,
  RefreshCw,
  Sparkles,
  X,
  XCircle,
} from 'lucide-vue-next'
import {
  api,
  type AdminPreviewTitleRulesRequest,
  type AdminPreviewTitleRulesResponse,
  type AdminTitleRulesConfig,
} from '../../api/client'

export interface TitleRulesPreviewTarget {
  label: string
  source_kind: 'official' | 'backup'
  mid?: number
  list_type?: number
  biz_id?: number
  variant_mode?: string
  min_duration_sec?: number
  title_include?: string
  title_exclude?: string[]
  title_rules: AdminTitleRulesConfig
}

const props = defineProps<{
  open: boolean
  target: TitleRulesPreviewTarget | null
}>()

const emit = defineEmits<{
  (e: 'close'): void
}>()

const sampleMode = ref<'local' | 'live' | 'custom'>('local')
const customText = ref(
  [
    '【2026.12.25】黑神话悟空 / 杀戮尖塔 (纯净版)',
    '少年Pi 直播回放 2026-12-24 20点场',
    '【切片】名场面合集 2026.12.20',
  ].join('\n'),
)
const filterTab = ref<'all' | 'included' | 'excluded'>('all')
const loading = ref(false)
const errorMsg = ref('')
const result = ref<AdminPreviewTitleRulesResponse | null>(null)

const filteredItems = computed(() => {
  const items = result.value?.items || []
  if (filterTab.value === 'included') return items.filter((i) => i.included)
  if (filterTab.value === 'excluded') return items.filter((i) => !i.included)
  return items
})

async function runPreview() {
  if (!props.target) return
  loading.value = true
  errorMsg.value = ''
  try {
    const payload: AdminPreviewTitleRulesRequest = {
      source_kind: props.target.source_kind,
      mid: props.target.mid,
      list_type: props.target.list_type,
      biz_id: props.target.biz_id,
      variant_mode: props.target.variant_mode,
      min_duration_sec: props.target.min_duration_sec,
      title_include: props.target.title_include,
      title_exclude: props.target.title_exclude,
      title_rules: props.target.title_rules,
      sample_mode: sampleMode.value,
      limit: 30,
    }
    if (sampleMode.value === 'custom') {
      payload.custom_titles = customText.value
        .split('\n')
        .map((x) => x.trim())
        .filter(Boolean)
    }
    result.value = await api.admin.previewSourceTitleRules(payload)
  } catch (e: any) {
    errorMsg.value = e?.message || '预览规则失败'
    result.value = null
  } finally {
    loading.value = false
  }
}

watch(
  () => [props.open, props.target] as const,
  ([isOpen]) => {
    if (isOpen && props.target) {
      filterTab.value = 'all'
      sampleMode.value = 'local'
      runPreview()
    }
  },
)

function fmtDuration(sec?: number): string {
  if (!sec || sec <= 0) return ''
  const h = Math.floor(sec / 3600)
  const m = Math.floor((sec % 3600) / 60)
  return h > 0 ? `${h}h${String(m).padStart(2, '0')}m` : `${m}m`
}
</script>

<template>
  <Teleport to="body">
    <BaseModal
      v-if="open && target"
      label="标题规则预览"
      class="bg-slate-950/80 backdrop-blur-sm"
      @close="emit('close')"
    >
      <div
        class="w-full max-w-4xl max-h-[88vh] rounded-2xl bg-slate-900 border border-slate-700/80 shadow-2xl flex flex-col overflow-hidden"
      >
        <!-- Header -->
        <div class="px-5 py-3.5 border-b border-slate-800 flex items-center justify-between gap-3">
          <div class="flex items-center gap-2 min-w-0">
            <FlaskConical class="w-4 h-4 text-sky-400 shrink-0" />
            <div class="min-w-0">
              <h3 class="text-sm font-bold text-slate-100 truncate">
                标题正则与信息提取沙盒 — {{ target.label }}
              </h3>
              <p class="text-[11px] text-slate-400">
                纯只读 Dry-Run 模拟（不修改数据库），验证收录/排除筛选与日期、变体、游戏名、清洗标题提取效果
              </p>
            </div>
          </div>
          <button
            @click="emit('close')"
            class="p-1.5 rounded-lg text-slate-400 hover:text-slate-100 hover:bg-slate-800 cursor-pointer"
          >
            <X class="w-4 h-4" />
          </button>
        </div>

        <!-- Controls -->
        <div class="px-5 py-3 border-b border-slate-800/80 bg-slate-950/40 space-y-2.5">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <div class="inline-flex rounded-lg bg-slate-900 border border-slate-800 p-0.5 text-xs">
              <button
                @click="sampleMode = 'local'; runPreview()"
                :class="sampleMode === 'local' ? 'bg-sky-600 text-white' : 'text-slate-400 hover:text-slate-200'"
                class="px-2.5 py-1 rounded-md transition cursor-pointer"
              >
                本地已入库样本 (0 请求)
              </button>
              <button
                @click="sampleMode = 'live'; runPreview()"
                :class="sampleMode === 'live' ? 'bg-sky-600 text-white' : 'text-slate-400 hover:text-slate-200'"
                class="px-2.5 py-1 rounded-md transition cursor-pointer"
              >
                拉取 B 站最新一页
              </button>
              <button
                @click="sampleMode = 'custom'"
                :class="sampleMode === 'custom' ? 'bg-sky-600 text-white' : 'text-slate-400 hover:text-slate-200'"
                class="px-2.5 py-1 rounded-md transition cursor-pointer"
              >
                手动粘贴标题
              </button>
            </div>

            <button
              @click="runPreview"
              :disabled="loading"
              class="px-3 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 disabled:opacity-50 text-xs font-medium text-white inline-flex items-center gap-1.5 cursor-pointer"
            >
              <Loader2 v-if="loading" class="w-3.5 h-3.5 animate-spin" />
              <RefreshCw v-else class="w-3.5 h-3.5" />
              重新执行测试
            </button>
          </div>

          <div v-if="sampleMode === 'custom'" class="space-y-1">
            <textarea
              v-model="customText"
              rows="3"
              placeholder="每行输入一条测试视频标题..."
              class="w-full rounded-xl bg-slate-950 border border-slate-700 px-3 py-2 text-xs font-mono text-slate-100"
            />
          </div>

          <!-- Summary bar -->
          <div v-if="result" class="flex flex-wrap items-center justify-between gap-2 text-xs">
            <div class="flex flex-wrap items-center gap-2">
              <span class="px-2 py-0.5 rounded-md bg-slate-800 text-slate-300">
                共 {{ result.summary.total }} 条
              </span>
              <span class="px-2 py-0.5 rounded-md bg-emerald-500/15 text-emerald-300 border border-emerald-500/30">
                收录 {{ result.summary.included }}
              </span>
              <span class="px-2 py-0.5 rounded-md bg-rose-500/15 text-rose-300 border border-rose-500/30">
                排除 {{ result.summary.excluded }}
              </span>
              <span
                v-if="result.summary.date_extracted > 0"
                class="px-2 py-0.5 rounded-md bg-sky-500/15 text-sky-300 border border-sky-500/30"
              >
                正则提取日期 {{ result.summary.date_extracted }}
              </span>
              <span
                v-if="result.summary.games_extracted > 0"
                class="px-2 py-0.5 rounded-md bg-violet-500/15 text-violet-300 border border-violet-500/30"
              >
                正则提取游戏 {{ result.summary.games_extracted }}
              </span>
            </div>

            <div class="inline-flex rounded-lg bg-slate-900 border border-slate-800 p-0.5 text-[11px]">
              <button
                @click="filterTab = 'all'"
                :class="filterTab === 'all' ? 'bg-slate-700 text-white' : 'text-slate-400'"
                class="px-2 py-0.5 rounded cursor-pointer"
              >
                全部
              </button>
              <button
                @click="filterTab = 'included'"
                :class="filterTab === 'included' ? 'bg-emerald-700/80 text-white' : 'text-slate-400'"
                class="px-2 py-0.5 rounded cursor-pointer"
              >
                仅收录
              </button>
              <button
                @click="filterTab = 'excluded'"
                :class="filterTab === 'excluded' ? 'bg-rose-700/80 text-white' : 'text-slate-400'"
                class="px-2 py-0.5 rounded cursor-pointer"
              >
                仅排除
              </button>
            </div>
          </div>
        </div>

        <!-- Body -->
        <div class="flex-1 overflow-y-auto p-4 space-y-2">
          <div
            v-if="errorMsg"
            class="rounded-xl bg-rose-950/60 border border-rose-500/40 px-4 py-3 text-xs text-rose-200"
          >
            {{ errorMsg }}
          </div>

          <div v-else-if="loading" class="py-12 text-center text-xs text-slate-400">
            <Loader2 class="w-5 h-5 animate-spin inline mr-2 text-sky-400" />正在执行规则评估...
          </div>

          <div
            v-else-if="filteredItems.length === 0"
            class="py-10 text-center text-xs text-slate-500"
          >
            当前样本条件下没有可展示的条目
          </div>

          <div
            v-for="(item, i) in filteredItems"
            :key="item.bvid || i"
            class="rounded-xl border px-3.5 py-2.5 text-xs space-y-1.5"
            :class="
              item.included
                ? 'bg-slate-950/60 border-slate-800'
                : 'bg-rose-950/20 border-rose-900/40'
            "
          >
            <div class="flex items-start justify-between gap-2">
              <div class="flex items-start gap-2 min-w-0">
                <CheckCircle2 v-if="item.included" class="w-4 h-4 text-emerald-400 shrink-0 mt-0.5" />
                <XCircle v-else class="w-4 h-4 text-rose-400 shrink-0 mt-0.5" />
                <div class="min-w-0">
                  <div class="text-slate-100 font-medium break-all">{{ item.title }}</div>
                  <div
                    v-if="item.cleaned_title"
                    class="text-[11px] text-amber-300/90 mt-0.5 flex items-center gap-1"
                  >
                    <Sparkles class="w-3 h-3 shrink-0" />
                    <span>清洗后标题：{{ item.cleaned_title }}</span>
                  </div>
                </div>
              </div>
              <span
                class="shrink-0 px-2 py-0.5 rounded text-[11px]"
                :class="
                  item.included
                    ? 'bg-emerald-500/15 text-emerald-300'
                    : 'bg-rose-500/15 text-rose-300'
                "
              >
                {{ item.reason }}
              </span>
            </div>

            <!-- Metadata chips -->
            <div class="flex flex-wrap items-center gap-1.5 pl-6 text-[11px]">
              <span v-if="item.bvid" class="font-mono text-slate-500">{{ item.bvid }}</span>
              <span v-if="item.duration" class="text-slate-500">{{ fmtDuration(item.duration) }}</span>
              <span
                v-if="item.extracted_date || item.effective_date"
                class="px-1.5 py-0.5 rounded border"
                :class="
                  item.extracted_date
                    ? 'bg-sky-500/15 text-sky-300 border-sky-500/30'
                    : 'bg-slate-800/80 text-slate-400 border-slate-700'
                "
              >
                日期: {{ item.extracted_date || item.effective_date
                }}{{ item.extracted_hour >= 0 ? ` ${item.extracted_hour}点` : ''
                }}{{ item.extracted_date ? ' (正则)' : ' (默认)' }}
              </span>
              <span
                v-if="item.extracted_variant || item.effective_variant"
                class="px-1.5 py-0.5 rounded border"
                :class="
                  item.extracted_variant && item.extracted_variant === item.effective_variant
                    ? 'bg-teal-500/15 text-teal-300 border-teal-500/30'
                    : 'bg-slate-800/80 text-slate-400 border-slate-700'
                "
              >
                变体: {{ item.effective_variant || item.extracted_variant
                }}{{ item.extracted_variant && item.extracted_variant === item.effective_variant ? ' (正则)' : ' (内置规则)' }}
              </span>
              <span
                v-for="g in item.extracted_games || []"
                :key="'re-' + g"
                class="px-1.5 py-0.5 rounded bg-violet-500/15 text-violet-300 border border-violet-500/30"
              >
                游戏(正则): {{ g }}
              </span>
              <span
                v-for="g in (item.effective_games || []).filter((x) => !(item.extracted_games || []).includes(x))"
                :key="'def-' + g"
                class="px-1.5 py-0.5 rounded bg-slate-800/80 text-slate-400 border border-slate-700"
              >
                游戏(默认): {{ g }}
              </span>
            </div>
          </div>
        </div>
      </div>
    </BaseModal>
  </Teleport>
</template>
