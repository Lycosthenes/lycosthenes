<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  Search,
  Sparkles,
  Plus,
  Loader2,
  X,
  AlertCircle,
  Boxes,
  FolderTree,
  Library,
  Gamepad2,
  History,
} from 'lucide-vue-next'
import {
  api,
  type BangumiCandidate,
  type GameItem,
  type ModrinthCandidate,
  type SteamCandidate,
} from '../api/client'
import {
  extractSteamAppIdFromText,
  isSteamBridgeAvailable,
  searchSteamViaClientBridge,
} from '../lib/biliBridge'
import {
  getRecentGameRankMap,
  loadRecentGames,
  matchGamePlatform,
  matchLocalGameScore,
  recordRecentGame,
  type RecentGameEntry,
} from '../utils/recentGames'

const props = defineProps<{
  open: boolean
  initialQuery?: string
  titleHints?: string[]
  selectedGameName?: string
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'select', game: GameItem): void
}>()

interface PlatformTab {
  key: string
  label: string
  hint: string
  activeClass: string
}

const PLATFORM_TABS: PlatformTab[] = [
  {
    key: '',
    label: '全部平台',
    hint: '搜中文/英文名如：英雄联盟、塞尔达、女神异闻录4、光环、RLCraft，或 Steam 链接...',
    activeClass: 'bg-sky-500 text-white border-sky-400',
  },
  {
    key: 'Steam',
    label: 'Steam',
    hint: '在 Steam 商店搜索游戏名或粘贴 AppID / Steam 商店链接...',
    activeClass: 'bg-sky-600 text-white border-sky-400',
  },
  {
    key: 'Switch',
    label: 'Switch',
    hint: 'Switch 游戏库（清空关键词直接浏览热门）：如 塞尔达、马里奥、宝可梦、喷射战士...',
    activeClass: 'bg-red-600 text-white border-red-400',
  },
  {
    key: 'PSV',
    label: 'PSV',
    hint: 'PS Vita 游戏库（清空关键词直接浏览热门）：如 女神异闻录4、重力眩晕、灵魂献祭、弹丸论破...',
    activeClass: 'bg-blue-600 text-white border-blue-400',
  },
  {
    key: 'Xbox',
    label: 'Xbox',
    hint: 'Xbox Series / Xbox One 游戏库（清空关键词直接浏览热门）：如 光环、极限竞速、战争机器...',
    activeClass: 'bg-emerald-600 text-white border-emerald-400',
  },
  {
    key: 'PS5',
    label: 'PS5',
    hint: 'PS5 游戏库（清空关键词直接浏览热门）：如 宇宙机器人、战神、漫威蜘蛛侠、血源...',
    activeClass: 'bg-blue-700 text-white border-blue-400',
  },
  {
    key: 'PS4',
    label: 'PS4',
    hint: 'PS4 游戏库（清空关键词直接浏览热门）：如 血源诅咒、女神异闻录5、对马岛之魂...',
    activeClass: 'bg-indigo-600 text-white border-indigo-400',
  },
  {
    key: 'PSP',
    label: 'PSP',
    hint: 'PSP 掌机库（清空关键词直接浏览热门）：如 怪物猎人P3、战神、最终幻想7核心危机...',
    activeClass: 'bg-cyan-700 text-white border-cyan-400',
  },
  {
    key: '3DS',
    label: '3DS',
    hint: 'Nintendo 3DS 掌机库（清空关键词直接浏览热门）：如 逆转裁判、火焰纹章、宝可梦...',
    activeClass: 'bg-orange-600 text-white border-orange-400',
  },
  {
    key: 'NDS',
    label: 'NDS',
    hint: 'Nintendo DS 经典库：如 心金魂银、幽灵诡计、节奏天国、恶魔城...',
    activeClass: 'bg-amber-600 text-white border-amber-400',
  },
  {
    key: 'GBA',
    label: 'GBA',
    hint: 'GBA 复古库：如 绿宝石、黄金太阳、火焰纹章、星之卡比...',
    activeClass: 'bg-violet-600 text-white border-violet-400',
  },
  {
    key: 'Minecraft',
    label: 'MC 整合包',
    hint: 'Modrinth Minecraft 整合包库（清空关键词看下载榜）：如 RLCraft、ATM、Create、Cobblemon...',
    activeClass: 'bg-green-600 text-white border-green-400',
  },
  {
    key: '手游',
    label: '手游',
    hint: 'iOS / Android 手游库：如 明日方舟、原神、金铲铲、崩坏...',
    activeClass: 'bg-pink-600 text-white border-pink-400',
  },
]

const CUSTOM_PLATFORM_CHOICES = [
  'Switch',
  'PSV',
  'Xbox',
  'PS5',
  'PS4',
  'PSP',
  '3DS',
  'NDS',
  'GBA',
  'PC',
  '手游',
]

const query = ref('')
const activePlatform = ref('')
const loading = ref(false)
const loadingExternal = ref(false)
const hasSearched = ref(false)
const externalSearched = ref(false)
const errorMsg = ref('')
const importingKey = ref<string | null>(null)
const quickPickingHint = ref('')
const localCatalog = ref<GameItem[]>([])
const serverRecentIds = ref<number[]>([])
const localRecentEntries = ref<RecentGameEntry[]>(loadRecentGames())
const parentCatalog = ref<GameItem[]>([])
const steamGames = ref<SteamCandidate[]>([])
const bangumiGames = ref<BangumiCandidate[]>([])
const modrinthPacks = ref<ModrinthCandidate[]>([])

const showCustomForm = ref(false)
const customName = ref('')
const customAliases = ref('')
const customGenres = ref('')
const customPlatforms = ref<string[]>([])
const customParentId = ref<number>(0)
const customSubKind = ref<'modpack' | 'spinoff' | 'event'>('modpack')

let timer: number | undefined
let searchSeq = 0
let catalogSeq = 0
let suppressQueryWatch = false
let externalAbortController: AbortController | null = null
let catalogAbortController: AbortController | null = null

const activeTabMeta = computed(
  () => PLATFORM_TABS.find((t) => t.key === activePlatform.value) || PLATFORM_TABS[0]
)

