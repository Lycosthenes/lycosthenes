export type ReplayVersion = 'official' | 'clean' | 'danmaku'
export type MissingSource = ReplayVersion | 'third'
export type ReplayGap = 'head' | 'middle' | 'tail' | 'shared' | 'holes'
export type ReplayIssue = MissingSource | ReplayGap | 'all' | 'whole'

interface ReplayPage {
  bvid: string
  page: number
}

export interface ReplayJump extends ReplayPage {
  key: ReplayVersion
  start_sec: number
  until: number
}

export interface ReplayPeer {
  key: ReplayVersion
  bvid: string
  pages: number[]
  matched: number
}

export interface ReplayEvent {
  type: ReplayGap
  keys: ReplayVersion[]
  start: number
  end: number
  seconds: number
  bounds?: { key: ReplayVersion; before?: ReplayPage; after?: ReplayPage }[]
  peer?: ReplayPeer
  alternatives?: ReplayJump[]
  bvid?: string
  from?: number
  to?: number
}

export interface ReplayReport {
  valid: boolean
  waiting: boolean
  broadcasts?: {
    start: number
    end: number
    clock: string
    sources: { bvid: string; from: number; to: number }[]
  }[]
  excluded?: string[]
  review?: boolean
  missing?: MissingSource[]
  events?: ReplayEvent[]
  tracks?: { key: ReplayVersion; ranges: { start: number; end: number }[] }[]
  begin: number
  finish: number
}

export interface ReplayFilters {
  issue: ReplayIssue | ''
  variant: ReplayVersion | ''
  seconds: number
}

export type ReplayCounts = Partial<Record<ReplayIssue, number>>
