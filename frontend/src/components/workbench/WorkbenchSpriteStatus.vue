<script setup lang="ts">
import { Loader2 } from 'lucide-vue-next'
import type { VideoshotFetchDiagnostics } from '../../lib/biliBridge'
import { USERSCRIPT_INSTALL_URL } from '../../config/links'
import { buildBiliVideoLink, getBiliLinkTarget } from '../../utils/biliLink'

defineProps<{
  loading: boolean
  error: string
  hasTimeline: boolean
  hasFrames: boolean
  bridgeAvailable: boolean
  diagnostics: VideoshotFetchDiagnostics | null
  bvid?: string
}>()
const emit = defineEmits<{ retry: [] }>()
const biliTarget = getBiliLinkTarget()
</script>

<template>
  <!-- 加载状态 -->
  <div v-if="loading" class="py-20 text-center text-slate-400 flex flex-col items-center gap-2">
    <Loader2 class="w-7 h-7 animate-spin text-sky-400" />
    <span class="text-sm">正在加载全分P缩略图...</span>
  </div>

  <div v-else-if="error" class="p-8 rounded-2xl bg-rose-950/30 border border-rose-800/50 text-center text-sm text-rose-300">
    {{ error }}
  </div>

  <div
    v-else-if="hasTimeline && !hasFrames"
    class="p-8 rounded-2xl bg-slate-900/90 border border-slate-800 text-center space-y-3"
  >
    <template v-if="!bridgeAvailable">
      <p class="text-sm font-semibold text-slate-200">
        本场雪碧图暂未入库，需要油猴伴侣脚本首次拉取
      </p>
      <p class="text-xs text-slate-400">
        未检测到油猴伴侣脚本。安装并启用后拉取一次将自动缓存至站点，后续所有访客（含无油猴/手机端）均可直接秒开。
      </p>
      <div class="flex items-center justify-center gap-2 pt-1">
        <a
          :href="USERSCRIPT_INSTALL_URL"
          target="_blank"
          rel="noopener"
          class="px-3.5 py-1.5 rounded-lg bg-violet-600 hover:bg-violet-500 text-xs font-semibold text-white"
        >
          安装 / 更新油猴脚本
        </a>
        <button
          @click="emit('retry')"
          class="px-3.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-200 cursor-pointer"
        >
          重新检测
        </button>
      </div>
    </template>
    <template v-else-if="diagnostics?.rateLimited412">
      <p class="text-sm font-semibold text-amber-300">
        油猴已连接，但 B 站雪碧图接口触发临时风控 (HTTP 412)
      </p>
      <p class="text-xs text-slate-400">
        油猴伴侣脚本工作正常，但当前网络访问 B 站 <code class="text-slate-300">/x/player/videoshot</code> 被 B 站防火墙暂时拦截。可先打开一次 B 站原视频页或稍等片刻后点击「重新拉取」（拉通一次后会自动入库缓存，无需再次请求 B 站）。
      </p>
      <div class="flex items-center justify-center gap-2 pt-1">
        <a
          v-if="bvid"
          :href="buildBiliVideoLink({ bvid })"
          :target="biliTarget"
          rel="noopener"
          class="px-3.5 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-xs font-semibold text-white"
        >
          打开 B 站原视频页
        </a>
        <button
          @click="emit('retry')"
          class="px-3.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-200 cursor-pointer"
        >
          重新拉取
        </button>
      </div>
    </template>
    <template v-else-if="diagnostics?.lastError">
      <p class="text-sm font-semibold text-rose-300">
        油猴已连接，但拉取 B 站雪碧图失败
      </p>
      <p class="text-xs text-slate-400">
        失败原因：{{ diagnostics.lastError }}
      </p>
      <div class="flex items-center justify-center gap-2 pt-1">
        <button
          @click="emit('retry')"
          class="px-3.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-200 cursor-pointer"
        >
          重新拉取
        </button>
      </div>
    </template>
    <template v-else>
      <p class="text-sm font-semibold text-slate-200">
        该视频暂未生成 B 站雪碧图缩略图
      </p>
      <p class="text-xs text-slate-400">
        油猴脚本已连接并完成了拉取，但 B 站暂未返回该视频的分 P 缩略图数据。
      </p>
      <div class="flex items-center justify-center gap-2 pt-1">
        <button
          @click="emit('retry')"
          class="px-3.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-slate-200 cursor-pointer"
        >
          重新拉取
        </button>
      </div>
    </template>
  </div>

  <!-- 部分分P因 B 站 412 限流未加载完时的轻量补拉提示条 -->
  <div
    v-if="hasTimeline && hasFrames && diagnostics && diagnostics.failedParts > 0"
    class="px-3.5 py-2 rounded-xl bg-amber-950/35 border border-amber-500/35 flex flex-wrap items-center justify-between gap-2 text-xs text-amber-200"
  >
    <span>
      已加载 {{ diagnostics.okParts }}/{{ diagnostics.totalParts }} 个分 P 的雪碧图，其余 {{ diagnostics.failedParts }} 个分 P 因
      {{ diagnostics.rateLimited412 ? 'B 站临时风控 (HTTP 412)' : '请求失败' }}暂缺。
    </span>
    <button
      @click="emit('retry')"
      class="px-2.5 py-1 rounded-lg bg-amber-500/20 hover:bg-amber-500/30 border border-amber-400/40 text-amber-100 font-medium cursor-pointer"
    >
      仅补拉缺失分 P
    </button>
  </div>
</template>
