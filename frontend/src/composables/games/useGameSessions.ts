import { shallowRef, watch } from 'vue'
import { useRouter } from 'vue-router'
import type { GameItem } from '../../api/client'
import { isMobileViewport } from '../../utils/biliLink'

export interface GameSessionRequest {
  id: number
  preview?: GameItem
  locateLast?: boolean
}

export function useGameSessions() {
  const router = useRouter()
  const sessionModal = shallowRef<GameSessionRequest | null>(null)

  // 在当前标签页保留来源页的历史记录，供系统返回手势和浏览器后退使用。
  function openGameSessions(game: GameItem | number, locateLast = false) {
    const id = typeof game === 'number' ? game : game.id
    if (isMobileViewport()) {
      return router.push({ path: `/games/${id}`, query: locateLast ? { locate: 'last' } : {} })
    }
    sessionModal.value = { id, preview: typeof game === 'number' ? undefined : game, locateLast }
  }

  watch(router.currentRoute, () => { sessionModal.value = null })
  return { sessionModal, openGameSessions }
}
