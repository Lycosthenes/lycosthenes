<script setup lang="ts">
import FeedbackBadge from '../feedback/FeedbackBadge.vue'
import { computed, onMounted, ref, watch } from 'vue'
import {
  ExternalLink,
  Flame,
  MessageSquareText,
  MessageSquareWarning,
  Pin,
  Radar,
  ScrollText,
  Users,
} from 'lucide-vue-next'
import {
  api,
  notifyIdentityChanged,
  notifyUnconfirmedUpdated,
  type AdminAuditLog,
  type AdminContributor,
  type AdminIPClustersPayload,
  type AdminOverview,
  type AdminUnconfirmedRequestItem,
  type AdminVoteItem,
  type FeedbackItem,
  type GuestbookMessageItem,
} from '../../api/client'
import ContributorMergeDialog from './ContributorMergeDialog.vue'
import { formatTimestamp } from '../../utils/format'

export type CommunitySubTab = 'feedback' | 'requests' | 'guestbook' | 'users' | 'clusters' | 'radar' | 'votes' | 'audit'

const props = defineProps<{
  subTab: CommunitySubTab
  overview: AdminOverview | null
  reloadNonce: number
}>()

const emit = defineEmits<{
  (e: 'update:subTab', val: CommunitySubTab): void
  (e: 'toast', payload: { type: 'ok' | 'err'; text: string }): void
  (e: 'refresh-overview'): void
}>()

const feedbackItems = ref<FeedbackItem[]>([])
const feedbackStatus = ref<'open' | 'resolved' | 'ignored' | 'all'>('open')
const feedbackNoteDrafts = ref<Record<number, string>>({})

const unconfirmedRequests = ref<AdminUnconfirmedRequestItem[]>([])
const unconfirmedReqStatus = ref<'open' | 'claimed' | 'dismissed' | 'covered' | 'all'>('open')
const unconfirmedReqOpenCount = ref(0)

const guestbookMode = ref<'open' | 'readonly' | 'hidden'>('open')
const guestbookItems = ref<GuestbookMessageItem[]>([])
const guestbookReplyDrafts = ref<Record<number, string>>({})

const contributors = ref<AdminContributor[]>([])
const contribQuery = ref('')
const mergeFrom = ref<AdminContributor | null>(null)

function onMerged() {
  mergeFrom.value = null
  emit('refresh-overview')
  emit('toast', { type: 'ok', text: '贡献已合并，旧密钥已停用，操作已记入审计日志' })
  void loadData()
}
const ipClustersData = ref<AdminIPClustersPayload>({ clusters: [], radar: [] })

const votes = ref<AdminVoteItem[]>([])
const auditLogs = ref<AdminAuditLog[]>([])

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

async function loadData() {
  try {
    if (props.subTab === 'feedback') {
      const res = await api.admin.listFeedback(feedbackStatus.value, 150)
      feedbackItems.value = res.items || []
      const noteDrafts: Record<number, string> = {}
      for (const f of feedbackItems.value) {
        noteDrafts[f.id] = f.admin_note || ''
      }
      feedbackNoteDrafts.value = noteDrafts
    } else if (props.subTab === 'requests') {
      const res = await api.admin.listUnconfirmedRequests(unconfirmedReqStatus.value)
      unconfirmedRequests.value = res.items || []
      unconfirmedReqOpenCount.value = res.open_count || 0
    } else if (props.subTab === 'guestbook') {
      const res = await api.admin.listGuestbook(150)
      guestbookMode.value = res.mode
      guestbookItems.value = res.items || []
      const drafts: Record<number, string> = {}
      for (const m of guestbookItems.value) {
        drafts[m.id] = m.admin_reply || ''
      }
      guestbookReplyDrafts.value = drafts
    } else if (props.subTab === 'users') {
      const res = await api.admin.listContributors(contribQuery.value.trim())
      contributors.value = res.items || []
    } else if (props.subTab === 'clusters' || props.subTab === 'radar') {
      ipClustersData.value = await api.admin.listIPClusters()
    } else if (props.subTab === 'votes') {
      const vRes = await api.admin.listVotes()
      votes.value = vRes.items || []
    } else if (props.subTab === 'audit') {
      const aRes = await api.admin.listAuditLogs()
      auditLogs.value = aRes.items || []
    }
  } catch (e: any) {
    emit('toast', { type: 'err', text: e?.message || '加载社区与风控数据失败' })
  }
}

