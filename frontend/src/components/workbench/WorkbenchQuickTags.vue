<script setup lang="ts">
const tag = defineModel<string>({ required: true })
defineProps<{ options: string[]; inline?: boolean }>()
const emit = defineEmits<{ select: [] }>()
</script>

<template>
  <div :class="inline
    ? 'mt-2 pt-2 border-t border-slate-800 flex flex-wrap items-center gap-1.5 text-xs'
    : 'space-y-2.5'">
    <span v-if="inline" class="text-indigo-300 font-medium">🏷️ 快捷玩法模式（可选）：</span>
    <div v-else class="flex items-center justify-between text-[11px]">
      <span class="text-indigo-300 font-semibold">🏷️ 快捷玩法模式（可选）</span>
      <button v-if="tag" type="button" class="text-slate-400 hover:text-rose-300 cursor-pointer" @click="tag = ''">清空</button>
    </div>
    <div :class="inline ? 'contents' : 'flex flex-wrap gap-1.5'">
      <button
        v-for="option in options"
        :key="option"
        type="button"
        :aria-pressed="tag === option"
        class="px-2.5 rounded-full border transition cursor-pointer"
        :class="[
          inline ? 'py-1' : 'py-0.5',
          tag === option
            ? 'bg-indigo-500 text-white border-indigo-400 font-bold'
            : 'bg-indigo-500/10 border-indigo-500/30 text-indigo-200 hover:bg-indigo-500/20',
        ]"
        @click="tag = tag === option ? '' : option; emit('select')"
      >#{{ option }}</button>
    </div>
    <input
      v-model="tag"
      type="text"
      placeholder="或自定义模式标签..."
      class="bg-slate-950 border border-slate-700 text-slate-200 focus:outline-none focus:border-indigo-400"
      :class="inline ? 'w-32 px-2 py-0.5 rounded-full text-[11px]' : 'w-full px-2.5 py-1 rounded-lg text-xs'"
    />
  </div>
</template>
