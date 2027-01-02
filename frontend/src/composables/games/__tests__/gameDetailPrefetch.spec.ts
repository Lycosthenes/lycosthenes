import { createApp, h, type App } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { api, type GameItem } from '../../../api/client'
import HoloGameCard from '../../../components/games/HoloGameCard.vue'

const games: GameItem[] = [1, 2, 3].map(id => ({
  id, name: `Game ${id}`, type: 'steam', color: '#000', segment_count: 1,
}))
const detail = { game: games[0], children: [], sub_tags: [], appearances: [] }
const onSelect = vi.fn()
let app: App | undefined
let cards: HTMLElement[]

beforeEach(() => {
  vi.useFakeTimers()
  vi.spyOn(api, 'peekGameDetailCache').mockReturnValue(null)
  vi.spyOn(api, 'getGameDetail').mockResolvedValue(detail)
  app = createApp({
    render: () => games.map(game => h(HoloGameCard, { game, onSelect })),
  })
  app.mount(document.body.appendChild(document.createElement('div')))
  cards = Array.from(document.querySelectorAll('article.holo-card'))
})

afterEach(() => {
  app?.unmount()
  document.body.replaceChildren()
  vi.useRealTimers()
})

function point(index: number, action = 'pointerenter', pointerType = 'mouse') {
  cards[index].dispatchEvent(new PointerEvent(action, { pointerType }))
}

describe('game card hover prefetch', () => {
  it('waits for 400 ms and skips touch, brief hovers and newly cached details', async () => {
    point(0, 'pointerenter', 'touch')
    await vi.advanceTimersByTimeAsync(500)
    point(0)
    await vi.advanceTimersByTimeAsync(399)
    point(0, 'pointerleave')
    point(1)
    vi.mocked(api.peekGameDetailCache).mockReturnValue(detail)
    await vi.advanceTimersByTimeAsync(400)
    expect(api.getGameDetail).not.toHaveBeenCalled()
    vi.mocked(api.peekGameDetailCache).mockReturnValue(null)
    point(2)
    await vi.advanceTimersByTimeAsync(400)
    expect(api.getGameDetail).toHaveBeenCalledExactlyOnceWith(3, { prefetch: true })
  })

  it('shares one slot, drops stale hovers and releases the slot on failure', async () => {
    let fail!: (error: Error) => void
    vi.mocked(api.getGameDetail).mockReturnValueOnce(new Promise((_, reject) => { fail = reject }))
    for (const index of [0, 1, 2]) {
      point(index)
      await vi.advanceTimersByTimeAsync(400)
      if (index !== 2) point(index, 'pointerleave')
    }
    expect(api.getGameDetail).toHaveBeenCalledExactlyOnceWith(1, { prefetch: true })
    fail(new Error('offline'))
    await vi.advanceTimersByTimeAsync(0)
    expect(api.getGameDetail).toHaveBeenCalledTimes(2)
    expect(api.getGameDetail).toHaveBeenLastCalledWith(3, { prefetch: true })
  })

  it.each(['pointerleave', 'pointercancel', 'unmount', 'click'])(
    'cancels queued work on %s without interrupting the active fetch',
    async action => {
      let finish!: (value: typeof detail) => void
      vi.mocked(api.getGameDetail).mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
      point(0)
      await vi.advanceTimersByTimeAsync(400)
      point(0, 'pointerleave')
      point(1)
      await vi.advanceTimersByTimeAsync(400)
      if (action === 'unmount') {
        app!.unmount()
        app = undefined
      } else if (action === 'click') {
        cards[1].click()
        expect(onSelect).toHaveBeenCalledExactlyOnceWith(games[1])
      } else {
        point(1, action)
      }
      finish(detail)
      await vi.advanceTimersByTimeAsync(0)
      expect(api.getGameDetail).toHaveBeenCalledExactlyOnceWith(1, { prefetch: true })
    },
  )
})
