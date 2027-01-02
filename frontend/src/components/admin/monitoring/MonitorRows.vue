<script setup lang="ts">
import { ref } from 'vue'
import { ChevronRight } from 'lucide-vue-next'
import type { MonitorStream, TraceTarget } from '../../../api/monitor'
import {
  bytes, cacheLabels, clientLabels, deviceLabels, duration, listenerLabels, localTime, micros,
  trafficLabels, type MonitorRow,
} from './records'

defineProps<{ rows: MonitorRow[]; active: boolean; archived: boolean; updatedAt?: number }>()
const emit = defineEmits<{
  lookup: [stream: MonitorStream, keyword: string]
  trace: [target: TraceTarget, trigger: EventTarget | null]
}>()
const expanded = ref('')

function showTrace(row: MonitorRow, trigger: EventTarget | null) {
  if (row.request_id) emit('trace', { request_id: row.request_id }, trigger)
  else if (row.operation_id) emit('trace', { operation_id: row.operation_id }, trigger)
}

const purposes = { init: '初始化', prefetch: '预取', poll: '轮询' }
const routeNames: Record<string, string> = {
  'site/info': '站点信息', 'identity/me': '身份状态', 'feedback/mine': '我的反馈',
  games: '游戏列表', 'games/:id': '游戏详情', 'games/search': '搜索游戏',
  'games/random-deck': '随机片库', 'games/random-clip': '随机切片',
  sessions: '回放列表', 'sessions/:id': '直播场次', 'sessions/lookup': '按 BV 查询场次',
  'sessions/tagged-index': '已标记场次', 'sessions/:id/ai-drafts': 'AI 草稿',
  videos: '录像列表', 'videos/:bvid': '录像详情', 'videos/:bvid/timeline-shots': '时间轴预览',
  segments: '切片标记', 'collab/tasks': '协作广场', 'sync/status': '同步状态',
  'telemetry/visits': '访问上报', 'telemetry/ui-preference': '界面偏好',
  'annual-report': '年度报告', guestbook: '留言板', 'contributors/leaderboard': '贡献排行',
}
function businessName(row: MonitorRow) {
  return routeNames[row.operation.replace('/api/v1/', '')]
}

function statusColor(row: MonitorRow) {
  if (row.status_code === undefined) return 'text-sky-300'
  if (row.status_code === null || row.status_code >= 500) return 'text-rose-300'
  if (row.status_code >= 400 || row.error_kind) return 'text-amber-300'
  return 'text-emerald-300'
}

function source(row: MonitorRow) {
  return row.provider || (row.client && clientLabels[row.client]) || '未知'
}
</script>

