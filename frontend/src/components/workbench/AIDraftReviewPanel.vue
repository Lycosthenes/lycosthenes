<script setup lang="ts">
import { Bot, Check, CheckCheck, Loader2, Wand2, X } from 'lucide-vue-next'
import type { AIAnalysisJob, AIDraftSegment, AIStatusInfo } from '../../api/client'
import { formatTimestamp } from '../../utils/format'

const props = defineProps<{
  aiJob: AIAnalysisJob
  aiStatus: AIStatusInfo | null
  pendingDrafts: AIDraftSegment[]
  highConfPendingDrafts: AIDraftSegment[]
  isAIRunning: boolean
  adoptingAI: boolean
  adminEnabled?: boolean
}>()

const emit = defineEmits<{
  (e: 'adopt', draftIds?: string[], minConfidence?: number): void
  (e: 'dismiss', draftId: string): void
  (e: 'pick-game', draft: AIDraftSegment): void
  (e: 'load-editor', draft: AIDraftSegment): void
  (e: 'rerun-ai'): void
  (e: 'close'): void
}>()

function isDraftUnconfirmed(d: AIDraftSegment): boolean {
  if (d.matched_game_id && d.matched_game_id > 0) return false
  if (d.match_source === 'unconfirmed') return true
  const nm = (d.suggested_name || d.game_name || '').toLowerCase()
  return nm.includes('待确认') || nm.startsWith('未知游戏') || nm.startsWith('未知片段')
}

function confidenceBadgeClass(conf: number): string {
  if (conf >= 80) return 'bg-emerald-500/15 border-emerald-500/40 text-emerald-300'
  if (conf >= 60) return 'bg-amber-500/15 border-amber-500/40 text-amber-300'
  return 'bg-rose-500/15 border-rose-500/40 text-rose-300'
}
</script>

