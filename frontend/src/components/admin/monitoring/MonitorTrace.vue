<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, shallowRef, watch } from 'vue'
import { ChevronRight, RefreshCw, X } from 'lucide-vue-next'
import { monitorApi, type TraceTarget } from '../../../api/monitor'
import { bytes, cacheLabels, clientLabels, listenerLabels, localTime, micros, trafficLabels } from './records'
import { buildTimeline } from './trace'

const props = defineProps<{ target: TraceTarget }>()
const emit = defineEmits<{ close: [] }>()
const panel = ref<HTMLElement>()
const trace = shallowRef<ReturnType<typeof buildTimeline>>()
const loading = ref(false)
const error = ref('')
const byRequest = computed(() => 'request_id' in props.target)
let pending: AbortController | undefined

async function refresh() {
  pending?.abort()
  pending = new AbortController()
  const { signal } = pending
  loading.value = true
  error.value = ''
  try {
    const result = await monitorApi.trace(props.target, signal)
    if (!signal.aborted) trace.value = buildTimeline(result)
  } catch (e) {
    if (!signal.aborted) error.value = e instanceof Error ? e.message : '链路读取失败'
  } finally {
    if (!signal.aborted) loading.value = false
  }
}

watch(() => props.target, () => {
  trace.value = undefined
  void refresh()
  void nextTick(() => panel.value?.focus())
}, { immediate: true })
onUnmounted(() => pending?.abort())
</script>

