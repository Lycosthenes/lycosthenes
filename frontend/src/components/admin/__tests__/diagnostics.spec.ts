import { createApp } from 'vue'
import { describe, expect, it } from 'vitest'
import type { TaskDiagnostics } from '../../../api/admin'
import AdminTaskDiagnostics from '../AdminTaskDiagnostics.vue'

function render(driver: string) {
  const empty = {
    done: 0, failed: 0, interrupted: 0, canceled: 0,
    failure_rate: null, mean_run_ms: null, mean_queue_ms: null,
  }
  const stats: TaskDiagnostics = {
    db_driver: driver,
    tasks_24h: {
      as_of: new Date().toISOString(),
      ai: empty,
      sync: { ...empty, done: 3, failed: 1, interrupted: 1, failure_rate: 0.25, mean_run_ms: 1500 },
    },
    cache: {
      hit_rate: 0.875, hits: 7, misses: 1, evictions: 0, entries: 1, max_entries: 256,
      bytes: 1024, max_bytes: 16777216, session_builds: 1, session_build_failures: 0,
    },
    sessions_hit: { samples: 7, p95_ms: 0.55 },
    sessions_miss: { samples: 0, p95_ms: null },
    queries: {
      enabled: true, slow_threshold_ms: 1000, slow_count: 1, slow_total_ms: 2500,
      sqlite_busy_count: 2, sqlite_locked_count: 1, sqlite_contention_total_ms: 300,
    },
    pool: { in_use: 1, idle: 1, wait_count: 5, wait_ms: 150 },
  }
  const root = document.createElement('div')
  const app = createApp(AdminTaskDiagnostics, { stats })
  app.mount(root)
  const content = root.textContent
  app.unmount()
  return content
}

describe('task diagnostics', () => {
  it('distinguishes missing samples from zero and reports rates and durations', () => {
    const content = render('sqlite')
    expect(content).toContain('缓存命中率 87.5%')
    expect(content).toContain('未命中 P95 —')
    expect(content).toContain('同步平均耗时 1.5 秒 · 失败率 25.0%')
    expect(content).toContain('BUSY 2 次 · LOCKED 1 次')
  })

  it('only displays SQLite contention for SQLite', () => {
    const content = render('postgres')
    expect(content).toContain('连接池等待 5 次')
    expect(content).not.toContain('BUSY')
  })
})
