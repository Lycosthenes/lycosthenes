<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { getNickname, setNickname } from '../api/http'
import { USERSCRIPT_INSTALL_URL } from '../config/links'
import {
  chooseIdentity, createIdentity, currentPrivateID, identityStatus as status, refreshIdentity, type Choice,
} from '../lib/identity'

const props = defineProps<{ nickname?: string }>()
const nickname = ref(getNickname() || props.nickname || '')
const input = ref('')
const notice = ref('')
const error = ref('')
const busy = ref(false)
const persistent = ref<boolean | null>(null)
const scriptLabels = {
  absent: '未检测到', outdated: '请更新至 1.5.0 或更高版本', available: '已有身份，待授权',
  unlinked: '未关联', linked: '已授权自动恢复', failed: '读取失败', conflict: '与网页身份不同',
}
const syncable = computed(() => ['available', 'linked', 'unlinked', 'conflict'].includes(status.script))
let original = currentPrivateID()

onMounted(async () => {
  await refreshIdentity()
  original = currentPrivateID()
  if (typeof navigator.storage?.persist === 'function' && typeof navigator.storage?.persisted === 'function') {
    persistent.value = await navigator.storage.persisted().catch(() => null)
  }
})

function requestPersistence() {
  void act(async () => {
    persistent.value = await navigator.storage.persist()
    return persistent.value ? '已启用持久存储，手动清除网站数据仍会删除本地备份。' : '浏览器未授予持久存储权限，现有身份仍保留。'
  })
}

async function act(fn: () => Promise<string>) {
  if (busy.value) return
  busy.value = true
  error.value = notice.value = ''
  try {
    notice.value = await fn()
  } catch (e) {
    error.value = e instanceof Error ? e.message : '操作失败，请检查站点存储权限'
  } finally {
    busy.value = false
  }
}

function saveName() {
  void act(async () => {
    if (original !== currentPrivateID()) throw new Error('身份已在其他页面变更，请重新打开身份中心')
    setNickname(nickname.value)
    return '已保存本机昵称，下次提交贡献时使用。'
  })
}

function copyKey() {
  void act(async () => {
    const id = currentPrivateID()
    if (!id || original !== id) throw new Error('身份未就绪或已更换，请重新打开身份中心')
    await navigator.clipboard.writeText(id)
    return '密钥已复制，请妥善保存，切勿分享。'
  })
}

function change(action: Choice | 'create') {
  void act(async () => {
    if (action === 'import' && input.value.trim().length < 8) throw new Error('请输入至少 8 位的密钥')
    const prompts: Partial<Record<Choice | 'create', string>> = {
      create: '确定创建新身份？已有贡献请先导入密钥、从脚本恢复或使用跨设备漫游。',
      local: '确定保留网页身份并替换 IndexedDB 中的备份？',
      backup: '确定使用 IndexedDB 备份替换当前网页身份？',
      script: '确定在本网页使用该站点的脚本身份？原身份的贡献不会自动合并。',
      import: '确定导入此密钥并更新本地备份？请先备份当前密钥，原贡献不会自动合并。',
      unlink: '解除后将停止从脚本自动恢复。网页和脚本将各自保留现有密钥。',
    }
    const prompt = prompts[action]
    if (prompt && !window.confirm(prompt)) return ''
    const before = original
    original = action === 'create' ? await createIdentity() : await chooseIdentity(action, original, input.value)
    if (before !== original) nickname.value = getNickname()
    input.value = ''
    return action === 'unlink' ? '已解除自动恢复。' : '身份设置已更新。'
  })
}
</script>

<template>
  <fieldset :disabled="busy || !status.ready" class="space-y-3.5 min-w-0 text-xs">
    <div class="space-y-2 rounded-xl bg-slate-950/70 border border-slate-800 p-3">
      <div class="flex justify-between gap-2 text-slate-300">浏览器身份
        <span :class="status.local ? 'text-emerald-300' : 'text-slate-400'">{{ status.local ? '已保存' : '未创建' }}</span>
      </div>
      <div class="flex justify-between gap-2 text-slate-300">本地备份 · IndexedDB
        <span :class="status.backup ? 'text-emerald-300' : 'text-slate-400'">{{ status.backup ? '与当前身份一致' : status.conflict ? '需要选择' : '未备份' }}</span>
      </div>
      <div class="flex justify-between gap-2 text-slate-300">油猴伴侣脚本
        <span :class="status.script === 'linked' ? 'text-emerald-300' : 'text-slate-400'">{{ scriptLabels[status.script] }}</span>
      </div>
      <p v-if="status.warning" class="text-amber-300 leading-5" role="alert">{{ status.warning }}</p>
      <div v-if="status.conflict" class="flex gap-2">
        <button class="action" @click="change('local')">保留网页身份</button>
        <button class="action" @click="change('backup')">采用本地备份</button>
      </div>
      <div v-else class="flex flex-wrap gap-2 pt-1">
        <button v-if="!status.local" class="action" @click="change('create')">创建新身份</button>
        <button v-else class="action" @click="copyKey">复制密钥备份</button>
        <button v-if="syncable && status.local && status.script !== 'linked'" class="action" @click="change('link')">同步网页身份到脚本</button>
        <button v-if="['available', 'conflict'].includes(status.script)" class="action" @click="change('script')">使用脚本身份</button>
        <button v-if="['linked', 'conflict'].includes(status.script)" class="action" @click="change('unlink')">解除授权</button>
        <a v-if="['absent', 'outdated'].includes(status.script)" :href="USERSCRIPT_INSTALL_URL" class="action" target="_blank" rel="noopener">安装或更新脚本</a>
      </div>
      <div v-if="persistent !== null && status.backup" class="flex justify-between items-center text-slate-400">
        <span>减少浏览器自动清理本站数据</span>
        <span v-if="persistent" class="text-emerald-300">已启用持久存储</span>
        <button v-else class="text-sky-300 cursor-pointer" @click="requestPersistence">申请持久存储</button>
      </div>
      <p class="text-slate-400 text-[11px] leading-5">清除网站数据前请备份密钥或绑定漫游。脚本仅在你授权本站后才能自动恢复身份。</p>
    </div>
    <label class="block text-slate-300">贡献昵称（可选）
      <input v-model="nickname" maxlength="24" class="field" placeholder="例如：热心录播人" />
    </label>
    <div class="flex justify-end">
      <button class="rounded-lg px-4 py-2 bg-sky-600 hover:bg-sky-500 text-white font-semibold cursor-pointer" @click="saveName">保存昵称</button>
    </div>
    <details class="border-t border-slate-800 pt-3">
      <summary class="text-slate-300 cursor-pointer">高级设置 · 导入或切换身份</summary>
      <label class="block mt-3 text-slate-400">个人密钥
        <input v-model="input" class="field" type="password" autocomplete="off" placeholder="在此粘贴要导入的密钥，留空不会更换" />
      </label>
      <button class="action mt-2" @click="change('import')">确认导入密钥</button>
    </details>
    <p v-if="error" role="alert" class="text-rose-300">{{ error }}</p>
    <p v-else-if="notice" role="status" class="text-emerald-300">{{ notice }}</p>
  </fieldset>
</template>

<style scoped>
.action { padding: 0.45rem 0.65rem; border-radius: 0.5rem; background: #1e293b; color: #bae6fd; cursor: pointer; }
.action:hover { background: #334155; }
.field { display: block; width: 100%; margin-top: 0.4rem; background: #020617; color: #f1f5f9; border: 1px solid #334155; padding: 0.65rem; border-radius: 0.5rem; }
</style>
