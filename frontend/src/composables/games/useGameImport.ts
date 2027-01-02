import { computed, onScopeDispose, ref, type Ref } from 'vue'
import { api, type BangumiCandidate, type GameItem, type ModrinthCandidate, type SteamCandidate } from '../../api/client'
import { externalGameKey, type ExternalGameCandidate } from '../../utils/gameMeta'

export function importSteamGame(candidate: SteamCandidate) {
  const fallbackName = candidate.name.startsWith('Steam App #') ? '' : candidate.name
  return api.ensureSteamGame(candidate.appid, fallbackName, {
    name_en: candidate.name_en,
    header_image: candidate.header_image,
    genres: candidate.genres,
    release_date: candidate.release_date,
  })
}

interface Options {
  errorMsg: Ref<string>
  cancelHint: () => void
  select: (game: GameItem) => void
}

export function useGameImport({ errorMsg, cancelHint, select }: Options) {
  const importingKey = ref<string | null>(null)
  const creating = computed(() => importingKey.value === 'custom')
  let revision = 0

  // 关闭弹窗或改选其他条目后，旧请求仍可能完成入库，但不能替新任务选游戏。
  function clearImport() {
    revision++
    importingKey.value = null
  }

  onScopeDispose(clearImport)

  async function run(key: string, request: () => Promise<GameItem>, fallback: string) {
    if (importingKey.value === key) return
    cancelHint()
    const current = ++revision
    importingKey.value = key
    errorMsg.value = ''
    try {
      const game = await request()
      if (current === revision) select(game)
    } catch (error) {
      if (current === revision) errorMsg.value = error instanceof Error && error.message ? error.message : fallback
    } finally {
      if (current === revision) importingKey.value = null
    }
  }

  function pickCandidate(candidate: ExternalGameCandidate, platform: string, minecraftParent?: GameItem) {
    if ('bangumi_id' in candidate) return pickBangumiCandidate(candidate, platform)
    if ('project_id' in candidate) return pickModrinthCandidate(candidate, minecraftParent)
    return run(externalGameKey(candidate), () => importSteamGame(candidate), '导入 Steam 游戏失败')
  }

  function pickBangumiCandidate(candidate: BangumiCandidate, platform: string) {
    const platforms = [...(candidate.platforms || [])]
    if (platform && platform !== 'Steam' && platform !== 'Minecraft' &&
      !platforms.some(p => p.toLowerCase() === platform.toLowerCase())) {
      platforms.unshift(platform)
    }
    return run(externalGameKey(candidate), () => api.createCustomGame({
      name: candidate.name,
      name_en: candidate.name_en,
      aliases: candidate.name_en || '',
      genres: candidate.genres?.length ? candidate.genres.join(',') : platforms.length ? `${platforms[0]} 游戏` : '主机/多平台游戏',
      platforms: platforms.join(','),
      bangumi_id: candidate.bangumi_id,
      release_date: candidate.release_date || candidate.air_date || '',
      header_image: candidate.header_image,
    }), '导入主机游戏条目失败')
  }

  function pickModrinthCandidate(pack: ModrinthCandidate, parent?: GameItem | null) {
    if (!parent || !pack.project_id) {
      errorMsg.value = '缺少 Minecraft 本体或 Modrinth 项目标识，暂时无法导入'
      return
    }
    return run(externalGameKey(pack), () => api.createCustomGame({
      name: pack.title,
      aliases: pack.slug,
      modrinth_id: pack.project_id,
      genres: 'Minecraft 整合包',
      platforms: 'PC',
      header_image: pack.icon_url || parent.header_image,
      parent_id: parent.id,
      sub_kind: 'modpack',
      color: '#22c55e',
    }), '导入 Modrinth 整合包失败')
  }

  function createCustomGame(payload: Parameters<typeof api.createCustomGame>[0]) {
    return run('custom', () => api.createCustomGame(payload), '创建失败')
  }

  return { importingKey, creating, clearImport, pickCandidate, createCustomGame }
}
