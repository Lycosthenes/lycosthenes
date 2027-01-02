import { computed, ref } from 'vue'
import {
  api,
  getNickname,
  setNickname,
  type BiliAuthStatus,
  type IdentityProfile,
  type SiteInfo,
} from '../api/client'
import { listenForIdentityChanges } from '../lib/identity'
import { getBiliBridge } from '../lib/biliBridge'

const SITE_INFO_CACHE_KEY = 'biliup_site_info_cache_v1'
const DISMISSED_ANNOUNCEMENT_KEY = 'biliup_dismissed_announcement'
const SITE_INFO_TTL_MS = 60_000

function loadCachedSiteInfo(): SiteInfo | null {
  if (typeof window === 'undefined') return null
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
  if (typeof window === 'undefined') return
  try {
    localStorage.setItem(SITE_INFO_CACHE_KEY, JSON.stringify(info))
  } catch {
    // ignore storage quota errors
  }
}

function loadDismissedAnnouncement(): string {
  if (typeof window === 'undefined') return ''
  try {
    return sessionStorage.getItem(DISMISSED_ANNOUNCEMENT_KEY) || ''
  } catch {
    return ''
  }
}

function syncDocumentTitle(info: SiteInfo | null) {
  if (typeof document === 'undefined') return
  const title = (info?.site_title || info?.target_up_name || '').trim()
  if (title) {
    document.title = title
  }
}

// ==================== 全局站点信息 Store（单飞去重 + 本地缓存 + 跨组件响应式共享） ====================

const siteInfo = ref<SiteInfo | null>(loadCachedSiteInfo())
const siteInfoLoaded = ref(false)
const dismissedAnnouncement = ref<string>(loadDismissedAnnouncement())
let siteInfoFetchedAt = 0
let siteInfoInflight: Promise<SiteInfo | null> | null = null

syncDocumentTitle(siteInfo.value)

async function ensureSiteInfo(force = false): Promise<SiteInfo | null> {
  const now = Date.now()
  if (!force && siteInfoLoaded.value && siteInfo.value && now - siteInfoFetchedAt < SITE_INFO_TTL_MS) {
    return siteInfo.value
  }
  if (siteInfoInflight) {
    return siteInfoInflight
  }
  siteInfoInflight = api
    .getSiteInfo()
    .then((res) => {
      siteInfo.value = res
      siteInfoLoaded.value = true
      siteInfoFetchedAt = Date.now()
      saveCachedSiteInfo(res)
      syncDocumentTitle(res)
      return res
    })
    .catch(() => siteInfo.value)
    .finally(() => {
      siteInfoInflight = null
    })
  return siteInfoInflight
}

function refreshSiteInfo(): Promise<SiteInfo | null> {
  return ensureSiteInfo(true)
}

function dismissAnnouncement() {
  const text = siteInfo.value?.announcement || ''
  dismissedAnnouncement.value = text
  if (typeof window === 'undefined') return
  try {
    sessionStorage.setItem(DISMISSED_ANNOUNCEMENT_KEY, text)
  } catch {
    // ignore storage errors
  }
}

// ==================== 全局身份 / B站登录态 / 油猴桥接 Store ====================

const identity = ref<IdentityProfile | null>(null)
const identityLoaded = ref(false)
const biliAuth = ref<BiliAuthStatus | null>(null)
const bridgeConnected = ref(false)
const bridgeVersion = ref('')
let identityVersion = 0
let identityInflight: Promise<IdentityProfile | null> | null = null

function refreshBridgeStatus(): boolean {
  const b = getBiliBridge()
  bridgeConnected.value = Boolean(b?.biliGetJson)
  bridgeVersion.value = b?.version || ''
  return bridgeConnected.value
}

async function loadIdentity(force = false): Promise<IdentityProfile | null> {
  if (!force && identityLoaded.value && identity.value) {
    return identity.value
  }
  if (identityInflight) {
    return identityInflight
  }
  const version = identityVersion
  identityInflight = api
    .getIdentityMe()
    .then((me) => {
      if (version !== identityVersion) return identity.value
      identity.value = me
      identityLoaded.value = true
      if (me.nickname && !getNickname()) {
        setNickname(me.nickname)
      }
      return me
    })
    .catch(() => identity.value)
    .finally(() => {
      if (version === identityVersion) identityInflight = null
    })
  return identityInflight
}

async function loadBiliAuth(): Promise<BiliAuthStatus | null> {
  try {
    biliAuth.value = await api.getBiliAuthStatus()
    return biliAuth.value
  } catch {
    return biliAuth.value
  }
}

// 模块级单次事件绑定：跨组件/路由切换不重复挂载，避免多组件各自发请求
let listenersBound = false
function ensureGlobalListeners() {
  if (listenersBound || typeof window === 'undefined') return
  listenersBound = true
  listenForIdentityChanges()
  refreshBridgeStatus()

  window.addEventListener('biliup:bridge-ready', () => {
    refreshBridgeStatus()
  })
  window.addEventListener('biliup:site-info-updated', () => {
    void refreshSiteInfo()
  })
  window.addEventListener('biliup-unconfirmed-updated', () => {
    void refreshSiteInfo()
  })
  window.addEventListener('biliup:identity-changed', () => {
    identityVersion++
    identityInflight = null
    identityLoaded.value = false
    identity.value = null
    void loadIdentity(true).then((me) => {
      if (me?.is_admin && !siteInfo.value?.pure_data_mode) {
        void loadBiliAuth()
      }
    })
  })
}

export function useSiteStore() {
  ensureGlobalListeners()
  return {
    siteInfo,
    siteInfoLoaded,
    dismissedAnnouncement,
    isPureDataMode: computed(() => Boolean(siteInfo.value?.pure_data_mode)),
    isAdminEnabled: computed(() => Boolean(siteInfo.value?.admin_enabled)),
    ensureSiteInfo,
    refreshSiteInfo,
    dismissAnnouncement,
  }
}

export function useIdentityStore() {
  ensureGlobalListeners()
  return {
    identity,
    identityLoaded,
    can: (action: string) => Boolean(identity.value?.capabilities?.includes(action)),
    isAdmin: computed(() => Boolean(identity.value?.is_admin)),
    biliAuth,
    bridgeConnected,
    bridgeVersion,
    loadIdentity,
    loadBiliAuth,
    refreshBridgeStatus,
  }
}
