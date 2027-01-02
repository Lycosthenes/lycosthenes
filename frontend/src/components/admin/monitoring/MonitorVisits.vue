<script setup lang="ts">
import { computed, ref } from 'vue'
import type { MonitorVisits, VisitCounts, VisitQuery } from '../../../api/monitor'
import { label, since, visitTime, type VisitFilter } from './visitDisplay'
import MonitorTrend from './MonitorTrend.vue'

const props = defineProps<{ data: MonitorVisits }>()
const emit = defineEmits<{ explore: [params: Partial<VisitQuery>] }>()
const audience = computed(() => props.data.audience)
const dimensions = [
  { title: '访问入口', field: 'entry', key: 'entries' },
  { title: '设备分布', field: 'device', key: 'devices' },
  { title: '跳转方式', field: 'action', key: 'actions' },
] as const
function showBreakdown(field: VisitFilter, value: string) {
  if (value) emit('explore', { [field]: value })
}
const actions = {
  page_views: '页面浏览',
  game_opens: '游戏详情打开',
  replay_opens: '回放跳转',
  version_selects: '其中主动选版',
}
const versions = {
  official: { label: '官方原流', color: 'bg-teal-400' },
  clean: { label: '无弹幕', color: 'bg-sky-400' },
  danmaku: { label: '有弹幕', color: 'bg-violet-400' },
}
const metrics = {
  ...actions, official: versions.official.label, clean: versions.clean.label, danmaku: versions.danmaku.label,
}
const selection = ref<keyof VisitCounts>()
const metric = computed(() => selection.value ?? (props.data.summary.replay_opens ? 'replay_opens' : props.data.summary.game_opens ? 'game_opens' : 'page_views'))
const points = computed(() => props.data.trend.map(bucket => ({ start_unix: bucket.start_unix, value: bucket[metric.value] })))

function topTen<T extends { count: number }>(items: T[]) {
  return items.slice().sort((a, b) => b.count - a.count).slice(0, 10)
}
const games = computed(() => topTen(props.data.games))
const sessions = computed(() => topTen(props.data.sessions))

function percent(count: number) {
  const total = props.data.summary.replay_opens
  return total && count != null ? (count * 100 / total).toFixed(1) + '%' : '—'
}
</script>

