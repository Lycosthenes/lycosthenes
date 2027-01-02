import { onActivated, onDeactivated, onScopeDispose, shallowRef } from 'vue'

export type ToastType = 'info' | 'success' | 'warn'
export interface ToastMessage {
  text: string
  type: ToastType
}

export function useToast(duration: number, strategy: 'replace' | 'queue' = 'replace') {
  const message = shallowRef<ToastMessage | null>(null)
  const pending: ToastMessage[] = []
  let timer: number | undefined
  let active = true

  function display(next: ToastMessage) {
    window.clearTimeout(timer)
    message.value = next
    timer = window.setTimeout(() => {
      const following = pending.shift()
      if (following) display(following)
      else message.value = null
    }, duration)
  }

  function show(text: string, type: ToastType = 'info') {
    if (!active || !text) return
    const last = pending.at(-1) ?? message.value
    if (strategy === 'queue' && last) {
      if (last.type !== type || last.text !== text) {
        pending.push({ text, type })
        return
      }
      if (pending.length) return
    }
    display({ text, type })
  }

  function clear() {
    window.clearTimeout(timer)
    pending.length = 0
    message.value = null
  }

  function deactivate() {
    active = false
    clear()
  }

  onActivated(() => { active = true })
  onDeactivated(deactivate)
  onScopeDispose(deactivate)

  return { message, show, clear }
}
