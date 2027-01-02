<script setup lang="ts">
import { computed, ref } from 'vue'
import type { VisitCounts, VisitHistory } from '../../../api/monitor'
import { visitDate } from './visitDisplay'
import MonitorTrend from './MonitorTrend.vue'

const props = defineProps<{ data: VisitHistory }>()
const emit = defineEmits<{ date: [date: string] }>()
const labels = { page_views: '页面浏览', game_opens: '游戏详情打开', replay_opens: '回放跳转', version_selects: '主动选版' }
const metric = ref<keyof typeof labels>('game_opens')
const points = computed(() => props.data.trend.map(row => ({ start_unix: row.start_unix, value: row[metric.value] })))
const days = computed(() => props.data.trend.slice().reverse())
function delta(now: VisitCounts, before: VisitCounts, key: keyof typeof labels, required: number) {
  if (days.value.length < required) return '积累中'
  const diff = now[key] - before[key]
  return (diff > 0 ? '+' : '') + diff + (before[key] ? ' (' + (100 * diff / before[key]).toFixed(1) + '%)' : '')
}
</script>
<template>
  <div class="space-y-4">
    <p class="leading-5">按 UTC+8 自然日统计，保留近 90 天。今日尚未结束，周对比使用截至昨天的 7 天和此前 7 天。首日及升级前数据可能不完整，页面浏览从新版上线后开始采集。</p>
    <div class="overflow-auto rounded-xl border border-slate-800">
      <table class="w-full whitespace-nowrap text-right [&_th]:p-3 [&_td]:p-3">
        <thead class="bg-slate-800 text-slate-200"><tr><th class="text-left">指标</th><th>今日</th><th>昨日</th><th>日变化</th><th>近 7 天</th><th>此前 7 天</th><th>周变化</th></tr></thead>
        <tbody class="divide-y divide-slate-800">
          <tr v-for="(name, key) in labels" :key="key">
            <td class="text-left text-slate-200">{{ name }}</td><td>{{ data.today[key] }}</td><td>{{ days.length >= 2 ? data.yesterday[key] : '—' }}</td>
            <td class="text-teal-300">{{ delta(data.today, data.yesterday, key, 2) }}</td>
            <td>{{ days.length >= 8 ? data.week[key] : '—' }}</td><td>{{ days.length >= 15 ? data.previous_week[key] : '—' }}</td>
            <td class="text-teal-300">{{ delta(data.week, data.previous_week, key, 15) }}</td>
          </tr>
        </tbody>
      </table>
    </div>
    <MonitorTrend title="近 90 天趋势" :points="points" :period-sec="86400">
      <button v-for="(name, key) in labels" :key="key" @click="metric = key" :aria-pressed="metric === key" class="cursor-pointer rounded-lg px-2 py-1.5" :class="metric === key ? 'bg-teal-500/15 text-teal-200' : 'hover:text-white'">{{ name }}</button>
    </MonitorTrend>
    <div v-if="days.length" class="max-h-72 overflow-auto rounded-xl border border-slate-800">
      <table class="w-full whitespace-nowrap text-right [&_th]:p-3 [&_td]:px-3 [&_td]:py-2">
        <thead class="sticky top-0 bg-slate-800 text-slate-200"><tr><th class="text-left">日期</th><th v-for="name in labels" :key="name">{{ name }}</th><th>官方 / 无弹幕 / 有弹幕</th></tr></thead>
        <tbody class="divide-y divide-slate-800">
          <tr v-for="(day, i) in days" :key="day.start_unix">
            <td class="text-left"><button :disabled="i > 7" class="enabled:cursor-pointer enabled:text-teal-300 enabled:hover:underline" @click="emit('date', visitDate(day.start_unix * 1000))">{{ visitDate(day.start_unix * 1000) }}</button></td>
            <td v-for="(_, key) in labels" :key="key">{{ day[key] }}</td><td>{{ day.official }} / {{ day.clean }} / {{ day.danmaku }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>
