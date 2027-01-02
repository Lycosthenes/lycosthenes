import { createApp, h, nextTick, ref, type App } from 'vue'
import { afterEach, expect, it, vi } from 'vitest'
import YearlyBarChart from '../YearlyBarChart.vue'

const years = Array.from({ length: 13 }, (_, i) => ({
  yr: String(2015 + i), label: '2957h', pct: 85, cnt: 158,
}))
let app: App
afterEach(() => {
  app.unmount()
  vi.unstubAllGlobals()
})

function mount(scope?: string) {
  let resize: () => void
  vi.stubGlobal('ResizeObserver', class {
    constructor(callback: () => void) { resize = callback }
    observe() {}
    disconnect() {}
  })
  const bars = ref<InstanceType<typeof YearlyBarChart>['$props']['bars']>(years)
  const selected = ref(scope)
  const onSelect = vi.fn()
  const root = document.createElement('div')
  app = createApp(() => h(YearlyBarChart, {
    title: '历年时长', bars: bars.value, scope: selected.value, onSelect,
  }))
  app.mount(root)
  const chart = root.querySelector<HTMLElement>('[role="group"]')!
  return {
    root, chart, selected, bars, onSelect,
    async setWidth(width: number) {
      Object.defineProperty(chart, 'clientWidth', { value: width, configurable: true })
      resize()
      await nextTick()
    },
  }
}

it('fits four years, then scrolls to the selected year when the history grows', async () => {
  const { root, chart, selected, bars, setWidth, onSelect } = mount('2027')
  bars.value = years.slice(-4)
  await setWidth(332)
  expect(root.textContent).not.toContain('左右滑动')
  expect(chart.scrollLeft).toBe(0)

  bars.value = years
  await nextTick()
  expect(root.textContent).toContain('左右滑动')
  expect(chart.scrollLeft).toBeGreaterThan(0)
  expect(chart.querySelector('[aria-pressed=true]')?.textContent).toContain('2027')
  selected.value = '2015'
  await nextTick()
  expect(chart.scrollLeft).toBe(0)
  chart.querySelector('button')!.click()
  expect(onSelect).toHaveBeenCalledWith('2015')
  selected.value = 'total'
  await nextTick()
  expect(chart.scrollLeft).toBe(0)
  expect(chart.querySelector('[aria-pressed=true]')).toBeNull()

  await setWidth(793)
  expect(root.textContent).not.toContain('左右滑动')
  expect(chart.querySelectorAll('button')).toHaveLength(13)
})

it('keeps the game distribution read-only and makes overflowing years keyboard accessible', async () => {
  const { chart, bars, setWidth, onSelect } = mount()
  bars.value = years.map(({ yr, label, pct }) => ({ yr, label, pct }))
  await setWidth(630)
  expect(chart.hasAttribute('tabindex')).toBe(false)
  expect(chart.querySelector('button')).toBeNull()
  expect(chart.textContent).not.toContain('款')
  await setWidth(400)
  expect(chart.tabIndex).toBe(0)
  chart.querySelector('div')!.click()
  expect(onSelect).not.toHaveBeenCalled()
})
