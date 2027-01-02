<script setup lang="ts">
import { ref, watch } from 'vue'
import { BookOpen, ChevronDown, ExternalLink, ShieldCheck, X } from 'lucide-vue-next'
import { USERSCRIPT_INSTALL_URL } from '../config/links'
import { isMobileDevice } from '../utils/biliLink'
import VisitPrivacyControl from './VisitPrivacyControl.vue'

const props = defineProps<{ open: boolean; guestbookAvailable?: boolean }>()
const emit = defineEmits<{ close: [] }>()
const dialog = ref<HTMLDialogElement | null>(null)
const title = ref<HTMLHeadingElement | null>(null)
const scriptAvailable = !isMobileDevice()
const viewerGuide = 'https://lycosthenes.github.io/usage/viewer-and-userscript'
const summaryClass = 'flex cursor-pointer list-none items-center justify-between gap-3 rounded-lg px-3.5 py-3 font-medium text-slate-100 hover:bg-slate-800/70 focus-visible:outline-2 focus-visible:outline-sky-400 [&::-webkit-details-marker]:hidden'
const linkClass = 'rounded-sm text-sky-300 underline underline-offset-2 hover:text-sky-200 focus-visible:outline-2 focus-visible:outline-sky-400'
let previousFocus: HTMLElement | null = null

watch([() => props.open, dialog], ([open, element]) => {
  if (!element) return
  if (open && !element.open) {
    previousFocus = document.activeElement instanceof HTMLElement ? document.activeElement : null
    element.showModal()
    title.value?.focus({ preventScroll: true })
  } else if (!open && element.open) {
    element.close()
  }
}, { flush: 'post', immediate: true })

function dismiss() {
  dialog.value?.close()
}

function onClose() {
  if (dialog.value?.open) return
  previousFocus?.focus({ preventScroll: true })
  previousFocus = null
  if (props.open) emit('close')
}

function onLinkClick(event: MouseEvent) {
  if (!event.ctrlKey && !event.metaKey && !event.altKey && !event.shiftKey) dismiss()
}
</script>

