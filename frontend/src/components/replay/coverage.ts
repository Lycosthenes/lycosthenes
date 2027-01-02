import type { ReplayEvent, ReplayIssue, ReplayVersion, ReplayReport, ReplayPeer } from '../../api/replay'

export const versions = { official: '官方', clean: '纯净版', danmaku: '弹幕版' }
export const types = {
  all: '全部差异',
  whole: '疑似缺整 P',
  head: '开头较晚',
  middle: '中间空档',
  tail: '结尾较早',
  shared: '共同空档',
  holes: 'P 号不连续',
  official: '缺官方',
  third: '缺第三方',
  clean: '无纯净版',
  danmaku: '无弹幕版',
}
export const sourceChecks: ReplayIssue[] = ['official', 'third', 'clean', 'danmaku']
export const timeChecks: ReplayIssue[] = ['all', 'whole', 'head', 'middle', 'tail', 'shared', 'holes']

// Put the selected discrepancy first without hiding the remaining events
// in the same session. The snapshot itself is shared by all filter levels.
export function picks(
  report: ReplayReport | undefined,
  issue: ReplayIssue | '',
  key: ReplayVersion | '',
  seconds: number,
) {
  const events = (report?.events || []).filter((e) => e.type === 'holes' || e.seconds >= seconds)
  const first = events.filter((e) => {
    if (key && (e.type === 'shared' || !e.keys.includes(key))) return false
    if (issue === 'whole') return !!e.peer
    return !issue || issue === 'all' || issue === e.type
  })
  return [...first, ...events.filter((e) => !first.includes(e))]
}

export function eventLabel(e: ReplayEvent, key: ReplayVersion | '' = '') {
  if (e.peer) return versions[e.keys[0]] + ' · 疑似缺 ' + e.peer.pages.length + ' P'
  if (e.type === 'shared') return '各版共同空档'
  const name = key && e.keys.includes(key) ? versions[key] : e.keys.map((k) => versions[k]).join('、')
  return name + ' · ' + types[e.type]
}

function peerLabel(peer: ReplayPeer) {
  const pages = peer.pages
  const consecutive = pages.every((n, i) => n === pages[0] + i)
  const label =
    consecutive && pages.length > 1 ? 'P' + pages[0] + '–P' + pages.at(-1) : pages.map((n) => 'P' + n).join('、')
  return versions[peer.key] + ' ' + label
}

export function pageLabel(item: ReplayEvent) {
  if (item.type === 'shared') return '各版本在这段时间均无录像，可能是同日两场直播之间的间隔、休息或断播。'
  if (item.type === 'holes')
    return (
      item.bvid +
      ' 的分 P 目录未列出 P' +
      item.from +
      (item.to !== item.from ? '–P' + item.to : '') +
      '，需核实上游目录。'
    )
  const rows = (item.bounds || []).map(({ key, before, after }) => {
    const name = versions[key]
    if (!before) return name + '从 P' + after?.page + ' 开始，起点晚于其他版本'
    if (!after) return name + '的最后一段为 P' + before.page
    return (
      name +
      (before.bvid === after.bvid
        ? ' P' + before.page + ' 与 P' + after.page + ' 之间有空档'
        : '前后两条 BV 之间有空档')
    )
  })
  return rows.join('，') + (item.peer ? '，该时段包含' + peerLabel(item.peer) + ' 的全部内容。' : '。')
}

export function lengthText(seconds: number) {
  const h = Math.floor(seconds / 3600),
    m = Math.floor((seconds % 3600) / 60),
    s = seconds % 60
  return (h ? h + ' 小时 ' : '') + (m ? m + ' 分 ' : '') + (s ? s + ' 秒' : '') || '0 秒'
}