<template>
  <div
    class="rounded-2xl bg-slate-900/95 border border-violet-500/35 p-4 space-y-3.5 shadow-xl"
  >
    <div class="flex flex-wrap items-center justify-between gap-2.5">
      <div class="flex items-center gap-2">
        <Bot class="w-4 h-4 text-violet-400" />
        <span class="text-sm font-bold text-white">自动分段结果</span>
        <span class="px-2 py-0.5 rounded-full bg-violet-500/15 border border-violet-500/30 text-[11px] font-mono text-violet-200">
          {{ props.aiJob.drafts?.length || 0 }} 段
        </span>
      </div>

      <div class="flex flex-wrap items-center gap-2">
        <template v-if="props.adminEnabled">
          <button
            v-if="props.pendingDrafts.length > 0"
            @click="emit('adopt')"
            :disabled="props.adoptingAI"
            class="px-3.5 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-xs font-semibold text-white inline-flex items-center gap-1.5 cursor-pointer"
          >
            <Loader2 v-if="props.adoptingAI" class="w-3.5 h-3.5 animate-spin" />
            <CheckCheck v-else class="w-3.5 h-3.5" />
            <span>{{ props.adoptingAI ? '入库中...' : `采纳全部 (${props.pendingDrafts.length})` }}</span>
          </button>

          <button
            v-if="
              props.pendingDrafts.length > 0 &&
              props.highConfPendingDrafts.length > 0 &&
              props.highConfPendingDrafts.length < props.pendingDrafts.length
            "
            @click="emit('adopt', undefined, 75)"
            :disabled="props.adoptingAI"
            class="px-2.5 py-1.5 rounded-lg bg-sky-600/20 border border-sky-500/40 hover:bg-sky-600/30 text-xs text-sky-200 cursor-pointer"
          >
            采纳高置信 ({{ props.highConfPendingDrafts.length }})
          </button>

          <button
            @click="emit('rerun-ai')"
            :disabled="props.isAIRunning"
            class="px-2.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 disabled:opacity-50 text-xs text-slate-200 inline-flex items-center gap-1 cursor-pointer"
          >
            <Wand2 class="w-3.5 h-3.5 text-violet-300" />
            <span>AI 重跑</span>
          </button>
        </template>

        <button
          @click="emit('close')"
          class="p-1.5 rounded-lg text-slate-400 hover:text-white hover:bg-slate-800 cursor-pointer"
          title="收起"
        >
          <X class="w-4 h-4" />
        </button>
      </div>
    </div>

    <div v-if="props.aiJob.status === 'queued' || props.aiJob.status === 'canceled'" class="py-1 text-xs text-slate-200">
      {{ props.aiJob.stage || (props.aiJob.status === 'queued' ? 'AI 分析排队中' : 'AI 分析已取消') }}
    </div>
    <div v-else-if="props.aiJob.status === 'running'" class="space-y-1.5 py-1">
      <div class="flex items-center justify-between text-xs text-violet-200">
        <span class="inline-flex items-center gap-2">
          <Loader2 class="w-3.5 h-3.5 animate-spin text-violet-400" />
          {{ props.aiJob.stage || '正在分析...' }}
        </span>
        <span class="font-mono font-bold">{{ props.aiJob.progress }}%</span>
      </div>
      <div class="h-1.5 rounded-full bg-slate-950 overflow-hidden border border-slate-800">
        <div
          class="h-full bg-gradient-to-r from-violet-500 to-sky-400 transition-all duration-500"
          :style="{ width: `${Math.max(8, props.aiJob.progress)}%` }"
        />
      </div>
    </div>

    <!-- 失败提示 -->
    <div
      v-else-if="props.aiJob.status === 'failed'"
      class="p-3 rounded-xl bg-rose-950/50 border border-rose-500/40 text-xs text-rose-200"
    >
      分析未完成：{{ props.aiJob.error_msg || '未知错误' }}
    </div>

    <!-- 精简分段卡片清单 -->
    <div v-else-if="props.aiJob.drafts && props.aiJob.drafts.length > 0" class="grid grid-cols-1 lg:grid-cols-2 gap-2.5">
      <div
        v-for="draft in props.aiJob.drafts"
        :key="draft.id"
        class="p-3 rounded-xl border transition flex items-center justify-between gap-3"
        :class="
          draft.status === 'adopted'
            ? 'bg-emerald-950/15 border-emerald-500/30 opacity-75'
            : draft.status === 'dismissed'
              ? 'bg-slate-950/40 border-slate-800/60 opacity-45'
              : isDraftUnconfirmed(draft)
                ? 'bg-amber-950/15 border-amber-500/40 hover:border-amber-400'
                : 'bg-slate-950/80 border-slate-800 hover:border-violet-500/45'
        "
      >
        <div class="flex items-center gap-3 min-w-0">
          <img
            v-if="draft.matched_game?.header_image || draft.suggested_header_image"
            :src="draft.matched_game?.header_image || draft.suggested_header_image"
            @error="(e) => { const img = e.target as HTMLImageElement; img.style.display = 'none' }"
            class="w-20 h-10 object-cover rounded-lg shrink-0 bg-slate-800"
          />
          <div
            v-else
            class="w-20 h-10 rounded-lg shrink-0 flex items-center justify-center text-[11px] font-bold text-white"
            :style="{ backgroundColor: draft.matched_game?.color || '#7c3aed' }"
          >
            {{ draft.kind === 'category' ? '环节' : '待认' }}
          </div>

          <div class="min-w-0 space-y-0.5">
            <div class="flex items-center gap-1.5">
              <span class="text-sm font-bold text-slate-100 truncate">
                {{ draft.matched_game?.name || draft.suggested_name || draft.game_name }}
              </span>
              <span
                v-if="draft.sub_tag"
                class="px-1.5 py-0.2 rounded bg-sky-500/15 text-[10px] text-sky-300 shrink-0"
              >
                #{{ draft.sub_tag }}
              </span>
              <span
                class="px-1.5 py-0.2 rounded border text-[10px] font-mono shrink-0"
                :class="confidenceBadgeClass(draft.confidence)"
              >
                {{ draft.confidence }}%
              </span>
            </div>

            <div class="flex items-center gap-2 text-[11px] text-slate-400">
              <span class="font-mono text-sky-300">
                {{ formatTimestamp(draft.start_time) }} ~ {{ formatTimestamp(draft.end_time) }}
              </span>
              <span>{{ Math.max(1, Math.round((draft.end_time - draft.start_time) / 60)) }}m</span>
              <span v-if="draft.status === 'adopted'" class="text-emerald-400 inline-flex items-center gap-0.5">
                <Check class="w-3 h-3" /> 已入库
              </span>
              <span v-else-if="draft.status === 'dismissed'" class="text-slate-500">已忽略</span>
            </div>
          </div>
        </div>

        <div v-if="draft.status === 'pending'" class="flex items-center gap-1.5 shrink-0">
          <button
            v-if="props.adminEnabled"
            @click="emit('pick-game', draft)"
            class="px-2 py-1 rounded-lg text-[11px] font-medium cursor-pointer"
            :class="
              isDraftUnconfirmed(draft)
                ? 'bg-amber-500 hover:bg-amber-400 text-slate-950 font-bold'
                : 'bg-slate-800 hover:bg-slate-700 text-slate-200'
            "
          >
            {{ isDraftUnconfirmed(draft) ? '指定' : '换游戏' }}
          </button>
          <button
            @click="emit('load-editor', draft)"
            class="px-2 py-1 rounded-lg bg-slate-800 hover:bg-sky-600/30 border border-slate-700 hover:border-sky-500/50 text-[11px] text-sky-300 cursor-pointer"
            title="将起止时间与游戏载入下方打标栏微调"
          >
            微调
          </button>
          <template v-if="props.adminEnabled">
            <button
              @click="emit('dismiss', draft.id)"
              class="px-2 py-1 rounded-lg bg-slate-900 hover:bg-rose-950/60 text-[11px] text-slate-400 hover:text-rose-300 cursor-pointer"
            >
              忽略
            </button>
            <button
              @click="emit('adopt', [draft.id])"
              :disabled="props.adoptingAI || isDraftUnconfirmed(draft)"
              class="px-2.5 py-1 rounded-lg bg-emerald-600/25 hover:bg-emerald-600/40 disabled:opacity-40 border border-emerald-500/40 text-[11px] font-semibold text-emerald-200 cursor-pointer disabled:cursor-not-allowed"
            >
              采纳
            </button>
          </template>
        </div>
      </div>
    </div>

    <div v-else class="text-xs text-slate-400 py-1">
      暂无分段草稿。
    </div>
  </div>
</template>
