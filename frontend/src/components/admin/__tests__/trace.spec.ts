import { createApp, h, nextTick, ref, type App } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { monitorApi, type MonitorTrace, type OutboundCall, type TraceTarget } from '../../../api/monitor'
import TracePanel from '../monitoring/MonitorTrace.vue'
import { buildTimeline } from '../monitoring/trace'

const asOf = '2026-12-29T05:01:01.100001Z'
const empty: MonitorTrace = { as_of: asOf, calls: [], archive: [], truncated: false }
const active = {
  request_id: 'request-A', method: 'GET', route: '/sessions/:id', listener: 'public',
  started_at: '2026-12-29T05:01:00.100001Z', traffic: 'viewer', client: 'web',
} as const
const call: OutboundCall = {
  call_id: 'call-A', operation_id: 'operation-A', parent_request_id: active.request_id,
  provider: 'bilibili', method: 'GET', operation: 'video_view', traffic: 'viewer', attempt: 1,
  started_at: '2026-12-29T05:01:00.100501Z', finished_at: '2026-12-29T05:01:00.300501Z',
  duration_us: 200_000, status_code: 502, response_bytes: null, error_kind: 'provider',
}
const mixed: MonitorTrace = {
  ...empty, truncated: true,
  request: {
    ...active, client_tag: 'private-tag', finished_at: asOf, duration_us: 1_000_000, status_code: 200,
    response_bytes: 10, response_cache: 'miss', snapshot_cache: 'hit', database: { count: 3, total_us: 80 }, serialize_us: 0,
  },
  calls: [
    {
      ...call, call_id: 'call-B', attempt: 2, started_at: '2026-12-29T05:01:00.400001Z',
      finished_at: '2026-12-29T05:01:00.500001Z', duration_us: 100_000, status_code: 200, error_kind: undefined,
    },
    call,
  ],
  archive: [{
    event_id: 'archived', request_id: active.request_id, stream: 'outbound', operation_id: 'operation-B', attempt: 1,
    method: 'GET', traffic: 'viewer', provider: 'steam', operation: 'app_details', slow: false,
    finished_ms: Date.parse('2026-12-29T05:01:00.400Z'), expires_ms: Date.parse(asOf) + 1_000_000,
    duration_us: 200_000, status_code: null, error_kind: 'timeout', response_bytes: null,
    query_count: null, query_total_us: null, serialize_us: null,
  }],
}

describe('链路时间轴', () => {
  it('按微秒起点排列并行调用、留档和重试，同一操作共用编号', () => {
    const trace = buildTimeline(mixed)
    expect(trace.span).toBe(1_000_000)
    expect(trace.items.map(item => item.row.event_id)).toEqual(['request-A', 'call-A', 'archived', 'call-B'])
    expect(trace.items.map(item => item.offset)).toEqual([0, 500, 99_999, 300_000])
    expect(trace.items.map(item => item.group)).toEqual([undefined, 1, 2, 1])
    expect(trace.items[1].bar).toEqual({ left: '0.05%', width: '20%' })
    expect(trace.items[2].offset).toBeLessThan(trace.items[1].offset + trace.items[1].elapsed)
    expect(trace).toMatchObject({ calls: 3, retries: 1, errors: 2, archived: 1 })
  })

  it('只显示在途请求时按服务端快照时间计算，零跨度能绘制', () => {
    expect(buildTimeline({ ...empty, active }).span).toBe(1_000_000)
    const zero = buildTimeline({ ...empty, active, as_of: active.started_at })
    expect(zero.items[0].bar).toEqual({ left: '0%', width: '0%' })
  })
})

describe('链路面板', () => {
  const target = ref<TraceTarget>({ request_id: 'request-A' })
  const close = vi.fn()
  const root = document.createElement('div')
  let app: App
  async function settle() {
    await nextTick()
    await Promise.resolve()
    await nextTick()
  }

  async function mount() {
    document.body.append(root)
    target.value = { request_id: 'request-A' }
    app = createApp({ render: () => h(TracePanel, { target: target.value, onClose: close }) })
    app.mount(root)
    await settle()
  }

  afterEach(() => {
    app.unmount()
    root.remove()
  })

  it('展示快照、重试、截断和脱敏详情，Esc 与关闭按钮都能退出', async () => {
    const get = vi.spyOn(monitorApi, 'trace').mockResolvedValue(mixed)
    await mount()
    expect(get).toHaveBeenCalledWith({ request_id: 'request-A' }, expect.any(AbortSignal))
    expect(document.activeElement).toBe(root.querySelector('section'))
    expect(root.textContent).toContain('已截断')
    expect(root.textContent).toContain('外呼 3 次，其中重试 1 次')
    expect(root.textContent).toContain('错误 2 条')
    expect(root.textContent).not.toContain('private-tag')
    const summaries = root.querySelectorAll('summary')
    expect(summaries).toHaveLength(4)
    expect(summaries[1].textContent).toContain('502 provider')
    expect(summaries[2].textContent).toContain('留档')
    expect(summaries[2].textContent).toContain('无响应')
    expect(summaries[3].textContent).toContain('第 2 次')
    expect(root.textContent).toContain('SQL 累计 80 μs')
    expect(root.textContent).toContain('快照缓存 命中')
    summaries[1].dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    root.querySelector<HTMLButtonElement>('[aria-label="关闭链路"]')!.click()
    expect(close).toHaveBeenCalledTimes(2)
  })

  it('切换操作时取消旧请求并忽略延迟结果，刷新失败时保留当前快照', async () => {
    let finish!: (value: MonitorTrace) => void
    const get = vi.spyOn(monitorApi, 'trace')
      .mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
      .mockResolvedValueOnce({ ...empty, calls: [call] })
      .mockRejectedValueOnce(new Error('暂不可用'))
      .mockResolvedValueOnce(empty)
    await mount()
    target.value = { operation_id: 'operation-A' }
    await settle()
    expect(get.mock.calls[0][1]?.aborted).toBe(true)
    expect(get.mock.calls[1][0]).toEqual({ operation_id: 'operation-A' })
    finish(mixed)
    await settle()
    expect(root.textContent).toContain('video_view')
    expect(root.textContent).not.toContain('未找到父请求')
    expect(root.textContent).not.toContain('/sessions/:id')
    root.querySelector('button')!.click()
    await settle()
    expect(root.textContent).toContain('暂不可用')
    expect(root.textContent).toContain('已保留上次快照')
    expect(root.textContent).toContain('video_view')
    root.querySelector('button')!.click()
    await settle()
    expect(root.textContent).not.toContain('video_view')
    expect(root.textContent).toContain('未找到相关记录')
  })

  it('提示缺失父请求，刷新至在途状态，不将未完成请求标成错误', async () => {
    vi.spyOn(monitorApi, 'trace').mockResolvedValueOnce({ ...empty, calls: [call] }).mockResolvedValueOnce({ ...empty, active })
    await mount()
    expect(root.textContent).toContain('未找到父请求')
    root.querySelector('button')!.click()
    await settle()
    expect(root.textContent).toContain('处理中')
    expect(root.textContent).not.toContain('未找到父请求')
    expect(root.textContent).not.toContain('错误 1 条')
  })
})
