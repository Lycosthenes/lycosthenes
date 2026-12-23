<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { USERSCRIPT_INSTALL_URL } from '../config/links'
import {
  Gamepad2,
  Film,
  KeyRound,
  ShieldCheck,
  ShieldAlert,
  QrCode,
  Cookie,
  LogOut,
  RefreshCw,
  CheckCircle2,
  AlertCircle,
  Loader2,
  X,
  Cloud,
  Copy,
  Check,
  PlugZap,
  Download,
  Lock,
  HelpCircle,
  MessageSquareText,
} from 'lucide-vue-next'
import {
  api,
  getAdminToken,
  getNickname,
  getOrCreatePrivateUserID,
  getTrustLabel,
  getVoteWeight,
  notifyIdentityChanged,
  setAdminToken,
  setNickname,
  setPrivateUserID,
  type BiliAuthStatus,
  type BiliQRCodeSession,
  type IdentityProfile,
  type SiteInfo,
} from '../api/client'
import { getBiliBridge, isBiliBridgeAvailable, syncIdentityToUserscript } from '../lib/biliBridge'
import { isMobileDevice } from '../utils/biliLink'

const SITE_INFO_CACHE_KEY = 'biliup_site_info_cache_v1'
function loadCachedSiteInfo(): SiteInfo | null {
  try {
    const raw = localStorage.getItem(SITE_INFO_CACHE_KEY)
    if (!raw) return null
    const parsed = JSON.parse(raw) as SiteInfo
    if (parsed && typeof parsed.target_up_name === 'string') return parsed
  } catch {
    // ignore storage errors
  }
  return null
}
function saveCachedSiteInfo(info: SiteInfo) {
  try {
    localStorage.setItem(SITE_INFO_CACHE_KEY, JSON.stringify(info))
  } catch {
    // ignore storage quota errors
  }
}

const router = useRouter()
const isMobile = isMobileDevice()
const site = ref<SiteInfo | null>(loadCachedSiteInfo())
const dismissedAnnouncement = ref('')

function syncDocumentTitle(info: SiteInfo | null) {
  if (typeof document === 'undefined') return
  const title = (info?.site_title || info?.target_up_name || '').trim()
  if (title) {
    document.title = title
  }
}
syncDocumentTitle(site.value)
const identity = ref<IdentityProfile | null>(null)
const bridgeConnected = ref(false)
const bridgeVersion = ref('')

// 身份弹窗状态
const showIdentityModal = ref(false)
const identityTab = ref<'local' | 'roam' | 'admin'>('local')
const privateIdInput = ref('')
const nicknameInput = ref('')
const adminTokenInput = ref('')
const savedTip = ref(false)
const copiedKey = ref(false)
const bridgeSyncedTip = ref('')

// 云端漫游表单（绑定 / 恢复）
const roamMode = ref<'bind' | 'recover'>('bind')
const roamHandle = ref('')
const roamPassphrase = ref('')
const roamLoading = ref(false)
const roamError = ref('')
const roamSuccess = ref('')

// 管理员验证反馈
const adminVerifying = ref(false)
const adminMsg = ref('')
const adminErr = ref('')

// B站登录 / Cookie 状态（仅管理员且非纯数据模式下展示）
const biliAuth = ref<BiliAuthStatus | null>(null)
const showBiliModal = ref(false)
const biliTab = ref<'qr' | 'cookie'>('qr')
const qrSession = ref<BiliQRCodeSession | null>(null)
const qrLoading = ref(false)
const qrStatusText = ref('')
const qrStatusState = ref<'idle' | 'waiting' | 'scanned' | 'confirmed' | 'expired' | 'error'>('idle')
const cookieInput = ref('')
const savingCookie = ref(false)
const biliError = ref('')
const biliSuccess = ref('')
let qrPollTimer: number | undefined

function refreshBridgeStatus() {
  const b = getBiliBridge()
  bridgeConnected.value = Boolean(b?.biliGetJson)
  bridgeVersion.value = b?.version || ''
}

async function fetchIdentity() {
  try {
    identity.value = await api.getIdentityMe()
    if (identity.value.nickname && !getNickname()) {
      setNickname(identity.value.nickname)
    }
  } catch {
    // ignore offline startup
  }
}

async function fetchBiliStatus() {
  try {
    biliAuth.value = await api.getBiliAuthStatus()
  } catch {
    // ignore offline startup
  }
}

function handleBridgeEvent() {
  refreshBridgeStatus()
}

function handleIdentityChangedEvent() {
  fetchIdentity().then(() => {
    if (identity.value?.is_admin && !site.value?.pure_data_mode) {
      fetchBiliStatus()
    }
  })
}

function handleSiteInfoRefresh() {
  api
    .getSiteInfo()
    .then((res) => {
      site.value = res
      saveCachedSiteInfo(res)
      syncDocumentTitle(res)
    })
    .catch(() => {})
}

onMounted(async () => {
  getOrCreatePrivateUserID()
  refreshBridgeStatus()
  window.addEventListener('biliup:bridge-ready', handleBridgeEvent)
  window.addEventListener('biliup:identity-changed', handleIdentityChangedEvent)
  window.addEventListener('biliup-unconfirmed-updated', handleSiteInfoRefresh)
  window.addEventListener('biliup:site-info-updated', handleSiteInfoRefresh)
  await Promise.all([
    api
      .getSiteInfo()
      .then((res) => {
        site.value = res
        saveCachedSiteInfo(res)
        syncDocumentTitle(res)
      })
      .catch(() => {}),
    fetchIdentity(),
  ])
  // 仅管理员在非纯数据模式下查询后端 B站登录态，避免公网访客触发服务端请求 B站接口
  if (identity.value?.is_admin && !site.value?.pure_data_mode) {
    fetchBiliStatus()
  }
  // 二次延迟检测油猴脚本（部分浏览器扩展在 DOMContentLoaded 后注入）
  window.setTimeout(refreshBridgeStatus, 800)
})

