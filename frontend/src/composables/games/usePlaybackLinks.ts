import { computed } from 'vue'
import type { GameAppearance } from '../../api/client'
import { useSiteStore } from '../../stores/appStore'
import { formatTimestamp } from '../../utils/format'
import type { ExactWatchProgress } from '../../utils/watchHistory'
import { makeSourceHref, orderSources, type PlaybackSource } from './gameTimeline'

function sourceEditionLabel(src: PlaybackSource): string {
  if (src.source_type === 'official') return '官方回放'
  return src.variant === 'danmaku' ? '弹幕版' : '纯净版'
}

export function usePlaybackLinks(props: { appearance: GameAppearance; exact?: ExactWatchProgress | null }) {
  const { siteInfo } = useSiteStore()
  return computed(() =>
    orderSources(props.appearance.sources).map((source) => {
      const exact = props.exact?.bvid === source.bvid ? props.exact : null
      const owner = source.owner_name?.trim()
      const remark = sourceRemark(source)
      const edition = sourceEditionLabel(source)
      const details = [...new Set([owner, remark, edition].filter(Boolean))].join(' · ')
      return {
        source, edition,
        label: remark || owner || edition,
        title: `${details} · ${source.bvid} P${source.page || 1} ${formatTimestamp(source.local_start || 0)}`,
        href: makeSourceHref(source, exact ? { overrideStartSec: exact.sec } : undefined),
        labelTime: exact ? exact.sec : source.local_start || 0,
      }
    })
  )

  function sourceRemark(src: PlaybackSource): string {
    const site = siteInfo.value
    if (src.source_type === 'official') return site?.official_remark?.trim() || ''
    if (!src.owner_mid || src.owner_mid <= 0) return ''
    return site?.backup_sources?.find((entry) => entry.mid === src.owner_mid)?.remark?.trim() || ''
  }
}
