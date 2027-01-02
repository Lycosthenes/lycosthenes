import type { StreamSession, VideoItem } from '../api/sessions'

export function formatUpdatingSession(sess: Pick<StreamSession, 'completeness_override'> & {
  videos: Pick<VideoItem, 'sync_status'>[]
}): string {
  if (sess.completeness_override === 'force_updating') return '管理员指定追更'
  if (sess.videos.some(video => video.sync_status === 'updating')) return '正在追更分 P'
  return '等待第三方录播'
}

export function formatTimestamp(sec: number): string {
  const total = Math.max(0, Math.floor(sec))
  const h = Math.floor(total / 3600)
  const m = Math.floor((total % 3600) / 60)
  const s = total % 60
  const pad = (n: number) => String(n).padStart(2, '0')
  return h > 0 ? `${pad(h)}:${pad(m)}:${pad(s)}` : `${pad(m)}:${pad(s)}`
}

export function formatHours(sec: number): string {
  if (!sec || sec <= 0) return '0 分钟'
  if (sec < 3600) {
    return `${Math.max(1, Math.round(sec / 60))} 分钟`
  }
  return `${(sec / 3600).toFixed(1)} 小时`
}

export function formatDate(iso?: string): string {
  if (!iso) return ''
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return iso
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}

/**
 * 将 B 站封面 / 缩略图 URL 规范化为浏览器直连 HTTPS CDN（零服务器中转流量）。
 * 页面已在 index.html 中设置 <meta name="referrer" content="no-referrer" />，
 * 实测 i0/i1/i2.hdslb.com 与 bimp.hdslb.com 无鉴权过期参数，可直接 HTTP 200 加载。
 */
export function proxiedBiliImage(raw?: string): string {
  if (!raw) return ''
  const trimmed = raw.trim()
  if (trimmed.startsWith('/api/v1/proxy/image?url=')) {
    try {
      const inner = decodeURIComponent(trimmed.slice('/api/v1/proxy/image?url='.length))
      return proxiedBiliImage(inner)
    } catch {
      return trimmed
    }
  }
  if (trimmed.startsWith('//')) return `https:${trimmed}`
  if (trimmed.startsWith('http://')) return `https://${trimmed.slice('http://'.length)}`
  return trimmed
}