function selectSubTab(next: CommunitySubTab) {
  if (props.subTab === next) {
    void loadData()
  } else {
    emit('update:subTab', next)
  }
}

watch(() => props.subTab, () => {
  void loadData()
})

watch(() => props.reloadNonce, () => {
  void loadData()
})

onMounted(() => {
  void loadData()
})

function feedbackWorkbenchHref(fb: FeedbackItem): string {
  if (!fb.bvid) return ''
  const sp = new URLSearchParams()
  sp.set('fb', String(fb.id))
  if (fb.segment_uuid) {
    if (fb.segment_uuid.startsWith('ai-draft-')) {
      sp.set('draft', fb.segment_uuid.slice('ai-draft-'.length))
    } else {
      sp.set('seg', fb.segment_uuid)
    }
  }
  const targetSec = fb.category === 'wrong_end' && fb.end_time != null ? fb.end_time : fb.start_time
  if (targetSec != null && Number.isFinite(targetSec)) {
    sp.set('t', String(Math.floor(targetSec)))
  }
  return `/workbench/${fb.bvid}?${sp.toString()}`
}

async function updateFeedbackStatus(item: FeedbackItem, status: 'open' | 'resolved' | 'ignored') {
  try {
    const adminNote = (feedbackNoteDrafts.value[item.id] ?? item.admin_note ?? '').trim()
    const updated = await api.admin.patchFeedback(item.id, { status, admin_note: adminNote })
    const idx = feedbackItems.value.findIndex((f) => f.id === updated.id)
    if (idx >= 0) feedbackItems.value[idx] = { ...feedbackItems.value[idx], ...updated }
    emit('refresh-overview')
    emit('toast', {
      type: 'ok',
      text:
        status === 'resolved'
          ? '已保存说明并标为已修正（前台公开展示）'
          : status === 'ignored'
            ? '反馈已忽略（前台已隐藏）'
            : '已重新打开反馈',
    })
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '更新反馈状态失败' })
  }
}

async function saveFeedbackNoteOnly(item: FeedbackItem) {
  try {
    const adminNote = (feedbackNoteDrafts.value[item.id] ?? '').trim()
    const updated = await api.admin.patchFeedback(item.id, { admin_note: adminNote })
    const idx = feedbackItems.value.findIndex((f) => f.id === updated.id)
    if (idx >= 0) feedbackItems.value[idx] = { ...feedbackItems.value[idx], ...updated }
    emit('toast', { type: 'ok', text: adminNote ? '站长公开处理说明已保存' : '已清空处理说明' })
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '保存处理说明失败' })
  }
}

async function dismissCommunityRequest(req: AdminUnconfirmedRequestItem) {
  try {
    await api.admin.dismissUnconfirmedRequest(req.id)
    emit('toast', { type: 'ok', text: `已驳回社区帮认求助 #${req.id}` })
    await loadData()
    notifyUnconfirmedUpdated()
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '驳回失败' })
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
    notifyUnconfirmedUpdated()
    emit('toast', {
      type: 'ok',
      text:
        nextMode === 'open'
          ? '临时留言区已切换为「开放收集」'
          : nextMode === 'readonly'
            ? '临时留言区已切换为「仅展示归档」'
            : '临时留言区已「彻底隐藏入口」',
    })
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '切换留言区状态失败' })
  }
}

async function saveGuestbookReply(item: GuestbookMessageItem) {
  try {
    const replyText = (guestbookReplyDrafts.value[item.id] ?? '').trim()
    const updated = await api.admin.patchGuestbookMessage(item.id, { admin_reply: replyText })
    const idx = guestbookItems.value.findIndex((m) => m.id === item.id)
    if (idx >= 0) guestbookItems.value[idx] = { ...guestbookItems.value[idx], ...updated }
    emit('refresh-overview')
    emit('toast', { type: 'ok', text: replyText ? '站长回复已保存并公开展示' : '已清空站长回复' })
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '保存回复失败' })
  }
}

