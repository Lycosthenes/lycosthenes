import { computed, onBeforeUnmount, onDeactivated, onMounted, ref, shallowReactive } from 'vue'

// 原生 dialog 负责焦点限制和 Escape 顺序。提示消息也要放到最上层，避免被浏览器设为 inert。
const dialogs = shallowReactive<HTMLDialogElement[]>([])
export const activeModal = computed(() => dialogs.at(-1))

export function useModal(onClose: () => void) {
  const dialog = ref<HTMLDialogElement | null>(null)
  let previousFocus: HTMLElement | null = null

  onMounted(() => {
    const element = dialog.value!
    previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
    element.showModal()
    dialogs.push(element)
  })

  function release() {
    const element = dialog.value
    if (!element) return
    const index = dialogs.indexOf(element)
    if (index === -1) return
    const wasTop = element === activeModal.value
    dialogs.splice(index, 1)
    element.close()
    if (wasTop && document.activeElement === document.body && previousFocus?.isConnected) {
      previousFocus.focus({ preventScroll: true })
    }
    previousFocus = null
  }

  onBeforeUnmount(() => {
    release()
    // 退场动画期间节点可能还在文档中，避免再次获得焦点。
    if (dialog.value) dialog.value.inert = true
  })
  onDeactivated(() => {
    if (!dialog.value?.open) return
    release()
    onClose()
  })

  return dialog
}
