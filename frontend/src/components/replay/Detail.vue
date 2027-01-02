<script setup lang="ts">
import { reportReplay } from '../../api/visit'
import type { StreamSession, VideoItem } from '../../api/sessions'
import type { ReplayFilters } from '../../api/replay'
import { computed, ref } from 'vue'
import {
  Play,
  ArrowUpRight,
  CalendarDays,
  Clock3,
  Scissors,
  Copy,
  Aperture,
  TvMinimalPlay,
  MessagesSquare,
  ChevronRight,
  Sparkles,
  ExternalLink,
} from 'lucide-vue-next'
import { formatTimestamp as duration, proxiedBiliImage } from '../../utils/format'
import { buildBiliSpaceLink, buildBiliVideoLink, getBiliLinkTarget } from '../../utils/biliLink'
import { sessionTitle, dateLabel, statusInfo, slotLabel, workbench, mainVideo, replayDuration } from './labels'
import Cover from './Cover.vue'
import PartCheck from './PartCheck.vue'
const { s, image, local, tiny, issue, variant, seconds } = defineProps<
  ReplayFilters & { s: StreamSession; image?: string; local: boolean; tiny: boolean }
>()
const emit = defineEmits<{ toast: [message: string]; 'open-game': [id: number] }>()
function visit(v: VideoItem, kind: 'replay_open' | 'version_select' = 'version_select') {
  if (!local) reportReplay(kind, s.id, v, 'videos')
}
const primary = computed(() => mainVideo(s))
const broadcasts = computed(() =>
  (s.report?.broadcasts || []).map((b) => ({
    ...b,
    sources: b.sources.flatMap(({ bvid, from, to }) => {
      const video = s.videos.find((v) => v.bvid === bvid)
      if (!video) return []
      const pages = from === to ? `P${from}` : `P${from}–P${to}`
      return [{ ...video, page: from, pages }]
    }),
  })),
)
const official = computed(() => s.videos.filter((v) => v.source_type === 'official'))
const showOriginal = ref(false)
const target = getBiliLinkTarget()
function sourceLabel(v: VideoItem) {
  if (s.report?.excluded?.includes(v.bvid)) return '跨日合集'
  if (v.source_type !== 'official') return v.variant === 'clean' ? '纯净版' : '弹幕版'
  if (official.value.length === 1) return '官方回放'
  return '官方 · ' + (v.title?.match(/\d{1,2}点场/)?.[0] || '第 ' + (official.value.indexOf(v) + 1) + ' 段')
}
function offset(v: VideoItem) {
  const t = Math.abs(Math.round(v.offset_sec))
  return (v.offset_sec >= 0 ? '+' : '−') + (t < 120 ? t + 's' : duration(t))
}
async function copy(v: VideoItem) {
  try {
    await navigator.clipboard.writeText(v.bvid)
    emit('toast', '已复制 ' + v.bvid)
  } catch {
    window.prompt('复制 BV 号', v.bvid)
  }
}
</script>

