<script setup lang="ts">
import { Loader2, MessageSquareWarning, X } from 'lucide-vue-next'
import type { WorkbenchFeedbackForm } from '../../composables/workbench/types'

defineProps<{
  open: boolean
  form: WorkbenchFeedbackForm
  submitting: boolean
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'submit'): void
}>()
</script>

<template>
  <div
    v-if="open"
    @click.self="emit('close')"
    class="fixed inset-0 z-50 bg-black/75 backdrop-blur-xs flex items-center justify-center p-4"
  >
    <div class="w-full max-w-md rounded-2xl bg-slate-900 border border-slate-700 shadow-2xl p-5 space-y-4">
      <div class="flex items-center justify-between gap-2">
        <div class="flex items-center gap-2 text-amber-300 font-bold text-sm">
          <MessageSquareWarning class="w-4 h-4" />
          <span>提交纠错 / 问题反馈给管理员</span>
        </div>
        <button
          @click="emit('close')"
          class="p-1 rounded-lg hover:bg-slate-800 text-slate-400 hover:text-slate-200 cursor-pointer"
        >
          <X class="w-4 h-4" />
        </button>
      </div>

      <div
        v-if="form.context_label"
        class="px-3 py-2 rounded-xl bg-slate-950 border border-slate-800 text-xs text-slate-300 truncate"
      >
        关联对象：{{ form.context_label }}
      </div>

      <div class="space-y-1.5">
        <div class="text-xs text-slate-400">问题类型</div>
        <div class="grid grid-cols-2 gap-1.5">
          <button
            v-for="opt in [
              { val: 'wrong_game', label: '游戏名称有误' },
              { val: 'wrong_time', label: '起止时间不准' },
              { val: 'split_session', label: '断播/场次需合并' },
              { val: 'other', label: '其他异常/建议' },
            ] as const"
            :key="opt.val"
            @click="form.category = opt.val"
            class="px-2.5 py-1.5 rounded-lg border text-xs font-medium transition cursor-pointer"
            :class="
              form.category === opt.val
                ? 'bg-amber-500/20 border-amber-400 text-amber-200'
                : 'bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200'
            "
          >
            {{ opt.label }}
          </button>
        </div>
      </div>

      <div class="space-y-1.5">
        <label class="block text-xs text-slate-400">具体说明（如正确的游戏名或时间段）</label>
        <textarea
          v-model="form.message"
          rows="3"
          maxlength="500"
          placeholder="例如：第一段 00:00~01:00 实际玩的是 Path of Exile 2，不是无畏契约..."
          class="w-full px-3 py-2 rounded-xl bg-slate-950 border border-slate-700 text-xs text-slate-100 focus:outline-none focus:border-amber-400 resize-none"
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
          :disabled="submitting"
          class="px-4 py-2 rounded-xl bg-amber-500 hover:bg-amber-400 disabled:opacity-50 text-xs font-bold text-slate-950 inline-flex items-center gap-1.5 cursor-pointer"
        >
          <Loader2 v-if="submitting" class="w-3.5 h-3.5 animate-spin" />
          <span>{{ submitting ? '提交中...' : '发送给管理员' }}</span>
        </button>
      </div>
    </div>
  </div>
</template>
