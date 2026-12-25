import { computed, ref, watch } from 'vue'

export interface WorkbenchLayoutPrefs {
  timelineDensity: 'normal' | 'compact' | 'slim'
  markBarMode: 'single_row' | 'two_rows'
  subTagMode: 'popover' | 'inline_row'
  gridCols: 4 | 5 | 6 | 7
  gridGap: 'normal' | 'compact' | 'tight'
  outerSpacing: 'normal' | 'compact'
  sidebarWidth: '25%' | '22%' | '19%' | 'hidden'
  cardPadding: 'normal' | 'compact'
}

export const LAYOUT_PREFS_STORAGE_KEY = 'biliup_workbench_layout_prefs_v1'

export const DEFAULT_LAYOUT_PREFS: WorkbenchLayoutPrefs = {
  timelineDensity: 'compact',
  markBarMode: 'single_row',
  subTagMode: 'popover',
  gridCols: 7,
  gridGap: 'tight',
  outerSpacing: 'compact',
  sidebarWidth: '22%',
  cardPadding: 'compact',
}

export function loadLayoutPrefs(): WorkbenchLayoutPrefs {
  try {
    const raw = localStorage.getItem(LAYOUT_PREFS_STORAGE_KEY)
    if (!raw) return { ...DEFAULT_LAYOUT_PREFS }
    const parsed = JSON.parse(raw) as Partial<WorkbenchLayoutPrefs>
    const out: WorkbenchLayoutPrefs = { ...DEFAULT_LAYOUT_PREFS }
    if (
      parsed.timelineDensity === 'normal' ||
      parsed.timelineDensity === 'compact' ||
      parsed.timelineDensity === 'slim'
    ) {
      out.timelineDensity = parsed.timelineDensity
    }
    if (parsed.markBarMode === 'single_row' || parsed.markBarMode === 'two_rows') {
      out.markBarMode = parsed.markBarMode
    }
    if (parsed.subTagMode === 'popover' || parsed.subTagMode === 'inline_row') {
      out.subTagMode = parsed.subTagMode
    }
    if (parsed.gridCols === 4 || parsed.gridCols === 5 || parsed.gridCols === 6 || parsed.gridCols === 7) {
      out.gridCols = parsed.gridCols
    }
    if (parsed.gridGap === 'normal' || parsed.gridGap === 'compact' || parsed.gridGap === 'tight') {
      out.gridGap = parsed.gridGap
    }
    if (parsed.outerSpacing === 'normal' || parsed.outerSpacing === 'compact') {
      out.outerSpacing = parsed.outerSpacing
    }
    if (
      parsed.sidebarWidth === '25%' ||
      parsed.sidebarWidth === '22%' ||
      parsed.sidebarWidth === '19%' ||
      parsed.sidebarWidth === 'hidden'
    ) {
      out.sidebarWidth = parsed.sidebarWidth
    }
    if (parsed.cardPadding === 'normal' || parsed.cardPadding === 'compact') {
      out.cardPadding = parsed.cardPadding
    }
    return out
  } catch {
    return { ...DEFAULT_LAYOUT_PREFS }
  }
}

export function useWorkbenchLayout(onReset?: () => void) {
  const layoutPrefs = ref<WorkbenchLayoutPrefs>(loadLayoutPrefs())

  watch(
    layoutPrefs,
    (val) => {
      try {
        localStorage.setItem(LAYOUT_PREFS_STORAGE_KEY, JSON.stringify(val))
      } catch {
        // ignore storage quota errors
      }
    },
    { deep: true }
  )

  function resetLayoutPrefs() {
    layoutPrefs.value = { ...DEFAULT_LAYOUT_PREFS }
    onReset?.()
  }

  const isDenseSpriteGrid = computed(() => layoutPrefs.value.gridCols >= 6)

  const spriteGridColsClass = computed(() => {
    if (layoutPrefs.value.gridCols === 4) return 'grid-cols-2 sm:grid-cols-3 md:grid-cols-4'
    if (layoutPrefs.value.gridCols === 5) return 'grid-cols-2 sm:grid-cols-3 md:grid-cols-4 xl:grid-cols-5'
    if (layoutPrefs.value.gridCols === 6) return 'grid-cols-2 sm:grid-cols-3 md:grid-cols-4 xl:grid-cols-6'
    return 'grid-cols-2 sm:grid-cols-3 md:grid-cols-5 xl:grid-cols-7'
  })

  const spriteGridGapClass = computed(() => {
    if (layoutPrefs.value.gridGap === 'normal') return 'gap-3'
    if (layoutPrefs.value.gridGap === 'compact') return 'gap-2'
    return 'gap-1.5'
  })

  const sidebarWidthClass = computed(() => {
    if (layoutPrefs.value.sidebarWidth === '25%') return 'w-full xl:w-[25%]'
    if (layoutPrefs.value.sidebarWidth === '22%') return 'w-full xl:w-[22%]'
    if (layoutPrefs.value.sidebarWidth === '19%') return 'w-full xl:w-[19%]'
    return 'hidden'
  })

  return {
    layoutPrefs,
    resetLayoutPrefs,
    isDenseSpriteGrid,
    spriteGridColsClass,
    spriteGridGapClass,
    sidebarWidthClass,
  }
}
