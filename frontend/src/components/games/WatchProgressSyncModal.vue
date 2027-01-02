<script setup lang="ts">
import BaseModal from '../ui/BaseModal.vue'
import { computed, ref, shallowRef, watch } from 'vue'
import { Copy, Download, Upload, X, CheckCircle2, AlertCircle, ArrowLeftRight } from 'lucide-vue-next'
import {
  buildWatchExportPayload,
  encodeWatchShareCode,
  getWatchHistoryMap,
  importWatchProgressText,
  restoreBeforeWatchImport,
  type WatchExportPayload,
} from '../../utils/watchHistory'

const props = defineProps<{
  open: boolean
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'imported', count: number): void
}>()

const textValue = ref('')
const importMode = ref<'merge' | 'replace'>('merge')
const notice = ref<{ type: 'ok' | 'err'; text: string } | null>(null)
const formatMode = ref<'code' | 'json'>('code')
const undo = shallowRef<{
  backup: WatchExportPayload
  importedGames: ReturnType<typeof getWatchHistoryMap>
} | null>(null)

const summary = computed(() => {
  const map = getWatchHistoryMap()
  const games = Object.values(map)
  const segs = games.reduce((sum, g) => sum + g.watched_uuids.length + (g.last_segment_uuid && !g.watched_uuids.includes(g.last_segment_uuid) ? 1 : 0), 0)
  return { gamesCount: games.length, segsCount: segs }
})

function refreshExportText() {
  textValue.value =
    formatMode.value === 'code'
      ? encodeWatchShareCode()
      : JSON.stringify(buildWatchExportPayload(), null, 2)
}

watch(
  () => props.open,
  (isOpen) => {
    if (isOpen) {
      notice.value = null
      formatMode.value = 'code'
      importMode.value = 'merge'
      refreshExportText()
    }
  }
)

function switchFormat(mode: 'code' | 'json') {
  formatMode.value = mode
  notice.value = null
  refreshExportText()
}

async function copyText() {
  try {
    await navigator.clipboard.writeText(textValue.value)
    notice.value = {
      type: 'ok',
      text: formatMode.value === 'code' ? '已复制分享短码，可直接通过微信/备忘录发给另一台设备粘贴' : '已复制明文 JSON 到剪贴板',
    }
  } catch {
    notice.value = { type: 'err', text: '浏览器限制自动复制，请长按文本框全选复制' }
  }
}

