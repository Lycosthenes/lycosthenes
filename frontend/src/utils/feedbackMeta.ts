import type { FeedbackCategory } from '../api/collab'

const labels: Record<FeedbackCategory, string> = {
  too_early: '标早了',
  too_late: '标晚了',
  wrong_end: '结束不准',
  wrong_game: '游戏认错了',
  source_issue: '跳转/片源有误',
  wrong_time: '起止时间不准',
  split_session: '断播/场次需合并',
  other: '观众反馈',
}

// 不同入口仅覆盖需要缩短或面向特定读者的文案。
export type FeedbackContext = 'workbench' | 'appearance' | 'personal' | 'report' | 'identify' | 'moderation'
const overrides: Record<FeedbackContext, Partial<typeof labels>> = {
  workbench: {},
  appearance: { wrong_time: '时间不准', split_session: '场次需合并', other: '其他补充' },
  personal: { split_session: '同场断播/合并', other: '其他补充' },
  report: { wrong_game: '游戏名称有误', other: '其他异常/建议' },
  identify: {
    wrong_game: '游戏认错', wrong_end: '结尾不准', wrong_time: '时间偏移',
    source_issue: '片源异常', split_session: '场次拆分', other: '其他问题',
  },
  moderation: {
    too_early: '开始偏早', too_late: '开始偏晚', wrong_end: '结束时间', wrong_game: '游戏名称',
    source_issue: '片源问题', wrong_time: '时间不准', split_session: '场次问题', other: '其他反馈',
  },
}

export function isFeedbackCategory(key: string): key is FeedbackCategory {
  return Object.hasOwn(labels, key)
}

export function feedbackCategoryLabel(category: string, context: FeedbackContext = 'workbench'): string {
  if (!isFeedbackCategory(category)) return context === 'appearance' ? '其他反馈' : overrides[context].other ?? labels.other
  return overrides[context][category] ?? labels[category]
}
