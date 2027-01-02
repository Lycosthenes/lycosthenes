<script setup lang="ts">
import GamePickerSearch from './games/GamePickerSearch.vue'
import GameCreateForm, { type GameCreateInitial } from './games/GameCreateForm.vue'
import LocalGameList from './games/LocalGameList.vue'
import GameCandidateList from './games/GameCandidateList.vue'
import { pickerPlatform } from './games/pickerPlatforms'
import BaseModal from './ui/BaseModal.vue'
import { importSteamGame, useGameImport } from '../composables/games/useGameImport'
import { useGamePickerResults } from '../composables/games/useGamePickerResults'
import { computed, onScopeDispose, ref, shallowRef, watch } from 'vue'
import { Sparkles, Plus, Loader2, X, AlertCircle, Boxes } from 'lucide-vue-next'
import { api, type GameItem, type SteamCandidate } from '../api/client'
import { isSteamBridgeAvailable, searchSteamViaClientBridge } from '../lib/biliBridge'

const props = defineProps<{
  open: boolean
  initialQuery?: string
  titleHints?: string[]
  selectedGameName?: string
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'select', game: GameItem): void
}>()

const query = ref('')
const activePlatform = ref('')
const {
  localCatalog, parentCatalog, minecraftParent, quickRecentGames, recentIds, localGames, candidates,
  loadingCatalog, loadingExternal, hasResults, noMatches, catalogError, searchWarning,
  rememberGame, loadCatalog, searchExternal, clearSearch,
} = useGamePickerResults(query, activePlatform)
const errorMsg = ref('')
const {
  importingKey, creating, clearImport, pickCandidate, createCustomGame,
} = useGameImport({ errorMsg, cancelHint, select: emitSelectGame })
const loading = computed(() => creating.value || loadingCatalog.value)
const quickPickingHint = ref('')
const creation = shallowRef<GameCreateInitial | null>(null)
const activeTabMeta = computed(() => pickerPlatform(activePlatform.value))
const clientSteamActive = computed(() => isSteamBridgeAvailable())

function emitSelectGame(game: GameItem) {
  rememberGame(game)
  emit('select', game)
}

let hintController: AbortController | undefined
function cancelHint() {
  hintController?.abort()
  hintController = undefined
  quickPickingHint.value = ''
}
onScopeDispose(cancelHint)

function doExternalSearch(delay = 0) {
  cancelHint()
  errorMsg.value = ''
  searchExternal(delay)
}

watch(() => props.open, open => {
  if (!open) {
    cancelHint()
    clearImport()
    creation.value = null
    clearSearch()
    return
  }
  if (props.initialQuery !== undefined) {
    query.value = props.initialQuery
    if (props.initialQuery.trim()) activePlatform.value = ''
  }
  loadCatalog()
  doExternalSearch()
}, { immediate: true })

// 输入时立即清掉旧候选，本地列表同步筛选，外部检索延后 220ms。
watch(query, () => {
  if (props.open) doExternalSearch(220)
}, { flush: 'sync' })

function selectPlatformTab(key: string) {
  if (activePlatform.value === key) return
  activePlatform.value = key
  doExternalSearch()
}

function quickSearchPreset(keyword: string) {
  activePlatform.value = ''
  query.value = keyword
  doExternalSearch()
}

