<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  CopyCheck,
  Edit3,
  Image as ImageIcon,
  Layers,
  Loader2,
  Merge,
  Plus,
  RefreshCw,
  Search,
  Sparkles,
  Trash2,
  Upload,
  Wand2,
  X,
} from 'lucide-vue-next'
import {
  api,
  type AdminDuplicateGamePair,
  type AdminEnrichSuggestion,
  type AdminGameItem,
  type AdminGameSummary,
  type AdminMergePreview,
  type BangumiCandidate,
  type SteamCandidate,
} from '../../api/client'

const emit = defineEmits<{
  (e: 'toast', type: 'ok' | 'err', text: string): void
  (e: 'changed'): void
}>()

type SubTab = 'catalog' | 'duplicates' | 'enrich'
type HealthFilter =
  | 'all'
  | 'no_cover'
  | 'cover_issue'
  | 'no_platforms'
  | 'no_genres'
  | 'no_release_date'
  | 'no_ext_id'
  | 'english_name'
  | 'has_parent'
  | 'orphans'
type SortKey = 'sessions' | 'ai_drafts' | 'segments' | 'missing' | 'id_desc' | 'name'

const subTab = ref<SubTab>('catalog')
const loading = ref(false)
const games = ref<AdminGameItem[]>([])
const summary = ref<AdminGameSummary>({
  total: 0,
  steam: 0,
  non_steam: 0,
  category: 0,
  no_cover: 0,
  portrait_or_low_res: 0,
  missing_platforms: 0,
  missing_genres: 0,
  missing_release: 0,
  missing_name_en: 0,
  missing_ext_id: 0,
  english_only_name: 0,
  orphans: 0,
  has_parent: 0,
})
const standardPlatforms = ref<string[]>([
  'Steam', 'PC', 'Switch', 'Switch 2', 'PS5', 'PS4', 'PS3', 'Xbox', 'PSP', 'PSV', '3DS', 'NDS', 'GBA', '手游',
])
const standardGenres = ref<string[]>([
  '动作', '冒险', '角色扮演', '策略', '肉鸽', '模拟', '生存', '沙盒', '休闲',
  '独立', '联机', '恐怖', '解谜', '战棋', '竞速', '音游', '卡牌', '射击',
  '格斗', 'MOBA', '自走棋', '视觉小说', '棋牌', '体育',
])

const query = ref('')
const healthFilter = ref<HealthFilter>('all')
const sortKey = ref<SortKey>('sessions')
const page = ref(1)
const PAGE_SIZE = 30

// Multi-select batch
const selectedIds = ref<Set<number>>(new Set())
const batchPlatValue = ref('')
const batchGenreValue = ref('')
const batchParentId = ref<number | ''>('')
const batchBusy = ref(false)

// Duplicates & Merge Preview
const duplicates = ref<AdminDuplicateGamePair[]>([])
const dupLoading = ref(false)
const mergeSrcInput = ref<number | ''>('')
const mergeDstInput = ref<number | ''>('')
const mergePreview = ref<AdminMergePreview | null>(null)
const mergeBusy = ref(false)

// Enrich wizard
const enrichScanning = ref(false)
const enrichApplying = ref(false)
const enrichScanned = ref(0)
const enrichSuggestions = ref<AdminEnrichSuggestion[]>([])
const enrichChecked = ref<Set<number>>(new Set())

// Edit Drawer / Modal
const editingGame = ref<AdminGameItem | null>(null)
const editSaving = ref(false)
const coverUploading = ref(false)
const coverDragOver = ref(false)
const coverFileInput = ref<HTMLInputElement | null>(null)
const editForm = ref({
  type: 'non_steam' as 'steam' | 'non_steam' | 'category',
  name: '',
  name_en: '',
  aliases: '',
  steam_appid: '' as number | '',
  bangumi_id: '' as number | '',
  platforms: '',
  genres: '',
  release_date: '',
  quick_tags: '',
  sub_kind: '',
  parent_id: '' as number | '',
  header_image: '',
  color: '#3b82f6',
})

// External lookup inside Edit / Create modal
const extSearchQuery = ref('')
const extSearching = ref(false)
const extSteamResults = ref<SteamCandidate[]>([])
const extBangumiResults = ref<BangumiCandidate[]>([])

// Create Modal
const showCreateModal = ref(false)
const createSaving = ref(false)
const createSearchQuery = ref('')
const createSearching = ref(false)
const createSteamResults = ref<SteamCandidate[]>([])
const createBangumiResults = ref<BangumiCandidate[]>([])
const createForm = ref({
  type: 'non_steam' as 'steam' | 'non_steam' | 'category',
  name: '',
  name_en: '',
  aliases: '',
  steam_appid: '' as number | '',
  bangumi_id: '' as number | '',
  platforms: '',
  genres: '',
  release_date: '',
  header_image: '',
  quick_tags: '',
  sub_kind: '',
  parent_id: '' as number | '',
  color: '',
})

function notify(type: 'ok' | 'err', text: string) {
  emit('toast', type, text)
}

async function loadGames() {
  loading.value = true
  try {
    const res = await api.admin.listGames()
    games.value = res.items || []
    if (res.summary) summary.value = res.summary
    if (res.standard_platforms?.length) standardPlatforms.value = res.standard_platforms
    if (res.standard_genres?.length) standardGenres.value = res.standard_genres
  } catch (e: any) {
    notify('err', e.message || '加载游戏库失败')
  } finally {
    loading.value = false
  }
}

async function loadDuplicates() {
  dupLoading.value = true
  try {
    const res = await api.admin.detectDuplicateGames()
    duplicates.value = res.items || []
  } catch (e: any) {
    notify('err', e.message || '重复检测失败')
  } finally {
    dupLoading.value = false
  }
}

const parentGameOptions = computed(() =>
  games.value
    .filter((g) => !g.parent_id && g.type !== 'category' && g.id !== editingGame.value?.id)
    .sort((a, b) => (b.session_count || 0) - (a.session_count || 0))
)

const filteredGames = computed(() => {
  const q = query.value.trim().toLowerCase()
  const hf = healthFilter.value
  const list = games.value.filter((g) => {
    if (hf !== 'all') {
      const flags = g.missing_flags || []
      if (hf === 'orphans') {
        if (!g.is_orphan) return false
      } else if (hf === 'has_parent') {
        if (!g.parent_id && !(g.children_count && g.children_count > 0)) return false
      } else {
        if (!flags.includes(hf)) return false
      }
    }
    if (!q) return true
    return (
      String(g.id) === q ||
      g.name.toLowerCase().includes(q) ||
      (g.name_en || '').toLowerCase().includes(q) ||
      (g.aliases || '').toLowerCase().includes(q) ||
      (g.platforms || '').toLowerCase().includes(q) ||
      (g.genres || '').toLowerCase().includes(q) ||
      (g.steam_appid ? String(g.steam_appid).includes(q) : false) ||
      (g.bangumi_id ? String(g.bangumi_id).includes(q) : false)
    )
  })

  const copy = list.slice()
  copy.sort((a, b) => {
    switch (sortKey.value) {
      case 'sessions':
        return (b.session_count || 0) - (a.session_count || 0) || (b.ai_draft_count || 0) - (a.ai_draft_count || 0)
      case 'ai_drafts':
        return (b.ai_draft_count || 0) - (a.ai_draft_count || 0) || b.id - a.id
      case 'segments':
        return (b.segment_count || 0) - (a.segment_count || 0) || (b.session_count || 0) - (a.session_count || 0)
      case 'missing':
        return (b.missing_flags?.length || 0) - (a.missing_flags?.length || 0) || (b.session_count || 0) - (a.session_count || 0)
      case 'name':
        return a.name.localeCompare(b.name, 'zh-CN')
      default:
        return b.id - a.id
    }
  })
  return copy
})

const totalPages = computed(() => Math.max(1, Math.ceil(filteredGames.value.length / PAGE_SIZE)))
const pagedGames = computed(() => {
  const start = (page.value - 1) * PAGE_SIZE
  return filteredGames.value.slice(start, start + PAGE_SIZE)
})

watch([query, healthFilter, sortKey], () => {
  page.value = 1
})

function toggleSelect(id: number) {
  const next = new Set(selectedIds.value)
  if (next.has(id)) next.delete(id)
  else next.add(id)
  selectedIds.value = next
}

const allPageSelected = computed(
  () => pagedGames.value.length > 0 && pagedGames.value.every((g) => selectedIds.value.has(g.id))
)

