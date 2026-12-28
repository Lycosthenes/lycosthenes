<script setup lang="ts">
import { computed, ref } from 'vue'
import { ArrowUpRight } from 'lucide-vue-next'
import type { MonitorOverview, MonitorStats, MonitorStream } from '../../../api/monitor'
import { bytes, duration } from './records'
import MonitorTrend from './MonitorTrend.vue'

const props = defineProps<{ data: MonitorOverview; stream: MonitorStream }>()
defineEmits<{
  lookup: [stream: MonitorStream, operation: string, method: string, provider: string]
  exceptions: [stream: MonitorStream, operation: string, method: string, provider: string]
}>()

function percent(rate: number | null) {
  return rate == null ? '—' : `${(rate * 100).toFixed(1)}%`
}

function qps(value: number | null) {
  if (value == null) return '—'
  return value > 0 && value < 0.01 ? '<0.01' : value.toFixed(2)
}

function size(stats: MonitorStats) {
  return stats.measured_sizes ? bytes(stats.response_bytes) : '—'
}

const cards = computed(() => {
  const { current_qps, in_flight, summary: s } = props.data
  return [
    ['当前 QPS', qps(current_qps), props.stream === 'inbound' ? `当前进程 · 近 10 秒 · 在途 ${in_flight} 条` : '当前进程 · 最近 10 秒'],
    [props.stream === 'inbound' ? '请求总数' : '调用总数', s.count.toLocaleString(), `区间平均 QPS ${qps(s.qps)}`],
    ['服务失败率', percent(s.failure_rate), `失败 ${s.failures} 次`],
    ['慢请求', s.slow, '耗时 ≥ 1 秒'],
    ['平均耗时', duration(s.mean_ms), `最长 ${duration(s.max_ms)}`],
    ['P95 估算', duration(s.p95_ms), `P99 估算 ${duration(s.p99_ms)}`],
    ['响应体积', size(s), `已测量 ${s.measured_sizes} 次`],
    props.stream === 'inbound'
      ? ['响应缓存命中率', percent(s.cache_hit_rate), `快照命中率 ${percent(s.snapshot_hit_rate)}`]
      : ['重试次数', s.retries, '每次尝试独立计数'],
  ]
})

const metrics = { count: '数量', failures: '失败', slow: '慢请求', p95_ms: 'P95 估算' }
const metric = ref<keyof typeof metrics>('count')
const points = computed(() => props.data.summary.count
  ? props.data.trend.map(bucket => ({ start_unix: bucket.start_unix, value: bucket[metric.value] }))
  : [])

const rankings = {
  count: '数量', failure_rate: '失败率', slow: '慢请求', mean_ms: '平均耗时',
  p95_ms: 'P95 估算', max_ms: '最长耗时', response_bytes: '响应体积',
}
const sort = ref<keyof typeof rankings>('count')
const ranked = computed(() => {
  const key = sort.value
  return props.data.routes.slice().sort((a, b) => (b[key] ?? -1) - (a[key] ?? -1))
})
</script>

<template>
  <div class="space-y-4 tabular-nums">
    <div class="grid grid-cols-2 gap-2 md:grid-cols-4">
      <div v-for="[name, value, note] in cards" :key="name" class="rounded-xl border border-slate-800 bg-slate-950/50 px-3 py-2.5">
        <div>{{ name }}</div>
        <div class="my-1 text-lg font-semibold text-slate-100">{{ value }}</div>
        <div class="text-[11px]">{{ note }}</div>
      </div>
    </div>
    <div class="flex flex-wrap gap-x-5 gap-y-1">
      <span class="text-slate-200">状态分布</span>
      <span v-if="data.summary.status_1xx">1xx · {{ data.summary.status_1xx }}</span>
      <span class="text-emerald-300">2xx · {{ data.summary.status_2xx }}</span>
      <span>3xx · {{ data.summary.status_3xx }}</span>
      <span class="text-amber-300">4xx · {{ data.summary.status_4xx }}</span>
      <span class="text-rose-300">5xx · {{ data.summary.status_5xx }}</span>
      <span>无响应 · {{ data.summary.no_response }}</span>
    </div>

    <MonitorTrend title="流量趋势" :points="points" :period-sec="data.period_sec" :format="metric === 'p95_ms' ? duration : undefined">
      <button
        v-for="(name, key) in metrics" :key="key" @click="metric = key" :aria-pressed="metric === key"
        class="cursor-pointer rounded-lg px-2 py-1.5"
        :class="metric === key ? 'bg-teal-500/15 text-teal-200' : 'hover:text-white'"
      >{{ name }}</button>
    </MonitorTrend>

    <section>
      <div class="mb-2 flex items-center justify-between gap-2">
        <h4 class="font-semibold text-slate-200">接口排行 · 点击操作查看实时记录</h4>
        <select v-model="sort" aria-label="排行指标" class="rounded-lg border border-slate-700 bg-slate-950 px-2 py-1.5">
          <option v-for="(name, key) in rankings" :key="key" :value="key">{{ name }} ↓</option>
        </select>
      </div>
      <div v-if="ranked.length" class="max-h-96 overflow-auto rounded-xl border border-slate-800">
        <table class="w-full text-right whitespace-nowrap">
          <thead class="sticky top-0 bg-slate-800 text-slate-300">
            <tr>
              <th class="p-3 text-left">方法 · 路由模板或操作</th>
              <th v-for="(name, key) in rankings" :key="key" class="pr-4" :class="{ 'text-teal-300': sort === key }">{{ name }}</th>
              <th class="pr-4">历史记录</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-slate-800">
            <tr v-for="row in ranked" :key="[row.provider, row.method, row.operation].join(':')">
              <td class="p-3 text-left">
                <button
                  class="flex items-center gap-1.5 font-mono text-teal-300 hover:underline cursor-pointer"
                  @click="$emit('lookup', stream, row.operation, row.method, row.provider)"
                >
                  {{ row.provider }} {{ row.method }} {{ row.operation }} <ArrowUpRight class="size-3.5" />
                </button>
              </td>
              <td class="pr-4 text-slate-200">{{ row.count }}</td>
              <td class="pr-4">{{ percent(row.failure_rate) }}</td>
              <td class="pr-4">{{ row.slow }}</td>
              <td class="pr-4">{{ duration(row.mean_ms) }}</td>
              <td class="pr-4">{{ duration(row.p95_ms) }}</td>
              <td class="pr-4">{{ duration(row.max_ms) }}</td>
              <td class="pr-4">{{ size(row) }}</td>
              <td class="pr-4">
                <button
                  class="cursor-pointer text-teal-300 hover:underline"
                  :aria-label="'查看慢请求与错误 ' + row.method + ' ' + row.operation"
                  @click="$emit('exceptions', stream, row.operation, row.method, row.provider)"
                >查慢请求与错误</button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-else class="py-4 text-center">该时段暂无接口记录</div>
    </section>
    <p class="leading-5">
      汇总与排行按时间段合并各进程已入库的样本，当前时段尚未结束，最近记录可能稍有延迟。P95 和 P99 根据直方图估算。
      服务失败包括 5xx、超时、传输及上游业务错误，普通 4xx 单独统计。「—」表示未采集或无有效样本。
    </p>
  </div>
</template>
