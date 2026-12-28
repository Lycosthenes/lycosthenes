<script setup lang="ts">
import type { TaskDiagnostics } from '../../api/admin'

defineProps<{ stats: TaskDiagnostics }>()

function duration(ms: number | null) {
  if (ms === null) return '—'
  if (ms >= 60_000) return (ms / 60_000).toFixed(1) + ' 分钟'
  if (ms >= 1000) return (ms / 1000).toFixed(1) + ' 秒'
  return ms.toFixed(2) + ' ms'
}

function percent(rate: number | null) {
  return rate === null ? '—' : (rate * 100).toFixed(1) + '%'
}
</script>

<template>
  <details class="rounded-2xl border border-slate-800 bg-slate-900 px-4 py-3 text-xs text-slate-400">
    <summary class="cursor-pointer text-sm font-semibold text-slate-200">
      运行诊断
      <span class="ml-2 text-xs font-normal text-slate-400">缓存命中率 {{ percent(stats.cache.hit_rate) }}</span>
    </summary>
    <div class="mt-3 grid gap-4 sm:grid-cols-2 xl:grid-cols-3 tabular-nums leading-6">
      <section>
        <h4 class="font-semibold text-slate-200">最近 24 小时的任务</h4>
        <p>AI 平均排队 {{ duration(stats.tasks_24h.ai.mean_queue_ms) }} · 执行 {{ duration(stats.tasks_24h.ai.mean_run_ms) }}</p>
        <p>AI 成功 {{ stats.tasks_24h.ai.done }} 次 · 失败 {{ stats.tasks_24h.ai.failed }} 次，其中中断 {{ stats.tasks_24h.ai.interrupted }} 次</p>
        <p>同步平均耗时 {{ duration(stats.tasks_24h.sync.mean_run_ms) }} · 失败率 {{ percent(stats.tasks_24h.sync.failure_rate) }}</p>
        <p>同步成功 {{ stats.tasks_24h.sync.done }} 次 · 失败 {{ stats.tasks_24h.sync.failed }} 次，其中中断 {{ stats.tasks_24h.sync.interrupted }} 次</p>
      </section>
      <section>
        <h4 class="font-semibold text-slate-200">响应缓存与场次列表</h4>
        <p>缓存 {{ stats.cache.entries }} / {{ stats.cache.max_entries }} 条 · {{ (stats.cache.bytes / 1048576).toFixed(1) }} / {{ stats.cache.max_bytes / 1048576 }} MiB</p>
        <p>场次快照构建 {{ stats.cache.session_builds }} 次 · 失败 {{ stats.cache.session_build_failures }} 次</p>
        <p>命中 P95 {{ duration(stats.sessions_hit.p95_ms) }}（最近 {{ stats.sessions_hit.samples }} 次）</p>
        <p>未命中 P95 {{ duration(stats.sessions_miss.p95_ms) }}（最近 {{ stats.sessions_miss.samples }} 次）</p>
      </section>
      <section>
        <h4 class="font-semibold text-slate-200">数据库 · {{ stats.db_driver }}</h4>
        <p>连接池等待 {{ stats.pool.wait_count }} 次 · 共 {{ duration(stats.pool.wait_ms) }}</p>
        <template v-if="stats.queries.enabled">
          <p>超过 {{ duration(stats.queries.slow_threshold_ms) }} 的查询 {{ stats.queries.slow_count }} 次 · 共 {{ duration(stats.queries.slow_total_ms) }}</p>
          <template v-if="stats.db_driver === 'sqlite'">
            <p>写入冲突 · BUSY {{ stats.queries.sqlite_busy_count }} 次 · LOCKED {{ stats.queries.sqlite_locked_count }} 次</p>
            <p>冲突失败的语句共耗时 {{ duration(stats.queries.sqlite_contention_total_ms) }}</p>
          </template>
        </template>
      </section>
    </div>
    <p class="mt-3 border-t border-slate-800 pt-2">任务统计每 30 秒刷新，失败率不含主动取消。缓存和数据库计数从本次启动开始累计。无样本时显示「—」。</p>
  </details>
</template>