async function quickPickTitleHint(hintName: string) {
  const clean = hintName.trim()
  if (!clean || quickPickingHint.value) return
  clearImport()
  hintController = new AbortController()
  const { signal } = hintController
  quickPickingHint.value = clean
  errorMsg.value = ''
  try {
    const exactInCatalog = localCatalog.value.find(
      (g) => g.name.toLowerCase() === clean.toLowerCase()
    )
    if (exactInCatalog) {
      emitSelectGame(exactInCatalog)
      return
    }
    const res = await api.searchGamesForTagging(clean, true, undefined, undefined, true, { signal })
    if (signal.aborted) return
    const exactLocal = res.local?.find(
      (g) => g.name.toLowerCase() === clean.toLowerCase()
    )
    if (exactLocal) {
      emitSelectGame(exactLocal)
      return
    }
    let steamTop: SteamCandidate | undefined = res.steam?.[0]
    if (!steamTop && isSteamBridgeAvailable()) {
      const clientSteam = await searchSteamViaClientBridge(clean).catch(() => [])
      if (signal.aborted) return
      steamTop = clientSteam[0]
    }
    if (steamTop) {
      const game = await importSteamGame(steamTop)
      if (!signal.aborted) emitSelectGame(game)
      return
    }
  } catch {
    // 匹配失败时回退到弹窗内直接检索该关键词，方便人工点选
  } finally {
    if (!signal.aborted) {
      quickPickingHint.value = ''
      hintController = undefined
    }
  }
  if (!signal.aborted) quickSearchPreset(clean)
}

function openCreate(parent?: GameItem) {
  creation.value = { name: query.value.trim(), platform: activePlatform.value, parent }
}

function quickCreateNonSteamFromQuery(asMinecraftModpack = false) {
  if (asMinecraftModpack && !minecraftParent.value) {
    errorMsg.value = '尚未找到 Minecraft 本体'
    return
  }
  const name = query.value.trim()
  if (!name) return
  const selectedPlatform =
    !asMinecraftModpack && activePlatform.value && activePlatform.value !== 'Steam' && activePlatform.value !== 'Minecraft'
      ? activePlatform.value
      : ''
  return createCustomGame({
    name,
    genres: asMinecraftModpack
      ? 'Minecraft 整合包'
      : selectedPlatform
        ? `${selectedPlatform} 游戏`
        : '非Steam游戏',
    platforms: asMinecraftModpack ? 'PC' : selectedPlatform,
    parent_id: asMinecraftModpack ? minecraftParent.value?.id : undefined,
    sub_kind: asMinecraftModpack ? 'modpack' : undefined,
    color: asMinecraftModpack ? '#22c55e' : undefined,
  })
}
</script>