const minecraftParent = computed(() =>
  parentCatalog.value.find(
    (g) => g.name.toLowerCase() === 'minecraft' || (g.aliases || '').toLowerCase().includes('minecraft')
  )
)

const localRecentRankMap = computed(() => getRecentGameRankMap(localRecentEntries.value))

const serverRecentRankMap = computed(() => {
  const map = new Map<number, number>()
  serverRecentIds.value.forEach((id, idx) => {
    map.set(id, idx)
  })
  return map
})

const catalogIndexMap = computed(() => {
  const map = new Map<number, number>()
  localCatalog.value.forEach((g, idx) => {
    map.set(g.id, idx)
  })
  return map
})

const existingLocalAppIds = computed(() => {
  const set = new Set<number>()
  for (const g of localCatalog.value) {
    if (g.steam_appid) set.add(g.steam_appid)
  }
  return set
})

function isRecentlyUsedGame(gameId: number): boolean {
  const localRank = localRecentRankMap.value.get(gameId)
  if (localRank !== undefined && localRank < 10) return true
  const srvRank = serverRecentRankMap.value.get(gameId)
  return srvRank !== undefined && srvRank < 6
}

// 顶部「最近用过」一键直选胶囊（优先本机最近选中，不足时用服务端最近打标记录补位）
const quickRecentGames = computed<GameItem[]>(() => {
  if (localCatalog.value.length === 0) return []
  const byId = new Map<number, GameItem>()
  for (const g of localCatalog.value) byId.set(g.id, g)
  const out: GameItem[] = []
  const seen = new Set<number>()
  for (const entry of localRecentEntries.value) {
    const g = byId.get(entry.id)
    if (g && !seen.has(g.id)) {
      seen.add(g.id)
      out.push(g)
      if (out.length >= 5) return out
    }
  }
  for (const id of serverRecentIds.value) {
    const g = byId.get(id)
    if (g && !seen.has(g.id)) {
      seen.add(g.id)
      out.push(g)
      if (out.length >= 5) return out
    }
  }
  return out
})

// 0ms 瞬时本地过滤 + 相关性 & 最近使用双排序（敲字即刻出结果，绝不等待外部 Steam/Bangumi）
const localGames = computed<GameItem[]>(() => {
  const qText = query.value.trim()
  const platform = activePlatform.value
  const localRank = localRecentRankMap.value
  const srvRank = serverRecentRankMap.value
  const baseIdx = catalogIndexMap.value

  const scored: Array<{ game: GameItem; score: number; lRank: number; sRank: number; idx: number }> = []
  for (const g of localCatalog.value) {
    if (!matchGamePlatform(g, platform)) continue
    const score = matchLocalGameScore(g, qText)
    if (score <= 0) continue
    scored.push({
      game: g,
      score,
      lRank: localRank.get(g.id) ?? 99999,
      sRank: srvRank.get(g.id) ?? 99999,
      idx: baseIdx.get(g.id) ?? 99999,
    })
  }

  scored.sort((a, b) => {
    if (qText && a.score !== b.score) return b.score - a.score
    if (a.lRank !== b.lRank) return a.lRank - b.lRank
    if (a.sRank !== b.sRank) return a.sRank - b.sRank
    return a.idx - b.idx
  })

  return scored.slice(0, 48).map((x) => x.game)
})

function subKindLabel(kind?: string): string {
  if (kind === 'modpack') return '整合包/模组'
  if (kind === 'spinoff') return '衍生模式'
  if (kind === 'event') return '大型赛事/活动'
  return '子项目'
}

function parsePlatforms(csv?: string): string[] {
  if (!csv) return []
  return csv
    .split(',')
    .map((x) => x.trim())
    .filter(Boolean)
}

function platformBadgeClass(p: string): string {
  const low = p.toLowerCase()
  if (low.includes('switch')) return 'bg-red-500/20 text-red-200 border-red-500/40'
  if (low.includes('xbox')) return 'bg-emerald-500/20 text-emerald-200 border-emerald-500/40'
  if (low === 'psv' || low === 'ps5' || low === 'ps4' || low === 'ps3' || low === 'psp') {
    return 'bg-blue-500/20 text-blue-200 border-blue-500/40'
  }
  if (low === '3ds' || low === 'nds' || low === 'gba') {
    return 'bg-orange-500/20 text-orange-200 border-orange-500/40'
  }
  if (low === 'steam') return 'bg-sky-500/20 text-sky-200 border-sky-500/40'
  if (low.includes('手游')) return 'bg-pink-500/20 text-pink-200 border-pink-500/40'
  return 'bg-slate-800 text-slate-300 border-slate-700'
}

function toggleCustomPlatform(p: string) {
  const idx = customPlatforms.value.indexOf(p)
  if (idx >= 0) {
    customPlatforms.value.splice(idx, 1)
  } else {
    customPlatforms.value.push(p)
  }
}

const clientSteamActive = computed(() => isSteamBridgeAvailable())

function isAbortError(err: any): boolean {
  return err?.name === 'AbortError' || err?.code === 20
}

function upsertIntoLocalCatalog(game: GameItem) {
  if (!game?.id) return
  const idx = localCatalog.value.findIndex((x) => x.id === game.id)
  if (idx >= 0) {
    const next = localCatalog.value.slice()
    next[idx] = game
    localCatalog.value = next
  } else {
    localCatalog.value = [game, ...localCatalog.value]
  }
}

function emitSelectGame(game: GameItem) {
  localRecentEntries.value = recordRecentGame(game)
  upsertIntoLocalCatalog(game)
  emit('select', game)
}

async function refreshLocalCatalog() {
  const seq = ++catalogSeq
  catalogAbortController?.abort()
  const controller = new AbortController()
  catalogAbortController = controller

  const isCold = localCatalog.value.length === 0
  if (isCold) {
    loading.value = true
  }

  try {
    const res = await api.searchGamesForTagging('', false, undefined, undefined, false, {
      limit: 500,
      signal: controller.signal,
    })
    if (seq !== catalogSeq) return
    localCatalog.value = res.local || []
    parentCatalog.value = res.parents || []
    serverRecentIds.value = res.recent_ids || []
    hasSearched.value = true
  } catch (e: any) {
    if (seq !== catalogSeq || isAbortError(e)) return
    if (localCatalog.value.length === 0) {
      errorMsg.value = e?.message || '加载本地游戏库时网络异常'
    }
  } finally {
    if (seq === catalogSeq) {
      loading.value = false
    }
  }
}