<template>
  <div class="max-h-[64vh] overflow-auto rounded-xl border border-slate-800">
    <table class="w-full text-left whitespace-nowrap tabular-nums">
      <thead class="sticky top-0 z-10 bg-slate-800 text-slate-300">
        <tr>
          <th class="p-3">{{ active ? '开始时间' : '完成时间' }}</th>
          <th class="pr-4">方法 · 路由模板或操作</th>
          <th class="pr-4">流量 · 来源</th>
          <th class="pr-4">状态</th>
          <th class="pr-4 text-right">{{ active ? '已用时约' : '耗时' }}</th>
          <th v-if="!active" class="pr-4 text-right">响应大小</th>
          <th v-if="!active" class="pr-4">响应缓存</th>
          <th class="pr-4">诊断</th>
        </tr>
      </thead>
      <tbody class="divide-y divide-slate-800">
        <template v-for="row in rows" :key="row.event_id">
          <tr
            class="cursor-pointer hover:bg-slate-800/60"
            :class="expanded === row.event_id ? 'bg-teal-500/10' : ''"
            @click="expanded = expanded === row.event_id ? '' : row.event_id"
          >
            <td class="px-3 py-2.5">
              <button
                class="flex items-center gap-1.5 cursor-pointer text-slate-300"
                :aria-expanded="expanded === row.event_id"
                :aria-label="'查看详情 ' + row.method + ' ' + row.operation"
              >
                <ChevronRight class="size-3.5" :class="{ 'rotate-90': expanded === row.event_id }" />
                {{ localTime(row.finished_at ?? row.started_at) }}
              </button>
            </td>
            <td class="pr-4 font-mono text-slate-200">
              <div v-if="businessName(row) || row.target_name || row.purpose" class="mb-1 max-w-md truncate font-sans" :title="row.target_name">
                <span v-if="row.purpose" class="mr-2 rounded bg-sky-400/10 px-1.5 py-0.5 text-sky-300">{{ purposes[row.purpose] }}</span>
                {{ businessName(row) }} <span class="text-teal-200">{{ row.target_name }}</span>
              </div>
              <span class="mr-1.5 text-teal-300">{{ row.method }}</span>{{ row.operation }}
              <span v-if="row.session_id" class="text-slate-400"> · 场次 #{{ row.session_id }}</span>
              <span v-if="row.game_id" class="text-slate-400"> · 游戏 #{{ row.game_id }}</span>
              <span v-if="row.bvid" class="text-slate-400"> · {{ row.bvid }}</span>
              <span v-if="row.attempt && row.attempt > 1" class="text-amber-300"> · 第 {{ row.attempt }} 次</span>
            </td>
            <td class="pr-4">{{ trafficLabels[row.traffic] }} · {{ source(row) }}</td>
            <td class="pr-4" :class="statusColor(row)">
              {{ active ? '处理中' : row.status_code ?? '无响应' }} {{ row.error_kind }}
            </td>
            <td class="pr-4 text-right" :class="row.slow ? 'text-amber-300' : 'text-slate-200'">
              {{ active && row.started_at && updatedAt
                ? duration(Math.max(0, updatedAt - Date.parse(row.started_at))) : micros(row.duration_us) }}
            </td>
            <td v-if="!active" class="pr-4 text-right">{{ bytes(row.response_bytes) }}</td>
            <td v-if="!active" class="pr-4" :class="{ 'text-emerald-300': row.response_cache === 'hit' }">
              {{ row.response_cache ? cacheLabels[row.response_cache] : '—' }}
            </td>
            <td class="pr-4">
              <button
                v-if="row.request_id || row.operation_id"
                class="cursor-pointer py-1 text-teal-300 hover:underline"
                @click.stop="showTrace(row, $event.currentTarget)"
              >{{ row.request_id ? '查看链路' : '查看操作' }}</button>
              <span v-else>—</span>
            </td>
          </tr>
          <tr v-if="expanded === row.event_id">
            <td :colspan="active ? 6 : 8" class="p-0 bg-slate-950/50">
              <div class="sticky left-0 max-w-[85vw] whitespace-normal px-4 py-3 leading-6">
                <div class="flex flex-wrap gap-x-5">
                  <span v-if="row.started_at">开始 {{ localTime(row.started_at) }}</span>
                  <span v-if="row.finished_at">完成 {{ localTime(row.finished_at) }}</span>
                  <span v-if="row.listener">{{ listenerLabels[row.listener] }}</span>
                  <span v-if="row.device">{{ deviceLabels[row.device] }}</span>
                  <span v-if="row.client_tag">临时标签 {{ row.client_tag }}</span>
                  <span v-if="row.slow" class="text-amber-300">慢请求</span>
                </div>
                <div class="flex flex-wrap gap-x-5 text-slate-300">
                  <span v-if="row.page">第 {{ row.page }} 页</span>
                  <span v-if="row.page_size">每页 {{ row.page_size }} 条</span>
                  <span v-if="row.batch_size != null">批量 {{ row.batch_size }} 条</span>
                  <span v-if="row.ai_job_id">AI 任务 #{{ row.ai_job_id }}</span>
                  <span v-if="row.sync_run_id">同步任务 #{{ row.sync_run_id }}</span>
                  <span v-if="row.attempt">第 {{ row.attempt }} 次尝试</span>
                </div>
                <div v-if="row.stream === 'inbound' && !active" class="flex flex-wrap gap-x-5">
                  <span>快照缓存 {{ row.snapshot_cache ? cacheLabels[row.snapshot_cache] : '—' }}</span>
                  <span>SQL 次数 {{ row.query_count ?? '—' }}</span>
                  <span>SQL 累计 {{ micros(row.query_total_us) }}</span>
                  <span>序列化 {{ micros(row.serialize_us) }}</span>
                </div>
                <div v-if="row.request_id" class="break-all">
                  请求 ID <code class="text-slate-300">{{ row.request_id }}</code>
                  <button
                    v-if="!archived"
                    class="ml-3 cursor-pointer text-teal-300 hover:underline"
                    @click="$emit('lookup', row.stream === 'inbound' ? 'outbound' : 'inbound', row.request_id)"
                  >{{ row.stream === 'inbound' ? '查关联外呼' : '查父请求' }}</button>
                </div>
                <div v-if="row.stream === 'outbound'" class="break-all">
                  调用 ID <code class="text-slate-300">{{ row.event_id }}</code>
                </div>
                <div v-if="row.operation_id" class="break-all">
                  操作 ID <code class="text-slate-300">{{ row.operation_id }}</code>
                  <button
                    class="ml-3 cursor-pointer text-teal-300 hover:underline"
                    @click="emit('trace', { operation_id: row.operation_id }, $event.currentTarget)"
                  >查看各次尝试</button>
                </div>
              </div>
            </td>
          </tr>
        </template>
      </tbody>
    </table>
  </div>
</template>
