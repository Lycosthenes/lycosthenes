<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{
  frame: {
    offset_x: number
    offset_y: number
    width: number
    height: number
  }
  sheetUrl: string
  imgXLen: number
  imgYLen: number
}>()

const spriteStyle = computed(() => {
  const xLen = Math.max(1, props.imgXLen)
  const yLen = Math.max(1, props.imgYLen)
  const col = props.frame.width > 0 ? Math.round(props.frame.offset_x / props.frame.width) : 0
  const row = props.frame.height > 0 ? Math.round(props.frame.offset_y / props.frame.height) : 0

  const posX = xLen > 1 ? (col / (xLen - 1)) * 100 : 0
  const posY = yLen > 1 ? (row / (yLen - 1)) * 100 : 0

  return {
    backgroundImage: `url("${props.sheetUrl}")`,
    backgroundSize: `${xLen * 100}% ${yLen * 100}%`,
    backgroundPosition: `${posX}% ${posY}%`,
    backgroundRepeat: 'no-repeat',
  }
})
</script>

<template>
  <div class="w-full aspect-video bg-slate-900 overflow-hidden select-none" :style="spriteStyle">
    <slot />
  </div>
</template>
