import { createApp, nextTick, type App } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { MonitorStats, MonitorVisits, RequestRecord } from '../../../api/monitor'
import { exportVisits } from '../monitoring/visitDisplay'
import AdminMonitor from '../AdminMonitor.vue'
import { exportRows, localTime, toRow } from '../monitoring/records'

const record: RequestRecord = {
  request_id: 'request-A', started_at: '2026-10-01T00:00:00Z', finished_at: '2026-10-01T00:00:01Z',
  traffic: 'viewer', listener: 'public', method: 'GET', route: '/sessions/:id',
  client: 'web', client_tag: 'temporary', duration_us: 1_000_000,
  status_code: 200, response_bytes: 0, target: { session_id: 12 },
  response_cache: 'miss', snapshot_cache: 'hit', database: { count: 0, total_us: 0 }, serialize_us: null,
}
const empty: MonitorStats = {
  count: 0, qps: 0, failures: 0, failure_rate: null, slow: 0, status_1xx: 0, status_2xx: 0,
  status_3xx: 0, status_4xx: 0, status_5xx: 0, no_response: 0, mean_ms: null,
  p95_ms: null, p99_ms: null, max_ms: null, cache_hit_rate: null, snapshot_hit_rate: null,
  response_bytes: 0, measured_sizes: 0, retries: 0,
}

const emptyVisits: MonitorVisits = {
  as_of: '2026-10-01T00:00:00Z', period_sec: 3600, trend: [], games: [], sessions: [],
  summary: { page_views: 0, game_opens: 0, replay_opens: 0, version_selects: 0, official: 0, clean: 0, danmaku: 0 },
}

function page(items: unknown[], sequence = '0') {
  return {
    items, next_cursor: { boot_id: 'boot-A', stream: 'inbound', sequence },
    reset: false, overwritten: 0, dropped_total: 0, has_more: false,
  }
}
function response(body: unknown) {
  return { ok: true, json: async () => body }
}

