<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import {
  ShieldAlert,
  Download,
  RefreshCw,
  Lock,
  Unlock,
  EyeOff,
  Eye,
  Trash2,
  Edit3,
  Flame,
  Merge,
  Users,
  Layers,
  Gamepad2,
  Film,
  ScrollText,
  CheckCircle2,
  AlertCircle,
  Loader2,
  Search,
  ExternalLink,
  X,
  MessageSquareWarning,
  MessageSquareText,
  Pin,
  LayoutDashboard,
  GitCompare,
  Sparkles,
  RotateCcw,
  Scissors,
  Radar,
  Plus,
  Link2,
  Bot,
  Bell,
  ListChecks,
} from 'lucide-vue-next'
import {
  api,
  getAdminToken,
  setAdminToken,
  type AdminAuditLog,
  type AdminContributor,
  type AdminIPClustersPayload,
  type AdminOverview,
  type AdminTrashSegment,
  type AdminVoteItem,
  type FeedbackItem,
  type GuestbookMessageItem,
  type IdentityProfile,
  type SegmentItem,
  type StreamSession,
  type VideoItem,
} from '../api/client'
import { formatTimestamp, proxiedBiliImage } from '../utils/format'
import AdminOpsDashboard from '../components/admin/AdminOpsDashboard.vue'
import AdminClaimsAndConflicts from '../components/admin/AdminClaimsAndConflicts.vue'
import AdminGamesManager from '../components/admin/AdminGamesManager.vue'
import AdminAISettings from '../components/admin/AdminAISettings.vue'
import AdminTaskCenter from '../components/admin/AdminTaskCenter.vue'

type AdminTab = 'overview' | 'tasks' | 'curation' | 'sessions' | 'games' | 'community'
type OverviewSubTab = 'ops' | 'config'
type TasksSubTab = 'ai_queue' | 'sync_runs' | 'alerts'
type CurationSubTab = 'conflicts' | 'active' | 'trash' | 'claims'
type CommunitySubTab = 'feedback' | 'guestbook' | 'users' | 'clusters' | 'radar' | 'votes' | 'audit'

const identity = ref<IdentityProfile | null>(null)
const tokenInput = ref(getAdminToken())
const checkingAuth = ref(true)
const authError = ref('')

const activeTab = ref<AdminTab>('overview')
const overviewSubTab = ref<OverviewSubTab>('ops')
const tasksSubTab = ref<TasksSubTab>('ai_queue')
const curationSubTab = ref<CurationSubTab>('conflicts')
const communitySubTab = ref<CommunitySubTab>('feedback')
const overview = ref<AdminOverview | null>(null)
const loading = ref(false)
const toast = ref<{ type: 'ok' | 'err'; text: string } | null>(null)

// Feedback & Guestbook (under community)
const feedbackItems = ref<FeedbackItem[]>([])
const feedbackStatus = ref<'open' | 'resolved' | 'ignored' | 'all'>('open')
const feedbackNoteDrafts = ref<Record<number, string>>({})
const guestbookMode = ref<'open' | 'readonly' | 'hidden'>('open')
const guestbookItems = ref<GuestbookMessageItem[]>([])
const guestbookReplyDrafts = ref<Record<number, string>>({})

// Segments + Batch + Trash (under curation)
const segments = ref<SegmentItem[]>([])
const trashSegments = ref<AdminTrashSegment[]>([])
const segStatus = ref<'all' | 'disputed' | 'locked' | 'shadow'>('all')
const segQuery = ref('')
const selectedSegUUIDs = ref<string[]>([])
const batchTargetGameId = ref<number | ''>('')
const editingSeg = ref<SegmentItem | null>(null)
const segEditForm = ref({ start_time: 0, end_time: 0, sub_tag: '', note: '', game_id: 0 })

// Contributors + IP Clusters + Radar (under community)
const contributors = ref<AdminContributor[]>([])
const contribQuery = ref('')
const ipClustersData = ref<AdminIPClustersPayload>({ clusters: [], radar: [] })

// Sessions
const sessions = ref<StreamSession[]>([])
const sessionQuery = ref('')
const sessionFilter = ref<'all' | 'live_updating' | 'official_only' | 'third_party_only' | 'dur_diff' | 'has_offset'>('all')
const sessionPage = ref(1)
const SESSION_PAGE_SIZE = 30
const mergeSourceSessionId = ref<number | ''>('')
const mergeTargetSessionId = ref<number | ''>('')
const refreshingSessionId = ref<number | null>(null)
const refreshingVideoBVID = ref('')

const editingSession = ref<StreamSession | null>(null)
const sessionEditForm = ref({
  stream_date: '',
  title: '',
  completeness_override: '' as '' | 'complete' | 'missing_official' | 'force_updating',
  completeness_note: '',
})

const bindingSession = ref<StreamSession | null>(null)
const bindVideoForm = ref({
  input: '',
  source_type: '',
  variant: '',
  offset_sec: '' as number | '',
})
const bindVideoSaving = ref(false)

const editingVideo = ref<VideoItem | null>(null)
const videoEditForm = ref({
  offset_sec: 0,
  source_type: 'official',
  variant: 'official',
  sync_status: 'settled' as 'updating' | 'settled' | 'locked',
  session_id: 0,
  title: '',
})

watch([sessionQuery, sessionFilter], () => {
  sessionPage.value = 1
})

function sessionDurationDiffSec(s: StreamSession): number {
  const durs = (s.videos || []).map((v) => v.duration || 0).filter((d) => d > 0)
  if (durs.length < 2) return 0
  return Math.max(...durs) - Math.min(...durs)
}

function sessionIsOfficial9hCap(s: StreamSession): boolean {
  return (s.videos || []).some(
    (v) => v.source_type === 'official' && v.duration >= 32000 && v.duration <= 32600
  )
}

function sessionHasUnalignedDiff(s: StreamSession): boolean {
  if ((s.videos || []).length < 2) return false
  if (sessionDurationDiffSec(s) <= 600) return false
  if (sessionIsOfficial9hCap(s)) return false
  return (s.videos || []).every((v) => Math.abs(v.offset_sec || 0) <= 1)
}

function formatVariantLabel(v: VideoItem): string {
  if (v.source_type === 'official' || v.variant === 'official') return '官方原流'
  return v.variant === 'clean' ? '纯净流' : '弹幕版'
}

// Votes & Audit
const votes = ref<AdminVoteItem[]>([])
const auditLogs = ref<AdminAuditLog[]>([])

const allSelectedOnPage = computed(
  () => segments.value.length > 0 && selectedSegUUIDs.value.length === segments.value.length
)

function formatCompletenessBadge(status?: string): { text: string; cls: string } {
  switch (status) {
    case 'live_updating':
      return { text: '连载追更中', cls: 'bg-sky-500/20 border-sky-500/40 text-sky-200' }
    case 'waiting_official':
      return { text: '待官方发布', cls: 'bg-amber-500/20 border-amber-500/40 text-amber-200' }
    case 'missing_official':
      return { text: '无官方回放', cls: 'bg-orange-500/20 border-orange-500/40 text-orange-200' }
    case 'missing_third_party':
      return { text: '缺第三方源', cls: 'bg-rose-500/15 border-rose-500/35 text-rose-200' }
    case 'duration_mismatch':
      return { text: '时长差异/疑缺P', cls: 'bg-amber-500/20 border-amber-500/45 text-amber-200' }
    default:
      return { text: '多源齐全', cls: 'bg-emerald-500/15 border-emerald-500/35 text-emerald-300' }
  }
}

const filteredSessions = computed(() => {
  const q = sessionQuery.value.trim().toLowerCase()
  const f = sessionFilter.value
  return sessions.value.filter((s) => {
    if (f === 'live_updating' && s.completeness_status !== 'live_updating' && s.completeness_status !== 'waiting_official') return false
    if (f === 'official_only' && !(s.has_official && !s.has_third_party)) return false
    if (f === 'third_party_only' && !(!s.has_official && s.has_third_party)) return false
    if (f === 'dur_diff' && !sessionHasUnalignedDiff(s) && s.completeness_status !== 'duration_mismatch') return false
    if (f === 'has_offset' && !(s.videos || []).some((v) => Math.abs(v.offset_sec || 0) > 1)) return false
    if (!q) return true
    return (
      String(s.id) === q ||
      (s.stream_date || '').includes(q) ||
      (s.title || '').toLowerCase().includes(q) ||
      (s.games || []).some((g) => (g.name || '').toLowerCase().includes(q)) ||
      (s.videos || []).some(
        (v) =>
          v.bvid.toLowerCase().includes(q) ||
          (v.title || '').toLowerCase().includes(q) ||
          (v.owner_name || '').toLowerCase().includes(q)
      )
    )
  })
})

const sessionTotalPages = computed(() =>
  Math.max(1, Math.ceil(filteredSessions.value.length / SESSION_PAGE_SIZE))
)

const pagedSessions = computed(() => {
  const safePage = Math.min(sessionPage.value, sessionTotalPages.value)
  const start = (safePage - 1) * SESSION_PAGE_SIZE
  return filteredSessions.value.slice(start, start + SESSION_PAGE_SIZE)
})

const sessionFilterCounts = computed(() => {
  let liveUpdating = 0
  let officialOnly = 0
  let thirdPartyOnly = 0
  let durDiff = 0
  let hasOffset = 0
  for (const s of sessions.value) {
    if (s.completeness_status === 'live_updating' || s.completeness_status === 'waiting_official') liveUpdating++
    if (s.has_official && !s.has_third_party) officialOnly++
    if (!s.has_official && s.has_third_party) thirdPartyOnly++
    if (sessionHasUnalignedDiff(s) || s.completeness_status === 'duration_mismatch') durDiff++
    if ((s.videos || []).some((v) => Math.abs(v.offset_sec || 0) > 1)) hasOffset++
  }
  return {
    all: sessions.value.length,
    liveUpdating,
    officialOnly,
    thirdPartyOnly,
    durDiff,
    hasOffset,
  }
})

const filteredContributors = computed(() => {
  const q = contribQuery.value.trim().toLowerCase()
  if (!q) return contributors.value
  return contributors.value.filter(
    (c) =>
      (c.nickname || '').toLowerCase().includes(q) ||
      c.user_id.toLowerCase().includes(q) ||
      (c.last_ip_hash || '').toLowerCase().includes(q)
  )
})

function showToast(type: 'ok' | 'err', text: string) {
  toast.value = { type, text }
  window.setTimeout(() => {
    if (toast.value?.text === text) toast.value = null
  }, 3800)
}

async function refreshOverviewOnly() {
  try {
    overview.value = await api.admin.getOverview()
  } catch {
    // ignore background refresh error
  }
}

async function checkAuthAndLoad() {
  checkingAuth.value = true
  authError.value = ''
  try {
    identity.value = await api.getIdentityMe()
    if (identity.value.is_admin) {
      await loadOverviewAndTab()
    }
  } catch (e: any) {
    authError.value = e.message || '无法连接后端服务'
  } finally {
    checkingAuth.value = false
  }
}

async function unlockAdmin() {
  authError.value = ''
  setAdminToken(tokenInput.value)
  await checkAuthAndLoad()
  if (!identity.value?.is_admin) {
    authError.value = '管理员密钥无效，请核对后端启动日志或数据库 app_settings 中的 ADMIN_TOKEN'
  }
}

async function loadOverviewAndTab() {
  loading.value = true
  try {
    overview.value = await api.admin.getOverview()
    await loadCurrentTab()
  } catch (e: any) {
    showToast('err', e.message || '加载后台数据失败')
  } finally {
    loading.value = false
  }
}

async function loadCurrentTab() {
  if (!identity.value?.is_admin) return
  if (activeTab.value === 'curation') {
    if (curationSubTab.value === 'active') {
      selectedSegUUIDs.value = []
      const res = await api.admin.listSegments({
        status: segStatus.value === 'all' ? '' : segStatus.value,
        q: segQuery.value.trim(),
        limit: 200,
      })
      segments.value = res.items || []
    } else if (curationSubTab.value === 'trash') {
      const res = await api.admin.listTrashSegments(150)
      trashSegments.value = res.items || []
    }
  } else if (activeTab.value === 'sessions') {
    const res = await api.listSessions({ mode: 'all' }, { force: true })
    sessions.value = res.items || []
  } else if (activeTab.value === 'community') {
    if (communitySubTab.value === 'feedback') {
      const res = await api.admin.listFeedback(feedbackStatus.value, 150)
      feedbackItems.value = res.items || []
      const noteDrafts: Record<number, string> = {}
      for (const f of feedbackItems.value) {
        noteDrafts[f.id] = f.admin_note || ''
      }
      feedbackNoteDrafts.value = noteDrafts
    } else if (communitySubTab.value === 'guestbook') {
      const res = await api.admin.listGuestbook(150)
      guestbookMode.value = res.mode
      guestbookItems.value = res.items || []
      const drafts: Record<number, string> = {}
      for (const m of guestbookItems.value) {
        drafts[m.id] = m.admin_reply || ''
      }
      guestbookReplyDrafts.value = drafts
    } else if (communitySubTab.value === 'users') {
      const res = await api.admin.listContributors(contribQuery.value.trim())
      contributors.value = res.items || []
    } else if (communitySubTab.value === 'clusters' || communitySubTab.value === 'radar') {
      ipClustersData.value = await api.admin.listIPClusters()
    } else if (communitySubTab.value === 'votes') {
      const vRes = await api.admin.listVotes()
      votes.value = vRes.items || []
    } else if (communitySubTab.value === 'audit') {
      const aRes = await api.admin.listAuditLogs()
      auditLogs.value = aRes.items || []
    }
  }
}

