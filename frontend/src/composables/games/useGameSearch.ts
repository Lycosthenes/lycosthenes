import { onScopeDispose, ref, shallowRef } from 'vue'
import { api, type SteamCandidate } from '../../api/client'

type SearchResults = Awaited<ReturnType<typeof api.searchGamesForTagging>>
interface SearchOptions {
  platform?: string
  limit?: number
  delay?: number
  fullCatalog?: boolean
  clientSteam?: (query: string) => Promise<SteamCandidate[]>
}

export function useGameSearch() {
  const results = shallowRef<SearchResults>()
  const clientResults = shallowRef<SteamCandidate[]>()
  const loading = ref(false)
  const error = ref('')
  let controller: AbortController | undefined
  let timer: number | undefined

  function clear() {
    window.clearTimeout(timer)
    controller?.abort()
    controller = undefined
    results.value = undefined
    clientResults.value = undefined
    error.value = ''
    loading.value = false
  }

  function search(text: string, options: SearchOptions = {}) {
    clear()
    const query = text.trim()
    const { platform, limit, delay, fullCatalog, clientSteam } = options
    const allowSteam = !fullCatalog && (!platform || platform === 'Steam')
    if (!fullCatalog && !query && allowSteam) return

    controller = new AbortController()
    const { signal } = controller
    loading.value = true

    async function fromServer() {
      try {
        const response = await api.searchGamesForTagging(query, allowSteam, undefined, platform, !fullCatalog, {
          limit, fullCatalog, signal,
        })
        if (!signal.aborted) results.value = response
      } catch (err) {
        if (!signal.aborted) error.value = err instanceof Error && err.message ? err.message : '游戏检索失败'
      }
    }

    async function fromClient() {
      if (!allowSteam || !query || !clientSteam) return
      try {
        const items = await clientSteam(query)
        // 浏览器桥接不支持中止，旧结果仍需丢弃。
        if (!signal.aborted) clientResults.value = items
      } catch {
        // 本机扩展不可用时继续展示服务端结果。
      }
    }

    async function run() {
      // 两路结果分别更新，最后一路结束时才停止加载提示。
      await Promise.all([fromServer(), fromClient()])
      if (!signal.aborted) loading.value = false
    }

    if (delay) timer = window.setTimeout(run, delay)
    else void run()
  }

  onScopeDispose(clear)
  return { search, clear, results, clientResults, loading, error }
}
