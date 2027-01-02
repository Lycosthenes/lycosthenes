interface PlatformTab {
  key: string
  label: string
  hint: string
  activeClass: string
}

export const PLATFORM_TABS: PlatformTab[] = [
  {
    key: '',
    label: '全部平台',
    hint: '搜中文/英文名如：英雄联盟、塞尔达、女神异闻录4、光环、RLCraft，或 Steam 链接...',
    activeClass: 'bg-sky-500 text-white border-sky-400',
  },
  {
    key: 'Steam',
    label: 'Steam',
    hint: '在 Steam 商店搜索游戏名或粘贴 AppID / Steam 商店链接...',
    activeClass: 'bg-sky-600 text-white border-sky-400',
  },
  {
    key: 'Switch',
    label: 'Switch',
    hint: 'Switch 游戏库（清空关键词直接浏览热门）：如 塞尔达、马里奥、宝可梦、喷射战士...',
    activeClass: 'bg-red-600 text-white border-red-400',
  },
  {
    key: 'PSV',
    label: 'PSV',
    hint: 'PS Vita 游戏库（清空关键词直接浏览热门）：如 女神异闻录4、重力眩晕、灵魂献祭、弹丸论破...',
    activeClass: 'bg-blue-600 text-white border-blue-400',
  },
  {
    key: 'Xbox',
    label: 'Xbox',
    hint: 'Xbox Series / Xbox One 游戏库（清空关键词直接浏览热门）：如 光环、极限竞速、战争机器...',
    activeClass: 'bg-emerald-600 text-white border-emerald-400',
  },
  {
    key: 'PS5',
    label: 'PS5',
    hint: 'PS5 游戏库（清空关键词直接浏览热门）：如 宇宙机器人、战神、漫威蜘蛛侠、血源...',
    activeClass: 'bg-blue-700 text-white border-blue-400',
  },
  {
    key: 'PS4',
    label: 'PS4',
    hint: 'PS4 游戏库（清空关键词直接浏览热门）：如 血源诅咒、女神异闻录5、对马岛之魂...',
    activeClass: 'bg-indigo-600 text-white border-indigo-400',
  },
  {
    key: 'PSP',
    label: 'PSP',
    hint: 'PSP 掌机库（清空关键词直接浏览热门）：如 怪物猎人P3、战神、最终幻想7核心危机...',
    activeClass: 'bg-cyan-700 text-white border-cyan-400',
  },
  {
    key: '3DS',
    label: '3DS',
    hint: 'Nintendo 3DS 掌机库（清空关键词直接浏览热门）：如 逆转裁判、火焰纹章、宝可梦...',
    activeClass: 'bg-orange-600 text-white border-orange-400',
  },
  {
    key: 'NDS',
    label: 'NDS',
    hint: 'Nintendo DS 经典库：如 心金魂银、幽灵诡计、节奏天国、恶魔城...',
    activeClass: 'bg-amber-600 text-white border-amber-400',
  },
  {
    key: 'GBA',
    label: 'GBA',
    hint: 'GBA 复古库：如 绿宝石、黄金太阳、火焰纹章、星之卡比...',
    activeClass: 'bg-violet-600 text-white border-violet-400',
  },
  {
    key: 'Minecraft',
    label: 'MC 子项',
    hint: '本地整合包、模组、小游戏和活动。清空关键词可浏览 Modrinth 整合包下载榜。',
    activeClass: 'bg-green-600 text-white border-green-400',
  },
  {
    key: '手游',
    label: '手游',
    hint: 'iOS / Android 手游库：如 明日方舟、原神、金铲铲、崩坏...',
    activeClass: 'bg-pink-600 text-white border-pink-400',
  },
]

// Steam 和 MC 子项是检索入口，创建游戏时记录实际运行平台。
export const CUSTOM_PLATFORM_CHOICES = PLATFORM_TABS
  .filter(tab => tab.key && tab.key !== 'Steam')
  .map(tab => tab.key === 'Minecraft' ? 'PC' : tab.key)

export function pickerPlatform(key: string) {
  return PLATFORM_TABS.find(tab => tab.key === key) ?? PLATFORM_TABS[0]
}