<template>
  <section class="detail-card">
    <div class="hero" :style="{ '--h': ((s.id * 23) % 160) + 174 }">
      <Cover :s="s" :image="image" hero />
      <div class="hero-inner">
        <div class="when">
          <CalendarDays />{{ dateLabel(s, true) }} <span v-if="slotLabel(s)">{{ slotLabel(s) }}</span><i /><Clock3 />{{
            duration(replayDuration(s))
          }}
        </div>
        <h2 :title="primary.title">{{ sessionTitle(s) }}</h2>
        <a
          class="watch"
          :href="buildBiliVideoLink(primary)"
          @click="visit(primary, 'replay_open')"
          referrerpolicy="no-referrer"
          :target="target"
          rel="noopener noreferrer"
          :title="primary.title"
          ><Play fill="currentColor" />{{ broadcasts.length ? '从第一场观看' : '去 B 站观看' }}<ArrowUpRight
        /></a>
      </div>
    </div>
    <div class="detail-body">
      <section v-if="broadcasts.length" class="broadcasts" aria-label="分场播放">
        <div class="sources-title">
          <h3>分场播放</h3>
          <span>总时长已扣除场间间隔</span>
        </div>
        <div v-for="(b, index) in broadcasts" :key="b.start" class="broadcast">
          <div class="broadcast-time">
            <strong>{{ b.clock || `第 ${index + 1} 场` }}</strong>
            <span>时长 {{ duration(b.end - b.start) }}</span>
          </div>
          <div class="broadcast-links">
            <a
              v-for="v in b.sources"
              :key="v.bvid + '-' + v.page"
              :class="v.variant"
              :href="buildBiliVideoLink(v)"
              @click="visit(v)"
              referrerpolicy="no-referrer"
              :target="target"
              rel="noopener noreferrer"
              :title="v.title + ' · ' + v.pages"
            >
              {{ v.source_type === 'official' ? '官方' : sourceLabel(v) }}
              <span>{{ v.pages }}</span>
            </a>
          </div>
        </div>
      </section>
      <PartCheck v-if="!local && s.report" :s="s" :issue="issue" :variant="variant" :seconds="seconds" />
      <div v-if="s.games?.length" class="games">
        <button
          v-for="g in s.games"
          :key="g.id"
          class="game"
          type="button"
          @click="emit('open-game', g.id)"
          :title="'查看「' + g.name + '」的场次'"
        >
          <img
            v-if="g.header_image"
            :src="g.header_image"
            @error="($event.target as HTMLImageElement).hidden = true"
            alt=""
          /><i v-else :style="{ background: g.color }" />
          <span>{{ g.name }}</span>
        </button>
      </div>
      <div class="sources-title">
        <h3>
          播放来源 <small>{{ s.videos.length }}</small>
        </h3>
        <span class="status" :class="statusInfo(s)[1]" :title="s.completeness_detail"><i />{{ statusInfo(s)[0] }}</span>
      </div>

      <p v-if="broadcasts.length" class="note">下方保留完整投稿，时间轴包含场间间隔。</p>
      <div class="sources">
        <div class="src-row" v-for="v in s.videos" :key="v.bvid" :class="v.variant || v.source_type">
          <a
            :href="buildBiliVideoLink(v)"
            @click="visit(v)"
            referrerpolicy="no-referrer"
            class="version"
            :target="target"
            rel="noopener noreferrer"
            :title="v.title"
          >
            <span class="version-icon"
              ><TvMinimalPlay v-if="v.source_type === 'official'" /><Aperture
                v-else-if="v.variant === 'clean'" /><MessagesSquare v-else
            /></span>
            <strong>{{ sourceLabel(v) }}</strong>
          </a>
          <a
            v-if="buildBiliSpaceLink(v.owner_mid, v.owner_name)"
            class="owner"
            :href="buildBiliSpaceLink(v.owner_mid, v.owner_name)"
            target="_blank"
            rel="noopener noreferrer"
            :title="'前往 ' + v.owner_name + ' 的主页'"
            >{{ v.owner_name }}</a
          >
          <span v-else class="owner">{{ v.owner_name }}</span>
          <span class="parts">{{ v.parts_count || v.parts?.length || 1 }}P</span>
          <span class="timing">{{ duration(v.duration) }}</span>
          <span class="code">
            <a
              :href="buildBiliVideoLink(v)"
              @click="visit(v)"
              referrerpolicy="no-referrer"
              :target="target"
              rel="noopener noreferrer"
              :title="v.title"
              >{{ v.bvid }}</a
            >
            <button aria-label="复制 BV 号" class="icon" @click="copy(v)" title="复制 BV 号"><Copy /></button>
          </span>
          <a
            class="launch"
            :href="buildBiliVideoLink(v)"
            @click="visit(v)"
            referrerpolicy="no-referrer"
            :target="target"
            rel="noopener noreferrer"
            :aria-label="'前往 B 站观看' + sourceLabel(v)"
            :title="v.title"
            ><ArrowUpRight
          /></a>
          <div v-if="v.sync_status === 'updating' || v.offset_sec || s.report?.excluded?.includes(v.bvid)" class="sync-line">
            <span v-if="s.report?.excluded?.includes(v.bvid)">跨日合集不参与本日对比</span>
            <span v-if="v.sync_status === 'updating'">追更中</span
            ><span v-if="v.offset_sec">时间偏移 {{ offset(v) }}</span>
          </div>
        </div>
      </div>
      <div class="contribute">
        <span
          ><Scissors />{{
            s.segment_count ? '已收录 ' + s.segment_count + ' 段切片' : tiny ? '暂未收录游戏切片' : '待打标'
          }}</span
        >
        <span class="draft" v-if="!tiny && s.ai_draft_count"><Sparkles />{{ s.ai_draft_count }} 段 AI 草稿</span>
        <RouterLink v-if="!tiny" :to="workbench(s)"
          >{{ s.ai_draft_count ? '审核 AI 草稿' : '打标 / 对齐' }}<ChevronRight
        /></RouterLink>
      </div>
      <details class="original" @toggle="showOriginal = ($event.target as HTMLDetailsElement).open">
        <summary>查看原视频封面与完整标题</summary>
        <div v-for="v in s.videos" :key="v.bvid">
          <img
            v-if="showOriginal && v.cover"
            :src="proxiedBiliImage(v.cover)"
            alt="原封面"
            loading="lazy"
            referrerpolicy="no-referrer"
          />
          <a
            :href="buildBiliVideoLink(v)"
            @click="visit(v)"
            referrerpolicy="no-referrer"
            :target="target"
            rel="noopener noreferrer"
            >{{ v.title }} <ExternalLink
          /></a>
        </div>
      </details>
    </div>
  </section>
</template>
