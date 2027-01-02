import { afterEach, expect, it, vi } from 'vitest'
import { createApp, defineComponent, h, KeepAlive, nextTick, ref, Teleport, type App } from 'vue'
import { activeModal } from '../../composables/useModal'
import { useToast } from '../../composables/useToast'
import BaseModal from '../ui/BaseModal.vue'
import FormModal from '../ui/FormModal.vue'
import ToastMessage from '../ui/ToastMessage.vue'

let app: App
const root = document.createElement('div')

function mount(component: Parameters<typeof createApp>[0]) {
  app = createApp(component)
  document.body.appendChild(root)
  app.mount(root)
}

afterEach(() => {
  app.unmount()
  root.remove()
  vi.useRealTimers()
  expect(activeModal.value).toBeUndefined()
})

it('isolates shortcut keys and restores the outer dialog after canceling only the inner one', async () => {
  const inner = ref(false)
  const closeOuter = vi.fn()
  const shortcut = vi.fn()
  mount(() => h('div', { onKeydown: shortcut }, [
    h(BaseModal, { label: '外层', onClose: closeOuter }, () => [
      h('button', { onClick: () => { inner.value = true } }, '迁移进度'),
      inner.value && h(Teleport, { to: 'body' }, [
        h(BaseModal, { label: '内层', onClose: () => { inner.value = false } }, () => h('button', '返回')),
      ]),
    ]),
  ]))
  const outer = root.querySelector('dialog')!
  const trigger = outer.querySelector('button')!
  trigger.focus()
  trigger.dispatchEvent(new KeyboardEvent('keydown', { key: 'i', bubbles: true }))
  expect(shortcut).not.toHaveBeenCalled()
  trigger.click()
  await nextTick()
  const nested = activeModal.value!
  expect(nested.getAttribute('aria-label')).toBe('内层')
  expect(outer.open).toBe(true)
  nested.dispatchEvent(new Event('cancel', { cancelable: true }))
  await nextTick()
  expect(activeModal.value).toBe(outer)
  expect(document.activeElement).toBe(trigger)
  expect(closeOuter).not.toHaveBeenCalled()
  outer.click()
  expect(closeOuter).toHaveBeenCalledOnce()
})

it('leaves a confirmation open when dismissal is restricted', () => {
  const onClose = vi.fn()
  mount(() => h(BaseModal, { persistent: true, label: '确认', onClose }))
  const modal = activeModal.value!
  modal.click()
  const cancel = new Event('cancel', { cancelable: true })
  modal.dispatchEvent(cancel)
  expect(cancel.defaultPrevented).toBe(true)
  expect(onClose).not.toHaveBeenCalled()
})

it('clears teleported dialogs and messages on deactivation and does not reopen them on return', async () => {
  const active = ref(true)
  const open = ref(true)
  const page = defineComponent({
    setup() {
      const { message, show } = useToast(3200)
      show('提示')
      return () => h('div', [
        h(ToastMessage, { message: message.value, variant: 'compact' }),
        open.value && h(Teleport, { to: 'body' }, [
          h(BaseModal, { label: '临时窗口', onClose: () => { open.value = false } }),
        ]),
      ])
    },
  })
  mount(() => h(KeepAlive, null, () => active.value ? h(page) : null))
  await nextTick()
  expect(activeModal.value?.querySelector('[role=status]')?.textContent).toBe('提示')
  active.value = false
  await nextTick()
  expect(document.querySelector('dialog[open]')).toBeNull()
  expect(activeModal.value).toBeUndefined()
  active.value = true
  await nextTick()
  expect(document.querySelector('dialog[open], [role=status]')).toBeNull()
})

it('returns a workbench notice and its clear action to the page after each dialog closes', async () => {
  const open = ref(false)
  let toast!: ReturnType<typeof useToast>
  mount(defineComponent({
    setup() {
      toast = useToast(3200)
      return () => h('div', [
        h(ToastMessage, { message: toast.message.value, variant: 'compact' }, () =>
          h('button', { onClick: toast.clear }, '清空')),
        open.value && h(BaseModal, { label: '选择游戏', onClose: () => { open.value = false } }),
      ])
    },
  }))
  toast.show('起点')
  await nextTick()
  for (const text of ['终点', '已调整']) {
    open.value = true
    await nextTick()
    toast.show(text)
    await nextTick()
    const modal = activeModal.value!
    expect(modal.querySelector('[role=status]')?.textContent).toBe(text)
    modal.click()
    await nextTick()
    expect(root.querySelector('[role=status]')?.textContent).toBe(text + '清空')
    expect(document.querySelectorAll('[role=status]')).toHaveLength(1)
  }
  root.querySelector('button')!.click()
  await nextTick()
  expect(document.querySelector('[role=status]')).toBeNull()
})

it('keeps a queued notice visible as the form closes, and refreshes the timeout for repeats', async () => {
  vi.useFakeTimers()
  const open = ref(true)
  let toast!: ReturnType<typeof useToast>
  mount(defineComponent({
    setup() {
      toast = useToast(1000, 'queue')
      return () => h('div', [
        h(ToastMessage, { message: toast.message.value, variant: 'floating' }),
        open.value && h(FormModal, { title: '编辑', onClose: () => { open.value = false } }),
      ])
    },
  }))
  toast.show('失败', 'warn')
  await nextTick()
  expect(activeModal.value!.querySelector('[role=alert]')?.textContent).toBe('失败')
  vi.advanceTimersByTime(800)
  toast.show('失败', 'warn')
  toast.show('已保存', 'success')
  vi.advanceTimersByTime(200)
  expect(toast.message.value?.text).toBe('失败')
  root.querySelector('button')!.click()
  await nextTick()
  expect(activeModal.value).toBeUndefined()
  expect(document.body.querySelector('[role=alert]')?.textContent).toBe('失败')
  vi.advanceTimersByTime(800)
  await nextTick()
  expect(document.body.querySelector('[role=status]')?.textContent).toBe('已保存')
  vi.advanceTimersByTime(1000)
  await nextTick()
  expect(document.body.querySelector('[role=status]')).toBeNull()
})