<template>
  <div class="space-y-4 tabular-nums">
    <div class="grid grid-cols-2 gap-2 sm:grid-cols-4">
      <div v-for="(title, key) in actions" :key="key" class="rounded-xl border border-slate-800 bg-slate-950/50 px-2.5 py-2.5">
        <div>{{ title }}</div>
        <div class="mt-1 text-lg font-semibold text-slate-100">{{ data.summary[key]?.toLocaleString() ?? '—' }}</div>
      </div>
    </div>
    <section v-if="audience" class="space-y-3 rounded-xl border border-slate-800 p-3">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <h4 class="font-semibold text-slate-100">匿名会话</h4>
        <button v-if="audience.last_ms" class="cursor-pointer text-teal-300 hover:underline" @click="emit('explore', {})">
          最近访问 {{ since(audience.last_ms, Date.parse(data.as_of)) }} · {{ visitTime(audience.last_ms) }} →
        </button>
      </div>
      <dl class="grid grid-cols-2 gap-3 sm:grid-cols-4 lg:grid-cols-7 [&_dd]:mt-1 [&_dd]:text-base [&_dd]:text-slate-100">
        <div><dt>近 30 分钟活跃</dt><dd>{{ audience.active }}</dd></div>
        <div><dt>今日会话</dt><dd>{{ audience.today }}</dd></div>
        <div><dt>所选时段会话</dt><dd>{{ audience.visits }}</dd></div>
        <div><dt>连续操作会话</dt><dd>{{ audience.multiple }}</dd></div>
        <div><dt>会话平均游戏数</dt><dd>{{ audience.visits ? (audience.opened_pairs / audience.visits).toFixed(2) : '—' }}</dd></div>
        <div><dt>重复打开组合</dt><dd>{{ audience.repeated_pairs }}</dd></div>
        <div><dt>详情至跳转</dt><dd><span class="text-teal-300">{{ audience.opened_pairs ? (100 * audience.converted_pairs / audience.opened_pairs).toFixed(1) + '%' : '—' }}</span></dd></div>
      </dl>
      <p class="leading-5">同一标签页 30 分钟无上报后更换会话，连续操作指有两条及以上记录。游戏按「会话 × 游戏」去重，重复打开指同一组合打开多次。所选时段内先打开详情、随后从该游戏详情跳转的组合占 {{ audience.converted_pairs }} / {{ audience.opened_pairs }}。<span v-if="audience.unlinked" class="text-amber-200">另有 {{ audience.unlinked }} 条记录缺少会话，仅计入行为统计。</span></p>
    </section>
    <p class="leading-5">
      主动选版指点击具体版本后跳转，已计入回放跳转。版本占比以全部回放跳转为分母。
    </p>

    <div v-if="!data.summary.page_views && !data.summary.game_opens && !data.summary.replay_opens" class="rounded-xl border border-dashed border-slate-700 py-12 text-center">
      该时段暂无访问行为
    </div>
    <template v-else>
      <section v-if="data.summary.replay_opens" class="space-y-2">
        <div class="flex flex-wrap items-center gap-x-5 gap-y-1">
          <h4 class="font-semibold text-slate-200">版本分布</h4>
          <span v-for="(version, key) in versions" :key="key" class="inline-flex items-center gap-1.5">
            <span class="size-2 rounded-full" :class="version.color" />
            {{ version.label }} {{ data.summary[key] ?? '—' }} 次 · {{ percent(data.summary[key]) }}
          </span>
        </div>
        <div class="flex h-2 overflow-hidden rounded-full bg-slate-800" aria-hidden="true">
          <div
            v-for="(version, key) in versions" :key="key" :class="version.color"
            :style="{ width: (100 * data.summary[key] / data.summary.replay_opens) + '%' }"
          />
        </div>
      </section>

      <MonitorTrend title="访问趋势" :points="points" :period-sec="data.period_sec">
        <button
          v-for="(name, key) in metrics" :key="key" @click="selection = key" :aria-pressed="metric === key"
          class="cursor-pointer rounded-lg px-2 py-1.5"
          :class="metric === key ? 'bg-teal-500/15 text-teal-200' : 'hover:text-white'"
        >{{ name }}</button>
      </MonitorTrend>

      <div v-if="audience" class="grid gap-3 lg:grid-cols-3">
        <section v-for="dim in dimensions" :key="dim.key" class="space-y-2 rounded-xl border border-slate-800 p-3">
          <div class="flex justify-between"><h4 class="font-semibold text-slate-200">{{ dim.title }}</h4><span>{{ dim.field === 'action' ? '跳转' : '页面 / 详情 / 跳转' }}</span></div>
          <button v-for="row in audience[dim.key]" :key="row.value" :disabled="!row.value" class="flex w-full justify-between py-1 enabled:cursor-pointer enabled:hover:text-white" @click="showBreakdown(dim.field, row.value)">
            <span>{{ label(dim.field, row.value) }}</span>
            <span><template v-if="dim.field !== 'action'">{{ row.page_views }} / {{ row.game_opens }} / </template><span class="text-teal-300">{{ row.replay_opens }}</span></span>
          </button>
          <div v-if="!audience[dim.key].length" class="py-3 text-center">暂无记录</div>
        </section>
      </div>
      <div class="grid gap-4 lg:grid-cols-3">
        <section class="min-w-0">
          <h4 class="mb-2 font-semibold text-slate-200">游戏详情打开次数 · 前 10 名</h4>
          <ol v-if="games.length" class="divide-y divide-slate-800 rounded-xl border border-slate-800">
            <li v-for="(game, i) in games" :key="game.game_id" class="flex items-center gap-2.5 px-3 py-3">
              <span class="w-4 shrink-0">{{ i + 1 }}</span>
              <button class="grow cursor-pointer break-all text-left text-slate-200 hover:text-teal-300" @click="emit('explore', { game_id: String(game.game_id), event_kind: 'game_open' })">{{ game.name || '游戏 #' + game.game_id }}</button>
              <span class="shrink-0 text-teal-300">{{ game.count }} 次</span>
            </li>
          </ol>
          <div v-else class="rounded-xl border border-dashed border-slate-700 py-8 text-center">暂无游戏详情访问</div>
        </section>

        <section class="min-w-0 lg:col-span-2">
          <h4 class="mb-2 font-semibold text-slate-200">场次回放跳转次数 · 前 10 名</h4>
          <div v-if="sessions.length" class="overflow-x-auto rounded-xl border border-slate-800">
            <table class="w-full text-right whitespace-nowrap">
              <thead class="bg-slate-800 text-slate-300">
                <tr>
                  <th class="p-3 text-left">场次</th>
                  <th class="pr-4">跳转</th>
                  <th v-for="version in versions" :key="version.label" class="pr-4">{{ version.label }}</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-slate-800">
                <tr v-for="(session, i) in sessions" :key="session.session_id">
                  <td class="min-w-48 whitespace-normal p-3 text-left">
                    <div class="flex gap-2">
                      <span class="w-4 shrink-0">{{ i + 1 }}</span>
                      <div class="break-all">
                        <button class="cursor-pointer text-left text-slate-200 hover:text-teal-300" @click="emit('explore', { session_id: String(session.session_id) })">{{ session.title || '场次 #' + session.session_id }}</button>
                        <div v-if="session.stream_date" class="mt-1 text-[11px]">{{ session.stream_date }}</div>
                      </div>
                    </div>
                  </td>
                  <td class="pr-4 text-teal-300">{{ session.count }}</td>
                  <td v-for="(version, key) in versions" :key="key" class="pr-4">{{ session[key] ?? '—' }}</td>
                </tr>
              </tbody>
            </table>
          </div>
          <div v-else class="rounded-xl border border-dashed border-slate-700 py-8 text-center">暂无回放跳转</div>
        </section>
      </div>
    </template>
  </div>
</template>