onUnmounted(() => {
  stopQRPolling()
  window.removeEventListener('biliup:bridge-ready', handleBridgeEvent)
  window.removeEventListener('biliup:identity-changed', handleIdentityChangedEvent)
  window.removeEventListener('biliup-unconfirmed-updated', handleSiteInfoRefresh)
  window.removeEventListener('biliup:site-info-updated', handleSiteInfoRefresh)
})

function openModal(initialTab: 'local' | 'roam' | 'admin' = 'local') {
  privateIdInput.value = getOrCreatePrivateUserID()
  nicknameInput.value = getNickname() || identity.value?.nickname || ''
  adminTokenInput.value = getAdminToken()
  identityTab.value = initialTab
  savedTip.value = false
  bridgeSyncedTip.value = ''
  roamError.value = ''
  roamSuccess.value = ''
  adminMsg.value = ''
  adminErr.value = ''
  showIdentityModal.value = true
  fetchIdentity()
}

async function copyPrivateId() {
  try {
    await navigator.clipboard.writeText(privateIdInput.value)
    copiedKey.value = true
    window.setTimeout(() => (copiedKey.value = false), 1500)
  } catch {
    // fallback ignore
  }
}

async function saveLocalIdentity() {
  setPrivateUserID(privateIdInput.value)
  setNickname(nicknameInput.value)
  notifyIdentityChanged()
  savedTip.value = true
  await fetchIdentity()
  if (isBiliBridgeAvailable()) {
    const ok = await syncIdentityToUserscript(getOrCreatePrivateUserID())
    if (ok) bridgeSyncedTip.value = '已自动同步至油猴脚本'
  }
  window.setTimeout(() => {
    savedTip.value = false
  }, 1500)
}

async function handleSyncToBridge() {
  bridgeSyncedTip.value = ''
  const ok = await syncIdentityToUserscript(getOrCreatePrivateUserID())
  bridgeSyncedTip.value = ok ? '✓ 已将当前密钥与站点地址同步到油猴脚本' : '未检测到已安装的油猴脚本'
}

async function submitRoam() {
  roamError.value = ''
  roamSuccess.value = ''
  if (!roamHandle.value.trim() || roamPassphrase.value.length < 6) {
    roamError.value = '请填写邮箱/账号标识，并设置至少 6 位漫游口令'
    return
  }
  roamLoading.value = true
  try {
    if (roamMode.value === 'bind') {
      const res = await api.bindIdentityVault({
        account_handle: roamHandle.value.trim(),
        passphrase: roamPassphrase.value,
        nickname: nicknameInput.value.trim() || getNickname(),
      })
      await fetchIdentity()
      roamSuccess.value =
        res.message ||
        `云端漫游绑定成功！已保存端到端加密保险箱（${res.account_masked || '已绑定'}），当前等级：${getTrustLabel(res.trust_level)}`
      roamPassphrase.value = ''
      notifyIdentityChanged()
    } else {
      const res = await api.recoverIdentityVault({
        account_handle: roamHandle.value.trim(),
        passphrase: roamPassphrase.value,
      })
      setPrivateUserID(res.private_user_id)
      privateIdInput.value = res.private_user_id
      if (res.nickname) {
        setNickname(res.nickname)
        nicknameInput.value = res.nickname
      }
      await fetchIdentity()
      notifyIdentityChanged()
      if (isBiliBridgeAvailable()) {
        await syncIdentityToUserscript(res.private_user_id)
      }
      roamSuccess.value =
        res.message ||
        `身份恢复成功！当前设备已无缝接管原贡献者身份（${getTrustLabel(res.trust_level)}）。`
      roamPassphrase.value = ''
    }
  } catch (e: any) {
    roamError.value = e.message || '操作失败，请检查标识与口令'
  } finally {
    roamLoading.value = false
  }
}

async function verifyAndSaveAdminToken() {
  adminMsg.value = ''
  adminErr.value = ''
  adminVerifying.value = true
  setAdminToken(adminTokenInput.value)
  try {
    const profile = await api.getIdentityMe()
    identity.value = profile
    if (adminTokenInput.value.trim() === '') {
      adminMsg.value = '已退出管理员模式，恢复为普通贡献者视图。'
    } else if (profile.is_admin) {
      adminMsg.value = '✓ 管理员身份校验通过！顶部导航已解锁「后台管理」入口。'
    } else {
      adminErr.value = '管理员密钥无效，请核对后端启动日志中的 ADMIN_TOKEN。'
    }
  } catch (e: any) {
    adminErr.value = e.message || '验证失败'
  } finally {
    adminVerifying.value = false
  }
}

function goAdminPage() {
  showIdentityModal.value = false
  router.push('/admin')
}

function trustBadgeClass(profile: IdentityProfile | null) {
  if (!profile) return 'bg-slate-800 text-slate-300 border-slate-700'
  if (profile.is_admin || profile.trust_level >= 3) return 'bg-amber-500/20 text-amber-300 border-amber-500/40'
  if (profile.trust_level === 2) return 'bg-emerald-500/20 text-emerald-300 border-emerald-500/40'
  if (profile.trust_level === 1) return 'bg-sky-500/20 text-sky-300 border-sky-500/40'
  return 'bg-slate-800 text-slate-300 border-slate-700'
}

