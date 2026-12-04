# MCP 接入与开发指南

本指南集中说明三种接入方式、目录清单、用户身份、Tasks 和 MCP Apps。WSL 开发环境见[本地开发](../README.md#本地开发)；平台安装、数据库、伸缩与恢复见[运维指南](operations.md)；管理 API 以 [OpenAPI](../contracts/openapi/manager/v1/openapi.yaml) 为准。

MCP 协议规定通信；清单、构建、模型授权码、Secret 和路由属于本项目。协议行为需同时核对官方规范、固定版本 SDK 和实际消费链，不能仅依据旧文档。

## 1. 选择接入方式

| 场景 | 方式 | 平台负责 | 服务作者准备 |
|---|---|---|---|
| 源码需要统一构建和发布 | Git 仓库托管 | 同步、扫描、固定版本构建、部署、注册路由 | Dockerfile、清单、HTTP MCP、健康检查 |
| 已有可访问的 MCP 服务 | 外部 HTTP 注册 | 保存连接、下游认证、能力发现、权限与代理 | 可从 Manager/Gateway 访问的 HTTP 端点 |
| 在本机迭代源码 | 本地源码托管 | 扫描、开发进程监督、变更协调、健康后逐个发布 | 清单中的 `development`、对应语言环境 |

一个仓库可包含多个 MCP，按选中的 MCP 分别构建、部署；同一 MCP 的多端点共享镜像、进程和工作负载。

Manager 负责管理，Gateway 承接业务 MCP 调用，Console 通过受信入口直接展示状态和操作。Console 准入、模型授权码、模拟用户、仓库和下游凭据分别管理。

接入前先确认：

1. 服务使用受支持的 MCP HTTP 传输，监听平台可达的地址；容器内通常为 `0.0.0.0:<runtime.port>`。
2. 健康检查路径真实返回成功；HTTP 服务启动、MCP 初始化和业务工具可用需要分别验证。
3. 工具的名称、输入 Schema、返回结构和扩展元数据来自实际服务。界面的“声明完整”不能代替业务调用、App 交互或持久化恢复测试。

<a id="清单与目录"></a>
## 2. 清单与目录

### 2.1 推荐布局与扫描边界

单个服务可直接以仓库根目录作为 MCP；多个服务建议各自拥有独立目录：

```text
repository/
├── weather/
│   ├── mcp.yaml
│   ├── Dockerfile
│   ├── requirements.txt
│   └── server.py
└── reports/
    ├── mcp.yaml
    ├── Dockerfile
    └── ...
```

完整代码见 [weather 示例](../examples/mcp-monorepo/weather/)。扫描支持 `mcp.yaml`、`mcp.json`，同目录优先使用前者。

扫描遵循以下边界：

- 清单形成 MCP 边界，停止向下发现；无效清单也保留该边界并报错。
- 无清单的 Dockerfile 目录可使用默认配置；下层有显式清单时，父目录 Dockerfile 被忽略并提示。
- 构建上下文和 Dockerfile 必须存在；越界、解析错误、文件缺失、重复服务/端点 ID 均报告问题。
- 跳过隐藏目录；不要通过软链接引用仓库外输入。
- 默认 ID 为目录名，仓库根目录 MCP 使用仓库 ID。建议显式声明稳定 ID。

边界实现见 [scanner](../apps/manager-go/internal/source/scan.go)、[manifest](../apps/manager-go/internal/source/manifest/)。仓库筛选使用顶层目录名，路由使用解析后的服务/端点 ID。

### 2.2 最小清单

```yaml
id: weather
displayName: Weather MCP
build:
  context: .
  dockerfile: Dockerfile
runtime:
  port: 8080
  healthPath: /health
  mcpPath: /mcp
```

无清单时默认上下文 `.`、Dockerfile、端口 `8080`、路径 `/health` 和 `/mcp`；写了 `runtime` 对象就必须填写 `port`。

| 字段 | 用途与边界 |
|---|---|
| `id` | 字母或数字开头，后续可含字母、数字、`-`、`_`；需避免与其他服务和多端点 ID 冲突 |
| `displayName` | Console 显示名称，不改变路由身份 |
| `metadata` | 可选的市场介绍资料，包含用途、分类、标签、维护者、文档链接和接入说明；不包含凭据 |
| `build.context` | 相对 MCP 根目录的构建上下文，默认 `.` |
| `build.dockerfile` | 相对构建上下文的 Dockerfile 路径，默认 `Dockerfile` |
| `build.buildArgs` | 字符串构建参数；不用于提交敏感凭据 |
| `image.name` | 镜像仓库名；省略时从平台镜像命名空间与 MCP ID 派生 |
| `image.tags` | 镜像标签声明；具体发布仍需关联成功构建和明确版本 |
| `runtime.port` | 容器端口，整数 `1–65535`；`EXPOSE` 不能代替实际监听 |
| `runtime.healthPath` | 健康检查路径，默认 `/health`，必须以 `/` 开头 |
| `runtime.mcpPath` | 单端点 MCP 路径，默认 `/mcp`，必须以 `/` 开头 |
| `runtime.env` | 提交到源码的非敏感字符串环境变量 |
| `runtime.docker.resources` | CPU、内存等运行资源，例如 `cpus: 0.5`、`memory: 512m` |
| `runtime.docker.volumes` | 命名持久卷到容器绝对路径的映射；容量与存储实现由部署环境决定 |
| `runtime.replicas` | 期望副本数，`1–100`；多副本能力需结合实际运行后端 |
| `runtime.autoscaling` | Kubernetes 伸缩声明，需同时具备指标与任务路由等运行条件 |
| `development` | 本地开发进程配置，不作为正式容器启动命令 |

例如 `context: service`、`dockerfile: docker/Dockerfile` 指向 `<MCP目录>/service/docker/Dockerfile`。路径留在服务/构建上下文内，禁止 `..`。

任务数据和结果文件应写入持久目录，例如：

```yaml
runtime:
  port: 8080
  docker:
    resources: { cpus: 0.5, memory: 512m }
    volumes:
      reports: { path: /srv/data, size: 1Gi }
```

市场资料可按下面的格式追加到清单，旧清单无需迁移：

```yaml
metadata:
  description: 查询城市天气，供内部应用调用。
  categories: [数据查询]
  tags: [天气, 示例]
  maintainer: 平台团队
  documentationUrl: https://example.com/docs/weather
  setupInstructions: 由管理员配置天气提供方凭据，再通过服务页验证连接。
```

这些字段是可展示的纯文本，`documentationUrl` 仅接受不含用户名和密码的 HTTP/HTTPS 地址。说明中只描述所需配置，不写入真实 Token、密码或环境变量值。外部 HTTP 服务可在现有登记配置中提供同结构的 `metadata`。未提供资料的服务仍可进入市场，能力尚未探测时显示未知。

市场按来源识别条目：仓库使用仓库 ID 与 MCP ID，本地使用来源标识与 MCP ID，外部使用登记 ID。跨来源同名项分别展示；一个 MCP 的多个端点和部署实例关联到对应来源。目录标识用于浏览，不替代 Gateway 服务 ID 或模型授权码中的 MCP ID。

目录按现有连接状态提供 App、工具与连接页入口。多个端点在详情中逐个展示，不依据总工具数猜测某个端点是否有 App。离线端点仍可进入运行与检查页，连接页沿用已有的地址复制功能；公开地址未配置时不影响 Console 内部的 App 或工具调用。目录复用已有运行配置，不增加清单字段或额外接入条件。

### 2.3 一个 MCP 暴露多个端点

同一进程提供两套 MCP 能力时使用 `runtime.endpoints`：

```yaml
id: business
runtime:
  port: 8080
  healthPath: /health
  endpoints:
    - id: business-orders
      displayName: 订单 MCP
      path: /orders/mcp
    - id: business-reports
      displayName: 报表 MCP
      path: /reports/mcp
```

`endpoints` 至少两项，路径唯一、以 `/` 开头，与 `mcpPath` 互斥。单端点使用 `mcpPath`。端点具有独立 Gateway ID，共享父 MCP 的构建与生命周期。

默认端点 ID 为 `<mcpId>-<pathSlug>`，例如 `/order/api/v1` 得到 `order-api-v1`。避免 slug 冲突，端点 ID 不能占用父 MCP 或其他服务 ID。

### 2.4 Dockerfile、依赖与 Python 镜像源

传输优先使用官方 SDK。进程在容器前台运行，正确响应退出信号并提供健康路径。Python 代码和依赖见 [weather](../examples/mcp-monorepo/weather/)，升级时同时核对代码与锁定版本。

Python 索引使用 `PIP_INDEX_URL`。构建器在每条完整 `FROM` 后插入 `ENV PIP_INDEX_URL=...`，使用临时输入，不改仓库文件。优先级由低到高：Manager 默认/环境配置、清单 `build.buildArgs.PIP_INDEX_URL`、本次构建预设。见[执行](../apps/manager-go/internal/build/execution.go)、[注入](../apps/manager-go/internal/build/buildkit/pip_index.go)。

Dockerfile、构建参数、仓库 URL 不放长期 Token。固定基础镜像和业务依赖，运行时配置显式注入，最终部署使用保存的构建产物与 digest。

<a id="仓库注册与同步"></a>
## 3. 注册、构建与运行

### 3.1 Git 仓库托管

在 Console 注册仓库并同步，查看目录与扫描问题。同步不会直接替换运行服务，发布顺序为：

1. 确认目标 MCP 与源版本，修复扫描问题。
2. 固定提交构建，检查成功记录、日志和产物。
3. 从成功构建部署，配置环境、Secret 和资源。
4. 确认健康、注册与 Gateway 能力发现。
5. 用目标用户调用；工具组合另行选择能力、授权并验证。

分支/tag 选择源版本，构建固定解析后的提交并保存清单、digest。按 tag 部署需唯一匹配成功构建，使用保存的产物和清单，不能读取当前分支补齐历史版本；无匹配或多候选时应明确来源。

构建失败后重试时，独立构建和流水线都沿用原先指定或已解析的 commit。失败发生在首次解析版本之前时，重试才会重新解析原 ref。部署阶段重试复用原构建的清单和镜像 digest。旧构建缺少有效 digest 时，先重新构建，再部署。取消任务后，已完成的镜像推送等远端操作会保留。可执行的操作以服务端状态为准。

仓库认证注意：

- `https-token` 从 `secretRef` 取 Token，作为 HTTP Basic 密码，可配置用户名。
- `ssh-key` 优先仓库专属部署密钥，其次 `MCP_GIT_SSH_SECRET`，最后平台自动密钥；不使用仓库 `secretRef` 作为私钥。
- 将 Console 部署公钥授权到 Git 仓库，不提交私钥，不复用业务用户 Token。

见[仓库凭据](../apps/manager-go/internal/source/catalog/git_credentials.go)。使用 `refs/heads/...`、`refs/tags/...` 或完整 SHA 避免同名歧义；目录筛选/浅检出不改变构建固定提交的要求。

### 3.2 声明式仓库配置

`MCP_REPOSITORIES_FILE` 是启用后的唯一仓库定义来源，Manager 启动时读取，修改需重启。Console 可查看/同步，新增、编辑、删除返回 `409`；未设置时用 Console/API 管理。

```json
{
  "version": 1,
  "repositories": [
    {
      "id": "business-tools",
      "url": "https://git.example.com/team/tools.git",
      "ref": "refs/heads/main",
      "auth": "https-token",
      "secretRef": "env:MCP_GIT_TOKEN",
      "enabled": true,
      "mcpSelection": { "mcpIds": ["weather", "reports"] }
    }
  ]
}
```

`mcpSelection.mcpIds` 填顶层目录名，不是任意清单 ID；省略则扫描全部。列表只保存凭据引用。移除仓库不会自动清理旧工作区，维护见[运维指南](operations.md)。

### 3.3 外部 HTTP 服务

“注册外部服务”填写稳定 ID、名称、HTTP MCP URL 和认证。`localhost` 指 Manager/Gateway 所在网络，浏览器、容器、WSL 与宿主机地址不能直接互换。

注册后验证初始化、发现及调用。外部服务运行方负责构建、健康、持久化与发布；连接凭据使用 Secret。修改 URL、认证或能力后等待重新发现。

### 3.4 本地源码托管

本地扫描 `MCP_SOURCES_DIR`，默认 `<平台根>/mcp-services`。沿用清单/Dockerfile 边界，只监督有 `development` 的 MCP。

```yaml
id: weather
runtime:
  port: 8080
  healthPath: /health
  mcpPath: /mcp
development:
  runtime: python
  startCommand: [python, server.py]
  envFile: .env.local
  inheritEnv: [HTTPS_PROXY]
  autoRestart: true
```

`startCommand` 为非空参数数组，支持 `${PORT}`、`${PLUGIN_ROOT}` 替换。运行时为 `auto`、`python`、`node` 或 `command`；程序读取平台端口，`development.port` 可指定固定端口。`PORT`、`MCP_PORT` 为保留变量。

Windows 开发时 Go、Node 均在 WSL，服务语言环境也需在实际执行环境。Console 开发服务器需要 Node；启动与诊断见[运维指南](operations.md)。

Python 项目优先使用可用的 `uv`；回退到 pip 时，平台检查服务虚拟环境的隔离与 pip 模块，缺少 pip 则用该环境的 `ensurepip` 修复，并重新安装依赖。安装失败不保留成功标记。若解释器缺少 `venv` / `ensurepip` 支持，先修复 WSL 的 Python 环境；本地协调失败按 1 秒起、最长 30 秒的间隔退避重试，不会因其他服务失败而停止健康实例。

环境优先级由低到高：允许继承的宿主变量 → `envFile` → `runtime.env` + `development.env` → Console 覆盖 → 平台保留变量。`development.env` 覆盖 `runtime.env`；`inheritEnv` 显式允许继承，不复制全部平台环境。

`envFile` 中未加引号的 `#` 会开始行内注释。值本身含 `#` 时请加引号，例如 `LABEL="batch#2"`。

Console 覆盖保存到平台数据目录，支持字面值、Secret 和移除变量，不改清单。仅协调受影响服务，失败保留配置并重试；Secret 解析失败保留旧进程。

`autoRestart` 默认按内容变化重启，忽略缓存、日志、依赖和输出；`LOCAL_MCP_WATCH_IGNORE`、`LOCAL_MCP_WATCH_EXTENSIONS`、`LOCAL_MCP_WATCH_FILES` 的非空列表替换各自默认列表，未设置时保留默认值。`mcp.yaml`、`mcp.json` 和清单显式指定的 `envFile` 始终参与监听；轮询间隔由 `LOCAL_MCP_WATCH_POLL_MS` 调整，默认 1000 毫秒。已有 Air 等监听器时设 `autoRestart: false`，命令/端口/环境变化仍生效。见[本地实现](../apps/manager-go/internal/source/local.go)。

各服务健康后独立发布。清单错误/ID 冲突/读取失败保留旧有效进程并报错；删除目录、清单或 `development` 则停止托管。替换是先停后启，会有空档。

### 3.5 Secret、运行覆盖和对外入口

| 引用 | 解析位置 |
|---|---|
| `env:NAME` | 执行该操作的服务进程环境变量 |
| `file:/absolute/path` | 该服务可读的文件；容器内路径以容器挂载为准 |
| 普通 Secret 名 | 先查同名环境变量，再查 `/run/secrets/<名称>` |

`runtime.env` 只接受字面字符串，敏感值在部署/本地覆盖中选择 Secret。引用在执行操作的进程解析，Manager/Gateway 均可能需要相应环境或挂载。引用缺失会失败，不会把引用文字发给下游。

| Gateway 对外路径 | 用途 |
|---|---|
| `/mcp` | 聚合当前用户可发现的 MCP 能力 |
| `/mcp/:serverId` | 固定单个服务或端点 |
| `/mcp/publish/:publicationId` | 按工具组合选择及授权暴露能力 |
| `/mcp/:serverId/_download` | 平台改写的签名下载入口 |

同名工具使用单服务或工具组合解决。`discover` 与 `call` 分开授权，工具组合另有入口范围与权限，需分别验证。

上述三个业务 MCP 入口及下载路径保持不变。模型管理使用 Manager 的 `/mcp/management`，与 Gateway 地址和业务调用身份独立，见[模型管理 MCP](#模型管理-mcp)。

对外地址使用 `GATEWAY_PUBLIC_BASE_URL`，不复制容器地址/Pod IP。`resource_link` 可经支持的代理规则改成签名链接，但有时效且文件需真实可读，不是永久存储。

### 3.6 从市场部署仓库 MCP

市场目录可打开已有服务，或进入仓库完成构建与部署。`POST /api/deployments` 使用 `repoId`、`mcpId` 和唯一指向成功构建的 `tag`，可附实例配置。旧版发行管理接口已退役，提交 `releaseId` 会被拒绝。升级前先核对历史调用方与冻结产物，见[发行退役盘点与迁移步骤](operations.md#退役独立市场发行接口)。

<a id="用户身份"></a>
## 4. 用户身份与凭据边界

### 4.1 凭据分开使用

| 来源 | 用途 | 不应代替 |
|---|---|---|
| Console 受信准入 | 部署环境限制管理网络；配置可选代理 token 时检查 `X-MCP-Console-Token` | 模型授权范围或下游业务用户身份 |
| 模型授权码 | 在 Manager `/mcp/management` 部署、发布指定 MCP | Console 准入、Gateway 业务 Token |
| Playground 模拟授权 | 以选定业务用户测试发现和调用 | 模型部署、发布授权码 |
| Gateway 验证或受信映射后的用户 | 业务权限、数据所有者、租户隔离 | 仓库或服务级认证 |
| Git/下游服务 Secret | 访问 Git 或平台连接下游 | 用户身份和用户授权 |

Playground 仍以 `x-mcp-playground-authorization` 传模拟 Bearer 凭据，Console 管理请求由受信入口准入。“模拟用户”只改变业务 MCP 调用上下文，不改变模型部署、发布授权范围。填 Token 后仍是默认用户，检查认证模式、模拟请求和 `platform_get_current_user` 返回。

### 下游 MCP 凭据

在服务的“连接与运行 → 下游认证”保存 Bearer Token 或 API Key 的 Secret 引用。该配置适用于本地托管、Docker 和 Kubernetes 部署；服务端设置审核 Key 只负责校验，平台还需要用该凭据发起连接。部分 MCP 会按凭据返回不同的工具清单。

Secret 由 **Gateway** 读取：`env:MCP_TOKEN` 要求 Gateway 进程存在这个环境变量；`file:/run/secrets/mcp-token` 指向 Gateway 可读取、内容仅为 Token 的文件。不能直接引用 `mcp.yaml` 或包含配置对象的 JSON 文件。托管的 MCP 子进程、MCP 容器和 Manager 中的变量都不会自动共享给 Gateway。

- 本地开发：文件路径使用 Gateway 所在 WSL 的路径，而不是 Windows 路径。例如 `file:/mnt/c/path/to/platform/data/secrets/mcp-token`，密钥文件不要提交到 Git。
- Docker Compose：`.env` 只提供 Compose 插值，不会自动向容器注入全部变量。通过覆盖文件为 `gateway-go` 设置对应环境变量，或只读挂载密钥文件到 `/run/secrets/mcp-token`，再配置对应引用。宿主路径和 Manager 容器内路径不能代替 Gateway 容器内路径。
- Kubernetes：将已有 Secret 通过 `secretKeyRef` 注入 Gateway，或通过 Secret volume 挂载文件。所有 Gateway 副本都必须能读取同一引用；给 MCP Pod 注入 Key 不等于给 Gateway 注入。环境变量变更后需要滚动重启 Gateway Pod。

“保存并测试”会重新发布认证配置并读取工具清单。若仍缺少审核入口，先核对 Gateway 是否能解析引用，以及密钥内容是否与 MCP 服务端一致。

### 模型管理 MCP

Manager 的 `MANAGER_MCP_ENABLED` 和 `MANAGER_MCP_WRITE_ENABLED` 默认均为 `false`。管理员在“设置 → 模型授权码”创建授权码，选择明确的 `mcpIds`、`deploy` / `publish` 权限和可选 `expiresAt`。授权码不是环境变量；完整原码只在创建后显示一次，服务端只持久化哈希，列表无法取回原码。停用、删除或到期会拒绝后续请求，已经提交的构建、部署或发布任务不会自动撤销。

模型客户端用 `tools/list` 获取这枚授权码可执行的操作。范围内可查询 MCP、仓库、构建、部署及日志；启用写操作后，`deploy` 可构建、部署、创建流水线、重试和回滚，`publish` 可发布已配置的工具组合。构建与部署结果返回业务状态，日志续读使用返回的字节游标。

一个 MCP 提供多个端点时，按所属 MCP 授权。多个 MCP 声明同一路由时，授权码须覆盖所有相关 MCP，模型才能看到该服务或发布包含该路由的工具组合。若管理员在发布期间修改了草稿，模型须按最新草稿重新发起发布。模型发起的部署、重试和回滚在写入前会复核实例归属及密钥绑定。

启用入口和写操作后，将设置页显示的完整 Manager 地址和请求头配置到模型 MCP 客户端。以下域名及占位符按实际环境替换：

```json
{
  "url": "https://manager-model.example.com/mcp/management",
  "headers": {
    "Authorization": "Bearer <模型授权码>"
  }
}
```

原码不放入 URL、仓库或浏览器存储。Console 管理 API 不向模型开放；应以网络分离或独立入口限制阻止模型直达 `/api`，否则客户端可能绕过管理 MCP 的范围约束。Console 的可选代理准入及部署环境网络限制见[运维指南](operations.md#身份和认证入口)。旧 JSON/PostgreSQL 账号数据不自动删除，也不会转换为模型授权码。

### 4.2 标准用户上下文

Gateway 从受信来源得到用户后，通过当前请求的 `params._meta` 注入：

```json
{
  "com.mcp-platform/user-context": {
    "subject": "user-123",
    "issuer": "https://id.example.com",
    "username": "alice",
    "tenantId": "tenant-a",
    "groups": ["engineering"],
    "roles": ["reports-reader"],
    "audience": ["mcp-platform"],
    "wecom_department_ids": [10, 20],
    "departmentId": 10,
    "departmentName": "研发部"
  },
  "com.mcp-platform/request-id": "request-trace-id"
}
```

Gateway 总会转发 `subject` 和 `issuer`。`groups`、`roles`、`audience` 为字符串数组，收到 `null` 时按空数组读取。`email`、租户、部门和过期时间按需提供，部门 ID 为整数，`expiresAt` 为 Unix 秒。原始 claims 不随身份转发。

以 `subject` 关联所有者，多租户同时用 `tenantId`，不以用户名/邮箱作不可变主键。上下文缺失需排查或拒绝；合法匿名用户仍有明确 subject，按权限处理。

Server 从当前请求上下文读取，可复制[Python](../examples/platform-user/platform_user.py)/[TypeScript helper](../examples/platform-user/platform_user.ts)，它们是示例而非发布 SDK。不反向调用平台查同一请求用户，不信任 arguments 中的身份或角色。

客户端/App 展示用户时调用 `platform_get_current_user`，App 经 Host 桥接，不读取 Console 准入凭据、模型授权码或直连平台内部服务。

### 4.3 认证模式决定身份可信度

| `AUTH_MODE` | 当前行为 | 适用边界 |
|---|---|---|
| `keycloak` | 本地验证 JWT 签名、issuer、audience 等声明，再按 claimMapping 生成用户 | 有真实身份验证需求的部署 |
| `trusted-gateway` | 信任入口上游已完成验证，读取并映射传入 JWT；平台不再本地验签 | 入口被网络和上游认证严格保护 |
| `none` | 使用配置的固定内网身份，忽略传入 Authorization Token | 明确接受固定共享身份的内网/开发环境 |

`keycloak` 有 Token 必须验证成功，不降级匿名；无 Token 时生产默认匿名，本地/开发认证可能用开发身份。`trusted-gateway` 无 Token 为匿名。`none` 忽略 Token，默认内网身份带 `mcp-admin` 角色，不能用于测试 JWT 用户切换或直接作为公网鉴权。

上下文本身没有独立签名，需限制下游仅允许平台访问并设置网络/服务认证边界；允许用户绕过 Gateway 直连就可能伪造元数据。

### 4.4 GoodCrew 原始 Token

GoodCrew 使用 `params._meta.token`，在验证模式下参与认证；同时存在的 HTTP Bearer 必须一致，同批不同 Token 会拒绝。

平台保留本次 `_meta.token` 供下游代表用户调用业务 API，并覆盖客户端提交的保留身份/请求 ID 键。授权使用标准用户，原始 Token 只作当前请求凭据。

Token 不进 arguments、日志、错误、URL、任务 ID/状态/结果或界面，不持久化后反复使用。异步授权需单独设计；`none` 未验证 Token，不能因“有 Token”视为已认证。见 [GoodCrew](../apps/gateway-go/internal/auth/goodcrew.go)、[认证器](../packages/go-contracts/identity/authenticator.go)、[注入](../apps/gateway-go/internal/mcpmeta/mcpmeta.go)。

<a id="部门映射"></a>
## 5. 部门映射

`wecom_department_ids` 是受信企微部门候选；`departmentId`、`departmentName` 来自 FastDB 同一记录，同时出现或省略。业务授权用 ID，展示用名称，不直接取候选首项。

```json
{
  "claimMapping": {
    "department": {
      "source": "wecom_department_ids",
      "onNoMatch": "omit"
    }
  }
}
```

`source` 支持嵌套 claim 路径。候选按原顺序去重，取首个可映射部门；同候选多记录取最小 `dept_id`。参数化查询 `public.department` 的 `wecom_department_id`、`dept_id`、`dept_name`，不拼接 JWT。

默认 `onNoMatch: omit` 保留候选、省略业务部门；`reject` 拒绝未匹配用户。FastDB 请求失败会使认证失败，不等于未匹配。

Gateway 使用独立配置，不读取某个下游 MCP 自己的 FastDB 环境：

```dotenv
GATEWAY_FASTDB_SERVICE_URL=https://fastdb.example.com
GATEWAY_FASTDB_ACCESS_TOKEN=replace-through-deployment-secret
GATEWAY_FASTDB_DATABASE=sfzdb
GATEWAY_FASTDB_REQUEST_TIMEOUT_MS=10000
GATEWAY_DEPARTMENT_CACHE_TTL_MS=300000
GATEWAY_FASTDB_ALLOW_INSECURE_HTTP=false
```

前三项全配或全空，空表示关闭映射。非回环默认要求 HTTPS。缓存含未匹配结果，数据库更新考虑 TTL。默认客户端只跟随同源重定向；自定义客户端需维护凭据边界。

FastDB Token 不注入用户上下文或转发给下游。实现见 [department](../packages/go-contracts/identity/department.go)、[查询](../packages/go-contracts/identity/department_query.go)、[配置](../packages/go-contracts/identity/department_config.go)。

<a id="tasks"></a>
## 6. Tasks：异步任务、版本和亲和

### 6.1 先确认协议代际

长业务可返回任务句柄后查询结果。平台兼容 V1/V2，但同名方法的请求和返回不通用。

官方 Tasks 扩展的 `2026-07-28` 是稳定版本，`draft` 另行演进。本项目固定 ext-tasks 0.2.2、commit `899c1bbc869567670093face3591b39c28ce3219`，V2 主 wire 校验直接使用该 commit 的[dated JSON Schema](https://github.com/modelcontextprotocol/ext-tasks/blob/899c1bbc869567670093face3591b39c28ce3219/schema/2026-07-28/schema.json)，运行时不联网加载。34 个同名协议定义引用官方 `$defs`，V1 和 5 个 SDK 专属辅助 schema 单独保留；SDK 接受性样例不能代替规范或生命周期验收。

| 项目 | V1：`2025-11-25` | V2：`2026-07-28` 扩展 |
|---|---|---|
| 服务端能力 | 根级 `capabilities.tasks`，分项声明方法支持 | `capabilities.extensions["io.modelcontextprotocol/tasks"] = {}` |
| 客户端启用 | 会话协商和旧版 task-augmented 请求 | 每个请求通过 `_meta` 声明 Tasks 扩展 |
| 任务创建 | `tools/call` 的 `task` 请求选项，返回 `task` 对象 | 工具返回 `resultType: "task"` 与任务字段 |
| 查询 | `tasks/get` 返回任务快照，`tasks/result` 获取业务结果 | `tasks/get` 的 `resultType: "complete"` 对象包含状态与结果/错误 |
| 等待用户输入 | 按 V1 协议处理请求 | `input_required`、`inputRequests` 与 `tasks/update` |
| 取消响应 | 返回 V1 任务快照 | 确认对象 `{ "resultType": "complete" }` |
| 枚举 | `tasks/list` 与 cursor | 不以旧版 `tasks/list` 冒充 V2 能力 |

按协商版本选择类型。[官方 Go SDK](https://github.com/modelcontextprotocol/go-sdk)处理核心 MCP/HTTP/JSON-RPC；当前使用的 1.8.0 没有原生 Tasks API，本项目 [go-mcp-tasks](../packages/go-mcp-tasks/)通过官方 custom-method 接口补充扩展校验与服务适配。Gateway 承担代理职责，任务执行和持久化由下游服务负责，无需为此移植整个 requester/receiver SDK。

需要客户端执行、输入路由和恢复控制时，可使用官方 [`@modelcontextprotocol/ext-tasks/client`](https://github.com/modelcontextprotocol/ext-tasks/blob/899c1bbc869567670093face3591b39c28ce3219/packages/ext-tasks/README.md)。该包的 `/receiver` 针对 2025-11-25 的 sampling/elicitation 接收方。SDK 的版本号、包名或 `/v2` 路径不等于 Tasks 协议代际，应按上表判断。

V1/V2 注册器方法重叠，不能同时安装后期待自动分流，也不能把旧客户端静默解释为 V2。

### 6.2 V2 最小约定

服务只在当前无状态协议及支持该扩展时声明：

```json
{
  "capabilities": {
    "extensions": { "io.modelcontextprotocol/tasks": {} }
  }
}
```

客户端在每次 `tools/call`、`tasks/get`、`tasks/update`、`tasks/cancel` 等相关请求的 `params._meta` 中带：

```json
{
  "io.modelcontextprotocol/clientCapabilities": {
    "extensions": { "io.modelcontextprotocol/tasks": {} }
  }
}
```

扩展值必须为 `{}`。`WithCapability` 合并请求能力并保留其他元数据；注册器逐请求校验，缺失返回 `-32021` 和 `requiredCapabilities`。

工具创建任务的结果示意：

```json
{
  "resultType": "task",
  "taskId": "server-local-task-id",
  "status": "working",
  "createdAt": "2026-10-28T10:00:00Z",
  "lastUpdatedAt": "2026-10-28T10:00:00Z",
  "ttlMs": 3600000,
  "pollIntervalMs": 2000
}
```

五个公共字段必需：taskId、status、createdAt、lastUpdatedAt、ttlMs；`ttlMs` 可为 null，不能省略，pollIntervalMs 可选。状态为 working、input_required、completed、failed、cancelled，统一拼写 `cancelled`。

`tasks/get` 返回 `resultType: "complete"` 和公共字段；completed 带 `result`，failed 带 JSON-RPC `error`，input_required 带 `inputRequests`。update 用 `inputResponses` 回复输入；update/cancel 成功返回确认对象。取消 ACK 只表示已收到取消意图，任务仍可能运行并最终 completed、failed 或 cancelled；平台等待实际任务快照再更新状态和活跃计数。ACK 中的附加 `status` 字段也不能充当快照，确认不代表业务副作用已回滚。

Go 构造器为 `NewCreateTaskResult`、`NewGetTaskResult`、`NewAck`。V2 必须注册 get/update/cancel 全部 handler，应用负责状态、授权和取消，不会自动获得持久任务库。见[类型](../packages/go-mcp-tasks/types.go)、[V2](../packages/go-mcp-tasks/server.go)、[V1](../packages/go-mcp-tasks/server_v1.go)及[官方规范](https://github.com/modelcontextprotocol/ext-tasks/blob/main/specification/2026-07-28/tasks.md)。

### 6.3 平台负责路由，业务负责执行与恢复

平台保存所有者、来源服务/副本、入口、保留期及状态/结果投影，返回受保护的外部 ID。客户端原样回传，不解析、替换或绕过 Gateway 找 Pod。

get/update/cancel 绑定创建时的运行目标和入口，不依赖 Gateway 进程内的 Session ID。单 URL 目标绑定地址、传输、下游认证配置和运行修订；副本目标绑定 Pod ID、Pod URL、传输和认证配置，允许整体路由滚动更新后仍访问存活的原副本。相同路由配置的 Gateway 可解析同一签名 ID；换源后不能把旧本地 task ID 转发给新实例。无状态工具分摊不代表任务可换副本，连接复用仍需按每次请求身份隔离业务。

终态结果缓存仍检查当前入口范围、权限、所有者、保留期和 wire 形状，通过后不要求原副本继续在线。旧 token 可继续使用可验证的副本 pin 或读取已有终态缓存；旧单 URL 活动 token 没有运行目标证明时明确返回错误，需要重新创建任务，不会推测当前实例就是原实例。

新签名 ID 自带路由目标；共享任务表用于多 Gateway 一致的状态投影、终态缓存与活跃计数，**不能恢复下游业务执行栈、内存队列或外部副作用**。崩溃、驱逐、升级、缩容后的恢复依赖应用持久状态、幂等和重放设计。内存任务只适合接受进程退出即丢失工作的场景。

服务退出时停止接收新工作并处理取消/等待，持久化状态、所有者、输入和结果文件。终态不能回到活动状态；input_required 也是活动任务，需保留/清理策略。

V1 list 仅列出当前用户/服务/副本/运行目标/发布范围内的既有任务，不创建所有者或续期；cursor 也绑定运行目标。过滤后空页仍可有 cursor，需继续翻页。

平台记录默认保留一小时；明确 `ttlMs` 按创建时间计算，null 用平台回退值，不统一截断到一小时。这不保证下游数据保留；过期/权限改变可使任务不可访问，应及时保存结果。

### 6.4 状态订阅、结果文件与伸缩

V2 listen 在 `params.notifications.taskIds` 传外部 ID，并声明当前请求 Tasks 能力；使用对应 `MCP-Protocol-Version`、`Mcp-Method: subscriptions/listen`、`Accept: text/event-stream`。传输优先交给客户端 SDK。

Gateway 校验全部任务签名/用户/入口/权限后确认，通知使用外部 ID。当前限每流 8 任务、每进程 64 流、最短 2 秒轮询、最长 2 分钟；按下游间隔读取。断线/结束/策略变化后重订阅并 get 补查，不能依赖可靠投递；其他通知另开订阅。

下游实现 get 即可使用平台订阅。无人 get/listen 时，平台状态和活跃计数可能滞后，不能仅据指标判断业务仍在运行。

文件需真实可读；跨副本/重启访问使用共享或持久存储，签名代理不保存文件，容器临时路径不能直接给浏览器下载。

多副本、任务表、指标、Adapter、HPA 和准入需联合配置，见[运维指南](operations.md)。Docker 不会因清单声明获得 Kubernetes 伸缩能力；有状态会话不能直接开启无状态分摊。先验证执行/取消/恢复，再启用伸缩。

<a id="mcp-apps"></a>
## 7. MCP Apps 作者指引

### 7.1 Tool 关联 UI 资源

Apps 使用 `io.modelcontextprotocol/ui`，UI URI 为 `ui://...`，MIME 为 `text/html;profile=mcp-app`；工具关联资源：

```json
{
  "name": "open_report",
  "description": "打开报表",
  "inputSchema": { "type": "object", "properties": {} },
  "_meta": { "ui": { "resourceUri": "ui://reports/main" } }
}
```

read 必须返回请求的精确 URI、正确 MIME，以及非空 text 或合法 base64 blob。UI 资源可不出现在 list；列出时建议声明 MIME，但不能替代 read 的必需 MIME。

CSP/权限放在 UI 资源元数据，不放 Tool Schema。实际网络权限仍由 Host 策略决定；见[官方规范](https://github.com/modelcontextprotocol/ext-apps/blob/main/specification/2026-01-26/apps.mdx)。

### 7.2 Go 注册与客户端桥接

官方 Go SDK 负责传输；[go-mcp-apps](../packages/go-mcp-apps/)提供 AddTool/AddResource、能力与 wire 校验。helper 补全新式 `_meta.ui.resourceUri` 和旧式 `_meta["ui/resourceUri"]`，不覆盖非空冲突。新服务用嵌套 UI 元数据。

AddResource 默认补 UI MIME，SDKClientCapabilities 声明 HTML 支持；它们不实现浏览器 Host/沙箱。前端使用官方桥接 SDK 经 Host 交换输入、结果与请求，不自定义冲突的 postMessage 协议。

Console 经现有 Playground API 读取 UI 资源，使用 `srcDoc` 加载到浏览器 sandbox iframe，保持 opaque origin；CSP meta 放在 App HTML 前。App 启动不要求 Gateway 公开地址、下载签名密钥或新增代理接口。资源读取与工具调用仍由官方 AppBridge 转发至现有平台 API，下载由 Host 确认。

当前 iframe 隔离方式与官方 Web Sandbox proxy 的实现存在差异：未提供独立来源的 HTTP proxy，CSP 使用 meta 而非 HTTP 响应头。不能据此宣称 Web Host 隔离要求已完整实现；后续若调整宿主部署边界，需单独设计和验证。

`_meta.ui.visibility` 区分 model/app 可见性。App 专用工具无需暴露模型，普通工具为零不必然异常。工具组合需保留 App 依赖的关联工具/资源，不能只选择打开页面的工具。

### 7.3 作者需要验证的交互

1. 在目标 Host 打开 App，确认资源加载、握手、输入和初始结果正确。
2. 验证 App 发起工具调用、输入校验、业务错误和取消；等待期间有清晰反馈。
3. 切换用户或打开第二个服务，确认上下文、任务、表单和结果不会串用。
4. 验证 CSP 拒绝、资源读取失败、Host 断开和重新打开时的可恢复提示。
5. 在窄窗口与长结果场景验证尺寸变化、滚动和焦点，避免页面与宿主互相争夺高度。

“检查”页只验证声明及部分响应，通过后仍需 Host 交互、网络和身份集成测试。

## 8. 联调与定位

按“进程 → 健康 → 初始化 → 发现 → 权限 → 调用 → App/任务结果”定位。Console 管理 API 在配置代理 token 时检查准入头，管理网络由部署环境限制；内部 API 使用独立控制凭据，模型请求检查 Manager MCP 开关与授权码，业务调用检查 Gateway 身份。先按实际入口区分拒绝原因。

| 现象 | 优先检查 |
|---|---|
| 新目录没有出现在平台 | 扫描边界、Dockerfile、清单问题、ID 冲突；本地是否声明 `development` |
| `exited before its health check passed` | 进程退出日志、命令和依赖、端口、健康路径、缺失环境及 Secret |
| `context deadline exceeded` | 区分连接/初始化/业务耗时，检查下游日志；长任务考虑 Tasks，不能只无限放大超时 |
| 配置 Token 仍是默认身份 | 模式是否 `none`、模拟请求是否生效、验证配置及 `platform_get_current_user` |
| Secret 不可用 | 引用在哪个进程解析，对应环境/挂载是否存在；不要改成提交明文 |
| Tasks 缺能力或请求无效 | 协议代际、逐请求能力、必需字段与结果 discriminator |
| 多副本后任务找不到 | 原副本/会话、任务所有者与共享路由存储、保留期、业务是否在重启后丢失 |
| App 空白或无法点击 | 资源 URI/MIME、读取内容、Host 握手、CSP、App 工具可见性和浏览器日志 |

SDK 管理会话，后续请求带协商版本与要求的 Session ID。不再使用时应 DELETE，服务可返回 `405`；失效 Session 返回 `404`。初始化 HTTP 错误不能因 Session 可选被忽略；见[传输规范](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports)。任务与会话生命周期不同。

上线验证真实用户调用；Tasks 覆盖成功/失败/取消/过期/输入/重启，Apps 覆盖目标 Host。单测、离线检查和 Docker/Kubernetes 验收分别记录，不能把历史环境结果当通用保证。

## 9. 实现与核对入口

| 需要核对 | 当前入口 |
|---|---|
| 清单字段、目录边界、多端点 | [manifest](../apps/manager-go/internal/source/manifest/)、[source](../apps/manager-go/internal/source/) |
| 固定版本构建与部署 | [build](../apps/manager-go/internal/build/)、[deploy](../apps/manager-go/internal/deploy/) |
| 认证、部门与 Secret | [identity](../packages/go-contracts/identity/)、[secretref](../packages/go-contracts/secretref/) |
| Tasks 代际、类型和适配边界 | [go-mcp-tasks](../packages/go-mcp-tasks/) |
| Apps 元数据与资源检查 | [go-mcp-apps](../packages/go-mcp-apps/) |
| 中立扩展校验与 Schema | [go-mcp-protocol](../packages/go-mcp-protocol/) |
| 协议场景检查 | [go-mcp-conformance](../packages/go-mcp-conformance/) |

共享模块 README 列出范围与固定上游来源。Go 模块按平台代理职责提供适配；完整 requester/receiver 运行时由承担这些角色的调用方或官方 SDK 负责。未覆盖行为先核对官方版本与调用方，不在业务里另造协议。
