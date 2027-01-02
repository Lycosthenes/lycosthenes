import { expect, it, vi } from 'vitest'
import { gamesApi } from '../games'
import { request } from '../http'

vi.mock('../http', () => ({ request: vi.fn() }))

it('retries partial searches and caches a complete empty response', async () => {
  const partial = { local: [], degraded_sources: ['Steam'] }
  const complete = { local: [], steam: [] }
  vi.mocked(request).mockResolvedValueOnce(partial).mockResolvedValueOnce(complete)
  const search = () => gamesApi.searchGamesForTagging('partial-recovery')
  expect(await search()).toEqual(partial)
  expect(await search()).toEqual(complete)
  expect(await search()).toEqual(complete)
  expect(request).toHaveBeenCalledTimes(2)
})
