# 系统架构

本文描述当前 Go 实现的运行时关系、组件职责以及状态与密钥边界。源码入口与包边界见[项目代码结构](code-structure.md)。

## 部署与数据流

```text
管理员 ──► Console ──► Manager :8080 ──► 状态后端 / Git / BuildKit / Docker 或 Kubernetes
                         │
                         │ 版本化路由快照（SSE，失败时轮询）
                         ▼
MCP Client ───────────► Gateway :8090 ──► 下游 MCP 服务或 Pod
```

| 组件 | 源码 | 运行职责 |
|---|---|---|
| Console | `apps/console` | 管理与调试界面；生产构建产物由 Manager 同端口提供 |
| Manager | `apps/manager-go` | 管理账号、期望状态、构建部署、发布路由快照；单写者 |
| Gateway | `apps/gateway-go` | MCP 调用入口、身份与权限检查、下游连接和路由；可多副本 |

默认 Compose 和 Helm 部署各有一个 Manager 工作负载及一个或多个 Gateway 工作负载。BuildKit 是构建基础设施，不是独立的平台控制面。Manager 使用 Go SDK 访问 Git、BuildKit、Docker 和 Kubernetes，运行镜像不依赖这些工具的 CLI。

## 控制面同步

Manager 保存平台状态，并把路由、授权和工具发布集等转换成带 revision 与 checksum 的版本化快照；只有路由内容变化才生成新 revision，`generatedAt` 时间戳变化不会单独触发发布。Gateway 优先订阅 `GET /internal/snapshot/stream` 的 SSE；连接失败时使用 `GET /internal/snapshot` 轮询，并定期重试 SSE。Gateway 校验快照契约后应用新版本，保留 last-known-good 快照以支持控制面短时不可用；没有可用快照时就绪探针返回 503。

