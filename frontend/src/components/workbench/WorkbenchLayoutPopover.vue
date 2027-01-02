<script setup lang="ts">
import { RotateCcw, Settings2 } from 'lucide-vue-next'
import type { WorkbenchLayoutPrefs } from '../../composables/workbench/useWorkbenchLayout'
import SegmentedControl from '../ui/SegmentedControl.vue'

const props = defineProps<{
  open: boolean
  layoutPrefs: WorkbenchLayoutPrefs
  timelineCollapsed: boolean
}>()

const emit = defineEmits<{
  (e: 'toggle'): void
  (e: 'reset'): void
  (e: 'expand-timeline'): void
}>()

const options = {
  gridCols: ([4, 5, 6, 7] as const).map(value => ({ value, label: value + '列' })),
  gridGap: [
    { value: 'normal', label: '12px' },
    { value: 'compact', label: '8px' },
    { value: 'tight', label: '6px' },
  ],
  timelineDensity: [
    { value: 'normal', label: '标准' },
    { value: 'compact', label: '紧凑' },
    { value: 'slim', label: '单轨' },
  ],
  markBarMode: [{ value: 'single_row', label: '合并单行' }, { value: 'two_rows', label: '经典两行' }],
  subTagMode: [{ value: 'popover', label: '气泡弹出' }, { value: 'inline_row', label: '独立占行' }],
  sidebarWidth: (['25%', '22%', '19%', 'hidden'] as const).map(value => ({ value, label: value === 'hidden' ? '隐藏' : value })),
  spacing: [{ value: 'compact', label: '紧凑' }, { value: 'normal', label: '宽松' }],
} as const

function setTimelineDensity(density: WorkbenchLayoutPrefs['timelineDensity']) {
  props.layoutPrefs.timelineDensity = density
  if (props.timelineCollapsed) {
    emit('expand-timeline')
  }
}

function setSpacing(spacing: WorkbenchLayoutPrefs['outerSpacing']) {
  props.layoutPrefs.outerSpacing = spacing
  props.layoutPrefs.cardPadding = spacing
}
</script>

<template>
  <div class="relative">
    <button
      @click.stop="emit('toggle')"
      :aria-expanded="open"
      class="px-2.5 py-1.5 rounded-lg border text-xs font-medium inline-flex items-center gap-1 transition cursor-pointer whitespace-nowrap"
      :class="
        open
          ? 'bg-sky-500/20 border-sky-500 text-sky-100'
          : 'bg-slate-950 border-slate-700 hover:border-sky-500 text-slate-200'
      "
      title="自定义雪碧图列数、网格间距、时间轴样式与侧边栏宽度（自动记住）"
    >
      <Settings2 class="w-3.5 h-3.5 text-sky-400" />
      <span>布局</span>
    </button>

    <div
      v-if="open"
      @click.stop
      class="absolute right-0 top-full mt-1.5 z-50 w-80 rounded-2xl bg-slate-900/98 backdrop-blur-md border border-slate-700 shadow-2xl p-3.5 space-y-2.5 text-xs"
    >
      <div class="flex items-center justify-between pb-2 border-b border-slate-800">
        <span class="font-bold text-slate-100 inline-flex items-center gap-1.5">
          <Settings2 class="w-3.5 h-3.5 text-sky-400" />
          <span>工作台布局设置</span>
        </span>
        <button
          @click="emit('reset')"
          class="px-2 py-0.5 rounded-md bg-slate-800 hover:bg-slate-700 text-[11px] text-slate-300 inline-flex items-center gap-1 cursor-pointer"
          title="恢复默认布局参数"
        >
          <RotateCcw class="w-3 h-3" />
          <span>恢复默认</span>
        </button>
      </div>

      <SegmentedControl
        v-model="layoutPrefs.gridCols"
        label="雪碧图列数"
        mono
        :options="options.gridCols"
      />
      <SegmentedControl
        v-model="layoutPrefs.gridGap"
        label="网格间距"
        mono
        :options="options.gridGap"
      />
      <SegmentedControl
        label="总时间轴"
        :model-value="timelineCollapsed ? null : layoutPrefs.timelineDensity"
        :options="options.timelineDensity"
        @update:model-value="setTimelineDensity"
      />
      <SegmentedControl
        v-model="layoutPrefs.markBarMode"
        label="打标动作台"
        :options="options.markBarMode"
      />
      <SegmentedControl
        v-model="layoutPrefs.subTagMode"
        label="快捷玩法标签"
        :options="options.subTagMode"
      />
      <SegmentedControl
        v-model="layoutPrefs.sidebarWidth"
        label="右侧时间轴"
        mono
        :options="options.sidebarWidth"
      />
      <SegmentedControl
        label="界面边距"
        :model-value="layoutPrefs.outerSpacing"
        :options="options.spacing"
        @update:model-value="setSpacing"
      />

      <p class="pt-1 border-t border-slate-800/80 text-[10px] text-slate-500">
        设置会自动保存在本地浏览器，下次打开工作台生效。
      </p>
    </div>
  </div>
</template>
