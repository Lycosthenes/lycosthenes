import { shallowRef } from 'vue'
import type { GameItem } from '../../api/client'

type SelectGame = (game: GameItem) => void | Promise<void>

// 每次打开都绑定本次选择的用途，关闭时一起释放草稿或协作任务。
export function useGamePicker() {
  const picker = shallowRef<{ initialQuery?: string; select: SelectGame } | null>(null)

  function openPicker(select: SelectGame, initialQuery?: string) {
    picker.value = { select, initialQuery }
  }

  function closePicker() {
    picker.value = null
  }

  function selectGame(game: GameItem) {
    const target = picker.value
    closePicker()
    return target?.select(game)
  }

  return { picker, openPicker, closePicker, selectGame }
}
