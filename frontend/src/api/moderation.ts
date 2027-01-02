import { request } from './http'

export interface ReviewSegment {
  uuid: string
  game: string
  sub_tag?: string
  start: number
  end: number
  locked: boolean
}
export interface ReviewTask {
  id: number
  session_id: number
  bvid?: string
  date?: string
  category: string
  message: string
  agreements: number
  state: 'open' | 'busy' | 'mine' | 'escalated'
  until?: string
  current?: ReviewSegment
  proposal?: ReviewSegment
  can_resolve: boolean
  revision: string
}
export interface ReviewConflict {
  session_id: number
  date: string
  bvid?: string
  reason: string
  overlap: number
  segments: ReviewSegment[]
}
export interface ReviewEvent {
  action: string
  target_id: string
  created_at: string
}
export type ReviewAction = 'assign' | 'release' | 'resolve' | 'escalate'

const base = '/api/v1/moderation/'
function scoped<T>(path: string, session: string, body?: object) {
  return request<T>(base + path, {
    headers: { 'X-Moderation-Session': session },
    ...(body ? { method: 'POST', body: JSON.stringify(body) } : {}),
  })
}

export const moderation = {
  start: () => request<{session: string; expires_at: string}>(base + 'session', {
    method: 'POST', body: JSON.stringify({ confirm: true }),
  }),
  exit: (session: string) => scoped('exit', session, {}),
  tasks: (session: string, page: number) => scoped<{ items: ReviewTask[]; more: boolean }>('tasks?page=' + page, session),
  conflicts: (session: string) => scoped<{ items: ReviewConflict[] }>('conflicts', session),
  history: (session: string) => scoped<{ items: ReviewEvent[] }>('history', session),
  act: (session: string, task: ReviewTask, action: ReviewAction, reason?: string) =>
    scoped('feedback/' + task.id + '/' + action, session, { revision: task.revision, reason }),
}