async function switchTab(tab: AdminTab, sub?: string) {
  activeTab.value = tab
  if (tab === 'overview' && (sub === 'ops' || sub === 'config')) overviewSubTab.value = sub
  if (tab === 'tasks' && (sub === 'ai_queue' || sub === 'sync_runs' || sub === 'alerts')) tasksSubTab.value = sub
  if (tab === 'curation' && (sub === 'conflicts' || sub === 'active' || sub === 'trash' || sub === 'claims')) {
    curationSubTab.value = sub
  }
  if (
    tab === 'community' &&
    (sub === 'feedback' ||
      sub === 'guestbook' ||
      sub === 'users' ||
      sub === 'clusters' ||
      sub === 'radar' ||
      sub === 'votes' ||
      sub === 'audit')
  ) {
    communitySubTab.value = sub
  }
  loading.value = true
  try {
    await loadCurrentTab()
  } catch (e: any) {
    showToast('err', e.message || '加载失败')
  } finally {
    loading.value = false
  }
}

// 兼容子组件内部发出的旧 Tab 跳转名
function jumpLegacyTab(target: string) {
  switch (target) {
    case 'dashboard':
    case 'overview':
      return switchTab('overview', 'ops')
    case 'ai_alerts':
      return switchTab('overview', 'config')
    case 'tasks':
      return switchTab('tasks', 'ai_queue')
    case 'conflicts':
      return switchTab('curation', 'conflicts')
    case 'segments':
      return switchTab('curation', 'active')
    case 'claims':
      return switchTab('curation', 'claims')
    case 'inbox':
      return switchTab('community', 'feedback')
    case 'contributors':
      return switchTab('community', 'users')
    case 'audit':
      return switchTab('community', 'audit')
    case 'games':
      return switchTab('games')
    case 'sessions':
      return switchTab('sessions')
    default:
      return switchTab('overview', 'ops')
  }
}

const enqueuingSessionId = ref<number | null>(null)
async function enqueueSessionAI(sessionId: number) {
  enqueuingSessionId.value = sessionId
  try {
    const res = await api.admin.enqueueAITasks({
      session_ids: [sessionId],
      trigger: 'manual',
    })
    if (res.result.enqueued > 0) {
      showToast('ok', `场次 #${sessionId} 已加入 AI 识别队列（任务 #${res.result.job_ids[0]}）`)
    } else {
      showToast('err', res.result.skip_reason || `场次 #${sessionId} 已在队列或运行中`)
    }
    await refreshOverviewOnly()
  } catch (e: any) {
    showToast('err', e?.message || '加入 AI 队列失败')
  } finally {
    enqueuingSessionId.value = null
  }
}

// --- Segments & Trash & Batch ---
function toggleSelectAllSegments() {
  if (allSelectedOnPage.value) {
    selectedSegUUIDs.value = []
  } else {
    selectedSegUUIDs.value = segments.value.map((s) => s.uuid)
  }
}

function toggleSelectSeg(uuid: string) {
  if (selectedSegUUIDs.value.includes(uuid)) {
    selectedSegUUIDs.value = selectedSegUUIDs.value.filter((u) => u !== uuid)
  } else {
    selectedSegUUIDs.value = [...selectedSegUUIDs.value, uuid]
  }
}

async function runBatchSegments(action: 'lock' | 'unlock' | 'shadow_hide' | 'shadow_show' | 'delete' | 'set_game') {
  if (selectedSegUUIDs.value.length === 0) return
  if (action === 'set_game' && !batchTargetGameId.value) {
    showToast('err', '请先填写目标游戏 ID')
    return
  }
  const labelMap: Record<string, string> = {
    lock: '批量锁定',
    unlock: '批量解锁',
    shadow_hide: '批量暗影隐藏',
    shadow_show: '批量恢复显示',
    delete: '批量移入回收站',
    set_game: `批量修改游戏为 #${batchTargetGameId.value}`,
  }
  if (!window.confirm(`确认对已勾选的 ${selectedSegUUIDs.value.length} 条切片执行「${labelMap[action]}」吗？`)) {
    return
  }
  try {
    const res = await api.admin.batchSegments({
      uuids: selectedSegUUIDs.value,
      action,
      game_id: action === 'set_game' ? Number(batchTargetGameId.value) : undefined,
    })
    showToast('ok', `${labelMap[action]}完成：影响 ${res.affected} 条切片`)
    selectedSegUUIDs.value = []
    await loadOverviewAndTab()
  } catch (e: any) {
    showToast('err', e.message || '批量操作失败')
  }
}

function openEditSegment(seg: SegmentItem) {
  editingSeg.value = seg
  segEditForm.value = {
    start_time: Math.floor(seg.start_time),
    end_time: Math.floor(seg.end_time),
    sub_tag: seg.sub_tag || '',
    note: seg.note || '',
    game_id: seg.game_id,
  }
}

async function saveSegmentEdit() {
  if (!editingSeg.value) return
  try {
    const updated = await api.admin.patchSegment(editingSeg.value.uuid, segEditForm.value)
    const idx = segments.value.findIndex((s) => s.uuid === updated.uuid)
    if (idx >= 0) segments.value[idx] = updated
    editingSeg.value = null
    showToast('ok', '切片修改已保存')
  } catch (e: any) {
    showToast('err', e.message || '保存失败')
  }
}

async function toggleSegmentLock(seg: SegmentItem) {
  try {
    const updated = await api.admin.patchSegment(seg.uuid, { locked: !seg.locked })
    const idx = segments.value.findIndex((s) => s.uuid === updated.uuid)
    if (idx >= 0) segments.value[idx] = updated
    showToast('ok', updated.locked ? '已锁定切片（免疫普通踩票）' : '已解除切片锁定')
    await refreshOverviewOnly()
  } catch (e: any) {
    showToast('err', e.message || '操作失败')
  }
}

async function toggleSegmentShadow(seg: SegmentItem) {
  try {
    const updated = await api.admin.patchSegment(seg.uuid, { shadow_hidden: !seg.shadow_hidden })
    const idx = segments.value.findIndex((s) => s.uuid === updated.uuid)
    if (idx >= 0) segments.value[idx] = updated
    showToast('ok', updated.shadow_hidden ? '已暗影隐藏切片' : '已恢复切片公开显示')
    await refreshOverviewOnly()
  } catch (e: any) {
    showToast('err', e.message || '操作失败')
  }
}

async function removeSegment(seg: SegmentItem) {
  if (
    !window.confirm(
      `确认将切片 [${seg.game?.name || seg.game_id}] (${formatTimestamp(seg.start_time)}-${formatTimestamp(seg.end_time)}) 移入回收站吗？（可在回收站随时还原）`
    )
  ) {
    return
  }
  try {
    await api.admin.deleteSegment(seg.uuid, false)
    segments.value = segments.value.filter((s) => s.uuid !== seg.uuid)
    selectedSegUUIDs.value = selectedSegUUIDs.value.filter((u) => u !== seg.uuid)
    showToast('ok', '已移入回收站（可随时还原）')
    await refreshOverviewOnly()
  } catch (e: any) {
    showToast('err', e.message || '删除失败')
  }
}

async function restoreTrashSegment(seg: AdminTrashSegment) {
  try {
    await api.admin.restoreSegment(seg.uuid)
    trashSegments.value = trashSegments.value.filter((x) => x.uuid !== seg.uuid)
    showToast('ok', `已从回收站恢复切片 [${seg.game?.name || seg.game_id}]`)
    await refreshOverviewOnly()
  } catch (e: any) {
    showToast('err', e.message || '恢复失败')
  }
}

async function hardDeleteTrashSegment(seg: AdminTrashSegment) {
  if (!window.confirm('彻底删除后将无法恢复，确认永久销毁该切片吗？')) return
  try {
    await api.admin.deleteSegment(seg.uuid, true)
    trashSegments.value = trashSegments.value.filter((x) => x.uuid !== seg.uuid)
    showToast('ok', '已永久销毁该切片')
    await refreshOverviewOnly()
  } catch (e: any) {
    showToast('err', e.message || '彻底删除失败')
  }
}

async function purgeAllTrash() {
  if (!window.confirm(`确认清空回收站全部 ${trashSegments.value.length} 条已软删除切片？此操作不可撤销。`)) return
  try {
    const res = await api.admin.purgeTrash(0)
    trashSegments.value = []
    showToast('ok', `回收站已清空，永久移除 ${res.purged} 条切片`)
    await refreshOverviewOnly()
  } catch (e: any) {
    showToast('err', e.message || '清空回收站失败')
  }
}

// --- Contributors & IP Clusters ---
async function updateContributorTrust(c: AdminContributor, newLevel: number) {
  try {
    const updated = await api.admin.patchContributor(c.user_id, { trust_level: newLevel })
    const idx = contributors.value.findIndex((x) => x.user_id === c.user_id)
    if (idx >= 0) contributors.value[idx] = updated
    showToast('ok', `已将 ${c.nickname || c.user_id.slice(0, 10)} 调整为 Lv.${newLevel}`)
  } catch (e: any) {
    showToast('err', e.message || '修改信任等级失败')
  }
}

async function toggleShadowban(c: AdminContributor) {
  try {
    const updated = await api.admin.patchContributor(c.user_id, { shadowbanned: !c.shadowbanned })
    const idx = contributors.value.findIndex((x) => x.user_id === c.user_id)
    if (idx >= 0) contributors.value[idx] = updated
    showToast('ok', updated.shadowbanned ? '已开启暗影封禁 (Shadowban)' : '已解除暗影封禁')
    await refreshOverviewOnly()
  } catch (e: any) {
    showToast('err', e.message || '操作失败')
  }
}

async function nukeContributor(c: AdminContributor) {
  const ok = window.confirm(
    `核爆回滚确认：\n将对用户 ${c.nickname || c.user_id.slice(0, 12)} 执行：\n1) 开启暗影封禁\n2) 批量隐藏其提交的全部未锁定切片\n3) 作废其全部投票并重算受影响切片分数\n\n确认执行？`
  )
  if (!ok) return
  try {
    const res = await api.admin.nukeContributor(c.user_id, 'admin_panel_nuke')
    showToast('ok', `回滚完成：隐藏 ${res.hidden_segments ?? 0} 条切片，作废 ${res.hidden_votes ?? 0} 次投票`)
    await loadOverviewAndTab()
  } catch (e: any) {
    showToast('err', e.message || '回滚失败')
  }
}

async function toggleIPClusterShadowban(ipHash: string, shadowbanned: boolean) {
  const verb = shadowbanned ? '批量影封' : '批量解封'
  if (!window.confirm(`确认对同 IP 哈希 ${ipHash.slice(0, 12)} 下的全部非认证账号执行「${verb}」？`)) return
  try {
    const res = await api.admin.shadowbanIPCluster(ipHash, shadowbanned)
    showToast('ok', `${verb}完成：影响 ${res.affected} 个关联账号`)
    ipClustersData.value = await api.admin.listIPClusters()
    await refreshOverviewOnly()
  } catch (e: any) {
    showToast('err', e.message || '操作失败')
  }
}

// --- Sessions & Videos ---
async function handleMergeSessions() {
  if (!mergeSourceSessionId.value || !mergeTargetSessionId.value || mergeSourceSessionId.value === mergeTargetSessionId.value) {
    showToast('err', '请选择两个不同的场次 ID')
    return
  }
  if (!window.confirm(`确定将场次 #${mergeSourceSessionId.value} 合并入 #${mergeTargetSessionId.value} 吗？`)) {
    return
  }
  try {
    await api.admin.mergeSessions(Number(mergeSourceSessionId.value), Number(mergeTargetSessionId.value))
    showToast('ok', `已将场次 #${mergeSourceSessionId.value} 合并到 #${mergeTargetSessionId.value}`)
    mergeSourceSessionId.value = ''
    mergeTargetSessionId.value = ''
    await loadOverviewAndTab()
  } catch (e: any) {
    showToast('err', e.message || '合并场次失败')
  }
}

async function handleAutoMergeSessions() {
  try {
    const res = await api.admin.autoMergeSessions()
    showToast('ok', `自动扫描完成：合并 ${res.merged_count} 场断播拆分，更新 ${res.offset_updated} 个视频偏移`)
    await loadOverviewAndTab()
  } catch (e: any) {
    showToast('err', e.message || '自动合并失败')
  }
}

async function splitVideoOut(bvid: string) {
  if (!window.confirm(`确认将视频 ${bvid} 从当前场次拆分为独立新场次？（偏移量会重置为 0）`)) return
  try {
    const res = await api.admin.splitVideoToNewSession(bvid)
    showToast('ok', `已拆出新场次 #${res.new_session.id}`)
    await loadOverviewAndTab()
  } catch (e: any) {
    showToast('err', e.message || '拆分场次失败')
  }
}

async function deleteWrongVideo(bvid: string) {
  if (!window.confirm(`确认从档案库删除误收录视频 ${bvid}？（若原场次无其他视频和切片会同步清理）`)) return
  try {
    await api.admin.deleteVideo(bvid)
    showToast('ok', `已删除视频源 ${bvid}`)
    await loadOverviewAndTab()
  } catch (e: any) {
    showToast('err', e.message || '删除视频失败')
  }
}

function openSessionEdit(ss: StreamSession) {
  editingSession.value = ss
  sessionEditForm.value = {
    stream_date: ss.stream_date || '',
    title: ss.title || '',
    completeness_override: ss.completeness_override || '',
    completeness_note: ss.completeness_note || '',
  }
}

async function saveSessionEdit() {
  if (!editingSession.value) return
  try {
    await api.admin.patchSession(editingSession.value.id, {
      stream_date: sessionEditForm.value.stream_date.trim(),
      title: sessionEditForm.value.title.trim(),
      completeness_override: sessionEditForm.value.completeness_override,
      completeness_note: sessionEditForm.value.completeness_note.trim(),
    })
    showToast('ok', `已更新场次 #${editingSession.value.id}`)
    editingSession.value = null
    await loadCurrentTab()
  } catch (e: any) {
    showToast('err', e.message || '更新场次失败')
  }
}

async function refreshSessionParts(sessionId: number) {
  refreshingSessionId.value = sessionId
  try {
    const res = await api.admin.refreshSession(sessionId)
    showToast(
      'ok',
      `场次 #${sessionId} 复查完成：检查 ${res.refresh.checked} 源，更新 ${res.refresh.updated} 源${res.refresh.failed ? `（失败 ${res.refresh.failed}）` : ''}`
    )
    await loadCurrentTab()
  } catch (e: any) {
    showToast('err', e.message || '刷新本场分P失败')
  } finally {
    refreshingSessionId.value = null
  }
}