// --- B站扫码 / Cookie（仅管理员维护用） ---
function stopQRPolling() {
  clearTimeout(qrPollTimer)
  qrPollTimer = undefined
}

async function openBiliModal() {
  biliError.value = ''
  biliSuccess.value = ''
  cookieInput.value = ''
  showBiliModal.value = true
  await fetchBiliStatus()
  if (!biliAuth.value?.is_login && biliTab.value === 'qr') {
    await startQRCodeFlow()
  }
}

function closeBiliModal() {
  stopQRPolling()
  showBiliModal.value = false
}

async function switchBiliTab(tab: 'qr' | 'cookie') {
  biliTab.value = tab
  biliError.value = ''
  biliSuccess.value = ''
  if (tab === 'qr') {
    if (!qrSession.value || qrStatusState.value === 'expired' || qrStatusState.value === 'error') {
      await startQRCodeFlow()
    }
  } else {
    stopQRPolling()
  }
}

async function startQRCodeFlow() {
  stopQRPolling()
  qrLoading.value = true
  biliError.value = ''
  biliSuccess.value = ''
  qrStatusState.value = 'idle'
  qrStatusText.value = '正在向 B站申请登录二维码...'
  try {
    qrSession.value = await api.generateBiliQRCode()
    qrStatusState.value = 'waiting'
    qrStatusText.value = '请打开手机哔哩哔哩 App 扫一扫'
    scheduleQRPoll()
  } catch (e: any) {
    qrStatusState.value = 'error'
    biliError.value = e.message || '获取二维码失败'
  } finally {
    qrLoading.value = false
  }
}

function scheduleQRPoll() {
  stopQRPolling()
  qrPollTimer = window.setTimeout(pollQRCodeOnce, 2000)
}

async function pollQRCodeOnce() {
  if (!showBiliModal.value || !qrSession.value) return
  try {
    const res = await api.pollBiliQRCode(qrSession.value.qrcode_key)
    qrStatusText.value = res.message
    if (res.status === 'confirmed') {
      qrStatusState.value = 'confirmed'
      stopQRPolling()
      if (res.user) {
        biliAuth.value = res.user
      } else {
        await fetchBiliStatus()
      }
      biliSuccess.value = `登录成功！当前 B站账号：${biliAuth.value?.uname || '已认证'}`
      return
    }
    if (res.status === 'expired') {
      qrStatusState.value = 'expired'
      stopQRPolling()
      return
    }
    qrStatusState.value = res.status === 'scanned' ? 'scanned' : 'waiting'
    scheduleQRPoll()
  } catch (e: any) {
    qrStatusState.value = 'error'
    biliError.value = e.message || '轮询扫码状态失败'
    stopQRPolling()
  }
}

async function submitPastedCookie() {
  if (!cookieInput.value.trim()) return
  savingCookie.value = true
  biliError.value = ''
  biliSuccess.value = ''
  try {
    const res = await api.setBiliCookie(cookieInput.value.trim())
    biliAuth.value = res.user
    cookieInput.value = ''
    biliSuccess.value = `验证通过并已保存在本机后端！当前账号：${res.user.uname}`
  } catch (e: any) {
    biliError.value = e.message || 'Cookie 校验失败'
  } finally {
    savingCookie.value = false
  }
}

async function handleBiliLogout() {
  biliError.value = ''
  biliSuccess.value = ''
  stopQRPolling()
  try {
    await api.logoutBili()
    biliAuth.value = { is_login: false, has_cookie: false, has_sessdata: false }
    qrSession.value = null
    biliSuccess.value = '已退出并清除本地保存的 B站 Cookie'
  } catch (e: any) {
    biliError.value = e.message || '退出失败'
  }
}
</script>

