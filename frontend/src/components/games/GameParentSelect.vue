<script setup lang="ts">
import { computed } from 'vue'
import { childKindLabels } from '../../utils/gameMeta'

const parentId = defineModel<number | ''>('parentId', { required: true })
const subKind = defineModel<string>('subKind', { required: true })
const props = defineProps<{
  games: { id: number; name: string }[]
  mode: 'create' | 'edit' | 'picker' | 'batch'
}>()

const labels = {
  create: { parent: '父游戏（可选）', root: '顶级独立游戏', defaultKind: '默认整合包' },
  edit: { parent: '父游戏（整合包/衍生归属）', root: '无父游戏（顶级独立游戏）', defaultKind: '无' },
  picker: { parent: '父游戏（独立游戏请留空）', root: '无父级（独立游戏）', defaultKind: '' },
  batch: { parent: '批量父游戏', root: '设为顶级游戏', defaultKind: '保留类型，缺省为整合包' },
}
const selectClass = computed(() => {
  if (props.mode === 'batch') return 'px-2 py-1 rounded bg-slate-950 border border-slate-700 text-white'
  if (props.mode === 'picker') return 'w-full px-3 py-1.5 rounded-lg bg-slate-900 border border-slate-700 text-xs text-slate-100'
  return 'w-full px-2.5 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white'
})
</script>

<template>
  <label class="min-w-0 space-y-1">
    <span class="block text-slate-400" :class="{ 'sr-only': mode === 'batch', 'text-[11px]': mode === 'picker' }">
      {{ labels[mode].parent }}
    </span>
    <select v-model="parentId" :class="[selectClass, mode === 'batch' && 'max-w-[150px]']">
      <option value="">{{ labels[mode].root }}</option>
      <option v-for="game in games" :key="game.id" :value="game.id">
        {{ mode === 'picker' ? '归入：' + game.name : '#' + game.id + ' ' + game.name }}
      </option>
    </select>
  </label>
  <label v-if="parentId || mode === 'edit'" class="min-w-0 space-y-1">
    <span class="block text-slate-400" :class="{ 'sr-only': mode === 'batch', 'text-[11px]': mode === 'picker' }">
      {{ mode === 'batch' ? '批量子项类型' : '子项目形态' }}
    </span>
    <select
      v-model="subKind"
      :aria-label="mode === 'batch' ? '批量子项类型' : undefined"
      :disabled="!parentId"
      :class="selectClass"
    >
      <option v-if="labels[mode].defaultKind" value="">{{ labels[mode].defaultKind }}</option>
      <option v-for="(label, kind) in childKindLabels" :key="kind" :value="kind">{{ label }}</option>
    </select>
  </label>
</template>
