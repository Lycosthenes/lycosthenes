<script setup lang="ts">
import { RotateCcw, Settings2 } from 'lucide-vue-next'
import type { WorkbenchLayoutPrefs } from '../../composables/workbench/useWorkbenchLayout'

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

function setTimelineDensity(density: WorkbenchLayoutPrefs['timelineDensity']) {
  props.layoutPrefs.timelineDensity = density
  if (props.timelineCollapsed) {
    emit('expand-timeline')
  }
}
</script>

<template>
  <div class="relative">
    <button
      @click.stop="emit('toggle')"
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

      <!-- 雪碧图列数 -->
      <div class="flex items-center justify-between gap-2">
        <span class="text-slate-300">雪碧图列数</span>
        <div class="flex gap-1">
          <button
            v-for="col in [4, 5, 6, 7] as const"
            :key="col"
            @click="layoutPrefs.gridCols = col"
            class="px-2 py-0.5 rounded border font-mono text-[11px] cursor-pointer transition"
            :class="
              layoutPrefs.gridCols === col
                ? 'bg-sky-500/25 border-sky-400 text-sky-200 font-semibold'
                : 'bg-slate-950 border-slate-800 text-slate-400 hover:border-slate-600'
            "
          >
            {{ col }}列
          </button>
        </div>
      </div>

      <!-- 网格间距 -->
      <div class="flex items-center justify-between gap-2">
        <span class="text-slate-300">网格间距</span>
        <div class="flex gap-1">
          <button
            v-for="opt in [
              { k: 'normal', l: '12px' },
              { k: 'compact', l: '8px' },
              { k: 'tight', l: '6px' },
            ] as const"
            :key="opt.k"
            @click="layoutPrefs.gridGap = opt.k"
            class="px-2 py-0.5 rounded border font-mono text-[11px] cursor-pointer transition"
            :class="
              layoutPrefs.gridGap === opt.k
                ? 'bg-sky-500/25 border-sky-400 text-sky-200 font-semibold'
                : 'bg-slate-950 border-slate-800 text-slate-400 hover:border-slate-600'
            "
          >
            {{ opt.l }}
          </button>
        </div>
      </div>

      <!-- 总时间轴样式 -->
      <div class="flex items-center justify-between gap-2">
        <span class="text-slate-300">总时间轴</span>
        <div class="flex gap-1">
          <button
            v-for="opt in [
              { k: 'normal', l: '标准' },
              { k: 'compact', l: '紧凑' },
              { k: 'slim', l: '单轨' },
            ] as const"
            :key="opt.k"
            @click="setTimelineDensity(opt.k)"
            class="px-2 py-0.5 rounded border text-[11px] cursor-pointer transition"
            :class="
              layoutPrefs.timelineDensity === opt.k && !timelineCollapsed
                ? 'bg-sky-500/25 border-sky-400 text-sky-200 font-semibold'
                : 'bg-slate-950 border-slate-800 text-slate-400 hover:border-slate-600'
            "
          >
            {{ opt.l }}
          </button>
        </div>
      </div>

      <!-- 打标动作台行数 -->
      <div class="flex items-center justify-between gap-2">
        <span class="text-slate-300">打标动作台</span>
        <div class="flex gap-1">
          <button
            v-for="opt in [
              { k: 'single_row', l: '合并单行' },
              { k: 'two_rows', l: '经典两行' },
            ] as const"
            :key="opt.k"
            @click="layoutPrefs.markBarMode = opt.k"
            class="px-2 py-0.5 rounded border text-[11px] cursor-pointer transition"
            :class="
              layoutPrefs.markBarMode === opt.k
                ? 'bg-sky-500/25 border-sky-400 text-sky-200 font-semibold'
                : 'bg-slate-950 border-slate-800 text-slate-400 hover:border-slate-600'
            "
          >
            {{ opt.l }}
          </button>
        </div>
      </div>

      <!-- 快捷玩法标签 -->
      <div class="flex items-center justify-between gap-2">
        <span class="text-slate-300">快捷玩法标签</span>
        <div class="flex gap-1">
          <button
            v-for="opt in [
              { k: 'popover', l: '气泡弹出' },
              { k: 'inline_row', l: '独立占行' },
            ] as const"
            :key="opt.k"
            @click="layoutPrefs.subTagMode = opt.k"
            class="px-2 py-0.5 rounded border text-[11px] cursor-pointer transition"
            :class="
              layoutPrefs.subTagMode === opt.k
                ? 'bg-sky-500/25 border-sky-400 text-sky-200 font-semibold'
                : 'bg-slate-950 border-slate-800 text-slate-400 hover:border-slate-600'
            "
          >
            {{ opt.l }}
          </button>
        </div>
      </div>

      <!-- 右侧共享时间轴宽度 -->
      <div class="flex items-center justify-between gap-2">
        <span class="text-slate-300">右侧时间轴</span>
        <div class="flex gap-1">
          <button
            v-for="w in ['25%', '22%', '19%', 'hidden'] as const"
            :key="w"
            @click="layoutPrefs.sidebarWidth = w"
            class="px-1.5 py-0.5 rounded border font-mono text-[11px] cursor-pointer transition"
            :class="
              layoutPrefs.sidebarWidth === w
                ? 'bg-sky-500/25 border-sky-400 text-sky-200 font-semibold'
                : 'bg-slate-950 border-slate-800 text-slate-400 hover:border-slate-600'
            "
          >
            {{ w === 'hidden' ? '隐藏' : w }}
          </button>
        </div>
      </div>

      <!-- 整体边距密度 -->
      <div class="flex items-center justify-between gap-2">
        <span class="text-slate-300">界面边距</span>
        <div class="flex gap-1">
          <button
            v-for="opt in [
              { k: 'compact', l: '紧凑' },
              { k: 'normal', l: '宽松' },
            ] as const"
            :key="opt.k"
            @click="layoutPrefs.outerSpacing = opt.k; layoutPrefs.cardPadding = opt.k"
            class="px-2 py-0.5 rounded border text-[11px] cursor-pointer transition"
            :class="
              layoutPrefs.outerSpacing === opt.k
                ? 'bg-sky-500/25 border-sky-400 text-sky-200 font-semibold'
                : 'bg-slate-950 border-slate-800 text-slate-400 hover:border-slate-600'
            "
          >
            {{ opt.l }}
          </button>
        </div>
      </div>

      <p class="pt-1 border-t border-slate-800/80 text-[10px] text-slate-500">
        设置会自动保存在本地浏览器，下次打开工作台生效。
      </p>
    </div>
  </div>
</template>