<template>
  <Teleport to="body">
    <BaseModal
      v-if="open"
      label="选择游戏 / 主机掌机库 / Minecraft 子项"
      class="backdrop-blur-xs"
      @close="emit('close')"
    >
      <div class="w-full max-w-4xl rounded-2xl bg-slate-900 border border-slate-700 shadow-2xl overflow-hidden flex flex-col max-h-[90vh]">
        <div class="p-4 border-b border-slate-800 flex items-center justify-between">
          <div class="font-semibold text-slate-100 flex items-center gap-2 text-sm sm:text-base">
            <Sparkles class="w-4 h-4 text-sky-400" />
            <span>选择游戏 / 主机掌机库 / Minecraft 子项</span>
          </div>
          <button type="button" aria-label="关闭游戏选择" @click="emit('close')" class="text-slate-400 hover:text-slate-200 cursor-pointer">
            <X class="w-5 h-5" />
          </button>
        </div>

        <div class="p-4 border-b border-slate-800 bg-slate-950/60 space-y-3">
          <GamePickerSearch
            v-model:query="query"
            :platform="activePlatform"
            :loading="loading"
            :loading-external="loadingExternal"
            :creating="creating"
            :title-hints="titleHints"
            :selected-game-name="selectedGameName"
            :quick-picking-hint="quickPickingHint"
            :recent="quickRecentGames"
            :minecraft-parent="minecraftParent"
            @platform="selectPlatformTab"
            @hint="quickPickTitleHint"
            @select="emitSelectGame"
            @preset="quickSearchPreset"
            @add-child="openCreate"
          />

          <div v-if="searchWarning" role="status" class="px-3 py-2 text-xs text-amber-300">
            {{ searchWarning }}
            <button type="button" class="underline" @click="doExternalSearch()">重试</button>
          </div>
          <div v-if="errorMsg || catalogError" class="px-3 py-2 rounded-lg bg-rose-950/60 border border-rose-500/40 text-xs text-rose-300 flex items-center gap-2">
            <AlertCircle class="w-4 h-4 shrink-0" />
            <span>{{ errorMsg || catalogError }}</span>
          </div>
        </div>

        <div class="flex-1 overflow-y-auto p-4 space-y-5">
          <!-- 加载骨架 -->
          <div
            v-if="(loading || loadingExternal) && !hasResults"
            class="py-10 text-center space-y-2"
          >
            <Loader2 class="w-7 h-7 text-sky-400 animate-spin mx-auto" />
            <div class="text-sm text-slate-200">
              正在检索 {{ activePlatform ? `${activeTabMeta.label} 平台库` : '本地库 / Steam / 主机掌机库 / Modrinth' }}...
            </div>
          </div>

          <LocalGameList
            :games="localGames"
            :recent-ids="recentIds"
            :loading-external="loadingExternal"
            @select="emitSelectGame"
            @add-child="openCreate"
          />

          <GameCandidateList
            v-bind="candidates"
            :platform="activePlatform"
            :query="query"
            :client-steam-active="clientSteamActive"
            :importing-key="importingKey"
            @select="pickCandidate($event, activePlatform, minecraftParent)"
          />

          <!-- 空状态引导 -->
          <div
            v-if="noMatches && !creating"
            class="p-6 rounded-xl bg-slate-950/80 border border-dashed border-slate-700 text-center space-y-3"
          >
            <div class="text-sm font-medium text-slate-200">
              当前平台库未直接匹配到「<span class="text-amber-300">{{ query }}</span>」
            </div>
            <p class="text-xs text-slate-400 max-w-md mx-auto leading-relaxed">
              可切换「全部平台」放宽搜索，或直接一键创建自定义条目（自动带上当前所选主机平台标签）。
            </p>
            <div class="flex flex-wrap items-center justify-center gap-2 pt-1">
              <button
                v-if="activePlatform"
                @click="selectPlatformTab('')"
                class="px-3.5 py-2 rounded-xl bg-slate-800 hover:bg-slate-700 text-xs font-medium text-slate-200 cursor-pointer"
              >
                切回「全部平台」再搜一次
              </button>
              <button
                v-if="minecraftParent"
                @click="quickCreateNonSteamFromQuery(true)"
                class="px-4 py-2 rounded-xl bg-emerald-600 hover:bg-emerald-500 text-xs font-semibold text-white inline-flex items-center gap-1.5 cursor-pointer"
              >
                <Boxes class="w-3.5 h-3.5" />
                作为 Minecraft 整合包创建
              </button>
              <button
                @click="quickCreateNonSteamFromQuery(false)"
                class="px-4 py-2 rounded-xl bg-indigo-600 hover:bg-indigo-500 text-xs font-semibold text-white inline-flex items-center gap-1.5 cursor-pointer"
              >
                <Plus class="w-3.5 h-3.5" />
                直接创建「{{ query.trim() }}」{{ activePlatform && activePlatform !== 'Steam' ? `(${activePlatform})` : '' }}
              </button>
            </div>
          </div>

          <div class="pt-2 border-t border-slate-800/80">
            <GameCreateForm
              v-if="creation"
              :initial="creation"
              :parents="parentCatalog"
              :creating="creating"
              @cancel="creation = null"
              @submit="createCustomGame"
            />
            <button
              v-else
              type="button"
              @click="openCreate()"
              class="text-xs text-slate-400 hover:text-sky-400 flex items-center gap-1.5 cursor-pointer"
            >
              <Plus class="w-3.5 h-3.5" />
              手动新建游戏、Minecraft 子项或活动
            </button>
          </div>
        </div>
      </div>
    </BaseModal>
  </Teleport>
</template>