<template>
  <header class="shrink-0 sticky top-0 z-30 border-b border-slate-800/80 bg-slate-950/90 backdrop-blur-md">
    <!-- 站点级应急维护条 / 顶部公告横幅（由本机管理后台实时开关） -->
    <div
      v-if="site?.readonly_mode"
      class="bg-rose-500/15 border-b border-rose-500/35 text-rose-200 text-xs px-4 py-1.5 text-center"
    >
      <span class="font-semibold">🔒 站点维护只读模式：</span>当前暂不接收新打标/认领/留言提交，浏览和跳转功能不受影响。
    </div>
    <div
      v-if="site?.announcement && dismissedAnnouncement !== site.announcement"
      class="border-b text-xs px-4 py-1.5"
      :class="
        site.announcement_level === 'warning'
          ? 'bg-amber-500/15 border-amber-500/35 text-amber-200'
          : site.announcement_level === 'success'
            ? 'bg-emerald-500/15 border-emerald-500/35 text-emerald-200'
            : 'bg-sky-500/15 border-sky-500/35 text-sky-200'
      "
    >
      <div class="max-w-7xl mx-auto flex items-center justify-between gap-3">
        <span class="truncate sm:whitespace-normal">📢 {{ site.announcement }}</span>
        <button
          @click="dismissedAnnouncement = site.announcement || ''"
          class="shrink-0 opacity-75 hover:opacity-100 cursor-pointer"
          title="本次会话隐藏公告"
        >
          <X class="w-3.5 h-3.5" />
        </button>
      </div>
    </div>
    <div class="max-w-7xl mx-auto px-4 h-16 flex items-center justify-between gap-3">
      <div class="flex items-center gap-5 min-w-0">
        <RouterLink to="/" class="flex items-center gap-2.5 group shrink-0">
          <img
            src="/logo.png"
            :alt="site?.site_title || site?.target_up_name || '网站 Logo'"
            class="w-10 h-10 object-contain drop-shadow-[0_2px_6px_rgba(0,0,0,0.45)] transition-transform duration-200 group-hover:scale-105"
          />
          <span class="font-bold text-slate-100 tracking-tight leading-none">
            {{ site?.site_title || site?.target_up_name || 'BiliUPVideoClip' }}
          </span>
        </RouterLink>

        <nav class="hidden sm:flex items-center gap-1 bg-slate-900/90 p-1 rounded-lg border border-slate-800">
          <RouterLink
            to="/"
            class="px-3 py-1.5 rounded-md text-sm font-medium transition flex items-center gap-1.5"
            active-class="bg-sky-500/15 text-sky-400"
          >
            <Gamepad2 class="w-4 h-4" />
            游戏陈列馆
          </RouterLink>
          <RouterLink
            to="/videos"
            class="px-3 py-1.5 rounded-md text-sm font-medium transition flex items-center gap-1.5"
            active-class="bg-sky-500/15 text-sky-400"
          >
            <Film class="w-4 h-4" />
            直播回放
          </RouterLink>
          <RouterLink
            v-if="!isMobile"
            to="/identify"
            class="hidden md:flex px-3 py-1.5 rounded-md text-sm font-medium transition items-center gap-1.5"
            active-class="bg-violet-500/20 text-violet-300"
          >
            <HelpCircle class="w-4 h-4 text-violet-400" />
            <span>帮认游戏</span>
            <span
              v-if="site?.stats?.unconfirmed_count"
              class="px-1.5 py-0.5 rounded-full text-[10px] font-bold bg-violet-500/25 text-violet-200 border border-violet-400/35 leading-none"
            >
              {{ site.stats.unconfirmed_count }}
            </span>
          </RouterLink>
          <RouterLink
            v-if="site?.guestbook_mode !== 'hidden'"
            to="/guestbook"
            class="px-3 py-1.5 rounded-md text-sm font-medium transition flex items-center gap-1.5"
            active-class="bg-emerald-500/15 text-emerald-300"
          >
            <MessageSquareText class="w-4 h-4 text-emerald-400" />
            <span>提建议</span>
          </RouterLink>
          <RouterLink
            v-if="site?.admin_enabled && identity?.is_admin"
            to="/admin"
            class="px-3 py-1.5 rounded-md text-sm font-medium transition flex items-center gap-1.5 text-amber-300"
            active-class="bg-amber-500/20 text-amber-200"
          >
            <ShieldAlert class="w-4 h-4" />
            后台管理
          </RouterLink>
        </nav>
      </div>

      <div class="flex items-center gap-2">
        <div v-if="site" class="hidden xl:flex items-center gap-3 text-xs text-slate-400 mr-1">
          <span>游戏 <strong class="text-slate-200">{{ site.stats.games }}</strong></span>
          <span>切片 <strong class="text-sky-400">{{ site.stats.segments }}</strong></span>
        </div>

        <!-- 油猴伴侣脚本连接状态 / 安装入口（仅桌面端展示） -->
        <button
          v-if="!isMobile && bridgeConnected"
          @click="openModal('local')"
          class="hidden md:inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg border border-emerald-500/40 bg-emerald-950/40 text-emerald-300 text-xs hover:bg-emerald-950/70 transition cursor-pointer"
          title="油猴伴侣脚本已连接，支持客户端本地直连拉取全部 B站直播回放"
        >
          <PlugZap class="w-3.5 h-3.5" />
          <span>油猴 v{{ bridgeVersion || '1.0' }}</span>
        </button>
        <a
          v-else-if="!isMobile"
          :href="USERSCRIPT_INSTALL_URL"
          target="_blank"
          rel="noopener"
          class="hidden md:inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg border border-violet-500/35 bg-violet-950/35 hover:bg-violet-950/65 text-violet-200 text-xs transition"
          title="安装油猴脚本后：1) 可在网页端本地拉取全部未打标直播回放；2) 在 B站看视频时实时投票与打标"
        >
          <Download class="w-3.5 h-3.5" />
          <span>安装油猴助手</span>
        </a>

        <!-- B站登录 / Cookie 状态按钮（仅管理员在非纯数据模式下使用） -->
        <button
          v-if="identity?.is_admin && !site?.pure_data_mode"
          @click="openBiliModal"
          class="px-2.5 py-1.5 rounded-lg border text-xs flex items-center gap-1.5 transition cursor-pointer"
          :class="
            biliAuth?.is_login
              ? 'border-emerald-500/40 bg-emerald-950/40 hover:bg-emerald-950/70 text-emerald-200'
              : 'border-pink-500/30 bg-slate-900 hover:bg-slate-800 text-pink-300'
          "
          title="管理员本地开发用 B站登录态配置"
        >
          <img
            v-if="biliAuth?.is_login && biliAuth.face"
            :src="biliAuth.face"
            class="w-4 h-4 rounded-full object-cover"
          />
          <QrCode v-else class="w-3.5 h-3.5" />
          <span class="hidden lg:inline max-w-[84px] truncate">
            {{ biliAuth?.is_login ? biliAuth.uname : 'B站Cookie' }}
          </span>
        </button>

        <!-- 贡献者身份 & 信任等级徽章 -->
        <button
          @click="openModal('local')"
          class="px-3 py-1.5 rounded-lg border border-slate-800 bg-slate-900 hover:bg-slate-800 text-xs text-slate-200 flex items-center gap-1.5 transition cursor-pointer"
          title="身份密钥、跨设备云端漫游、管理员解锁"
        >
          <KeyRound class="w-3.5 h-3.5 text-amber-400" />
          <span class="hidden sm:inline max-w-[88px] truncate">
            {{ identity?.nickname || '贡献者身份' }}
          </span>
          <span
            v-if="identity"
            class="px-1.5 py-0.5 rounded border text-[10px] font-semibold"
            :class="trustBadgeClass(identity)"
          >
            {{ identity.is_admin ? '管理员' : `Lv.${identity.trust_level}` }}
          </span>
        </button>
      </div>
    </div>

    <!-- 移动端导航（纯浏览模式，不展示打标/认领入口） -->
    <div class="sm:hidden flex border-t border-slate-800/80 bg-slate-900/60">
      <RouterLink to="/" class="flex-1 py-2 text-center text-xs font-medium" active-class="text-sky-400 bg-sky-500/10">
        游戏陈列馆
      </RouterLink>
      <RouterLink to="/videos" class="flex-1 py-2 text-center text-xs font-medium" active-class="text-sky-400 bg-sky-500/10">
        直播回放
      </RouterLink>
      <RouterLink
        v-if="site?.guestbook_mode !== 'hidden'"
        to="/guestbook"
        class="flex-1 py-2 text-center text-xs font-medium"
        active-class="text-emerald-300 bg-emerald-500/15"
      >
        提建议
      </RouterLink>
      <RouterLink
        v-if="site?.admin_enabled && identity?.is_admin"
        to="/admin"
        class="flex-1 py-2 text-center text-xs font-medium text-amber-300"
        active-class="text-amber-200 bg-amber-500/15"
      >
        后台管理
      </RouterLink>
    </div>
  </header>

  <Teleport to="body">
    <!-- B站登录 / Cookie 配置弹窗（仅管理员） -->
    <div
      v-if="showBiliModal"
      class="fixed inset-0 z-50 bg-black/75 backdrop-blur-xs flex items-center justify-center p-4 overflow-y-auto"
      @click.self="closeBiliModal"
    >
      <div class="w-full max-w-lg max-h-[90vh] overflow-y-auto rounded-2xl bg-slate-900 border border-slate-800 p-6 shadow-2xl space-y-4 my-auto">
        <div class="flex items-center justify-between">
          <div class="flex items-center gap-2 text-base font-semibold text-slate-100">
            <QrCode class="w-5 h-5 text-pink-400" />
            <span>管理员本机 B站登录态 / Cookie</span>
          </div>
          <button @click="closeBiliModal" class="text-slate-400 hover:text-white cursor-pointer">
            <X class="w-5 h-5" />
          </button>
        </div>

        <p class="text-xs text-slate-400 leading-relaxed">
          仅用于管理员本机开发或离线运维，凭据保存在本机 <code class="text-slate-300">dev.db</code> 中，绝不会回传给普通用户。正式公网纯数据模式下（<code class="text-sky-300">PURE_DATA_MODE=true</code>），服务端不会向 B站发送任何请求。
        </p>

        <div
          v-if="biliAuth?.is_login"
          class="p-3.5 rounded-xl bg-emerald-950/35 border border-emerald-500/35 flex items-center justify-between gap-3"
        >
          <div class="flex items-center gap-3 min-w-0">
            <img
              v-if="biliAuth.face"
              :src="biliAuth.face"
              class="w-10 h-10 rounded-full object-cover border border-emerald-500/40 shrink-0"
            />
            <div class="min-w-0">
              <div class="text-sm font-semibold text-emerald-200 flex items-center gap-2 truncate">
                <span>{{ biliAuth.uname }}</span>
                <span
                  v-if="biliAuth.vip_label"
                  class="px-1.5 py-0.5 rounded bg-pink-500/20 text-pink-300 text-[10px] font-medium"
                >
                  {{ biliAuth.vip_label }}
                </span>
              </div>
              <div class="text-[11px] text-emerald-300/80 font-mono">
                UID: {{ biliAuth.mid }} · 登录态有效
              </div>
            </div>
          </div>
          <button
            @click="handleBiliLogout"
            class="px-3 py-1.5 rounded-lg bg-rose-950/60 hover:bg-rose-900/70 border border-rose-500/40 text-xs text-rose-200 inline-flex items-center gap-1 shrink-0 cursor-pointer"
          >
            <LogOut class="w-3.5 h-3.5" />
            退出清除
          </button>
        </div>

        <div class="flex gap-1.5 bg-slate-950 p-1 rounded-xl border border-slate-800">
          <button
            @click="switchBiliTab('qr')"
            class="flex-1 py-2 rounded-lg text-xs font-medium flex items-center justify-center gap-1.5 transition cursor-pointer"
            :class="biliTab === 'qr' ? 'bg-pink-500/20 text-pink-300 border border-pink-500/40' : 'text-slate-400 hover:text-slate-200'"
          >
            <QrCode class="w-3.5 h-3.5" />
            App 扫码登录
          </button>
          <button
            @click="switchBiliTab('cookie')"
            class="flex-1 py-2 rounded-lg text-xs font-medium flex items-center justify-center gap-1.5 transition cursor-pointer"
            :class="biliTab === 'cookie' ? 'bg-sky-500/20 text-sky-300 border border-sky-500/40' : 'text-slate-400 hover:text-slate-200'"
          >
            <Cookie class="w-3.5 h-3.5" />
            手动粘贴 Cookie
          </button>
        </div>

        <div v-if="biliTab === 'qr'" class="py-2 flex flex-col items-center space-y-3">
          <div
            class="w-52 h-52 rounded-2xl p-3 flex items-center justify-center relative shadow-inner"
            :class="qrSession?.qr_image_data_url || qrLoading ? 'bg-white' : 'bg-slate-950 border border-dashed border-slate-700'"
          >
            <Loader2 v-if="qrLoading" class="w-8 h-8 text-slate-500 animate-spin" />
            <img
              v-else-if="qrSession?.qr_image_data_url"
              :src="qrSession.qr_image_data_url"
              alt="Bilibili Login QR Code"
              class="w-full h-full object-contain"
              :class="qrStatusState === 'expired' ? 'opacity-25 blur-[1px]' : ''"
            />
            <button
              v-else
              @click="startQRCodeFlow"
              class="flex flex-col items-center justify-center gap-2 text-xs text-slate-300 hover:text-pink-300 transition cursor-pointer px-4 text-center"
            >
              <QrCode class="w-8 h-8 text-pink-400/80" />
              <span class="font-medium">点击生成登录二维码</span>
            </button>
            <button
              v-if="qrSession?.qr_image_data_url && (qrStatusState === 'expired' || qrStatusState === 'error')"
              @click="startQRCodeFlow"
              class="absolute inset-0 flex flex-col items-center justify-center bg-slate-950/75 text-white text-xs font-semibold gap-1.5 rounded-2xl cursor-pointer"
            >
              <RefreshCw class="w-5 h-5" />
              <span>点击刷新二维码</span>
            </button>
          </div>
          <div class="text-xs text-center space-y-1">
            <div class="font-medium text-slate-300">{{ qrStatusText || '点击按钮生成二维码' }}</div>
            <button
              @click="startQRCodeFlow"
              :disabled="qrLoading"
              class="text-[11px] text-sky-400 hover:underline inline-flex items-center gap-1 cursor-pointer"
            >
              <RefreshCw class="w-3 h-3" /> 重新生成
            </button>
          </div>
        </div>

        <div v-else class="space-y-3">
          <textarea
            v-model="cookieInput"
            rows="4"
            placeholder="SESSDATA=xxx; bili_jct=xxx; DedeUserID=xxx; buvid3=xxx"
            class="w-full px-3 py-2.5 rounded-xl bg-slate-950 border border-slate-700 text-xs font-mono text-slate-200 focus:outline-none focus:border-sky-500"
          />
          <div class="flex justify-end">
            <button
              @click="submitPastedCookie"
              :disabled="savingCookie || !cookieInput.trim()"
              class="px-4 py-2 rounded-xl bg-sky-600 hover:bg-sky-500 disabled:opacity-50 text-xs font-semibold text-white inline-flex items-center gap-1.5 cursor-pointer"
            >
              <Loader2 v-if="savingCookie" class="w-3.5 h-3.5 animate-spin" />
              <span>实时验证并保存 Cookie</span>
            </button>
          </div>
        </div>

        <div v-if="biliError" class="px-3 py-2 rounded-xl bg-rose-950/60 border border-rose-500/40 text-xs text-rose-300 flex items-center gap-2">
          <AlertCircle class="w-4 h-4 shrink-0" />
          <span>{{ biliError }}</span>
        </div>
        <div v-if="biliSuccess" class="px-3 py-2 rounded-xl bg-emerald-950/60 border border-emerald-500/40 text-xs text-emerald-300 flex items-center gap-2">
          <CheckCircle2 class="w-4 h-4 shrink-0" />
          <span>{{ biliSuccess }}</span>
        </div>
      </div>
    </div>

    <!-- 身份中心 / 跨设备云端漫游 / 管理员解锁弹窗 -->
    <div
      v-if="showIdentityModal"
      class="fixed inset-0 z-50 bg-black/75 backdrop-blur-xs flex items-center justify-center p-4 overflow-y-auto"
      @click.self="showIdentityModal = false"
    >
      <div class="w-full max-w-lg max-h-[90vh] overflow-y-auto rounded-2xl bg-slate-900 border border-slate-800 p-6 shadow-2xl space-y-4 my-auto">
        <div class="flex items-center justify-between">
          <div class="flex items-center gap-2 text-base font-semibold text-slate-100">
            <ShieldCheck class="w-5 h-5 text-sky-400" />
            <span>贡献者身份 & 跨设备漫游</span>
          </div>
          <button @click="showIdentityModal = false" class="text-slate-400 hover:text-white cursor-pointer">
            <X class="w-5 h-5" />
          </button>
        </div>

        <!-- 当前身份状态卡片 -->
        <div v-if="identity" class="p-3.5 rounded-xl bg-slate-950/90 border border-slate-800 flex flex-wrap items-center justify-between gap-3">
          <div class="space-y-1">
            <div class="flex items-center gap-2">
              <span class="px-2 py-0.5 rounded border text-xs font-semibold" :class="trustBadgeClass(identity)">
                {{ getTrustLabel(identity.trust_level, identity.is_admin) }}
              </span>
              <span class="text-xs text-slate-300 font-medium">
                投票权重 <strong class="text-sky-400">×{{ getVoteWeight(identity.trust_level, identity.is_admin) }}</strong>
              </span>
              <span v-if="identity.account_masked" class="px-1.5 py-0.5 rounded bg-indigo-500/20 text-indigo-300 text-[10px]">
                ☁️ 已绑定漫游 ({{ identity.account_masked }})
              </span>
            </div>
            <div class="text-[11px] text-slate-400 font-mono">
              公钥 ID: {{ identity.public_user_id.slice(0, 16) }}… · 贡献 {{ identity.total_segments }} 条 · 投票 {{ identity.total_votes }} 次 · 声誉 {{ identity.reputation }}
            </div>
          </div>
        </div>

        <!-- 功能标签（公网端口不显示管理员入口，仅本机管理端口启用） -->
        <div
          class="grid gap-1 bg-slate-950 p-1 rounded-xl border border-slate-800"
          :class="site?.admin_enabled ? 'grid-cols-3' : 'grid-cols-2'"
        >
          <button
            @click="identityTab = 'local'"
            class="py-2 rounded-lg text-xs font-medium flex items-center justify-center gap-1 transition cursor-pointer"
            :class="identityTab === 'local' ? 'bg-sky-500/20 text-sky-300 border border-sky-500/40' : 'text-slate-400 hover:text-slate-200'"
          >
            <KeyRound class="w-3.5 h-3.5" />
            个人密钥
          </button>
          <button
            @click="identityTab = 'roam'"
            class="py-2 rounded-lg text-xs font-medium flex items-center justify-center gap-1 transition cursor-pointer"
            :class="identityTab === 'roam' ? 'bg-indigo-500/20 text-indigo-300 border border-indigo-500/40' : 'text-slate-400 hover:text-slate-200'"
          >
            <Cloud class="w-3.5 h-3.5" />
            跨设备漫游
          </button>
          <button
            v-if="site?.admin_enabled"
            @click="identityTab = 'admin'"
            class="py-2 rounded-lg text-xs font-medium flex items-center justify-center gap-1 transition cursor-pointer"
            :class="identityTab === 'admin' ? 'bg-amber-500/20 text-amber-300 border border-amber-500/40' : 'text-slate-400 hover:text-slate-200'"
          >
            <Lock class="w-3.5 h-3.5" />
            管理员解锁
          </button>
        </div>

        <!-- Tab 1: 个人私钥 & 油猴同步 -->
        <div v-if="identityTab === 'local'" class="space-y-3.5">
          <p class="text-xs text-slate-400 leading-relaxed">
            无需注册即可参与众包。浏览器已自动生成专属私钥，服务端只存它的 SHA-256 公钥哈希。你也可以在更换设备时粘贴原私钥，或切到「跨设备漫游」用口令加密云端同步。
          </p>
          <div>
            <div class="flex items-center justify-between mb-1">
              <label class="text-xs text-slate-400">本地私有密钥 (PrivateUserID)</label>
              <button
                @click="copyPrivateId"
                class="text-[11px] text-sky-400 hover:text-sky-300 inline-flex items-center gap-1 cursor-pointer"
              >
                <Check v-if="copiedKey" class="w-3 h-3 text-emerald-400" />
                <Copy v-else class="w-3 h-3" />
                {{ copiedKey ? '已复制' : '复制备份' }}
              </button>
            </div>
            <input
              v-model="privateIdInput"
              type="text"
              class="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-xs font-mono text-slate-200 focus:outline-none focus:border-sky-500"
            />
          </div>
          <div>
            <label class="block text-xs text-slate-400 mb-1">贡献榜展示昵称 (可选)</label>
            <input
              v-model="nicknameInput"
              type="text"
              placeholder="例如：热心录播人"
              class="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-200 focus:outline-none focus:border-sky-500"
            />
          </div>

          <!-- 一键同步到油猴脚本 -->
          <div class="p-3 rounded-xl bg-slate-950/70 border border-slate-800 flex items-center justify-between gap-3">
            <div class="text-xs">
              <div class="text-slate-200 font-medium flex items-center gap-1.5">
                <PlugZap class="w-3.5 h-3.5" :class="bridgeConnected ? 'text-emerald-400' : 'text-slate-500'" />
                <span>油猴伴侣脚本身份同步</span>
              </div>
              <div class="text-[11px] text-slate-400 mt-0.5">
                {{ bridgeConnected ? '已检测到油猴脚本，可一键让 B站看视频时的打标与网页共享同一身份' : '尚未安装油猴脚本，点击右侧下载安装' }}
              </div>
            </div>
            <button
              v-if="bridgeConnected"
              @click="handleSyncToBridge"
              class="px-3 py-1.5 rounded-lg bg-emerald-600/80 hover:bg-emerald-500 text-xs font-medium text-white shrink-0 cursor-pointer"
            >
              一键同步
            </button>
            <a
              v-else
              :href="USERSCRIPT_INSTALL_URL"
              target="_blank"
              class="px-3 py-1.5 rounded-lg bg-violet-600/80 hover:bg-violet-500 text-xs font-medium text-white shrink-0"
            >
              安装脚本
            </a>
          </div>

          <div v-if="bridgeSyncedTip" class="text-xs text-emerald-300">{{ bridgeSyncedTip }}</div>

          <div class="flex justify-end gap-2 pt-1">
            <button
              @click="saveLocalIdentity"
              class="px-4 py-2 rounded-lg bg-sky-600 hover:bg-sky-500 text-xs font-semibold text-white cursor-pointer"
            >
              {{ savedTip ? '已保存 ✓' : '保存个人设置' }}
            </button>
          </div>
        </div>

        <!-- Tab 2: 跨设备云端漫游（AES-256-GCM 加密保险箱） -->
        <div v-else-if="identityTab === 'roam'" class="space-y-3.5">
          <p class="text-xs text-slate-400 leading-relaxed">
            使用「账号标识（邮箱 / 常用名）+ 漫游口令」将你的私有密钥以 <strong class="text-indigo-300">AES-256-GCM</strong> 加密存入云端保险箱。服务器绝不保存明文口令与明文密钥；换电脑/清缓存后输入相同标识与口令即可原样找回你的贡献记录与信任等级，且绑定后自动从 <strong class="text-sky-300">Lv.0 升级至 Lv.1</strong>！
          </p>

          <div class="flex gap-2">
            <button
              @click="roamMode = 'bind'; roamError = ''; roamSuccess = ''"
              class="flex-1 py-1.5 rounded-lg text-xs font-medium border transition cursor-pointer"
              :class="roamMode === 'bind' ? 'bg-indigo-500/20 border-indigo-500/50 text-indigo-200' : 'bg-slate-950 border-slate-800 text-slate-400'"
            >
              绑定当前身份到云端
            </button>
            <button
              @click="roamMode = 'recover'; roamError = ''; roamSuccess = ''"
              class="flex-1 py-1.5 rounded-lg text-xs font-medium border transition cursor-pointer"
              :class="roamMode === 'recover' ? 'bg-emerald-500/20 border-emerald-500/50 text-emerald-200' : 'bg-slate-950 border-slate-800 text-slate-400'"
            >
              在新设备恢复已有身份
            </button>
          </div>

          <div class="space-y-3">
            <div>
              <label class="block text-xs text-slate-400 mb-1">账号标识（邮箱 / 唯一代号，不区分大小写）</label>
              <input
                v-model="roamHandle"
                type="text"
                placeholder="例如：you@example.com 或 bili_uid_12345"
                class="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-200 focus:outline-none focus:border-indigo-500"
              />
            </div>
            <div>
              <label class="block text-xs text-slate-400 mb-1">漫游解密口令（至少 6 位，仅用于派生加密密钥）</label>
              <input
                v-model="roamPassphrase"
                type="password"
                placeholder="请牢记此口令，服务端无法重置"
                @keyup.enter="submitRoam"
                class="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm text-slate-200 focus:outline-none focus:border-indigo-500"
              />
            </div>
          </div>

          <div v-if="roamError" class="px-3 py-2 rounded-xl bg-rose-950/60 border border-rose-500/40 text-xs text-rose-300 flex items-center gap-2">
            <AlertCircle class="w-4 h-4 shrink-0" />
            <span>{{ roamError }}</span>
          </div>
          <div v-if="roamSuccess" class="px-3 py-2 rounded-xl bg-emerald-950/60 border border-emerald-500/40 text-xs text-emerald-300 flex items-center gap-2">
            <CheckCircle2 class="w-4 h-4 shrink-0" />
            <span>{{ roamSuccess }}</span>
          </div>

          <div class="flex justify-end">
            <button
              @click="submitRoam"
              :disabled="roamLoading"
              class="px-4 py-2 rounded-lg bg-indigo-600 hover:bg-indigo-500 disabled:opacity-50 text-xs font-semibold text-white inline-flex items-center gap-1.5 cursor-pointer"
            >
              <Loader2 v-if="roamLoading" class="w-3.5 h-3.5 animate-spin" />
              <span>{{ roamMode === 'bind' ? '加密绑定并升级 Lv.1' : '解密并恢复此身份' }}</span>
            </button>
          </div>
        </div>

        <!-- Tab 3: 管理员解锁 -->
        <div v-else class="space-y-3.5">
          <p class="text-xs text-slate-400 leading-relaxed">
            管理员拥有「后台管理」全部查看与修改权限：锁定/修改/删除任意打标切片、合并场次与重复游戏、管理贡献者信任等级、暗影封禁 (Shadowban) 与一键回滚 (Nuke)、导出全库备份。
          </p>
          <div>
            <label class="block text-xs text-slate-400 mb-1">管理员密钥 (X-Admin-Token)</label>
            <input
              v-model="adminTokenInput"
              type="password"
              placeholder="输入后端配置的 ADMIN_TOKEN，留空则退出管理员模式"
              @keyup.enter="verifyAndSaveAdminToken"
              class="w-full px-3 py-2 rounded-lg bg-slate-950 border border-slate-800 text-sm font-mono text-slate-200 focus:outline-none focus:border-amber-500"
            />
          </div>

          <div v-if="adminErr" class="px-3 py-2 rounded-xl bg-rose-950/60 border border-rose-500/40 text-xs text-rose-300 flex items-center gap-2">
            <AlertCircle class="w-4 h-4 shrink-0" />
            <span>{{ adminErr }}</span>
          </div>
          <div v-if="adminMsg" class="px-3 py-2 rounded-xl bg-emerald-950/60 border border-emerald-500/40 text-xs text-emerald-300 flex items-center gap-2">
            <CheckCircle2 class="w-4 h-4 shrink-0" />
            <span>{{ adminMsg }}</span>
          </div>

          <div class="flex items-center justify-between pt-1">
            <button
              v-if="identity?.is_admin"
              @click="goAdminPage"
              class="px-3.5 py-2 rounded-lg bg-amber-500/20 hover:bg-amber-500/30 border border-amber-500/40 text-xs font-semibold text-amber-200 inline-flex items-center gap-1.5 cursor-pointer"
            >
              <ShieldAlert class="w-3.5 h-3.5" />
              进入后台管理中心
            </button>
            <span v-else />
            <button
              @click="verifyAndSaveAdminToken"
              :disabled="adminVerifying"
              class="px-4 py-2 rounded-lg bg-amber-600 hover:bg-amber-500 disabled:opacity-50 text-xs font-semibold text-white inline-flex items-center gap-1.5 cursor-pointer"
            >
              <Loader2 v-if="adminVerifying" class="w-3.5 h-3.5 animate-spin" />
              <span>验证并保存密钥</span>
            </button>
          </div>
        </div>
      </div>
    </div>
  </Teleport>
</template>
