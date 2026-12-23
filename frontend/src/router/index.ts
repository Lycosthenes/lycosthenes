import { createRouter, createWebHistory } from 'vue-router'
import GamesGalleryView from '../views/GamesGalleryView.vue'
import { api } from '../api/client'
import { isMobileViewport } from '../utils/biliLink'

let cachedAdminEnabled: boolean | null = null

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
      beforeEnter: () => {
        if (isMobileViewport()) {
          return { path: '/' }
        }
        return true
      },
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
        if (cachedAdminEnabled === null) {
          try {
            const info = await api.getSiteInfo()
            cachedAdminEnabled = Boolean(info.admin_enabled)
          } catch {
            cachedAdminEnabled = false
          }
        }
        if (!cachedAdminEnabled) {
          return { path: '/' }
        }
        return true
      },
    },
  ],
})
