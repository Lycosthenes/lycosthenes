# Lycosthenes

> 面向漫长直播回放的众包游戏时间轴导览与 AI 自动分段索引平台。

灵感源自 16 世纪目录与百科汇编先驱 **Conrad Lycosthenes (1518–1561)**——在数小时如迷宫般的长视频录像中，帮观众一秒精准空降想看的游戏章节。

- 官方文档：<https://lycosthenes.github.io>
- 伴随油猴脚本：[GreasyFork 一键安装](https://greasyfork.org/zh-CN/scripts/612554) · [脚本源码仓库](https://github.com/Lycosthenes/userscript)

## 核心特性

- **多源场次归并**：自动合并官方回放与多个第三方录播（支持纯净流 / 弹幕版识别与挂钟时间偏移对齐）。
- **雪碧图可视化打标工作台**：无需下载视频，基于分 P 雪碧图逐帧定位起止时间，支持众包协作、信任分投票与重叠冲突裁决。
- **多引擎 AI 自动识别**：内置 `OpenAI 兼容多模态`（GPT-4o / Gemini / Qwen-VL / OneAPI / Ollama）、`Anthropic Claude` 与 `External 外部识别引擎` 协议，后台热切换无需重启。
- **三维度 AI 额度护栏与系统告警中心**：日/月场次、Token、估算费用软预警与自动熔断，支持上游欠费/鉴权失败精准分类，以及 Bark / 飞书 / 钉钉 / 企业微信 / Discord / Telegram / Webhook 站外推送。
- **双端口物理隔离安全架构**：公网观众端（`:31629 -> 213`）物理不挂载任何 `/admin` 与 `DELETE` 路由；管理后台（`127.0.0.1:31630 -> 214`）默认仅绑定本机回环。

## 快速开始（Docker）

```bash
cp .env.example .env
docker compose up -d
```

启动后：
- 观众访问：`http://localhost:31629`
- 站长管理后台：`http://127.0.0.1:31630/admin`（首次启动若未设置 `ADMIN_TOKEN`，可在容器日志 `docker compose logs app` 中查看自动生成的管理员密钥）

进入管理后台的 **「AI / 告警 / 源配置」** 页面即可热配置目标主播、第三方录播源、AI 引擎、三维度预算护栏与站外推送渠道，无需重启容器。

### 启用 PostgreSQL（可选）

默认零依赖使用 SQLite WAL（持久化在 `/data/biliup_clip.db`）。如需 PostgreSQL：

```bash
# 在 .env 中取消 DATABASE_URL 注释，然后执行：
docker compose --profile postgres up -d
```

## 本地开发

```bash
# 后端 (默认公网 :8080, 管理后台 :8081)
cd backend && go run ./cmd/server

# 前端 (Vite 开发服务 :5174)
cd frontend && pnpm install && pnpm dev
```

## License

[AGPL-3.0](./LICENSE)
