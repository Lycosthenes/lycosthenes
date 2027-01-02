import { expect, it } from 'vitest'
import { formatUpdatingSession } from '../format'

it('区分分 P 追更、等待第三方录播和管理员指定追更', () => {
  expect(formatUpdatingSession({ videos: [{ sync_status: 'settled' }] })).toBe('等待第三方录播')
  expect(formatUpdatingSession({ videos: [{ sync_status: 'settled' }, { sync_status: 'updating' }] })).toBe('正在追更分 P')
  expect(formatUpdatingSession({ completeness_override: 'force_updating', videos: [] })).toBe('管理员指定追更')
})