<template>
  <section
    id="monitor-trace" ref="panel" tabindex="-1" aria-label="链路诊断" :aria-busy="loading"
    class="min-w-0 space-y-3 rounded-xl border border-teal-800/70 bg-slate-950/60 p-3 leading-5 tabular-nums focus:outline-none sm:p-4"
    @keydown.esc.stop="emit('close')"
  >
    <header class="flex flex-wrap items-center justify-between gap-2">
      <div class="flex min-w-0 flex-wrap items-center gap-x-3">
        <h3 class="font-semibold text-teal-200">{{ byRequest ? '请求链路' : '操作链路' }}</h3>
        <code class="break-all text-slate-300">{{ 'request_id' in target ? target.request_id : target.operation_id }}</code>
        <span v-if="trace">快照 {{ localTime(trace.asOf) }}</span>
      </div>
      <div class="flex items-center gap-3">
        <button
          type="button" :disabled="loading" class="inline-flex cursor-pointer items-center gap-1 text-slate-300 hover:text-white"
          @click="refresh"
        >
          <RefreshCw class="size-3.5" :class="{ 'animate-spin': loading }" /> 刷新链路
        </button>
        <button
          type="button" aria-label="关闭链路" class="inline-flex cursor-pointer items-center gap-1 text-slate-300 hover:text-white"
          @click="emit('close')"
        ><X class="size-4" /> 关闭</button>
      </div>
    </header>

    <p v-if="error" role="alert" class="text-rose-300">{{ error }}{{ trace ? '，已保留上次快照' : '' }}</p>
    <p v-if="!trace && loading" role="status">正在读取链路…</p>
    <template v-if="trace">
      <p v-if="trace.truncated" role="status" class="text-amber-300">外呼记录过多，已截断。下方仅统计显示的部分。</p>
      <p v-if="!trace.items.length" role="status" class="py-3 text-center">当前进程与异常留档中均未找到相关记录。</p>
      <template v-else>
        <div class="flex flex-wrap items-center gap-x-4 gap-y-1">
          <span class="text-slate-200">时间跨度 {{ micros(trace.span) }}</span>
          <span>外呼 {{ trace.calls }} 次，其中重试 {{ trace.retries }} 次</span>
          <span v-if="trace.errors" class="text-rose-300">错误 {{ trace.errors }} 条</span>
          <span v-if="trace.archived">来自留档 {{ trace.archived }} 条</span>
          <span v-if="byRequest && !trace.hasParent" class="text-amber-300">未找到父请求，仅显示关联外呼。</span>
        </div>
        <div class="max-h-[45vh] overflow-y-auto rounded-lg border border-slate-800">
          <div
            class="sticky top-0 z-10 hidden grid-cols-[minmax(0,1fr)_6rem_minmax(0,1.2fr)_6rem] gap-3 bg-slate-800 px-3 py-1.5 text-slate-300 md:grid"
            aria-hidden="true"
          >
            <span>请求或外呼 · 展开详情</span>
            <span class="text-right">开始偏移</span>
            <div class="flex justify-between"><span>0 ms</span><span>{{ micros(trace.span) }}</span></div>
            <span class="text-right">耗时</span>
          </div>
          <details
            v-for="{ row, archived, start, offset, elapsed, group, bar, error: failed } in trace.items"
            :key="row.event_id" class="group border-b border-slate-800 last:border-0 open:bg-slate-900/80"
          >
            <summary
              class="grid cursor-pointer list-none grid-cols-2 items-center gap-x-3 gap-y-1 px-3 py-2 hover:bg-slate-800/50 md:grid-cols-[minmax(0,1fr)_6rem_minmax(0,1.2fr)_6rem] [&::-webkit-details-marker]:hidden"
            >
              <span class="col-span-2 flex min-w-0 items-center gap-1.5 md:col-span-1">
                <ChevronRight class="size-3.5 shrink-0 group-open:rotate-90" />
                <span class="min-w-0">
                  <span class="block break-all font-mono text-slate-200">{{ row.method }} {{ row.operation }}</span>
                  <span class="flex flex-wrap gap-x-2 text-[11px]">
                    <span>{{ row.provider || '入站' }}</span>
                    <span v-if="group">操作 {{ group }}</span>
                    <span v-if="row.attempt" :class="{ 'text-amber-300': row.attempt > 1 }">第 {{ row.attempt }} 次</span>
                    <span>{{ archived ? '留档' : '实时' }}</span>
                    <span :class="failed ? 'text-rose-300' : row.status_code == null ? 'text-sky-300' : 'text-teal-300'">
                      {{ row.status_code === undefined ? '处理中' : row.status_code ?? '无响应' }} {{ row.error_kind }}
                    </span>
                    <span v-if="row.slow" class="text-amber-300">慢请求</span>
                  </span>
                </span>
              </span>
              <span class="md:text-right"><span class="md:sr-only">开始偏移 </span>+{{ micros(offset) }}</span>
              <span aria-hidden="true" class="relative col-span-2 row-start-3 h-2 rounded bg-slate-800 md:col-span-1 md:row-start-auto">
                <span
                  class="absolute top-0 h-full min-w-0.5 rounded"
                  :class="failed ? 'bg-rose-400' : row.status_code == null ? 'bg-sky-400' : row.slow ? 'bg-amber-400' : 'bg-teal-400'"
                  :style="bar"
                />
              </span>
              <span class="text-right text-slate-200">
                <span v-if="row.duration_us == null">已用约 </span><span v-else class="md:sr-only">耗时 </span>{{ micros(elapsed) }}
              </span>
            </summary>
            <div class="space-y-1 px-4 pb-3 text-slate-300">
              <div class="flex flex-wrap gap-x-4">
                <span>{{ trafficLabels[row.traffic] }}</span>
                <span v-if="row.listener">{{ listenerLabels[row.listener] }}</span>
                <span v-if="row.client">{{ clientLabels[row.client] }}</span>
                <span>开始{{ archived ? '约' : '' }} {{ localTime(Math.floor(start / 1000)) }}</span>
                <span v-if="row.finished_at">完成 {{ localTime(row.finished_at) }}</span>
                <span v-if="row.duration_us != null">响应 {{ bytes(row.response_bytes) }}</span>
                <span v-if="row.ai_job_id">AI 任务 #{{ row.ai_job_id }}</span>
                <span v-if="row.sync_run_id">同步任务 #{{ row.sync_run_id }}</span>
              </div>
              <div v-if="row.stream === 'inbound' && row.duration_us != null" class="flex flex-wrap gap-x-4">
                <span>SQL 次数 {{ row.query_count ?? '—' }}</span>
                <span>SQL 累计 {{ micros(row.query_total_us) }}</span>
                <span>序列化 {{ micros(row.serialize_us) }}</span>
                <span>响应缓存 {{ row.response_cache ? cacheLabels[row.response_cache] : '—' }}</span>
                <span>快照缓存 {{ row.snapshot_cache ? cacheLabels[row.snapshot_cache] : '—' }}</span>
              </div>
              <div v-if="row.stream === 'outbound'" class="flex flex-wrap gap-x-4 break-all">
                <span>调用 ID <code>{{ row.event_id }}</code></span>
                <span v-if="byRequest && row.operation_id">操作 ID <code>{{ row.operation_id }}</code></span>
                <span v-if="!byRequest && row.request_id">父请求 ID <code>{{ row.request_id }}</code></span>
              </div>
            </div>
          </details>
        </div>
      </template>
      <p class="text-[11px]">
        仅展示当前进程保留的记录和已入库的慢请求、错误。留档起点按完成时间和耗时估算。
        <template v-if="trace.items.length">各行共用同一时间轴，外呼可能并行。点击行展开详情，手动刷新可更新快照。</template>
      </p>
    </template>
  </section>
</template>