async function toggleGuestbookField(item: GuestbookMessageItem, field: 'pinned' | 'hidden') {
  try {
    const nextVal = !item[field]
    const updated = await api.admin.patchGuestbookMessage(item.id, { [field]: nextVal })
    const idx = guestbookItems.value.findIndex((m) => m.id === item.id)
    if (idx >= 0) guestbookItems.value[idx] = { ...guestbookItems.value[idx], ...updated }
    emit('refresh-overview')
    emit('toast', {
      type: 'ok',
      text:
        field === 'pinned'
          ? nextVal
            ? '已置顶留言'
            : '已取消置顶'
          : nextVal
            ? '已隐藏留言'
            : '已恢复显示留言',
    })
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '操作失败' })
  }
}

async function deleteGuestbookMsg(item: GuestbookMessageItem) {
  if (!confirm(`确认永久删除留言 #${item.id}？`)) return
  try {
    await api.admin.deleteGuestbookMessage(item.id)
    guestbookItems.value = guestbookItems.value.filter((m) => m.id !== item.id)
    emit('refresh-overview')
    emit('toast', { type: 'ok', text: `已删除留言 #${item.id}` })
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '删除留言失败' })
  }
}

async function updateContributorTrust(c: AdminContributor, select: HTMLSelectElement) {
  const newLevel = Number(select.value)
  select.value = String(c.trust_level)
  if (newLevel === c.trust_level) return
  if (newLevel >= 3 || c.trust_level >= 3) {
    const role = newLevel === 4 ? '站长管理员' : newLevel === 3 ? '观众管理者' : '普通贡献者'
    const effect = newLevel >= 3 ? '可以在前台协作管理。完整后台仍需要本机管理员密钥。' : '将立即撤销协作管理权限。'
    if (!window.confirm(`将 ${c.nickname || '未命名'}（${c.user_id.slice(0, 12)}）调整为 Lv.${newLevel} ${role}？\n${effect}`)) return
  }
  select.disabled = true
  try {
    const updated = await api.admin.patchContributor(c.user_id, { trust_level: newLevel })
    const idx = contributors.value.findIndex((x) => x.user_id === c.user_id)
    if (idx >= 0) contributors.value[idx] = updated
    notifyIdentityChanged()
    emit('toast', { type: 'ok', text: `已将 ${c.nickname || c.user_id.slice(0, 10)} 调整为 Lv.${newLevel}` })
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '修改信任等级失败' })
  } finally {
    select.disabled = false
  }
}

async function toggleShadowban(c: AdminContributor) {
  try {
    const updated = await api.admin.patchContributor(c.user_id, { shadowbanned: !c.shadowbanned })
    const idx = contributors.value.findIndex((x) => x.user_id === c.user_id)
    if (idx >= 0) contributors.value[idx] = updated
    emit('toast', { type: 'ok', text: updated.shadowbanned ? '已开启暗影封禁 (Shadowban)' : '已解除暗影封禁' })
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '操作失败' })
  }
}

async function nukeContributor(c: AdminContributor) {
  const ok = window.confirm(
    `核爆回滚确认：\n将对用户 ${c.nickname || c.user_id.slice(0, 12)} 执行：\n1) 开启暗影封禁\n2) 批量隐藏其提交的全部未锁定切片\n3) 作废其全部投票并重算受影响切片分数\n\n确认执行？`
  )
  if (!ok) return
  try {
    const res = await api.admin.nukeContributor(c.user_id, 'admin_panel_nuke')
    emit('toast', {
      type: 'ok',
      text: `回滚完成：隐藏 ${res.hidden_segments ?? 0} 条切片，作废 ${res.hidden_votes ?? 0} 次投票`,
    })
    emit('refresh-overview')
    await loadData()
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '回滚失败' })
  }
}

