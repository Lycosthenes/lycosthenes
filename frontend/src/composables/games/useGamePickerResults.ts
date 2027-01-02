import { computed, shallowRef, watch, type Ref } from 'vue'
import type { GameItem, SteamCandidate } from '../../api/client'
import { extractSteamAppIdFromText, isSteamBridgeAvailable, searchSteamViaClientBridge } from '../../lib/biliBridge'
import {
  getRecentGameRankMap,
  isMinecraftRoot,
  loadRecentGames,
  matchGamePlatform,
  matchLocalGameScore,
  recordRecentGame,
  type RecentGameEntry,
} from '../../utils/recentGames'
import { useGameSearch } from './useGameSearch'

export function useGamePickerResults(query: Ref<string>, platform: Ref<string>) {
  const catalog = useGameSearch()
  const external = useGameSearch()
  const { results, loading: loadingExternal } = external
  const fullCatalog = shallowRef<GameItem[]>([])
  const localRecent = shallowRef<RecentGameEntry[]>([])

  // 重新打开时先显示上次的目录，完整请求成功后再替换。
  watch(catalog.results, response => {
    if (response) fullCatalog.value = response.local ?? []
  })

  // 两个请求没有固定的完成顺序。仅补充当前检索独有的条目，不写入完整目录。
  const localCatalog = computed(() => {
    const base = fullCatalog.value
    const matches = results.value?.local
    if (!matches?.length) return base
    const known = new Set(base.map(game => game.id))
    const extras: GameItem[] = []
    for (const game of matches) {
      if (known.has(game.id)) continue
      known.add(game.id)
      extras.push(game)
    }
    return extras.length ? [...extras, ...base] : base
  })

  const parentCatalog = computed(() =>
    results.value?.parents?.length ? results.value.parents : catalog.results.value?.parents ?? []
  )
  const minecraftParent = computed(() =>
    parentCatalog.value.find(game => game.catalog_key === 'minecraft' && isMinecraftRoot(game)) ??
    parentCatalog.value.find(isMinecraftRoot)
  )

  const serverRecent = computed(() =>
    results.value?.recent_ids?.length ? results.value.recent_ids : catalog.results.value?.recent_ids ?? []
  )
  const recentIds = computed(() => new Set([
    ...localRecent.value.slice(0, 10).map(entry => entry.id),
    ...serverRecent.value.slice(0, 6),
  ]))
  // 快捷选项与同分条目共用同一顺序，本机记录优先，服务端记录补位。
  const recentRanks = computed(() => {
    const ranks = getRecentGameRankMap(localRecent.value)
    for (const id of serverRecent.value) {
      if (!ranks.has(id)) ranks.set(id, ranks.size)
    }
    return ranks
  })
  const quickRecentGames = computed(() => {
    const byId = new Map(localCatalog.value.map(game => [game.id, game]))
    const games: GameItem[] = []
    for (const id of recentRanks.value.keys()) {
      const game = byId.get(id)
      if (game) games.push(game)
      if (games.length === 5) break
    }
    return games
  })

  const localGames = computed(() => {
    const text = query.value.trim()
    const ranks = recentRanks.value
    const scored: { game: GameItem; score: number; rank: number }[] = []
    for (const game of localCatalog.value) {
      if (!matchGamePlatform(game, platform.value)) continue
      const score = matchLocalGameScore(game, text)
      if (score > 0) scored.push({ game, score, rank: ranks.get(game.id) ?? ranks.size })
    }
    // 同分且无最近记录时，稳定排序保留原目录顺序。
    scored.sort((a, b) => b.score - a.score || a.rank - b.rank)
    return scored.slice(0, 48).map(item => item.game)
  })

  const steamGames = computed(() => {
    const server = results.value
    const client = external.clientResults.value
    if (!server && !client) return []
    const merged: SteamCandidate[] = []
    const seen = new Set<number>()
    for (const game of localCatalog.value) {
      if (game.steam_appid) seen.add(game.steam_appid)
    }
    for (const item of [...(server?.steam ?? []), ...(client ?? [])]) {
      if (!item?.appid || seen.has(item.appid)) continue
      seen.add(item.appid)
      merged.push(item)
    }
    const appid = extractSteamAppIdFromText(query.value.trim())
    if ((!platform.value || platform.value === 'Steam') && appid > 0 && !seen.has(appid)) {
      merged.push({
        appid,
        name: `Steam App #${appid}（点击按 AppID 直接导入）`,
        header_image: `https://shared.akamai.steamstatic.com/store_item_assets/steam/apps/${appid}/header.jpg`,
      })
    }
    return merged
  })

  const candidates = computed(() => ({
    steam: steamGames.value,
    bangumi: results.value?.bangumi ?? [],
    modrinth: results.value?.modrinth ?? [],
  }))
  const hasResults = computed(() =>
    localGames.value.length > 0 || Object.values(candidates.value).some(items => items.length > 0)
  )
  const loadingCatalog = computed(() => catalog.loading.value && !localCatalog.value.length)
  const catalogError = computed(() => localCatalog.value.length ? '' : catalog.error.value)
  const searchWarning = computed(() => {
    if (external.error.value) return '外部检索失败，结果可能不完整。'
    const affected = results.value?.degraded_sources
    return affected?.length ? affected.join('、') + ' 检索异常，结果可能不完整。' : ''
  })
  const noMatches = computed(() =>
    !!query.value.trim() && !!results.value && !catalog.loading.value && !loadingExternal.value &&
    !searchWarning.value && !catalogError.value && !hasResults.value
  )

  function rememberGame(game: GameItem) {
    localRecent.value = recordRecentGame(game)
    if (!fullCatalog.value.some(entry => entry.id === game.id)) {
      fullCatalog.value = [game, ...fullCatalog.value]
    }
  }

  function loadCatalog() {
    localRecent.value = loadRecentGames()
    catalog.search('', { fullCatalog: true })
  }

  function searchExternal(delay = 0) {
    external.search(query.value, {
      platform: platform.value || undefined,
      limit: 60,
      delay,
      clientSteam: isSteamBridgeAvailable() ? searchSteamViaClientBridge : undefined,
    })
  }

  function clearSearch() {
    catalog.clear()
    external.clear()
  }

  return {
    localCatalog, parentCatalog, minecraftParent, quickRecentGames, recentIds, localGames, candidates,
    loadingCatalog, loadingExternal, hasResults, noMatches, catalogError, searchWarning,
    rememberGame, loadCatalog, searchExternal, clearSearch,
  }
}
