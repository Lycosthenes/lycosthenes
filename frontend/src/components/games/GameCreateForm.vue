<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import { FolderTree } from 'lucide-vue-next'
import type { api, GameItem } from '../../api/client'
import { parsePlatforms } from '../../utils/gameMeta'
import { isMinecraftRoot } from '../../utils/recentGames'
import GameParentSelect from './GameParentSelect.vue'
import TagChipInput from './TagChipInput.vue'
import { CUSTOM_PLATFORM_CHOICES } from './pickerPlatforms'

export interface GameCreateInitial {
  name: string
  platform: string
  parent?: GameItem
}

const props = defineProps<{
  initial: GameCreateInitial
  parents: GameItem[]
  creating: boolean
}>()
const emit = defineEmits<{
  cancel: []
  submit: [payload: Parameters<typeof api.createCustomGame>[0]]
}>()

const nameInput = ref<HTMLInputElement>()
const name = ref('')
const aliases = ref('')
const genres = ref('')
const platforms = ref('')
const parentId = ref<number | ''>('')
const subKind = ref('modpack')

// 只在打开表单或重新指定父游戏时初始化，检索结果刷新不覆盖正在编辑的内容。
watch(() => props.initial, async initial => {
  const { parent, platform } = initial
  const minecraft = parent && isMinecraftRoot(parent)
  name.value = initial.name
  aliases.value = ''
  parentId.value = parent?.id ?? ''
  subKind.value = parent && !minecraft ? 'event' : 'modpack'
  genres.value = parent && !minecraft ? parent.genres || '' : ''
  if (parent) platforms.value = minecraft ? 'PC' : parsePlatforms(parent.platforms).join(',')
  else platforms.value = CUSTOM_PLATFORM_CHOICES.includes(platform) ? platform : ''

  await nextTick()
  nameInput.value?.focus()
  nameInput.value?.form?.scrollIntoView({ block: 'nearest' })
}, { immediate: true })

function submit() {
  const trimmed = name.value.trim()
  if (!trimmed || props.creating) return
  const defaultGenre = platforms.value ? platforms.value.split(',')[0] + ' 游戏' : '非Steam游戏'
  emit('submit', {
    name: trimmed,
    aliases: aliases.value.trim(),
    genres: genres.value.trim() || (parentId.value ? '' : defaultGenre),
    platforms: platforms.value,
    parent_id: parentId.value || undefined,
    sub_kind: parentId.value ? subKind.value : undefined,
  })
}
</script>

<template>
  <form class="bg-slate-950/80 border border-slate-800 rounded-xl p-4 space-y-3" @submit.prevent="submit">
    <div class="text-xs font-semibold text-slate-200 flex items-center gap-1.5">
      <FolderTree class="w-3.5 h-3.5 text-emerald-400" />
      <span>创建自定义游戏或子项</span>
    </div>
    <TagChipInput
      v-model="platforms"
      variant="picker"
      label="所属主机 / 平台（可多选）"
      :options="CUSTOM_PLATFORM_CHOICES"
    />
    <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
      <GameParentSelect
        v-model:parent-id="parentId"
        v-model:sub-kind="subKind"
        mode="picker"
        :games="parents"
      />
    </div>
    <div class="grid grid-cols-1 sm:grid-cols-3 gap-2">
      <input
        ref="nameInput"
        v-model="name"
        aria-label="标准名称"
        placeholder="标准名称 (如：女神异闻录4 黄金版 / 龙与地上村)"
        class="px-3 py-1.5 rounded-lg bg-slate-900 border border-slate-700 text-xs text-slate-100"
      />
      <input
        v-model="aliases"
        aria-label="常见俗称别名"
        placeholder="常见俗称别名 (逗号分隔，如 P4G)"
        class="px-3 py-1.5 rounded-lg bg-slate-900 border border-slate-700 text-xs text-slate-100"
      />
      <input
        v-model="genres"
        aria-label="类型标签"
        placeholder="类型标签 (如 JRPG / 动作冒险)"
        class="px-3 py-1.5 rounded-lg bg-slate-900 border border-slate-700 text-xs text-slate-100"
      />
    </div>
    <div class="flex justify-end gap-2">
      <button type="button" @click="emit('cancel')" class="px-3 py-1 text-xs text-slate-400 cursor-pointer">
        取消
      </button>
      <button
        type="submit"
        :disabled="creating || !name.trim()"
        class="px-3.5 py-1.5 rounded-lg bg-indigo-600 hover:bg-indigo-500 text-xs font-medium text-white cursor-pointer disabled:opacity-50"
      >
        创建并选中
      </button>
    </div>
  </form>
</template>
