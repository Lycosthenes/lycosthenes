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

## 后端运行与诊断

### 场次和草稿

场次列表、BV 查询、已打标索引、工作台和协作广场使用每场最近成功的识别结果。排队、重试失败或取消期间仍能查看和处理上一份草稿。新一次识别成功且结果为空时，旧草稿停止展示。工作台状态显示最新尝试，编辑、采纳和认领会带上草稿所属的 `draft_job_id`。来源已变化时返回 HTTP 409，刷新后可查看新结果。

待审列表排除已忽略、已采纳和被有效人工切片覆盖的草稿。人工切片的重叠时间只计一次。覆盖达到 50%，或已发生重叠且未覆盖部分少于 60 秒，均视为已覆盖。陈列馆统计保留原有的 35% 重叠去重规则。

自动合并拆分场次时保留历史任务。候选组中存在锁定录像、活跃任务，或多场均有成功识别结果时，系统保留原场次并在合并详情中说明原因。

### 数据库升级和本地修复

首次升级由 `schema_migrations` 顺序记录表结构、预置数据和索引的版本。Web 服务另行执行一次历史草稿与社区求助回填，回填结果与完成标记一起提交。后续重启跳过已完成的步骤。新增持久化字段或索引时，需要在 `backend/internal/database/migrations.go` 的迁移列表末尾追加步骤。

修改录播源的归属或版本规则时，保存配置与修复受影响的录像在同一事务中完成，跳过人工锁定的录像。需要重新检查已配置来源和未关联场次的录像时，在 `backend` 目录显式指定目标数据库并执行本地修复。命令会写入该数据库，完成后直接退出，不拉取 B 站数据，也不启动 AI 任务。

```bash
DATABASE_URL='' SQLITE_PATH=/path/to/biliup_clip.db go run ./cmd/daily-sync -repair-videos-only
```

### 任务中心的运行诊断

管理员可展开「任务中心 → 运行诊断」或读取 `GET /api/v1/admin/tasks/overview` 中的 `diagnostics`。AI 与同步指标按近 24 小时结束的任务统计，快照保留 30 秒。失败率为失败次数除以成功与失败次数之和，包含中断，排除主动取消。没有样本时返回 `null`。执行与排队均值只使用具备有效时间记录的任务。

- 响应缓存最多保留 256 项，键与压缩前后响应的总预算为 16 MiB。场次列表响应缓存 30 秒，场次快照和随机片段池缓存 60 秒。进程内写入成功后按业务范围失效，共享数据库的其他进程每 3 秒检查一次版本。版本写入失败时依靠缓存过期刷新。
- 场次列表按响应缓存命中和未命中分别统计最近 256 个成功请求的处理耗时 P95。未命中时仍可能复用场次快照。快照重建次数及失败数另行统计。
- 慢查询阈值为 1 秒。连接池等待与 SQLite 的 BUSY、LOCKED 错误分别计数。冲突耗时覆盖最终返回这两类错误的整条语句，无法单独测出锁等待时间。缓存与数据库计数在进程重启后清零。

在 `backend` 目录运行场次快照基准。基准使用临时 SQLite 库和 1,000 场合成回放，分别为每场写入 1 次和 5 次识别记录。

```bash
GOGC=50 GOMEMLIMIT=384MiB go test -p 1 ./internal/api -run '^$' -bench '^BenchmarkSessionSnapshot$' -benchmem -count=3 -benchtime=5x
```

### 运行监控

进入 **后台管理 → 运行监控**，默认展示到达 Go 服务的观众请求。可切换到管理、静态资源、健康检查等流量，按请求 ID、BV 号、路由、状态码或来源筛选。展开一行查看响应和快照缓存、已采集的 SQL 与序列化耗时，或追踪关联的外部调用及重试。页面支持暂停刷新和导出当前列表的脱敏 JSON。

点击 **查看链路**，可在同一时间轴查看父请求、并行外呼和重试。对没有父请求的后台任务，点击 **查看操作** 查看该操作的各次尝试。在搜索框粘贴完整的请求 ID 或操作 ID 也可以直接查询。链路面板保留打开时的快照，点击「刷新链路」可更新。

在 **流量与排行** 的接口行点击「查慢请求与错误」，可带着时间范围和接口筛选转到历史记录。留档支持按方法、状态码、路由、错误分类和任务编号检索，并按完成时间翻页。慢请求保留 7 天，错误保留 30 天，重启后仍可查看已留档部分。

实时请求和外呼保存在当前进程的内存中。慢请求、错误及趋势统计每 5 秒批量写入数据库。历史统计可合并连接同一数据库的 Web 和同步进程。浏览器缓存、CDN 命中和油猴直连 B 站可能绕过服务，请求数不能用来推算实际观看人数。

在 **运行监控 → 访问行为** 查看游戏详情打开、回放跳转、主动选版的趋势，以及版本分布和热门游戏、场次前十名。主动选版已包含在回放跳转中，每次点击只算一次。数据从新版网页上线后开始积累，无法得知 B 站是否实际播放。统计上报在实时请求中单列，可用「统计上报」筛选。

网页默认开启匿名访问统计，事件保留 7 天。观众可以在页脚关闭，浏览器开启 DNT 或 GPC 时会自动停用。上报不携带身份、Cookie、搜索词或观看历史，开关不影响本机观看记录。

启动时依次应用尚未执行的迁移。v5 增加两张 HTTP 监控表，v6 增加独立的访问事件表，v7 为历史外呼的操作 ID 增加索引。共享数据库的 Web、`daily-sync` 和 `history-sync` 需要一起更新，旧版程序会拒绝启动在更高版本的数据库上。详见[采集范围、保留期与接口说明](backend/internal/observability/README.md)。

### 提交前检查

在仓库根目录执行以下命令，Go 竞态检测需要启用 CGO 并安装 C 编译器。

```bash
(cd backend && go vet ./... && go test -race ./... && go build ./cmd/...)
(cd frontend && pnpm install --frozen-lockfile && pnpm test && pnpm build)
```

面向 `main` 或 `master` 的代码 PR 会运行前后端检查，并单独构建 AMD64 镜像。PR 不推送镜像。主分支代码推送、版本标签（`v*.*.*`）和手动发布均需先通过同一版本的前后端检查，再构建并推送 AMD64 和 ARM64 镜像。

## License

[AGPL-3.0](./LICENSE)
