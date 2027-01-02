<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Download, ArrowLeft } from 'lucide-vue-next'
import type { VisitQuery, VisitResult } from '../../../api/monitor'
import MonitorVisits from './MonitorVisits.vue'
import VisitHistoryChart from './VisitHistoryChart.vue'
import { sections, groups, filters, label, pageSize, since, visitDate, visitTime, drill, exportVisits } from './visitDisplay'

const props = defineProps<{ result?: VisitResult; loading: boolean }>()
const query = defineModel<VisitQuery>({ required: true })
const ranges = { '5m': '近 5 分钟', '1h': '近 1 小时', '24h': '近 24 小时', '7d': '近 7 天' }
const previous = ref<VisitQuery[]>([])
const search = ref('')
watch(() => query.value.q, value => { search.value = value || '' })
const page = computed(() => props.result && 'items' in props.result.data ? props.result.data : undefined)
const offset = computed(() => Number(query.value.offset || 0))
const daily = computed(() => query.value.range === '30d' || query.value.range === '90d')
const path = computed(() => query.value.visit_key)
const inEvents = computed(() => query.value.section === 'events')
const end = computed(() => page.value?.as_of_ms ?? Date.now())
const targets = { game_id: '游戏编号', session_id: '场次编号', bvid: 'BV 号' }

function change(params: Partial<VisitQuery>) {
  query.value = { ...query.value, offset: undefined, as_of_ms: undefined, ...params }
}
function submitSearch() {
  const q = search.value.trim()
  const match = /^(游戏|场次)\s*#\s*([1-9]\d*)$/.exec(q)
  if (!match) return change({ q })
  search.value = ''
  change({ q: undefined, [match[1] === '游戏' ? 'game_id' : 'session_id']: match[2] })
}
function switchTo(section: VisitQuery['section'], reset = false) {
  previous.value = []
  search.value = ''
  const range = reset ? '24h' : daily.value ? '7d' : query.value.range
  query.value = section === 'rankings' ? { section, range, group: 'games' } : { section, range }
}
function explore(params: Partial<VisitQuery>) {
  previous.value = [...previous.value.slice(-9), query.value]
  const range = daily.value || params.visit_key ? '7d' : query.value.range
  query.value = { section: 'events', range, ...params }
}
function move(step: number) {
  const next = Math.max(0, offset.value + step * pageSize)
  change(next ? { offset: String(next), as_of_ms: String(end.value) } : {})
}
function download() {
  if (!page.value) return
  const blob = new Blob([exportVisits(page.value.items)], { type: 'application/json' })
  const link = document.createElement('a')
  link.href = URL.createObjectURL(blob)
  link.download = 'visits-' + query.value.section + '-' + Date.now() + '.json'
  link.click()
  window.setTimeout(() => URL.revokeObjectURL(link.href), 1000)
}
</script>

