import { onMounted, onUnmounted, ref } from 'vue'

type Panel = 'sessions' | 'align' | 'add' | 'source' | 'layout' | 'tags'

// 顶栏与打标栏同一时间只展开一个面板。场次抽屉和对齐表单允许在外部操作。
export function useWorkbenchPanels() {
  const active = ref<Panel | null>(null)

  function isOpen(panel: Panel) {
    return active.value === panel
  }

  function open(panel: Panel) {
    active.value = panel
  }

  function toggle(panel: Panel) {
    active.value = isOpen(panel) ? null : panel
  }

  function close() {
    if (!active.value) return false
    active.value = null
    return true
  }

  function dismissOutside(event: MouseEvent) {
    const panel = active.value
    if (panel !== 'source' && panel !== 'layout' && panel !== 'tags') return
    const target = event.target
    if (target instanceof Element && target.closest(`[data-workbench-popover="${panel}"]`)) return
    close()
  }

  // 在子组件处理点击之前判断，避免微调按钮的 stopPropagation 让其他菜单保持打开。
  onMounted(() => window.addEventListener('click', dismissOutside, true))
  onUnmounted(() => window.removeEventListener('click', dismissOutside, true))

  return { isOpen, open, toggle, close }
}

export type WorkbenchPanels = ReturnType<typeof useWorkbenchPanels>
