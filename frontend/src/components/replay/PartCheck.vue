<script setup lang="ts">
import { reportReplay } from '../../api/visit'
import type { StreamSession } from '../../api/sessions'
import type { ReplayFilters, ReplayJump } from '../../api/replay'
import { computed, ref, watch } from 'vue'
import { ChevronLeft, ChevronRight, ArrowUpRight, Info, ScanLine } from 'lucide-vue-next'
import { buildBiliVideoLink, getBiliLinkTarget } from '../../utils/biliLink'
import { versions, types, picks, eventLabel, pageLabel, lengthText } from './coverage'
const { s, issue, variant, seconds } = defineProps<ReplayFilters & { s: StreamSession }>()
const pos = ref(0)
const r = computed(() => s.report!)
const items = computed(() => picks(r.value, issue, variant, seconds))
const item = computed(() => items.value[pos.value] || items.value[0])
const stamp = (t: number) =>
  [Math.floor(Math.abs(t) / 3600), Math.floor((Math.abs(t) % 3600) / 60), Math.abs(t) % 60]
    .map((x) => String(x).padStart(2, '0'))
    .join(':')
const clock = (t: number) => (t < 0 ? '−' : '') + stamp(t)
const notOffered = computed(() =>
  r.value.missing
    ?.filter((k) => k === 'clean' || k === 'danmaku')
    .map((k) => types[k])
    .join('、'),
)
const low = computed(() => s.completeness_status === 'duration_mismatch' && !items.value.length)
const text = computed(() => {
  if (r.value.waiting) return (s.completeness_detail || '正在更新') + '，待录播稳定后再比较各版覆盖。'
  if (!r.value.valid) return '分 P 时间信息不完整，暂时无法比较。'
  if (s.completeness_status === 'historical_archive') return '官方回放启用前的历史归档，不计入缺官方。'
  const parts = []
  if (r.value.missing?.includes('official')) parts.push('未收录官方回放')
  if (r.value.missing?.includes('third')) parts.push('未收录第三方录播')
  if (notOffered.value) parts.push(notOffered.value + '的独立投稿')
  if (low.value) parts.push('主站总时长有差异，未定位到达到当前阈值的连续空档')
  return parts.join('，')
})
watch([() => s.id, () => issue, () => variant, () => seconds], () => {
  pos.value = 0
})
function span(a: number, b: number) {
  const { begin, finish } = r.value
  const len = finish - begin || 1
  return { left: ((a - begin) * 100) / len + '%', width: ((b - a) * 100) / len + '%' }
}
function reportJump(alt: ReplayJump) {
  const v = s.videos.find((v) => v.bvid === alt.bvid)
  if (v) reportReplay('version_select', s.id, { ...v, page: alt.page, local_start: alt.start_sec }, 'videos')
}
function jumpUrl(alt: ReplayJump) {
  const v = s.videos.find((v) => v.bvid === alt.bvid)!
  return buildBiliVideoLink({ ...v, page: alt.page, startSec: alt.start_sec })
}
function move(n: number) {
  pos.value = (pos.value + n + items.value.length) % items.value.length
}
</script>
<template>
  <p v-if="r.review" class="missing-note"><Info />长间隔待确认，暂未按此间隔分场。</p>
  <p v-if="text" class="missing-note"><Info />{{ text }}</p>
  <section v-if="item" class="check-result" :class="{ common: item.type === 'shared' }" aria-label="分 P 对比">
    <div class="check-top">
      <h4>
        <ScanLine />{{ eventLabel(item) }}<span v-if="item.peer">{{ types[item.type] }}</span>
      </h4>
      <div v-if="items.length > 1" class="stepper">
        <button aria-label="上一处差异" @click="move(-1)"><ChevronLeft /></button>
        {{ pos + 1 }} / {{ items.length }}
        <button aria-label="下一处差异" @click="move(1)"><ChevronRight /></button>
      </div>
    </div>
    <div v-if="item.type !== 'holes'" class="gap-time">
      <span>{{ clock(item.start) }} – {{ clock(item.end) }}</span
      ><span>{{ lengthText(item.seconds) }}</span>
    </div>
    <div v-if="item.type !== 'holes'" class="coverage-bars">
      <div
        v-for="tr in r.tracks"
        :key="tr.key"
        class="coverage-track"
        :class="[tr.key, { affected: item.keys.includes(tr.key) }]"
      >
        <span>{{ versions[tr.key] }}</span>
        <div class="bar">
          <i
            v-for="part in tr.ranges"
            :key="part.start"
            :style="span(part.start, part.end)"
            :title="clock(part.start) + ' – ' + clock(part.end)"
          ></i>
          <b :style="span(item.start, item.end)"></b>
        </div>
        <time :title="'该版本结束位置 ' + clock(tr.ranges.at(-1)!.end)">{{ clock(tr.ranges.at(-1)!.end) }}</time>
      </div>
    </div>
    <p class="cause">{{ pageLabel(item) }}</p>
    <div class="switch-at" v-if="item.alternatives?.length">
      <a
        v-for="alt in item.alternatives"
        :key="alt.bvid"
        :href="jumpUrl(alt)"
        @click="reportJump(alt)"
        :target="getBiliLinkTarget()"
        rel="noopener noreferrer"
        :title="alt.bvid + ' · P' + alt.page + ' 的 ' + clock(alt.start_sec) + ' 开始，连续覆盖至 ' + clock(alt.until)"
      >
        {{ versions[alt.key] }} P{{ alt.page }} 续看<span v-if="alt.until < item.end">至 {{ clock(alt.until) }}</span
        ><ArrowUpRight />
      </a>
    </div>
    <details class="explain">
      <summary>查看判断依据</summary>
      <p v-if="item.peer">
        同一录播组的纯净版与弹幕版有 {{ item.peer.matched }} 个分 P 的起止时间分别相差不超过 5 秒。对照 BV 为
        {{ item.peer.bvid }}，仅列出其完整落在差异区间内的 P 号。
      </p>
      <p v-if="item.type !== 'holes'">
        按场次相对时间对齐各 P，同版本多条 BV
        取覆盖并集。右侧为各版结束位置，斜线为当前对比区间。单版差异只计其他版本有录像的部分。
      </p>
      <p>同日分次开播、断播、剪辑或对齐偏移都可能造成时间差异，仅凭分 P 数量无法确认漏录。</p>
      <p v-if="s.completeness_detail">主站记录 · {{ s.completeness_detail }}</p>
    </details>
  </section>
</template>