async function refreshSingleVideo(bvid: string) {
  refreshingVideoBVID.value = bvid
  try {
    const res = await api.admin.refreshVideo(bvid)
    showToast(
      'ok',
      `${bvid} 已复查：${res.old_parts}P → ${res.new_parts}P（状态 ${res.video.sync_status || 'settled'}）`
    )
    await loadCurrentTab()
  } catch (e: any) {
    showToast('err', e.message || '刷新该 BV 分P失败')
  } finally {
    refreshingVideoBVID.value = ''
  }
}

function openBindVideoModal(ss: StreamSession) {
  bindingSession.value = ss
  bindVideoForm.value = {
    input: '',
    source_type: '',
    variant: '',
    offset_sec: '',
  }
}

async function submitBindVideo() {
  if (!bindingSession.value || !bindVideoForm.value.input.trim()) {
    showToast('err', '请输入 BV 号或 B站视频链接')
    return
  }
  bindVideoSaving.value = true
  try {
    const payload: { input: string; source_type?: string; variant?: string; offset_sec?: number } = {
      input: bindVideoForm.value.input.trim(),
    }
    if (bindVideoForm.value.source_type) payload.source_type = bindVideoForm.value.source_type
    if (bindVideoForm.value.variant) payload.variant = bindVideoForm.value.variant
    if (bindVideoForm.value.offset_sec !== '' && !Number.isNaN(Number(bindVideoForm.value.offset_sec))) {
      payload.offset_sec = Number(bindVideoForm.value.offset_sec)
    }
    const res = await api.admin.bindVideoToSession(bindingSession.value.id, payload)
    showToast(
      'ok',
      res.action === 'rebound'
        ? `已将已有视频 ${res.video.bvid} 改绑至场次 #${bindingSession.value.id}`
        : `已拉取并绑定新视频 ${res.video.bvid} 至场次 #${bindingSession.value.id}`
    )
    bindingSession.value = null
    await loadOverviewAndTab()
  } catch (e: any) {
    showToast('err', e.message || '绑定视频失败')
  } finally {
    bindVideoSaving.value = false
  }
}

async function recomputeSessionOffsets(sessionId: number) {
  try {
    const res = await api.admin.recomputeSessionOffsets(sessionId)
    if (res.offset_updated > 0) {
      const detail = (res.changes || [])
        .map((c) => `${c.bvid}: ${c.old_offset}s→${c.new_offset}s`)
        .join('，')
      showToast('ok', `场次 #${sessionId} 已自动对齐 ${res.offset_updated} 个官方视频（${detail}）`)
      await loadCurrentTab()
    } else {
      showToast('ok', `场次 #${sessionId} 无需调整偏移（当前已对齐或无可用第三方分P挂钟）`)
    }
  } catch (e: any) {
    showToast('err', e.message || '重算偏移失败')
  }
}

function openVideoEdit(v: VideoItem) {
  editingVideo.value = v
  videoEditForm.value = {
    offset_sec: v.offset_sec || 0,
    source_type: v.source_type || 'official',
    variant: v.variant || (v.source_type === 'official' ? 'official' : 'danmaku'),
    sync_status: v.sync_status || 'settled',
    session_id: v.session_id,
    title: v.title || '',
  }
}

async function saveVideoEdit() {
  if (!editingVideo.value) return
  try {
    await api.admin.patchVideo(editingVideo.value.bvid, {
      offset_sec: Number(videoEditForm.value.offset_sec) || 0,
      source_type: videoEditForm.value.source_type,
      variant: videoEditForm.value.variant,
      sync_status: videoEditForm.value.sync_status,
      session_id: Number(videoEditForm.value.session_id) || editingVideo.value.session_id,
      title: videoEditForm.value.title.trim() || undefined,
    })
    showToast('ok', `已更新视频 ${editingVideo.value.bvid}`)
    editingVideo.value = null
    await loadOverviewAndTab()
  } catch (e: any) {
    showToast('err', e.message || '更新视频失败')
  }
}

// --- Feedback & Guestbook ---
function feedbackCategoryLabel(cat: string): string {
  if (cat === 'too_early') return '标早了'
  if (cat === 'too_late') return '标晚了'
  if (cat === 'wrong_end') return '结束不准'
  if (cat === 'wrong_game') return '游戏名称有误'
  if (cat === 'source_issue') return '跳转/片源有误'
  if (cat === 'wrong_time') return '起止时间不准'
  if (cat === 'split_session') return '断播/场次需合并'
  return '其他异常/建议'
}

async function updateFeedbackStatus(item: FeedbackItem, status: 'open' | 'resolved' | 'ignored') {
  try {
    const adminNote = (feedbackNoteDrafts.value[item.id] ?? item.admin_note ?? '').trim()
    const updated = await api.admin.patchFeedback(item.id, { status, admin_note: adminNote })
    const idx = feedbackItems.value.findIndex((f) => f.id === updated.id)
    if (idx >= 0) feedbackItems.value[idx] = { ...feedbackItems.value[idx], ...updated }
    await refreshOverviewOnly()
    showToast('ok', status === 'resolved' ? '已保存说明并标为已修正（前台公开展示）' : status === 'ignored' ? '反馈已忽略（前台已隐藏）' : '已重新打开反馈')
  } catch (e: any) {
    showToast('err', e.message || '更新反馈状态失败')
  }
}

async function saveFeedbackNoteOnly(item: FeedbackItem) {
  try {
    const adminNote = (feedbackNoteDrafts.value[item.id] ?? '').trim()
    const updated = await api.admin.patchFeedback(item.id, { admin_note: adminNote })
    const idx = feedbackItems.value.findIndex((f) => f.id === updated.id)
    if (idx >= 0) feedbackItems.value[idx] = { ...feedbackItems.value[idx], ...updated }
    showToast('ok', adminNote ? '站长公开处理说明已保存' : '已清空处理说明')
  } catch (e: any) {
    showToast('err', e.message || '保存处理说明失败')
  }
}

function guestbookCategoryLabel(cat: string): string {
  if (cat === 'bug') return '体验问题 / Bug'
  if (cat === 'suggestion') return '功能建议'
  return '其他留言'
}

async function changeGuestbookMode(nextMode: 'open' | 'readonly' | 'hidden') {
  try {
    const res = await api.admin.setGuestbookMode(nextMode)
    guestbookMode.value = res.mode
    window.dispatchEvent(new CustomEvent('biliup-unconfirmed-updated'))
    showToast(
      'ok',
      nextMode === 'open'
        ? '临时留言区已切换为「开放收集」'
        : nextMode === 'readonly'
          ? '临时留言区已切换为「仅展示归档」'
          : '临时留言区已「彻底隐藏入口」'
    )
  } catch (e: any) {
    showToast('err', e.message || '切换留言区状态失败')
  }
}

async function saveGuestbookReply(item: GuestbookMessageItem) {
  try {
    const replyText = (guestbookReplyDrafts.value[item.id] ?? '').trim()
    const updated = await api.admin.patchGuestbookMessage(item.id, { admin_reply: replyText })
    const idx = guestbookItems.value.findIndex((m) => m.id === item.id)
    if (idx >= 0) guestbookItems.value[idx] = { ...guestbookItems.value[idx], ...updated }
    await refreshOverviewOnly()
    showToast('ok', replyText ? '站长回复已保存并公开展示' : '已清空站长回复')
  } catch (e: any) {
    showToast('err', e.message || '保存回复失败')
  }
}

async function toggleGuestbookField(item: GuestbookMessageItem, field: 'pinned' | 'hidden') {
  try {
    const nextVal = !item[field]
    const updated = await api.admin.patchGuestbookMessage(item.id, { [field]: nextVal })
    const idx = guestbookItems.value.findIndex((m) => m.id === item.id)
    if (idx >= 0) guestbookItems.value[idx] = { ...guestbookItems.value[idx], ...updated }
    await refreshOverviewOnly()
    showToast('ok', field === 'pinned' ? (nextVal ? '已置顶留言' : '已取消置顶') : nextVal ? '已隐藏留言' : '已恢复显示留言')
  } catch (e: any) {
    showToast('err', e.message || '操作失败')
  }
}

async function deleteGuestbookMsg(item: GuestbookMessageItem) {
  if (!confirm(`确认永久删除留言 #${item.id}？`)) return
  try {
    await api.admin.deleteGuestbookMessage(item.id)
    guestbookItems.value = guestbookItems.value.filter((m) => m.id !== item.id)
    await refreshOverviewOnly()
    showToast('ok', `已删除留言 #${item.id}`)
  } catch (e: any) {
    showToast('err', e.message || '删除留言失败')
  }
}

async function handleExportBackup() {
  try {
    const data = await api.admin.exportSnapshot()
    const blob = new Blob([JSON.stringify(data, null, 2)], { type: 'application/json' })
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = `biliup-datacenter-backup-${new Date().toISOString().slice(0, 10)}.json`
    a.click()
    URL.revokeObjectURL(url)
    showToast('ok', '全库 JSON 备份已生成并开始下载')
  } catch (e: any) {
    showToast('err', e.message || '导出备份失败')
  }
}

function handleIdentityEvent() {
  checkAuthAndLoad()
}

onMounted(() => {
  window.addEventListener('biliup:identity-changed', handleIdentityEvent)
  checkAuthAndLoad()
})

onUnmounted(() => {
  window.removeEventListener('biliup:identity-changed', handleIdentityEvent)
})
</script>