async function toggleIPClusterShadowban(ipHash: string, shadowbanned: boolean) {
  const verb = shadowbanned ? '批量影封' : '批量解封'
  if (!window.confirm(`确认对同 IP 哈希 ${ipHash.slice(0, 12)} 下的全部非认证账号执行「${verb}」？`)) return
  try {
    const res = await api.admin.shadowbanIPCluster(ipHash, shadowbanned)
    emit('toast', { type: 'ok', text: `${verb}完成：影响 ${res.affected} 个关联账号` })
    ipClustersData.value = await api.admin.listIPClusters()
    emit('refresh-overview')
  } catch (e: any) {
    emit('toast', { type: 'err', text: e.message || '操作失败' })
  }
}
</script>

<template>
  <div class="space-y-4">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div class="inline-flex flex-wrap rounded-xl bg-slate-900 border border-slate-800 p-1 text-xs gap-0.5">
        <button
          @click="selectSubTab('feedback')"
          class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1.5 cursor-pointer"
          :class="subTab === 'feedback' ? 'bg-amber-500/20 text-amber-200' : 'text-slate-400 hover:text-white'"
        >
          <MessageSquareWarning class="w-3.5 h-3.5" />
          纠错反馈 ({{ overview?.stats?.open_feedback || 0 }})
        </button>
        <button
          @click="selectSubTab('requests')"
          class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1.5 cursor-pointer"
          :class="subTab === 'requests' ? 'bg-violet-500/20 text-violet-200' : 'text-slate-400 hover:text-white'"
        >
          帮认求助 ({{ unconfirmedReqOpenCount }})
        </button>
        <button
          @click="selectSubTab('guestbook')"
          class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1.5 cursor-pointer"
          :class="subTab === 'guestbook' ? 'bg-emerald-500/20 text-emerald-200' : 'text-slate-400 hover:text-white'"
        >
          <MessageSquareText class="w-3.5 h-3.5" />
          临时留言 ({{ overview?.stats?.guestbook_unreplied || 0 }})
        </button>
        <button
          @click="selectSubTab('users')"
          class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1.5 cursor-pointer"
          :class="subTab === 'users' ? 'bg-rose-500/20 text-rose-200' : 'text-slate-400 hover:text-white'"
        >
          <Users class="w-3.5 h-3.5" /> 贡献者
        </button>
        <button
          @click="selectSubTab('clusters')"
          class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1 cursor-pointer"
          :class="subTab === 'clusters' ? 'bg-amber-500/20 text-amber-200' : 'text-slate-400 hover:text-white'"
        >
          IP 团伙
        </button>
        <button
          @click="selectSubTab('radar')"
          class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1 cursor-pointer"
          :class="subTab === 'radar' ? 'bg-rose-500/20 text-rose-200' : 'text-slate-400 hover:text-white'"
        >
          <Radar class="w-3.5 h-3.5" /> 异常雷达
        </button>
        <button
          @click="selectSubTab('votes')"
          class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1 cursor-pointer"
          :class="subTab === 'votes' ? 'bg-sky-500/20 text-sky-200' : 'text-slate-400 hover:text-white'"
        >
          投票明细
        </button>
        <button
          @click="selectSubTab('audit')"
          class="px-3 py-1.5 rounded-lg font-medium inline-flex items-center gap-1 cursor-pointer"
          :class="subTab === 'audit' ? 'bg-amber-500/20 text-amber-200' : 'text-slate-400 hover:text-white'"
        >
          <ScrollText class="w-3.5 h-3.5" /> 操作审计
        </button>
      </div>

      <select
        v-if="subTab === 'feedback'"
        v-model="feedbackStatus"
        @change="loadData"
        class="px-3 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-xs text-slate-200"
      >
        <option value="open">待处理</option>
        <option value="resolved">已处理</option>
        <option value="ignored">已忽略</option>
        <option value="all">全部反馈</option>
      </select>

      <select
        v-else-if="subTab === 'requests'"
        v-model="unconfirmedReqStatus"
        @change="loadData"
        class="px-3 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-xs text-slate-200"
      >
        <option value="open">待认领</option>
        <option value="claimed">已被认领</option>
        <option value="covered">已被覆盖</option>
        <option value="dismissed">已驳回</option>
        <option value="all">全部求助</option>
      </select>

      <div v-else-if="subTab === 'guestbook'" class="flex items-center gap-1.5 text-xs">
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
        v-else-if="subTab === 'users'"
        v-model="contribQuery"
        placeholder="搜昵称 / UserID / IP Hash..."
        class="px-3 py-1.5 rounded-lg bg-slate-900 border border-slate-800 text-xs text-white w-56"
      />
    </div>

    <!-- 子视图 1：反馈列表 -->
    <div v-if="subTab === 'feedback'" class="space-y-3">
      <div v-if="feedbackItems.length === 0" class="rounded-2xl bg-slate-900 border border-slate-800 p-10 text-center text-sm text-slate-400">
        当前筛选下无用户反馈。
      </div>
      <div v-for="fb in feedbackItems" :key="fb.id" class="rounded-2xl bg-slate-900 border border-slate-800 p-4 space-y-2.5">
        <div v-if="fb.escalation_note && fb.status === 'open'" class="rounded-lg bg-teal-500/10 p-3 text-sm text-teal-200 break-words">
          <strong class="mr-2">协作管理转交 · 仅站长可见</strong>{{ fb.escalation_note }}
        </div>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex flex-wrap items-center gap-2 text-xs">
            <FeedbackBadge :category="fb.category" context="report" />
            <span
              v-if="(fb.agree_count || 0) > 0"
              class="px-2 py-0.5 rounded bg-sky-500/20 text-sky-300 font-semibold"
            >
              👍 同感 {{ fb.agree_count }}
            </span>
            <span class="font-mono text-sky-300">{{ fb.session_date || `#${fb.session_id}` }}</span>
            <span
              v-if="fb.game_name"
              class="px-2 py-0.5 rounded bg-slate-800 border border-slate-700 text-slate-100 font-medium"
            >
              {{ fb.game_name }}
            </span>
            <span
              v-if="fb.start_time != null && fb.end_time != null"
              class="font-mono text-[11px] text-emerald-300/90"
            >
              {{ formatTimestamp(fb.start_time) }}~{{ formatTimestamp(fb.end_time) }}
            </span>
            <a
              v-if="fb.bvid"
              :href="feedbackWorkbenchHref(fb)"
              target="_blank"
              class="px-2 py-0.5 rounded bg-sky-500/15 hover:bg-sky-500/25 border border-sky-400/35 text-sky-300 font-medium inline-flex items-center gap-1 transition"
              title="带着该纠错上下文精准定位到工作台对应片段"
            >
              定位工作台 ({{ fb.bvid }}) <ExternalLink class="w-3 h-3" />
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

    <!-- 子视图 1.5：社区发布/打回的帮认求助审核 -->
    <div v-else-if="subTab === 'requests'" class="space-y-3">
      <div v-if="unconfirmedRequests.length === 0" class="rounded-2xl bg-slate-900 border border-slate-800 p-10 text-center text-sm text-slate-400">
        当前筛选下无社区帮认求助记录。
      </div>
      <div
        v-for="ur in unconfirmedRequests"
        :key="ur.id"
        class="rounded-2xl bg-slate-900 border border-slate-800 p-4 flex flex-col sm:flex-row gap-4 items-start justify-between"
      >
        <div class="flex gap-3.5 min-w-0 flex-1">
          <img
            v-if="ur.thumb_url"
            :src="ur.thumb_url"
            class="w-36 aspect-video rounded-xl object-cover border border-slate-700 shrink-0"
            alt="预览"
          />
          <div class="space-y-1.5 min-w-0 flex-1 text-xs">
            <div class="flex flex-wrap items-center gap-2">
              <span
                class="px-2 py-0.5 rounded font-semibold"
                :class="ur.source_kind === 'returned' ? 'bg-fuchsia-500/20 text-fuchsia-200' : 'bg-violet-500/20 text-violet-200'"
              >
                {{ ur.source_kind === 'returned' ? '↩️ 打回重认' : '🙋 观众求助' }}
              </span>
              <span class="font-mono text-sky-300">{{ ur.stream_date || `#${ur.session_id}` }}</span>
              <span class="font-mono text-emerald-300">
                {{ formatTimestamp(ur.start_time) }}~{{ formatTimestamp(ur.end_time) }}
              </span>
              <span class="px-1.5 py-0.5 rounded bg-slate-800 text-slate-300 font-mono text-[11px]">
                {{ ur.status }}
              </span>
              <a
                v-if="ur.bvid"
                :href="`/workbench/${encodeURIComponent(ur.bvid)}?t=${Math.round(ur.start_time)}`"
                target="_blank"
                class="text-sky-400 hover:underline inline-flex items-center gap-0.5"
              >
                工作台 <ExternalLink class="w-3 h-3" />
              </a>
            </div>
            <div class="text-slate-200 font-medium truncate">{{ ur.session_title || ur.bvid }}</div>
            <p v-if="ur.clue_note" class="text-slate-300 whitespace-pre-wrap">{{ ur.clue_note }}</p>
            <div class="text-[11px] text-slate-500 flex flex-wrap items-center gap-2">
              <span>发布人：{{ ur.nickname || ur.submitter_id?.slice(0, 10) || '热心观众' }}</span>
              <span>· {{ new Date(ur.created_at).toLocaleString() }}</span>
              <span v-if="ur.claimed_game_name" class="text-emerald-300 font-semibold">
                · 已认领为《{{ ur.claimed_game_name }}》
              </span>
            </div>
          </div>
        </div>
        <div class="flex items-center gap-2 shrink-0 text-xs">
          <button
            v-if="ur.status === 'open'"
            @click="dismissCommunityRequest(ur)"
            class="px-3 py-1.5 rounded-lg bg-rose-600/80 hover:bg-rose-500 text-white font-semibold cursor-pointer"
          >
            驳回 / 隐藏
          </button>
        </div>
      </div>
    </div>

    <!-- 子视图 2：临时留言列表 -->
    <div v-else-if="subTab === 'guestbook'" class="space-y-3">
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
    <div v-else-if="subTab === 'users'" class="rounded-2xl bg-slate-900 border border-slate-800 overflow-hidden">
      <ContributorMergeDialog v-if="mergeFrom" :source="mergeFrom" :users="contributors"
        @close="mergeFrom = null" @merged="onMerged" />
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
                  @change="updateContributorTrust(c, $event.target as HTMLSelectElement)"
                  class="px-2 py-1 rounded bg-slate-950 border border-slate-700 text-xs text-slate-200"
                >
                  <option :value="0">Lv.0 新手沙盒</option>
                  <option :value="1">Lv.1 常规贡献者</option>
                  <option :value="2">Lv.2 认证协作者</option>
                  <option :value="3">Lv.3 观众管理者</option>
                  <option :value="4">Lv.4 站长管理员</option>
                </select>
              </td>
              <td class="px-4 py-2.5 font-mono text-slate-300">
                {{ c.total_segments }} 段 · {{ c.total_votes }} 票 · {{ c.reputation }} 分
              </td>
              <td class="px-4 py-2.5 font-mono text-[11px] text-slate-500">{{ c.last_ip_hash ? c.last_ip_hash.slice(0, 12) : '-' }}</td>
              <td class="px-4 py-2.5 text-right space-x-1.5">
                <button v-if="!c.shadowbanned && c.trust_level < 3" @click="mergeFrom = c"
                  class="px-2.5 py-1 rounded bg-sky-500/10 text-sky-300 hover:bg-sky-500/20 cursor-pointer">
                  合并至…
                </button>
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
    <div v-else-if="subTab === 'clusters'" class="space-y-3">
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
    <div v-else-if="subTab === 'radar'" class="space-y-3">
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

    <!-- 子视图 6：最近用户投票明细 -->
    <div v-else-if="subTab === 'votes'" class="rounded-2xl bg-slate-900 border border-slate-800 overflow-hidden">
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

    <!-- 子视图 7：管理员操作审计日志 -->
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
</template>