describe('admin request monitoring', () => {
  const root = document.createElement('div')
  const fetchMock = vi.fn()
  let app: App | undefined
  let hidden = false

  async function tick(ms = 0) {
    await nextTick()
    await vi.advanceTimersByTimeAsync(ms)
    await nextTick()
  }
  async function mount() {
    app = createApp(AdminMonitor, { reloadNonce: 0 })
    app.mount(root)
    await tick()
  }
  async function click(label: string) {
    const button = [...root.querySelectorAll('button')].find(el => el.textContent?.includes(label))
    expect(button, label).toBeDefined()
    button!.click()
    await tick()
  }
  function lastURL() {
    return new URL(fetchMock.mock.lastCall![0], 'https://example.invalid')
  }

  beforeEach(() => {
    vi.useFakeTimers()
    hidden = false
    vi.spyOn(document, 'hidden', 'get').mockImplementation(() => hidden)
    fetchMock.mockReset().mockResolvedValue(response(page([])))
    vi.stubGlobal('fetch', fetchMock)
  })
  afterEach(() => {
    app?.unmount()
    app = undefined
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  it('reads recent viewer events, advances a uint64 cursor on empty pages and clears stale rows on reset', async () => {
    fetchMock.mockResolvedValueOnce(response(page([record], '9007199254740993')))
      .mockResolvedValueOnce(response({ ...page([], '9007199254740995'), has_more: true, overwritten: 5, dropped_total: 3 }))
      .mockResolvedValueOnce(response({ ...page([{ ...record, route: '/new' }], '1'), reset: true }))
    await mount()
    expect(lastURL().pathname).toBe('/api/v1/admin/monitor/requests')
    expect(lastURL().searchParams.get('traffic')).toBe('viewer')
    const init = fetchMock.mock.calls[0][1]
    expect(init.headers.get('X-Lyco-Client')).toBe('admin')
    expect(init.cache).toBe('no-store')
    expect(root.textContent).toContain('/sessions/:id')
    await tick(2000)
    expect(lastURL().searchParams.get('stream')).toBe('inbound')
    expect(lastURL().searchParams.get('sequence')).toBe('9007199254740993')
    expect(root.textContent).toContain('覆盖 5 条')
    expect(root.textContent).toContain('丢弃 3 条')
    await tick(100)
    expect(lastURL().searchParams.get('sequence')).toBe('9007199254740995')
    expect(root.textContent).toContain('已清空旧记录')
    expect(root.textContent).toContain('/new')
    expect(root.textContent).not.toContain('/sessions/:id')
    expect(root.textContent).not.toContain('覆盖 5 条')
  })

  it('updates local proxy alerts and recovery on empty live pages without extra polling', async () => {
    const failure = { failed_since: record.started_at, checked_at: record.finished_at }
    const recovered = { checked_at: '2026-10-01T00:03:00Z', recovered_at: '2026-10-01T00:02:00Z' }
    fetchMock.mockResolvedValueOnce(response({
      ...page([]), proxy_health: { ...failure, state: 'suspect', consecutive_failures: 1 },
    })).mockResolvedValueOnce(response({
      ...page([]), proxy_health: { ...failure, state: 'down', consecutive_failures: 3 },
    })).mockResolvedValueOnce(response({
      ...page([]), reset: true, proxy_health: { ...recovered, state: 'up', consecutive_failures: 0 },
    }))
    await mount()
    expect(root.textContent).toContain('本机出站代理 TCP 端口复检中')
    expect(root.querySelector('[role="alert"]')).toBeNull()
    await tick(2000)
    expect(root.querySelector('[role="alert"]')?.textContent).toContain('TCP 端口不可用')
    expect(root.textContent).toContain('连续失败 3 次')
    expect(root.textContent).toContain(localTime(failure.failed_since))
    await click('外部调用')
    expect(root.querySelector('[role="alert"]')).toBeNull()
    expect(root.textContent).toContain('TCP 端口可连接')
    expect(root.textContent).toContain('最近恢复 ' + localTime(recovered.recovered_at))
    expect(root.textContent).toContain('检测于 ' + localTime(recovered.checked_at))
    expect(root.textContent).not.toContain('连续失败')
    await tick(2000)
    expect(root.textContent).not.toContain('本机出站代理')
    expect(fetchMock).toHaveBeenCalledTimes(4)
  })

  it('stops timers while paused, hidden or unmounted and restarts filters without the previous cursor', async () => {
    await mount()
    await click('暂停')
    await tick(10000)
    expect(fetchMock).toHaveBeenCalledTimes(1)
    await click('刷新')
    expect(lastURL().searchParams.get('sequence')).toBe('0')
    await tick(3000)
    expect(fetchMock).toHaveBeenCalledTimes(2)
    await click('继续')
    hidden = true
    document.dispatchEvent(new Event('visibilitychange'))
    await tick(10000)
    expect(fetchMock).toHaveBeenCalledTimes(3)
    hidden = false
    document.dispatchEvent(new Event('visibilitychange'))
    await tick()
    expect(fetchMock).toHaveBeenCalledTimes(4)
    const input = root.querySelector<HTMLInputElement>('[aria-label="搜索监控记录"]')!
    input.value = 'a & b'
    input.dispatchEvent(new Event('input'))
    await tick(350)
    expect(lastURL().searchParams.get('q')).toBe('a & b')
    expect(lastURL().searchParams.has('sequence')).toBe(false)
    app!.unmount()
    app = undefined
    await tick(8000)
    expect(fetchMock).toHaveBeenCalledTimes(5)
  })

  it('ignores responses arriving after changing views and keeps the last snapshot on errors', async () => {
    let finish!: (value: unknown) => void
    fetchMock.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
      .mockResolvedValueOnce(response({ total: 1, items: [{ ...record, route: '/active' }] }))
      .mockResolvedValueOnce({ ok: false, json: async () => ({ error: '暂不可用' }) })
    await mount()
    await click('在途请求')
    expect(fetchMock.mock.calls[0][1].signal.aborted).toBe(true)
    finish(response(page([record])))
    await tick()
    expect(root.textContent).toContain('/active')
    expect(root.textContent).not.toContain('/sessions/:id')
    await tick(2000)
    expect(root.textContent).toContain('暂不可用')
    expect(root.textContent).toContain('/active')
  })

  it('links an inbound request to a retried operation and its parent using separate stream cursors', async () => {
    fetchMock.mockResolvedValueOnce(response(page([record])))
      .mockResolvedValueOnce(response(page([{
        call_id: 'call-A', operation_id: 'op-A', attempt: 2, parent_request_id: record.request_id,
        started_at: record.started_at, finished_at: record.finished_at, traffic: 'viewer', provider: 'bilibili',
        method: 'GET', operation: 'video_view', duration_us: 400, status_code: null, response_bytes: null,
      }])))
    await mount()
    root.querySelector<HTMLButtonElement>('tbody button')!.click()
    await tick()
    expect(root.textContent).toContain('SQL 次数 0')
    expect(root.textContent).toContain('序列化 —')
    expect(root.textContent).toContain('快照缓存 命中')
    expect(root.textContent).toContain('场次 #12')
    await click('查关联外呼')
    expect(lastURL().pathname).toContain('/calls')
    expect(lastURL().searchParams.get('q')).toBe(record.request_id)
    expect(lastURL().searchParams.has('sequence')).toBe(false)
    expect(root.textContent).toContain('第 2 次')
    expect(root.textContent).toContain('无响应')
    root.querySelector<HTMLButtonElement>('tbody button')!.click()
    await tick()
    expect(root.textContent).toContain('op-A')
    await click('查父请求')
    expect(lastURL().pathname).toContain('/requests')
    expect(lastURL().searchParams.get('q')).toBe(record.request_id)
  })

  it('opens a trace alongside the original list and can switch to an exact operation ID', async () => {
    const id = 'e32bbe6c-3518-4818-b321-02ce142fcaea'
    const trace = { as_of: record.finished_at, calls: [], archive: [], truncated: false }
    fetchMock.mockResolvedValueOnce(response(page([{ ...record, request_id: id }])))
      .mockResolvedValueOnce(response({ ...trace, request: record }))
    await mount()
    await click('查看链路')
    expect(lastURL().pathname).toContain('/monitor/trace')
    expect(lastURL().search).toBe('?request_id=' + id)
    expect(root.querySelector('#monitor-trace')?.textContent).toContain('SQL 次数 0')
    expect(root.querySelector('tbody')?.textContent).toContain('场次 #12')
    await click('关闭')
    expect(root.querySelector('#monitor-trace')).toBeNull()
    const input = root.querySelector<HTMLInputElement>('[aria-label="搜索监控记录"]')!
    input.value = id
    input.dispatchEvent(new Event('input'))
    await tick(350)
    fetchMock.mockResolvedValueOnce(response(trace))
    await click('按操作 ID 查重试')
    expect(lastURL().search).toBe('?operation_id=' + id)
    expect(root.textContent).toContain('未找到相关记录')
    await click('外部调用')
    expect(root.querySelector('#monitor-trace')).toBeNull()
  })

  it('keeps archive filters across pages and suspends polling until returning to the latest page', async () => {
    const row = {
      event_id: 'e32bbe6c-3518-4818-b321-02ce142fcaea', finished_ms: 1700000000123,
      stream: 'outbound', traffic: 'viewer', provider: 'cdn', operation: 'cover', method: 'GET',
      status_code: 503, duration_us: 13_000, slow: false,
    }
    const first = { items: [row], has_more: true }
    const second = { items: [{ ...row, status_code: 502 }], has_more: false }
    await mount()
    fetchMock.mockResolvedValue(response(first))
    await click('慢请求与错误')
    const range = root.querySelector<HTMLSelectElement>('[aria-label="时间范围"]')!
    range.value = '30d'
    range.dispatchEvent(new Event('change'))
    const status = root.querySelector<HTMLInputElement>('[aria-label="状态码"]')!
    status.value = '5xx'
    status.dispatchEvent(new Event('input'))
    await tick()
    fetchMock.mockResolvedValueOnce(response(second))
    await click('下一页')
    const filters = lastURL().searchParams
    expect(filters.get('before_ms')).toBe('1700000000123')
    expect(filters.get('before_id')).toBe(row.event_id)
    expect(filters.get('range')).toBe('30d')
    expect(filters.get('status')).toBe('5xx')
    expect(root.textContent).toContain('第 2 页')
    const n = fetchMock.mock.calls.length
    await tick(25000)
    expect(fetchMock).toHaveBeenCalledTimes(n)
    fetchMock.mockResolvedValueOnce({ ok: false, json: async () => ({ error: '查询失败' }) })
    await click('上一页')
    expect(root.textContent).toContain('第 2 页')
    expect(root.textContent).toContain('502')
    await click('回到最新')
    expect(lastURL().searchParams.has('before_id')).toBe(false)
    expect(root.textContent).toContain('第 1 页')
    await tick(10000)
    expect(fetchMock).toHaveBeenCalledTimes(n + 3)
    await click('下一页')
    status.value = '429'
    status.dispatchEvent(new Event('input'))
    await tick()
    expect(lastURL().searchParams.has('before_ms')).toBe(false)
    expect(root.textContent).toContain('第 1 页')
  })

  it('drills down from a ranked provider to its archive with the same time range and direction', async () => {
    const stats = { ...empty, count: 2, failures: 1 }
    await mount()
    fetchMock.mockResolvedValue(response({
      summary: stats, trend: [], period_sec: 3600, current_qps: 0,
      routes: [{ ...stats, method: 'GET', operation: 'cover', provider: 'cdn' }],
    }))
    await click('流量与排行')
    const stream = root.querySelector<HTMLSelectElement>('[aria-label="流向"]')!
    stream.value = 'outbound'
    stream.dispatchEvent(new Event('change'))
    const range = root.querySelector<HTMLSelectElement>('[aria-label="时间范围"]')!
    range.value = '7d'
    range.dispatchEvent(new Event('change'))
    await tick()
    fetchMock.mockResolvedValue(response({ items: [], has_more: false }))
    await click('查慢请求与错误')
    expect(lastURL().pathname).toContain('/exceptions')
    expect(Object.fromEntries(lastURL().searchParams)).toMatchObject({
      stream: 'outbound', traffic: 'all', range: '7d', method: 'GET', operation: 'cover', provider: 'cdn',
    })
    const direction = root.querySelector<HTMLSelectElement>('[aria-label="流向"]')!
    direction.value = 'inbound'
    direction.dispatchEvent(new Event('change'))
    await tick()
    expect(lastURL().searchParams.has('provider')).toBe(false)
  })

  it('reads historical exceptions and distinguishes missing statistics from zero', async () => {
    fetchMock.mockResolvedValueOnce(response(page([])))
      .mockResolvedValueOnce(response({ items: [{
        event_id: 'e1', finished_ms: 1700000000000, stream: 'inbound', traffic: 'viewer',
        operation: '/slow', status_code: 429, error_kind: 'rate_limit', method: 'GET', duration_us: 1000001, slow: true,
      }] }))
      .mockResolvedValueOnce(response({
        summary: empty, trend: [], routes: [], period_sec: 60, current_qps: 0,
        in_flight: 0, flush_failed: true, archive_dropped: 9, dropped_total: 0,
      }))
    await mount()
    await click('慢请求与错误')
    expect(lastURL().searchParams.get('stream')).toBe('all')
    expect(root.textContent).toContain('429 rate_limit')
    await click('流量与排行')
    expect(lastURL().searchParams.get('stream')).toBe('inbound')
    expect(lastURL().searchParams.get('traffic')).toBe('viewer')
    expect(root.textContent).toContain('写入失败')
    expect(root.textContent).toContain('留档累计丢弃 9 条')
    expect(root.textContent).toContain('P99 估算 —')
    expect(root.textContent).toContain('该时段暂无样本')
    expect(root.textContent).not.toMatch(/NaN|Infinity/)
  })

  it('shows populated charts, sorts route statistics and jumps into the live stream with the selected route', async () => {
    const stats = { ...empty, count: 12, p95_ms: 35, failure_rate: 0.25, snapshot_hit_rate: 0.75 }
    fetchMock.mockResolvedValueOnce(response(page([])))
      .mockResolvedValueOnce(response({
        summary: stats, trend: [{ ...stats, start_unix: 1700000000 }], period_sec: 60,
        current_qps: 1.2, in_flight: 1, flush_failed: false, archive_dropped: 0, dropped_total: 0,
        routes: [
          { ...stats, count: 10, method: 'GET', operation: '/primary' },
          { ...stats, count: 2, method: 'POST', operation: '/secondary', p95_ms: 75 },
        ],
      }))
    await mount()
    await click('流量与排行')
    expect(root.textContent).toContain('快照命中率 75.0%')
    expect(root.textContent).toContain('25.0%')
    expect(root.textContent).toContain('峰值 12')
    expect(root.querySelector('tbody tr')?.textContent).toContain('/primary')
    const select = root.querySelector<HTMLSelectElement>('[aria-label="排行指标"]')!
    select.value = 'p95_ms'
    select.dispatchEvent(new Event('change'))
    await tick()
    expect(root.querySelector('tbody tr')?.textContent).toContain('/secondary')
    await click('/secondary')
    expect(lastURL().pathname).toContain('/requests')
    expect(lastURL().searchParams.get('operation')).toBe('/secondary')
    expect(lastURL().searchParams.get('method')).toBe('POST')
  })

  it('switches between telemetry requests and anonymous visits with only a time filter', async () => {
    await mount()
    const traffic = root.querySelector<HTMLSelectElement>('[aria-label="流量类型"]')!
    expect(traffic.textContent).toContain('统计上报')
    traffic.value = 'telemetry'
    traffic.dispatchEvent(new Event('change'))
    await tick()
    expect(lastURL().searchParams.get('traffic')).toBe('telemetry')

    fetchMock.mockResolvedValue(response(emptyVisits))
    await click('访问行为')
    expect(lastURL().pathname).toBe('/api/v1/admin/monitor/visits')
    expect(lastURL().search).toBe('?range=24h')
    expect(root.textContent).toContain('该时段暂无访问行为')
    expect(root.textContent).toContain('网页匿名上报')
    expect(root.textContent).not.toContain('导出脱敏')
    expect(root.textContent).not.toContain('点击行')
    expect(root.querySelectorAll('select')).toHaveLength(1)
    const range = root.querySelector<HTMLSelectElement>('[aria-label="时间范围"]')!
    range.value = '7d'
    range.dispatchEvent(new Event('change'))
    await tick()
    expect(lastURL().search).toBe('?range=7d')
    await click('重置筛选')
    expect(lastURL().search).toBe('?range=24h')
    fetchMock.mockResolvedValue(response(page([])))
    await click('实时请求')
    expect(lastURL().searchParams.get('traffic')).toBe('viewer')
  })

  it('plots visits, ranks the top ten games and computes shares from all replay opens', async () => {
    const summary = { page_views: 0, game_opens: 66, replay_opens: 8, version_selects: 2, official: 4, clean: 1, danmaku: 3 }
    const data: MonitorVisits = {
      ...emptyVisits,
      summary,
      trend: [{ ...summary, start_unix: 1700000000 }],
      games: Array.from({ length: 11 }, (_, i) => ({ game_id: i + 1, name: '游戏' + (i + 1), count: i + 1 })),
      sessions: [
        { session_id: 5, title: '合成示例场次', stream_date: '2026-10-01', count: 8, official: 4, clean: 1, danmaku: 3 },
      ],
    }
    await mount()
    fetchMock.mockResolvedValue(response(data))
    await click('访问行为')
    expect(root.textContent).toContain('峰值 8')
    expect(root.textContent).toContain('官方原流 4 次 · 50.0%')
    expect(root.textContent).toContain('无弹幕 1 次 · 12.5%')
    expect(root.textContent).toContain('有弹幕 3 次 · 37.5%')
    expect(root.querySelectorAll('ol li')).toHaveLength(10)
    expect(root.querySelector('ol li')?.textContent).toContain('游戏11')
    expect(root.querySelector('tbody tr')?.textContent).toContain('合成示例场次')
    expect(root.querySelector('tbody tr')?.textContent).toContain('2026-10-01')
    await click('其中主动选版')
    expect(root.textContent).toContain('峰值 2')
    await click('游戏详情打开')
    expect(root.textContent).toContain('峰值 66')
    await click('有弹幕')
    expect(root.textContent).toContain('峰值 3')
  })

  it('pauses visit polling, supports manual refresh and keeps the last result through a failed poll', async () => {
    await mount()
    fetchMock.mockResolvedValue(response(emptyVisits))
      .mockResolvedValueOnce(response(emptyVisits))
      .mockResolvedValueOnce(response({
        ...emptyVisits, summary: { ...emptyVisits.summary, game_opens: 1 },
        games: [{ game_id: 7, name: '', count: 1 }],
      }))
      .mockResolvedValueOnce({ ok: false, json: async () => ({ error: '访问统计延迟' }) })
    await click('访问行为')
    await tick(10000)
    expect(root.textContent).toContain('游戏 #7')
    expect(root.textContent).toContain('暂无回放跳转')
    expect(root.textContent).not.toMatch(/NaN|Infinity/)
    await tick(10000)
    expect(root.textContent).toContain('访问统计延迟')
    expect(root.textContent).toContain('游戏 #7')
    await click('暂停')
    await tick(20000)
    expect(fetchMock).toHaveBeenCalledTimes(4)
    await click('刷新')
    expect(fetchMock).toHaveBeenCalledTimes(5)
    expect(root.textContent).toContain('该时段暂无访问行为')
    expect(root.textContent).not.toContain('访问统计延迟')
    await click('继续')
    await tick(10000)
    expect(fetchMock).toHaveBeenCalledTimes(7)
  })

  it('shows the request purpose and title, and filters automatic reads without carrying the cursor', async () => {
    fetchMock.mockResolvedValueOnce(response(page([{ ...record, purpose: 'prefetch', target_name: '回放标题' }], '1')))
    await mount()
    expect(root.querySelector('tbody')?.textContent).toContain('回放标题')
    expect(root.querySelector('tbody')?.textContent).toContain('预取')
    const hideAuto = root.querySelector<HTMLInputElement>('input[type="checkbox"]')!
    hideAuto.checked = true
    hideAuto.dispatchEvent(new Event('change'))
    await tick()
    expect(lastURL().searchParams.get('hide_auto')).toBe('1')
    expect(lastURL().searchParams.has('sequence')).toBe(false)
    expect(root.textContent).not.toContain('回放标题')
  })

  it('keeps visit filters and the page cutoff when inspecting a path and returning', async () => {
    await mount()
    fetchMock.mockResolvedValueOnce(response(emptyVisits))
    await click('访问行为')
    const row = {
      visit_key: 'a71f6227199988776666666666666666', occurred_ms: 1700000000000, event_kind: 'version_select',
      game_id: 7, name: '测试游戏', session_id: 11, title: '测试回放', stream_date: '2026-10-01', variant: 'clean',
      action: 'select', entry: 'game_modal', device: 'mobile', bvid: 'BV1234567890', part: 2, start_sec: 0, owner_name: '作者',
      extra: 'private',
    }
    fetchMock.mockResolvedValue(response({ items: [row], as_of_ms: 1700000001000, has_more: true }))
    await click('访问流水')
    expect(lastURL().pathname).toContain('/visits/events')
    expect(root.querySelector('tbody')?.textContent).toContain('游戏弹窗')
    expect(root.querySelector('tbody')?.textContent).toContain('P2 · 0 秒')
    const input = root.querySelector<HTMLInputElement>('[aria-label="搜索访问"]')!
    input.value = '游戏#7'
    input.dispatchEvent(new Event('input'))
    input.form!.dispatchEvent(new Event('submit', { cancelable: true }))
    await tick()
    const device = root.querySelector<HTMLSelectElement>('[aria-label="设备"]')!
    device.value = 'mobile'
    device.dispatchEvent(new Event('change'))
    await tick()
    await click('下一页')
    const url = lastURL()
    expect(Object.fromEntries(url.searchParams)).toMatchObject({ game_id: '7', device: 'mobile', offset: '50', as_of_ms: '1700000001000' })
    const calls = fetchMock.mock.calls.length
    await tick(20000)
    expect(fetchMock).toHaveBeenCalledTimes(calls)
    await click('a71f6227')
    expect(Object.fromEntries(lastURL().searchParams)).toEqual({ range: '7d', visit_key: row.visit_key })
    expect(root.textContent).toContain('从早到晚')
    await click('返回上一级')
    expect(lastURL().href).toEqual(url.href)
    await click('回到最新')
    expect(lastURL().searchParams.has('offset')).toBe(false)
    await tick(10000)
    expect(fetchMock).toHaveBeenCalledTimes(calls + 4)
    const exported = exportVisits([row])
    expect(exported).not.toMatch(/a71f6227|visit_key|private/)
    expect(JSON.parse(exported)[0]).toMatchObject({ bvid: row.bvid, start_sec: 0, title: '测试回放' })
  })

  it('drills into retained detail from long-term rankings and dates', async () => {
    await mount()
    fetchMock.mockResolvedValueOnce(response(emptyVisits))
    await click('访问行为')
    const ranking = { items: [{ game_id: 5, name: '示例游戏', last_ms: 1700000000000, count: 3 }], has_more: false }
    fetchMock.mockResolvedValue(response(ranking))
    await click('完整排行')
    const range = root.querySelector<HTMLSelectElement>('[aria-label="时间范围"]')!
    range.value = '90d'
    range.dispatchEvent(new Event('change'))
    await tick()
    expect(lastURL().pathname).toContain('/visits/rankings')
    expect(lastURL().searchParams.get('range')).toBe('90d')
    fetchMock.mockResolvedValueOnce(response({ items: [] }))
    await click('示例游戏')
    expect(Object.fromEntries(lastURL().searchParams)).toMatchObject({ range: '7d', game_id: '5', event_kind: 'game_open' })
    await click('返回上一级')
    expect(lastURL().searchParams.get('range')).toBe('90d')
    const counts = emptyVisits.summary
    fetchMock.mockResolvedValueOnce(response({ today: counts, yesterday: counts, week: counts, previous_week: counts,
      trend: [{ ...counts, start_unix: Date.parse('2026-09-30T16:00:00Z') / 1000 }] }))
    await click('日周对比')
    expect(lastURL().pathname).toContain('/visits/history')
    expect(root.textContent).toContain('积累中')
    fetchMock.mockResolvedValueOnce(response({ items: [] }))
    await click('2026-10-01')
    expect(lastURL().searchParams.get('date')).toBe('2026-10-01')
  })

  it('only exports selected fields and never exports anonymous tags or unknown fields', () => {
    const extra = { ...record, headers: 'private', target: { game_id: 23, query: 'untrusted' } }
    const data = exportRows([toRow(extra)])
    expect(data).not.toMatch(/temporary|private|untrusted/)
    expect(JSON.parse(data)[0]).toMatchObject({ request_id: record.request_id, game_id: 23, response_bytes: 0 })
  })
})