function toggleSelectPage() {
  const next = new Set(selectedIds.value)
  if (allPageSelected.value) {
    for (const g of pagedGames.value) next.delete(g.id)
  } else {
    for (const g of pagedGames.value) {
      if (g.type !== 'category') next.add(g.id)
    }
  }
  selectedIds.value = next
}

function clearSelection() {
  selectedIds.value = new Set()
}

// --- Edit Modal ---
function openEdit(g: AdminGameItem) {
  editingGame.value = g
  editForm.value = {
    type: g.type,
    name: g.name || '',
    name_en: g.name_en || '',
    aliases: g.aliases || '',
    steam_appid: g.steam_appid ?? '',
    bangumi_id: g.bangumi_id ?? '',
    platforms: g.platforms || '',
    genres: g.genres || '',
    release_date: g.release_date || '',
    quick_tags: g.quick_tags || '',
    sub_kind: g.sub_kind || '',
    parent_id: g.parent_id ?? '',
    header_image: g.header_image || '',
    color: g.color || '#3b82f6',
  }
  extSearchQuery.value = g.name || g.name_en || ''
  extSteamResults.value = []
  extBangumiResults.value = []
}

function toggleCSVChip(field: 'platforms' | 'genres', tag: string, target: { platforms: string; genres: string }) {
  const list = target[field]
    .split(/[,，、]/)
    .map((s) => s.trim())
    .filter(Boolean)
  const idx = list.findIndex((x) => x.toLowerCase() === tag.toLowerCase())
  if (idx >= 0) list.splice(idx, 1)
  else list.push(tag)
  target[field] = list.join(',')
}

function hasCSVChip(raw: string, tag: string): boolean {
  return raw
    .split(/[,，、]/)
    .map((s) => s.trim().toLowerCase())
    .includes(tag.toLowerCase())
}

async function runExternalSearch(mode: 'edit' | 'create') {
  const q = (mode === 'edit' ? extSearchQuery.value : createSearchQuery.value).trim()
  if (!q) return
  if (mode === 'edit') extSearching.value = true
  else createSearching.value = true
  try {
    const res = await api.searchGamesForTagging(q, true, undefined, '', true)
    if (mode === 'edit') {
      extSteamResults.value = (res.steam || []).slice(0, 6)
      extBangumiResults.value = (res.bangumi || []).slice(0, 6)
    } else {
      createSteamResults.value = (res.steam || []).slice(0, 6)
      createBangumiResults.value = (res.bangumi || []).slice(0, 6)
    }
  } catch (e: any) {
    notify('err', e.message || '外部库检索失败')
  } finally {
    if (mode === 'edit') extSearching.value = false
    else createSearching.value = false
  }
}

function applySteamCandidate(cand: SteamCandidate, target: typeof editForm.value, overwrite: boolean) {
  target.steam_appid = cand.appid
  target.type = 'steam'
  if (overwrite || !target.name) target.name = cand.name
  if (overwrite || !target.name_en) target.name_en = cand.name_en || target.name_en
  if (overwrite || !target.header_image) target.header_image = cand.header_image
  if (overwrite || !target.genres) target.genres = cand.genres || target.genres
  if (overwrite || !target.release_date) target.release_date = cand.release_date || target.release_date
  if (!hasCSVChip(target.platforms, 'Steam')) {
    target.platforms = target.platforms ? `${target.platforms},Steam` : 'Steam'
  }
  notify('ok', `已回填 Steam #${cand.appid}（点击保存后落盘并本地化封面）`)
}

function applyBangumiCandidate(cand: BangumiCandidate, target: typeof editForm.value, overwrite: boolean) {
  target.bangumi_id = cand.bangumi_id
  if (overwrite || !target.name) target.name = cand.name
  if (overwrite || !target.name_en) target.name_en = cand.name_en || target.name_en
  if (overwrite || !target.header_image) target.header_image = cand.header_image || target.header_image
  const rel = cand.release_date || cand.air_date || ''
  if (overwrite || !target.release_date) target.release_date = rel || target.release_date
  if (cand.platforms?.length && (overwrite || !target.platforms)) {
    target.platforms = cand.platforms.join(',')
  }
  if (cand.genres?.length && (overwrite || !target.genres)) {
    target.genres = cand.genres.join(',')
  }
  notify('ok', `已回填 Bangumi #${cand.bangumi_id}（点击保存后落盘并本地化封面）`)
}

async function saveEdit() {
  if (!editingGame.value) return
  editSaving.value = true
  try {
    const payload: Parameters<typeof api.admin.patchGame>[1] = {
      type: editForm.value.type,
      name: editForm.value.name,
      name_en: editForm.value.name_en,
      aliases: editForm.value.aliases,
      platforms: editForm.value.platforms,
      genres: editForm.value.genres,
      release_date: editForm.value.release_date,
      quick_tags: editForm.value.quick_tags,
      sub_kind: editForm.value.sub_kind,
      header_image: editForm.value.header_image,
      color: editForm.value.color,
    }
    if (editForm.value.parent_id === '' || editForm.value.parent_id === 0) {
      payload.clear_parent = true
    } else {
      payload.parent_id = Number(editForm.value.parent_id)
    }
    if (editForm.value.steam_appid === '' || editForm.value.steam_appid === 0) {
      payload.clear_steam_appid = true
    } else {
      payload.steam_appid = Number(editForm.value.steam_appid)
    }
    if (editForm.value.bangumi_id === '' || editForm.value.bangumi_id === 0) {
      payload.clear_bangumi_id = true
    } else {
      payload.bangumi_id = Number(editForm.value.bangumi_id)
    }

    const res = await api.admin.patchGame(editingGame.value.id, payload)
    notify('ok', `游戏 #${res.game.id}「${res.game.name}」已保存`)
    editingGame.value = null
    await loadGames()
    emit('changed')
  } catch (e: any) {
    notify('err', e.message || '保存游戏失败')
  } finally {
    editSaving.value = false
  }
}

async function uploadCoverFile(file: File) {
  if (!editingGame.value) return
  coverUploading.value = true
  try {
    const res = await api.admin.uploadGameCover(editingGame.value.id, file)
    editForm.value.header_image = res.header_image
    editingGame.value = {
      ...editingGame.value,
      header_image: res.header_image,
      cover_meta: res.cover_meta,
    }
    const idx = games.value.findIndex((g) => g.id === editingGame.value?.id)
    if (idx >= 0) {
      games.value[idx] = { ...games.value[idx], header_image: res.header_image, cover_meta: res.cover_meta }
    }
    notify('ok', `封面已上传并生效（${res.cover_meta.width || '?'}×${res.cover_meta.height || '?'}）`)
    emit('changed')
  } catch (e: any) {
    notify('err', e.message || '封面上传失败')
  } finally {
    coverUploading.value = false
  }
}

function handleCoverFileInput(ev: Event) {
  const f = (ev.target as HTMLInputElement).files?.[0]
  if (f) void uploadCoverFile(f)
  ;(ev.target as HTMLInputElement).value = ''
}

function handleCoverDrop(ev: DragEvent) {
  coverDragOver.value = false
  const f = ev.dataTransfer?.files?.[0]
  if (f && f.type.startsWith('image/')) {
    void uploadCoverFile(f)
  }
}

function handleWindowPaste(ev: ClipboardEvent) {
  if (!editingGame.value) return
  const items = ev.clipboardData?.items
  if (!items) return
  for (const item of Array.from(items)) {
    if (item.type.startsWith('image/')) {
      const f = item.getAsFile()
      if (f) {
        ev.preventDefault()
        void uploadCoverFile(f)
        return
      }
    }
  }
}

// --- Create Modal ---
function openCreateModal() {
  createForm.value = {
    type: 'non_steam',
    name: '',
    name_en: '',
    aliases: '',
    steam_appid: '',
    bangumi_id: '',
    platforms: '',
    genres: '',
    release_date: '',
    header_image: '',
    quick_tags: '',
    sub_kind: '',
    parent_id: '',
    color: '',
  }
  createSearchQuery.value = ''
  createSteamResults.value = []
  createBangumiResults.value = []
  showCreateModal.value = true
}