<template>
  <!-- 键盘事件留在弹窗内，避免触发工作台快捷键。Esc 仍使用弹窗的原生关闭行为。 -->
  <dialog
    id="site-faq-dialog"
    ref="dialog"
    aria-labelledby="site-faq-title"
    class="m-auto max-w-2xl overflow-hidden rounded-2xl border border-slate-700 bg-slate-900 text-slate-100 shadow-2xl open:flex open:flex-col backdrop:bg-black/70"
    @close="onClose"
    @click.self="dismiss"
    @keydown.stop
  >
    <header class="flex shrink-0 items-start justify-between gap-3 border-b border-slate-800 px-4 py-3.5 sm:px-6 sm:py-4">
      <div>
        <h2 id="site-faq-title" ref="title" tabindex="-1" class="flex items-center gap-2 text-lg font-semibold outline-none">
          <BookOpen class="size-5 shrink-0 text-sky-400" aria-hidden="true" />
          常见问题
        </h2>
        <p class="mt-1 text-sm text-slate-400">查看回放、纠错协作和隐私设置。</p>
      </div>
      <button
        type="button"
        aria-label="关闭常见问题"
        class="-mr-1 inline-flex size-10 shrink-0 cursor-pointer items-center justify-center rounded-lg text-slate-400 hover:bg-slate-800 hover:text-white focus-visible:outline-2 focus-visible:outline-sky-400"
        @click="dismiss"
      >
        <X class="size-5" aria-hidden="true" />
      </button>
    </header>

    <div class="min-h-0 space-y-4 overflow-y-auto overscroll-contain px-4 py-4 sm:px-6" data-faq-content>
      <div class="divide-y divide-slate-800 overflow-hidden rounded-xl border border-slate-800 bg-slate-950/35 text-sm">
        <details class="group">
          <summary :class="summaryClass">
            怎么找游戏片段和直播回放？
            <ChevronDown class="size-4 shrink-0 text-slate-400 group-open:rotate-180" aria-hidden="true" />
          </summary>
          <p class="px-3.5 pb-3.5 leading-relaxed text-slate-300">
            知道游戏名就去<RouterLink to="/" :class="linkClass" @click="onLinkClick">游戏陈列馆</RouterLink>，记得直播日期就去<RouterLink to="/videos" :class="linkClass" @click="onLinkClick">直播回放</RouterLink>。从游戏详情点击片源，会打开 B 站对应的分 P 和时间点。手机上会尝试拉起 B 站 App。
          </p>
        </details>
        <details class="group">
          <summary :class="summaryClass">
            为什么最新回放或游戏切片还没出现？
            <ChevronDown class="size-4 shrink-0 text-slate-400 group-open:rotate-180" aria-hidden="true" />
          </summary>
          <p class="px-3.5 pb-3.5 leading-relaxed text-slate-300">
            录播可能还在上传或等待同步。场次出现后，游戏片段也可能还没打标或核对完成。可以先从<RouterLink to="/videos" :class="linkClass" @click="onLinkClick">直播回放</RouterLink>查看已经收录的片源。
          </p>
        </details>
        <details class="group">
          <summary :class="summaryClass">
            回放打不开、跳错时间，或者游戏认错了怎么办？
            <ChevronDown class="size-4 shrink-0 text-slate-400 group-open:rotate-180" aria-hidden="true" />
          </summary>
          <p class="px-3.5 pb-3.5 leading-relaxed text-slate-300">
            播放或跳转有问题时，可以试试同场的其他版本。游戏名称有误，或换版本仍有问题时，从游戏详情对应场次的「纠错 / 反馈」提交。之后用提交时的贡献身份在右上角「我的反馈」看处理进度。
          </p>
        </details>
        <details class="group">
          <summary :class="summaryClass">
            手机能帮忙认游戏吗？
            <ChevronDown class="size-4 shrink-0 text-slate-400 group-open:rotate-180" aria-hidden="true" />
          </summary>
          <p class="px-3.5 pb-3.5 leading-relaxed text-slate-300">
            可以。在<RouterLink to="/identify" :class="linkClass" @click="onLinkClick">协作广场</RouterLink>打开「帮认游戏」，也可以给已有反馈点同感。精修游戏片段的起止时间请用电脑上的打标工作台。
          </p>
        </details>
        <details class="group">
          <summary :class="summaryClass">
            浏览需要注册或安装油猴吗？
            <ChevronDown class="size-4 shrink-0 text-slate-400 group-open:rotate-180" aria-hidden="true" />
          </summary>
          <p class="px-3.5 pb-3.5 leading-relaxed text-slate-300">
            直接打开网站就能找游戏、查场次和跳转回放。桌面浏览器可以选装油猴伴侣脚本，在 B 站播放器里直接查看彩色游戏分段。
            <a v-if="scriptAvailable" :href="USERSCRIPT_INSTALL_URL" :class="linkClass" target="_blank" rel="noopener noreferrer">安装油猴助手</a>
          </p>
        </details>
        <details class="group">
          <summary :class="summaryClass">
            换设备怎么保留贡献身份？
            <ChevronDown class="size-4 shrink-0 text-slate-400 group-open:rotate-180" aria-hidden="true" />
          </summary>
          <p class="px-3.5 pb-3.5 leading-relaxed text-slate-300">
            换设备前，在右上角「贡献者身份」里复制密钥备份或绑定「跨设备漫游」。换设备后导入密钥或恢复漫游，即可继续使用原身份。请妥善保存个人密钥，避免分享给其他人。
          </p>
        </details>
        <details class="group">
          <summary :class="summaryClass">
            换设备怎么保留观看记录？
            <ChevronDown class="size-4 shrink-0 text-slate-400 group-open:rotate-180" aria-hidden="true" />
          </summary>
          <p class="px-3.5 pb-3.5 leading-relaxed text-slate-300">
            在游戏详情点「迁移进度」，也可以从首页「最近观看 · 继续追更」导出。把短码或 JSON 文件导入新设备即可。贡献身份漫游不会同步观看记录。
          </p>
        </details>
      </div>

      <section aria-labelledby="site-faq-privacy-title" class="space-y-2 rounded-xl border border-slate-700 bg-slate-950/55 p-3.5">
        <h3 id="site-faq-privacy-title" class="flex items-center gap-2 text-sm font-semibold">
          <ShieldCheck class="size-4 shrink-0 text-teal-300" aria-hidden="true" />
          匿名访问统计与隐私
        </h3>
        <VisitPrivacyControl class="text-xs text-slate-400" />
      </section>
    </div>

    <footer class="flex shrink-0 flex-wrap items-center gap-x-4 gap-y-2 border-t border-slate-800 px-4 py-3 text-sm sm:px-6">
      <a :href="viewerGuide" :class="linkClass" class="inline-flex items-center gap-1.5" target="_blank" rel="noopener noreferrer">
        完整使用指南 <ExternalLink class="size-3.5" aria-hidden="true" />
      </a>
      <RouterLink v-if="guestbookAvailable" to="/guestbook" :class="linkClass" @click="onLinkClick">提建议</RouterLink>
    </footer>
  </dialog>
</template>

<style scoped>
dialog {
  inset: var(--safe-top) var(--safe-right) var(--safe-bottom) var(--safe-left);
  width: calc(100% - var(--safe-left) - var(--safe-right) - 2rem);
  max-height: calc(100dvh - var(--safe-top) - var(--safe-bottom) - 2rem);
}
</style>
