import { onScopeDispose, ref } from 'vue'
import { api, type GameAppearance, type GameChildBrief, type GameItem } from '../../api/client'
import { reportGameOpen } from '../../api/visit'
import { useSiteStore } from '../../stores/appStore'

type GameDetail = Awaited<ReturnType<typeof api.getGameDetail>>

// 独立页和弹窗共用打开流程。一次打开可能先展示缓存，再收到后台刷新结果。
export function useGameDetail(entry: 'game_page' | 'game_modal' = 'game_page') {
  const { ensureSiteInfo } = useSiteStore()
  const game = ref<GameItem | null>(null)
  const children = ref<GameChildBrief[]>([])
  const subTags = ref<Array<{ tag: string; count: number }>>([])
  const appearances = ref<GameAppearance[]>([])
  const loading = ref(true)
  const errorMsg = ref('')
  let revision = 0

  function closeDetail() {
    revision++
    game.value = null
    loading.value = false
  }
  onScopeDispose(closeDetail)

  async function loadDetail(id: number, preview?: GameItem) {
    const current = ++revision
    if (!Number.isSafeInteger(id) || id <= 0) {
      closeDetail()
      errorMsg.value = '无效的游戏 ID'
      return
    }

    // 播放按钮的来源备注独立于游戏详情缓存，打开时复用站点信息的过期检查。
    void ensureSiteInfo()
    errorMsg.value = ''
    game.value = preview ?? null
    children.value = []
    subTags.value = []
    appearances.value = []
    loading.value = true

    let opened = false
    function show(detail: GameDetail) {
      if (current !== revision || !detail?.game || (detail.game.id !== id && detail.redirected_from !== id)) return
      game.value = detail.game
      children.value = detail.children || []
      subTags.value = detail.sub_tags || []
      appearances.value = detail.appearances || []
      loading.value = false
      if (!opened) {
        opened = true
        reportGameOpen(detail.game.id, entry)
      }
    }

    const cached = api.peekGameDetailCache(id)
    if (cached) show(cached)
    try {
      show(await api.getGameDetail(id, { onRevalidated: show }))
    } catch (err) {
      if (current === revision && !opened) {
        errorMsg.value = err instanceof Error ? err.message : '未能加载该游戏详情'
      }
    } finally {
      if (current === revision) loading.value = false
    }
  }

  return { game, children, subTags, appearances, loading, errorMsg, loadDetail, closeDetail }
}
