<script setup lang="ts">
import FormModal from '../ui/FormModal.vue'
import { feedbackCategoryLabel } from '../../utils/feedbackMeta'
import LoadingButton from '../ui/LoadingButton.vue'
import { MessageSquareWarning } from 'lucide-vue-next'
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
  <FormModal
    v-if="open"
    title="提交纠错 / 问题反馈给管理员"
    class="backdrop-blur-xs"
    panel-class="border-slate-700 p-5 shadow-2xl"
    footer-class="pt-1"
    title-class="text-sm font-bold text-amber-300"
    @close="emit('close')"
  >
    <template #icon><MessageSquareWarning class="w-4 h-4" /></template>
    <template #default>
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
            v-for="category in ['wrong_game', 'wrong_time', 'split_session', 'other'] as const"
            :key="category"
            @click="form.category = category"
            class="px-2.5 py-1.5 rounded-lg border text-xs font-medium transition cursor-pointer"
            :class="
              form.category === category
                ? 'bg-amber-500/20 border-amber-400 text-amber-200'
                : 'bg-slate-950 border-slate-800 text-slate-400 hover:text-slate-200'
            "
          >
            {{ feedbackCategoryLabel(category, 'report') }}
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
    </template>
    <template #footer>
      <button
        @click="emit('close')"
        class="px-3.5 py-2 rounded-xl bg-slate-800 hover:bg-slate-700 text-xs text-slate-300 cursor-pointer"
      >
        取消
      </button>
      <LoadingButton
        @click="emit('submit')"
        :loading="submitting"
        loading-text="提交中..."
        class="px-4 py-2 rounded-xl bg-amber-500 hover:bg-amber-400 disabled:opacity-50 text-xs font-bold text-slate-950 gap-1.5"
      >
        发送给管理员
      </LoadingButton>
    </template>
  </FormModal>
</template>
