<script setup lang="ts">
import { useModal } from '../../composables/useModal'

const props = defineProps<{ label: string; persistent?: boolean }>()
const emit = defineEmits<{ close: [] }>()
const dialog = useModal(() => emit('close'))

function dismiss() {
  if (!props.persistent) emit('close')
}
</script>

<template>
  <dialog
    ref="dialog"
    class="base-modal"
    :aria-label="label"
    @cancel.stop.prevent="dismiss"
    @click.self="dismiss"
    @keydown.stop
    @keyup.stop
  >
    <slot />
  </dialog>
</template>
