# MCP Platform

MCP Platform 是一个用于统一接入、托管、组合和治理 MCP 服务的平台。它提供管理控制台、能力聚合、工具发布集、身份认证、访问控制、声明检查、调用测试、镜像构建与部署，并支持标准 MCP App 的预览和交互。

平台支持三种接入方式：

| 方式 | 适用场景 | 服务由谁运行 |
|---|---|---|
| Git 仓库 | 正式托管、版本化构建和发布 | Manager 编排，进程内执行面构建并部署到 Docker 或 Kubernetes |
| 外部 HTTP MCP | 已有可访问的 Streamable HTTP 服务 | 外部系统 |
| 本地源码 | 本机开发、联调和快速验证 | Manager 进程内执行面 |

## 主要能力

- 注册和同步 Git 仓库，自动扫描单仓库或 monorepo 中的 MCP
- 使用持久化服务目录统一追踪仓库、本地源码、外部接入和部署实例，并检测服务 ID 冲突
- 构建、推送、部署、移除和回滚 MCP 镜像
- 后台发现已托管仓库的新提交（默认每 5 分钟，只更新目录，不自动构建或部署）；发布时固定已查看的提交
- 构建时可为本次任务选择 PyPI 依赖源，任务记录并在失败重试时保留该选择
- 构建记录保留源码、配置和镜像摘要校验；部署后记录各 Gateway 端点的连接及能力验证结果
- 直接接入外部 Streamable HTTP MCP
- 通过 `/mcp` 聚合多个服务，或通过 `/mcp/:serverId` 访问单个服务
- 从不同 MCP 选择工具并发布为独立 `/mcp/publish/:publicationId` 入口
- 通过保留工具 `platform_get_current_user` 向外部客户端和 MCP App 提供当前用户
- 校验 Keycloak JWT，或接收可信前置网关已经验证的 JWT
- 按用户、组和角色控制 MCP 数据面的 `discover` 与 `call` 权限
- 配置下游 Bearer Token、API Key 和固定请求头
- 检查工具、资源、提示词和 MCP App 声明是否完整
- 显示协商后的 MCP 版本、协议代际、服务身份及 `server/discover` 结果
- 执行连接、协议协商、服务身份、Schema、MCP App 与缓存策略检查
- 遵循服务返回的 `ttlMs`、`cacheScope` 响应缓存提示
- 根据 JSON Schema 生成工具参数表单，并保留原始 JSON 调试模式
- 使用官方 MCP Apps SDK 运行 AppBridge、CSP、权限和生命周期流程
- 使用 JSON 文件或 PostgreSQL 保存状态
- 在“调用观测”查看各 Gateway 节点的工具调用累计量与最近 60 分钟趋势（需启用 `GATEWAY_METRICS_ENABLED`）
- 默认部署：Manager 同端口提供 Console 与受平台账号 Session 保护的管理 API；Gateway 提供 MCP 数据面

## 架构

```text
Git repository ──► Manager (Control + Execution Plane)
                         │ Git clone / BuildKit / Deploy
                         ▼
                   BuildKit ──► Registry
                         │
                         └─────────► Docker / Kubernetes MCP
                                             │
Manager ── SSE snapshot / poll fallback ─► Gateway × N
                                             │
External HTTP MCP ────────────────────────────┤
                                             ▼
                                    MCP Host / Agent
```

平台内部把“服务目录”和“运行时注册表”分开：`data/services.json`（PostgreSQL 模式为
`mcp_platform.service_catalog`）保存服务来源、期望/实际状态和最后一次成功的能力快照；
运行时 `McpRegistry` 只维护当前客户端连接。服务断开后仍可通过 `GET /api/service-catalog`
查看历史能力和错误，互不相关的来源占用同一个 `serverId` 时会记录冲突。管理员在 Console
的统一“服务”列表中即可筛选在线和异常服务；在线项进入能力调试，离线项显示来源、状态和能力快照。
离线服务在服务详情页底部的“移除此服务”中删除：`DELETE /api/servers/:id` 会按来源级联，
平台托管的部署会停掉实例并把部署记录与部署操作日志一并清除（镜像快照保留在审计日志里），
外部注册只清注册；本地 `mcp-services` 与仅来自 Git 仓库声明的服务不给删除按钮，只提示修改
对应的 `mcp.yaml`，因为删除注册会被目录扫描或仓库同步重建。仓库页签的“移除”不同：它只停实例，
保留 `stopped` 记录作为部署日志，用 `DELETE /api/deployments/:id`。
官方 MCP Registry 暂不接入；目录只汇总平台已经管理的仓库、本地、部署和外部服务。

开发环境由 `dev:all` 协调启动三个进程：Go Manager、Go Gateway 与 Vite Console。Console 支持
HMR；两个 Go 服务用 `go run` 直接从源码启动（没有热重载，改 Go 代码需重启对应进程）。Manager
默认只监听 `127.0.0.1`，Vite Console 代理 `/api` 并注入一次性内部准入凭据。Docker Compose 里
`manager-go` 是单一容器：Manager 在同一个端口上服务 embed 目录中的 Console 页面；
Manager 镜像构建时会自动编译并内嵌完整 Console；本地直接编译 Go 二进制时才需先准备前端产物。
Manager 持有控制面和执行面，Gateway 是 MCP 数据入口。

## 环境要求

- Go `1.26.8` 或更新版本（以各 `go.mod` 为准）——Manager 与 Gateway 都是 Go 服务；
  npm 脚本优先使用 `GO_BIN`，随后从仓库内 `.go-sdk/`、PATH 和本机已缓存的 Go 自动工具链中选择满足版本要求的版本
- Node.js `^22.22.2`、`^24.15.0` 或 `>=26.0.0` 与 npm——只用于 Console 前端、契约检查与仓库脚本；单独构建、运行和测试 Go 服务不需要 Node.js
- Git
- Docker Desktop 或 Docker Engine（仅在构建、部署镜像时需要）
- 可选：PostgreSQL、Kubernetes、Helm

Windows PowerShell 与 WSL 不应共用同一份 `node_modules`。完整开发环境中的 Go、Node 和 npm 均在 WSL 运行。

## 本地启动

### 1. 可选配置

```bash
cp .env.example .env
```

如果本地没有 Keycloak，请将 `.env` 中的 Keycloak 三项同时清空，并显式启用本地开发身份：

```dotenv
AUTH_MODE=keycloak
DEV_AUTH=true
KEYCLOAK_ISSUER=
KEYCLOAK_AUDIENCE=
KEYCLOAK_JWKS_URI=
```

`DEV_AUTH=true` 会让匿名请求以内置 `developer` 用户和 `mcp-admin` 角色运行，只适合本机或可信开发网络。

### 2. 启动完整开发环境

```bash
bash scripts/run-dev.sh
```

启动器会在 WSL 中安装缺失的 Console 依赖。`npm run dev` 和 `npm run dev:all` 是直接调用底层启动器的兼容入口；
只调试 Console 时可运行 `npm run dev:console`（需要另有一个 Manager 在 `VITE_PLATFORM_URL` 指定的地址上）。

Windows PowerShell 可直接调用 WSL 内的 Go、Node 和 npm 启动完整开发环境：

```powershell
.\scripts\run-dev.ps1
```

两个入口共用同一套启动器；若
`node_modules` 来自另一个操作系统，启动器会按当前 WSL 环境执行 `npm ci` 重装。
旧版脚本误将本地状态写入 `apps/manager-go/data`；JSON 后端启动时，由 Go Manager 在获取状态锁后导入根目录尚不存在的状态文档和配置，保留原文件。显式配置的其他路径不自动导入；直接启动 Go 与一键启动使用同一规则。

