<script setup lang="ts">
import BaseModal from '../ui/BaseModal.vue'
import { ref, computed } from 'vue'
import { api, type AdminContributor, type ContributorMergePlan } from '../../api/client'

const props = defineProps<{ source: AdminContributor; users: AdminContributor[] }>()
const emit = defineEmits<{ close: []; merged: [] }>()
const candidates = computed(() => props.users.filter(u =>
  u.user_id !== props.source.user_id && !u.shadowbanned && u.trust_level < 3
))
const target = ref('')
const kept = computed(() => candidates.value.find(u => u.user_id === target.value))
const preview = ref<ContributorMergePlan>()
const busy = ref(false)
const error = ref('')
const confirmation = ref('')
function label(u: AdminContributor) {
  return `${u.nickname || '未命名'} · ${u.user_id.slice(0, 12)} · Lv.${u.trust_level} · ${u.total_segments} 段 / ${u.reputation} 分`
}
function reset() {
  preview.value = undefined
  confirmation.value = error.value = ''
}
async function submit() {
  if (!kept.value || busy.value) return
  busy.value = true
  error.value = ''
  try {
    if (!preview.value) {
      preview.value = await api.admin.previewContributorMerge(props.source.user_id, target.value)
    } else if (confirmation.value === props.source.user_id.slice(0, 8) && preview.value.target_id === target.value) {
      await api.admin.mergeContributors(preview.value)
      emit('merged')
    }
  } catch (e) {
    reset()
    error.value = e instanceof Error ? e.message : '合并失败，请重新预览'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <BaseModal label="合并贡献者" class="bg-black/70" persistent @close="emit('close')">
    <div class="w-full max-w-lg max-h-[90vh] overflow-y-auto bg-slate-900 rounded-2xl p-5 border border-slate-700 space-y-4 text-sm text-slate-200">
      <h3 class="font-semibold text-base">合并贡献者</h3>
      <div class="rounded-lg bg-slate-950 p-3 space-y-1">
        <div class="text-xs text-rose-300">停用来源身份</div>
        <div>{{ label(source) }}</div>
      </div>
      <label class="block text-xs text-sky-300">保留以下身份及其等级、昵称和漫游绑定
        <select v-model="target" :disabled="busy" @change="reset"
          class="mt-2 w-full rounded-lg border border-slate-700 bg-slate-950 text-sm text-slate-100 p-2">
          <option value="">选择保留的贡献者</option>
          <option v-for="u in candidates" :key="u.user_id" :value="u.user_id">{{ label(u) }}</option>
        </select>
      </label>
      <p class="text-xs text-amber-300 leading-5">请先核实两份贡献归属同一人。合并无法撤销，来源密钥将停用，不能用它访问保留身份。已绑定漫游的身份只能作为保留方。</p>
      <template v-if="preview">
        <div class="grid grid-cols-2 gap-2 text-xs">
          <div v-for="(n, key) in preview.counts" :key="key" class="bg-slate-950 p-2 rounded flex justify-between">
            <span>{{ key }}</span><strong>{{ n }}</strong>
          </div>
        </div>
        <p class="text-xs text-slate-400">同一切片的重复票、同一反馈的重复同感只保留目标方记录。合并后信誉为 {{ preview.reputation }} 分。</p>
        <label class="block text-xs">输入来源编号前 8 位 <strong class="font-mono text-rose-300">{{ source.user_id.slice(0, 8) }}</strong> 确认
          <input v-model.trim="confirmation" :disabled="busy" autocomplete="off" class="mt-2 rounded-lg w-full bg-slate-950 border border-slate-700 p-2 font-mono" />
        </label>
      </template>
      <p v-if="error" role="alert" class="text-rose-300 text-xs">{{ error }}</p>
      <div class="flex gap-3 justify-end">
        <button :disabled="busy" class="px-3 py-2 cursor-pointer" @click="emit('close')">取消</button>
        <button :disabled="busy || !kept || (!!preview && confirmation !== source.user_id.slice(0, 8))"
          :class="preview ? 'bg-rose-700' : 'bg-sky-700'" class="rounded-lg px-4 py-2 text-white disabled:opacity-40 cursor-pointer" @click="submit">
          {{ busy ? '处理中…' : preview ? '确认合并并停用来源' : '预览合并' }}
        </button>
      </div>
    </div>
  </BaseModal>
</template>
