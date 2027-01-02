<script setup lang="ts">
import GameParentSelect from '../games/GameParentSelect.vue'
import TagChipInput from '../games/TagChipInput.vue'
import type { GameMetadataForm } from './gameMetadata'

defineProps<{
  mode: 'create' | 'edit'
  form: GameMetadataForm
  parents: { id: number; name: string }[]
  platforms?: string[]
  genres?: string[]
}>()
const field = 'w-full min-w-0 px-3 py-1.5 rounded-lg bg-slate-950 border border-slate-800 text-white'
</script>

<template>
  <div class="grid grid-cols-2 gap-3 text-xs" :class="{ 'md:grid-cols-3': mode === 'edit' }">
    <label class="space-y-1">
      <span class="text-slate-400">{{ mode === 'edit' ? '中文主名' : '中文主名 *' }}</span>
      <input v-model="form.name" :class="field" />
    </label>
    <label class="space-y-1">
      <span class="text-slate-400">英文 / 原名</span>
      <input v-model="form.name_en" :class="field" />
    </label>
    <label v-if="mode === 'edit'" class="space-y-1">
      <span class="text-slate-400">条目类型</span>
      <select v-model="form.type" :class="field">
        <option :value="form.steam_appid ? 'steam' : 'non_steam'">游戏 / 游戏子项</option>
        <option value="category">直播环节</option>
      </select>
    </label>
    <label class="space-y-1">
      <span class="text-slate-400">Steam AppID{{ mode === 'create' ? '（可选）' : '' }}</span>
      <input v-model.number="form.steam_appid" type="number" :placeholder="mode === 'edit' ? '留空清除' : undefined" class="font-mono" :class="field" />
    </label>
    <label class="space-y-1">
      <span class="text-slate-400">Bangumi ID{{ mode === 'create' ? '（可选）' : '' }}</span>
      <input v-model.number="form.bangumi_id" type="number" :placeholder="mode === 'edit' ? '留空清除' : undefined" class="font-mono" :class="field" />
    </label>

    <template v-if="mode === 'edit'">
      <label class="space-y-1">
        <span class="text-slate-400">发售日期</span>
        <input v-model="form.release_date" placeholder="YYYY-MM-DD" class="font-mono" :class="field" />
      </label>
      <label class="col-span-2 space-y-1">
        <span class="text-slate-400">搜索别名（逗号分隔，用于中英文/俗称/旧名检索）</span>
        <input v-model="form.aliases" :class="field" />
      </label>
      <label class="space-y-1">
        <span class="text-slate-400">标签主题色</span>
        <div class="flex items-center gap-2">
          <input v-model="form.color" type="color" class="w-9 h-8 rounded bg-slate-950 border border-slate-800 cursor-pointer" />
          <input v-model="form.color" aria-label="主题色值" class="flex-1 font-mono" :class="field" />
        </div>
      </label>
      <TagChipInput
        v-model="form.platforms" variant="platforms" label="所属平台" :options="platforms ?? []"
        class="col-span-full" placeholder="PC,Switch,PS5..."
      />
      <TagChipInput
        v-model="form.genres" variant="genres" label="游戏类型（Genres）" :options="genres ?? []"
        class="col-span-full" placeholder="动作,冒险,角色扮演..."
      />
    </template>
    <template v-else>
      <label class="space-y-1">
        <span class="text-slate-400">平台（逗号分隔）</span>
        <input v-model="form.platforms" placeholder="Switch,PS5,PC..." :class="field" />
      </label>
      <label class="space-y-1">
        <span class="text-slate-400">类型（逗号分隔）</span>
        <input v-model="form.genres" placeholder="动作,冒险..." :class="field" />
      </label>
    </template>

    <GameParentSelect v-model:parent-id="form.parent_id" v-model:sub-kind="form.sub_kind" :mode="mode" :games="parents" />
    <label v-if="(form.parent_id && (!form.sub_kind || form.sub_kind === 'modpack')) || form.modrinth_id" class="space-y-1">
      <span class="text-slate-400">Modrinth 整合包项目 ID（可选）</span>
      <input v-model="form.modrinth_id" placeholder="项目 ID，区分大小写" maxlength="64" class="font-mono" :class="field" />
    </label>
    <label v-if="mode === 'edit'" class="space-y-1">
      <span class="text-slate-400">快捷玩法标签（QuickTags）</span>
      <input v-model="form.quick_tags" placeholder="大乱斗,训练赛..." :class="field" />
    </label>
    <template v-else>
      <label class="space-y-1">
        <span class="text-slate-400">发售日期</span>
        <input v-model="form.release_date" placeholder="YYYY-MM-DD" class="font-mono" :class="field" />
      </label>
      <label class="col-span-2 space-y-1">
        <span class="text-slate-400">封面 URL（自动本地化）</span>
        <input v-model="form.header_image" class="font-mono" :class="field" />
      </label>
    </template>
  </div>
</template>
