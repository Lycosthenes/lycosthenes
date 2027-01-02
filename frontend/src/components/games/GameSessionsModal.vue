<script setup lang="ts">
import { watch } from 'vue'
import { useGameDetail } from '../../composables/games/useGameDetail'
import type { GameSessionRequest } from '../../composables/games/useGameSessions'
import BaseModal from '../ui/BaseModal.vue'
import GameDetailContent from './GameDetailContent.vue'

const props = defineProps<{ request: GameSessionRequest | null }>()
const emit = defineEmits<{ close: [] }>()
const { game, children, subTags, appearances, loading, errorMsg, loadDetail, closeDetail } = useGameDetail('game_modal')

watch(() => props.request, request => {
  if (request) void loadDetail(request.id, request.preview)
  else closeDetail()
}, { immediate: true })
</script>

<template>
  <Transition name="game-modal">
    <BaseModal
      v-if="request"
      :label="game?.name || '游戏场次'"
      class="bg-slate-950/80 items-start pt-[4vh]"
      @close="emit('close')"
    >
      <GameDetailContent
        v-if="game && !errorMsg"
        :game="game"
        :children="children"
        :sub-tags="subTags"
        :appearances="appearances"
        :loading="loading"
        :auto-locate-last="request.locateLast"
        @close="emit('close')"
      />
      <div v-else class="self-center text-center rounded-xl bg-slate-900 p-6">
        <p role="status">{{ loading ? '正在加载场次…' : errorMsg || '未找到该游戏' }}</p>
        <button type="button" class="mt-4 text-sky-300 cursor-pointer" @click="emit('close')">关闭</button>
      </div>
    </BaseModal>
  </Transition>
</template>

<style scoped>
.game-modal-enter-active,
.game-modal-leave-active {
  transition: opacity 0.18s ease-out;
}

/* close() 会立刻隐藏原生弹窗，让 Vue 在焦点归还后完成退场动画。 */
.game-modal-leave-active {
  display: flex;
  pointer-events: none;
  z-index: 50;
}

.game-modal-enter-from,
.game-modal-leave-to {
  opacity: 0;
}

.game-modal-enter-active :deep(.game-modal-panel),
.game-modal-leave-active :deep(.game-modal-panel) {
  transition: transform 0.2s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.18s ease-out;
}

.game-modal-enter-from :deep(.game-modal-panel),
.game-modal-leave-to :deep(.game-modal-panel) {
  opacity: 0;
  transform: translate3d(0, 10px, 0) scale(0.975);
}
</style>
