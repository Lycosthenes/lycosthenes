import { createRouter, createWebHistory } from 'vue-router'
import GamesGalleryView from '../views/GamesGalleryView.vue'
import { useSiteStore } from '../stores/appStore'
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
