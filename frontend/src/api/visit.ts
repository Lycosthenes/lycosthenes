import { canReportVisit } from '../utils/visitPrivacy'

type ReplayKind = 'replay_open' | 'version_select'
type Visit =
  | { event_kind: 'game_open'; game_id: number }
  | { event_kind: ReplayKind; session_id: number; variant: 'official' | 'clean' | 'danmaku' }

// 局域网 HTTP 页面可能没有 randomUUID，仍使用浏览器加密随机源生成一次性 UUID v4。
function eventID() {
  if (crypto.randomUUID) return crypto.randomUUID()
  const bytes = crypto.getRandomValues(new Uint8Array(16))
  bytes[6] = (bytes[6] & 0x0f) | 0x40
  bytes[8] = (bytes[8] & 0x3f) | 0x80
  const hex = Array.from(bytes, b => b.toString(16).padStart(2, '0')).join('')
  return [hex.slice(0, 8), hex.slice(8, 12), hex.slice(12, 16), hex.slice(16, 20), hex.slice(20)].join('-')
}

// 独立发送，避免公共请求封装附加身份信息。不上报历史记录，也不缓存或重试。
function sendVisit(event: Visit) {
  try {
    if (!canReportVisit()) return
    void fetch('/api/v1/telemetry/visits', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', 'X-Lyco-Client': 'web' },
      credentials: 'omit',
      referrerPolicy: 'no-referrer',
      keepalive: true,
      body: JSON.stringify({ event_id: eventID(), ...event }),
    }).catch(() => {})
  } catch {
    // 隐私设置或浏览器能力不可用时直接跳过，不影响观看。
  }
}

export function reportGameOpen(gameId: number) {
  if (Number.isSafeInteger(gameId) && gameId > 0) {
    sendVisit({ event_kind: 'game_open', game_id: gameId })
  }
}

export function reportReplay(
  kind: ReplayKind,
  sessionId: number,
  source: { source_type?: string; variant?: string },
) {
  if (!Number.isSafeInteger(sessionId) || sessionId <= 0) return
  const { variant, source_type } = source
  // 旧数据的展示标签可能使用默认版本，计数只用服务端明确返回且与来源一致的版本。
  if (variant !== 'official' && variant !== 'clean' && variant !== 'danmaku') return
  if (source_type !== (variant === 'official' ? 'official' : 'third_party')) return
  sendVisit({ event_kind: kind, session_id: sessionId, variant })
}
