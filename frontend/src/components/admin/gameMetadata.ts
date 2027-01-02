import type { BangumiCandidate, GameItem, SteamCandidate } from '../../api/client'
import { parseGameTags } from '../../utils/gameMeta'

export type GameCandidate = SteamCandidate | BangumiCandidate

export function gameMetadataForm(game?: GameItem) {
  return {
    type: game?.type ?? 'non_steam',
    name: game?.name || '',
    name_en: game?.name_en || '',
    aliases: game?.aliases || '',
    steam_appid: game?.steam_appid ?? '' as const,
    bangumi_id: game?.bangumi_id ?? '' as const,
    modrinth_id: game?.modrinth_id || '',
    platforms: game?.platforms || '',
    genres: game?.genres || '',
    release_date: game?.release_date || '',
    quick_tags: game?.quick_tags || '',
    sub_kind: game?.sub_kind || '',
    parent_id: game?.parent_id ?? '' as const,
    header_image: game?.header_image || '',
    color: game ? game.color || '#3b82f6' : '',
  }
}

export type GameMetadataForm = ReturnType<typeof gameMetadataForm>

export function applyGameCandidate(form: GameMetadataForm, candidate: GameCandidate, overwrite: boolean) {
  if (overwrite || !form.name) form.name = candidate.name
  if (overwrite || !form.name_en) form.name_en = candidate.name_en || form.name_en

  // “补空”也要关联所选来源。Steam 游戏保留已有平台并补上 PC。
  if ('appid' in candidate) {
    form.steam_appid = candidate.appid
    form.type = 'steam'
    if (overwrite || !form.header_image) form.header_image = candidate.header_image
    if (overwrite || !form.genres) form.genres = candidate.genres || form.genres
    if (overwrite || !form.release_date) form.release_date = candidate.release_date || form.release_date
    if (!parseGameTags(form.platforms).some(tag => tag.toLowerCase() === 'pc')) {
      form.platforms = form.platforms ? `${form.platforms},PC` : 'PC'
    }
    return
  }

  form.bangumi_id = candidate.bangumi_id
  if (overwrite || !form.header_image) form.header_image = candidate.header_image || form.header_image
  if (overwrite || !form.release_date) form.release_date = candidate.release_date || candidate.air_date || form.release_date
  if (candidate.platforms?.length && (overwrite || !form.platforms)) form.platforms = candidate.platforms.join(',')
  if (candidate.genres?.length && (overwrite || !form.genres)) form.genres = candidate.genres.join(',')
}