async function submitCreate() {
  if (!createForm.value.name.trim() && !createForm.value.steam_appid && !createForm.value.bangumi_id) {
    notify('err', '请填写游戏名称或指定 Steam / Bangumi ID')
    return
  }
  createSaving.value = true
  try {
    const created = await api.admin.createGame({
      type: createForm.value.type,
      name: createForm.value.name.trim(),
      name_en: createForm.value.name_en.trim(),
      aliases: createForm.value.aliases.trim(),
      steam_appid: createForm.value.steam_appid ? Number(createForm.value.steam_appid) : undefined,
      bangumi_id: createForm.value.bangumi_id ? Number(createForm.value.bangumi_id) : undefined,
      platforms: createForm.value.platforms,
      genres: createForm.value.genres,
      release_date: createForm.value.release_date.trim(),
      header_image: createForm.value.header_image.trim(),
      quick_tags: createForm.value.quick_tags.trim(),
      sub_kind: createForm.value.sub_kind,
      parent_id: createForm.value.parent_id ? Number(createForm.value.parent_id) : undefined,
      color: createForm.value.color.trim() || undefined,
    })
    notify('ok', `已新建游戏 #${created.id}「${created.name}」`)
    showCreateModal.value = false
    await loadGames()
    emit('changed')
  } catch (e: any) {
    notify('err', e.message || '新建游戏失败')
  } finally {
    createSaving.value = false
  }
}

// --- Delete Orphan ---
async function handleDeleteGame(g: AdminGameItem) {
  if (!window.confirm(`确定彻底删除 0 引用孤儿游戏 #${g.id}「${g.name}」吗？（将同步清理本地封面文件）`)) return
  try {
    await api.admin.deleteGame(g.id)
    notify('ok', `已删除游戏 #${g.id}「${g.name}」`)
    selectedIds.value.delete(g.id)
    await loadGames()
    emit('changed')
  } catch (e: any) {
    notify('err', e.message || '删除失败')
  }
}

// --- Merge Preview & Execute ---
async function openMergePreview(srcId?: number, dstId?: number) {
  const s = srcId ?? Number(mergeSrcInput.value)
  const d = dstId ?? Number(mergeDstInput.value)
  if (!s || !d || s === d) {
    notify('err', '请指定两个不同的游戏 ID')
    return
  }
  mergeBusy.value = true
  try {
    mergePreview.value = await api.admin.previewMergeGames(s, d)
  } catch (e: any) {
    notify('err', e.message || '获取合并预览失败')
  } finally {
    mergeBusy.value = false
  }
}

async function confirmMerge() {
  if (!mergePreview.value) return
  mergeBusy.value = true
  try {
    const res = await api.admin.mergeGames(mergePreview.value.source_game.id, mergePreview.value.target_game.id)
    notify(
      'ok',
      `合并成功：#${res.deleted_game} → #${res.merged_into}（迁人工段 ${res.moved_segments}，改写 AI 草稿 ${res.updated_ai_drafts}，迁子项 ${res.moved_children}）`
    )
    mergePreview.value = null
    mergeSrcInput.value = ''
    mergeDstInput.value = ''
    await loadGames()
    if (subTab.value === 'duplicates') await loadDuplicates()
    emit('changed')
  } catch (e: any) {
    notify('err', e.message || '合并游戏失败')
  } finally {
    mergeBusy.value = false
  }
}

// --- Batch Actions ---
async function runBatch(
  action: 'add_platforms' | 'add_genres' | 'set_parent' | 'normalize_vocab' | 'delete_orphans',
  opts?: { all?: boolean }
) {
  const ids = opts?.all ? [] : Array.from(selectedIds.value)
  if (!opts?.all && ids.length === 0) {
    notify('err', '请先勾选至少一款游戏')
    return
  }
  if (action === 'delete_orphans') {
    const label = opts?.all ? '全部 0 引用孤儿游戏' : `选中的 ${ids.length} 款游戏中的 0 引用孤儿`
    if (!window.confirm(`确定清理${label}吗？（有人工切片/AI草稿/子项的游戏会被自动保护跳过）`)) return
  }
  batchBusy.value = true
  try {
    const res = await api.admin.batchGames({
      action,
      game_ids: ids,
      value: action === 'add_platforms' ? batchPlatValue.value : action === 'add_genres' ? batchGenreValue.value : '',
      parent_id: action === 'set_parent' ? (batchParentId.value ? Number(batchParentId.value) : null) : undefined,
      sub_kind: action === 'set_parent' && batchParentId.value ? 'modpack' : '',
    })
    notify('ok', `批量操作完成：共更新 ${res.affected} 款游戏`)
    batchPlatValue.value = ''
    batchGenreValue.value = ''
    batchParentId.value = ''
    clearSelection()
    await loadGames()
    emit('changed')
  } catch (e: any) {
    notify('err', e.message || '批量操作失败')
  } finally {
    batchBusy.value = false
  }
}

// --- Enrich Wizard ---
async function scanEnrich(gameIds?: number[]) {
  subTab.value = 'enrich'
  enrichScanning.value = true
  enrichSuggestions.value = []
  enrichChecked.value = new Set()
  try {
    const res = await api.admin.previewEnrichGames(gameIds, 25)
    enrichScanned.value = res.scanned
    enrichSuggestions.value = res.suggestions || []
    enrichChecked.value = new Set(enrichSuggestions.value.map((s) => s.game_id))
    if (enrichSuggestions.value.length === 0) {
      notify('ok', `已扫描 ${res.scanned} 款游戏，暂无新的高置信度外部元数据可补全`)
    }
  } catch (e: any) {
    notify('err', e.message || '元数据扫描失败')
  } finally {
    enrichScanning.value = false
  }
}

function toggleEnrichCheck(gid: number) {
  const next = new Set(enrichChecked.value)
  if (next.has(gid)) next.delete(gid)
  else next.add(gid)
  enrichChecked.value = next
}

async function applyEnrichSelected() {
  const items = enrichSuggestions.value
    .filter((s) => enrichChecked.value.has(s.game_id))
    .map((s) => ({
      game_id: s.game_id,
      proposed: s.proposed,
      bangumi_id: s.bangumi_id,
      overwrite: false,
    }))
  if (items.length === 0) {
    notify('err', '请至少勾选 1 条补全建议')
    return
  }
  enrichApplying.value = true
  try {
    const res = await api.admin.applyEnrichGames(items)
    notify('ok', `已批量补全 ${res.updated} 款游戏的元数据与本地封面`)
    enrichSuggestions.value = enrichSuggestions.value.filter((s) => !enrichChecked.value.has(s.game_id))
    enrichChecked.value = new Set()
    await loadGames()
    emit('changed')
  } catch (e: any) {
    notify('err', e.message || '应用补全失败')
  } finally {
    enrichApplying.value = false
  }
}

function flagLabel(f: string): { text: string; cls: string } {
  switch (f) {
    case 'no_cover':
      return { text: '缺封面', cls: 'bg-rose-500/20 text-rose-300 border-rose-500/30' }
    case 'cover_issue':
      return { text: '竖图/低清', cls: 'bg-amber-500/20 text-amber-200 border-amber-500/30' }
    case 'no_platforms':
      return { text: '缺平台', cls: 'bg-slate-800 text-slate-300 border-slate-700' }
    case 'no_genres':
      return { text: '缺类型', cls: 'bg-slate-800 text-slate-300 border-slate-700' }
    case 'no_release_date':
      return { text: '缺发售日', cls: 'bg-slate-800 text-slate-400 border-slate-700' }
    case 'no_ext_id':
      return { text: '无外源ID', cls: 'bg-indigo-500/15 text-indigo-300 border-indigo-500/30' }
    case 'english_name':
      return { text: '纯英文名', cls: 'bg-sky-500/15 text-sky-300 border-sky-500/30' }
    default:
      return { text: f, cls: 'bg-slate-800 text-slate-400 border-slate-700' }
  }
}

function coverBadge(g: AdminGameItem): { text: string; cls: string } | null {
  const cm = g.cover_meta
  if (!g.header_image || (cm?.is_local && !cm.exists)) {
    return { text: '缺封面', cls: 'bg-rose-500/20 text-rose-300' }
  }
  if (!cm?.width || !cm?.height) return null
  if (cm.low_res) return { text: `${cm.width}×${cm.height} 低清`, cls: 'bg-rose-500/20 text-rose-200' }
  if (cm.orientation === 'portrait') return { text: `${cm.width}×${cm.height} 竖图`, cls: 'bg-amber-500/20 text-amber-200' }
  return { text: `${cm.width}×${cm.height}`, cls: 'bg-slate-800/80 text-slate-400' }
}

onMounted(() => {
  void loadGames()
  window.addEventListener('paste', handleWindowPaste)
})
onUnmounted(() => {
  window.removeEventListener('paste', handleWindowPaste)
})
</script>