function downloadJson() {
  const payload = JSON.stringify(buildWatchExportPayload(), null, 2)
  const blob = new Blob([payload], { type: 'application/json' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `watch-progress-${new Date().toISOString().slice(0, 10)}.json`
  a.click()
  URL.revokeObjectURL(url)
  notice.value = { type: 'ok', text: '已下载观看进度备份文件 (.json)' }
}

function handleFileUpload(ev: Event) {
  const input = ev.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  const reader = new FileReader()
  reader.onload = () => {
    textValue.value = String(reader.result || '')
    notice.value = { type: 'ok', text: '已读取备份文件内容，请点击右下角「确认导入」生效' }
  }
  reader.readAsText(file)
  input.value = ''
}

function applyImport() {
  try {
    const backup = importMode.value === 'replace' ? buildWatchExportPayload() : null
    const count = importWatchProgressText(textValue.value, importMode.value)
    undo.value = backup ? { backup, importedGames: getWatchHistoryMap() } : null
    notice.value = {
      type: 'ok',
      text: `导入成功：已${importMode.value === 'merge' ? '合并' : '覆盖恢复'} ${count} 款游戏的观看进度`,
    }
    emit('imported', count)
  } catch (e: any) {
    notice.value = { type: 'err', text: e?.message || '无法解析粘贴的进度内容，请检查是否复制完整' }
  }
}

function undoReplaceImport() {
  if (!undo.value) return
  try {
    restoreBeforeWatchImport(undo.value.backup, undo.value.importedGames)
    undo.value = null
    refreshExportText()
    notice.value = { type: 'ok', text: '已恢复覆盖前的观看记录' }
  } catch (e: any) {
    notice.value = { type: 'err', text: e?.message || '无法恢复覆盖前的观看记录' }
  }
}
</script>

<template>
  <Teleport to="body">
    <BaseModal
      v-if="open"
      label="导出 / 导入观看进度"
      class="bg-slate-950/80 backdrop-blur-sm"
      @close="emit('close')"
    >
      <div class="w-full max-w-lg rounded-2xl bg-slate-900 border border-slate-700/80 shadow-2xl overflow-hidden flex flex-col">
        <div class="px-4 py-3 border-b border-slate-800 flex items-center justify-between gap-2">
          <div class="flex items-center gap-2 text-sm font-bold text-slate-100">
            <ArrowLeftRight class="w-4 h-4 text-sky-400" />
            <span>导出 / 导入观看进度</span>
          </div>
          <button
            type="button"
            @click="emit('close')"
            class="w-7 h-7 rounded-lg text-slate-400 hover:text-white hover:bg-slate-800 flex items-center justify-center cursor-pointer"
            aria-label="关闭"
          >
            <X class="w-4 h-4" />
          </button>
        </div>

        <div class="p-4 space-y-3 max-h-[78vh] overflow-y-auto">
          <div class="px-3 py-2.5 rounded-xl bg-sky-500/10 border border-sky-400/25 text-xs text-slate-300 leading-relaxed">
            观看记录全部保存在当前设备本地（不上传服务器）。手机与电脑迁移时，推荐直接<strong class="text-sky-200">复制分享短码</strong>发给自己，在另一台设备粘贴并点「合并导入」即可。
          </div>

          <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
            <span class="text-slate-400">
              本地已存 <strong class="text-slate-100">{{ summary.gamesCount }}</strong> 款游戏 ·
              <strong class="text-emerald-300">{{ summary.segsCount }}</strong> 段记录
            </span>
            <div class="inline-flex bg-slate-950 border border-slate-800 rounded-lg p-0.5">
              <button
                type="button"
                @click="switchFormat('code')"
                class="px-2.5 py-1 rounded-md transition cursor-pointer"
                :class="formatMode === 'code' ? 'bg-slate-800 text-sky-300 font-semibold' : 'text-slate-400 hover:text-slate-200'"
              >
                分享短码
              </button>
              <button
                type="button"
                @click="switchFormat('json')"
                class="px-2.5 py-1 rounded-md transition cursor-pointer"
                :class="formatMode === 'json' ? 'bg-slate-800 text-sky-300 font-semibold' : 'text-slate-400 hover:text-slate-200'"
              >
                明文 JSON
              </button>
            </div>
          </div>

          <div class="flex flex-wrap items-center gap-2">
            <button
              type="button"
              @click="copyText"
              class="px-3 py-1.5 rounded-lg bg-sky-500/15 hover:bg-sky-500/25 border border-sky-400/40 text-sky-200 text-xs font-semibold inline-flex items-center gap-1.5 transition cursor-pointer"
            >
              <Copy class="w-3.5 h-3.5" />
              <span>{{ formatMode === 'code' ? '复制分享短码' : '复制 JSON' }}</span>
            </button>
            <button
              type="button"
              @click="downloadJson"
              class="px-3 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700 text-slate-200 text-xs font-medium inline-flex items-center gap-1.5 transition cursor-pointer"
            >
              <Download class="w-3.5 h-3.5" />
              <span>下载 .json</span>
            </button>
            <label
              class="px-3 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 border border-slate-700 text-slate-200 text-xs font-medium inline-flex items-center gap-1.5 transition cursor-pointer"
            >
              <Upload class="w-3.5 h-3.5" />
              <span>导入 .json 文件</span>
              <input type="file" accept="application/json,.json" class="hidden" @change="handleFileUpload" />
            </label>
          </div>

          <textarea
            v-model="textValue"
            rows="6"
            spellcheck="false"
            placeholder="在此粘贴另一台设备复制的 LYCO1:... 短码或 JSON 文本"
            class="w-full p-2.5 rounded-xl bg-slate-950 border border-slate-800 focus:border-sky-400 outline-none font-mono text-[11px] text-slate-200 resize-y"
          />

          <div
            v-if="notice"
            class="px-3 py-2 rounded-lg text-xs border flex items-start gap-1.5"
            :class="
              notice.type === 'ok'
                ? 'bg-emerald-950/60 border-emerald-500/40 text-emerald-200'
                : 'bg-rose-950/60 border-rose-500/40 text-rose-200'
            "
          >
            <CheckCircle2 v-if="notice.type === 'ok'" class="w-3.5 h-3.5 shrink-0 mt-0.5 text-emerald-400" />
            <AlertCircle v-else class="w-3.5 h-3.5 shrink-0 mt-0.5 text-rose-400" />
            <span>{{ notice.text }}</span>
          </div>

          <div class="flex flex-wrap items-center justify-between gap-2 pt-1">
            <div class="flex items-center gap-3 text-xs text-slate-300">
              <label class="inline-flex items-center gap-1.5 cursor-pointer">
                <input v-model="importMode" type="radio" value="merge" class="accent-sky-400" />
                <span>合并导入（保留已有）</span>
              </label>
              <label class="inline-flex items-center gap-1.5 cursor-pointer">
                <input v-model="importMode" type="radio" value="replace" class="accent-amber-400" />
                <span>覆盖导入</span>
              </label>
            </div>
            <button
              v-if="undo"
              type="button"
              @click="undoReplaceImport"
              class="px-3 py-1.5 rounded-lg border border-amber-700 text-amber-300 text-xs hover:bg-amber-950"
            >
              撤销上次覆盖
            </button>
            <button
              type="button"
              @click="applyImport"
              class="px-4 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold transition cursor-pointer"
            >
              确认导入
            </button>
          </div>
        </div>
      </div>
    </BaseModal>
  </Teleport>
</template>