<template>
  <div class="max-w-7xl mx-auto px-4 py-6 space-y-5">
    <!-- Toast -->
    <div
      v-if="toast"
      class="fixed bottom-5 right-5 z-50 px-4 py-3 rounded-xl border shadow-2xl text-xs font-medium flex items-center gap-2 max-w-md"
      :class="
        toast.type === 'ok'
          ? 'bg-emerald-950/95 border-emerald-500/50 text-emerald-200'
          : 'bg-rose-950/95 border-rose-500/50 text-rose-200'
      "
    >
      <CheckCircle2 v-if="toast.type === 'ok'" class="w-4 h-4 shrink-0 text-emerald-400" />
      <AlertCircle v-else class="w-4 h-4 shrink-0 text-rose-400" />
      <span>{{ toast.text }}</span>
    </div>

    <!-- 未验证 / 非管理员解锁页 -->
    <div v-if="checkingAuth" class="py-20 flex flex-col items-center gap-3 text-slate-400">
      <Loader2 class="w-8 h-8 animate-spin text-amber-400" />
      <span class="text-sm">正在校验管理员权限...</span>
    </div>

    <div
      v-else-if="!identity?.is_admin"
      class="max-w-md mx-auto my-12 p-6 rounded-2xl bg-slate-900 border border-slate-800 shadow-2xl space-y-4"
    >
      <div class="flex items-center gap-2.5 text-amber-300 font-bold text-lg">
        <ShieldAlert class="w-6 h-6" />
        <span>管理员后台访问验证</span>
      </div>
      <p class="text-xs text-slate-400 leading-relaxed">
        此页面仅限本机管理端口（127.0.0.1:8081）站长使用，用于冲突裁决、众包认领审核撤回、切片批量治理与回收站、反捣乱风控、游戏与场次维护以及 SQLite 热备份。
      </p>
      <div class="space-y-2">
        <label class="block text-xs text-slate-300">请输入管理员密钥 (ADMIN_TOKEN)</label>
        <input
          v-model="tokenInput"
          type="password"
          placeholder="粘贴后端 ADMIN_TOKEN"
          @keyup.enter="unlockAdmin"
          class="w-full px-3 py-2.5 rounded-xl bg-slate-950 border border-slate-700 text-sm font-mono text-slate-100 focus:outline-none focus:border-amber-500"
        />
      </div>
      <div v-if="authError" class="text-xs text-rose-400 flex items-center gap-1.5">
        <AlertCircle class="w-4 h-4 shrink-0" />
        <span>{{ authError }}</span>
      </div>
      <button
        @click="unlockAdmin"
        class="w-full py-2.5 rounded-xl bg-amber-600 hover:bg-amber-500 text-sm font-semibold text-white cursor-pointer transition"
      >
        解锁后台管理中心
      </button>
    </div>

    <!-- 已认证管理员控制台 -->
    <template v-else>
      <div class="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 class="text-2xl font-bold text-slate-100 flex flex-wrap items-center gap-2.5">
            <ShieldAlert class="w-6 h-6 text-amber-400" />
            <span>管理员数据治理后台</span>
            <span
              v-if="overview?.pure_data_mode"
              class="px-2 py-0.5 rounded-full text-xs bg-emerald-500/20 text-emerald-300 border border-emerald-500/40"
            >
              纯数据中心模式
            </span>
            <span
              v-if="overview?.readonly_mode"
              class="px-2 py-0.5 rounded-full text-xs bg-rose-500/20 text-rose-300 border border-rose-500/40"
            >
              🔒 只读维护中
            </span>
          </h1>
          <p class="text-xs text-slate-400 mt-1">
            冲突裁决 · 众包认领审核撤回 · 切片批量治理与回收站 · IP 关联风控 · 异常体检 · SQLite 热备份
          </p>
        </div>

        <div class="flex items-center gap-2">
          <button
            @click="loadOverviewAndTab"
            :disabled="loading"
            class="px-3 py-2 rounded-xl border border-slate-700 bg-slate-900 hover:bg-slate-800 text-xs text-slate-200 inline-flex items-center gap-1.5 cursor-pointer"
          >
            <RefreshCw class="w-3.5 h-3.5" :class="loading ? 'animate-spin' : ''" />
            刷新全部
          </button>
          <button
            @click="handleExportBackup"
            class="px-3.5 py-2 rounded-xl bg-sky-600 hover:bg-sky-500 text-xs font-semibold text-white inline-flex items-center gap-1.5 cursor-pointer"
          >
            <Download class="w-3.5 h-3.5" />
            导出 JSON 快照
          </button>
        </div>
      </div>

      <!-- AI 熔断 / 系统未读告警全局横幅 -->
      <div
        v-if="overview?.stats?.ai_circuit_broken || (overview?.stats?.unacked_alerts || 0) > 0"
        class="rounded-2xl border px-4 py-3 flex flex-wrap items-center justify-between gap-3 text-xs"
        :class="
          overview?.stats?.ai_circuit_broken
            ? 'bg-rose-500/15 border-rose-500/40 text-rose-100'
            : 'bg-amber-500/12 border-amber-500/35 text-amber-100'
        "
      >
        <div class="flex items-center gap-2.5">
          <Bell class="w-4 h-4 shrink-0" :class="overview?.stats?.ai_circuit_broken ? 'text-rose-400' : 'text-amber-400'" />
          <span>
            <strong v-if="overview?.stats?.ai_circuit_broken">AI 识别已触发熔断保护</strong>
            <strong v-else>收到 {{ overview?.stats?.unacked_alerts }} 条未读系统告警</strong>
            <span class="opacity-85 ml-1.5">
              {{
                overview?.stats?.ai_circuit_broken
                  ? `（当前未读告警 ${overview?.stats?.unacked_alerts || 0} 条，请检查 API 额度/余额或外部引擎状态）`
                  : '（包含 AI 额度预警、上游异常或 B 站风控退避事件）'
              }}
            </span>
          </span>
        </div>
        <button
          @click="switchTab('tasks', 'alerts')"
          class="px-3 py-1.5 rounded-lg bg-slate-950/70 hover:bg-slate-900 border border-white/15 font-semibold cursor-pointer"
        >
          立即前往任务与告警中心 →
        </button>
      </div>

      <!-- 今日待办 & 全库 KPI 卡片（点击卡片直达对应治理模块） -->
      <div v-if="overview?.stats" class="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-6 gap-3">
        <button
          @click="switchTab('curation', 'conflicts')"
          class="p-3.5 rounded-xl bg-slate-900 border border-slate-800 hover:border-rose-500/40 text-left transition cursor-pointer"
        >
          <div class="text-[11px] text-slate-400">重叠冲突待裁决</div>
          <div
            class="text-xl font-bold mt-1"
            :class="(overview.stats.overlap_conflicts || 0) > 0 ? 'text-rose-400' : 'text-emerald-400'"
          >
            {{ overview.stats.overlap_conflicts || 0 }}
          </div>
          <div class="text-[11px] text-slate-500 mt-0.5">争议低分 {{ overview.stats.disputed_segments }}</div>
        </button>

        <button
          @click="switchTab('curation', 'active')"
          class="p-3.5 rounded-xl bg-slate-900 border border-slate-800 hover:border-sky-500/40 text-left transition cursor-pointer"
        >
          <div class="text-[11px] text-slate-400">人工切片 / 24h 新增</div>
          <div class="text-xl font-bold text-sky-400 mt-1">
            {{ overview.stats.total_segments }}
            <span class="text-xs font-normal text-emerald-400">+{{ overview.stats.recent_segments_24h || 0 }}</span>
          </div>
          <div class="text-[11px] text-slate-500 mt-0.5">已锁 {{ overview.stats.locked_segments }} · 回收站 {{ overview.stats.trash_segments || 0 }}</div>
        </button>

        <button
          @click="switchTab('curation', 'claims')"
          class="p-3.5 rounded-xl bg-slate-900 border border-slate-800 hover:border-violet-500/40 text-left transition cursor-pointer"
        >
          <div class="text-[11px] text-slate-400">帮认游戏待认 / 24h 认领</div>
          <div class="text-xl font-bold text-violet-300 mt-1">
            {{ overview.stats.active_unconfirmed || 0 }}
            <span class="text-xs font-normal text-emerald-400">+{{ overview.stats.recent_claims_24h || 0 }}</span>
          </div>
          <div class="text-[11px] text-slate-500 mt-0.5">视觉草稿场次 {{ overview.stats.pending_ai_sessions }}</div>
        </button>

        <button
          @click="switchTab('community', 'feedback')"
          class="p-3.5 rounded-xl bg-slate-900 border border-slate-800 hover:border-amber-500/40 text-left transition cursor-pointer"
        >
          <div class="text-[11px] text-slate-400">待处理反馈 / 未回留言</div>
          <div
            class="text-xl font-bold mt-1"
            :class="(overview.stats.open_feedback || 0) + (overview.stats.guestbook_unreplied || 0) > 0 ? 'text-amber-300' : 'text-emerald-400'"
          >
            {{ overview.stats.open_feedback || 0 }} <span class="text-slate-600 text-sm">/</span> {{ overview.stats.guestbook_unreplied || 0 }}
          </div>
          <div class="text-[11px] text-slate-500 mt-0.5">点击进入社区收件箱</div>
        </button>

        <button
          @click="switchTab('community', 'users')"
          class="p-3.5 rounded-xl bg-slate-900 border border-slate-800 hover:border-rose-500/40 text-left transition cursor-pointer"
        >
          <div class="text-[11px] text-slate-400">贡献者 / 已影封</div>
          <div class="text-xl font-bold text-slate-100 mt-1">
            {{ overview.stats.total_contributors }}
            <span class="text-xs font-normal text-rose-400">/ {{ overview.stats.shadowbanned_users }}</span>
          </div>
          <div class="text-[11px] text-slate-500 mt-0.5">总投票 {{ overview.stats.total_votes }}</div>
        </button>

        <button
          @click="switchTab('sessions')"
          class="p-3.5 rounded-xl bg-slate-900 border border-slate-800 hover:border-indigo-500/40 text-left transition cursor-pointer"
        >
          <div class="text-[11px] text-slate-400">场次 / 视频 / 游戏</div>
          <div class="text-xl font-bold text-indigo-300 mt-1">
            {{ overview.stats.total_sessions }}
            <span class="text-xs font-normal text-slate-400">/ {{ overview.stats.total_games }} 款</span>
          </div>
          <div class="text-[11px] text-slate-500 mt-0.5">已人工打标 {{ overview.stats.tagged_sessions }} 场 · {{ overview.stats.total_videos }} 源</div>
        </button>
      </div>

      <!-- 主功能导航 Tab（精简 6 项单行） -->
      <div class="flex items-center gap-1.5 overflow-x-auto bg-slate-900/90 p-1.5 rounded-2xl border border-slate-800">
        <button
          @click="switchTab('overview')"
          class="px-3.5 py-2 rounded-xl text-xs font-semibold inline-flex items-center gap-1.5 whitespace-nowrap shrink-0 transition cursor-pointer"
          :class="activeTab === 'overview' ? 'bg-sky-500/20 text-sky-300 border border-sky-500/40' : 'text-slate-400 hover:text-slate-200 border border-transparent'"
        >
          <LayoutDashboard class="w-3.5 h-3.5" /> 概览与配置
        </button>

        <button
          @click="switchTab('tasks')"
          class="px-3.5 py-2 rounded-xl text-xs font-semibold inline-flex items-center gap-1.5 whitespace-nowrap shrink-0 transition cursor-pointer"
          :class="activeTab === 'tasks' ? 'bg-violet-500/20 text-violet-200 border border-violet-500/40' : 'text-slate-400 hover:text-slate-200 border border-transparent'"
        >
          <ListChecks class="w-3.5 h-3.5" /> 任务中心
          <span
            v-if="overview?.stats?.ai_circuit_broken"
            class="px-1.5 py-0.5 rounded-full text-[10px] font-bold bg-rose-500 text-white leading-none"
          >
            熔断
          </span>
          <span
            v-else-if="(overview?.stats?.ai_running_jobs || 0) + (overview?.stats?.ai_queued_jobs || 0) > 0 || overview?.stats?.sync_running"
            class="px-1.5 py-0.5 rounded-full text-[10px] font-bold bg-sky-500 text-slate-950 leading-none inline-flex items-center gap-1"
          >
            <Loader2 class="w-2.5 h-2.5 animate-spin" />
            {{ (overview?.stats?.ai_running_jobs || 0) + (overview?.stats?.ai_queued_jobs || 0) + (overview?.stats?.sync_running ? 1 : 0) }}
          </span>
          <span
            v-if="!overview?.stats?.ai_circuit_broken && overview?.stats?.unacked_alerts"
            class="px-1.5 py-0.5 rounded-full text-[10px] font-bold bg-amber-500 text-slate-950 leading-none"
          >
            {{ overview.stats.unacked_alerts }}
          </span>
        </button>

        <button
          @click="switchTab('curation')"
          class="px-3.5 py-2 rounded-xl text-xs font-semibold inline-flex items-center gap-1.5 whitespace-nowrap shrink-0 transition cursor-pointer"
          :class="activeTab === 'curation' ? 'bg-sky-500/20 text-sky-300 border border-sky-500/40' : 'text-slate-400 hover:text-slate-200 border border-transparent'"
        >
          <Layers class="w-3.5 h-3.5" /> 切片治理
          <span
            v-if="overview?.stats?.overlap_conflicts"
            class="px-1.5 py-0.5 rounded-full text-[10px] font-bold bg-rose-500 text-white leading-none"
          >
            {{ overview.stats.overlap_conflicts }}
          </span>
          <span
            v-else-if="overview?.stats?.active_unconfirmed"
            class="px-1.5 py-0.5 rounded-full text-[10px] bg-violet-500/25 text-violet-200 leading-none"
          >
            {{ overview.stats.active_unconfirmed }}
          </span>
        </button>

        <button
          @click="switchTab('sessions')"
          class="px-3.5 py-2 rounded-xl text-xs font-semibold inline-flex items-center gap-1.5 whitespace-nowrap shrink-0 transition cursor-pointer"
          :class="activeTab === 'sessions' ? 'bg-indigo-500/20 text-indigo-300 border border-indigo-500/40' : 'text-slate-400 hover:text-slate-200 border border-transparent'"
        >
          <Film class="w-3.5 h-3.5" /> 场次视频
        </button>

        <button
          @click="switchTab('games')"
          class="px-3.5 py-2 rounded-xl text-xs font-semibold inline-flex items-center gap-1.5 whitespace-nowrap shrink-0 transition cursor-pointer"
          :class="activeTab === 'games' ? 'bg-emerald-500/20 text-emerald-300 border border-emerald-500/40' : 'text-slate-400 hover:text-slate-200 border border-transparent'"
        >
          <Gamepad2 class="w-3.5 h-3.5" /> 游戏库
        </button>

        <button
          @click="switchTab('community')"
          class="px-3.5 py-2 rounded-xl text-xs font-semibold inline-flex items-center gap-1.5 whitespace-nowrap shrink-0 transition cursor-pointer"
          :class="activeTab === 'community' ? 'bg-amber-500/20 text-amber-200 border border-amber-500/40' : 'text-slate-400 hover:text-slate-200 border border-transparent'"
        >
          <Users class="w-3.5 h-3.5" /> 社区与风控
          <span
            v-if="(overview?.stats?.open_feedback || 0) + (overview?.stats?.guestbook_unreplied || 0) > 0"
            class="px-1.5 py-0.5 rounded-full text-[10px] font-bold bg-amber-500 text-slate-950 leading-none"
          >
            {{ (overview?.stats?.open_feedback || 0) + (overview?.stats?.guestbook_unreplied || 0) }}
          </span>
        </button>
      </div>

      <!-- TAB 1: 概览与配置（运行策略 + AI/预算/告警渠道/B站数据源） -->
      <div v-if="activeTab === 'overview'" class="space-y-4">
        <div class="inline-flex rounded-xl bg-slate-900 border border-slate-800 p-1 text-xs">
          <button
            @click="overviewSubTab = 'ops'"
            class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1.5 cursor-pointer"
            :class="overviewSubTab === 'ops' ? 'bg-sky-500/20 text-sky-300' : 'text-slate-400 hover:text-white'"
          >
            <LayoutDashboard class="w-3.5 h-3.5" /> 运行与同步策略
          </button>
          <button
            @click="overviewSubTab = 'config'"
            class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1.5 cursor-pointer"
            :class="overviewSubTab === 'config' ? 'bg-violet-500/20 text-violet-200' : 'text-slate-400 hover:text-white'"
          >
            <Bot class="w-3.5 h-3.5" /> AI 引擎 / 预算 / 告警 / B站数据源
          </button>
        </div>

        <AdminOpsDashboard
          v-if="overviewSubTab === 'ops'"
          @toast="(p) => showToast(p.type, p.text)"
          @refresh-overview="refreshOverviewOnly"
          @jump-tab="jumpLegacyTab"
        />

        <AdminAISettings
          v-else
          @toast="(p) => showToast(p.type, p.text)"
          @changed="refreshOverviewOnly"
        />
      </div>

      <!-- TAB 2: 任务中心（AI 视觉队列 + 同步/对账流水 + 系统告警） -->
      <AdminTaskCenter
        v-else-if="activeTab === 'tasks'"
        :initial-sub-tab="tasksSubTab"
        @toast="(p) => showToast(p.type, p.text)"
        @refresh-overview="refreshOverviewOnly"
        @jump-config="(sub) => switchTab('overview', sub === 'ai' ? 'config' : 'ops')"
      />

      <!-- TAB 3: 切片治理（冲突裁决 / 线上切片 / 回收站 / 帮认审核与历史草稿） -->
      <div v-else-if="activeTab === 'curation'" class="space-y-4">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="inline-flex flex-wrap rounded-xl bg-slate-900 border border-slate-800 p-1 text-xs gap-0.5">
            <button
              @click="curationSubTab = 'conflicts'; loadCurrentTab()"
              class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1.5 cursor-pointer"
              :class="curationSubTab === 'conflicts' ? 'bg-rose-500/20 text-rose-200' : 'text-slate-400 hover:text-white'"
            >
              <GitCompare class="w-3.5 h-3.5" />
              冲突裁决
              <span
                v-if="overview?.stats?.overlap_conflicts"
                class="px-1.5 py-0.5 rounded-full text-[10px] font-bold bg-rose-500 text-white leading-none"
              >
                {{ overview.stats.overlap_conflicts }}
              </span>
            </button>
            <button
              @click="curationSubTab = 'active'; loadCurrentTab()"
              class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1.5 cursor-pointer"
              :class="curationSubTab === 'active' ? 'bg-sky-500/20 text-sky-300' : 'text-slate-400 hover:text-white'"
            >
              <Layers class="w-3.5 h-3.5" />
              线上切片
            </button>
            <button
              @click="curationSubTab = 'trash'; loadCurrentTab()"
              class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1.5 cursor-pointer"
              :class="curationSubTab === 'trash' ? 'bg-rose-500/20 text-rose-200' : 'text-slate-400 hover:text-white'"
            >
              <Trash2 class="w-3.5 h-3.5" />
              回收站 ({{ overview?.stats?.trash_segments || trashSegments.length }})
            </button>
            <button
              @click="curationSubTab = 'claims'; loadCurrentTab()"
              class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1.5 cursor-pointer"
              :class="curationSubTab === 'claims' ? 'bg-violet-500/20 text-violet-200' : 'text-slate-400 hover:text-white'"
            >
              <Sparkles class="w-3.5 h-3.5" />
              帮认审核 & 历史草稿
              <span
                v-if="overview?.stats?.active_unconfirmed"
                class="px-1.5 py-0.5 rounded-full text-[10px] bg-violet-500/25 text-violet-200 leading-none"
              >
                {{ overview.stats.active_unconfirmed }}
              </span>
            </button>
          </div>

          <div v-if="curationSubTab === 'active'" class="flex flex-wrap items-center gap-2">
            <select
              v-model="segStatus"
              @change="loadCurrentTab"
              class="px-2.5 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-xs text-slate-200"
            >
              <option value="all">全部切片</option>
              <option value="disputed">争议低分</option>
              <option value="locked">已锁定</option>
              <option value="shadow">暗影隐藏</option>
            </select>
            <div class="relative">
              <Search class="w-3.5 h-3.5 text-slate-500 absolute left-2.5 top-1/2 -translate-y-1/2" />
              <input
                v-model="segQuery"
                @keyup.enter="loadCurrentTab"
                placeholder="搜游戏 / BV / 提交者 / 备注..."
                class="pl-8 pr-3 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-xs text-white w-56"
              />
            </div>
            <button @click="loadCurrentTab" class="px-3 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-xs text-white cursor-pointer">
              筛选
            </button>
          </div>

          <div v-else-if="curationSubTab === 'trash'" class="flex items-center gap-2">
            <button
              v-if="trashSegments.length > 0"
              @click="purgeAllTrash"
              class="px-3 py-1.5 rounded-lg bg-rose-600 hover:bg-rose-500 text-xs font-semibold text-white cursor-pointer"
            >
              清空回收站（永久销毁）
            </button>
          </div>
        </div>

        <!-- 子视图 1：重叠冲突裁决 -->
        <AdminClaimsAndConflicts
          v-if="curationSubTab === 'conflicts'"
          mode="conflicts"
          @toast="(p) => showToast(p.type, p.text)"
          @refresh-overview="refreshOverviewOnly"
        />

        <!-- 子视图 2：帮认审核 & 视觉分段管理 -->
        <AdminClaimsAndConflicts
          v-else-if="curationSubTab === 'claims'"
          mode="claims"
          @toast="(p) => showToast(p.type, p.text)"
          @refresh-overview="refreshOverviewOnly"
        />

        <!-- 批量操作浮条 -->
        <div
          v-if="curationSubTab === 'active' && selectedSegUUIDs.length > 0"
          class="p-3 rounded-xl bg-sky-950/70 border border-sky-500/40 flex flex-wrap items-center gap-2 text-xs"
        >
          <span class="font-semibold text-sky-200 mr-1">已勾选 {{ selectedSegUUIDs.length }} 条：</span>
          <button @click="runBatchSegments('lock')" class="px-2.5 py-1 rounded bg-amber-500/20 text-amber-200 hover:bg-amber-500/30 cursor-pointer">批量锁定</button>
          <button @click="runBatchSegments('unlock')" class="px-2.5 py-1 rounded bg-slate-800 text-slate-200 hover:bg-slate-700 cursor-pointer">批量解锁</button>
          <button @click="runBatchSegments('shadow_hide')" class="px-2.5 py-1 rounded bg-slate-800 text-slate-200 hover:bg-slate-700 cursor-pointer">批量影藏</button>
          <button @click="runBatchSegments('shadow_show')" class="px-2.5 py-1 rounded bg-emerald-500/20 text-emerald-200 hover:bg-emerald-500/30 cursor-pointer">批量恢复显示</button>
          <div class="inline-flex items-center gap-1 ml-1">
            <input
              v-model.number="batchTargetGameId"
              type="number"
              placeholder="目标游戏ID"
              class="w-24 px-2 py-1 rounded bg-slate-950 border border-slate-700 text-xs text-white"
            />
            <button @click="runBatchSegments('set_game')" class="px-2.5 py-1 rounded bg-indigo-600 hover:bg-indigo-500 text-white cursor-pointer">批量改游戏</button>
          </div>
          <button @click="runBatchSegments('delete')" class="ml-auto px-2.5 py-1 rounded bg-rose-600 hover:bg-rose-500 text-white cursor-pointer">
            批量移入回收站
          </button>
        </div>

        <!-- 线上切片表格 -->
        <div v-if="curationSubTab === 'active'" class="rounded-2xl bg-slate-900 border border-slate-800 overflow-hidden">
          <div class="overflow-x-auto">
            <table class="w-full text-left text-xs">
              <thead class="bg-slate-950/80 text-slate-400 border-b border-slate-800">
                <tr>
                  <th class="px-3 py-2.5 w-8">
                    <input type="checkbox" :checked="allSelectedOnPage" @change="toggleSelectAllSegments" class="accent-sky-500" />
                  </th>
                  <th class="px-3 py-2.5">游戏 / 标签</th>
                  <th class="px-3 py-2.5">场次 / 时间区间</th>
                  <th class="px-3 py-2.5">票数 / 状态</th>
                  <th class="px-3 py-2.5">提交者</th>
                  <th class="px-3 py-2.5 text-right">操作</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-slate-800/70">
                <tr v-for="seg in segments" :key="seg.uuid" class="hover:bg-slate-800/30">
                  <td class="px-3 py-2.5">
                    <input
                      type="checkbox"
                      :checked="selectedSegUUIDs.includes(seg.uuid)"
                      @change="toggleSelectSeg(seg.uuid)"
                      class="accent-sky-500"
                    />
                  </td>
                  <td class="px-3 py-2.5">
                    <div class="font-semibold text-white flex items-center gap-1.5">
                      <span class="w-2 h-2 rounded-full" :style="{ backgroundColor: seg.game?.color || '#38bdf8' }"></span>
                      <span>{{ seg.game?.name || `#${seg.game_id}` }}</span>
                      <span v-if="seg.sub_tag" class="px-1.5 py-0.5 rounded bg-slate-800 text-[10px] text-sky-300">{{ seg.sub_tag }}</span>
                    </div>
                    <div v-if="seg.note" class="text-[11px] text-slate-500 truncate max-w-xs">{{ seg.note }}</div>
                  </td>
                  <td class="px-3 py-2.5 font-mono">
                    <div class="text-slate-200">{{ formatTimestamp(seg.start_time) }} → {{ formatTimestamp(seg.end_time) }}</div>
                    <div class="text-[11px] text-slate-500">
                      {{ (seg as any).session_date || `Session #${seg.session_id}` }} ·
                      <a v-if="seg.bvid" :href="`/workbench/${seg.bvid}?t=${Math.floor(seg.start_time)}`" target="_blank" class="text-sky-400 hover:underline">
                        {{ seg.bvid }}
                      </a>
                    </div>
                  </td>
                  <td class="px-3 py-2.5">
                    <div class="font-mono" :class="seg.score > 0 ? 'text-emerald-400' : 'text-rose-400'">
                      +{{ seg.upvotes }} / -{{ seg.downvotes }} ({{ seg.score }})
                    </div>
                    <div class="flex items-center gap-1 mt-0.5">
                      <span v-if="seg.locked" class="px-1.5 py-0.5 rounded bg-amber-500/20 text-amber-300 text-[10px]">已锁</span>
                      <span v-if="seg.shadow_hidden" class="px-1.5 py-0.5 rounded bg-rose-500/20 text-rose-300 text-[10px]">影藏</span>
                    </div>
                  </td>
                  <td class="px-3 py-2.5 text-slate-300">
                    <div>{{ (seg as any).submitter_nickname || seg.submitter_id.slice(0, 10) }}</div>
                    <div class="text-[10px] text-slate-500 font-mono">Lv.{{ (seg as any).submitter_trust_level ?? 0 }}</div>
                  </td>
                  <td class="px-3 py-2.5 text-right whitespace-nowrap space-x-1">
                    <button @click="openEditSegment(seg)" class="p-1.5 rounded bg-slate-800 hover:bg-slate-700 text-sky-300 cursor-pointer" title="编辑">
                      <Edit3 class="w-3.5 h-3.5" />
                    </button>
                    <button @click="toggleSegmentLock(seg)" class="p-1.5 rounded bg-slate-800 hover:bg-slate-700 text-amber-300 cursor-pointer" title="锁定/解锁">
                      <Unlock v-if="seg.locked" class="w-3.5 h-3.5" />
                      <Lock v-else class="w-3.5 h-3.5" />
                    </button>
                    <button @click="toggleSegmentShadow(seg)" class="p-1.5 rounded bg-slate-800 hover:bg-slate-700 text-slate-300 cursor-pointer" title="暗影隐藏/恢复">
                      <Eye v-if="seg.shadow_hidden" class="w-3.5 h-3.5" />
                      <EyeOff v-else class="w-3.5 h-3.5" />
                    </button>
                    <button @click="removeSegment(seg)" class="p-1.5 rounded bg-rose-500/15 hover:bg-rose-500/30 text-rose-300 cursor-pointer" title="移入回收站">
                      <Trash2 class="w-3.5 h-3.5" />
                    </button>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>

        <!-- 软删除回收站表格 -->
        <div v-else-if="curationSubTab === 'trash'" class="rounded-2xl bg-slate-900 border border-slate-800 overflow-hidden">
          <div v-if="trashSegments.length === 0" class="p-10 text-center text-sm text-slate-400">
            回收站为空，无已删除切片。
          </div>
          <div v-else class="overflow-x-auto">
            <table class="w-full text-left text-xs">
              <thead class="bg-slate-950/80 text-slate-400 border-b border-slate-800">
                <tr>
                  <th class="px-4 py-2.5">游戏</th>
                  <th class="px-4 py-2.5">场次 / 时间区间</th>
                  <th class="px-4 py-2.5">原提交者</th>
                  <th class="px-4 py-2.5">删除时间</th>
                  <th class="px-4 py-2.5 text-right">操作</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-slate-800/70">
                <tr v-for="sg in trashSegments" :key="sg.uuid" class="hover:bg-slate-800/30">
                  <td class="px-4 py-2.5 font-semibold text-white">{{ sg.game?.name || `#${sg.game_id}` }}</td>
                  <td class="px-4 py-2.5 font-mono text-slate-300">
                    {{ sg.session_date || `#${sg.session_id}` }} · {{ formatTimestamp(sg.start_time) }}~{{ formatTimestamp(sg.end_time) }}
                  </td>
                  <td class="px-4 py-2.5 text-slate-400">{{ sg.submitter_nickname || sg.submitter_id.slice(0, 10) }}</td>
                  <td class="px-4 py-2.5 text-slate-500">{{ sg.deleted_at_iso ? new Date(sg.deleted_at_iso).toLocaleString() : '-' }}</td>
                  <td class="px-4 py-2.5 text-right space-x-2">
                    <button
                      @click="restoreTrashSegment(sg)"
                      class="px-2.5 py-1 rounded bg-emerald-600/80 hover:bg-emerald-500 text-white inline-flex items-center gap-1 cursor-pointer"
                    >
                      <RotateCcw class="w-3 h-3" /> 还原
                    </button>
                    <button
                      @click="hardDeleteTrashSegment(sg)"
                      class="px-2.5 py-1 rounded bg-rose-500/20 hover:bg-rose-500/40 text-rose-300 cursor-pointer"
                    >
                      彻底删除
                    </button>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </div>

      <!-- TAB 6: 社区与风控（纠错反馈 / 临时留言 / 贡献者 / IP 团伙 / 异常雷达 / 投票明细 / 操作审计） -->
      <div v-else-if="activeTab === 'community'" class="space-y-4">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="inline-flex flex-wrap rounded-xl bg-slate-900 border border-slate-800 p-1 text-xs gap-0.5">
            <button
              @click="communitySubTab = 'feedback'; loadCurrentTab()"
              class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1.5 cursor-pointer"
              :class="communitySubTab === 'feedback' ? 'bg-amber-500/20 text-amber-200' : 'text-slate-400 hover:text-white'"
            >
              <MessageSquareWarning class="w-3.5 h-3.5" />
              纠错反馈 ({{ overview?.stats?.open_feedback || 0 }})
            </button>
            <button
              @click="communitySubTab = 'guestbook'; loadCurrentTab()"
              class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1.5 cursor-pointer"
              :class="communitySubTab === 'guestbook' ? 'bg-emerald-500/20 text-emerald-200' : 'text-slate-400 hover:text-white'"
            >
              <MessageSquareText class="w-3.5 h-3.5" />
              临时留言 ({{ overview?.stats?.guestbook_unreplied || 0 }})
            </button>
            <button
              @click="communitySubTab = 'users'; loadCurrentTab()"
              class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1.5 cursor-pointer"
              :class="communitySubTab === 'users' ? 'bg-rose-500/20 text-rose-200' : 'text-slate-400 hover:text-white'"
            >
              <Users class="w-3.5 h-3.5" /> 贡献者
            </button>
            <button
              @click="communitySubTab = 'clusters'; loadCurrentTab()"
              class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1 cursor-pointer"
              :class="communitySubTab === 'clusters' ? 'bg-amber-500/20 text-amber-200' : 'text-slate-400 hover:text-white'"
            >
              IP 团伙
            </button>
            <button
              @click="communitySubTab = 'radar'; loadCurrentTab()"
              class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1 cursor-pointer"
              :class="communitySubTab === 'radar' ? 'bg-rose-500/20 text-rose-200' : 'text-slate-400 hover:text-white'"
            >
              <Radar class="w-3.5 h-3.5" /> 异常雷达
            </button>
            <button
              @click="communitySubTab = 'votes'; loadCurrentTab()"
              class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1 cursor-pointer"
              :class="communitySubTab === 'votes' ? 'bg-sky-500/20 text-sky-200' : 'text-slate-400 hover:text-white'"
            >
              投票明细
            </button>
            <button
              @click="communitySubTab = 'audit'; loadCurrentTab()"
              class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1 cursor-pointer"
              :class="communitySubTab === 'audit' ? 'bg-amber-500/20 text-amber-200' : 'text-slate-400 hover:text-white'"
            >
              <ScrollText class="w-3.5 h-3.5" /> 操作审计
            </button>
          </div>

          <select
            v-if="communitySubTab === 'feedback'"
            v-model="feedbackStatus"
            @change="loadCurrentTab"
            class="px-3 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-xs text-slate-200"
          >
            <option value="open">待处理</option>
            <option value="resolved">已处理</option>
            <option value="ignored">已忽略</option>
            <option value="all">全部反馈</option>
          </select>

          <div v-else-if="communitySubTab === 'guestbook'" class="flex items-center gap-1.5 text-xs">
            <span class="text-slate-400 mr-1">公网留言开关：</span>
            <button
              v-for="m in (['open', 'readonly', 'hidden'] as const)"
              :key="m"
              @click="changeGuestbookMode(m)"
              class="px-2.5 py-1 rounded-lg border cursor-pointer"
              :class="
                guestbookMode === m
                  ? 'bg-emerald-500/20 border-emerald-500/50 text-emerald-200 font-semibold'
                  : 'bg-slate-900 border-slate-800 text-slate-400 hover:text-white'
              "
            >
              {{ m === 'open' ? '开放收集' : m === 'readonly' ? '仅展示归档' : '隐藏入口' }}
            </button>
          </div>

          <input
            v-else-if="communitySubTab === 'users'"
            v-model="contribQuery"
            placeholder="搜昵称 / UserID / IP Hash..."
            class="px-3 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-xs text-white w-56"
          />
        </div>

        <!-- 子视图 1：反馈列表 -->
        <div v-if="communitySubTab === 'feedback'" class="space-y-3">
          <div v-if="feedbackItems.length === 0" class="rounded-2xl bg-slate-900 border border-slate-800 p-10 text-center text-sm text-slate-400">
            当前筛选下无用户反馈。
          </div>
          <div v-for="fb in feedbackItems" :key="fb.id" class="rounded-2xl bg-slate-900 border border-slate-800 p-4 space-y-2.5">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="flex flex-wrap items-center gap-2 text-xs">
                <span class="px-2 py-0.5 rounded bg-amber-500/20 text-amber-200 font-semibold">{{ feedbackCategoryLabel(fb.category) }}</span>
                <span
                  v-if="(fb.agree_count || 0) > 0"
                  class="px-2 py-0.5 rounded bg-sky-500/20 text-sky-300 font-semibold"
                >
                  👍 同感 {{ fb.agree_count }}
                </span>
                <span class="font-mono text-sky-300">{{ fb.session_date || `#${fb.session_id}` }}</span>
                <a v-if="fb.bvid" :href="`/workbench/${fb.bvid}`" target="_blank" class="text-sky-400 hover:underline inline-flex items-center gap-1">
                  {{ fb.bvid }} <ExternalLink class="w-3 h-3" />
                </a>
                <span class="text-slate-500">· {{ fb.nickname || fb.submitter_id?.slice(0, 10) || '热心观众' }}</span>
                <span class="text-slate-600 text-[11px]">{{ new Date(fb.created_at).toLocaleString() }}</span>
              </div>
              <div class="flex items-center gap-1.5 text-xs">
                <button v-if="fb.status !== 'resolved'" @click="updateFeedbackStatus(fb, 'resolved')" class="px-2.5 py-1 rounded bg-emerald-600/80 hover:bg-emerald-500 text-white cursor-pointer">
                  保存说明并标为已修正
                </button>
                <button v-if="fb.status !== 'ignored'" @click="updateFeedbackStatus(fb, 'ignored')" class="px-2.5 py-1 rounded bg-slate-800 hover:bg-slate-700 text-slate-300 cursor-pointer">
                  忽略（前台隐藏）
                </button>
                <button v-if="fb.status !== 'open'" @click="updateFeedbackStatus(fb, 'open')" class="px-2.5 py-1 rounded bg-slate-800 hover:bg-slate-700 text-amber-300 cursor-pointer">
                  重开
                </button>
              </div>
            </div>
            <p class="text-sm text-slate-200 whitespace-pre-wrap">{{ fb.message }}</p>
            <div class="flex items-center gap-2 pt-1">
              <input
                v-model="feedbackNoteDrafts[fb.id]"
                placeholder="填写站长公开处理说明（会同步展示在游戏详情页该条反馈下，如：已调整起点至 00:55:00）..."
                class="flex-1 px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-xs text-white"
              />
              <button @click="saveFeedbackNoteOnly(fb)" class="px-3 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-xs text-emerald-300 cursor-pointer">
                仅保存说明
              </button>
            </div>
          </div>
        </div>

        <!-- 子视图 2：临时留言列表 -->
        <div v-else-if="communitySubTab === 'guestbook'" class="space-y-3">
          <div v-if="guestbookItems.length === 0" class="rounded-2xl bg-slate-900 border border-slate-800 p-10 text-center text-sm text-slate-400">
            暂无用户留言。
          </div>
          <div v-for="msg in guestbookItems" :key="msg.id" class="rounded-2xl bg-slate-900 border border-slate-800 p-4 space-y-3">
            <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
              <div class="flex items-center gap-2">
                <span class="px-2 py-0.5 rounded bg-slate-800 text-sky-300">{{ guestbookCategoryLabel(msg.category) }}</span>
                <span class="text-slate-200 font-semibold">{{ msg.nickname || msg.submitter_id?.slice(0, 10) || '热心观众' }}</span>
                <span v-if="msg.pinned" class="px-1.5 py-0.5 rounded bg-amber-500/20 text-amber-300">置顶</span>
                <span v-if="msg.hidden" class="px-1.5 py-0.5 rounded bg-rose-500/20 text-rose-300">已隐藏</span>
                <span class="text-slate-500">{{ new Date(msg.created_at).toLocaleString() }}</span>
              </div>
              <div class="flex items-center gap-1.5">
                <button @click="toggleGuestbookField(msg, 'pinned')" class="px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 text-amber-300 cursor-pointer inline-flex items-center gap-1">
                  <Pin class="w-3 h-3" /> {{ msg.pinned ? '取消置顶' : '置顶' }}
                </button>
                <button @click="toggleGuestbookField(msg, 'hidden')" class="px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 text-slate-300 cursor-pointer">
                  {{ msg.hidden ? '恢复显示' : '隐藏' }}
                </button>
                <button @click="deleteGuestbookMsg(msg)" class="px-2 py-1 rounded bg-rose-500/15 hover:bg-rose-500/30 text-rose-300 cursor-pointer">
                  删除
                </button>
              </div>
            </div>
            <p class="text-sm text-slate-100 whitespace-pre-wrap">{{ msg.content }}</p>
            <div class="flex items-center gap-2">
              <input
                v-model="guestbookReplyDrafts[msg.id]"
                placeholder="输入站长公开回复（留空保存即清空回复）..."
                class="flex-1 px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-xs text-white"
              />
              <button @click="saveGuestbookReply(msg)" class="px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-xs font-semibold text-white cursor-pointer">
                保存回复
              </button>
            </div>
          </div>
        </div>

        <!-- 子视图 3：常规贡献者治理 -->
        <div v-else-if="communitySubTab === 'users'" class="rounded-2xl bg-slate-900 border border-slate-800 overflow-hidden">
          <div class="overflow-x-auto">
            <table class="w-full text-left text-xs">
              <thead class="bg-slate-950/80 text-slate-400 border-b border-slate-800">
                <tr>
                  <th class="px-4 py-2.5">贡献者</th>
                  <th class="px-4 py-2.5">信任等级</th>
                  <th class="px-4 py-2.5">切片 / 投票 / 信誉</th>
                  <th class="px-4 py-2.5">脱敏 IP Hash</th>
                  <th class="px-4 py-2.5 text-right">风控操作</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-slate-800/70">
                <tr v-for="c in filteredContributors" :key="c.user_id" class="hover:bg-slate-800/30">
                  <td class="px-4 py-2.5">
                    <div class="font-semibold text-white flex items-center gap-1.5">
                      <span>{{ c.nickname || '未命名观众' }}</span>
                      <span v-if="c.shadowbanned" class="px-1.5 py-0.5 rounded bg-rose-500/20 text-rose-300 text-[10px]">Shadowban</span>
                    </div>
                    <div class="text-[10px] font-mono text-slate-500">{{ c.user_id.slice(0, 16) }}...</div>
                  </td>
                  <td class="px-4 py-2.5">
                    <select
                      :value="c.trust_level"
                      @change="updateContributorTrust(c, Number(($event.target as HTMLSelectElement).value))"
                      class="px-2 py-1 rounded bg-slate-950 border border-slate-700 text-xs text-slate-200"
                    >
                      <option :value="0">Lv.0 新手沙盒</option>
                      <option :value="1">Lv.1 常规贡献者</option>
                      <option :value="2">Lv.2 认证协作者</option>
                      <option :value="3">Lv.3 管理员</option>
                    </select>
                  </td>
                  <td class="px-4 py-2.5 font-mono text-slate-300">
                    {{ c.total_segments }} 段 · {{ c.total_votes }} 票 · {{ c.reputation }} 分
                  </td>
                  <td class="px-4 py-2.5 font-mono text-[11px] text-slate-500">{{ c.last_ip_hash ? c.last_ip_hash.slice(0, 12) : '-' }}</td>
                  <td class="px-4 py-2.5 text-right space-x-1.5">
                    <button
                      @click="toggleShadowban(c)"
                      class="px-2.5 py-1 rounded bg-slate-800 hover:bg-slate-700 text-xs text-amber-300 cursor-pointer"
                    >
                      {{ c.shadowbanned ? '解封' : 'Shadowban' }}
                    </button>
                    <button
                      @click="nukeContributor(c)"
                      class="px-2.5 py-1 rounded bg-rose-600/80 hover:bg-rose-500 text-xs text-white inline-flex items-center gap-1 cursor-pointer"
                    >
                      <Flame class="w-3 h-3" /> Nuke
                    </button>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>

        <!-- 子视图 4：同 IP Hash 多账号马甲集群 -->
        <div v-else-if="communitySubTab === 'clusters'" class="space-y-3">
          <div v-if="ipClustersData.clusters.length === 0" class="rounded-2xl bg-slate-900 border border-slate-800 p-10 text-center text-sm text-slate-400">
            未检测到同 IP 哈希下关联多个账号的马甲集群。
          </div>
          <div
            v-for="cl in ipClustersData.clusters"
            :key="cl.ip_hash"
            class="rounded-2xl bg-slate-900 border border-slate-800 p-4 space-y-3"
          >
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="text-xs flex items-center gap-2">
                <span class="font-mono text-amber-300 font-bold">IP Hash: {{ cl.ip_hash.slice(0, 16) }}</span>
                <span class="px-2 py-0.5 rounded bg-slate-800 text-slate-200">{{ cl.account_count }} 个账号</span>
                <span class="text-slate-400">总切片 {{ cl.total_segments }} · 已影封 {{ cl.shadowban_count }}</span>
              </div>
              <div class="flex items-center gap-2 text-xs">
                <button
                  @click="toggleIPClusterShadowban(cl.ip_hash, true)"
                  class="px-3 py-1 rounded-lg bg-rose-600/80 hover:bg-rose-500 text-white cursor-pointer"
                >
                  批量影封该 IP 下小号
                </button>
                <button
                  @click="toggleIPClusterShadowban(cl.ip_hash, false)"
                  class="px-3 py-1 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-200 cursor-pointer"
                >
                  批量解封
                </button>
              </div>
            </div>
            <div class="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-2 text-xs">
              <div v-for="acc in cl.accounts" :key="acc.user_id" class="p-2.5 rounded-xl bg-slate-950 border border-slate-800 flex items-center justify-between">
                <div>
                  <div class="text-white font-medium">{{ acc.nickname || '未命名' }} (Lv.{{ acc.trust_level }})</div>
                  <div class="text-[10px] font-mono text-slate-500">{{ acc.user_id.slice(0, 14) }} · {{ acc.total_segments }}段</div>
                </div>
                <span v-if="acc.shadowbanned" class="px-1.5 py-0.5 rounded bg-rose-500/20 text-rose-300 text-[10px]">已封</span>
              </div>
            </div>
          </div>
        </div>

        <!-- 子视图 5：异常行为雷达 -->
        <div v-else-if="communitySubTab === 'radar'" class="space-y-3">
          <div v-if="ipClustersData.radar.length === 0" class="rounded-2xl bg-slate-900 border border-emerald-500/25 p-10 text-center text-sm text-emerald-300">
            异常行为雷达暂无高风险账号告警。
          </div>
          <div
            v-for="r in ipClustersData.radar"
            :key="r.user_id"
            class="rounded-2xl bg-slate-900 border border-rose-500/25 p-4 flex flex-wrap items-center justify-between gap-3 text-xs"
          >
            <div class="space-y-1">
              <div class="flex items-center gap-2">
                <span class="font-bold text-white">{{ r.nickname || r.user_id.slice(0, 12) }}</span>
                <span class="px-2 py-0.5 rounded bg-rose-500/20 text-rose-300 font-semibold">{{ r.risk_reason }}</span>
              </div>
              <div class="text-slate-400 font-mono">
                Lv.{{ r.trust_level }} · 有效切片 {{ r.live_segments }} · 累计被踩 {{ r.total_downvotes }} · IP Hash {{ r.last_ip_hash?.slice(0, 12) || '-' }}
              </div>
            </div>
            <div class="flex items-center gap-2">
              <button @click="toggleShadowban(r)" class="px-3 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-amber-300 cursor-pointer">
                {{ r.shadowbanned ? '解除影封' : 'Shadowban' }}
              </button>
              <button @click="nukeContributor(r)" class="px-3 py-1.5 rounded-lg bg-rose-600 hover:bg-rose-500 text-white cursor-pointer">
                一键 Nuke
              </button>
            </div>
          </div>
        </div>

        <!-- 子视图 6：最近用户投票明细（独立全宽表） -->
        <div v-else-if="communitySubTab === 'votes'" class="rounded-2xl bg-slate-900 border border-slate-800 overflow-hidden">
          <div class="px-4 py-3 border-b border-slate-800 flex items-center justify-between">
            <h3 class="text-sm font-bold text-white">最近用户投票明细</h3>
            <span class="text-xs text-slate-400">共 {{ votes.length }} 条</span>
          </div>
          <div v-if="votes.length === 0" class="p-10 text-center text-sm text-slate-400">
            暂无用户投票记录。
          </div>
          <div v-else class="overflow-x-auto">
            <table class="w-full text-left text-xs">
              <thead class="bg-slate-950/80 text-slate-400 border-b border-slate-800">
                <tr>
                  <th class="px-4 py-2.5">切片 UUID</th>
                  <th class="px-4 py-2.5">用户 ID</th>
                  <th class="px-4 py-2.5">脱敏 IP Hash</th>
                  <th class="px-4 py-2.5">时间</th>
                  <th class="px-4 py-2.5 text-right">投票权重</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-slate-800/70">
                <tr v-for="v in votes" :key="v.id" class="hover:bg-slate-800/30">
                  <td class="px-4 py-2.5 font-mono text-slate-200">{{ v.segment_uuid.slice(0, 14) }}</td>
                  <td class="px-4 py-2.5 font-mono text-slate-300">{{ v.user_id.slice(0, 14) }}</td>
                  <td class="px-4 py-2.5 font-mono text-slate-500">{{ v.ip_hash?.slice(0, 14) || '-' }}</td>
                  <td class="px-4 py-2.5 text-slate-400">{{ new Date(v.created_at).toLocaleString() }}</td>
                  <td class="px-4 py-2.5 text-right">
                    <span
                      class="px-2 py-0.5 rounded font-mono font-bold"
                      :class="v.direction > 0 ? 'bg-emerald-500/20 text-emerald-300' : 'bg-rose-500/20 text-rose-300'"
                    >
                      {{ v.direction > 0 ? `+${v.weight}` : `-${v.weight}` }}
                    </span>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>

        <!-- 子视图 7：管理员操作审计日志（独立全宽表） -->
        <div v-else class="rounded-2xl bg-slate-900 border border-slate-800 overflow-hidden">
          <div class="px-4 py-3 border-b border-slate-800 flex items-center justify-between">
            <h3 class="text-sm font-bold text-white">管理员操作审计日志（最近 100 条）</h3>
            <span class="text-xs text-slate-400">共 {{ auditLogs.length }} 条</span>
          </div>
          <div v-if="auditLogs.length === 0" class="p-10 text-center text-sm text-slate-400">
            暂无管理员审计记录。
          </div>
          <div v-else class="overflow-x-auto">
            <table class="w-full text-left text-xs">
              <thead class="bg-slate-950/80 text-slate-400 border-b border-slate-800">
                <tr>
                  <th class="px-4 py-2.5">时间</th>
                  <th class="px-4 py-2.5">动作</th>
                  <th class="px-4 py-2.5">目标</th>
                  <th class="px-4 py-2.5">详情</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-slate-800/70">
                <tr v-for="lg in auditLogs" :key="lg.id" class="hover:bg-slate-800/30">
                  <td class="px-4 py-2.5 text-slate-500 whitespace-nowrap">{{ new Date(lg.created_at).toLocaleString() }}</td>
                  <td class="px-4 py-2.5 font-mono font-semibold text-amber-300 whitespace-nowrap">{{ lg.action }}</td>
                  <td class="px-4 py-2.5 font-mono text-slate-300 whitespace-nowrap">{{ lg.target_type }}:{{ lg.target_id }}</td>
                  <td class="px-4 py-2.5 text-slate-400 break-all max-w-xl">{{ lg.detail || lg.detail_json || '-' }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </div>

      <!-- TAB 6: 游戏库全维管理工作台（体检 / 封面粘贴上传 / 外源检索 / 重复检测 / 批量补全） -->
      <AdminGamesManager
        v-else-if="activeTab === 'games'"
        @toast="showToast"
        @changed="refreshOverviewOnly"
      />

      <!-- TAB 7: 场次与视频精细管理 -->
      <div v-else-if="activeTab === 'sessions'" class="space-y-4">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex flex-wrap items-center gap-2 text-xs">
            <input v-model.number="mergeSourceSessionId" type="number" placeholder="源场次 ID" class="w-28 px-2.5 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-white" />
            <span class="text-slate-500">→</span>
            <input v-model.number="mergeTargetSessionId" type="number" placeholder="目标场次 ID" class="w-28 px-2.5 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-white" />
            <button @click="handleMergeSessions" class="px-3 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-white inline-flex items-center gap-1 cursor-pointer">
              <Merge class="w-3.5 h-3.5" /> 手动合并场次
            </button>
            <button @click="handleAutoMergeSessions" class="px-3 py-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-indigo-300 inline-flex items-center gap-1 cursor-pointer">
              <Sparkles class="w-3.5 h-3.5" /> 一键自动合并断播
            </button>
          </div>
          <input
            v-model="sessionQuery"
            placeholder="搜日期 / #ID / 标题 / 游戏 / UP / BV..."
            class="px-3 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-xs text-white w-72"
          />
        </div>

        <!-- 快捷筛选 + 分页栏 -->
        <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
          <div class="flex flex-wrap items-center gap-1.5">
            <button
              v-for="pill in [
                { id: 'all', label: `全部 (${sessionFilterCounts.all})` },
                { id: 'live_updating', label: `更新中/待官方 (${sessionFilterCounts.liveUpdating})` },
                { id: 'official_only', label: `仅官方·缺第三方 (${sessionFilterCounts.officialOnly})` },
                { id: 'third_party_only', label: `仅第三方·无官方 (${sessionFilterCounts.thirdPartyOnly})` },
                { id: 'dur_diff', label: `多源时长差较大 (${sessionFilterCounts.durDiff})` },
                { id: 'has_offset', label: `已设偏移 (${sessionFilterCounts.hasOffset})` },
              ] as const"
              :key="pill.id"
              @click="sessionFilter = pill.id"
              class="px-2.5 py-1 rounded-lg border transition cursor-pointer"
              :class="
                sessionFilter === pill.id
                  ? 'bg-sky-500/20 border-sky-500/50 text-sky-200 font-semibold'
                  : 'bg-slate-900 border-slate-800 text-slate-400 hover:text-slate-200'
              "
            >
              {{ pill.label }}
            </button>
          </div>

          <div class="flex items-center gap-2 text-slate-400">
            <span>匹配 <strong class="text-slate-200">{{ filteredSessions.length }}</strong> 场</span>
            <button
              @click="sessionPage = Math.max(1, sessionPage - 1)"
              :disabled="sessionPage <= 1"
              class="px-2 py-1 rounded bg-slate-900 border border-slate-800 disabled:opacity-40 hover:bg-slate-800 text-slate-200 cursor-pointer"
            >
              上一页
            </button>
            <span class="font-mono text-slate-300">{{ sessionPage }} / {{ sessionTotalPages }}</span>
            <button
              @click="sessionPage = Math.min(sessionTotalPages, sessionPage + 1)"
              :disabled="sessionPage >= sessionTotalPages"
              class="px-2 py-1 rounded bg-slate-900 border border-slate-800 disabled:opacity-40 hover:bg-slate-800 text-slate-200 cursor-pointer"
            >
              下一页
            </button>
          </div>
        </div>

        <div class="space-y-3">
          <div
            v-for="ss in pagedSessions"
            :key="ss.id"
            class="rounded-2xl bg-slate-900 border p-4 space-y-2.5"
            :class="sessionHasUnalignedDiff(ss) ? 'border-amber-500/40' : 'border-slate-800'"
          >
            <div class="flex flex-wrap items-center justify-between gap-2 text-xs">
              <div class="flex flex-wrap items-center gap-2 min-w-0">
                <span class="px-2 py-0.5 rounded bg-indigo-500/20 text-indigo-300 font-mono font-bold">#{{ ss.id }}</span>
                <span class="font-mono text-sky-300">{{ ss.stream_date }}</span>
                <span
                  v-if="ss.completeness_status"
                  class="px-1.5 py-0.5 rounded border text-[10px] font-semibold"
                  :class="formatCompletenessBadge(ss.completeness_status).cls"
                  :title="ss.completeness_detail || ''"
                >
                  {{ formatCompletenessBadge(ss.completeness_status).text }}
                </span>
                <span class="text-slate-200 font-medium truncate max-w-lg">{{ ss.title }}</span>
                <span
                  v-if="sessionHasUnalignedDiff(ss)"
                  class="px-1.5 py-0.5 rounded bg-amber-500/20 border border-amber-500/40 text-amber-200 text-[10px] font-medium"
                  title="本场多源总时长差异超过 10 分钟且 offset 均为 0，建议检查是否存在晚开播/断播缺失"
                >
                  时长差 {{ formatTimestamp(sessionDurationDiffSec(ss)) }} · 建议检查对齐
                </span>
                <span
                  v-else-if="sessionIsOfficial9hCap(ss) && sessionDurationDiffSec(ss) > 600"
                  class="px-1.5 py-0.5 rounded bg-slate-800 text-slate-400 text-[10px]"
                >
                  官方满9h截断
                </span>
              </div>
              <div class="flex flex-wrap items-center gap-1.5 shrink-0">
                <span class="text-slate-400 mr-1">
                  人工 {{ ss.segment_count || 0 }} · AI {{ ss.ai_draft_count || 0 }} · {{ ss.videos?.length || 0 }} 源
                </span>
                <button
                  @click="mergeSourceSessionId = ss.id"
                  class="px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 text-[11px] text-slate-300 cursor-pointer"
                  title="填入上方「源场次 ID」以便合并"
                >
                  设源
                </button>
                <button
                  @click="mergeTargetSessionId = ss.id"
                  class="px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 text-[11px] text-slate-300 cursor-pointer"
                  title="填入上方「目标场次 ID」以便合并"
                >
                  设目标
                </button>
                <button
                  @click="enqueueSessionAI(ss.id)"
                  :disabled="enqueuingSessionId === ss.id"
                  class="px-2 py-1 rounded bg-violet-500/20 hover:bg-violet-500/35 border border-violet-500/35 text-[11px] text-violet-200 disabled:opacity-50 inline-flex items-center gap-1 cursor-pointer"
                  title="将本场加入后台 AI 视觉识别任务队列"
                >
                  <Loader2 v-if="enqueuingSessionId === ss.id" class="w-3 h-3 animate-spin" />
                  <Bot v-else class="w-3 h-3" />
                  AI 队列
                </button>
                <button
                  @click="refreshSessionParts(ss.id)"
                  :disabled="refreshingSessionId === ss.id"
                  class="px-2 py-1 rounded bg-sky-500/15 hover:bg-sky-500/30 border border-sky-500/30 text-[11px] text-sky-200 disabled:opacity-50 inline-flex items-center gap-1 cursor-pointer"
                  title="向 B站重新拉取本场所有源的最新分P与时长（不预热雪碧图）"
                >
                  <RefreshCw class="w-3 h-3" :class="refreshingSessionId === ss.id ? 'animate-spin' : ''" /> 刷新分P
                </button>
                <button
                  @click="openSessionEdit(ss)"
                  class="px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 text-[11px] text-sky-300 inline-flex items-center gap-1 cursor-pointer"
                >
                  <Edit3 class="w-3 h-3" /> 编辑场次
                </button>
                <button
                  @click="openBindVideoModal(ss)"
                  class="px-2 py-1 rounded bg-emerald-600/20 hover:bg-emerald-600/35 border border-emerald-500/30 text-[11px] text-emerald-200 inline-flex items-center gap-1 cursor-pointer"
                >
                  <Plus class="w-3 h-3" /> 绑定 BV
                </button>
                <button
                  v-if="(ss.videos?.length || 0) >= 2 && ss.has_official"
                  @click="recomputeSessionOffsets(ss.id)"
                  class="px-2 py-1 rounded bg-indigo-500/20 hover:bg-indigo-500/35 text-[11px] text-indigo-200 inline-flex items-center gap-1 cursor-pointer"
                  title="按第三方分P挂钟自动重算本场官方视频偏移"
                >
                  <Sparkles class="w-3 h-3" /> 重算偏移
                </button>
              </div>
            </div>

            <!-- 本场游戏标签胶囊 -->
            <div v-if="ss.games && ss.games.length > 0" class="flex flex-wrap gap-1.5">
              <span
                v-for="g in ss.games.slice(0, 8)"
                :key="g.id"
                class="px-2 py-0.5 rounded-md text-[10px] bg-slate-950/90 border border-slate-800 text-slate-300 inline-flex items-center gap-1"
              >
                <span class="w-1.5 h-1.5 rounded-full shrink-0" :style="{ backgroundColor: g.color || '#3b82f6' }" />
                <span>{{ g.name }}</span>
              </span>
            </div>

            <div v-if="ss.videos?.length" class="divide-y divide-slate-800/70 rounded-xl bg-slate-950/70 border border-slate-800/80">
              <div
                v-for="v in ss.videos"
                :key="v.bvid"
                class="px-3 py-2 flex flex-wrap items-center justify-between gap-2 text-xs"
              >
                <div class="flex flex-wrap items-center gap-2 min-w-0">
                  <img v-if="v.cover" :src="proxiedBiliImage(v.cover)" class="w-12 h-7 object-cover rounded shrink-0" loading="lazy" />
                  <span
                    class="px-1.5 py-0.5 rounded text-[10px] font-semibold shrink-0"
                    :class="v.source_type === 'official' ? 'bg-emerald-500/20 text-emerald-300' : 'bg-amber-500/20 text-amber-300'"
                  >
                    {{ v.source_type === 'official' ? '官方' : '第三方' }}
                  </span>
                  <span class="text-slate-200 font-medium shrink-0">{{ v.owner_name || '-' }}</span>
                  <span
                    class="px-1.5 py-0.5 rounded text-[10px] shrink-0"
                    :class="
                      v.variant === 'official'
                        ? 'bg-emerald-950/80 text-emerald-300 border border-emerald-500/30'
                        : v.variant === 'clean'
                          ? 'bg-sky-950/80 text-sky-300 border border-sky-500/30'
                          : 'bg-amber-950/80 text-amber-300 border border-amber-500/30'
                    "
                  >
                    {{ formatVariantLabel(v) }}
                  </span>
                  <span class="font-mono text-[11px] text-slate-300 shrink-0">
                    {{ formatTimestamp(v.duration || 0) }} · {{ v.parts_count || v.parts?.length || 1 }}P
                  </span>
                  <span
                    v-if="v.sync_status === 'updating'"
                    class="px-1.5 py-0.5 rounded bg-sky-500/20 border border-sky-500/40 text-sky-200 text-[10px] font-medium shrink-0"
                    title="正在定时追更分P增长"
                  >
                    追更中
                  </span>
                  <span
                    v-else-if="v.sync_status === 'locked'"
                    class="px-1.5 py-0.5 rounded bg-purple-500/20 border border-purple-500/40 text-purple-200 text-[10px] font-medium shrink-0"
                    title="已人工锁定，跳过自动刷新"
                  >
                    已锁定
                  </span>
                  <a :href="`/workbench/${v.bvid}`" target="_blank" class="font-mono text-sky-400 hover:underline shrink-0">{{ v.bvid }}</a>
                  <span class="text-slate-400 truncate max-w-sm">{{ v.title }}</span>
                </div>
                <div class="flex items-center gap-1.5 shrink-0">
                  <button
                    @click="refreshSingleVideo(v.bvid)"
                    :disabled="refreshingVideoBVID === v.bvid"
                    class="px-2 py-1 rounded bg-slate-800 hover:bg-slate-700 text-[11px] text-sky-300 disabled:opacity-50 inline-flex items-center gap-1 cursor-pointer"
                    title="单独复查此 BV 的最新分P数与总时长"
                  >
                    <RefreshCw class="w-3 h-3" :class="refreshingVideoBVID === v.bvid ? 'animate-spin' : ''" />
                  </button>
                  <button
                    @click="openVideoEdit(v)"
                    class="px-2 py-1 rounded font-mono text-[11px] inline-flex items-center gap-1 cursor-pointer"
                    :class="
                      Math.abs(v.offset_sec || 0) > 1
                        ? 'bg-sky-500/20 hover:bg-sky-500/30 text-sky-200 border border-sky-500/40'
                        : 'bg-slate-800 hover:bg-slate-700 text-slate-200'
                    "
                    title="编辑偏移秒数、版本（纯净/弹幕）、来源类型或换绑目标场次"
                  >
                    <Edit3 class="w-3 h-3" />
                    <span>offset: {{ v.offset_sec || 0 }}s</span>
                  </button>
                  <button
                    v-if="(ss.videos?.length || 0) > 1"
                    @click="splitVideoOut(v.bvid)"
                    class="px-2 py-1 rounded bg-indigo-500/20 hover:bg-indigo-500/35 text-[11px] text-indigo-200 inline-flex items-center gap-1 cursor-pointer"
                    title="拆分为独立场次"
                  >
                    <Scissors class="w-3 h-3" /> 拆分
                  </button>
                  <button
                    @click="deleteWrongVideo(v.bvid)"
                    class="px-2 py-1 rounded bg-rose-500/15 hover:bg-rose-500/30 text-[11px] text-rose-300 cursor-pointer"
                    title="删除误收录视频"
                  >
                    删源
                  </button>
                </div>
              </div>
            </div>
          </div>
        </div>

        <!-- 底部分页 -->
        <div v-if="sessionTotalPages > 1" class="flex items-center justify-center gap-3 pt-2 text-xs text-slate-400">
          <button
            @click="sessionPage = Math.max(1, sessionPage - 1)"
            :disabled="sessionPage <= 1"
            class="px-3 py-1.5 rounded-lg bg-slate-900 border border-slate-800 disabled:opacity-40 hover:bg-slate-800 text-slate-200 cursor-pointer"
          >
            上一页
          </button>
          <span class="font-mono text-slate-300">第 {{ sessionPage }} / {{ sessionTotalPages }} 页（共 {{ filteredSessions.length }} 场）</span>
          <button
            @click="sessionPage = Math.min(sessionTotalPages, sessionPage + 1)"
            :disabled="sessionPage >= sessionTotalPages"
            class="px-3 py-1.5 rounded-lg bg-slate-900 border border-slate-800 disabled:opacity-40 hover:bg-slate-800 text-slate-200 cursor-pointer"
          >
            下一页
          </button>
        </div>
      </div>
    </template>

    <!-- 切片编辑弹窗 -->
    <div v-if="editingSeg" class="fixed inset-0 z-50 bg-black/75 flex items-center justify-center p-4" @click.self="editingSeg = null">
      <div class="w-full max-w-md rounded-2xl bg-slate-900 border border-slate-700 p-5 space-y-4">
        <div class="flex items-center justify-between">
          <h3 class="text-sm font-bold text-white">编辑切片 #{{ editingSeg.uuid.slice(0, 8) }}</h3>
          <button @click="editingSeg = null" class="text-slate-400 hover:text-white cursor-pointer"><X class="w-4 h-4" /></button>
        </div>
        <div class="grid grid-cols-2 gap-3 text-xs">
          <label class="space-y-1">
            <span class="text-slate-400">开始秒数 (T_stream)</span>
            <input v-model.number="segEditForm.start_time" type="number" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">结束秒数 (T_stream)</span>
            <input v-model.number="segEditForm.end_time" type="number" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">游戏 ID</span>
            <input v-model.number="segEditForm.game_id" type="number" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">子标签</span>
            <input v-model="segEditForm.sub_tag" type="text" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
          <label class="col-span-2 space-y-1">
            <span class="text-slate-400">备注</span>
            <input v-model="segEditForm.note" type="text" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
        </div>
        <div class="flex justify-end gap-2">
          <button @click="editingSeg = null" class="px-3 py-1.5 rounded-lg bg-slate-800 text-xs text-slate-300 cursor-pointer">取消</button>
          <button @click="saveSegmentEdit" class="px-4 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-xs font-semibold text-white cursor-pointer">保存</button>
        </div>
      </div>
    </div>

    <!-- 场次编辑弹窗 -->
    <div v-if="editingSession" class="fixed inset-0 z-50 bg-black/75 flex items-center justify-center p-4" @click.self="editingSession = null">
      <div class="w-full max-w-md rounded-2xl bg-slate-900 border border-slate-700 p-5 space-y-4">
        <div class="flex items-center justify-between">
          <h3 class="text-sm font-bold text-white">编辑场次 #{{ editingSession.id }}</h3>
          <button @click="editingSession = null" class="text-slate-400 hover:text-white cursor-pointer"><X class="w-4 h-4" /></button>
        </div>
        <div class="space-y-3 text-xs">
          <label class="block space-y-1">
            <span class="text-slate-400">直播日期（YYYY-MM-DD，将同步更新本场所有视频日期）</span>
            <input v-model="sessionEditForm.stream_date" placeholder="2026-12-20" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white font-mono" />
          </label>
          <label class="block space-y-1">
            <span class="text-slate-400">场次主标题</span>
            <input v-model="sessionEditForm.title" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
          <label class="block space-y-1">
            <span class="text-slate-400">场次完整度状态覆写（用于人工干预自动判定）</span>
            <select v-model="sessionEditForm.completeness_override" class="w-full px-2.5 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white">
              <option value="">自动判定（遵循后台宽限期与静默封口策略）</option>
              <option value="complete">人工标为：多源齐全 (complete)</option>
              <option value="missing_official">人工标为：确认无官方回放 (missing_official)</option>
              <option value="force_updating">人工标为：强制连载追踪中 (force_updating)</option>
            </select>
          </label>
          <label class="block space-y-1">
            <span class="text-slate-400">状态备注（可选，展示在鼠标悬浮提示中）</span>
            <input v-model="sessionEditForm.completeness_note" placeholder="例如：当场官方未开录，仅第三方纯净/弹幕双流留档" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
        </div>
        <div class="flex justify-end gap-2">
          <button @click="editingSession = null" class="px-3 py-1.5 rounded-lg bg-slate-800 text-xs text-slate-300 cursor-pointer">取消</button>
          <button @click="saveSessionEdit" class="px-4 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-xs font-semibold text-white cursor-pointer">保存修改</button>
        </div>
      </div>
    </div>

    <!-- 绑定/补录 BV 到指定场次弹窗 -->
    <div v-if="bindingSession" class="fixed inset-0 z-50 bg-black/75 flex items-center justify-center p-4" @click.self="bindingSession = null">
      <div class="w-full max-w-md rounded-2xl bg-slate-900 border border-slate-700 p-5 space-y-4">
        <div class="flex items-center justify-between">
          <h3 class="text-sm font-bold text-white inline-flex items-center gap-1.5">
            <Link2 class="w-4 h-4 text-emerald-400" />
            <span>绑定 BV 到场次 #{{ bindingSession.id }} ({{ bindingSession.stream_date }})</span>
          </h3>
          <button @click="bindingSession = null" class="text-slate-400 hover:text-white cursor-pointer"><X class="w-4 h-4" /></button>
        </div>
        <p class="text-[11px] text-slate-400 leading-relaxed">
          粘贴任意 BV 号或 B站链接：若该 BV 已在库中，将直接改绑到本场；若尚未入库，本机后台会直接拉取该 BV 信息并绑定到本场。
        </p>
        <div class="grid grid-cols-2 gap-3 text-xs">
          <label class="col-span-2 space-y-1">
            <span class="text-slate-400">BV 号或视频链接</span>
            <input v-model="bindVideoForm.input" placeholder="BV1xxxxxxxxxx 或 https://www.bilibili.com/video/BV..." class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white font-mono" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">来源类型（可选覆盖）</span>
            <select v-model="bindVideoForm.source_type" class="w-full px-2.5 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white">
              <option value="">自动识别</option>
              <option value="official">official（官方回放）</option>
              <option value="third_party">third_party（第三方录播）</option>
            </select>
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">版本形态（可选覆盖）</span>
            <select v-model="bindVideoForm.variant" class="w-full px-2.5 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white">
              <option value="">自动识别</option>
              <option value="official">官方原流</option>
              <option value="clean">纯净流</option>
              <option value="danmaku">弹幕版</option>
            </select>
          </label>
          <label class="col-span-2 space-y-1">
            <span class="text-slate-400">初始偏移 offset_sec（秒，留空保持自动/原值）</span>
            <input v-model="bindVideoForm.offset_sec" type="number" placeholder="0" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white font-mono" />
          </label>
        </div>
        <div class="flex justify-end gap-2">
          <button @click="bindingSession = null" class="px-3 py-1.5 rounded-lg bg-slate-800 text-xs text-slate-300 cursor-pointer">取消</button>
          <button @click="submitBindVideo" :disabled="bindVideoSaving" class="px-4 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-xs font-semibold text-white cursor-pointer">
            {{ bindVideoSaving ? '绑定中...' : '确认绑定' }}
          </button>
        </div>
      </div>
    </div>

    <!-- 视频精细编辑弹窗（偏移 / 来源 / 版本 / 换绑目标场次 / 标题） -->
    <div v-if="editingVideo" class="fixed inset-0 z-50 bg-black/75 flex items-center justify-center p-4" @click.self="editingVideo = null">
      <div class="w-full max-w-md rounded-2xl bg-slate-900 border border-slate-700 p-5 space-y-4">
        <div class="flex items-center justify-between">
          <h3 class="text-sm font-bold text-white">编辑视频 {{ editingVideo.bvid }}</h3>
          <button @click="editingVideo = null" class="text-slate-400 hover:text-white cursor-pointer"><X class="w-4 h-4" /></button>
        </div>
        <div class="grid grid-cols-2 gap-3 text-xs">
          <label class="space-y-1">
            <span class="text-slate-400">时间偏移 offset_sec（秒）</span>
            <input v-model.number="videoEditForm.offset_sec" type="number" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white font-mono" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">归属场次 ID（改数字即换绑）</span>
            <input v-model.number="videoEditForm.session_id" type="number" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white font-mono" />
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">来源类型</span>
            <select v-model="videoEditForm.source_type" class="w-full px-2.5 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white">
              <option value="official">official（官方回放）</option>
              <option value="third_party">third_party（第三方录播）</option>
            </select>
          </label>
          <label class="space-y-1">
            <span class="text-slate-400">版本形态</span>
            <select v-model="videoEditForm.variant" class="w-full px-2.5 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white">
              <option value="official">官方原流</option>
              <option value="clean">纯净流</option>
              <option value="danmaku">弹幕版</option>
            </select>
          </label>
          <label class="col-span-2 space-y-1">
            <span class="text-slate-400">分P连载同步状态（sync_status）</span>
            <select v-model="videoEditForm.sync_status" class="w-full px-2.5 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white">
              <option value="updating">updating（连载追更中 · 定时复查分P增长）</option>
              <option value="settled">settled（已封口稳态 · 停止自动轮询）</option>
              <option value="locked">locked（人工锁定 · 跳过自动复查与状态改写）</option>
            </select>
          </label>
          <label class="col-span-2 space-y-1">
            <span class="text-slate-400">视频标题</span>
            <input v-model="videoEditForm.title" class="w-full px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white" />
          </label>
        </div>
        <div class="flex justify-end gap-2">
          <button @click="editingVideo = null" class="px-3 py-1.5 rounded-lg bg-slate-800 text-xs text-slate-300 cursor-pointer">取消</button>
          <button @click="saveVideoEdit" class="px-4 py-1.5 rounded-lg bg-sky-600 hover:bg-sky-500 text-xs font-semibold text-white cursor-pointer">保存修改</button>
        </div>
      </div>
    </div>
  </div>
</template>