同一份状态只允许一个 Manager。重复启动会报告 `manager state is already in use`；先停止原进程再重试，保留 `.manager.lock` 文件。文件存在不代表进程仍持锁。

默认地址：

| 服务 | 地址 |
|---|---|
| Console（Vite dev server） | `http://localhost:5173` |
| Manager（控制面 + 管理 API） | `http://localhost:8080` |
| Gateway MCP | `http://localhost:8090` |

`dev:all` 会启动 Go Manager、Go Gateway 和 Vite Console。通过 WSL 一键脚本启动时，首次会在 WSL
安装固定版本的 Air；Air 轮询 Go 源码并自动重编译、重启 Manager 和 Gateway，Console 使用 Vite HMR。
本地源码 MCP 由 Local Supervisor 按服务监听并重启。管理操作统一从 Console 进入，直接请求 Manager `/api` 会因缺少 Console
内部凭据被拒绝。端口被占用时脚本会自动选择空闲端口，并打印最终地址。

只运行 Manager（仅用于定向调试；Gateway 需另行启动）：

```bash
cd apps/manager-go && go run ./cmd/manager
```

### 3. 构建生产产物

```bash
# Console 前端（产出 apps/console/dist）
npm run console:build

# 发布带完整 Console 的 Manager 时，把前端产物复制进 Go embed 目录，再编译 Manager
make -C apps/manager-go console

# Go 服务（产出各自的 dist/）
cd apps/manager-go && make build
cd ../gateway-go && make build
```

生产环境使用两个独立镜像（`manager-go`、`gateway-go`），见「部署」。必须完整配置 Keycloak，
或部署在已经强制验证 JWT 的可信入口之后。本地直接跑 Manager 二进制时若要由它提供 UI，可以
先执行上面的 `make console` 再编译，也可以设置 `CONSOLE_DIST_DIR` 指向 `apps/console/dist`
（开发环境由 Vite 提供前端，无需该变量）。

平台运行模式是互斥的：`PLATFORM_HOSTING_MODE=local` 只启动本地源码 Supervisor，
`PLATFORM_HOSTING_MODE=git` 只启用仓库、构建和镜像部署能力。后端会对当前模式不支持的 API
返回 `409 PLATFORM_CAPABILITY_UNAVAILABLE`，而不只是由 Console 隐藏入口。Git 模式启动时会校验
Docker/Kubernetes、BuildKit 与 `IMAGE_NAMESPACE`；local 模式会校验源码和运行目录可读写。

本地源码监听可用 `LOCAL_MCP_WATCH_POLL_MS`、`LOCAL_MCP_WATCH_EXTENSIONS`、
`LOCAL_MCP_WATCH_FILES` 和 `LOCAL_MCP_WATCH_IGNORE` 调整。Supervisor 按单个 MCP 隔离收敛，
进程崩溃后指数退避恢复；源码更新时先启动并验证新实例，再停止旧实例。环境变量优先级为：
宿主安全变量/`inheritEnv` < `envFile` < `mcp.yaml` < Console 本地运行覆盖 < 平台托管变量。
本地源码服务可在“连接与运行 → 运行环境”中覆盖单个变量、引用 Secret 或移除变量；配置保存在
`MCP_DATA_DIR/local-runtime-configs.json`，不会改写源码，保存后仅协调重启对应 MCP。`PORT` 与
`MCP_PORT` 由本地进程监督器保留，不能覆盖。
旧实例默认保留 20 秒，覆盖 Gateway 的快照同步和能力重建窗口，可通过
`LOCAL_MCP_DRAIN_MS` 调整。
Manager 发布路由后会等待 Gateway 完成能力重建，再更新 Console 清单；等待上限可通过
`GATEWAY_APPLY_TIMEOUT_MS` 调整（默认 15 秒）。“同步能力”也会强制发布新快照，因此即使
Git 模式中的新镜像沿用相同内部 URL，工具、资源与提示词列表也会重新读取。
设置 `LOCAL_MCP_WATCH_IGNORE` 时会替换默认忽略目录；因此需要同时列出仍要忽略的
`node_modules`、`.venv` 等目录。该范围也用于热重载内容指纹。

## 接入 MCP

> 想按「选接入方式 → 写清单 → 部署 → 验证 → 开多副本/自动伸缩」的顺序一次做完，直接看
> **[MCP 接入指南](docs/mcp-integration-guide.md)**（含上线检查表、依赖阶梯与常见失败定位）。
> 下面三节是三种接入方式本身的说明。

### Git 仓库托管

一个仓库可以包含一个或多个 MCP。每个 MCP 至少需要一个 `Dockerfile`，并可用 `mcp.yaml` 声明构建和运行参数：

```text
my-mcps/
├─ weather/
│  ├─ Dockerfile
│  ├─ mcp.yaml
│  └─ src/
└─ reports/
   ├─ Dockerfile
   ├─ mcp.yaml
   └─ src/
```

最小 `mcp.yaml`：

```yaml
id: weather
displayName: Weather MCP

runtime:
  port: 8080
  healthPath: /health
  mcpPath: /mcp
  env:
    LOG_LEVEL: info
```

容器必须监听 `0.0.0.0:<runtime.port>`，健康检查地址必须返回 2xx，并在 `mcpPath` 提供 Streamable HTTP MCP。

> 同一个后端要暴露多个 MCP 端点（例如 `/mcp1`、`/mcp2` 两个不同方向的 MCP）时，用 `runtime.endpoints`
> 一次声明：平台仍只构建一个镜像、部署一个工作负载（K8s 上一个 Deployment，默认 1 个副本，可声明多副本），
> 部署成功后每个端点会各自注册成一个网关服务
> （serverId 默认 `<mcpId>-<路径段>`，如 `weather-mcp1`，可在清单里覆盖），通过 `/mcp/:serverId` 访问。
> 详见 [MCP 目录规范](docs/mcp-directory-spec.md) 的「多端点」小节。

本地使用 Git 托管模式前，可先启动 Registry 和 BuildKit：

```powershell
node scripts/run-build-infra.mjs up
```

然后在 Console 中注册仓库、同步扫描、构建并部署。目录识别、字段默认值和 Dockerfile 示例见 [MCP Git 仓库目录规范](docs/mcp-directory-spec.md)。

