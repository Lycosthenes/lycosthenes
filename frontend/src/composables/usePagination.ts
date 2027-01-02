import { computed, ref, watch, type Ref, type WatchSource } from 'vue'

export function usePagination<T>(items: Readonly<Ref<readonly T[]>>, pageSize: number, resetOn: WatchSource[] = []) {
  const page = ref(1)
  const totalPages = computed(() => Math.max(1, Math.ceil(items.value.length / pageSize)))
  const pagedItems = computed(() => {
    const start = (page.value - 1) * pageSize
    return items.value.slice(start, start + pageSize)
  })

  if (resetOn.length) watch(resetOn, () => { page.value = 1 })
  // 删除或合并末页的最后一条记录后，页码和当前显示的数据保持一致。
  watch(totalPages, total => { page.value = Math.min(page.value, total) })

  return { page, totalPages, pagedItems }
}
