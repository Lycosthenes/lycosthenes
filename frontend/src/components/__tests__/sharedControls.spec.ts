import { createApp, h, nextTick, reactive, ref, type App } from 'vue'
import { afterEach, expect, it, vi } from 'vitest'
import { Send } from 'lucide-vue-next'
import { usePagination } from '../../composables/usePagination'
import { DEFAULT_LAYOUT_PREFS } from '../../composables/workbench/useWorkbenchLayout'
import { feedbackCategoryLabel } from '../../utils/feedbackMeta'
import FeedbackBadge from '../feedback/FeedbackBadge.vue'
import LoadingButton from '../ui/LoadingButton.vue'
import Pagination from '../ui/Pagination.vue'
import WorkbenchLayoutPopover from '../workbench/WorkbenchLayoutPopover.vue'

let app: App
afterEach(() => app?.unmount())

it('keeps both pagers aligned after filtering or removing the last page', async () => {
  const items = ref([1, 2, 3, 4, 5])
  const filter = ref('')
  const root = document.createElement('div')
  app = createApp({
    setup() {
      const { page, totalPages, pagedItems } = usePagination(items, 2, [filter])
      return () => [
        ...[false, true].map(large => h(Pagination, {
          page: page.value, totalPages: totalPages.value, large,
          'onUpdate:page': value => { page.value = value },
        })),
        h('output', pagedItems.value.join(',')),
      ]
    },
  })
  app.mount(root)
  const [prev, next, , bottomNext] = root.querySelectorAll('button')
  expect(prev.disabled).toBe(true)
  next.click()
  await nextTick()
  bottomNext.click()
  await nextTick()
  expect(next.disabled).toBe(true)
  expect(root.querySelector('output')?.textContent).toBe('5')
  items.value.pop()
  await nextTick()
  expect(Array.from(root.querySelectorAll('span'), el => el.textContent)).toEqual(['2 / 2', '2 / 2'])
  expect(root.querySelector('output')?.textContent).toBe('3,4')
  filter.value = 'query'
  await nextTick()
  expect(prev.disabled).toBe(true)
  items.value = []
  await nextTick()
  expect(bottomNext.disabled).toBe(true)
  expect(root.querySelector('span')?.textContent).toBe('1 / 1')
})

it('keeps numeric layout values, paired spacing and the timeline expand action', async () => {
  const layoutPrefs = reactive({ ...DEFAULT_LAYOUT_PREFS })
  const onExpandTimeline = vi.fn()
  const root = document.createElement('div')
  app = createApp(WorkbenchLayoutPopover, { open: true, timelineCollapsed: true, layoutPrefs, onExpandTimeline })
  app.mount(root)
  const group = (name: string) => root.querySelector('[role="group"][aria-label="' + name + '"]')!
  const click = (name: string, label: string) => Array.from(group(name).querySelectorAll('button'))
    .find(button => button.textContent?.trim() === label)!.click()
  expect(root.querySelectorAll('[role="group"]')).toHaveLength(7)
  expect(group('总时间轴').querySelector('[aria-pressed="true"]')).toBeNull()
  click('总时间轴', '紧凑')
  click('界面边距', '宽松')
  click('雪碧图列数', '4列')
  await nextTick()
  expect(onExpandTimeline).toHaveBeenCalledOnce()
  expect(layoutPrefs).toMatchObject({ gridCols: 4, outerSpacing: 'normal', cardPadding: 'normal' })
  expect(group('雪碧图列数').querySelector('[aria-pressed="true"]')?.textContent).toBe('4列')
})

it('respects disabled and loading independently and keeps the native submit button', async () => {
  const state = reactive({ loading: false, disabled: true })
  const root = document.createElement('div')
  app = createApp(() => h(LoadingButton, {
    ...state, icon: Send, type: 'submit', loadingText: '发送中',
  }, () => '发送'))
  app.mount(root)
  const button = root.querySelector('button')!
  expect(button.type).toBe('submit')
  expect(button.disabled).toBe(true)
  expect(button.textContent).toBe('发送')
  state.loading = true
  state.disabled = false
  await nextTick()
  expect(button.disabled).toBe(true)
  expect(button.getAttribute('aria-busy')).toBe('true')
  expect(button.textContent).toBe('发送中')
  expect(button.querySelector('svg.animate-spin')).not.toBeNull()
  state.loading = false
  await nextTick()
  expect(button.disabled).toBe(false)
  expect(button.querySelector('svg.animate-spin')).toBeNull()
})

it('preserves context-specific labels and safe fallbacks for unfamiliar feedback categories', () => {
  const root = document.createElement('div')
  app = createApp(() => [
    h(FeedbackBadge, { category: 'wrong_game', context: 'report' }),
    h(FeedbackBadge, { category: 'wrong_game', context: 'identify' }),
    h(FeedbackBadge, { category: 'wrong_game', context: 'appearance' }),
    h(FeedbackBadge, { category: 'split_session', context: 'personal' }),
  ])
  app.mount(root)
  expect(Array.from(root.children, el => el.textContent)).toEqual(['游戏名称有误', '#游戏认错', '游戏认错了', '同场断播/合并'])
  expect(feedbackCategoryLabel('other', 'appearance')).toBe('其他补充')
  expect(feedbackCategoryLabel('constructor', 'appearance')).toBe('其他反馈')
  expect(feedbackCategoryLabel('wrong_game', 'moderation')).toBe('游戏名称')
})