function buildMergedSteam(
  serverSteam: SteamCandidate[],
  clientSteam: SteamCandidate[],
  allowSteam: boolean,
  appIdFallback: number
): SteamCandidate[] {
  const merged: SteamCandidate[] = []
  const seen = new Set<number>(existingLocalAppIds.value)
  for (const item of [...serverSteam, ...clientSteam]) {
    if (!item?.appid || seen.has(item.appid)) continue
    seen.add(item.appid)
    merged.push(item)
  }
  if (allowSteam && appIdFallback > 0 && !seen.has(appIdFallback)) {
    merged.push({
      appid: appIdFallback,
      name: `Steam App #${appIdFallback}（点击按 AppID 直接导入）`,
      header_image: `https://shared.akamai.steamstatic.com/store_item_assets/steam/apps/${appIdFallback}/header.jpg`,
    })
  }
  return merged
}

async function doExternalSearch() {
  const seq = ++searchSeq
  externalAbortController?.abort()
  externalAbortController = null

  errorMsg.value = ''
  const qText = query.value.trim()
  const platform = activePlatform.value
  const allowSteam = !platform || platform === 'Steam'
  const needExternal = Boolean(qText) || (Boolean(platform) && platform !== 'Steam')

  if (!needExternal) {
    steamGames.value = []
    bangumiGames.value = []
    modrinthPacks.value = []
    loadingExternal.value = false
    externalSearched.value = true
    return
  }

  // 新搜索开始时立即清掉上一词的外部结果，避免旧关键词卡片误导；本地结果已由 computed 0ms 瞬时刷新
  steamGames.value = []
  bangumiGames.value = []
  modrinthPacks.value = []
  loadingExternal.value = true
  externalSearched.value = false

  const controller = new AbortController()
  externalAbortController = controller
  const appIdHint = extractSteamAppIdFromText(qText)

  let serverSteamBuf: SteamCandidate[] = []
  let clientSteamBuf: SteamCandidate[] = []
  let pending = 1
  const useClientSteam = allowSteam && Boolean(qText) && isSteamBridgeAvailable()
  if (useClientSteam) pending += 1

  const markOneDone = () => {
    pending -= 1
    if (seq === searchSeq && pending <= 0) {
      loadingExternal.value = false
      externalSearched.value = true
      hasSearched.value = true
    }
  }

  // 1) 服务端外部检索（独立完成即刻渲染，不被油猴请求拖慢）
  api
    .searchGamesForTagging(qText, allowSteam, undefined, platform || undefined, true, {
      limit: 60,
      signal: controller.signal,
    })
    .then((res) => {
      if (seq !== searchSeq) return
      if (res.parents && res.parents.length > 0) {
        parentCatalog.value = res.parents
      }
      if (res.recent_ids && res.recent_ids.length > 0) {
        serverRecentIds.value = res.recent_ids
      }
      // 如有本地库尚未同步到的新游戏，补充进内存目录
      if (res.local && res.local.length > 0) {
        const known = new Set(localCatalog.value.map((x) => x.id))
        const extras = res.local.filter((g) => !known.has(g.id))
        if (extras.length > 0) {
          localCatalog.value = [...extras, ...localCatalog.value]
        }
      }
      bangumiGames.value = res.bangumi || []
      modrinthPacks.value = res.modrinth || []
      serverSteamBuf = res.steam || []
      steamGames.value = buildMergedSteam(serverSteamBuf, clientSteamBuf, allowSteam, appIdHint)
    })
    .catch((e: any) => {
      if (seq !== searchSeq || isAbortError(e)) return
      if (localGames.value.length === 0) {
        errorMsg.value = e?.message || '检索外部游戏库时网络异常'
      }
    })
    .finally(markOneDone)

  // 2) 油猴本机直连 Steam（独立完成即刻合并渲染，谁先到谁先出！）
  if (useClientSteam) {
    searchSteamViaClientBridge(qText)
      .then((items) => {
        if (seq !== searchSeq) return
        clientSteamBuf = items || []
        steamGames.value = buildMergedSteam(serverSteamBuf, clientSteamBuf, allowSteam, appIdHint)
      })
      .catch(() => {
        // ignore client bridge transient failure
      })
      .finally(markOneDone)
  }
}

function setQuerySilently(nextQuery: string) {
  suppressQueryWatch = true
  query.value = nextQuery
  nextTick(() => {
    suppressQueryWatch = false
  })
}

watch(
  () => props.open,
  (val) => {
    if (val) {
      localRecentEntries.value = loadRecentGames()
      showCustomForm.value = false
      errorMsg.value = ''
      customParentId.value = 0
      customSubKind.value = 'modpack'
      customPlatforms.value = []
      clearTimeout(timer)
      if (props.initialQuery !== undefined) {
        setQuerySilently(props.initialQuery)
        if (props.initialQuery.trim()) {
          activePlatform.value = ''
        }
      }
      refreshLocalCatalog()
      doExternalSearch()
    } else {
      clearTimeout(timer)
      externalAbortController?.abort()
      externalAbortController = null
    }
  }
)

watch(query, () => {
  if (suppressQueryWatch) return
  clearTimeout(timer)
  const qText = query.value.trim()
  if (!qText && (!activePlatform.value || activePlatform.value === 'Steam')) {
    doExternalSearch()
    return
  }
  // 立即标记外部检索待同步，防止 220ms 防抖窗口内闪现“未匹配到”空状态
  externalSearched.value = false
  loadingExternal.value = true
  // 本地结果已由 computed 0ms 瞬时展示；外部检索防抖 220ms 且自动取消上一次在途请求
  timer = window.setTimeout(doExternalSearch, 220)
})

function selectPlatformTab(key: string) {
  if (activePlatform.value === key) return
  activePlatform.value = key
  clearTimeout(timer)
  doExternalSearch()
}

function quickSearchPreset(keyword: string) {
  activePlatform.value = ''
  clearTimeout(timer)
  setQuerySilently(keyword)
  doExternalSearch()
}

