<script setup lang="ts">
import { X, ScanLine, ChevronDown } from 'lucide-vue-next'
import type { ReplayCounts, ReplayIssue, ReplayVersion } from '../../api/replay'
import { versions, types, timeChecks, sourceChecks } from './coverage'

defineProps<{ counts: ReplayCounts; loading: boolean }>()
const topic = defineModel<ReplayIssue | ''>('topic', { required: true })
const variant = defineModel<ReplayVersion | ''>('variant', { required: true })
const seconds = defineModel<number>('seconds', { required: true })
const emit = defineEmits(['close'])
const groups = [
  ['分 P 对比', timeChecks],
  ['版本收录', sourceChecks],
] as const

function set(k: ReplayIssue) {
  if (k === 'shared' || sourceChecks.includes(k) || topic.value === k) variant.value = ''
  topic.value = topic.value === k ? '' : k
}
function changeVersion() {
  if (!topic.value || topic.value === 'shared' || sourceChecks.includes(topic.value)) topic.value = 'all'
}
</script>
<template>
  <section class="part-filters" aria-label="缺源与分 P 排查">
    <div class="diag-title">
      <h3><ScanLine />缺源与分 P 排查</h3>
      <div class="options">
        <label
          ><select v-model="variant" @change="changeVersion" aria-label="对比版本">
            <option value="">全部版本</option>
            <option v-for="(name, k) in versions" :key="k" :value="k">{{ name }}</option></select
          ><ChevronDown
        /></label>
        <label
          ><select v-model.number="seconds" @change="topic ||= 'all'" aria-label="最短差异时长">
            <option v-for="m in [1, 5, 25]" :key="m" :value="m * 60">≥ {{ m }} 分钟</option></select
          ><ChevronDown
        /></label>
      </div>
      <button class="icon" aria-label="关闭并清除排查条件" title="关闭并清除排查条件" @click="emit('close')">
        <X />
      </button>
    </div>
    <div class="checks" v-for="[name, keys] in groups" :key="name">
      <span>{{ name }}</span>
      <div>
        <button v-for="k in keys" :key="k" :aria-pressed="topic === k" :data-check="k" @click="set(k)">
          {{ types[k] }} <span>{{ loading ? '…' : (counts[k] ?? 0) }}</span>
        </button>
      </div>
    </div>
    <small v-if="topic === 'whole'"
      >仅比较同一录播组、分段高度一致的纯净版与弹幕版。显示的是参照版中的完整分 P，需人工核实。</small
    >
    <small v-else-if="topic === 'holes'">只检查原始目录中跳过的 P 号。重排、去重、版本分段数不同都不算跳号。</small>
    <small v-else-if="topic === 'shared'"
      >同一时段各版均未收录，可能是同日分次开播、休息或断播。此项按全部版本比较。</small
    >
    <small v-else-if="topic && sourceChecks.includes(topic)"
      >版本收录按独立投稿统计，排除等待中的场次和早期历史归档，不受时长阈值限制。</small
    >
    <small v-else>按场次时间轴比较录像覆盖，同一场可能有多种差异。仅凭分 P 数量无法确认漏录。</small>
  </section>
</template>
