import { createApp, nextTick, type App } from 'vue'
import { afterEach, expect, it, vi } from 'vitest'
import BackToTop from '../BackToTop.vue'

let app: App
afterEach(() => app?.unmount())

function mount(scrollY = 0) {
  const position = vi.spyOn(window, 'scrollY', 'get').mockReturnValue(scrollY)
  const scrollTo = vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  const root = document.createElement('div')
  app = createApp(BackToTop)
  app.mount(root)
  return {
    button: () => root.querySelector<HTMLButtonElement>('button[aria-label="返回顶部"]'),
    scrollTo,
    async scroll(y: number) {
      position.mockReturnValue(y)
      window.dispatchEvent(new Event('scroll'))
      await nextTick()
    },
  }
}

it('shows after scrolling down and hides again near the top', async () => {
  const { button, scroll, scrollTo } = mount()
  expect(button()).toBeNull()
  await scroll(500)
  button()!.click()
  expect(scrollTo).toHaveBeenCalledWith({ top: 0, behavior: 'smooth' })
  await scroll(100)
  expect(button()).toBeNull()
})

it('handles a restored scroll position and respects reduced motion', async () => {
  vi.spyOn(window, 'matchMedia').mockReturnValue({ matches: true } as MediaQueryList)
  const { button, scrollTo } = mount(600)
  await nextTick()
  button()!.click()
  expect(window.matchMedia).toHaveBeenCalledWith('(prefers-reduced-motion: reduce)')
  expect(scrollTo).toHaveBeenCalledWith({ top: 0, behavior: 'instant' })
})