生产环境也可通过 `MCP_REPOSITORIES_FILE` 声明仓库并将 Console 仓库配置改为只读；Compose 和 Kubernetes 的挂载示例、浅克隆与部分克隆的传输边界见 [Git 仓库配置与同步](docs/mcp-directory-spec.md#仓库注册与同步)。

不要把 Token、密码或私钥写入 `mcp.yaml`。仓库认证和下游认证使用 Secret 引用；业务容器的敏感运行参数应由仓库外的部署机制注入。

**SSH 部署公钥**：在 Console「设置 → Git 仓库」注册仓库时把认证方式选为 `SSH Key`，填好仓库 ID 后点
「生成密钥对」，平台会为该仓库生成并持久化一把专属 Ed25519 密钥，并展示可一键复制的公钥
（复制按钮在 HTTP 访问 Console 时同样可用）。把公钥添加到 Git 服务上**这一个仓库**的部署公钥即可：
Gitea 等把部署公钥绑定到单个仓库，一把公钥不能给多个仓库复用，所以每个仓库各生成一把。
密钥由平台保管，`DATA_BACKEND=postgres` 时入库 `mcp_platform.ssh_deploy_key`（行 id `repo:<仓库 ID>`），
更新容器或重新部署都不会丢失；同一表单里的「重新生成」用于轮换（轮换后须回 Git 服务更新公钥）。
删除仓库不会删除已生成的密钥，重新注册同名仓库会复用同一把，Git 服务上的公钥无需重配；密钥只由
这个接口显式生成，拉取/构建不会隐式新建。
也可以用 `PUT /api/repositories/{id}` 的 `secretRef` 显式指定外部私钥，或用
`MCP_GIT_SSH_SECRET=env:GIT_DEPLOY_KEY` 配置平台级兜底密钥；私钥解析顺序为
仓库 `secretRef` → 仓库专属密钥 → `MCP_GIT_SSH_SECRET` → 平台兜底密钥。

### 外部 HTTP MCP

已有 Streamable HTTP MCP 可以直接在 Console 的“外部 MCP 服务”中注册，也可以写入 `config/platform.json`：

```json
{
  "mcpServers": {
    "reports": {
      "displayName": "Reports MCP",
      "transport": "http",
      "url": "http://reports:8080/mcp",
      "enabled": true,
      "expose": true
    }
  }
}
```

需要下游认证时，在服务的“连接”页配置 Bearer Token 或 API Key。平台保存 Secret 引用，不回显真实凭据：

```json
{
  "downstreamAuth": {
    "reports": {
      "type": "bearer",
      "secretRef": "env:REPORTS_MCP_TOKEN"
    }
  }
}
```

Secret 引用支持 `env:NAME`、`file:/absolute/path` 和 Docker Secret 名称。入口用户 JWT 与下游服务凭据用途不同：前者标识当前用户，后者用于 Platform 连接下游服务。

### 本地源码托管

本地开发与 Git 托管共用 `Dockerfile + mcp.yaml`。`build` 和 `runtime` 仍用于正式镜像构建部署；可选的 `development` 只描述本地源码进程：

```yaml
id: weather
displayName: Weather MCP

development:
  runtime: node
  startCommand: [node, server.mjs]
  envFile: .env.local
  inheritEnv: [WEATHER_API_TOKEN]
  env:
    PORT: "${PORT}"

build:
  context: .
  dockerfile: Dockerfile

runtime:
  port: 8080
  healthPath: /health
  mcpPath: /mcp
```

把仓库格式的服务放在仓库根目录的 `mcp-services/` 后，Manager 读取 `development` 并通过 Runtime Control
下发期望状态，Manager 进程内的执行面直接启动 Node、Python 或普通命令，不构建开发镜像。`${PORT}` 会替换为平台分配的端口；`runtime.env` 是本地和生产共用的非敏感环境变量，`development.env` 可以覆盖本地值。

新发现的服务在安装依赖期间会先显示为“启动中”；Console 服务页每 5 秒刷新列表与状态。

源码、依赖、`.env.local` 或清单变化时，只重启对应服务。`development` 不参与 Git 镜像构建和正式部署；没有该段的服务只参与仓库构建，不会作为本地源码进程启动。旧的 `mcp.json` 和 `.mcp.json` 不再用于本地发现。

## MCP 入口与代理规则

| 地址 | 用途 |
|---|---|
| `/mcp` | 聚合当前用户有权发现的全部 MCP |
| `/mcp/:serverId` | 单个 MCP 的透明代理入口 |
| `/mcp/publish/:publicationId` | 工具发布集的独立 MCP 入口 |
| `/health` | Platform 或 Gateway 健康检查 |
| `/api/*` | Console 管理 API |

聚合入口保留下游工具名、Schema、`_meta`、资源 URI、MIME 和返回结果。如果多个服务声明同名工具、同名提示词或相同资源 URI，平台会报告冲突；此时使用 `/mcp/:serverId` 可绕过聚合命名冲突。

所有 Gateway MCP 入口都会声明平台保留工具 `platform_get_current_user`。调用方无需传参数，Gateway
直接返回本次请求解析出的标准用户对象，包括可用的 `subject`、`username`、`tenantId`、
`departmentId`、`departmentName`、组和角色；不会返回原始 Token 或完整 JWT claims，也不会把该调用
转发给下游 MCP。

Console 的“发布集”页面可以从已注册且已连接的 MCP 服务中选择普通工具，调整对外工具名后发布成
独立 MCP。发布时 Manager 固化工具描述及其 SHA-256，Gateway 只暴露当前生效修订版，并在来源工具
描述漂移时失败关闭，要求管理员重新校验和发布。草稿修改不会影响当前生效版本。MCP App 工具的
UI Resource 仍由来源 MCP 实时提供，Gateway 在发布集权限下转发 `resources/read`；跨来源的相同 App
URI 会在发布时被拒绝。动态 `resource_link` 以发布集为作用域记录，避免多个独立入口串用资源。

发布集授权使用虚拟资源 ID `publication:<publicationId>`。默认的 `serverId: "*"` 授权会覆盖发布集；
收紧 ACL 时可单独向该虚拟 ID 授予 `discover` 和 `call`，无需向调用者公开来源服务权限。

Gateway 支持 MCP 2026-07-28 的官方 Tasks 扩展（`io.modelcontextprotocol/tasks`）。只有调用方和目标
下游都声明该扩展时，`tools/call` 才允许返回 task；后续 `tasks/get`、`tasks/update`、`tasks/cancel`
仍由 Gateway 转发，并在每次请求重新校验用户与 `call` 权限。平台返回的 task ID 是带签名的路由令牌，
绑定调用用户、来源服务和发布集授权范围，因此可跨 Gateway 副本使用且不能被调用方改写。建议单独配置
`GATEWAY_TASK_SECRET`；未配置时依次复用下载签名密钥和 Gateway 控制密钥。轮换时先设置
`GATEWAY_TASK_SECRET_PREVIOUS`，待旧 task 的 TTL 结束后再移除。客户端还可以通过
`subscriptions/listen` 订阅任务状态，Gateway 在同一 SSE 流发送 `notifications/tasks`；断线后继续用
`tasks/get` 补齐状态。操作方式见 [Tasks V2 指南](docs/mcp-tasks-v2-guide.md)。两种生产拓扑的
推送验收仍按[需求基线](docs/requirements.md)执行。

入口请求头不会整体透传到下游。Platform 会终止并校验入口 `Authorization`，不会转发 Cookie 等用户凭据。下游固定请求头由服务配置提供；协议请求头会按协商后的 MCP 版本生成。工具参数 Schema 中合法的 `x-mcp-header` 声明会映射为对应的 MCP 参数请求头。

Platform 会将已验证的当前用户和请求 ID 绑定到下游调用上下文。下游接入方式见
[MCP 下游用户身份接入指南](docs/mcp-user-identity-guide.md)：Python 服务使用
[Python 用户上下文参考代码](examples/platform-user/platform_user.py)，TypeScript 服务使用
[TypeScript 用户上下文参考代码](examples/platform-user/platform_user.ts)。平台当前没有对外发布的
npm/Python SDK；平台自身也没有对外发布的共享包，下游项目请直接复制上面的参考代码。

## 认证与权限

Console 和 Manager 管理 API 使用平台自有账号体系。首次打开 Console 时创建管理员，后续通过
Manager Session Cookie 登录。管理员可管理全部 MCP 和平台账号；项目账号只能查看和操作其
`mcpIds` 中分配的 MCP。该账号体系独立于 Keycloak，不会被注入下游 MCP，也不能充当 MCP 调用者。
管理员在 Console「设置 → 账号与权限」中创建账号并分配 MCP；当前登录账号和退出入口位于侧栏底部。

Console 中单独配置的 **Playground 模拟用户** JWT 只用于工具、资源、Prompt、MCP App Playground
以及 `platform_get_current_user` 调试，不参与服务列表、仓库、设置、部署等平台管理操作。清空该 JWT
时，上述调试请求按匿名 MCP 客户端执行。页面会分别展示当前“平台账号”和“Playground 模拟用户”，
避免把管理权限误认为 MCP 调用权限。

外部 MCP 客户端仍通过 Gateway 的标准 `Authorization: Bearer <JWT>`（或协议约定的 `_meta.token`）
传入调用身份；Console 使用独立的调试请求头，避免模拟身份被误用于管理 API。

Keycloak 模式：

```dotenv
AUTH_MODE=keycloak
KEYCLOAK_ISSUER=https://keycloak.example.com/realms/company
KEYCLOAK_AUDIENCE=mcp-platform
KEYCLOAK_JWKS_URI=https://keycloak.example.com/realms/company/protocol/openid-connect/certs
```

三项 Keycloak 配置必须同时填写。Platform 会验证签名、issuer、audience 和有效期，再通过 `claimMapping` 解析用户、租户、组和角色。

可信网关模式：

```dotenv
AUTH_MODE=trusted-gateway
```

该模式只由 Gateway 使用；Compose 和 Helm 会把配置注入 Gateway。Manager 不解析任何用户 JWT。

此模式允许请求不携带 Token；无 Token 时使用无角色的匿名用户上下文。携带 `Authorization: Bearer <JWT>` 时，Platform 只解码并映射用户信息，JWT 的真实性与有效性全部由前置网关保证。因此必须通过网络隔离禁止用户绕过前置网关直连 Platform。JWT 至少需要包含可用于建立用户上下文的 `sub` 和 `iss`。

Keycloak 模式同样允许无 Token 请求使用匿名上下文；一旦提供 Token，平台仍会验证签名、issuer、audience 和有效期，验证失败不会降级为匿名请求。Token 用于补充并向下游传递真实用户信息，不作为 MCP 服务目录的展示门槛。

纯内网模式（不做用户认证）：

```dotenv
AUTH_MODE=none
ANONYMOUS_SUBJECT=intranet-user
ANONYMOUS_ROLES=mcp-admin
```

`AUTH_MODE=none` 是给“纯内网、无需任何用户认证”场景的一等模式，只影响 Gateway 的 MCP 调用身份处理。
匿名请求会以 `ANONYMOUS_*` 配置的身份运行，因此 `accessGrants` 仍然生效（默认身份带 `mcp-admin` 角色）；
任何 `Authorization` 头会被忽略而不是校验。**只有在该网络不可被非信任客户端访问时才可使用。**

### 三个认证平面

平台管理身份、MCP 调用身份和服务间认证彼此独立，`AUTH_MODE=none` 只会关闭 MCP 调用身份认证：

- **平台管理身份**：由 Manager 自有账号、Session Cookie、`admin` / `project` 角色和账号的 `mcpIds`
  控制；用于 Console 和 Manager 管理 API，不依赖 Keycloak。
- **MCP 调用身份认证**：由 `AUTH_MODE` 控制（`keycloak` / `trusted-gateway` / `none`）；不用于 Console 管理权限。
- **服务间认证**：`GATEWAY_CONTROL_TOKEN`，用于 Gateway 拉取路由快照、共享动态资源路由表，以及 Manager 只读探测 Gateway MCP 能力
  （`/internal/*`）。它始终开启、失败关闭（未配置时拒绝而不是放行）且比较是常量时间的；
  生产环境缺少它时 Manager 拒绝启动，Compose/Helm 也会直接报错。`run-dev-all.mjs` 会为每次
  开发运行生成一个临时值，因此本地无需手工配置。

`config/platform.json` 中的 `accessGrants` 定义 MCP 数据面授权：

- `discover`：服务是否出现在能力清单中
- `call`：是否允许调用工具、读取资源和获取提示词
- `manage`：保留字段；当前 MVP 不据此限制平台配置、仓库、构建和部署

默认配置向已完成 Token 验签的用户授予 MCP 发现和调用能力，不依赖 Keycloak 自定义角色；如需租户、用户组或角色隔离，可再收紧 `accessGrants`。`accessGrants` 只约束 Gateway 数据面，不替代 Manager 的平台账号和 `mcpIds` 管理授权。

首次启动会以 [平台配置示例](config/platform.example.json) 为模板创建 `config/platform.json`。示例文件只负责首次初始化：文件模式下，已有 `platform.json` 后再次修改示例不会覆盖正式配置；PostgreSQL 模式下，已有 `mcp_platform.platform_config` 记录后以数据库内容为准。

因此**旧版本部署不会自动获得新的默认授权**。2026-09-17 之前的默认只开放了名为 `test` 的服务，外加 `mcp-admin` 角色——如果你们的 IdP 不签发该角色，表现就是"Console 里所有服务都看得见，但一调用就 `Not authorized ... lacks the "discover" grant`，而且 caller 的 `roles` 只有 IdP 默认角色"。启动时如果 `accessGrants` 与那份旧默认**完全一致**，平台会自动升级为当前默认并打印 `[config] accessGrants ... Upgraded to the current default` 警告；只要有过任何改动（增删规则、改动作、改 serverId、调换顺序之外的自定义）就完全不动。想手工收紧或改写，用 `PUT /api/access-grants`（整体替换，改完立即推给 Gateway）。

部门转换由 Gateway 完成：它从已验证/可信上游传入的 JWT 读取 `wecom_department_ids`，通过 Platform 自己的 FastDB `/v1/query` 客户端查询 `public.department.wecom_department_id`，并把匹配行的 `dept_id`、`dept_name` 分别写入下游用户上下文的 `departmentId`、`departmentName`。JWT 有多个部门时按 JWT 数组顺序取第一个有效映射，不再维护静态部门优先级。配置 `GATEWAY_FASTDB_SERVICE_URL`、`GATEWAY_FASTDB_ACCESS_TOKEN`、`GATEWAY_FASTDB_DATABASE` 后启用；三项必须同时提供。该协议和凭据完全属于 Platform Gateway，不依赖 data-entry MCP，也不会透传给下游 MCP。具体说明见 [MCP 下游用户身份接入指南](docs/mcp-user-identity-guide.md#部门映射)。

Manager 镜像会携带初始化模板。升级已有 Compose volume、Kubernetes PVC 或 PostgreSQL 配置时，会自动移除旧的 `strategy` / `priorityIds` 字段，只保留部门 claim 来源和未映射策略。

## 声明检查与 MCP App

Console 会读取下游的工具、资源和提示词清单，并检查：

- 工具名称、描述、输入与输出 Schema
- `required`、枚举、嵌套字段和 `x-mcp-header` 的可达性
- MCP App 工具与 UI Resource 的 URI 引用关系
- `text/html;profile=mcp-app` MIME、资源读取结果和安全元数据
- `_meta.ui.csp`、`_meta.ui.permissions` 与官方 Schema 的一致性
- `structuredContent` 与工具 `outputSchema` 的一致性
- App 专用工具的可见性声明

工具测试台会根据 JSON Schema 生成表单，并提供原始 JSON 模式。MCP App Playground 使用 `@modelcontextprotocol/ext-apps` 的 AppBridge 与 iframe 通信，支持 App 发起工具调用、资源读取、链接打开、文件下载、尺寸调整和全屏切换。

Platform 透明保留工具 `_meta`、UI URI、HTML 和 MIME。外部 MCP Host 仍需自身支持 MCP Apps，才能渲染 App 并建立 Host 与 App 的桥接。

服务详情的“检查”页会对现代协议调用 `server/discover`、对兼容协议调用 `ping`，并在同一页面汇总
连接、协议协商、服务身份、工具 Schema、MCP App 引用和缓存提示。`GET /api/servers/:id/check` 可直接
读取同一份机器报告。`POST /api/servers/:id/conformance` 是兼容路径，由 Manager 用 Go 原生客户端
执行只读的平台协议与 MCP App 检查，并运行已移植的官方服务端列举场景。报告列出当前 Go 移植版的
官方要求集覆盖率；完整官方一致性判定仍应在专用测试服务上与官方运行器对照。

两个 Go 服务共用 [MCP Apps Go 服务端辅助包](packages/go-mcp-apps/README.md)：按 MCP Apps
`2026-01-26` 稳定版检查工具元数据和 `resources/read`，兼容旧式 `ui/resourceUri`。
辅助包使用官方 MCP Go SDK v1.8.0；Gateway 下游和 Manager 原生检查优先协商当前核心版本
`2026-07-28`，并兼容旧版 `2025-03-26`。UI-only 资源可不出现在 `resources/list`。

Tasks 扩展的 Go 契约位于 [go-mcp-tasks](packages/go-mcp-tasks/README.md)，按官方 `2026-07-28`
稳定规范提供能力声明、类型化任务结果、`tasks/*` 方法注册和请求、结果检查。Gateway 使用它校验
下游 task handle 与任务更新请求，Manager 报告 Tasks 扩展声明是否符合当前协议。共享契约包检查
通用 `capabilities.extensions` 声明，未知扩展保持可透传。

[MCP Conformance Go 移植包](packages/go-mcp-conformance/README.md)以官方仓库固定提交为参考，
已实现冻结服务端必需场景 2025-11-25 的 30/30 项和 2026-07-28 的 37/37 项；完整执行需要
专用 fixture 服务及 `-fixtures` 参数。客户端角色的固定必需场景已有 Go 实现：18/18、32/32。
固定官方提交注册的全部 65 个服务端、48 个客户端和 3 个授权服务器场景均有 Go 入口，包含
Tasks、Skills、旧版 OAuth 和 DPoP；选定的客户端场景已用官方 TypeScript 参考客户端验证。
全部检查分支的结果尚未逐项与官方运行器做差分对照。
Manager 只对生产服务运行三个只读列举场景，不能将其报告解释为完整一致性认证。

MCP 协议没有统一的工具文件参数类型。需要在测试台选择本地文件时，可以在 `config/platform.json` 的 `playground` 中配置参数适配：

```json
{
  "playground": {
    "reports": {
      "tools": {
        "upload_report": {
          "fileInputs": {
            "content_base64": {
              "encoding": "base64",
              "accept": ["application/pdf"],
              "maxSize": 10485760,
              "filenameArgument": "filename"
            }
          }
        }
      }
    }
  }
}
```

支持 `base64` 和 `data-uri`。默认 JSON 请求体上限为 16 MiB，可通过 `MAX_JSON_BODY_BYTES` 调整。

## 服务实现（Go）

平台的两个服务都是 Go：`apps/manager-go`、`apps/gateway-go`，共享契约在
`packages/go-contracts`（module `github.com/mcp-platform/contracts`，两个服务通过
`replace` 指向本地路径）。Console 仍是 React + TypeScript 前端（`apps/console`），它的构建
产物被内嵌进 Manager 二进制，并由 Manager 在同一个端口上服务。

> 仓库曾经同时存在一套 Node/TypeScript 实现（`apps/manager`、`apps/gateway` 与
> `packages/contracts`、`packages/keycloak-identity`、`packages/mcp-yaml`、
> `packages/mcp-user-context` 等）。它已被删除，现在只有 Go 实现；历史与决策见
> [Go 重写阶段记录](docs/archive/go-rewrite-roadmap.md)。Go 源码里的注释仍会提到那些被删掉的 TS 文件，那是移植
> 溯源（"该文件移植自 X"），不是仍然存在的路径。

### 构建与校验

```bash
(cd apps/manager-go && make build)  # 产出 dist/manager
(cd apps/gateway-go && make build)  # 产出 dist/gateway
# 需要可读栈时用 make build-debug（保留符号）

# Go 服务检查可直接使用 Go 工具链，不依赖 Node.js
(cd apps/manager-go && go test ./... && go vet ./...)
(cd apps/gateway-go && go test ./... && go vet ./...)

npm run go:check                   # 七个 module 的 gofmt / build / vet / test / -race
npm run go:check:fast              # 同上，跳过 -race
```

`(cd apps/manager-go && go run ./cmd/manager db-check)` 只检查已配置数据库，连接默认只读，不执行迁移、建表或写入默认配置；发现差异时返回非零退出码。正常启动 Manager 才会执行受单写者保护的 schema 初始化。

CI 已配置临时 PostgreSQL。单独运行集成测试时，将 `MANAGER_TEST_POSTGRES_DSN` 指向临时测试库；它覆盖状态存储、会话锁竞争、正常释放和持锁连接被终止后的退出通知。未设置时这些数据库集成测试会明确跳过。

### 容器与 Compose

两个 Go 镜像都可以**从干净 clone 直接构建**（构建上下文是仓库根，因为 module 通过
`replace` 引用 `packages/go-contracts`）：

```bash
docker build -f deploy/docker/Dockerfile.manager-go -t mcp-platform/manager-go .
docker build -f deploy/docker/Dockerfile.gateway-go -t mcp-platform/gateway-go .
# 或经 compose
npm run docker:build
docker compose --env-file deploy/docker/.env -f deploy/docker/compose.yaml up -d manager-go gateway-go
```

Manager Dockerfile 会在独立的 Node 构建阶段运行 `npm ci` 和 `npm run console:build`，
再把产物复制进 Go embed 目录。从干净检出构建的镜像因此直接包含完整 Console，
不需要在宿主机预先编译或修改仓库中的 embed 文件。最终运行镜像与单独的 Go 构建、测试均不依赖 Node。

`manager-go` 与 `gateway-go` 就是 compose 的默认栈（不再有 profile）。Manager 使用 `state`
卷保存控制面状态，Gateway 使用独立的 `gateway-go-state` 卷保存本地 LKG 与审计回退文件。

`manager-go` 与 `gateway-go` 两个镜像现在都是 **distroless/static**，`manager-go` 里
**没有任何 CLI**：Docker 驱动用 moby client 说 Engine API，镜像构建用 buildkit/client 说
BuildKit 网关协议（内置 `dockerfile.v0` 前端），catalog 同步用 go-git（SSH 私钥在进程内解析），
Kubernetes 驱动与网关节点发现用 client-go 直接读挂载的 service account。不再需要
docker CLI / buildx / git / openssh-client / kubectl，也没有 apt 层——这正是镜像从 515MB
降到约 90MB 的原因。`manager-go` 没有 shell 也没有 curl，所以容器健康检查用镜像自带的子命令
`/manager healthcheck`（它对 `127.0.0.1:$PORT/health` 发一次请求）；HTTP 端点仍是
`/health`、`/health/live`、`/health/ready`。

`scripts/check-go.mjs` 按 `GO_BIN` → 满足版本要求的 `.go-sdk/` → PATH → 本机已缓存的 Go 自动工具链的顺序选择工具链。
验证时使用 `GOTOOLCHAIN=local`，构建过程不会自动下载其它版本。CI
只需运行 `npm run go:check`。

### 记录在案的行为差异

下面几条是 Go 实现相对**已被删除的** Node 实现的有意差异。登记在此是为了让它们继续被当作
决策而不是回归：

- **方法不允许**：Node 对已知路径的其它方法一律 404 `Not found`；Go 返回 405 并带
  `Allow` 头。405 是 HTTP 对该情形的定义，客户端/代理可以据此发现支持的方法，而不会
  误判端点不存在。
- **静态资源**：Node 在未配置 `CONSOLE_DIST_DIR` 时对任何资源返回 404；Go 返回内嵌的
  占位 shell（200）。Console 内嵌进 Manager 二进制后，二进制**总归有东西可服务**，
  `GET /` 返回 200 才是对该构建的诚实描述；内嵌了真实 bundle 的构建两种行为一致。

Go 网关接受四个命令行参数（`--port` / `--control` / `--lkg` / `--audit`，
`--name=<v>` 与 `--name <v>` 两种写法都支持），命令行优先于同名环境变量。两处比 Node 版更严：
端口值非法时**直接报错退出**（不再静默回落到默认端口），字符串参数给空值时忽略、仍用环境
变量；与网关无关的参数不会影响配置。

### 当前实现与需求基线

历史迁移记录见[Go 重写阶段记录](docs/archive/go-rewrite-roadmap.md)；它的待办状态不代表当前进度。
已确认的产品范围和初始服务目标见[需求基线](docs/requirements.md)。本地源码托管（`mcp.yaml`
源发现与本地进程托管）已接线：local 模式且启用源发现（`--source-mcp` 或
`ENABLE_SOURCE_MCP=true`）时，`/api/settings/mode` 的 `localSupervisor` 与
`sourceDiscovery` 会如实报 `true`。

Manager 的 `/conformance` 兼容 API 已改为 Go 原生平台检查，不依赖 Node CLI。
它覆盖平台可直接验证的协议与 MCP App 声明，不能替代官方 Conformance 套件。

## 部署

Docker Compose 发布 `manager-go`（`deploy/docker/Dockerfile.manager-go`）与 `gateway-go`
（`deploy/docker/Dockerfile.gateway-go`）两个镜像。Manager Dockerfile 在独立构建阶段生成 Console，
再将完整 UI 内嵌进 Go 二进制。Manager 在同一个端口提供 UI 与 API，因此容器只发布一个端口。
Manager 运行镜像不含 Node 或任何 CLI（见上）：Kubernetes 驱动与网关节点发现都走 client-go，
Docker 驱动走 Engine API，构建走 BuildKit 网关协议，catalog 同步走 go-git。
Helm chart 部署同样的两个镜像；Manager Service 默认为 ClusterIP，Manager Ingress 默认关闭。

### 构建镜像

```bash
npm run docker:build                       # 使用 deploy/docker/.env（缺失时回退 .env.example）
npm run docker:build -- --tag=2024.1 --prefix=registry.example.com/mcp
```

Windows PowerShell 可直接调用 Docker，宿主机不需要 npm 或 Node（Manager 的 Docker 构建阶段会使用 Node）；默认 Tag 为当前时间
`yyyyMMddHHmmss`：

```powershell
.\scripts\build-images.ps1
.\scripts\build-images.ps1 -ImagePrefix registry.example.com/mcp
.\scripts\build-images.ps1 -Tag 20260920113623
```

脚本优先读取 `deploy/docker/.env`，构建前检查 FastDB 三项是否成组配置，并只显示
Token 已配置/未配置，不输出 Token 内容。使用 `-DryRun` 可以只查看最终 Docker 命令。

受限网络可用构建参数覆盖下载源：

| 构建参数 | 默认值 | 用途 |
|---|---|---|
| `GOPROXY` | Dockerfile 默认 `https://proxy.golang.org,direct`；Compose 默认 `https://goproxy.cn,direct` | Go module 代理；受限网络可覆盖构建参数 |

这些变量既可用 `--build-arg` 传入，也可写进 `deploy/docker/.env`（compose 会自动读取）。

两个镜像都不再需要 Debian apt 镜像源：`manager-go` 的运行阶段从 distroless 起，`gateway-go`
也是。以前那两个参数（`DEBIAN_MIRROR`、`DOCKER_APT_BASE`）已随 docker CLI/buildx 一起删除，
传入它们不会报错但不再有任何作用。

### Docker Compose

```bash
cp deploy/docker/.env.example deploy/docker/.env   # 按注释填写
docker compose --env-file deploy/docker/.env -f deploy/docker/compose.yaml up -d --build
# 已安装仓库 npm 工具时，也可用 npm run docker:up 作为上述命令的包装
```

`deploy/docker/compose.yaml` 是唯一的 Compose 拓扑：`manager-go`（Console 与 Manager 同容器）、
内置（可选）registry、buildkitd 和一个 `gateway-go` 数据面副本。Console 默认位于
`http://localhost:8081`，由 Manager 自己提供（不再有独立的 nginx 反代与内部 Manager 端口）；
MCP Gateway 默认位于 `http://localhost:8090`。
Manager 独占状态卷并
持有执行面（Docker runtime socket 只挂给 Manager），Gateway 使用自己的 LKG 状态卷。
Compose 使用独立 credential volume 在 Manager 内部共享自动生成的 Git SSH 私钥
（包含每个仓库的专属密钥，位于 `<数据目录>/ssh/repos/<仓库 ID>/`）；
也可用 `MCP_GIT_SSH_SECRET=env:GIT_DEPLOY_KEY` 接入外部密钥。

`DATA_BACKEND=postgres` 时，Manager 与 Gateway 共用同一个 `DATABASE_URL`（Gateway 可用
`GATEWAY_DATABASE_URL` 覆盖为最小权限角色）。表由 Manager 创建，Gateway 不需要 DDL 权限。

需要多个数据面副本时，复制 compose 文件中的 `gateway-go` 服务即可：每个副本要有自己的
`GATEWAY_INSTANCE_ID`、发布端口与独立的数据卷。

Gateway 的 LKG 快照与审计文件写在 `/app/data`（`gateway-go-state` 命名卷）——接入
PostgreSQL 后审计改写入 `mcp_platform.audit_event`，这个文件退化为数据库不可用时的回退路径。
Manager 的 Git 部署密钥写在 `/app/ssh-keys`（`git-ssh-key` 卷）。这些挂载点都由镜像在切换到
非 root 的 `nonroot`（uid 65532）用户之前创建并授权；
若卷已存在且非空（旧镜像或 root 身份写入过内容），需要手动修一次属主，见
[常见问题](#docker-部署后写入-eacces-permission-denied)。

### Kubernetes

```bash
helm install mcp deploy/helm/mcp-platform \
  --set image.repository=<registry>/platform \
  --set image.tag=<tag> \
  --set gatewayImage.repository=<registry>/gateway \
  --set gatewayImage.tag=<tag> \
  --set auth.existingSecret=mcp-platform-auth
```

Helm 运行时为两个工作负载：单副本 Manager（控制面 + 执行面 + 内嵌管理 UI，`Recreate` 策略）
与多副本 Gateway。Gateway 通过 `gateway.replicas` 独立水平扩展，每个副本只持有私有 LKG。

多副本部署的三件事（Helm 默认已配好前两项）：

1. **滚动更新不中断**：`maxUnavailable: 0` / `maxSurge: 1`、`preStop` 摘流 +
   `terminationGracePeriodSeconds`（默认 60s）。
2. **调度容错**：`topologySpreadConstraints`（按节点打散）+ PodDisruptionBudget（`minAvailable: 1`），
   节点排空/升级时始终保留可用副本。需要时打开 `gateway.autoscaling.enabled`（须同时设置
   `gateway.resources.requests.cpu`）。
3. **跨副本共享状态**：动态 `resource_link` 的归属必须跨副本一致，否则聚合入口 `/mcp` 的
   `resources/read` 落到没"学过"该 URI 的副本会报 `Unknown resource URI`（概率 (N-1)/N）。
   MCP App 的 UI 资源不在此列：`ui://<server>/<app>.html?build=<hash>` 只按去掉查询串的
   基础 URI 归属（副本/宿主缓存的构建版本不同也能路由），由下游服务自己决定是否仍提供该
   构建。配置 `manager.database.*` 或 `gateway.database.*` 后，网关直接读写平台库里的
   `mcp_platform.learned_resource`（表由 Manager 启动时创建，网关不需要任何建表权限；
   要最小权限就给网关一个只授这一张表的专用角色）。**留空时**退化为经 Manager 镜像：
   多副本仍然一致，但 Manager 重启会清空、且依赖 Manager 在线。

`manager.database.existingSecret`（key 默认 `database-url`）或 `manager.database.url` 同时把
Manager 的状态后端切到 PostgreSQL；此时可以设置 `state.enabled=false` 不再挂状态卷（chart 会在
没有数据库却关闭状态卷时直接报错，避免静默丢状态）。

MCP 实例自己的横向扩展（多副本、任务绑定到具体副本、缩容优雅排空、按活跃任务自动伸缩）由平台托管：
MCP 作者只需要实现 Tasks V2 的 3 个方法，并在 mcp.yaml 里声明 `runtime.replicas`（固定副本数）或
`runtime.autoscaling`（按活跃任务自动扩缩，由平台生成 HPA；仅 Kubernetes 生效），其余（Pod 发现、
任务表、Pod 级路由）全部由 Manager + Gateway 完成。完整配置与故障排查见
[MCP 横向扩展](docs/mcp-horizontal-scaling.md)，编写者视角见
[MCP Tasks V2 编写者指南](docs/mcp-tasks-v2-guide.md)。

限流目前仍是**每副本**固定窗口，因此多副本下的实际额度约为 `max × replicas`；需要精确全局限流
要额外引入共享计数器（如 Redis），本版本未包含。

完整 values、状态后端与构建基础设施说明见 [Helm Chart 说明](deploy/helm/mcp-platform/README.md)。
从零到可用的分步部署、**必填配置项清单**与每类漏填的失败方式见
[Kubernetes + PostgreSQL 部署指南](docs/k8s-postgres-deployment.md)。

## 状态与审计

默认使用 `DATA_BACKEND=json`，状态、路由快照、日志和 checkout 位于 `MCP_DATA_DIR`。设置 `DATA_BACKEND=postgres` 和 `DATABASE_URL` 后，平台配置、控制面状态、Gateway 控制快照与审计日志写入 PostgreSQL；构建日志和 Git checkout 仍使用文件系统。

将已有 JSON 状态导入 PostgreSQL 时，先保留原状态卷，设置 `DATA_BACKEND=postgres`、
`DATABASE_URL` 和 `MIGRATE_JSON_TO_PG=true`，让 Manager 在启动时执行一次性导入；核对
数据后关闭导入开关，再移除旧卷。完整顺序见[迁移步骤](docs/k8s-postgres-deployment.md#8-从旧-json-状态卷迁移到-postgresql)。
`npm run migrate:state` 是仅处理部分旧 JSON 文档的独立脚本，不应替代完整迁移流程。

认证和调用审计在 PostgreSQL 后端写入按天分区的 `mcp_platform.audit_event`（Manager 与 Gateway 共用，保留天数由 `AUDIT_RETENTION_DAYS` 控制，默认 90，`0` = 永久保留）；JSON 后端写 `data/audit.jsonl`。敏感请求头会脱敏。

## 常用命令

| 命令 | 作用 |
|---|---|
| `npm run dev:all` | 启动 Go Manager、Go Gateway 与 Vite Console（Go 侧没有热重载，改 Go 代码需重启该进程） |
| `npm run dev:console` | 仅启动 Vite Console |
| `npm run bootstrap` | 安装 Console 与仓库脚本的 npm 依赖 |
| `npm run console:build` | 构建 Console 产物（`apps/console/dist`） |
| `npm test` | 运行 Console 的 Vitest 测试 |
| `npm run contracts:check` | OpenAPI lint + 校验 Console 的生成式 API 客户端与契约一致 |
| `npm run check` | 契约检查 + Console 检查 + `go:check` |
| `.\scripts\build-images.ps1` | Windows 直接构建 `manager-go` 与 `gateway-go` 镜像；Tag 默认取当前时间 |
| `npm run docker:build` | 跨平台 Node 包装命令，构建相同镜像 |
| `npm run docker:up` | 按 `deploy/docker/compose.yaml` 启动整栈 |
| `npm run docker:down` | 停止并删除 Compose 栈 |
| `npm run docker:config` | 渲染并校验 Compose 配置 |
| `npm run migrate:state` | 将 JSON 状态导入 PostgreSQL |
| `npm run go:check` | 校验七个 Go module：gofmt、build、vet、test、`-race` |
| `npm run go:check:fast` | 同上，跳过 `-race`（快速本地循环） |

## 常见问题

### Windows 报 `WinError 10048` 或 `EADDRINUSE`

端口已被其他进程占用。`npm run dev:all` 会自动切换到空闲端口，请以终端打印的地址为准。也可以指定首选端口：

```powershell
$env:PLATFORM_DEV_PORT="8082"
$env:CONSOLE_DEV_PORT="5174"
npm run dev:all
```

Docker 宿主机端口冲突时，应修改 Compose 的发布端口；容器内应用无法绕过宿主机端口占用。

### Console 提示“服务暂时不可用”

依次检查：

1. 服务是否已经由 Manager 的执行面、Docker、Kubernetes 或外部系统实际启动。
2. `healthPath` 是否返回 2xx，`mcpPath` 是否与真实 MCP 地址一致。
3. 服务需要的环境变量或 Secret 是否已注入实际运行进程。
4. Console 的“连接”和“检查”页面是否报告认证、协议或 Schema 错误。

FastDB 等业务数据库连接属于具体 MCP 服务。Platform 只负责启动或连接 MCP，不会自动创建业务数据库配置。

### 修改代码后没有热更新

使用 `npm run dev:all`。Console 由 Vite HMR 更新；Manager 与 Gateway 是 Go 进程，用 `go run`
从源码启动，**没有热重载**——改 Go 代码后需要重启对应进程（在 `dev:all` 里按 Ctrl+C 全部停掉
再起）。本地 MCP 由 Local Supervisor 按服务单独重启，不受影响。不要重复运行多个开发脚本，
否则旧进程可能继续占用端口。
本地托管会递归监听 `MCP_SOURCES_DIR`，并按文件真实内容判断是否重启；复制或迁移源码时，即使工具保留
文件时间戳也不会复用旧进程。若迁移到了 `mcp-services/` 之外，需要同时更新 `MCP_SOURCES_DIR`。

### MCP App 无法显示

先通过 `/mcp/:serverId` 排除聚合冲突，再检查工具声明的 UI URI 是否与 `resources/read` URI 完全一致、MIME 是否为 `text/html;profile=mcp-app`，以及 CSP、permissions、可见性和输出 Schema 是否通过 Console 的声明检查。

### 下游提示 `secret is unavailable: env:NAME`

Platform 已读取到 Secret 引用，但运行 Platform 的进程或容器中不存在对应环境变量。将 `NAME` 注入实际进程后重新连接服务；`env:NAME` 是引用，不是 Token 本身。

### 构建 MCP 镜像时报 `failed to resolve source metadata for python:3.12-slim`

日志里的 `dial tcp …:443: i/o timeout` 发生在 **`[internal] load metadata for …`** 阶段：这是
buildkitd 在为 MCP 的 `Dockerfile` 拉取 `FROM` 基础镜像的 manifest，走的是 buildkitd 容器自己的网络，
与 Manager/Gateway 无关，也不是推送失败。因此「镜像已构建，推送失败，自动重试」这句话是误导——
BuildKit 的一次 solve（`dockerfile.v0` 前端 + image exporter，`push: "true"`）把解析、构建、
推送放在同一次调用里，任何一步的网络抖动都会触发
`MCP_BUILD_PUSH_RETRIES`（默认 2）次整轮重试，而 Docker Hub 不可达时重试必然再次超时。

正确做法是给 buildkitd 配置 Docker Hub 镜像站（改完必须重建 buildkitd 才生效）：

```bash
cp deploy/docker/buildkitd.toml.example deploy/docker/buildkitd.toml   # 按需修改 mirrors 列表
# 取消 compose.yaml 中 buildkitd 服务 ./buildkitd.toml 挂载行的注释
docker compose -f deploy/docker/compose.yaml up -d --force-recreate buildkitd
```

Kubernetes 部署填 `buildkitd.config`（同样需重启 buildkitd Pod）。验证方式：

```bash
docker compose -f deploy/docker/compose.yaml exec buildkitd \
  wget -q -O- https://docker.m.daocloud.io/v2/library/python/manifests/3.12-slim | head -c 80
```

mirror 站点会变动，选一个你的网络能访问的即可；平台内置 registry（`registry:2`）与 Docker Hub 无关，
不需要 mirror，只需按 [Docker Compose](#docker-compose) 配好明文 HTTP 放行。

### Docker 部署后写入 `EACCES: permission denied`

`docker logs mcp-platform-gateway-go-1` 反复出现写 `/app/data` 失败：

```text
poll failed: ... permission denied, open
'/app/data/gateway-routes-lkg.json...'
```

原因：Gateway 镜像以非 root 的 `nonroot`（uid 65532）运行，而命名卷挂载点 `/app/data` 若镜像中
不存在，Docker 会以 `root:root` 创建该挂载点，网关因此无法写 LKG 快照与审计文件。Manager 的
`git-ssh-key` 卷（挂载在 `/app/ssh-keys`，用于生成 Git 部署密钥）同理。两个镜像均已通过在
`USER nonroot` 之前创建并授权这些目录修复；已经建好的卷按下面两种方式之一处理：

```bash
# 1) 空卷：重建镜像并重启容器，Docker 会用镜像目录的属主重新填充空卷
npm run docker:up

# 2) 非空卷（或不想重建）：就地修属主，然后重启对应服务
IMAGE="$(docker inspect mcp-platform-gateway-go-1 --format '{{.Config.Image}}')"
docker run --rm --user root -v mcp-platform_gateway-go-state:/s "$IMAGE" chown -R 65532:65532 /s
MANAGER_IMAGE="$(docker inspect mcp-platform-manager-go-1 --format '{{.Config.Image}}')"
docker run --rm --user root -v mcp-platform_git-ssh-key:/s "$MANAGER_IMAGE" chown 65532:65532 /s
docker compose --env-file deploy/docker/.env -f deploy/docker/compose.yaml restart gateway-go manager-go
```

确认修复：

```bash
docker compose --env-file deploy/docker/.env -f deploy/docker/compose.yaml exec gateway-go ls -ln /app/data
# 期望属主为 65532:65532，且不再出现 poll failed
```

LKG 只是重启时的兜底快照，写失败不影响在线转发；但审计日志同样写在这个目录，因此不应
带病运行。Kubernetes 下 Gateway 用 `emptyDir` 且 Pod 设置了 `fsGroup: 65532`，Manager 的
密钥落在 `MCP_DATA_DIR`（PVC）上，都使用受 `fsGroup` 管理的卷，不受影响。

## 项目结构

```text
mcp-platform/
├─ apps/console/                   # React + Tailwind CSS + Headless UI 管理台（独立前端工程）
├─ apps/manager-go/                # Manager：控制面、构建部署与管理 API（Go）
│  └─ internal/
│     ├─ source/                  # 公共扫描、仓库、Git、清单与 SSH 密钥
│     ├─ hosting/local/           # 本地托管及子进程监督
│     ├─ build/                   # 构建状态机及 BuildKit 实现
│     ├─ runtime/                 # 执行接口、Docker/K8s 驱动及 Runtime Agent
│     ├─ mcp/                     # 客户端、连接注册、快照、检查与 Playground
│     ├─ gateway/                 # 路由发布与 Gateway 节点发现
│     ├─ storage/                 # 存储契约、实现、连接与迁移
│     └─ foundation/              # 按职责独立的基础组件
├─ apps/gateway-go/                # 独立 MCP 数据面（Go）
├─ packages/go-contracts/          # 共享契约的 Go 实现（module github.com/mcp-platform/contracts）
├─ packages/go-mcp-*/              # 独立协议、Apps、Tasks 与一致性 SDK
├─ packages/ui-tokens/             # Console 设计 token 的唯一代码实现
├─ contracts/                      # 跨服务契约：OpenAPI YAML 与版本化 JSON Schema
├─ mcp-services/                   # 本地源码 MCP（开发目录）
├─ examples/mcp-monorepo/          # Git monorepo 示例
├─ config/platform.example.json    # 平台配置模板
├─ deploy/docker/                  # Dockerfile、compose.yaml 与本地 registry 说明
├─ deploy/helm/mcp-platform/       # Kubernetes chart（Manager + Gateway）
├─ docs/                           # 架构、接入规范、状态边界与 UI 设计
└─ scripts/                        # 开发、构建、部署和迁移脚本
```

Manager 的完整包职责与依赖边界见[代码结构说明](docs/code-structure.md)。

`apps/console` 与 `packages/ui-tokens` 由根目录 npm workspaces 和唯一的根 `package-lock.json`
统一安装；Console 通过 `@mcp-platform/ui-tokens` 的公开 exports 使用设计 token，不直接引用
`packages/*/src`。`npm run go:check` 覆盖七个 Go module（五个共享包和两个服务）；
`apps/manager-go/tools` 还有一个工具模块。两个服务通过 `replace` 引用共享包，所以它们的 Docker 构建上下文必须是
仓库根；镜像入口统一放在 `deploy/docker/Dockerfile.manager-go` 和 `deploy/docker/Dockerfile.gateway-go`，
不要从 `apps/manager-go` 或 `apps/gateway-go` 目录直接构建。

目录边界约定：`apps/` 只放可部署角色，目录名与角色名一致；`packages/` 只放可复用的代码
（Go 契约 module 与 Console 的设计 token）；`contracts/` 保存与实现语言无关的 OpenAPI 和
JSON Schema。Go 服务的单元测试与源码同属一个应用（`*_test.go` 紧邻被测代码）。

发布完整 UI 时，Console 构建产物内嵌进 `manager-go` 镜像，由 Manager 在同一端口上同时提供
Console 与管理 API。管理 API 使用平台账号 Session。Compose 的同源内嵌 Console 不注入
`MANAGER_CONSOLE_TOKEN` 请求头，因此 Compose 中应保持该变量为空；仅在另有可信反向代理
负责注入请求头时设置它。

## 延伸阅读

- [文档导航](docs/README.md)：按需求、接入和部署场景查找现行文档。
- [需求与发布验收](docs/requirements.md)：功能范围、目标和发布记录模板。
- [系统架构](docs/architecture.md)：组件职责、数据流、状态与密钥边界。
- [MCP 接入指南](docs/mcp-integration-guide.md)：接入方式、部署和验证。
- [Kubernetes + PostgreSQL 部署指南](docs/k8s-postgres-deployment.md)：配置与故障定位。
