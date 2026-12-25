# Lycosthenes

> 面向漫长直播回放的众包游戏时间轴导览与 AI 自动分段索引平台。

灵感源自 16 世纪目录与百科汇编先驱 **Conrad Lycosthenes (1518–1561)**——在数小时如迷宫般的长视频录像中，帮观众一秒精准空降想看的游戏章节。

- 官方文档：<https://lycosthenes.github.io>
- 伴随油猴脚本：[GreasyFork 一键安装](https://greasyfork.org/zh-CN/scripts/612554) · [脚本源码仓库](https://github.com/Lycosthenes/userscript)

## 核心特性

- **多源场次归并**：自动合并官方回放与多个第三方录播（支持纯净流 / 弹幕版识别与挂钟时间偏移对齐）。
- **雪碧图可视化打标工作台**：无需下载视频，基于分 P 雪碧图逐帧定位起止时间，支持众包协作、信任分投票与重叠冲突裁决。
- 在[协作广场](https://lycosthenes.github.io/usage/identify-and-crowdsourcing)认领未知游戏、提议修正游戏名称，或进入工作台核对切片时间。提交者可以在「我的反馈」跟踪处理进度。
- 游戏图鉴支持从上次观看的场次继续追更。观看记录保存在当前浏览器，可通过[分享短码或 JSON 文件](https://lycosthenes.github.io/usage/viewer-and-userscript)迁移到其他设备。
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

使用 Go 1.27.5（见 `backend/go.mod`）、Node.js 22.12 及以上的 22.x 版本和 pnpm 10。两个终端都从本仓库根目录执行。

```bash
# 终端 1 先构建后台页面，再启动 Go 服务
(cd frontend && pnpm install --frozen-lockfile && pnpm build)
(cd backend && ADMIN_PORT=8081 STATIC_DIST_DIR=../frontend/dist go run ./cmd/server)

# 终端 2 启动支持热更新的观众端
(cd frontend && pnpm dev --port 5174 --strictPort)
```

- 观众端打开 `http://localhost:5174`。Vite 默认端口是 5173，示例指定油猴脚本已匹配的 5174。`/api` 请求由 Vite 转发到 `http://localhost:8080`。
- 管理后台打开 `http://127.0.0.1:8081/admin`。后台由 Go 托管，修改前端后需重新执行 `(cd frontend && pnpm build)` 并刷新页面。

直接执行 `go run ./cmd/server` 时，未设置 `ADMIN_PORT` 会让管理接口与观众接口共用 8080 端口。未设置 `STATIC_DIST_DIR` 时，Go 不提供前端页面。

### 提交前检查

在仓库根目录执行以下命令，Go 竞态检测需要启用 CGO 并安装 C 编译器。

```bash
(cd backend && go vet ./... && go test -race ./... && go build ./cmd/...)
(cd frontend && pnpm install --frozen-lockfile && pnpm test && pnpm build)
```

面向 `main` 或 `master` 的代码 PR 会运行前后端检查，并单独构建 AMD64 镜像。PR 不推送镜像。主分支代码推送、版本标签（`v*.*.*`）和手动发布均需先通过同一版本的前后端检查，再构建并推送 AMD64 和 ARM64 镜像。

## License

[AGPL-3.0](./LICENSE)
