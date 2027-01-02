<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { Clapperboard, Film } from 'lucide-vue-next'
import type { StreamSession } from '../../api/sessions'
import { proxiedBiliImage } from '../../utils/format'
import { mainVideo } from './labels'

const { s, image, hero } = defineProps<{ s: StreamSession; image?: string; hero?: boolean }>()
const images = computed(() => [image, proxiedBiliImage(mainVideo(s)?.cover)].filter(Boolean))
const index = ref(0)
watch(images, () => (index.value = 0))
</script>

<template>
  <img
    v-if="images[index]"
    :key="images[index]"
    :src="images[index]"
    :class="{ backdrop: hero }"
    :loading="hero ? 'eager' : 'lazy'"
    alt=""
    referrerpolicy="no-referrer"
    @error="index++"
  />
  <Clapperboard v-else-if="hero" class="watermark" />
  <span v-else class="fallback"><Film /></span>
</template>