<template>
  <div class="space-y-4">
    <!-- 顶部子页签 + 主操作 -->
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="inline-flex rounded-xl bg-slate-900 border border-slate-800 p-1 text-xs">
        <button
          @click="subTab = 'catalog'; loadGames()"
          class="px-3 py-1.5 rounded-lg font-medium cursor-pointer transition"
          :class="subTab === 'catalog' ? 'bg-emerald-500/20 text-emerald-300' : 'text-slate-400 hover:text-white'"
        >
          全量游戏库 ({{ summary.total }})
        </button>
        <button
          @click="subTab = 'duplicates'; loadDuplicates()"
          class="px-3 py-1.5 rounded-lg font-medium cursor-pointer inline-flex items-center gap-1 transition"
          :class="subTab === 'duplicates' ? 'bg-amber-500/20 text-amber-200' : 'text-slate-400 hover:text-white'"
        >
          <CopyCheck class="w-3.5 h-3.5" /> 重复检测
          <span v-if="duplicates.length > 0" class="px-1.5 rounded-full bg-amber-500/30 text-[10px]">{{ duplicates.length }}</span>
        </button>
        <button
          @click="subTab = 'enrich'"
          class="px-3 py-1.5 rounded-lg font-medium cursor-pointer inline-flex items-center gap-1 transition"
          :class="subTab === 'enrich' ? 'bg-sky-500/20 text-sky-200' : 'text-slate-400 hover:text-white'"
        >
          <Wand2 class="w-3.5 h-3.5" /> 批量补全向导
        </button>
      </div>

      <div class="flex flex-wrap items-center gap-2 text-xs">
        <button
          @click="openCreateModal"
          class="px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white font-semibold inline-flex items-center gap-1 cursor-pointer"
        >
          <Plus class="w-3.5 h-3.5" /> 新建游戏
        </button>
        <button
          @click="runBatch('normalize_vocab', { all: true })"
          :disabled="batchBusy"
          class="px-2.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-sky-300 inline-flex items-center gap-1 cursor-pointer disabled:opacity-50"
          title="对全库游戏的平台与类型标签跑同义词归一并清除脏词"
        >
          <Sparkles class="w-3.5 h-3.5" /> 归一化词表
        </button>
        <div class="flex items-center gap-1 bg-slate-900 border border-slate-800 rounded-lg px-2 py-1">
          <input v-model.number="mergeSrcInput" type="number" placeholder="源 ID" class="w-16 bg-transparent text-white outline-none font-mono" />
          <span class="text-slate-500">→</span>
          <input v-model.number="mergeDstInput" type="number" placeholder="目标 ID" class="w-16 bg-transparent text-white outline-none font-mono" />
          <button
            @click="openMergePreview()"
            :disabled="mergeBusy"
            class="px-2 py-0.5 rounded bg-indigo-600 hover:bg-indigo-500 text-white inline-flex items-center gap-1 cursor-pointer"
          >
            <Merge class="w-3 h-3" /> 合并
          </button>
        </div>
        <button
          @click="loadGames()"
          class="p-1.5 rounded-lg bg-slate-900 border border-slate-800 hover:bg-slate-800 text-slate-300 cursor-pointer"
          title="刷新游戏库"
        >
          <RefreshCw class="w-3.5 h-3.5" :class="loading ? 'animate-spin' : ''" />
        </button>
      </div>
    </div>

    <!-- ============ 子页签 1：全量游戏库 + 数据质量体检 ============ -->
    <template v-if="subTab === 'catalog'">
      <!-- 健康度体检条（点击即过滤） -->
      <div class="flex flex-wrap items-center gap-1.5 text-xs">
        <button
          v-for="pill in [
            { id: 'all', label: `全部 (${summary.total})`, warn: false },
            { id: 'no_cover', label: `缺封面 (${summary.no_cover})`, warn: summary.no_cover > 0 },
            { id: 'cover_issue', label: `竖图/低清 (${summary.portrait_or_low_res})`, warn: summary.portrait_or_low_res > 0 },
            { id: 'no_platforms', label: `缺平台 (${summary.missing_platforms})`, warn: false },
            { id: 'no_genres', label: `缺类型 (${summary.missing_genres})`, warn: false },
            { id: 'no_release_date', label: `缺发售日 (${summary.missing_release})`, warn: false },
            { id: 'no_ext_id', label: `无外源ID (${summary.missing_ext_id})`, warn: false },
            { id: 'english_name', label: `纯英文主名 (${summary.english_only_name})`, warn: false },
            { id: 'has_parent', label: `父子层级 (${summary.has_parent})`, warn: false },
            { id: 'orphans', label: `0引用孤儿 (${summary.orphans})`, warn: summary.orphans > 0 },
          ] as const"
          :key="pill.id"
          @click="healthFilter = pill.id"
          class="px-2.5 py-1 rounded-lg border transition cursor-pointer"
          :class="
            healthFilter === pill.id
              ? 'bg-emerald-500/20 border-emerald-500/50 text-emerald-200 font-semibold'
              : pill.warn
                ? 'bg-rose-500/10 border-rose-500/30 text-rose-300 hover:bg-rose-500/20'
                : 'bg-slate-900 border-slate-800 text-slate-400 hover:text-slate-200'
          "
        >
          {{ pill.label }}
        </button>
      </div>

      <!-- 搜索 + 排序 + 分页信息 -->
      <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
        <div class="flex flex-wrap items-center gap-2">
          <div class="relative">
            <Search class="w-3.5 h-3.5 text-slate-500 absolute left-2.5 top-2" />
            <input
              v-model="query"
              placeholder="搜 ID / 中英文名 / 别名 / 平台 / 类型 / AppID..."
              class="w-72 pl-8 pr-3 py-1.5 rounded-xl bg-slate-900 border border-slate-800 text-white"
            />
          </div>
          <select v-model="sortKey" class="px-2.5 py-1.5 rounded-xl bg-slate-900 border border-slate-800 text-slate-200">
            <option value="sessions">按出场场次（多→少）</option>
            <option value="ai_drafts">按 AI 草稿数（多→少）</option>
            <option value="segments">按人工切片数（多→少）</option>
            <option value="missing">按信息缺口（多→少）</option>
            <option value="id_desc">按 ID（新→旧）</option>
            <option value="name">按名称（A→Z）</option>
          </select>
        </div>

        <div class="flex items-center gap-2 text-slate-400">
          <span>匹配 <strong class="text-slate-200">{{ filteredGames.length }}</strong> 款</span>
          <button
            @click="page = Math.max(1, page - 1)"
            :disabled="page <= 1"
            class="px-2 py-1 rounded bg-slate-900 border border-slate-800 disabled:opacity-40 hover:bg-slate-800 text-slate-200 cursor-pointer"
          >
            上一页
          </button>
          <span class="font-mono text-slate-300">{{ page }} / {{ totalPages }}</span>
          <button
            @click="page = Math.min(totalPages, page + 1)"
            :disabled="page >= totalPages"
            class="px-2 py-1 rounded bg-slate-900 border border-slate-800 disabled:opacity-40 hover:bg-slate-800 text-slate-200 cursor-pointer"
          >
            下一页
          </button>
        </div>
      </div>

      <!-- 批量操作条（选中 ≥ 1 条时显现） -->
      <div
        v-if="selectedIds.size > 0"
        class="rounded-xl bg-sky-950/50 border border-sky-500/40 p-3 flex flex-wrap items-center justify-between gap-2 text-xs"
      >
        <div class="flex items-center gap-2 text-sky-200 font-semibold">
          <span>已选中 {{ selectedIds.size }} 款游戏</span>
          <button @click="clearSelection" class="text-slate-400 hover:text-white underline cursor-pointer">取消全选</button>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <div class="flex items-center gap-1">
            <input v-model="batchPlatValue" placeholder="追加平台 (如 Switch)" class="w-32 px-2 py-1 rounded bg-slate-950 border border-slate-700 text-white" />
            <button @click="runBatch('add_platforms')" :disabled="batchBusy" class="px-2 py-1 rounded bg-sky-600 hover:bg-sky-500 text-white cursor-pointer">追加平台</button>
          </div>
          <div class="flex items-center gap-1">
            <input v-model="batchGenreValue" placeholder="追加类型 (如 动作,肉鸽)" class="w-36 px-2 py-1 rounded bg-slate-950 border border-slate-700 text-white" />
            <button @click="runBatch('add_genres')" :disabled="batchBusy" class="px-2 py-1 rounded bg-sky-600 hover:bg-sky-500 text-white cursor-pointer">追加类型</button>
          </div>
          <div class="flex items-center gap-1">
            <select v-model="batchParentId" class="px-2 py-1 rounded bg-slate-950 border border-slate-700 text-white max-w-[150px]">
              <option value="">设为顶级游戏</option>
              <option v-for="pg in parentGameOptions.slice(0, 80)" :key="pg.id" :value="pg.id">#{{ pg.id }} {{ pg.name }}</option>
            </select>
            <button @click="runBatch('set_parent')" :disabled="batchBusy" class="px-2 py-1 rounded bg-indigo-600 hover:bg-indigo-500 text-white cursor-pointer">设父级</button>
          </div>
          <button
            @click="scanEnrich(Array.from(selectedIds))"
            class="px-2.5 py-1 rounded bg-emerald-600 hover:bg-emerald-500 text-white inline-flex items-center gap-1 cursor-pointer"
          >
            <Wand2 class="w-3 h-3" /> 预览补全
          </button>
          <button
            @click="runBatch('delete_orphans')"
            :disabled="batchBusy"
            class="px-2.5 py-1 rounded bg-rose-600/80 hover:bg-rose-500 text-white inline-flex items-center gap-1 cursor-pointer"
          >
            <Trash2 class="w-3 h-3" /> 删选中孤儿
          </button>
        </div>
      </div>

      <!-- 游戏列表 -->
      <div class="rounded-2xl bg-slate-900 border border-slate-800 overflow-hidden">
        <div class="overflow-x-auto">
          <table class="w-full text-left text-xs">
            <thead class="bg-slate-950/80 text-slate-400 border-b border-slate-800">
              <tr>
                <th class="px-3 py-2.5 w-8">
                  <input type="checkbox" :checked="allPageSelected" @change="toggleSelectPage" class="cursor-pointer" />
                </th>
                <th class="px-3 py-2.5">ID / 前台比例封面 (460:215)</th>
                <th class="px-3 py-2.5">名称 / 别名 / 外源 ID</th>
                <th class="px-3 py-2.5">平台 / 类型 / 发售日</th>
                <th class="px-3 py-2.5">引用统计（场次 · 人工 · AI）</th>
                <th class="px-3 py-2.5 text-right">操作</th>
              </tr>
            </thead>
            <tbody class="divide-y divide-slate-800/70">
              <tr v-if="pagedGames.length === 0">
                <td colspan="6" class="px-4 py-10 text-center text-slate-500">当前筛选条件下没有匹配的游戏</td>
              </tr>
              <tr v-for="g in pagedGames" :key="g.id" class="hover:bg-slate-800/30">
                <td class="px-3 py-2.5 align-top">
                  <input
                    v-if="g.type !== 'category'"
                    type="checkbox"
                    :checked="selectedIds.has(g.id)"
                    @change="toggleSelect(g.id)"
                    class="cursor-pointer mt-1"
                  />
                </td>
                <td class="px-3 py-2.5 align-top">
                  <div class="flex items-start gap-2.5">
                    <div class="w-24 aspect-[460/215] rounded-md overflow-hidden border border-slate-800 bg-slate-950 shrink-0 flex items-center justify-center">
                      <img v-if="g.header_image" :src="g.header_image" class="w-full h-full object-cover" loading="lazy" />
                      <ImageIcon v-else class="w-4 h-4 text-rose-400/70" />
                    </div>
                    <div class="space-y-1">
                      <div class="font-mono text-slate-300 font-semibold">#{{ g.id }}</div>
                      <span
                        v-if="coverBadge(g)"
                        class="inline-block px-1.5 py-0.5 rounded text-[10px]"
                        :class="coverBadge(g)!.cls"
                      >
                        {{ coverBadge(g)!.text }}
                      </span>
                    </div>
                  </div>
                </td>
                <td class="px-3 py-2.5 align-top max-w-xs">
                  <div class="flex items-center gap-1.5 flex-wrap">
                    <span class="w-2 h-2 rounded-full shrink-0" :style="{ backgroundColor: g.color || '#3b82f6' }" />
                    <span class="font-semibold text-white">{{ g.name }}</span>
                    <span v-if="g.type === 'category'" class="px-1.5 py-0.2 rounded bg-purple-500/20 text-purple-300 text-[10px]">分类</span>
                  </div>
                  <div v-if="g.name_en" class="text-[11px] text-slate-400 truncate">{{ g.name_en }}</div>
                  <div v-if="g.aliases" class="text-[10px] text-slate-500 truncate" :title="g.aliases">别名：{{ g.aliases }}</div>
                  <div class="flex flex-wrap items-center gap-1 mt-1">
                    <span v-if="g.steam_appid" class="px-1.5 py-0.2 rounded bg-sky-500/15 text-sky-300 font-mono text-[10px]">Steam {{ g.steam_appid }}</span>
                    <span v-if="g.bangumi_id" class="px-1.5 py-0.2 rounded bg-pink-500/15 text-pink-300 font-mono text-[10px]">BGM {{ g.bangumi_id }}</span>
                    <span v-if="g.parent?.name" class="px-1.5 py-0.2 rounded bg-indigo-500/20 text-indigo-300 text-[10px]">
                      <Layers class="w-2.5 h-2.5 inline mr-0.5" />{{ g.parent.name }} · {{ g.sub_kind || '子项' }}
                    </span>
                    <span
                      v-for="f in (g.missing_flags || []).slice(0, 3)"
                      :key="f"
                      class="px-1.5 py-0.2 rounded border text-[10px]"
                      :class="flagLabel(f).cls"
                    >
                      {{ flagLabel(f).text }}
                    </span>
                  </div>
                </td>
                <td class="px-3 py-2.5 align-top text-slate-400 space-y-0.5">
                  <div class="text-[11px] text-slate-200">{{ g.platforms || '—' }}</div>
                  <div class="text-[11px] text-slate-400">{{ g.genres || '—' }}</div>
                  <div class="text-[10px] font-mono text-slate-500">{{ g.release_date || '发售日未填' }}</div>
                </td>
                <td class="px-3 py-2.5 align-top">
                  <div v-if="g.is_orphan" class="inline-flex items-center px-2 py-0.5 rounded bg-amber-500/15 text-amber-300 text-[11px]">
                    0 引用孤儿
                  </div>
                  <div v-else class="space-y-0.5">
                    <div class="text-slate-100 font-mono font-semibold">{{ g.session_count ?? 0 }} 场</div>
                    <div class="text-[11px] text-slate-400 font-mono">
                      人工 {{ g.segment_count ?? 0 }} · AI {{ g.ai_draft_count ?? 0 }}
                    </div>
                    <div v-if="g.children_count" class="text-[10px] text-indigo-300">含 {{ g.children_count }} 个子项</div>
                  </div>
                </td>
                <td class="px-3 py-2.5 align-top text-right whitespace-nowrap space-x-1.5">
                  <button
                    @click="openEdit(g)"
                    class="px-2.5 py-1 rounded bg-slate-800 hover:bg-slate-700 text-sky-300 inline-flex items-center gap-1 cursor-pointer"
                  >
                    <Edit3 class="w-3 h-3" /> 编辑
                  </button>
                  <button
                    v-if="g.is_orphan"
                    @click="handleDeleteGame(g)"
                    class="px-2 py-1 rounded bg-rose-500/15 hover:bg-rose-500/30 text-rose-300 inline-flex items-center gap-1 cursor-pointer"
                    title="删除 0 引用孤儿游戏"
                  >
                    <Trash2 class="w-3 h-3" />
                  </button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </template>

    <!-- ============ 子页签 2：重复检测（含父前缀剥离 / 同源 ID / AI 引用对比） ============ -->
    <template v-else-if="subTab === 'duplicates'">
      <div v-if="dupLoading" class="rounded-2xl bg-slate-900 border border-slate-800 p-10 text-center text-xs text-slate-400">
        <Loader2 class="w-5 h-5 animate-spin mx-auto mb-2" /> 正在扫描重复游戏...
      </div>
      <div v-else-if="duplicates.length === 0" class="rounded-2xl bg-slate-900 border border-emerald-500/25 p-10 text-center text-sm text-emerald-300">
        未检测到疑似重复游戏条目！
      </div>
      <div v-else class="space-y-3">
        <div
          v-for="(p, idx) in duplicates"
          :key="idx"
          class="rounded-2xl bg-slate-900 border border-slate-800 p-4 flex flex-wrap items-center justify-between gap-3 text-xs"
        >
          <div class="space-y-1.5 min-w-0">
            <div class="flex flex-wrap items-center gap-2">
              <span
                class="px-2 py-0.5 rounded font-semibold"
                :class="
                  p.confidence === 'high'
                    ? 'bg-rose-500/20 text-rose-200'
                    : p.confidence === 'medium'
                      ? 'bg-amber-500/20 text-amber-200'
                      : 'bg-slate-800 text-slate-300'
                "
              >
                {{ p.reason }}
              </span>
            </div>
            <div class="flex flex-wrap items-center gap-3">
              <div class="flex items-center gap-2">
                <img v-if="p.game_a.header_image" :src="p.game_a.header_image" class="w-14 aspect-[460/215] object-cover rounded border border-slate-800" />
                <div>
                  <div class="text-slate-200 font-semibold">#{{ p.game_a.id }} {{ p.game_a.name }}</div>
                  <div class="text-[11px] text-slate-500 font-mono">
                    {{ p.sessions_a ?? 0 }} 场（人工 {{ p.count_a }} / AI {{ p.ai_count_a ?? 0 }}）
                  </div>
                </div>
              </div>
              <span class="text-slate-500 font-bold">→</span>
              <div class="flex items-center gap-2">
                <img v-if="p.game_b.header_image" :src="p.game_b.header_image" class="w-14 aspect-[460/215] object-cover rounded border border-emerald-500/40" />
                <div>
                  <div class="text-emerald-300 font-semibold">#{{ p.game_b.id }} {{ p.game_b.name }}</div>
                  <div class="text-[11px] text-slate-400 font-mono">
                    {{ p.sessions_b ?? 0 }} 场（人工 {{ p.count_b }} / AI {{ p.ai_count_b ?? 0 }}）
                  </div>
                </div>
              </div>
            </div>
          </div>
          <div class="flex items-center gap-2">
            <button
              @click="openMergePreview(p.game_a.id, p.game_b.id)"
              class="px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white cursor-pointer"
            >
              预览合并 #{{ p.game_a.id }} → #{{ p.game_b.id }}
            </button>
            <button
              @click="openMergePreview(p.game_b.id, p.game_a.id)"
              class="px-2.5 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-300 cursor-pointer"
            >
              反向预览
            </button>
          </div>
        </div>
      </div>
    </template>

    <!-- ============ 子页签 3：批量元数据补全向导 ============ -->
    <template v-else>
      <div class="rounded-2xl bg-slate-900 border border-slate-800 p-4 space-y-4 text-xs">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div>
            <div class="text-sm font-semibold text-white">外部权威库批量补全（Dry-Run 预览 → 勾选应用）</div>
            <div class="text-slate-400 mt-0.5">
              优先按已有 Steam AppID / Bangumi ID 精确拉取；无外部 ID 时仅采纳标题完全精确命中的 Bangumi 条目，绝不覆盖已有字段。
            </div>
          </div>
          <div class="flex items-center gap-2">
            <button
              @click="scanEnrich()"
              :disabled="enrichScanning"
              class="px-3 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-white font-semibold inline-flex items-center gap-1.5 cursor-pointer disabled:opacity-50"
            >
              <Loader2 v-if="enrichScanning" class="w-3.5 h-3.5 animate-spin" />
              <Wand2 v-else class="w-3.5 h-3.5" />
              扫描缺失项（每批 25 款）
            </button>
            <button
              v-if="enrichSuggestions.length > 0"
              @click="applyEnrichSelected"
              :disabled="enrichApplying || enrichChecked.size === 0"
              class="px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white font-semibold inline-flex items-center gap-1 cursor-pointer disabled:opacity-50"
            >
              <Loader2 v-if="enrichApplying" class="w-3.5 h-3.5 animate-spin" />
              应用已勾选 ({{ enrichChecked.size }})
            </button>
          </div>
        </div>

        <div v-if="enrichSuggestions.length > 0" class="space-y-2.5">
          <div class="text-slate-400">
            本批扫描 {{ enrichScanned }} 款游戏，命中 <strong class="text-emerald-300">{{ enrichSuggestions.length }}</strong> 条可补全建议：
          </div>
          <div
            v-for="s in enrichSuggestions"
            :key="s.game_id"
            class="rounded-xl bg-slate-950/70 border border-slate-800 p-3 flex items-start gap-3"
          >
            <input
              type="checkbox"
              :checked="enrichChecked.has(s.game_id)"
              @change="toggleEnrichCheck(s.game_id)"
              class="mt-1 cursor-pointer"
            />
            <img
              v-if="s.header_image"
              :src="s.header_image"
              class="w-20 aspect-[460/215] object-cover rounded border border-slate-700 shrink-0"
            />
            <div class="space-y-1 flex-1 min-w-0">
              <div class="flex flex-wrap items-center gap-2">
                <span class="font-semibold text-white">#{{ s.game_id }} {{ s.game_name }}</span>
                <span class="px-1.5 py-0.5 rounded bg-sky-500/20 text-sky-300 font-mono text-[10px]">{{ s.source }}</span>
                <span v-if="s.bangumi_id" class="px-1.5 py-0.5 rounded bg-pink-500/20 text-pink-300 font-mono text-[10px]">+ BGM {{ s.bangumi_id }}</span>
              </div>
              <div class="grid sm:grid-cols-2 gap-1 text-[11px]">
                <div v-for="(val, key) in s.proposed" :key="key" class="truncate">
                  <span class="text-slate-500">{{ key }}:</span>
                  <span class="text-emerald-300 ml-1">{{ val }}</span>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </template>

    <!-- ============ 游戏全能编辑弹窗 ============ -->
    <div v-if="editingGame" class="fixed inset-0 z-50 bg-black/75 flex items-center justify-center p-4 overflow-y-auto" @click.self="editingGame = null">
      <div class="w-full max-w-3xl rounded-2xl bg-slate-900 border border-slate-700 p-5 space-y-4 max-h-[92vh] overflow-y-auto">
        <div class="flex items-center justify-between">
          <div>
            <h3 class="text-sm font-bold text-white">编辑游戏 #{{ editingGame.id }} · {{ editingGame.name }}</h3>
            <p class="text-[11px] text-slate-400 mt-0.5">
              支持直接 <kbd class="px-1 rounded bg-slate-800 text-slate-200">Ctrl+V / ⌘V</kbd> 粘贴截图或网页图片替换封面
            </p>
          </div>
          <button @click="editingGame = null" class="text-slate-400 hover:text-white cursor-pointer"><X class="w-4 h-4" /></button>
        </div>

        <!-- 封面工作台 + 外部库一键检索 -->
        <div class="grid md:grid-cols-2 gap-3">
          <div
            class="rounded-xl bg-slate-950 border-2 border-dashed p-3 space-y-2 transition"
            :class="coverDragOver ? 'border-emerald-400 bg-emerald-950/20' : 'border-slate-800'"
            @dragover.prevent="coverDragOver = true"
            @dragleave="coverDragOver = false"
            @drop.prevent="handleCoverDrop"
          >
            <div class="flex items-center justify-between text-[11px]">
              <span class="text-slate-300 font-semibold">前台 460:215 封面实时预览</span>
              <span v-if="editingGame.cover_meta?.width" class="font-mono text-slate-400">
                {{ editingGame.cover_meta.width }}×{{ editingGame.cover_meta.height }}
                <span v-if="editingGame.cover_meta.orientation === 'portrait'" class="text-amber-300">· 竖图会裁切</span>
              </span>
            </div>
            <div class="w-full aspect-[460/215] rounded-lg overflow-hidden bg-slate-900 border border-slate-800 flex items-center justify-center relative">
              <img v-if="editForm.header_image" :src="editForm.header_image" class="w-full h-full object-cover" />
              <div v-else class="text-xs text-slate-500 flex flex-col items-center gap-1">
                <ImageIcon class="w-6 h-6 text-slate-600" />
                <span>暂无封面 · 拖拽/粘贴/上传图片</span>
              </div>
              <div v-if="coverUploading" class="absolute inset-0 bg-black/60 flex items-center justify-center text-xs text-emerald-300 gap-1.5">
                <Loader2 class="w-4 h-4 animate-spin" /> 上传落盘中...
              </div>
            </div>
            <div class="flex items-center gap-2">
              <input ref="coverFileInput" type="file" accept="image/*" class="hidden" @change="handleCoverFileInput" />
              <button
                @click="coverFileInput?.click()"
                class="px-2.5 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-emerald-300 text-xs inline-flex items-center gap-1 cursor-pointer"
              >
                <Upload class="w-3.5 h-3.5" /> 上传本地图
              </button>
              <input
                v-model="editForm.header_image"
                placeholder="或粘贴外链 URL（保存时自动本地化）"
                class="flex-1 px-2.5 py-1 rounded-lg bg-slate-900 border border-slate-800 text-[11px] text-white font-mono"
              />
            </div>
          </div>

          <!-- 外部库一键搜 & 回填 -->
          <div class="rounded-xl bg-slate-950 border border-slate-800 p-3 space-y-2">
            <div class="text-[11px] text-slate-300 font-semibold">搜 Steam / Bangumi 一键回填元数据</div>
            <div class="flex gap-1.5">
              <input
                v-model="extSearchQuery"
                @keyup.enter="runExternalSearch('edit')"
                placeholder="输入游戏名或 Steam AppID..."
                class="flex-1 px-2.5 py-1 rounded-lg bg-slate-900 border border-slate-800 text-xs text-white"
              />
              <button
                @click="runExternalSearch('edit')"
                :disabled="extSearching"
                class="px-2.5 py-1 rounded-lg bg-sky-600 hover:bg-sky-500 text-white text-xs inline-flex items-center gap-1 cursor-pointer"
              >
                <Loader2 v-if="extSearching" class="w-3 h-3 animate-spin" />
                <Search v-else class="w-3 h-3" /> 检索
              </button>
            </div>
            <div class="max-h-36 overflow-y-auto space-y-1.5 pr-1">
              <div
                v-for="sc in extSteamResults"
                :key="'st-' + sc.appid"
                class="p-1.5 rounded-lg bg-slate-900 border border-slate-800 flex items-center justify-between gap-2 text-[11px]"
              >
                <div class="flex items-center gap-2 min-w-0">
                  <img :src="sc.header_image" class="w-12 aspect-[460/215] object-cover rounded shrink-0" />
                  <div class="truncate">
                    <div class="text-white truncate">{{ sc.name }}</div>
                    <div class="text-[10px] text-sky-400 font-mono">Steam {{ sc.appid }}</div>
                  </div>
                </div>
                <div class="flex gap-1 shrink-0">
                  <button @click="applySteamCandidate(sc, editForm, false)" class="px-1.5 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-emerald-300 cursor-pointer">补空</button>
                  <button @click="applySteamCandidate(sc, editForm, true)" class="px-1.5 py-0.5 rounded bg-sky-600/80 hover:bg-sky-500 text-white cursor-pointer">覆盖</button>
                </div>
              </div>
              <div
                v-for="bc in extBangumiResults"
                :key="'bg-' + bc.bangumi_id"
                class="p-1.5 rounded-lg bg-slate-900 border border-slate-800 flex items-center justify-between gap-2 text-[11px]"
              >
                <div class="flex items-center gap-2 min-w-0">
                  <img v-if="bc.header_image" :src="bc.header_image" class="w-12 aspect-[460/215] object-cover rounded shrink-0" />
                  <div class="truncate">
                    <div class="text-white truncate">{{ bc.name }}</div>
                    <div class="text-[10px] text-pink-400 font-mono">BGM {{ bc.bangumi_id }} · {{ bc.release_date || '-' }}</div>
                  </div>
                </div>
                <div class="flex gap-1 shrink-0">
                  <button @click="applyBangumiCandidate(bc, editForm, false)" class="px-1.5 py-0.5 rounded bg-slate-800 hover:bg-slate-700 text-emerald-300 cursor-pointer">补空</button>
                  <button @click="applyBangumiCandidate(bc, editForm, true)" class="px-1.5 py-0.5 rounded bg-pink-600/80 hover:bg-pink-500 text-white cursor-pointer">覆盖</button>
                </div>
              </div>
              <div v-if="!extSearching && extSteamResults.length === 0 && extBangumiResults.length === 0" class="text-[11px] text-slate-500 py-4 text-center">
                点击「检索」从 Steam 与 Bangumi 拉取候选元数据
              </div>
            </div>
          </div>
        </div>

        <!-- 字段表单 -->
        <div class="grid grid-cols-2 md:grid-cols-3 gap-3 text-xs">
          <label class="space-y-1">
            <span class="text-slate-400">中文主名</span>
            <input v-model="editForm.name" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">英文 / 原名</span>
            <input v-model="editForm.name_en" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">条目类型</span>
            <select v-model="editForm.type" class="w-full px-2.5 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white">
              <option value="steam">steam（Steam 游戏）</option>
              <option value="non_steam">non_steam（非 Steam / 主机 / 独立）</option>
              <option value="category">category（直播环节分类）</option>
            </select>
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">Steam AppID</span>
            <input v-model.number="editForm.steam_appid" type="number" placeholder="留空清除" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white font-mono" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">Bangumi ID</span>
            <input v-model.number="editForm.bangumi_id" type="number" placeholder="留空清除" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white font-mono" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">发售日期</span>
            <input v-model="editForm.release_date" placeholder="YYYY-MM-DD" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white font-mono" />
          </label>
          <label class="col-span-2 space-y-1">
            <span class="text-slate-400">搜索别名（逗号分隔，用于中英文/俗称/旧名检索）</span>
            <input v-model="editForm.aliases" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">标签主题色</span>
            <div class="flex items-center gap-2">
              <input v-model="editForm.color" type="color" class="w-9 h-8 rounded bg-slate-950 border border-slate-800 cursor-pointer" />
              <input v-model="editForm.color" class="flex-1 px-2.5 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white font-mono" />
            </div>
          </label>

          <!-- 平台 Chips -->
          <div class="col-span-2 md:col-span-3 space-y-1.5">
            <div class="flex items-center justify-between">
              <span class="text-slate-400">所属平台</span>
              <input v-model="editForm.platforms" placeholder="Steam,PC,Switch..." class="w-64 px-2.5 py-1 rounded bg-slate-950 border border-slate-800 text-white" />
            </div>
            <div class="flex flex-wrap gap-1">
              <button
                v-for="p in standardPlatforms"
                :key="p"
                type="button"
                @click="toggleCSVChip('platforms', p, editForm)"
                class="px-2 py-0.5 rounded border text-[11px] cursor-pointer transition"
                :class="hasCSVChip(editForm.platforms, p) ? 'bg-sky-500/25 border-sky-400/60 text-sky-200' : 'bg-slate-950 border-slate-800 text-slate-400 hover:text-white'"
              >
                {{ p }}
              </button>
            </div>
          </div>

          <!-- 类型 Chips -->
          <div class="col-span-2 md:col-span-3 space-y-1.5">
            <div class="flex items-center justify-between">
              <span class="text-slate-400">游戏类型（Genres）</span>
              <input v-model="editForm.genres" placeholder="动作,冒险,角色扮演..." class="w-64 px-2.5 py-1 rounded bg-slate-950 border border-slate-800 text-white" />
            </div>
            <div class="flex flex-wrap gap-1">
              <button
                v-for="gn in standardGenres"
                :key="gn"
                type="button"
                @click="toggleCSVChip('genres', gn, editForm)"
                class="px-2 py-0.5 rounded border text-[11px] cursor-pointer transition"
                :class="hasCSVChip(editForm.genres, gn) ? 'bg-emerald-500/25 border-emerald-400/60 text-emerald-200' : 'bg-slate-950 border-slate-800 text-slate-400 hover:text-white'"
              >
                {{ gn }}
              </button>
            </div>
          </div>

          <label class="space-y-1">
            <span class="text-slate-400">父游戏（整合包/衍生归属）</span>
            <select v-model="editForm.parent_id" class="w-full px-2.5 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white">
              <option value="">无父游戏（顶级独立游戏）</option>
              <option v-for="pg in parentGameOptions" :key="pg.id" :value="pg.id">#{{ pg.id }} {{ pg.name }}</option>
            </select>
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">子项目形态</span>
            <select v-model="editForm.sub_kind" class="w-full px-2.5 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white">
              <option value="">无</option>
              <option value="modpack">modpack（整合包/模组）</option>
              <option value="spinoff">spinoff（衍生模式）</option>
              <option value="event">event（大型赛事/活动）</option>
            </select>
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">快捷玩法标签（QuickTags）</span>
            <input v-model="editForm.quick_tags" placeholder="大乱斗,训练赛..." class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
        </div>

        <div class="flex justify-end gap-2 pt-2 border-t border-slate-800">
          <button @click="editingGame = null" class="px-3 py-1.5 rounded-lg bg-slate-800 text-xs text-slate-300 cursor-pointer">取消</button>
          <button
            @click="saveEdit"
            :disabled="editSaving"
            class="px-4 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-xs font-semibold text-white inline-flex items-center gap-1 cursor-pointer disabled:opacity-50"
          >
            <Loader2 v-if="editSaving" class="w-3.5 h-3.5 animate-spin" /> 保存修改
          </button>
        </div>
      </div>
    </div>

    <!-- ============ 新建游戏弹窗 ============ -->
    <div v-if="showCreateModal" class="fixed inset-0 z-50 bg-black/75 flex items-center justify-center p-4 overflow-y-auto" @click.self="showCreateModal = false">
      <div class="w-full max-w-2xl rounded-2xl bg-slate-900 border border-slate-700 p-5 space-y-4 max-h-[92vh] overflow-y-auto">
        <div class="flex items-center justify-between">
          <h3 class="text-sm font-bold text-white">后台新建游戏</h3>
          <button @click="showCreateModal = false" class="text-slate-400 hover:text-white cursor-pointer"><X class="w-4 h-4" /></button>
        </div>

        <!-- 快速从外部库导入 -->
        <div class="rounded-xl bg-slate-950 border border-slate-800 p-3 space-y-2 text-xs">
          <div class="text-slate-300 font-semibold">快捷搜索 Steam / Bangumi 填入</div>
          <div class="flex gap-1.5">
            <input
              v-model="createSearchQuery"
              @keyup.enter="runExternalSearch('create')"
              placeholder="输入游戏名或 Steam AppID..."
              class="flex-1 px-2.5 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-white"
            />
            <button
              @click="runExternalSearch('create')"
              :disabled="createSearching"
              class="px-3 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-white inline-flex items-center gap-1 cursor-pointer"
            >
              <Loader2 v-if="createSearching" class="w-3 h-3 animate-spin" />
              <Search v-else class="w-3 h-3" /> 检索
            </button>
          </div>
          <div v-if="createSteamResults.length || createBangumiResults.length" class="max-h-36 overflow-y-auto space-y-1.5">
            <div
              v-for="sc in createSteamResults"
              :key="'cst-' + sc.appid"
              class="p-1.5 rounded-lg bg-slate-900 border border-slate-800 flex items-center justify-between gap-2 text-[11px]"
            >
              <div class="flex items-center gap-2 min-w-0">
                <img :src="sc.header_image" class="w-12 aspect-[460/215] object-cover rounded shrink-0" />
                <span class="text-white truncate">{{ sc.name }} <span class="text-sky-400 font-mono">#{{ sc.appid }}</span></span>
              </div>
              <button @click="applySteamCandidate(sc, createForm, true)" class="px-2 py-0.5 rounded bg-sky-600 text-white shrink-0 cursor-pointer">选用</button>
            </div>
            <div
              v-for="bc in createBangumiResults"
              :key="'cbg-' + bc.bangumi_id"
              class="p-1.5 rounded-lg bg-slate-900 border border-slate-800 flex items-center justify-between gap-2 text-[11px]"
            >
              <div class="flex items-center gap-2 min-w-0">
                <img v-if="bc.header_image" :src="bc.header_image" class="w-12 aspect-[460/215] object-cover rounded shrink-0" />
                <span class="text-white truncate">{{ bc.name }} <span class="text-pink-400 font-mono">BGM #{{ bc.bangumi_id }}</span></span>
              </div>
              <button @click="applyBangumiCandidate(bc, createForm, true)" class="px-2 py-0.5 rounded bg-pink-600 text-white shrink-0 cursor-pointer">选用</button>
            </div>
          </div>
        </div>

        <div class="grid grid-cols-2 gap-3 text-xs">
          <label class="space-y-1">
            <span class="text-slate-400">中文主名 *</span>
            <input v-model="createForm.name" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">英文 / 原名</span>
            <input v-model="createForm.name_en" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">Steam AppID（可选）</span>
            <input v-model.number="createForm.steam_appid" type="number" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white font-mono" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">Bangumi ID（可选）</span>
            <input v-model.number="createForm.bangumi_id" type="number" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white font-mono" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">平台（逗号分隔）</span>
            <input v-model="createForm.platforms" placeholder="Switch,PS5,PC..." class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">类型（逗号分隔）</span>
            <input v-model="createForm.genres" placeholder="动作,冒险..." class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">父游戏（可选）</span>
            <select v-model="createForm.parent_id" class="w-full px-2.5 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white">
              <option value="">顶级独立游戏</option>
              <option v-for="pg in parentGameOptions" :key="pg.id" :value="pg.id">#{{ pg.id }} {{ pg.name }}</option>
            </select>
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">发售日期</span>
            <input v-model="createForm.release_date" placeholder="YYYY-MM-DD" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white font-mono" />
          </label>
          <label class="col-span-2 space-y-1">
            <span class="text-slate-400">封面 URL（自动本地化）</span>
            <input v-model="createForm.header_image" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white font-mono" />
          </label>
        </div>

        <div class="flex justify-end gap-2 pt-2 border-t border-slate-800">
          <button @click="showCreateModal = false" class="px-3 py-1.5 rounded-lg bg-slate-800 text-xs text-slate-300 cursor-pointer">取消</button>
          <button
            @click="submitCreate"
            :disabled="createSaving"
            class="px-4 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-xs font-semibold text-white inline-flex items-center gap-1 cursor-pointer disabled:opacity-50"
          >
            <Loader2 v-if="createSaving" class="w-3.5 h-3.5 animate-spin" /> 立即创建
          </button>
        </div>
      </div>
    </div>

    <!-- ============ 合并影响预览确认弹窗 ============ -->
    <div v-if="mergePreview" class="fixed inset-0 z-50 bg-black/75 flex items-center justify-center p-4" @click.self="mergePreview = null">
      <div class="w-full max-w-lg rounded-2xl bg-slate-900 border border-amber-500/40 p-5 space-y-4 text-xs">
        <div class="flex items-center justify-between">
          <h3 class="text-sm font-bold text-amber-200">确认安全合并游戏</h3>
          <button @click="mergePreview = null" class="text-slate-400 hover:text-white cursor-pointer"><X class="w-4 h-4" /></button>
        </div>

        <div class="rounded-xl bg-slate-950 border border-slate-800 p-3 space-y-2">
          <div class="flex items-center justify-between gap-2">
            <div>
              <div class="text-rose-300 text-[10px]">将被合并删除（源）</div>
              <div class="text-white font-semibold">#{{ mergePreview.source_game.id }} {{ mergePreview.source_game.name }}</div>
            </div>
            <span class="text-slate-500 font-bold text-base">→</span>
            <div class="text-right">
              <div class="text-emerald-300 text-[10px]">最终保留（目标）</div>
              <div class="text-emerald-200 font-semibold">#{{ mergePreview.target_game.id }} {{ mergePreview.target_game.name }}</div>
            </div>
          </div>
          <div class="grid grid-cols-2 gap-2 pt-2 border-t border-slate-800 text-[11px]">
            <div class="text-slate-400">迁移人工切片：<strong class="text-white font-mono">{{ mergePreview.moved_segments }}</strong></div>
            <div class="text-slate-400">改写 AI 草稿：<strong class="text-white font-mono">{{ mergePreview.updated_ai_drafts }}</strong>（{{ mergePreview.updated_ai_jobs }} 场）</div>
            <div class="text-slate-400">迁移子游戏：<strong class="text-white font-mono">{{ mergePreview.moved_children }}</strong></div>
            <div class="text-slate-400">Vision ID 重定向：<strong class="text-emerald-300">自动记录</strong></div>
          </div>
          <div v-if="mergePreview.will_inherit_cover" class="text-emerald-300 text-[11px]">目标游戏暂无封面，将自动继承源游戏的本地封面。</div>
          <div class="text-slate-400 text-[11px] break-all">合并后别名：<span class="text-slate-200">{{ mergePreview.result_aliases || '-' }}</span></div>
        </div>

        <div class="flex justify-end gap-2">
          <button @click="mergePreview = null" class="px-3 py-1.5 rounded-lg bg-slate-800 text-slate-300 cursor-pointer">取消</button>
          <button
            @click="confirmMerge"
            :disabled="mergeBusy"
            class="px-4 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white font-semibold inline-flex items-center gap-1 cursor-pointer disabled:opacity-50"
          >
            <Loader2 v-if="mergeBusy" class="w-3.5 h-3.5 animate-spin" /> 确认执行全链路合并
          </button>
        </div>
      </div>
    </div>
  </div>
</template>
