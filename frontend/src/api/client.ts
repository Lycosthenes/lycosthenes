/**
 * API 统一门面（向后兼容旧的 `import { api, ... } from '../api/client'`）
 *
 * 实际实现已按领域拆分至：
 * - `./http`     — 鉴权头、请求封装、本地身份/Token 与写后缓存失效
 * - `./site`     — 站点信息、B站登录态、跨设备身份、排行榜、留言板、UI 偏好埋点
 * - `./sessions` — 场次/视频/分P、同步状态、雪碧图时间轴、画面帧对齐
 * - `./games`    — 游戏库、详情、年报、外部搜索、随机盲盒
 * - `./collab`   — 片段、投票、纠错反馈、帮认协作任务、AI 草稿
 * - `./admin`    — 管理后台 CRUD、任务队列、AI/告警/数据源配置
 */

export * from './http'
export * from './site'
export * from './sessions'
export * from './games'
export * from './collab'
export * from './admin'
export type * from './monitor'

import { adminApi } from './admin'
import { collabApi } from './collab'
import { gamesApi } from './games'
import { sessionsApi } from './sessions'
import { siteApi } from './site'

export const api = {
  ...siteApi,
  ...sessionsApi,
  ...gamesApi,
  ...collabApi,
  admin: adminApi,
}