快照契约位于 `contracts/jsonschema/gateway-snapshot/v1/`，Go 类型位于 `packages/go-contracts`。Manager 与 Gateway 仅通过该契约和受服务间凭据保护的内部接口交换控制数据。动态资源归属由 Gateway 本地缓存、可选共享存储和 Manager 镜像端点共同支持，具体持久化范围见下文[状态与密钥边界](#状态与密钥边界)。

Manager 发布新快照后，Gateway 为该版本组装路由和下游连接。进行中的请求继续使用其开始时的路由代，待请求结束后旧代才退出；新请求使用已发布的新代。Manager 可以等待 Gateway 应用结果，再向 Console 展示最新能力。

## 请求与认证边界

- 管理请求进入 Manager `/api`，使用 Manager 自有账号及 Session；Console 的按钮可见性不是授权依据。
- MCP 请求进入 Gateway 的聚合入口、单服务入口或工具发布集入口。Gateway 验证调用者身份，执行发现与调用权限，再路由到下游；Manager 不转发常规 MCP 调用。
- `/internal/*` 使用独立的服务间凭据。管理身份、MCP 调用身份和服务间身份彼此独立。
- Gateway 按已验证的身份注入下游用户上下文；下游如何读取见[用户身份接入指南](mcp-user-identity-guide.md)。

下游 MCP 多副本、任务亲和和排空规则见[横向扩展](mcp-horizontal-scaling.md)。Gateway 的任务状态、动态资源归属等可选共享数据及备份边界见下文[状态与密钥边界](#状态与密钥边界)。

## 运行约束

- Manager 保持单副本，避免两个控制面实例并发修改同一份期望状态；Gateway 可以横向扩展。
- Manager 在加载状态前用 `gofrs/flock` 获取 `MCP_DATA_DIR/.manager.lock`；JSON 后端还分别锁定配置和快照路径旁的 `.manager.lock` 文件，防止不同数据目录共用同一份缓存状态。资源已被占用时直接拒绝启动；停机等待工作退出并关闭数据库后才释放锁。锁文件保留在原位置，进程退出后内核释放锁，不应通过删除锁文件解除占用。
- Manager 先校验并加载持久状态、发布初始路由快照，再开放 HTTP 并恢复远端运行态。恢复期间健康检查、只读、认证与 Playground 可用，管理写暂时返回 503；不会让失联 MCP 阻挡 HTTP 监听。关闭先取消并等待恢复、请求、本地进程与持久任务退出，再关闭数据库和释放所有权。
- PostgreSQL 后端在迁移和恢复任务前，用独立 pgx 连接持有数据库级[会话 advisory lock](https://www.postgresql.org/docs/current/explicit-locking.html#ADVISORY-LOCKS)，避免不同机器同时接管 `mcp_platform`。每 5 秒检查锁是否仍由本会话持有，单次期限 2 秒；检查失败即取消 Manager 生命周期、停止调度并关闭服务，不自动重连后继续使用旧状态缓存。连接池通过 [pgxpool 的 PrepareConn](https://pkg.go.dev/github.com/jackc/pgx/v5/pgxpool#Config) 拒绝所有权失效后的新获取，独立收尾 context 也不能绕过。会话锁使用额外的一个数据库连接，连接串必须支持固定会话（直连或 session pooling）。
- Gateway 就绪以有效快照为前提；存活探针只表示进程仍运行。
- 部署与构建操作在 Manager 进程中编排。进程重启时由恢复逻辑对未完成记录进行对账，不能假定旧构建客户端会话仍存在。
- 镜像、RBAC 与模块边界由 `apps/manager-go/internal/architecture/architecture_test.go` 的部分测试约束；部署参数以[Helm 说明](../deploy/helm/mcp-platform/README.md)为准。

## 组件职责

### Console

Console 是平台的 Web 管理界面，只负责交互和展示。它不直接操作数据库、Git、Docker、Kubernetes 或
下游 MCP，所有管理动作都通过 Manager API 完成。

主要功能：

- 使用独立的平台账号登录，并明确展示当前账号的管理角色和 MCP 范围。
- 展示 MCP 服务、连接状态、来源、错误和能力快照。
- 管理 Git 仓库，并查看仓库中发现的 MCP。
- 发起构建、部署、重试、回滚和移除操作。
- 注册和维护外部 HTTP MCP。
- 管理工具发布集。
- 查看工具、资源、Prompt 和 MCP App 声明。
- 提供工具调用、资源读取、Prompt 获取和 MCP App 预览。
- 展示平台模式、基础设施状态、访问规则和审计信息。

构建、部署和流水线响应中的 `actions` 由 Manager 根据生命周期、托管模式和当前账号的 MCP
范围计算，Console 使用它展示可用操作。该字段属于请求读模型，不写入任务文档；旧版 Manager
未返回它时，Console 保留集中的兼容判断。操作执行时仍会重新检查权限、Secret 绑定和参数，
不能把读取时的 `allowed` 当作授权凭据。部署重试接口保留既有的恢复语义，界面仅在失败或
不健康且运行配置完整时提供重试。取消按钮只使用服务端显式返回的 `actions.cancel`，旧版 Manager
缺少该字段时隐藏入口。

构建与流水线取消先持久化请求，再通过 Go 的 [context](https://pkg.go.dev/context#WithCancel)
通知后台执行。队列为每个运行任务分配独立 context，等待项可以移出队列，同一 ID 不会重复执行。
排队任务直接进入 `canceled`；运行中的构建经过 `canceling`，等执行器退出后才进入 `canceled`，
期间不允许重试。阶段写入会检查最新状态，迟到的成功或失败结果不能覆盖取消结果。重启恢复保留
取消意图；取消不清理已经推送的镜像。

流水线先持久化子构建 ID，再幂等派发该构建；复用 ID 时必须匹配原仓库、MCP、源码 ref 和 PyPI
选择。`POST /api/pipelines/{id}/cancel` 只在排队或构建阶段接受，且需等本流水线的子构建停止后才完成。
子构建取消或状态写入失败时保留 `canceling`，允许再次请求取消并在重启时继续清理。
进入持久化的 `deploying` 阶段后取消返回 409，运行环境已可能发生改变，应使用部署回滚或移除。
`POST /api/builds/{id}/cancel` 与流水线接口均复核当前账号 MCP 权限及托管能力，记录操作审计。
这些状态记录和启动恢复适用于现有单写入 Manager，不提供跨实例分布式任务认领。

任务记录也是待执行工作的持久化来源，内存队列只负责当前进程的并发调度。`internal/work` 在
提交后维护待运行 ID 和排序键，初次加载才扫描历史；实体提交只更新当前项。提交唤醒及时派发，
默认每 5 秒重试仍可运行的记录，修复“记录已写入、内存派发或开始执行时发生临时故障”造成的遗留。
该重试只覆盖 `queued`、取消和失败收尾，不会自动重跑已完成或普通失败的构建；JSON 与 PostgreSQL
使用同一规则。不支持提交观察的自定义存储保留投影检查回退。

启动时先暂停两个队列并安装发布回调，再恢复父流水线、收口归属明确的遗留子构建，最后准备构建恢复。
仓库、注册表和初始路由快照均就绪后才启动派发，初始发布失败不会提前执行任务。
构建结束但流水线尚未记下镜像的重启断点，会校验子构建请求、清单、commit 和 digest 后保留已完成产物，
后续人工重试继续部署该产物。取消和恢复均验证子构建归属，不能取消其他仓库或源码请求的构建。

构建阶段失败或等待超时时，流水线先进入 `failing`（失败收尾中），停止自己的子构建后才进入
`failed` 并开放重试。临时收尾故障保留该状态，派发器和重启恢复继续处理，防止失败任务的子构建
与新重试重叠。停机先停止调度和后台刷新，再等待执行退出后关闭注册表和数据库；排队记录留给下次启动。
停止进程与操作员取消使用不同的 context 原因，不会把停机误记成操作员取消。
已进入终态发布/审计的操作使用独立的 20 秒收尾期限，关闭队列时等待该操作返回，不直接复用
已取消的执行 context。
流水线还保存最近执行的 `stage`（build / deploy / publish），失败或恢复后仍可选择正确日志；
已得到镜像 tag 不能作为“部署已开始”的依据，旧记录未提供 stage 时保留原有兼容判断。

部署模板仍要求 Manager 单副本。多个 Manager 的状态缓存、配置和执行副作用尚未具备统一认领与
隔离机制，不能单独替换队列便扩成多副本。启动互斥和失效停机用于拦截误启动；已经取得连接的事务及外部执行副作用没有分布式 fencing，不支持网络分区下的自动主备接管。后续拆分执行器时，可在 PostgreSQL 路径评估
[River 的事务入队与可靠 Worker](https://riverqueue.com/docs/transactional-enqueueing)，同时解决状态一致性、
幂等执行和日志归属；当前没有增加第二套队列表或隐藏的后端切换。

Console 的 `useTaskProgress` 负责状态轮询和有容量限制的日志读取，`TaskDialog` 仅处理布局与按钮。
关闭弹窗只停止读取，显式发出的取消命令继续执行；切换任务或账号后丢弃旧命令的界面回调。
取消响应会触发重新读取状态，取消前的慢 GET 不能把界面改回运行中。`canceled` 使用独立状态，
不展示为执行失败，重试入口仍由服务端控制。尚未创建的流水线子构建没有日志时，不循环报错。

`GET /api/repositories/{id}/runtime` 按当前账号范围汇总完整构建和部署记录，返回每个 MCP 的
最新构建、当前源码构建、运行实例、源码比较结论及总数。存储投影只复制汇总所需的记录，
概览不受历史分页窗口影响。部署来源通过同一 MCP、镜像仓库及 digest 匹配；存在清单 commit
时还需一致。仅有可变 tag 或清单 commit 的旧部署标为来源未知，不能据此宣称正在运行当前源码。
Console 对尚未提供该接口的旧 Manager 保留有界窗口兼容路径。

仓库目录、概览和各历史页由 TanStack Query 管理请求去重、AbortSignal、缓存和失效刷新。
查询键包含管理账号及权限范围；账号、角色或 MCP 分配发生变化时更换 QueryClient，并取消
和清除旧缓存。缓存不持久化到浏览器存储，也不包含 Playground token。后台回退检查使用结构
共享保留相同数据的引用，只有首次加载切换分页控件的忙碌状态；任务活跃时加快检查，隐藏
页面暂停定时检查，返回页面后重新检查。操作完成后仅使当前账号、当前仓库的查询失效。
权限拒绝或仓库不再可访问时停止展示旧查询结果并刷新账号范围；临时服务故障保留最后一次成功数据。

Go 变更索引由 DocStore 的成功提交触发，JSON 和 PostgreSQL 使用同一条发布路径；写入失败或
记录未变化时不发出通知。索引按仓库和 MCP 维护版本，只保留作用域及计数，不保存业务记录或
凭据。实体更新仅检查当前记录，批量恢复比较集合；读取版本和等待通道在同一个锁内完成，避免
读取与订阅之间漏掉更新。索引只用于失效通知，连接重建后仍需重新读取授权数据。

`GET /api/events/repositories?repoId=...` 提供独立的 Console SSE；省略 `repoId` 时只订阅仓库目录。
通知仅携带不透明版本和受影响的查询类别，按当前账号过滤仓库与 MCP；目录变更还需比较授权投影，
不会暴露其他 MCP、凭据或私有 Gateway 快照。首次连接和每次重连均发送 `ready` 要求补读，不将
`Last-Event-ID` 当作持久消息游标。心跳每 20 秒复核 Session，通知前也重新检查；权限变更或登录失效
发送 `access-changed` 并结束连接。浏览器原生 EventSource 的连接规则见 [SSE 标准](https://html.spec.whatwg.org/multipage/server-sent-events.html)。

Console 在仓库页复用一个事件连接，正常连接时关闭目录及详情的定时查询，只让受影响的查询失效。
重连补读会先取消旧请求，避免订阅前的慢响应覆盖新状态；短时连续通知合并处理。隐藏页面关闭连接，
返回时重新订阅补读。断线、旧 Manager 或不支持通知的存储回退到有界轮询；HTTP 永久关闭的连接每
30 秒重试一次。任务日志继续使用原有字节游标增量读取。部署观察仅在状态、错误或拓扑变化时更新
`updatedAt`，相同健康结果、重复错误和副本排序变化不会制造通知。

职责边界：

- Console 不能成为权限判断的唯一位置；隐藏按钮不等于服务端授权。
- Console 不保存平台业务状态，刷新后以 Manager 返回的数据为准。
- 页面中的“平台账号”和“Playground 模拟用户”是两块独立状态：前者决定管理权限，后者只用于 MCP 调试。
- Console 不直接连接下游 MCP，调试请求经 Manager 适配后交给 Gateway。

源码按职责组织在 `apps/console`：`src/bootstrap.tsx` 只挂载应用；`src/app/` 负责页面导航、布局和跨页面状态；`src/features/` 放仓库、服务、发布集、Playground 等业务模块；`src/components/` 放不依赖具体业务的界面组件；`src/lib/` 放跨模块复用的纯逻辑。`src/api.ts`、`src/model.ts` 是 Manager API 适配与前端类型边界，`src/generated/` 由 OpenAPI 生成。业务模块的请求和状态应优先留在本模块，对跨页面共享的数据由 `app/` 持有；`tests/` 验证模块行为和页面集成。

### Manager

Manager 是平台控制面，也是执行基础设施操作时的编排中心。它保存平台期望状态，负责把仓库、配置、
构建、部署和服务目录转换成 Gateway 可以消费的路由快照。

主要功能：

- 维护独立的平台管理账号、Session、`admin` / `project` 角色和项目账号的 MCP 分配范围。
- 注册、同步和管理 Git 仓库，扫描仓库内的 `mcp.yaml`。
- 支持一个仓库包含多个 MCP，并以单个 MCP 为粒度构建、部署和更新。
- 发现本地源码 MCP，注册外部 HTTP MCP。
- 维护统一服务目录，记录来源、期望状态、实际状态和冲突。
- 创建构建任务，保存构建阶段、日志、镜像 tag、digest 和源码版本。
- 编排 Docker 或 Kubernetes 部署，支持重试、回滚和移除。
- 提供“构建后部署”流水线，并在重启后恢复或收口任务状态。
- 保存平台配置、仓库、构建、部署、流水线、服务目录和发布集。
- 管理 Git SSH 部署密钥、Secret 引用和管理操作审计。
- 根据当前服务、部署、访问规则和发布集生成版本化 Gateway 快照。
- 向 Gateway 提供快照和动态资源归属等内部接口。

职责边界：

- Manager 不作为外部 MCP Client 的数据面入口。
- Manager 不承担高频工具调用转发，正常 MCP 流量必须经过 Gateway。
- Manager 是平台期望状态和数据库 Schema 的主要所有者，通常保持单写者。
- Manager 与 Gateway 通过版本化契约通信，不能要求 Gateway 依赖其内部实现。

### Gateway

Gateway 是平台唯一的 MCP 数据面入口。它消费 Manager 发布的路由快照，对调用者进行身份识别和权限检查，
再把 MCP 请求路由到正确的下游服务或副本。

主要功能：

- 提供聚合 MCP、单服务 MCP 和工具发布集入口。
- 聚合下游工具、资源和 Prompt，并处理名称或 URI 冲突。
- 校验或接收入口用户身份。
- 按用户、组、角色和目标 MCP 执行 `discover`、`call` 权限。
- 为下游请求注入经过验证的用户上下文和请求 ID。
- 隔离入口用户凭据与下游服务凭据。
- 拉取并校验 Manager 的版本化路由快照。
- 建立和维护下游 MCP 连接，选择服务或运行副本。
- 将任务型调用绑定到具体副本，并支持副本排空。
- 执行限流、可选并发准入、调用审计和指标采集。
- 维护动态资源归属、签名下载链接和 last-known-good 快照。
- 提供存活、就绪和 Prometheus 指标端点。

职责边界：

- Gateway 不负责 Git 仓库管理、镜像构建或工作负载部署。
- Gateway 不修改平台期望状态，只消费 Manager 发布的快照。
- Gateway 副本应可水平扩展；跨副本一致的数据使用共享状态或签名路由信息。
- Gateway 不直接依赖 Console，也不引用 Manager 的内部实现。

### Console 调试链路

```text
平台账号 Session ──► Manager 管理鉴权

Playground 模拟用户 JWT
  └─ Console Playground
       └─ Manager 调试 API（专用模拟用户请求头）
       └─ Gateway MCP 入口
            └─ 下游 MCP
```

Manager 在调试链路中只做管理协议到 MCP 调用的适配，不替代 Gateway 的身份、权限和路由职责。

### 责任归属速查

| 需求 | Console | Manager | Gateway |
|---|---:|---:|---:|
| 页面展示和交互 | 主责 | 提供数据 | 不参与 |
| Git 仓库扫描 | 展示/触发 | 主责 | 不参与 |
| 镜像构建和部署 | 展示/触发 | 主责 | 不参与 |
| 平台状态持久化 | 不负责 | 主责 | 仅数据面局部状态 |
| 路由快照生成 | 不负责 | 主责 | 消费 |
| MCP 协议入口 | 不负责 | 仅调试适配 | 主责 |
| 平台管理身份 | 登录和展示 | 认证并按 `mcpIds` 授权 | 不参与 |
| MCP 调用身份 | 仅配置 Playground 模拟值 | 不解析，仅在调试链路透传 | 认证和解析 |
| MCP 调用授权 | 不负责 | 配置规则 | 执行规则 |
| 下游 MCP 连接 | 不负责 | 观察/管理 | 主责 |
| 审计 | 展示 | 管理操作审计 | 调用审计 |
| 多副本任务路由 | 不负责 | 发布副本信息 | 主责 |

## 状态与密钥边界

### 原则

- Manager 是期望状态、构建记录和部署记录的唯一写入者。
- Gateway 不读取 Manager 的私有状态文档，也不与 Manager 共享卷。双方各自用独立连接访问的
  共享表包括动态资源归属 `mcp_platform.learned_resource`、可选的跨副本任务状态
  `mcp_platform.task_record`，以及按天分区的审计日志 `mcp_platform.audit_event`。
- Manager 的执行面只维护其管辖运行目标的实际状态，不写其他来源的表。
- Console 不持久化平台业务状态。
- 数据库存状态和密钥引用；凭据明文由独立 secrets 后端保存。
- 子进程必须使用文件时，只生成最小权限、短生命周期的私有临时文件。

### Manager 状态

本地开发默认使用 `DATA_BACKEND=json`，状态位于 `MCP_DATA_DIR`。生产可使用
`DATA_BACKEND=postgres`，由 `DATABASE_URL` 指定 PostgreSQL。两种实现共享同一存储接口，
不影响对外契约。

部署模板到环境变量的映射：

| 部署形态 | 配置项 | 注入的环境变量 |
|---|---|---|
| Helm | `manager.database.existingSecret`（key `database-url`）或 `manager.database.url` | Manager：`DATA_BACKEND=postgres` + `DATABASE_URL` |
| Helm | `manager.database.migrateJson=true` | Manager：`MIGRATE_JSON_TO_PG=true`（一次性导入旧 JSON 状态） |
| Helm | `gateway.database.existingSecret` / `url`，留空则复用 `manager.database.*` | Gateway：`GATEWAY_DATABASE_URL` + `GATEWAY_LEARNED_TABLE` |
| Helm | `state.enabled=false` | 必须同时配置 `manager.database.*`，否则 chart 直接渲染失败 |
| Compose | `DATA_BACKEND` / `DATABASE_URL` | Manager 与 Gateway 都读取；Gateway 可用 `GATEWAY_DATABASE_URL` 覆盖 |

Manager 管理的状态包括：

- 平台配置与 ACL；
- Git 仓库目录和服务目录；
- 工具发布集草稿、生效修订版和上一修订版；
- 构建、部署与流水线记录；
- 平台管理账号、MCP 分配范围与管理 Session：PostgreSQL 中为
  `management_accounts`、`management_account_mcps`、`management_sessions`；JSON 后端使用
  `platform-accounts.json`。它们与 Gateway 的 `AUTH_MODE` 独立；
- Gateway 控制快照的 revision、校验和与文档：`DATA_BACKEND=postgres` 时存入单行表
  `mcp_platform.gateway_snapshot`（json 后端写 `GATEWAY_SNAPSHOT_PATH` 文件）。从 json 切到
  postgres 时若表内为空且文件存在，Manager 会一次性导入——Gateway 会忽略 revision 不大于
  自己已应用值的快照，计数器回退会让所有副本卡在旧路由上；
- Manager 审计记录：`DATA_BACKEND=postgres` 时写入按天分区的 `mcp_platform.audit_event`，
  保留期由 `AUDIT_RETENTION_DAYS` 控制（见「审计日志」）；json 后端仍写 `AUDIT_LOG_PATH` 文件。

状态文档表（catalog / builds / deployments / pipelines / service_catalog / tool_publications）每行一个实体、`payload`
是 JSONB 源数据。Manager 按**实体增量 upsert**：只有变化的行会写，`updated_at` 也只在该行变化时刷新；
热字段（`builds.phase`、`deployments.state` 等）建了表达式索引，可直接用 SQL 检索，无需把字段复制成
可能漂移的独立列。

Gateway 控制快照是 Manager 私有持久状态（PostgreSQL 后端下即 `mcp_platform.gateway_snapshot`
单行，仅 Manager 读写；Gateway 本地的 last-known-good 文件仍属节点私有）。Gateway 优先通过 Manager
主 HTTP 端口上的 `GET /internal/snapshot/stream` 接收 SSE 更新；失败时回退到
`GET /internal/snapshot?since=<revision>` 轮询。Gateway 校验 checksum 和 revision 单调性，
不直接查询这些表或文件。

工具发布集由 Manager 独占写入：JSON 后端使用 `${MCP_DATA_DIR}/tool-publications.json`，PostgreSQL
后端使用 `mcp_platform.tool_publications`。Gateway 不直接读取该表或文件，只消费控制快照内由当前
生效修订版派生出的发布路由；因此 Gateway 多副本不需要共享发布集写状态。

### Gateway 共享状态

Gateway 维护节点本地的下游连接与路由代；动态 `resource_link` 的归属
必须跨副本一致：聚合入口的一次 `tools/call` 会让某个副本学到"该 URI 属于哪个 server"，随后落到
任意副本的 `resources/read` 都要能解析。共享方式按环境变量选择：

- **PostgreSQL（推荐；多副本的默认选择）**：网关用 `GATEWAY_DATABASE_URL`（未设置时回退
  `DATABASE_URL`）连接**平台同一个库**，直接读写 `mcp_platform.learned_resource`
  （表名可用 `GATEWAY_LEARNED_TABLE` 覆盖）。写入是单行 UPSERT、读取走主键索引、
  过期行由写路径上的定期 `DELETE` 清理。
  **共用库是默认做法**；需要隔离时给网关一个专用角色，按启用功能授予共享表权限：

  ```sql
  CREATE ROLE mcp_gateway LOGIN PASSWORD '...';
  GRANT USAGE ON SCHEMA mcp_platform TO mcp_gateway;
  GRANT SELECT, INSERT, UPDATE, DELETE ON mcp_platform.learned_resource TO mcp_gateway;
  -- 开启 GATEWAY_TASK_STORE_ENABLED 时再授予：
  GRANT SELECT, INSERT, UPDATE, DELETE ON mcp_platform.task_record TO mcp_gateway;
  -- 审计日志只追加：授分区父表的 INSERT 即可，无需 DDL，也无需逐分区授权。
  GRANT INSERT ON mcp_platform.audit_event TO mcp_gateway;
  ```

  这些表都由 **Manager 创建**（它是平台唯一的迁移执行者）。网关启动时
  只用 `to_regclass` 做一次存在性检查——这是目录查询、不需要 DDL 权限——因此专用角色完全
  不需要 CREATE 权限；只有表确实不存在、且角色被允许时才会执行建表语句。
- **经 Manager 镜像（未配置 PG 时的退路）**：写入 `POST /internal/learned-resources`，
  其它副本通过 `GET /internal/learned-resources?key=` 读取。多副本仍然一致，但依赖 Manager 在线，
  且 Manager 重启会清空——适合单副本或尚未接入 PG 的小规模部署。

两种方式下 key 都是 `sha256(issuer \0 subject \0 uri)`：PG 方案连 Manager 都不经过，
镜像方案下 Manager 也看不到用户标识或资源 URI。TTL 15 分钟，总条数有上限。
本地副本始终保有一份内存缓存，因此共享存储只是"跨副本补齐"，不是热路径依赖。

**动态资源归属的失败语义：共享存储不是 readiness 依赖。** 数据库不可用时，动态 URI 读取降级为副本本地
缓存（并记录错误）；`tools/list`、`tools/call`、`/mcp/:id` 直连端点与下载全部不受影响。

任务表有更严格的**启动语义**：开启 `GATEWAY_TASK_STORE_ENABLED` 且配置数据库 URL 后，
Gateway 首启必须连通数据库并确认任务表；失败时启动失败，不会转成进程内存。未配置数据库 URL
时才使用进程内存并警告无法跨 Gateway 副本共享。启动后的数据库中断不使已有路由自动变为
NotReady，但跨副本任务续查和任务指标会受影响；详见[横向扩展指南](mcp-horizontal-scaling.md#5-任务表)。

### 审计日志

Manager 与 Gateway 的审计事件写入同一张按天分区的 `mcp_platform.audit_event`，因此审计在
Gateway Pod 重启后仍然保留，也能与 Manager 事件一起用 SQL 查询。

- **分区**：`RANGE ("timestamp")` 按 UTC 日切分，主键 `(timestamp, id)`（分区表的唯一约束必须
  包含分区键）。常用检索字段 `subject` / `action` / `server_id` / `timestamp` 是独立列，
  完整事件同时保存在 `payload jsonb`，字段扩展不会丢数据。
- **保留**：`AUDIT_RETENTION_DAYS`（默认 90，`0` = 永久保留）。Manager 在启动时以及之后
  每小时预建「今天 -1 .. 今天 +7」的每日分区，并 `DROP` 掉早于保留截止日的整张分区——
  清理是目录级操作，不产生大事务，也不会留下表膨胀。
- **写入权限**：Manager 是唯一迁移执行者，创建父表与全部分区；Gateway 只 `INSERT`，
  不需要任何 DDL 权限。Gateway 用 `to_regclass` 做一次目录探测（同样不需要权限），
  表不存在时（json 后端）自动退回节点本地 JSONL 文件。
- **失败语义**：审计不是 readiness 依赖。数据库不可用、角色缺权限或当日分区缺失时，
  事件回退写入本地 JSONL 文件，请求本身不受影响。

### 服务间认证

用户认证（`AUTH_MODE`）与服务间认证是分开的：

- `GATEWAY_CONTROL_TOKEN` 保护 `/internal/snapshot` 与 `/internal/learned-resources`，并授权 Manager 对 Gateway 做只读 MCP 能力探测。
- 它始终启用：未配置时请求被拒绝（fail-closed），比较是常量时间的；生产环境缺少它时 Manager
  拒绝启动，Compose/Helm 也会直接报错。
- `AUTH_MODE=none`（纯内网）只关闭用户认证，不会关闭它。

### Gateway 状态

每个 Gateway 副本只有节点私有状态：

- 已验证的 last-known-good（LKG）控制快照；
- 节点本地的下游 MCP 连接；
- 节点本地限流计数；
- 节点审计缓冲或输出。

LKG 可使用私有 `emptyDir` 或本地目录。没有新控制连接时，Gateway 可从有效 LKG 恢复；
没有有效快照时存活探针成功、就绪探针失败。副本之间不共享 LKG。

除上述节点私有状态外，跨副本共享的数据包括动态资源归属、可选任务状态与审计日志。
它们都不在 Pod 卷里，而是位于平台 PostgreSQL（可共用库，或使用专用角色）；归属表在未配置
PG 时还可经 Manager 的内部端点镜像。任务表不提供这种镜像路径。

### 密钥

凭据一律通过 `secretRef` 引用，配置里不保存明文。当前解析形式包括：

- `env:NAME`：环境变量；
- `file:/absolute/path`：显式文件；
- 绝对路径：平台管理文件；
- 简单名称：环境变量或 `/run/secrets/<name>`。

下游 HTTP 凭据走 `mcpServers[id].authentication.secretRef`（或 `downstreamAuth` 覆盖）。
注意 `mcpServers[id].headers` 与 stdio 的 `env` 是**逐字存储、逐字注入**的通用字段：
平台不对它们做脱敏，也不区分引用与明文，所以不要把令牌/密钥直接写进去，否则会随
`platform_config.payload` 落库并进入控制快照。

Git token、SSH 私钥、镜像仓库凭据和下游 MCP 凭据都不得写入控制快照日志或审计。
控制快照可以携带 `secretRef`，由实际发起下游连接的 Gateway 在自己的安全边界内解析。

平台自动生成的 Git 部署密钥（Ed25519）在 `DATA_BACKEND=postgres` 时持久化在
`mcp_platform.ssh_deploy_key`，每把密钥一行，`payload->>'privateKey'` 为 OpenSSH 格式私钥。
行 id 有两种：

- `deploy`：平台级兜底密钥，供没有专属密钥的 `ssh-key` 仓库使用；
- `repo:<repositoryId>`：该仓库自己的密钥。Gitea 等把部署公钥绑定到单个仓库（一把公钥只能给
  一个仓库），所以每个仓库各生成一把，创建仓库时在控制台生成并入库。

数据库为权威来源，`MCP_DATA_DIR` 下的文件只是 ssh/git 使用的镜像（仓库密钥位于
`ssh/repos/<repositoryId>/id_ed25519`）——即使数据卷随容器更新丢失，密钥对也从数据库恢复，
配置在 Git 服务上的部署公钥不受影响。json 后端仍只落盘文件。

该表在库中为空而数据卷里已有密钥时（例如刚从 json 后端切到 postgres，或数据卷在多个实例间共享），
导入的是卷里的现有密钥而不是新生成的一对；两个实例同时首启时，`ON CONFLICT DO NOTHING` 的胜者
为准，败者采纳并重写自己的镜像文件，因此库与各镜像不会分叉。反过来，**数据卷不共享**地从零切到
postgres 会生成新密钥对，Git 服务上的部署公钥需要重新粘贴。镜像文件不可写时（只读数据目录）
密钥仍在库中可用，但 `git`/`ssh` 拿不到可用私钥文件，平台会直接报错而不是让 ssh 报认证失败。

`ssh-key` 仓库解析私钥引用的优先顺序是：仓库自己的 `secretRef` → 该仓库生成的专属密钥 →
`MCP_GIT_SSH_SECRET` → 平台级兜底密钥。专属密钥排在 `MCP_GIT_SSH_SECRET` 之前是刻意的：
Git 服务的部署公钥只对单个仓库有效，若平台级默认值优先，一旦配置了它就会让所有仓库的专属密钥
失效。专属密钥只由管理接口（`POST /api/repositories/{id}/ssh-key`）显式生成，拉取/构建路径
不会隐式新建密钥。

生产环境应把引用解析接到 Kubernetes Secret、Vault 或云密钥服务。替换 secrets 后端不得改变
OpenAPI、JSON Schema（`mcp.yaml`）或 MCP 协议。

数据库连接串属于凭据。共用平台库时可以直接复用控制面的 `DATABASE_URL`；需要最小权限时把
`GATEWAY_DATABASE_URL` 放在独立 Secret 中，使用只授 `mcp_platform.learned_resource`（读写）、
按需授 `mcp_platform.task_record`（读写）与 `mcp_platform.audit_event`（仅 INSERT）的专用角色
（见「Gateway 共享状态」的授权语句）。

### Kubernetes 挂载

- Manager：挂载自身持久状态、Catalog 扫描 checkout、构建 checkout/cache、registry 凭据、
  Git 凭据，以及运行时驱动所需的权限（Docker socket 或短期 projected Kubernetes token）。
- Gateway：仅挂载节点私有状态及其需要解析的下游密钥；不挂载 Manager PVC。
- 管理 UI：静态产物内嵌在 Manager 镜像中，无需业务状态卷。

数据库迁移、密钥轮换和备份恢复均应在所属服务边界内完成，不能以共享数据库表、共享目录或
跨服务源码引用作为兼容通道。
