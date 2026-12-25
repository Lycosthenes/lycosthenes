import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { IdentityProfile, SiteInfo } from '../../api/client'

function makeSiteInfo(overrides: Partial<SiteInfo> = {}): SiteInfo {
  return {
    target_up_mid: 13046,
    target_up_name: '测试主播',
    official_series_id: 0,
    backup_up_mid: 0,
    backup_up_name: '',
    backup_sources: [],
    pure_data_mode: false,
    admin_enabled: true,
    site_title: '测试档案库',
    announcement: '系统维护公告',
    stats: {
      videos: 10,
      games: 5,
      segments: 20,
      unconfirmed_count: 3,
    },
    ...overrides,
  }
}

function makeIdentity(overrides: Partial<IdentityProfile> = {}): IdentityProfile {
  return {
    public_user_id: 'pub_001',
    nickname: '热心观众',
    trust_level: 2,
    reputation: 42,
    total_segments: 5,
    total_votes: 12,
    is_admin: false,
    ...overrides,
  }
}

describe('stores/appStore', () => {
  beforeEach(() => {
    vi.resetModules()
    localStorage.clear()
    sessionStorage.clear()
    document.title = ''
  })

  it('deduplicates concurrent ensureSiteInfo calls, persists cache, and honors TTL', async () => {
    const getSiteInfo = vi.fn().mockResolvedValue(makeSiteInfo())
    vi.doMock('../../api/client', async () => {
      const actual = await vi.importActual<typeof import('../../api/client')>('../../api/client')
      return {
        ...actual,
        api: {
          ...actual.api,
          getSiteInfo,
          getIdentityMe: vi.fn().mockResolvedValue(makeIdentity()),
          getBiliAuthStatus: vi.fn().mockResolvedValue({ logged_in: false }),
        },
      }
    })

    const { useSiteStore } = await import('../appStore')
    const store = useSiteStore()

    const [a, b] = await Promise.all([store.ensureSiteInfo(), store.ensureSiteInfo()])
    expect(getSiteInfo).toHaveBeenCalledTimes(1)
    expect(a?.site_title).toBe('测试档案库')
    expect(b?.site_title).toBe('测试档案库')
    expect(document.title).toBe('测试档案库')
    expect(store.isAdminEnabled.value).toBe(true)

    // Subsequent call within 60s TTL hits cache
    await store.ensureSiteInfo()
    expect(getSiteInfo).toHaveBeenCalledTimes(1)

    // Force refresh fetches again
    getSiteInfo.mockResolvedValueOnce(makeSiteInfo({ site_title: '更新标题', pure_data_mode: true }))
    await store.refreshSiteInfo()
    expect(getSiteInfo).toHaveBeenCalledTimes(2)
    expect(store.isPureDataMode.value).toBe(true)
    expect(document.title).toBe('更新标题')

    store.dismissAnnouncement()
    expect(store.dismissedAnnouncement.value).toBe('系统维护公告')
    expect(sessionStorage.getItem('biliup_dismissed_announcement')).toBe('系统维护公告')
  })

  it('loads identity once, hydrates nickname, and reacts to identity-changed events', async () => {
    const getIdentityMe = vi.fn().mockResolvedValue(makeIdentity({ nickname: '切片侠', is_admin: true }))
    const getBiliAuthStatus = vi.fn().mockResolvedValue({ logged_in: true, uname: 'AdminUP' })
    vi.doMock('../../api/client', async () => {
      const actual = await vi.importActual<typeof import('../../api/client')>('../../api/client')
      return {
        ...actual,
        api: {
          ...actual.api,
          getSiteInfo: vi.fn().mockResolvedValue(makeSiteInfo()),
          getIdentityMe,
          getBiliAuthStatus,
        },
      }
    })

    const { useIdentityStore } = await import('../appStore')
    const idStore = useIdentityStore()

    await Promise.all([idStore.loadIdentity(), idStore.loadIdentity()])
    expect(getIdentityMe).toHaveBeenCalledTimes(1)
    expect(idStore.isAdmin.value).toBe(true)
    expect(localStorage.getItem('biliup_sb_nickname')).toBe('切片侠')

    window.dispatchEvent(new CustomEvent('biliup:identity-changed'))
    await new Promise((r) => setTimeout(r, 0))
    expect(getIdentityMe).toHaveBeenCalledTimes(2)
    expect(getBiliAuthStatus).toHaveBeenCalledTimes(1)
  })
})
