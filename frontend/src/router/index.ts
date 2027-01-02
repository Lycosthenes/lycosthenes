import { reportPageView } from '../api/visit'
import { createRouter, createWebHistory } from 'vue-router'
import GamesGalleryView from '../views/GamesGalleryView.vue'
import { useIdentityStore, useSiteStore } from '../stores/appStore'
import { isMobileViewport } from '../utils/biliLink'

export const router = createRouter({
  history: createWebHistory(),
  scrollBehavior(_to, _from, savedPosition) {
    if (savedPosition) return savedPosition
    return { top: 0 }
  },
  routes: [
    {
      path: '/',
      name: 'games',
      component: GamesGalleryView,
    },
    {
      path: '/games/:id',
      name: 'game-detail',
      component: () => import('../views/GameDetailView.vue'),
    },
    {
      path: '/report',
      name: 'annual-report',
      component: () => import('../views/AnnualReportView.vue'),
    },
    {
      path: '/videos',
      name: 'videos',
      component: () => import('../views/VideosListView.vue'),
    },
    {
      path: '/identify',
      name: 'identify',
      component: () => import('../views/IdentifyGamesView.vue'),
    },
    {
      path: '/guestbook',
      name: 'guestbook',
      component: () => import('../views/GuestbookView.vue'),
    },
    {
      path: '/workbench/:bvid',
      name: 'workbench',
      component: () => import('../views/WorkbenchView.vue'),
      beforeEnter: () => {
        if (isMobileViewport()) {
          return { path: '/videos' }
        }
        return true
      },
    },
    {
      path: '/moderation',
      name: 'moderation',
      component: () => import('../views/ModerationView.vue'),
      beforeEnter: async () => {
        const { loadIdentity, can } = useIdentityStore()
        await loadIdentity(true)
        return can('feedback.review') || { path: '/identify' }
      },
    },
    {
      path: '/admin',
      name: 'admin',
      component: () => import('../views/AdminView.vue'),
      beforeEnter: async () => {
        const { ensureSiteInfo } = useSiteStore()
        const info = await ensureSiteInfo()
        if (!info?.admin_enabled) {
          return { path: '/' }
        }
        return true
      },
    },
  ],
})

// 只记录成功的公开页面导航，切换查询条件、锚点或预取组件均不计数。
router.afterEach((to, from, failure) => {
  if (!failure && (to.name !== from.name || to.path !== from.path)) reportPageView(to.name)
})
