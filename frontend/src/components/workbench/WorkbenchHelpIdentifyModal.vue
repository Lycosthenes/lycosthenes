<script setup lang="ts">
import { HelpCircle, Loader2, X } from 'lucide-vue-next'
import { formatTimestamp } from '../../utils/format'

defineProps<{
  open: boolean
  mode: 'create' | 'return'
  range: { start: number; end: number }
  clue: string
  thumb: string
  generating: boolean
  submitting: boolean
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'update:clue', val: string): void
  (e: 'submit'): void
}>()
</script>

<template>
  <div
    v-if="open"
    class="fixed inset-0 z-50 bg-black/75 backdrop-blur-xs flex items-center justify-center p-4"
    @click.self="emit('close')"
  >
    <div class="w-full max-w-md rounded-2xl bg-slate-900 border border-violet-500/40 p-5 shadow-2xl space-y-4">
      <div class="flex items-center justify-between">
        <div class="text-sm font-bold text-violet-200 flex items-center gap-2">
          <HelpCircle class="w-4 h-4 text-violet-400" />
          <span>{{ mode === 'return' ? '打回协作广场 · 重新帮认' : '发布到协作广场 · 求帮认游戏' }}</span>
        </div>
        <button @click="emit('close')" class="text-slate-400 hover:text-white cursor-pointer">
          <X class="w-4 h-4" />
        </button>
      </div>

      <div class="flex items-center justify-between px-3 py-2 rounded-xl bg-slate-950 border border-slate-800 text-xs">
        <span class="text-slate-400">切片时间区间</span>
        <span class="font-mono font-bold text-sky-300">
          {{ formatTimestamp(range.start) }} ~ {{ formatTimestamp(range.end) }}
          <span class="text-slate-400 font-normal">
            ({{ Math.round((range.end - range.start) / 60) }} 分钟)
          </span>
        </span>
      </div>

      <!-- 4 帧自动实景预览 -->
      <div class="rounded-xl overflow-hidden bg-slate-950 border border-slate-800 aspect-[16/9] flex items-center justify-center">
        <div v-if="generating" class="text-xs text-slate-400 flex items-center gap-2">
          <Loader2 class="w-4 h-4 animate-spin text-violet-400" />
          <span>正在自动截取 4 帧实景预览...</span>
        </div>
        <img
          v-else-if="thumb"
          :src="thumb"
          class="w-full h-full object-cover"
          alt="4帧实景预览"
        />
        <div v-else class="text-xs text-slate-500 px-4 text-center">
          未能从当前雪碧图截取预览，发布后仍会附带 B站空降直链供大佬查看
        </div>
      </div>

      <div class="space-y-1.5">
        <label class="block text-xs text-slate-400">画面线索备注（可选，帮助其他观众一眼认出）</label>
        <textarea
          :value="clue"
          @input="emit('update:clue', ($event.target as HTMLTextAreaElement).value)"
          rows="2"
          maxlength="240"
          placeholder="例如：像素风动作肉鸽、左下角有血瓶图标、主播说是 demo 试玩..."
          class="w-full px-3 py-2 rounded-xl bg-slate-950 border border-slate-700 text-xs text-slate-100 focus:outline-none focus:border-violet-400 resize-none"
        />
      </div>

      <div class="flex items-center justify-end gap-2 pt-1">
        <button
          @click="emit('close')"
          class="px-3.5 py-2 rounded-xl bg-slate-800 hover:bg-slate-700 text-xs text-slate-300 cursor-pointer"
        >
          取消
        </button>
        <button
          @click="emit('submit')"
          :disabled="submitting || generating"
          class="px-4 py-2 rounded-xl bg-violet-600 hover:bg-violet-500 disabled:opacity-50 text-xs font-bold text-white inline-flex items-center gap-1.5 cursor-pointer"
        >
          <Loader2 v-if="submitting" class="w-3.5 h-3.5 animate-spin" />
          <span>{{ submitting ? '发布中...' : mode === 'return' ? '确认打回帮认池' : '发布求帮认' }}</span>
        </button>
      </div>
    </div>
  </div>
</template>