async function quickPickTitleHint(hintName: string) {
  const clean = hintName.trim()
  if (!clean || quickPickingHint.value) return
  quickPickingHint.value = clean
  errorMsg.value = ''
  try {
    const exactInCatalog = localCatalog.value.find(
      (g) => g.name.toLowerCase() === clean.toLowerCase()
    )
    if (exactInCatalog) {
      emitSelectGame(exactInCatalog)
      return
    }
    const res = await api.searchGamesForTagging(clean, true)
    const exactLocal = res.local?.find(
      (g) => g.name.toLowerCase() === clean.toLowerCase()
    )
    if (exactLocal) {
      emitSelectGame(exactLocal)
      return
    }
    let steamTop: SteamCandidate | undefined = res.steam?.[0]
    if (!steamTop && isSteamBridgeAvailable()) {
      const clientSteam = await searchSteamViaClientBridge(clean).catch(() => [])
      steamTop = clientSteam[0]
    }
    if (steamTop) {
      const game = await api.ensureSteamGame(steamTop.appid, steamTop.name, {
        name_en: steamTop.name_en,
        header_image: steamTop.header_image,
        genres: steamTop.genres,
        release_date: steamTop.release_date,
      })
      emitSelectGame(game)
      return
    }
  } catch {
    // 匹配失败时回退到弹窗内直接检索该关键词，方便人工点选
  } finally {
    quickPickingHint.value = ''
  }
  quickSearchPreset(clean)
}

onMounted(() => {
  if (props.open) {
    refreshLocalCatalog()
    doExternalSearch()
  }
})

onUnmounted(() => {
  clearTimeout(timer)
  externalAbortController?.abort()
  catalogAbortController?.abort()
})

function openAddChildForm(parent: GameItem) {
  showCustomForm.value = true
  customParentId.value = parent.id
  customSubKind.value = parent.name.toLowerCase().includes('minecraft') ? 'modpack' : 'event'
  customName.value = query.value.trim()
  customAliases.value = ''
  customGenres.value = parent.name.toLowerCase().includes('minecraft') ? 'Minecraft 整合包' : parent.genres || ''
  customPlatforms.value = parsePlatforms(parent.platforms)
}

function openManualCreateForm() {
  showCustomForm.value = true
  customName.value = query.value.trim()
  if (activePlatform.value && CUSTOM_PLATFORM_CHOICES.includes(activePlatform.value)) {
    customPlatforms.value = [activePlatform.value]
  } else {
    customPlatforms.value = []
  }
}

async function pickSteamCandidate(cand: SteamCandidate) {
  importingKey.value = `steam:${cand.appid}`
  errorMsg.value = ''
  try {
    const fallbackName = cand.name.startsWith('Steam App #') ? '' : cand.name
    const game = await api.ensureSteamGame(cand.appid, fallbackName, {
      name_en: cand.name_en,
      header_image: cand.header_image,
      genres: cand.genres,
      release_date: cand.release_date,
    })
    emitSelectGame(game)
  } catch (e: any) {
    errorMsg.value = e.message || '导入 Steam 游戏失败'
  } finally {
    importingKey.value = null
  }
}

async function pickBangumiCandidate(cand: BangumiCandidate) {
  importingKey.value = `bgm:${cand.bangumi_id}`
  errorMsg.value = ''
  try {
    const platforms = [...(cand.platforms || [])]
    if (
      activePlatform.value &&
      activePlatform.value !== 'Steam' &&
      activePlatform.value !== 'Minecraft' &&
      !platforms.some((p) => p.toLowerCase() === activePlatform.value.toLowerCase())
    ) {
      platforms.unshift(activePlatform.value)
    }
    const genresStr =
      cand.genres && cand.genres.length > 0
        ? cand.genres.join(',')
        : platforms.length > 0
          ? `${platforms[0]} 游戏`
          : '主机/多平台游戏'
    const game = await api.createCustomGame({
      name: cand.name,
      name_en: cand.name_en,
      aliases: cand.name_en || '',
      genres: genresStr,
      platforms: platforms.join(','),
      bangumi_id: cand.bangumi_id,
      release_date: cand.release_date || cand.air_date || '',
      header_image: cand.header_image,
    })
    emitSelectGame(game)
  } catch (e: any) {
    errorMsg.value = e.message || '导入主机游戏条目失败'
  } finally {
    importingKey.value = null
  }
}

async function pickModrinthCandidate(pack: ModrinthCandidate) {
  importingKey.value = `mr:${pack.project_id}`
  errorMsg.value = ''
  try {
    const game = await api.createCustomGame({
      name: pack.title,
      aliases: `${pack.slug},Minecraft,${pack.title}`,
      genres: 'Minecraft 整合包',
      platforms: 'PC',
      header_image: pack.icon_url || minecraftParent.value?.header_image,
      parent_id: minecraftParent.value?.id,
      sub_kind: 'modpack',
      color: '#22c55e',
    })
    emitSelectGame(game)
  } catch (e: any) {
    errorMsg.value = e.message || '导入 Modrinth 整合包失败'
  } finally {
    importingKey.value = null
  }
}

async function quickCreateNonSteamFromQuery(asMinecraftModpack = false) {
  const name = query.value.trim()
  if (!name) return
  loading.value = true
  errorMsg.value = ''
  try {
    const selectedPlatform =
      !asMinecraftModpack && activePlatform.value && activePlatform.value !== 'Steam' && activePlatform.value !== 'Minecraft'
        ? activePlatform.value
        : ''
    const game = await api.createCustomGame({
      name,
      genres: asMinecraftModpack
        ? 'Minecraft 整合包'
        : selectedPlatform
          ? `${selectedPlatform} 游戏`
          : '非Steam游戏',
      platforms: asMinecraftModpack ? 'PC' : selectedPlatform,
      parent_id: asMinecraftModpack ? minecraftParent.value?.id : undefined,
      sub_kind: asMinecraftModpack ? 'modpack' : undefined,
      color: asMinecraftModpack ? '#22c55e' : undefined,
    })
    emitSelectGame(game)
  } catch (e: any) {
    errorMsg.value = e.message || '创建失败'
  } finally {
    loading.value = false
  }
}

