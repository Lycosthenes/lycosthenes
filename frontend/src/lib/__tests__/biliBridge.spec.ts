import { describe, expect, it } from 'vitest'
import { classifyVariant } from '../biliBridge'

describe('local replay variants', () => {
  const room = '九十秒延迟比赛没看弹幕不吵架'

  it('keeps explicit clean recordings separate from embedded danmaku', () => {
    const parts = [room, room, '派对游戏']
    expect(classifyVariant('third_party', '（无弹幕纯净流）261226', 'default_danmaku', parts)).toBe('clean')
    expect(classifyVariant('third_party', '（无弹幕版）', 'default_clean', [room + '-弹幕版'])).toBe('clean')
    expect(classifyVariant('third_party', '（直播弹幕SC内压）261226', 'default_clean')).toBe('danmaku')
    expect(classifyVariant('official', room, 'default_clean', parts)).toBe('official')
  })

  it('counts version labels, not mentions of chat in a room title', () => {
    expect(classifyVariant('third_party', room, 'default_clean', [room, room + '-弹幕版', room])).toBe('clean')
    for (const label of [
      '回放-弹幕版',
      '回放（带弹幕版）',
      '弹幕版P1：20180224_171902',
      '弹幕版P2切割（2/2-1）：20180224_184214_bilibili',
      '弹幕版P4全:20180218_013035_bilibili',
    ]) {
      expect(classifyVariant('third_party', room, 'default_clean', [room, label])).toBe('danmaku')
    }
  })
})
