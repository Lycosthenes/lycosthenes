<script setup lang="ts">
import { computed } from 'vue'
import { Gamepad2, HelpCircle, Scissors, Tag } from 'lucide-vue-next'
import type { GameItem } from '../../api/client'
import type { ToastMessage as Message } from '../../composables/useToast'
import type { WorkbenchLayoutPrefs } from '../../composables/workbench/useWorkbenchLayout'
import type { WorkbenchPanels } from '../../composables/workbench/useWorkbenchPanels'
import ToastMessage from '../ui/ToastMessage.vue'
import WorkbenchQuickTags from './WorkbenchQuickTags.vue'
import WorkbenchRangeControls from './WorkbenchRangeControls.vue'

type Edge = 'start' | 'end'
const target = defineModel<Edge>('target', { required: true })
const tag = defineModel<string>('tag', { required: true })
const note = defineModel<string>('note', { required: true })
const props = defineProps<{
  panels: WorkbenchPanels
  start: number | null
  end: number | null
  hasSegments: boolean
  game: GameItem | null
  quickTags: string[]
  layoutPrefs: Pick<WorkbenchLayoutPrefs, 'markBarMode' | 'subTagMode'>
  loading: boolean
  submitting: boolean
  message: Message | null
}>()
const emit = defineEmits<{
  adjust: [edge: Edge, delta: number]
  resume: []
  finish: []
  clear: []
  'pick-game': []
  identify: []
  submit: []
}>()

const hasRange = computed(() => !props.loading && props.start !== null && props.end !== null)
const gameLabel = computed(() => {
  const game = props.game
  if (!game) return '③ 选择游戏 / MC整合包 / 环节'
  return game.parent ? `${game.parent.name} · ${game.name}` : game.name
})
</script>

<template>
  <div class="flex flex-wrap xl:flex-nowrap items-center justify-between gap-2">
    <WorkbenchRangeControls
      v-model:target="target"
      :start="start"
      :end="end"
      :compact="layoutPrefs.markBarMode === 'single_row'"
      :has-segments="hasSegments"
      @adjust="(edge, delta) => emit('adjust', edge, delta)"
      @resume="emit('resume')"
      @finish="emit('finish')"
      @clear="emit('clear')"
    />

    <div class="flex items-center gap-1.5 min-w-0 flex-1 justify-end flex-nowrap">
      <button
        @click="emit('pick-game')"
        class="px-2.5 py-1.5 rounded-xl border text-xs font-medium flex items-center gap-1.5 transition cursor-pointer min-w-0 max-w-[180px] 2xl:max-w-[220px] flex-initial"
        :class="
          game
            ? 'bg-sky-500/15 border-sky-500 text-sky-200'
            : 'bg-slate-950 border-slate-700 text-slate-200 hover:border-sky-500'
        "
        :title="gameLabel"
      >
        <Gamepad2 class="w-4 h-4 text-sky-400 shrink-0" />
        <span class="truncate min-w-0">{{ gameLabel }}</span>
      </button>

      <!-- 气泡式快捷玩法模式标签（不撑高打标栏高度） -->
      <div
        v-if="game && quickTags.length > 0 && layoutPrefs.subTagMode === 'popover'"
        data-workbench-popover="tags"
        class="relative shrink-0"
      >
        <button
          @click.stop="panels.toggle('tags')"
          class="px-2 py-1.5 rounded-xl border text-xs font-medium inline-flex items-center gap-1 cursor-pointer transition whitespace-nowrap"
          :class="
            tag
              ? 'bg-indigo-500/20 border-indigo-400 text-indigo-200'
              : 'bg-slate-950 border-slate-700 text-slate-300 hover:border-indigo-400'
          "
          :aria-expanded="panels.isOpen('tags')"
          title="选择或自定义玩法模式子标签"
        >
          <Tag class="w-3.5 h-3.5 text-indigo-300 shrink-0" />
          <span class="max-w-[72px] truncate">{{ tag ? `#${tag}` : '标签' }}</span>
        </button>
        <div
          v-if="panels.isOpen('tags')"
          @click.stop
          class="absolute right-0 top-full mt-1.5 z-50 w-72 p-3 rounded-xl bg-slate-900/98 backdrop-blur-md border border-indigo-500/50 shadow-2xl space-y-2.5 text-xs"
        >
          <WorkbenchQuickTags
            v-model="tag"
            :options="quickTags"
            @select="panels.close()"
          />
        </div>
      </div>

      <input
        v-model="note"
        type="text"
        placeholder="备注(可选)"
        class="w-20 2xl:w-24 shrink-0 px-2 py-1.5 rounded-xl bg-slate-950 border border-slate-800 text-xs text-slate-200 focus:outline-none focus:border-sky-500"
      />

      <button
        @click="emit('identify')"
        :disabled="!hasRange"
        class="px-2.5 py-1.5 rounded-xl bg-violet-600/20 hover:bg-violet-600/35 border border-violet-500/45 disabled:opacity-35 text-xs font-semibold text-violet-200 flex items-center gap-1 cursor-pointer shrink-0 whitespace-nowrap transition"
        title="认不出这是什么游戏？先切好起止时间，自动截取 4 帧实景发布到「协作广场」让全站观众帮认"
      >
        <HelpCircle class="w-3.5 h-3.5 text-violet-300 shrink-0" />
        <span>求帮认</span>
      </button>

      <button
        @click="emit('submit')"
        :disabled="submitting || !hasRange"
        class="px-3 py-1.5 rounded-xl bg-sky-600 hover:bg-sky-500 disabled:opacity-40 text-xs font-bold text-white flex items-center gap-1.5 cursor-pointer shadow-lg shadow-sky-600/20 shrink-0 whitespace-nowrap"
      >
        <Scissors class="w-3.5 h-3.5 shrink-0" />
        <span>提交此片段</span>
      </button>
    </div>
  </div>

  <WorkbenchQuickTags
    v-if="quickTags.length && layoutPrefs.subTagMode === 'inline_row'"
    v-model="tag"
    inline
    :options="quickTags"
  />

  <div
    v-if="layoutPrefs.markBarMode === 'two_rows'"
    class="pt-2 border-t border-slate-800 flex flex-wrap lg:flex-nowrap items-center justify-between gap-2 text-xs"
  >
    <slot />
  </div>

  <!-- 操作反馈 Toast 浮层（置于末尾且不占文档流高度，避免弹出/消失时把下方雪碧图顶动） -->
  <ToastMessage :message="message" variant="compact">
    <button
      v-if="start !== null || end !== null"
      @click="emit('clear')"
      class="text-slate-400 hover:text-rose-300 cursor-pointer shrink-0"
    >
      清空 (Esc)
    </button>
  </ToastMessage>
</template>