async function submitCustomGame() {
  if (!customName.value.trim()) return
  loading.value = true
  errorMsg.value = ''
  try {
    const game = await api.createCustomGame({
      name: customName.value.trim(),
      aliases: customAliases.value.trim(),
      genres:
        customGenres.value.trim() ||
        (customParentId.value
          ? ''
          : customPlatforms.value.length > 0
            ? `${customPlatforms.value[0]} 游戏`
            : '非Steam游戏'),
      platforms: customPlatforms.value.join(','),
      parent_id: customParentId.value > 0 ? customParentId.value : undefined,
      sub_kind: customParentId.value > 0 ? customSubKind.value : undefined,
    })
    customName.value = ''
    customAliases.value = ''
    customGenres.value = ''
    customPlatforms.value = []
    customParentId.value = 0
    emitSelectGame(game)
  } catch (e: any) {
    errorMsg.value = e.message || '创建失败'
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <Teleport to="body">
    <div
      v-if="open"
      class="fixed inset-0 z-[100] bg-black/75 backdrop-blur-xs flex items-center justify-center p-4"
      @click.self="emit('close')"
    >
      <div class="w-full max-w-4xl rounded-2xl bg-slate-900 border border-slate-700 shadow-2xl overflow-hidden flex flex-col max-h-[90vh]">
        <div class="p-4 border-b border-slate-800 flex items-center justify-between">
          <div class="font-semibold text-slate-100 flex items-center gap-2 text-sm sm:text-base">
            <Sparkles class="w-4 h-4 text-sky-400" />
            <span>选择游戏 / 主机掌机库 / MC 整合包（Steam · Switch · PSV · Xbox · PlayStation · 任天堂掌机）</span>
          </div>
          <button @click="emit('close')" class="text-slate-400 hover:text-slate-200 cursor-pointer">
            <X class="w-5 h-5" />
          </button>
        </div>

        <div class="p-4 border-b border-slate-800 bg-slate-950/60 space-y-3">
          <!-- 平台库切换 Tabs（切到 Switch / PSV / Xbox / PS5 / 3DS / PSP 等支持空关键词直接逛热门游戏库！） -->
          <div class="flex flex-wrap items-center gap-1.5">
            <span class="text-[11px] text-slate-400 inline-flex items-center gap-1 mr-0.5">
              <Gamepad2 class="w-3.5 h-3.5 text-sky-400" />
              平台库:
            </span>
            <button
              v-for="tab in PLATFORM_TABS"
              :key="tab.key || 'all'"
              @click="selectPlatformTab(tab.key)"
              class="px-2.5 py-1 rounded-lg text-[11px] font-medium border transition cursor-pointer"
              :class="
                activePlatform === tab.key
                  ? tab.activeClass
                  : 'bg-slate-900 border-slate-800 text-slate-300 hover:border-slate-600 hover:text-white'
              "
            >
              {{ tab.label }}
            </button>
          </div>

          <div class="relative">
            <Search class="w-4 h-4 text-slate-400 absolute left-3.5 top-1/2 -translate-y-1/2" />
            <input
              v-model="query"
              type="text"
              autofocus
              :placeholder="activeTabMeta.hint"
              class="w-full pl-10 pr-28 py-2.5 rounded-xl bg-slate-900 border border-slate-700 text-sm text-slate-100 focus:outline-none focus:border-sky-500"
            />
            <button
              v-if="query && !loading && !loadingExternal"
              @click="query = ''"
              class="absolute right-3 top-1/2 -translate-y-1/2 text-xs text-slate-400 hover:text-slate-200 cursor-pointer"
            >
              清空
            </button>
            <div
              v-if="loading || loadingExternal"
              class="absolute right-3 top-1/2 -translate-y-1/2 flex items-center gap-1.5 text-xs text-sky-400"
            >
              <Loader2 class="w-4 h-4 animate-spin" />
              <span>{{ loading ? '检索本地库...' : '同步 Steam/外部库...' }}</span>
            </div>
          </div>

          <!-- 标题括号自动提取的本场快捷候选游戏（点击自动匹配 Steam，未命中则填入搜索） -->
          <div
            v-if="props.titleHints && props.titleHints.length > 0"
            class="flex flex-wrap items-center gap-1.5 text-[11px] px-2.5 py-2 rounded-xl bg-amber-500/8 border border-amber-500/25"
          >
            <span class="text-amber-300 font-medium shrink-0">⚡ 标题识别本场游戏（点击自动匹配 Steam）：</span>
            <button
              v-for="hint in props.titleHints"
              :key="hint"
              :disabled="Boolean(quickPickingHint)"
              @click="quickPickTitleHint(hint)"
              class="px-2.5 py-0.5 rounded-full border transition cursor-pointer inline-flex items-center gap-1 disabled:opacity-60"
              :class="
                props.selectedGameName && props.selectedGameName.includes(hint)
                  ? 'bg-amber-500 text-slate-950 border-amber-400 font-bold'
                  : 'bg-amber-500/12 border-amber-500/35 text-amber-200 hover:bg-amber-500/25'
              "
            >
              <Loader2 v-if="quickPickingHint === hint" class="w-3 h-3 animate-spin" />
              <span>{{ hint }}</span>
            </button>
          </div>

          <!-- 快捷入口：最近用过直选 + 高频快捷 -->
          <div class="flex flex-wrap items-center gap-1.5 text-[11px]">
            <template v-if="quickRecentGames.length > 0">
              <span class="text-amber-300/90 inline-flex items-center gap-1">
                <History class="w-3 h-3" />
                最近用过：
              </span>
              <button
                v-for="rg in quickRecentGames"
                :key="`recent-${rg.id}`"
                @click="emitSelectGame(rg)"
                class="px-2 py-0.5 rounded-md bg-amber-500/12 border border-amber-500/35 text-amber-200 hover:bg-amber-500/25 max-w-[140px] truncate cursor-pointer"
                :title="`一键选中最近用过的「${rg.name}」`"
              >
                {{ rg.name }}
              </button>
              <span class="text-slate-700 mx-0.5">|</span>
            </template>
            <span class="text-slate-500">快捷：</span>
            <button
              @click="quickSearchPreset('英雄联盟')"
              class="px-2 py-0.5 rounded-md bg-sky-500/10 border border-sky-500/30 text-sky-300 hover:bg-sky-500/20 cursor-pointer"
            >
              英雄联盟 (LOL)
            </button>
            <button
              @click="quickSearchPreset('Minecraft')"
              class="px-2 py-0.5 rounded-md bg-emerald-500/10 border border-emerald-500/30 text-emerald-300 hover:bg-emerald-500/20 cursor-pointer"
            >
              Minecraft
            </button>
            <button
              v-if="minecraftParent"
              @click="openAddChildForm(minecraftParent)"
              class="px-2 py-0.5 rounded-md bg-emerald-600/20 border border-emerald-500/40 text-emerald-200 hover:bg-emerald-600/30 inline-flex items-center gap-1 cursor-pointer"
            >
              <Boxes class="w-3 h-3" />
              + 新建 MC 整合包
            </button>
            <span v-if="activePlatform && activePlatform !== 'Steam'" class="text-slate-500 ml-auto hidden sm:inline">
              提示：当前已锁定 <strong class="text-slate-200">{{ activeTabMeta.label }}</strong> 库，不输入关键词即可直接逛热门条目
            </span>
          </div>

          <div v-if="errorMsg" class="px-3 py-2 rounded-lg bg-rose-950/60 border border-rose-500/40 text-xs text-rose-300 flex items-center gap-2">
            <AlertCircle class="w-4 h-4 shrink-0" />
            <span>{{ errorMsg }}</span>
          </div>
        </div>

        <div class="flex-1 overflow-y-auto p-4 space-y-5">
          <!-- 加载骨架 -->
          <div
            v-if="(loading || loadingExternal) && localGames.length === 0 && steamGames.length === 0 && bangumiGames.length === 0 && modrinthPacks.length === 0"
            class="py-10 text-center space-y-2"
          >
            <Loader2 class="w-7 h-7 text-sky-400 animate-spin mx-auto" />
            <div class="text-sm text-slate-200">
              正在检索 {{ activePlatform ? `${activeTabMeta.label} 平台库` : '本地库 / Steam / 主机掌机库 / Modrinth' }}...
            </div>
          </div>

          <!-- 1. 本地已收录游戏、整合包 & 常规环节 -->
          <div v-if="localGames.length > 0">
            <div class="text-xs font-medium text-slate-400 mb-2.5 flex items-center justify-between gap-2">
              <span class="inline-flex items-center gap-1.5">
                <FolderTree class="w-3.5 h-3.5 text-sky-400" />
                <span>已收录游戏 / 整合包 / 常规环节（最近用过优先 · 点击即选）</span>
              </span>
              <span v-if="loadingExternal" class="inline-flex items-center gap-1 text-[11px] text-sky-400/90">
                <Loader2 class="w-3 h-3 animate-spin" />
                同步外部库...
              </span>
            </div>
            <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
              <div
                v-for="g in localGames"
                :key="g.id"
                @click="emitSelectGame(g)"
                class="flex items-center gap-3 p-2 rounded-xl border bg-slate-950/60 hover:border-sky-500/60 hover:bg-slate-800/60 text-left transition cursor-pointer"
                :class="g.parent_id ? 'border-emerald-500/30 pl-3' : 'border-slate-800'"
              >
                <img
                  v-if="g.header_image"
                  :src="g.header_image"
                  class="w-20 h-11 object-cover rounded-md shrink-0 bg-slate-800"
                />
                <div
                  v-else
                  class="w-20 h-11 rounded-md shrink-0 flex items-center justify-center text-xs font-bold text-white"
                  :style="{ backgroundColor: g.color || '#3b82f6' }"
                >
                  {{ g.type === 'category' ? '环节' : '游戏' }}
                </div>
                <div class="min-w-0 flex-1">
                  <div class="flex items-center gap-1.5">
                    <span v-if="g.parent_id" class="text-emerald-400 text-xs font-bold">↳</span>
                    <span class="text-sm font-medium text-slate-100 truncate">{{ g.name }}</span>
                    <span
                      v-if="isRecentlyUsedGame(g.id)"
                      class="px-1.5 py-0.2 rounded bg-amber-500/15 border border-amber-500/35 text-[10px] text-amber-300 shrink-0"
                    >
                      最近用过
                    </span>
                  </div>
                  <div class="text-[11px] text-slate-400 truncate flex flex-wrap items-center gap-1 mt-1">
                    <span
                      v-if="g.parent"
                      class="px-1.5 py-0.2 rounded bg-emerald-500/15 text-emerald-300 text-[10px]"
                    >
                      {{ g.parent.name }} · {{ subKindLabel(g.sub_kind) }}
                    </span>
                    <template v-else-if="parsePlatforms(g.platforms).length > 0">
                      <span
                        v-for="pf in parsePlatforms(g.platforms).slice(0, 3)"
                        :key="pf"
                        class="px-1.5 py-0.2 rounded border text-[10px] font-medium"
                        :class="platformBadgeClass(pf)"
                      >
                        {{ pf }}
                      </span>
                    </template>
                    <span v-else-if="g.steam_appid">Steam #{{ g.steam_appid }}</span>
                    <span v-else>{{ g.genres || (g.type === 'category' ? '常规环节' : '非Steam游戏') }}</span>
                  </div>
                </div>
                <button
                  v-if="!g.parent_id && g.type === 'non_steam' && (g.name.toLowerCase().includes('minecraft') || g.name.includes('英雄联盟'))"
                  @click.stop="openAddChildForm(g)"
                  class="px-2 py-1 rounded-lg bg-slate-800 hover:bg-emerald-600/30 border border-slate-700 hover:border-emerald-500/50 text-[10px] text-emerald-300 shrink-0 cursor-pointer"
                  :title="`在 ${g.name} 下新建整合包或子项目`"
                >
                  + 子项
                </button>
              </div>
            </div>
          </div>

          <!-- 2. 主机 & 多平台游戏库（Switch / PSV / Xbox / PS5 / PS4 / PSP / 3DS / NDS / GBA / 手游） -->
          <div v-if="bangumiGames.length > 0">
            <div class="text-xs font-medium text-indigo-300 mb-2.5 flex items-center justify-between gap-2">
              <span class="inline-flex items-center gap-1.5">
                <Library class="w-3.5 h-3.5" />
                <span v-if="activePlatform && activePlatform !== 'Steam' && activePlatform !== 'Minecraft'">
                  {{ activeTabMeta.label }} 平台游戏库{{ query.trim() ? `（搜索「${query.trim()}」）` : '（热门榜单 · 点击一键入库）' }}
                </span>
                <span v-else>主机 / 掌机 / 多平台游戏库（Switch · PSV · Xbox · PS · 任天堂掌机 · 点击带封面入库）</span>
              </span>
              <span class="text-[10px] text-slate-500">数据源：Bangumi 游戏条目库</span>
            </div>
            <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
              <button
                v-for="bg in bangumiGames"
                :key="bg.bangumi_id"
                :disabled="importingKey === `bgm:${bg.bangumi_id}`"
                @click="pickBangumiCandidate(bg)"
                class="flex items-center gap-3 p-2 rounded-xl border border-indigo-500/25 bg-indigo-950/20 hover:border-indigo-400 hover:bg-indigo-950/40 text-left transition cursor-pointer disabled:opacity-50"
              >
                <img
                  v-if="bg.header_image"
                  :src="bg.header_image"
                  loading="lazy"
                  class="w-16 h-12 object-cover rounded-md shrink-0 bg-slate-800"
                />
                <div
                  v-else
                  class="w-16 h-12 rounded-md shrink-0 bg-indigo-900/40 flex items-center justify-center text-[11px] font-bold text-indigo-200"
                >
                  {{ bg.platforms?.[0] || 'GAME' }}
                </div>
                <div class="min-w-0 flex-1 space-y-1">
                  <div class="text-sm font-medium text-slate-100 truncate" :title="bg.name">
                    {{ bg.name }}
                  </div>
                  <div class="flex flex-wrap items-center gap-1">
                    <span
                      v-for="pf in (bg.platforms || []).slice(0, 4)"
                      :key="pf"
                      class="px-1.5 py-0.2 rounded border text-[10px] font-medium"
                      :class="platformBadgeClass(pf)"
                    >
                      {{ pf }}
                    </span>
                    <span v-if="bg.release_date" class="text-[10px] text-slate-400 font-mono">
                      {{ bg.release_date.slice(0, 4) }}
                    </span>
                  </div>
                  <div class="text-[11px] text-indigo-300/80 truncate">
                    {{
                      importingKey === `bgm:${bg.bangumi_id}`
                        ? '正在导入平台游戏元数据...'
                        : bg.genres && bg.genres.length > 0
                          ? bg.genres.join(' / ')
                          : bg.name_en || `Bangumi #${bg.bangumi_id}`
                    }}
                  </div>
                </div>
              </button>
            </div>
          </div>

          <!-- 3. Steam 实时搜索结果 -->
          <div v-if="steamGames.length > 0">
            <div class="text-xs font-medium text-sky-400 mb-2.5 flex flex-wrap items-center justify-between gap-2">
              <span>Steam 商店搜索结果（点击自动拉取官方海报与分类标签入库）</span>
              <span v-if="clientSteamActive" class="text-[10px] text-emerald-400/90">
                ✓ 已启用油猴本机网络并发直连 Steam + 公开镜像兜底
              </span>
            </div>
            <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
              <button
                v-for="st in steamGames"
                :key="st.appid"
                :disabled="importingKey === `steam:${st.appid}`"
                @click="pickSteamCandidate(st)"
                class="flex items-center gap-3 p-2 rounded-xl border border-slate-800 bg-slate-950/40 hover:border-sky-500 hover:bg-sky-500/10 text-left transition cursor-pointer disabled:opacity-50"
              >
                <img
                  :src="st.header_image"
                  class="w-24 h-11 object-cover rounded-md shrink-0 bg-slate-800"
                />
                <div class="min-w-0 flex-1">
                  <div class="text-sm font-medium text-slate-100 truncate" :title="st.name">{{ st.name }}</div>
                  <div class="text-[11px] text-sky-400 flex items-center gap-1.5">
                    <span>
                      {{ importingKey === `steam:${st.appid}` ? '正在同步 Steam 元数据...' : `Steam AppID: ${st.appid}` }}
                    </span>
                    <span
                      v-if="st.from_client"
                      class="px-1.5 py-0.2 rounded bg-emerald-500/15 border border-emerald-500/35 text-[10px] text-emerald-300"
                    >
                      本机直连
                    </span>
                  </div>
                </div>
              </button>
            </div>
          </div>

          <!-- 4. Minecraft Modrinth 整合包检索结果 -->
          <div v-if="modrinthPacks.length > 0">
            <div class="text-xs font-medium text-emerald-400 mb-2.5 flex items-center gap-1.5">
              <Boxes class="w-3.5 h-3.5" />
              <span>Modrinth · Minecraft 整合包库（点击自动归类到 Minecraft 名下并带图标入库）</span>
            </div>
            <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
              <button
                v-for="pack in modrinthPacks"
                :key="pack.project_id"
                :disabled="importingKey === `mr:${pack.project_id}`"
                @click="pickModrinthCandidate(pack)"
                class="flex items-center gap-3 p-2 rounded-xl border border-emerald-500/25 bg-emerald-950/20 hover:border-emerald-400 hover:bg-emerald-950/40 text-left transition cursor-pointer disabled:opacity-50"
              >
                <img
                  v-if="pack.icon_url"
                  :src="pack.icon_url"
                  class="w-11 h-11 object-cover rounded-lg shrink-0 bg-slate-800"
                />
                <div
                  v-else
                  class="w-11 h-11 rounded-lg shrink-0 bg-emerald-600/30 flex items-center justify-center text-emerald-300 font-bold text-xs"
                >
                  MC
                </div>
                <div class="min-w-0 flex-1">
                  <div class="text-sm font-medium text-slate-100 truncate">{{ pack.title }}</div>
                  <div class="text-[11px] text-emerald-300/80 truncate">
                    {{ importingKey === `mr:${pack.project_id}` ? '正在创建整合包条目...' : (pack.description || `Modrinth · ${pack.slug}`) }}
                  </div>
                </div>
              </button>
            </div>
          </div>

          <!-- 空状态引导 -->
          <div
            v-if="!loading && !loadingExternal && externalSearched && hasSearched && query.trim() && localGames.length === 0 && steamGames.length === 0 && bangumiGames.length === 0 && modrinthPacks.length === 0"
            class="p-6 rounded-xl bg-slate-950/80 border border-dashed border-slate-700 text-center space-y-3"
          >
            <div class="text-sm font-medium text-slate-200">
              当前平台库未直接匹配到「<span class="text-amber-300">{{ query }}</span>」
            </div>
            <p class="text-xs text-slate-400 max-w-md mx-auto leading-relaxed">
              可切换「全部平台」放宽搜索，或直接一键创建自定义条目（自动带上当前所选主机平台标签）。
            </p>
            <div class="flex flex-wrap items-center justify-center gap-2 pt-1">
              <button
                v-if="activePlatform"
                @click="selectPlatformTab('')"
                class="px-3.5 py-2 rounded-xl bg-slate-800 hover:bg-slate-700 text-xs font-medium text-slate-200 cursor-pointer"
              >
                切回「全部平台」再搜一次
              </button>
              <button
                v-if="minecraftParent"
                @click="quickCreateNonSteamFromQuery(true)"
                class="px-4 py-2 rounded-xl bg-emerald-600 hover:bg-emerald-500 text-xs font-semibold text-white inline-flex items-center gap-1.5 cursor-pointer"
              >
                <Boxes class="w-3.5 h-3.5" />
                作为 Minecraft 整合包创建
              </button>
              <button
                @click="quickCreateNonSteamFromQuery(false)"
                class="px-4 py-2 rounded-xl bg-indigo-600 hover:bg-indigo-500 text-xs font-semibold text-white inline-flex items-center gap-1.5 cursor-pointer"
              >
                <Plus class="w-3.5 h-3.5" />
                直接创建「{{ query.trim() }}」{{ activePlatform && activePlatform !== 'Steam' ? `(${activePlatform})` : '' }}
              </button>
            </div>
          </div>

          <!-- 手动创建自定义游戏 / 主机游戏 / 整合包表单 -->
          <div class="pt-2 border-t border-slate-800/80">
            <button
              v-if="!showCustomForm"
              @click="openManualCreateForm"
              class="text-xs text-slate-400 hover:text-sky-400 flex items-center gap-1.5 cursor-pointer"
            >
              <Plus class="w-3.5 h-3.5" />
              手动新建自定义主机游戏（Switch / PSV / Xbox 等） / Minecraft 整合包 / 赛事子项目
            </button>

            <div v-else class="bg-slate-950/80 border border-slate-800 rounded-xl p-4 space-y-3">
              <div class="text-xs font-semibold text-slate-200 flex items-center gap-1.5">
                <FolderTree class="w-3.5 h-3.5 text-emerald-400" />
                <span>创建自定义游戏 / 主机掌机条目 / 父子整合包</span>
              </div>

              <!-- 所属平台多选 -->
              <div class="space-y-1">
                <label class="block text-[11px] text-slate-400">所属主机 / 平台（可多选）</label>
                <div class="flex flex-wrap gap-1.5">
                  <button
                    v-for="pf in CUSTOM_PLATFORM_CHOICES"
                    :key="pf"
                    type="button"
                    @click="toggleCustomPlatform(pf)"
                    class="px-2.5 py-1 rounded-md text-[11px] font-medium border transition cursor-pointer"
                    :class="
                      customPlatforms.includes(pf)
                        ? platformBadgeClass(pf) + ' ring-1 ring-white/40'
                        : 'bg-slate-900 border-slate-700 text-slate-400 hover:text-slate-200'
                    "
                  >
                    {{ pf }}
                  </button>
                </div>
              </div>

              <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                <div>
                  <label class="block text-[11px] text-slate-400 mb-1">隶属父游戏（如选 Minecraft 则自动归入其整合包树）</label>
                  <select
                    v-model.number="customParentId"
                    class="w-full px-3 py-1.5 rounded-lg bg-slate-900 border border-slate-700 text-xs text-slate-100"
                  >
                    <option :value="0">无父级（独立游戏）</option>
                    <option v-for="p in parentCatalog" :key="p.id" :value="p.id">
                      归入：{{ p.name }}
                    </option>
                  </select>
                </div>
                <div v-if="customParentId > 0">
                  <label class="block text-[11px] text-slate-400 mb-1">子项目形态</label>
                  <select
                    v-model="customSubKind"
                    class="w-full px-3 py-1.5 rounded-lg bg-slate-900 border border-slate-700 text-xs text-slate-100"
                  >
                    <option value="modpack">整合包 / 大型模组 (Modpack)</option>
                    <option value="spinoff">同宇宙衍生模式 (Spinoff)</option>
                    <option value="event">跨多场大型赛事/活动 (Event)</option>
                  </select>
                </div>
              </div>
              <div class="grid grid-cols-1 sm:grid-cols-3 gap-2">
                <input
                  v-model="customName"
                  placeholder="标准名称 (如：女神异闻录4 黄金版 / 龙与地上村)"
                  class="px-3 py-1.5 rounded-lg bg-slate-900 border border-slate-700 text-xs text-slate-100"
                />
                <input
                  v-model="customAliases"
                  placeholder="常见俗称别名 (逗号分隔，如 P4G)"
                  class="px-3 py-1.5 rounded-lg bg-slate-900 border border-slate-700 text-xs text-slate-100"
                />
                <input
                  v-model="customGenres"
                  placeholder="类型标签 (如 JRPG / 动作冒险)"
                  class="px-3 py-1.5 rounded-lg bg-slate-900 border border-slate-700 text-xs text-slate-100"
                />
              </div>
              <div class="flex justify-end gap-2">
                <button @click="showCustomForm = false" class="px-3 py-1 text-xs text-slate-400 cursor-pointer">
                  取消
                </button>
                <button
                  @click="submitCustomGame"
                  class="px-3.5 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-xs font-medium text-white cursor-pointer"
                >
                  创建并选中
                </button>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  </Teleport>
</template>
