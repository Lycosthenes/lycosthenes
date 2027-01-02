<script setup lang="ts">
import { ExternalLink } from 'lucide-vue-next'
import type { UnifiedTimelineFrame, VideoItem } from '../../api/client'
import { formatTimestamp } from '../../utils/format'
import { buildBiliSpaceLink, buildBiliVideoLink, getBiliLinkTarget } from '../../utils/biliLink'

defineProps<{ frame: UnifiedTimelineFrame; video: VideoItem }>()
const emit = defineEmits<{ close: [] }>()
const biliTarget = getBiliLinkTarget()
</script>

<template>
  <div class="rounded-2xl bg-slate-900 border border-slate-800 overflow-hidden">
    <div class="px-4 py-2 bg-slate-950 flex flex-wrap items-center justify-between gap-2 text-xs">
      <div class="flex flex-wrap items-center gap-x-2.5 gap-y-1 text-slate-300">
        <span>
          精细秒数播放器 · 已定位至
          <strong class="text-sky-400 font-mono">
            <template v-if="frame.source_label">{{ frame.source_label }} · </template>P{{ frame.page }} {{ formatTimestamp(frame.local_ts) }}
          </strong>
        </span>
        <span class="text-slate-700">|</span>
        <span class="inline-flex items-center gap-1 text-[11px] text-slate-400">
          <span>{{ video.source_type === 'third_party' ? '第三方录播来源：' : '官方回放：' }}</span>
          <a
            v-if="buildBiliSpaceLink(video.owner_mid, video.owner_name)"
            :href="buildBiliSpaceLink(video.owner_mid, video.owner_name)"
            target="_blank"
            rel="noopener noreferrer"
            referrerpolicy="no-referrer"
            class="text-sky-300 hover:text-sky-200 hover:underline inline-flex items-center gap-0.5 font-medium"
          >
            <span>UP {{ video.owner_name }}</span>
            <ExternalLink class="w-3 h-3 opacity-75" />
          </a>
          <span v-else class="text-slate-200">UP {{ video.owner_name }}</span>
        </span>
        <a
          :href="buildBiliVideoLink({ bvid: frame.bvid || video.bvid, aid: frame.aid ?? video.aid, cid: frame.cid, page: frame.page, startSec: frame.local_ts })"
          :target="biliTarget"
          rel="noopener noreferrer"
          referrerpolicy="no-referrer"
          class="text-[11px] text-slate-400 hover:text-sky-300 inline-flex items-center gap-0.5"
        >
          <span>在 B站打开原视频</span>
          <ExternalLink class="w-3 h-3 opacity-75" />
        </a>
      </div>
      <button @click="emit('close')" class="text-slate-400 hover:text-white cursor-pointer">收起播放器</button>
    </div>
    <iframe
      title="精细秒数播放器"
      :src="`https://player.bilibili.com/player.html?bvid=${frame.bvid || video.bvid}&cid=${frame.cid}&page=${frame.page}&t=${frame.local_ts}&autoplay=1`"
      class="w-full aspect-video border-0"
      allowfullscreen
    />
  </div>
</template>
