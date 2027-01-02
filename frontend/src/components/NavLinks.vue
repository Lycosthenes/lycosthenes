<script setup lang="ts">
import { computed } from 'vue'
import { Film, Gamepad2, HelpCircle, MessageSquareText, ShieldAlert, ShieldCheck } from 'lucide-vue-next'
import { useIdentityStore, useSiteStore } from '../stores/appStore'

defineProps<{ mobile?: boolean }>()
const { siteInfo: site } = useSiteStore()
const { can, isAdmin } = useIdentityStore()

const links = computed(() => {
  const stats = site.value?.stats
  return [
    {
      path: '/', label: '游戏陈列馆', icon: Gamepad2,
      active: 'bg-sky-500/15 text-sky-400', mobileActive: 'text-sky-400 bg-sky-500/10',
    },
    {
      path: '/videos', label: '直播回放', icon: Film,
      active: 'bg-sky-500/15 text-sky-400', mobileActive: 'text-sky-400 bg-sky-500/10',
    },
    {
      path: '/identify', label: '协作广场', icon: HelpCircle, iconColor: 'text-violet-400',
      active: 'bg-violet-500/20 text-violet-300', mobileActive: 'text-violet-300 bg-violet-500/15',
      count: stats?.collab_task_count ?? stats?.unconfirmed_count,
    },
    {
      path: '/guestbook', label: '提建议', icon: MessageSquareText, iconColor: 'text-emerald-400',
      active: 'bg-emerald-500/15 text-emerald-300', mobileActive: 'text-emerald-300 bg-emerald-500/15',
      hidden: site.value?.guestbook_mode === 'hidden',
    },
    {
      path: '/moderation', label: '协作管理', icon: ShieldCheck, color: 'text-teal-300',
      active: 'bg-teal-500/15 text-teal-200', mobileActive: 'bg-teal-500/15',
      hidden: !can('feedback.review'),
    },
    {
      path: '/admin', label: '后台管理', icon: ShieldAlert, color: 'text-amber-300',
      active: 'bg-amber-500/20 text-amber-200', mobileActive: 'text-amber-200 bg-amber-500/15',
      hidden: !site.value?.admin_enabled || !isAdmin.value,
    },
  ].filter(link => !link.hidden)
})
</script>

<template>
  <nav
    aria-label="主导航"
    :class="mobile
      ? 'xl:hidden flex flex-wrap border-t border-slate-800/80 bg-slate-900/60'
      : 'hidden xl:flex items-center whitespace-nowrap gap-1 bg-slate-900/90 p-1 rounded-lg border border-slate-800'"
  >
    <RouterLink
      v-for="link in links"
      :key="link.path"
      :to="link.path"
      class="flex items-center font-medium"
      :class="[link.color, mobile
        ? 'flex-1 justify-center gap-1 py-2 text-center text-xs'
        : 'px-3 py-1.5 rounded-md text-sm transition gap-1.5']"
      :active-class="mobile ? link.mobileActive : link.active"
    >
      <component v-if="!mobile" :is="link.icon" class="w-4 h-4" :class="link.iconColor" />
      <span>{{ link.label }}</span>
      <span
        v-if="link.count"
        class="rounded-full font-bold text-violet-200"
        :class="mobile
          ? 'px-1 py-0.2 text-[9px] bg-violet-500/30'
          : 'px-1.5 py-0.5 text-[10px] bg-violet-500/25 border border-violet-400/35 leading-none'"
      >{{ link.count }}</span>
    </RouterLink>
  </nav>
</template>