<template>
  <div class="visits space-y-3 tabular-nums">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <nav class="flex flex-wrap gap-1" aria-label="访问分析">
        <button v-for="(name, id) in sections" :key="id" :aria-pressed="query.section === id" class="rounded-lg px-3 py-2 font-medium"
          :class="query.section === id ? 'bg-teal-500/15 text-teal-200' : 'hover:text-white'" @click="switchTo(id)">{{ name }}</button>
      </nav>
      <div class="flex flex-wrap items-center gap-2">
        <button v-if="previous.length" class="link inline-flex items-center gap-1" @click="query = previous.pop()!"><ArrowLeft class="size-3.5" /> 返回上一级</button>
        <select v-if="query.section === 'rankings'" aria-label="排行对象" :value="query.group" @change="change({ group: ($event.target as HTMLSelectElement).value as VisitQuery['group'] })">
          <option v-for="(name, id) in groups" :key="id" :value="id">{{ name }}</option>
        </select>
        <select v-if="query.section !== 'history' && !path" aria-label="时间范围" :value="query.date ? 'day' : query.range" @change="change({ date: undefined, range: ($event.target as HTMLSelectElement).value as VisitQuery['range'] })">
          <option v-if="query.date" disabled value="day">指定日期</option>
          <option v-for="(name, id) in ranges" :key="id" :value="id">{{ name }}</option>
          <template v-if="query.section === 'rankings'"><option value="30d">近 30 天</option><option value="90d">近 90 天</option></template>
        </select>
        <button v-if="query.section !== 'history'" class="p-2 hover:text-white" @click="switchTo(query.section, true)">重置筛选</button>
      </div>
    </div>

    <form v-if="inEvents && !path" class="flex flex-wrap items-center gap-2" @submit.prevent="submitSearch">
      <input v-model="search" class="min-w-44 grow" type="search" aria-label="搜索访问" maxlength="128" placeholder="游戏名、场次标题、直播日期或 BV 号" @search="!search.trim() && query.q && submitSearch()" />
      <button class="rounded-lg bg-teal-500/15 px-3 py-2 text-teal-200">搜索</button>
      <input type="date" aria-label="访问日期" :value="query.date" :min="visitDate(Date.now() - 7 * 86400000)" :max="visitDate(Date.now())" @change="change({ date: ($event.target as HTMLInputElement).value })" />
      <select v-for="(filter, key) in filters" :key="key" :aria-label="filter.title" :value="query[key] || ''" @change="change({ [key]: ($event.target as HTMLSelectElement).value })">
        <option value="">全部{{ filter.title }}</option>
        <option v-for="(name, value) in filter.labels" :key="value" :value="value">{{ name }}</option>
      </select>
      <template v-for="(name, key) in targets" :key="key">
        <button v-if="query[key]" type="button" class="rounded bg-teal-500/15 p-2 text-teal-200" @click="change({ [key]: undefined })">{{ name }} {{ query[key] }} ×</button>
      </template>
    </form>
    <p v-if="path" class="rounded-lg bg-slate-950/50 p-3 text-teal-200">会话 {{ path.slice(0, 8) }} · 近 7 天内的操作，按时间从早到晚排列</p>
    <p v-else-if="inEvents">最新操作在前，明细保留 7 天。可搜索「游戏#123」或「场次#123」精确筛选。点击游戏、场次或 BV 查看相关历史，点击会话可查看完整路径。未采集的字段显示为「未知」或「—」。</p>
    <p v-else-if="query.section === 'rankings'">{{ query.group === 'games' ? '按游戏详情打开次数排序。' : '按回放跳转次数排序。' }}{{ query.group === 'sources' ? '仅含有 BV 号的记录。' : '' }}{{ daily ? '按自然日汇总，含今天，最近访问仅精确到日。点击查看近 7 天明细。' : '点击名称查看时段内的访问明细。' }}</p>
    <p v-else-if="query.section === 'paths'">按最近操作排序，点击会话查看路径。仅含已上报随机会话编号的记录，30 分钟无上报后轮换。会话数无法代表独立人数。</p>

    <div v-if="page || offset" class="flex flex-wrap items-center gap-3">
      <span>第 {{ offset / pageSize + 1 }} 页 · 本页 {{ page?.items.length ?? 0 }} 条</span>
      <button v-if="offset" class="link" @click="change({})">回到最新</button>
      <button class="link" :disabled="!offset || loading" @click="move(-1)">上一页</button>
      <button class="link" :disabled="!page?.has_more || loading" @click="move(1)">下一页</button>
      <button class="link ml-auto inline-flex items-center gap-1" :disabled="!page?.items.length" @click="download"><Download class="size-3.5" /> 导出本页脱敏 JSON</button>
    </div>
    <MonitorVisits v-if="result?.section === 'overview'" :data="result.data" @explore="explore" />
    <VisitHistoryChart v-else-if="result?.section === 'history'" :data="result.data" @date="date => explore({ date })" />
    <div v-else-if="!result && loading" class="py-12 text-center">正在读取…</div>
    <div v-else-if="page && !page.items.length" class="rounded-xl border border-dashed border-slate-700 py-12 text-center">暂无符合条件的记录</div>
    <div v-else-if="result" :key="offset" class="max-h-[60vh] overflow-auto rounded-xl border border-slate-800">
      <table v-if="result.section === 'events'">
        <thead><tr><th>时间</th><th>行为 / 入口</th><th>游戏 / 直播场次</th><th>版本与跳转位置</th><th>设备 / 会话</th></tr></thead>
        <tbody>
          <tr v-for="(row, i) in result.data.items" :key="i">
            <td><div>{{ visitTime(row.occurred_ms) }}</div><span v-if="!query.date">{{ since(row.occurred_ms, Date.now()) }}</span></td>
            <td><div class="text-slate-100">{{ label('event_kind', row.event_kind) }}</div>{{ label('entry', row.entry) }}</td>
            <td class="min-w-52 max-w-sm whitespace-normal!">
              <button v-if="row.game_id" class="link block" @click="explore({ game_id: String(row.game_id) })">{{ row.name || '游戏' }} #{{ row.game_id }}</button>
              <button v-if="row.session_id" class="block text-slate-200 hover:underline" @click="explore({ session_id: String(row.session_id) })">{{ row.stream_date }} {{ row.title || '场次' }} #{{ row.session_id }}</button>
              <span v-if="!row.game_id && !row.session_id">—</span>
            </td>
            <td v-if="row.variant">
              <div class="text-slate-200">{{ label('variant', row.variant) }} · {{ label('action', row.action) }} {{ row.owner_name }}</div>
              <button v-if="row.bvid" class="link" @click="explore({ bvid: row.bvid })">{{ row.bvid }}</button>
              <span v-if="row.part"> · P{{ row.part }}</span><span v-if="row.start_sec != null"> · {{ row.start_sec }} 秒</span>
            </td>
            <td v-else>—</td>
            <td><div>{{ label('device', row.device) }}</div><button v-if="row.visit_key && !path" class="link font-mono" @click="explore({ visit_key: row.visit_key })">{{ row.visit_key.slice(0, 8) }} →</button><span v-else-if="!path">未知</span></td>
          </tr>
        </tbody>
      </table>
      <table v-else-if="result.section === 'rankings'">
        <thead><tr><th>排名</th><th>{{ groups[query.group || 'games'] }}</th><th>次数</th><th v-if="query.group !== 'games'">官方 / 无弹幕 / 有弹幕</th><th>最近访问</th></tr></thead>
        <tbody>
          <tr v-for="(row, i) in result.data.items" :key="i">
            <td>{{ offset + i + 1 }}</td>
            <td class="min-w-52 max-w-md whitespace-normal!"><button class="link" @click="explore(drill(row))">{{ row.name || '已删除' }} · {{ row.bvid || '#' + (row.game_id || row.session_id) }}</button><div>{{ row.stream_date }} {{ row.owner_name }}</div></td>
            <td class="text-slate-100">{{ row.count }}</td><td v-if="query.group !== 'games'">{{ row.official }} / {{ row.clean }} / {{ row.danmaku }}</td>
            <td>{{ daily ? visitDate(row.last_ms) : visitTime(row.last_ms) }}<div v-if="!daily">{{ since(row.last_ms, Date.now()) }}</div></td>
          </tr>
        </tbody>
      </table>
      <table v-else-if="result.section === 'paths'">
        <thead><tr><th>匿名会话</th><th>首次操作</th><th>最近操作</th><th>页面</th><th>详情</th><th>不同游戏</th><th>回放跳转</th></tr></thead>
        <tbody>
          <tr v-for="row in result.data.items" :key="row.visit_key">
            <td><button class="link font-mono" @click="explore({ visit_key: row.visit_key })">{{ row.visit_key.slice(0, 8) }} →</button></td>
            <td>{{ visitTime(row.first_ms) }}</td><td>{{ visitTime(row.last_ms) }}</td>
            <td>{{ row.page_views }}</td><td>{{ row.game_opens }}</td><td>{{ row.games }}</td><td>{{ row.replay_opens }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>

<style scoped>
.visits button { cursor: pointer; text-align: left }
.visits button:disabled { cursor: default; opacity: .45 }
.link { color: var(--color-teal-300) }
.link:enabled:hover { text-decoration: underline }
select, input { background: var(--color-slate-950); color: var(--color-slate-200); color-scheme: dark; padding: .5rem; border: 1px solid var(--color-slate-700); border-radius: .5rem }
select { cursor: pointer }
table { width: 100%; text-align: left; white-space: nowrap }
thead { position: sticky; top: 0; background: var(--color-slate-800); color: var(--color-slate-300) }
th, td { padding: .65rem .8rem; line-height: 1.7 }
tbody tr { border-top: 1px solid var(--color-slate-800) }
tbody tr:hover { background: var(--color-slate-800) }
</style>
