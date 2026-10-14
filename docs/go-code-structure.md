# Go 代码结构与重构边界

Go 是当前实现，TypeScript 旧实现仅作为外部行为参考。以下说明当前代码组织，不代表所有模块已经完成标准化。

## 共享契约与 MCP SDK

| 模块 | 职责 |
|---|---|
| `go-contracts` | 平台 DTO、任务持久化与转发视图、资源归属和历史数据适配。旧 MCP 校验入口委托给 SDK，不维护第二份协议规则。 |
| `go-mcp-protocol` | 通用扩展声明检查、JSON Schema 校验基础设施和 JSON 安全整数规则。不能依赖平台契约或服务。 |
| `go-mcp-tasks` | Tasks V1/V2 的协议类型、schema、能力判断与 Tasks API。官方状态只接受 `cancelled`；平台旧拼写适配放在 `go-contracts`。 |
| `go-mcp-apps` | MCP Apps 的协议类型、schema、元数据检查和服务端辅助函数。 |
| `go-mcp-conformance` | 独立的一致性场景、测试断言和运行器。完整度与已知差异见下文[官方 SDK 对照审查](#官方-sdk-对照审查)。 |

依赖从服务指向平台契约和 SDK；`go-contracts` 的兼容入口可以依赖 SDK，SDK 不得反向依赖平台。
Tasks 的 schema 在 `go-mcp-tasks/internal/taskwire` 中，Apps 的 schema 在 Apps 包中；两者共用协议基础设施。
`scripts/check-go.mjs` 检查 SDK 的完整模块依赖图，阻止直接或间接引入 `contracts`、`gateway`、`manager`。

平台的 `AppResourceURIs` / `AppBaseURI` 处理旧元数据、资源路由和缓存 URI；它们与 Apps 契约检查承担不同职责，保留在 `go-contracts`。

## Manager

- `cmd/manager/main.go`：日志初始化、命令分发、系统信号和退出码。
- `internal/app`：应用组装根。`app.go` 连接各组件，`runtime.go` 管理运行时组装与后台任务，`adapters.go` 适配构建和部署端口，`dbcheck.go` 提供数据库检查。业务包不能反向依赖 app。
- `internal/accounts/login_limiter.go`：管理登录和首次设置的来源、账号、并发与容量限制；零值可用。control 包只把拒绝结果转换为 HTTP 429 和 `Retry-After`。
- `internal/server/server.go`：HTTP 服务依赖、监听及生命周期；`routing.go`、`middleware.go` 管理路由分发、鉴权与请求记录，`snapshots.go`、`registry.go`、`learned_resources.go` 分别处理快照、内部注册与资源归属接口。保留 SSE Flush、请求大小限制和内部服务凭据规则。
- `internal/catalog/catalog_service.go`：目录服务配置与初始化；`catalog_document.go` 管理持久化文档及旧数据兼容，`catalog_readers.go` 提供读模型，`catalog_operations.go` 负责注册、同步和删除。
- catalog 包的 `scan.go`、`scan_walk.go`、`scan_entry.go`、`scan_endpoints.go`：扫描入口、目录遍历、清单投影与端点解析；保留清单优先级、构建上下文及 SourceRevision 规则。
- catalog 包的 `git_catalog.go` 负责提交解析和检出同步，`git_credentials.go` 负责 HTTPS/SSH 认证，`git_known_hosts.go` 负责主机密钥验证与记录；凭据直接交给 go-git，不再保留空的临时文件清理钩子。
- `internal/mcpclient/client.go` 保存连接生命周期与能力状态；`operations.go` 提供工具、资源和提示词调用，`request_decode.go` 解码原始结果，`sdk_transport.go` 负责 SDK 传输。
- `internal/bootstrap/config.go`：配置类型；`config_load.go` 负责 env 文件加载、默认值和组装，`config_environment.go` 适配环境变量解析库，`config_policy.go` 保留端口/路径、Token、别名和其他业务策略。
- `internal/build/manager.go`、`ports.go`：构建管理器配置、初始化及目录查询/构建执行端口。
- build 包的 `jobs.go`、`queue.go`：任务读写、重试/排队取消，以及"哪个排队任务值得执行"的判定与阶段持久化；后台构建仍独立于触发请求上下文。
- build 包的 `execution.go`、`recovery.go`、`logs.go`：仓库同步与构建参数组装、持久化文档与中断恢复、日志读取及写入错误记录。并发回归验证槽位上限、排队取消和请求结束后继续执行，未改变执行器或凭据规则。
- `internal/platform/job_queue.go`：`JobQueue` 统一持有排队 id、活跃 drain 计数与并发上限（一把锁），并提供"取槽 → 逐条弹出 → 在空队列判定同一把锁下释放槽位"的 drain 循环；构建管理器与流水线管理器各自只提供"这条 id 该不该跑"的 handler，两者不再各有一份记账实现。
- `internal/control/control_api_repositories.go`：仓库与仓库 SSH 密钥 HTTP 接口。
- `control_api_auth_middleware.go` 负责管理会话鉴权、角色与服务范围；`control_api_auth.go` 负责登录、首次设置、登出和 Cookie；`control_api_accounts.go` 负责账号 CRUD。认证策略与 HTTP 响应的边界由账号域限流器和控制 API 适配函数连接。
- `control_api.go` 注册每条路由时同时声明公开、登录、管理员、仓库写入或服务范围访问级别；认证中间件读取同一 ServeMux 的匹配模式，不再另写一套管理员路径前缀表。
- `control_api_http.go` 负责 JSON 响应、方法校验和恢复处理；`control_api_request.go` 负责请求体限制、JSON 解码、查询参数和请求标识。Console 接口的 400/413 行为仍与内部控制接口分开。
- `internal/control/control_api_builds.go`：构建与构建日志 HTTP 接口。
- `internal/control/control_api_deployments.go`：部署操作与部署日志 HTTP 接口。
- `internal/control/control_api_pipeline.go`：流水线 HTTP 接口。
- `internal/control/combo_manager.go`：构建/部署流水线配置、初始化及依赖端口。
- `combo_jobs.go`、`combo_recovery.go`、`combo_queue.go`：流水线任务操作、文档修复与中断恢复；后台队列调度与构建管理器共用 `internal/platform` 的 `JobQueue`，`combo_queue.go` 只保留流水线的排队判定。
- `combo_execution.go`：构建等待、部署执行及成功/失败收尾；保留已记录镜像标签的重试恢复点和收尾失败记录。超时回归验证流水线记录失败并执行收尾，不进入部署。
- `internal/control/control_plane.go`：控制平面配置、组件访问器和发布版本读模型。
- `control_plane_lifecycle.go`、`control_plane_servers.go`：启动恢复与关闭，以及服务读写、重载；恢复顺序和锁语义保持一致。
- `control_plane_publication.go`：路由发布、副本刷新和协调入口；保留来源优先级、凭据覆盖与发布确认语义。
- `control_plane_catalog.go`：多来源服务目录协调、期望/观察状态及能力摘要；本地来源在一次协调中只读取一次配置快照。
- `local_sources.go` 负责发现、环境覆盖和监督器协调；`local_sources_publication.go` 统一渐进就绪与最终同步的发布步骤，只对配置变化的本地服务重连。新发现的服务在准备进程前进入目录，显示为“启动中”。`gateway_control.go` 按路由内容而非协调次数生成修订号。
- `internal/control/ssh_key_store.go`：SSH 密钥存储配置、路径及仓库 ID 校验。
- `ssh_key_platform.go`、`ssh_key_repositories.go`：平台密钥与仓库部署密钥的读取、创建和再生成；并发创建仍复用同一个密钥身份。
- `ssh_key_persistence.go`、`ssh_key_files.go`：数据库权威存储与文件镜像、OpenSSH 格式生成/旧格式迁移及文件权限处理；保留镜像失败和独占创建的处理语义。
- `internal/control/control_api_servers.go`：服务列表、注册/更新/删除及 Console 视图。
- `control_api_settings.go`、`control_api_access.go`：管理身份、平台设置、访问授权和审计查询。
- `control_api_inventory.go`：外部服务及服务目录查询、平台当前用户工具的独立模拟用户代理；该代理仍使用 Playground 凭据，不使用管理身份。
- `control_api_server_auth.go`、`control_api_server_checks.go`：下游服务凭据管理，以及重载、检查和协议一致性诊断。
- `control_api_server_runtime.go`：服务来源、容器日志和本地运行时配置。这批仅在原 control 包内搬移声明，路由、方法校验、能力限制和错误响应保持一致。
- `control_api_plane.go` 保留 HTTP 所需的配置投影与发布适配；`control_api_plane_resources.go`、`control_api_plane_capabilities.go`、`control_api_plane_audit.go`、`control_api_plane_gateway.go` 分别处理资源校验、能力门禁、管理身份审计和 Gateway 配置。
- `control_plane_deployment_sync.go`、`control_plane_pipeline.go` 负责部署服务注册、流水线完成后的路由发布和系统审计；后台流水线直接调用 `ControlPlane.HandlePipelineSettled`，不依赖 HTTP API。相关测试位于 `control_plane_pipeline_test.go`。
- `control_api_fixture_test.go` 保存离线 Gateway 和部署 fixture；API 测试按账号、路由、响应契约、部署、设置和请求辅助函数分文件组织。
- `internal/gatewayregistry/registry.go` 负责 Registry 状态和通知；`state.go`、`diagnostics.go`、`lifecycle.go` 分别管理快照类型、协议诊断与连接生命周期，`clients.go`、`revision.go`、`reconnect.go` 分别处理用户客户端、版本确认和重连。控制包的 `gateway_registry.go` 只保留类型别名和构造入口。
- `runtime_control_server.go` 负责运行时控制服务入口；`runtime_control_operations.go`、`runtime_control_protocol.go`、`runtime_control_stream.go` 分别处理操作、协议校验和流式结果。
- `tool_publications.go` 负责发布记录存储；`tool_publications_operations.go`、`tool_publications_resolution.go`、`tool_publications_validation.go`、`tool_publications_cloning.go` 分别处理修改、绑定和 MCP App 元数据解析、校验及复制。版本摘要与资源授权键保持一致。
- `internal/runtime/deployment_manager.go`：部署管理器配置、状态读模型、端点解析和操作锁。
- `deployment_operations.go`、`deployment_removal.go`：部署/重试/回滚与停止/删除；驱动失败和持久化错误保持原有处理语义。
- `deployment_recovery.go`、`deployment_reconcile.go`：启动恢复、状态协调和副本刷新；恢复并发上限、刷新节流与拓扑比较规则保持一致。
- `deployment_spec.go`、`deployment_logs.go`：资源/环境覆盖、密钥解析、配置摘要及部署日志。
- `internal/runtime/k8s_driver.go`：Kubernetes driver 配置、client-go 客户端构造和部署/移除协调。
- `k8s_objects.go`、`k8s_apply.go`：Deployment/Service/PVC 对象构造和创建/更新；更新保留现有资源版本及 Service 地址分配。
- `k8s_observation.go`、`k8s_logs.go`：状态/副本观察、rollout 等待、拓扑读取失败记录和 Pod 日志读取。
- `k8s_autoscaling.go`、`k8s_resources.go`：HPA 策略与平台默认值，以及 CPU/内存/存储量转换。继续使用 typed client-go，在原包内拆分，未增加运行时依赖。
- `internal/runtime/local_process_provider.go`：本地进程监督器配置、进程记录与服务操作锁。
- `local_process_lifecycle.go`、`local_process_reconcile.go`：进程启动/停止、健康等待和期望服务集合协调；保留关闭与启动交错时的清理行为。
- `local_process_launch.go`、`local_process_environment.go`：启动命令、Python/Node 依赖准备，以及环境变量合并；运行时端口仍拥有最高优先级。
- `local_process_state.go`、`local_process_logs.go`：进程状态持久化与读模型，以及日志分块解析和环形保留。日志回归覆盖 CRLF 跨写入、末尾未完成行、容量限制、返回数据隔离和超长未换行输出；环形缓冲区的性能基准见 [测量记录](benchmarks/audit-2026-10-10.md#local-process-log-ring-buffer)。
- `internal/runtime/docker_driver.go`、`docker_deploy.go`、`docker_observation.go`、`docker_support.go`：Docker 配置、部署、状态/日志观察及命令和健康检查；保留端口映射、资源覆盖及失败语义。
- `build_executor.go`、`build_executor_builder.go`、`build_executor_results.go`、`build_executor_logs.go`：构建执行、BuildKit 状态、推送结果/失败分类及命令日志；保持重试和凭据传递规则。

HTTP API 暂时仍在 control 包中，这一步只按功能整理文件，不宣称已完成 HTTP 与控制面协调的跨包隔离。

## Gateway

- `internal/store/learned_resource.go` 保留本地资源归属缓存及公共端口；`learned_resource_layered.go`、`learned_resource_postgres.go`、`learned_resource_remote.go` 分别实现本地/远端组合、PostgreSQL 与 Manager HTTP 存储。保留本地写入优先、远端失败降级、TTL 和容量规则。
- `internal/node/node.go`：Node 状态、依赖组装、启动和关闭。
- `dependencies.go`、`identity.go`：基础设施依赖与身份认证器构造。
- `http.go`：路由注册和 MCP 请求编排；`http_download.go` 解析签名下载来源，`http_mcp_auth.go` 处理身份、限流与审计，`http_mcp_target.go` 解析服务、主机路由和发布集目标。准入成功后才解析目标并转发。
- `snapshot.go`：应用身份/权限快照，调用拓扑协调，记录孤立任务宽限期。
- `route_reconciler.go`：独立的拓扑协调组件，仅通过消费方接口更新路由和清理离线副本任务；不依赖 Node、HTTP 或进程生命周期。
- `admission.go`：并发准入、副本选择、任务负载缓存。
- `diagnostics.go`：健康检查、控制状态和指标端点。
- `task_handler.go` 处理任务请求；`task_status.go` 管理状态记录、旧版取消结果与孤立任务收尾，`task_rpc.go` 负责审计与 JSON-RPC 响应，`orphan_sweep.go` 运行后台清理。
- `internal/registry/registry.go`：注册表状态和拓扑更新；`types.go` 放公开描述类型，`connections.go` 处理副本连接选择与负载。
- Registry 的 `capabilities.go` 负责握手诊断和能力发现；`request.go` 负责原始请求入口，`request_framing.go`、`request_headers.go`、`request_ids.go` 分别处理协议帧与头、下游凭据及 JSON-RPC ID，`sdk_transport.go` 对接官方 SDK 传输。
- `internal/gateway/handler.go`：Handler 组装与业务方法分发；`sdk_server.go` 负责官方 SDK 入站传输适配。
- `tools.go`、`resources.go`、`prompts.go`：工具、资源和提示词业务；资源归属及动态资源学习仍在资源模块中。
- `authorization.go`：发现/调用授权与工具归属；`tasks.go`：任务能力判断、签发与记录；`downloads.go`：下载链接改写。
- `responses.go`、`audit.go`：业务 JSON-RPC 响应和审计记录。模块拆分在原包内完成，未改变公开接口或跨包依赖。
- `task_listen.go` 保留订阅生命周期与轮询循环；`task_listen_protocol.go` 处理参数校验、SSE 帧和状态指纹，`task_listen_snapshot.go` 负责任务状态查询及订阅审计。

测试按路径、诊断、身份、HTTP 路由、快照/任务、下载和准入拆分；共享测试夹具保留在 `node_test.go`。

## 演进规则

- 优先按职责与依赖边界拆分，不以行数作为唯一依据，不给每个函数建立文件。
- 普通生产文件以 200–400 行作为检查参考，超过 500 行复核职责；这不是 Go 的硬性规范。测试和生成代码单独判断。
- 小接口定义在消费方；只有确实存在独立职责时才新增类型或包。
- 平台管理账号与 Playground 模拟用户保持独立，不能因结构调整合并权限和身份语义。
- 每批重构保持外部 API 与契约不变，并通过全量测试、`go vet` 和竞态检测。

Manager 部署管理与 Gateway handler 已按职责整理文件。后续仍需评估 Manager 控制面协调及 Gateway 授权/协议职责的跨包隔离；当前拆分不代表这些边界已完全独立。Registry 已按连接、能力、请求和传输整理文件，但尚未完成这些职责的跨包隔离。

## 成熟方案替换评估

重构前先判断代码是在实现平台业务规则，还是重复实现通用协议和基础设施能力。以下为候选决策，不等于已经引入或完成迁移。

| 范围 | 当前实现 | 决策与迁移门槛 |
|---|---|---|
| MCP 客户端与传输 | Manager mcpclient 与 Gateway registry 已使用官方 [MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk) 的 Streamable HTTP 和 JSON-RPC 接口；平台仍负责路由、身份、原始扩展字段与副本 Session | 保留 SDK 传输。继续核对新增协议方法与 SDK 支持范围，只在平台边界保留必要适配，并通过原始结果、超时、取消和 Session 回归测试验证。 |
| Kubernetes API | 已使用 typed client-go；driver 已按对象构造、资源应用、状态/副本观察、日志、HPA 策略及资源转换拆分 | 保留 [client-go](https://github.com/kubernetes/client-go)。若需要 watch/workqueue，再评估其现成组件；不为了文件较长引入整套 operator 框架。 |
| 环境配置 | 两端各自读取并转换环境变量 | 评估 [caarlos0/env](https://github.com/caarlos0/env) 处理字段映射和基础类型转换。业务默认值、生产环境密钥限制、跨字段校验仍由项目负责；迁移前固定空值、非法值、毫秒单位、旧变量别名和 env 文件优先级的行为测试。 |
| Docker 运行时 | **已迁移**：`github.com/moby/moby/client`（`client.FromEnv`，与 docker CLI 同一套 DOCKER_HOST/TLS 语义）负责容器创建、状态查询、日志与卷移除；错误按 `containerd/errdefs` 哨兵分类，不再解析 CLI 文本与退出码 | 保留 moby client。继续用 `cerrdefs.IsNotFound`/`IsConflict` 判定，禁止回退到字符串匹配；`--memory` 这类人类可读串在这里解析成字节（`docker/go-units`）。 |
| 镜像构建 | **已迁移**：`github.com/moby/buildkit/client` 直连 `BUILDKIT_ADDRESS`，用内置 `dockerfile.v0` 前端 + image exporter（`push: "true"`），digest 取自 `ExporterResponse["containerimage.digest"]` | 保留 gateway 客户端。`client.New` 不建连，务必保留 `Wait`/`Info` 的可达性检查；不再有 buildx builder 对象，`IMAGE_BUILDER` 只是展示名。若要客户端侧 LLB，注意本版本没有 `llb.Dockerfile`（走 `FrontendInputs`/前端）。 |
| Git 同步 | **已迁移**：`github.com/go-git/go-git/v5`（clone/fetch/resolve/物化）+ `golang.org/x/crypto/ssh` 解析部署私钥，镜像里没有 git/ssh 二进制 | 保留 go-git。稀疏检出是自实现的 cone 语义（根文件恒保留 + 选中顶层目录）：go-git 的 `SparseCheckoutDirectories` 用字符串前缀过滤，会漏掉根文件，不要换回去。 |
| 数据访问与迁移 | pgx、账号查询 sqlc、版本迁移 tern | 继续使用已有方案，不再引入另一套 ORM 或迁移工具。后续评估让手写查询逐步采用类型化查询。 |
| HTTP 路由 | 标准库 net/http 与 ServeMux | 保留标准库。大 handler 的问题先靠职责分离解决，不默认替换为 Web 框架。 |

### 配置解析迁移进度

Gateway 已引入固定版本 `github.com/caarlos0/env/v11 v11.3.1`，通过 Config 的 `env` 标签解析 19 个常规字符串、整数、浮点数和时长字段。
`config.go` 保留类型及校验，`load.go` 负责 env 文件加载、默认值及策略组装，`environment.go` 负责库适配，
`environment_compat.go` 与 `policy.go` 保留项目兼容和业务规则。

兼容规则：空值沿用默认值；非法数值保留初始化默认值；时长同时接受毫秒数字和 Go 时长字符串。
只允许数值转换错误回退，解析 Schema 或不支持类型等错误仍会阻止加载。日志不输出传入值。
`DEV_AUTH` 严格匹配、布尔开关语义、变量别名、Token 优先级、身份及表名校验仍由项目负责。
Manager 同样引入固定版本 `v11.3.1`，迁移 8 个常规整数/时长字段，移除旧的 `envInt`/`envDuration`。
Manager 保留数值两侧空白清理（Gateway 不清理）、构建并发下限 1，以及端口优先级、路径、生产 Token 和业务开关策略。
兼容测试通过公开的 Load 入口覆盖 6 个时长与 2 个整数字段，并验证 env 文件与显式环境变量的优先级。
两端目前只迁移常规字段，特殊业务配置仍由项目解析，不能视为全部配置实现已完成替换。

### MCP SDK 迁移进度

Manager `internal/mcpclient` 已引入官方 `github.com/modelcontextprotocol/go-sdk v1.8.0`。
使用 `mcp.StreamableClientTransport` 和 `jsonrpc` 的公开接口替换手写 HTTP/SSE 消息解析与 Session 处理，不是第三方 `mcp-go`。

- `client.go`：连接生命周期、握手结果与能力查询；`operations.go`：业务调用；`request_decode.go`：原始结果解码。
- `sdk_transport.go`：SDK Connection 适配、并发响应分发、取消与关闭；`RawRequest` 接收标准或扩展方法，不过滤结果字段。
- `http_transport.go`：Manager 特有的身份请求头、HTTP 错误类型及响应大小限制；HTTPClient 和 Headers 不直接修改调用方对象。
- `lists.go`：分页与项目缓存提示；`errors.go` 保留调用方依赖的错误类型与 HTTP 工具函数。

第一阶段是传输层迁移，不宣称已整体切换到高层 `mcp.Client` 或 `mcp.Server`。
握手仍保留项目既有协议版本和原始 capabilities，避免强类型转换丢失未知扩展。
调用结果保留完整 JSON，包括 Apps 的 UI 资源、CSP 元数据、未知内容类型和 Tasks V2 的 `resultType/taskId/ttlMs`。
Playground 的 tool/resource/prompt 请求现在转发调用方 `_meta`；管理账号凭据不参与模拟用户调用。
工具列表同时保留完整原始描述符，包括未知扩展、可选字段的缺省/空值及 Apps 元数据；发布摘要计算源描述符的哈希，别名只影响对外描述符。资源和提示的类型化列表仍是业务视图，需要未知描述字段时使用原始请求接口。

默认不宣称 Apps Host、Tasks、sampling 或 elicitation 能力；显式 capabilities 只应由实现相应能力的调用方提供。
当前客户端不启动独立 GET SSE 订阅，忽略通知，不实现服务端反向请求处理器，收到反向请求会返回 MethodNotFound。
这不是完整 Apps 沙箱/消息桥，也不是 Tasks 的新实现。Gateway 原有任务所有权、副本亲和和 App 资源授权保持不变。

Gateway Registry 同样引入官方 `v1.8.0`，握手、能力发现和原始调用使用 SDK Streamable HTTP / JSON-RPC 接口。
手写 SSE/响应匹配解析已移除；SSE 在收到匹配响应帧后立即返回，不再等待整个流结束。
握手记录下游 Session ID，能力发现和业务调用会复用它；原始扩展能力和调用结果保留，RPC 错误保留 Data。
请求封装会合并未知 client capabilities / extensions，且不修改调用方元数据；Tasks 声明仍以平台路由决策为准。

Gateway 每次 exchange 使用独立 SDK 逻辑连接，共享原有 HTTP/2 连接池。原因是不同上游客户端的 JSON-RPC ID 可能冲突，
现有代理契约要求原样转发 ID，不能使用 Manager 那种跨请求共享的 ID 分发表。
每副本 Session 由 Registry 持有，临时 SDK 连接不接管它，也不会在单次调用结束时 DELETE 共享 Session。
`sessions.go` 管理副本 Session 生命周期：未变化副本及 ready→draining 状态切换复用连接，
地址、凭据或能力版本变化时替换连接；移除、禁用、替换与关闭时使用旧配置凭据发送 Session DELETE。
清理行为遵循 [Streamable HTTP Session Management](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports#session-management)，
下游返回 404（已过期）或 405（不支持终止）按正常清理处理，其他失败记录警告，不回滚拓扑。
退役连接拒绝新请求，在途 exchange 最多等待 5 秒，超时取消本地请求；DELETE 最多 5 秒，关闭时另受调用方 deadline 限制。
此计数与负载均衡 inFlight 独立，包含握手、探测和直接原始请求。Node 先关闭入站 HTTP，再释放 Registry 与任务存储。
终止本地 HTTP 请求不等于取消下游异步 Task；移除副本后的 Task 仍由原有孤立任务机制处理。
目前不自动恢复下游主动过期的 Session，也不实现完整 SDK 高层 Session/通知生命周期。
不启用独立 GET SSE、自动重试或扩展 Host 回调，也未替换 Gateway 入站服务端和 MCP OAuth 身份层。
JSON 握手仍限制为 1 MiB，普通 JSON/单个 SSE 事件限制为 32 MiB；事件验证遵循 SDK，不承诺容忍任意非 MCP 帧。

Registry 生产文件按职责拆为约 130–270 行，测试按生命周期、请求、负载选择和并发拆分，共享夹具集中在 registry_test.go。

`auth`/`oauthex` 面向 MCP OAuth Bearer 验证与受保护资源元数据，不负责管理账号登录。
Gateway 现有身份模式还包含 trusted-gateway、内网身份、GoodCrew 元数据和部门映射，不能直接套用 RequireBearerToken 替换全部鉴权；
后续接入时应在 OAuth 端口适配现有身份验证器，明确资源地址、授权服务器与 scope 后再发布受保护资源元数据。

回归覆盖 JSON/SSE、并发请求、分页、HTTP/RPC 错误、Session 复用及 DELETE 释放、
原始扩展请求/结果、握手上下文分离和取消/超时/关闭。SDK 升级时需重跑这些兼容测试。

选择替代方案时记录：重复代码减少量、兼容性差异、维护状态与许可证、依赖规模、性能、错误/取消语义，以及可回退路径。MCP 范围控制、平台账号授权、任务副本亲和与部署期望状态属于平台业务，不能交由通用库自行决定。

## 官方 SDK 对照审查

以下是 2026-10-10 基于固定上游版本的审查记录，范围为 Go 服务、服务端契约与检查；浏览器 AppBridge 不在此次审查范围内。后续职责调整已将 Tasks schema 和能力检查移至 `go-mcp-tasks`，通用校验基础设施移至 `go-mcp-protocol`。

### 结论

**目前还不能标记为“官方 SDK 全量移植完成”。** 本轮修复了已确认的契约差异，并建立独立上游样本及导出 API 清单。Schema 接受或拒绝的对照测试、场景名称完整性和实际运行时行为分别验证；任何一个数量都不能替代另外两个。

| 包 | 本轮结果 | 尚未证明或尚未实现的部分 |
| --- | --- | --- |
| go-contracts | Tasks 能力、任务识别、ACK 和数值边界统一到共享官方 schema；扩展标识符规则修正 | 这是平台共享契约，包含平台专属字段和兼容转换，不能整体称为官方 MCP SDK |
| go-mcp-apps | 官方服务端 helper 行为对齐；39 个公开 schema 有 Go 校验和独立样本 | `ValidateWire` 不执行 Zod 的解析转换；平台资源诊断包含比 SDK schema 更严格的 URI、MIME、内容检查 |
| go-mcp-tasks | V1/V2 共 65 个 schema、能力协商、请求级门禁、服务端方法及订阅 filter helper | 官方 `client` 和 `receiver` 的完整运行时仍未移植；通知发送、订阅生命周期也没有完整 SDK 绑定 |
| go-mcp-conformance | 固定注册表全部 116 个名称有 Go 入口；客户端分发、版本标签、原始 SSE 解析及 OAuth stateless 校验边界已核对 | 官方各检查分支的成功、失败、警告、跳过、错误细节与评分完整等价仍未证明 |

### 固定的上游版本

| 官方项目 | SDK 版本 | Git commit | 协议 |
| --- | --- | --- | --- |
| [ext-apps](https://github.com/modelcontextprotocol/ext-apps) | 2.0.3 | `82221c0c8ce7661efa6771c9d461511b1650495f` | Apps 2026-01-26；核心 MCP 由 Go SDK 协商 |
| [ext-tasks](https://github.com/modelcontextprotocol/ext-tasks) | 0.2.2 | `899c1bbc869567670093face3591b39c28ce3219` | V2 2026-07-28；V1 2025-11-25 |
| [conformance](https://github.com/modelcontextprotocol/conformance) | 0.2.0-alpha.12 | `c37eec888e1c6ff140af79987a40008548b7cc5f` | 注册表中的 dated / draft / extension 标签 |

开发期从官方源码生成 JSON；Go 服务和 Go 测试读取已提交的快照，不启动 Node，不联网获取 schema。官方许可证随衍生快照保存。快照生成器拒绝与上述 commit 不一致的 checkout。

### 本轮已修复

1. **[P1] Tasks 能力声明错误启用功能。** 原先只判断扩展 key 是否存在，`null`、`true` 或非空对象也能启用 Tasks。现在要求严格空对象；服务端 envelope 的其他扩展值也必须是 JSON。Manager 先判断“是否声明”再诊断，避免非法声明被当作未声明。
2. **[P1] 嵌套 Tasks 输入缺少约束。** `inputRequests` 和 `inputResponses` 现在校验 sampling、roots、elicitation 的实际 union 和必要字段，不再接受任意对象。
3. **[P1] 服务端 Tasks 丢失元数据和请求级能力门禁。** 参数及结果使用官方 Go SDK 的 base 类型保留 `_meta`；V2 的每次 get/update/cancel 都检查能力，缺失时返回 `-32021` 和 `requiredCapabilities`。不从之前的请求推断本次声明。
4. **[P1] ACK 识别过宽。** Gateway 共享契约原先只判断 `resultType`，现在使用完整 CancelTaskResult schema，非法 `_meta` 等不再作为完成确认。
5. **[P2] Tasks 校验额外限制字符串。** 官方 SDK 的 taskId、时间字段是 string，不要求非空或 RFC3339。Go wire 校验已去除这些额外限制；平台需要时间计算时仍单独解析，并显式记录是否成功。
6. **[P2] Go 数值处理不统一。** 官方安全整数范围、`json.Number` 的指数表示及 Go 的各整数/浮点类型现在共用 JSON 数值边界；字符串数字、分数、非有限数和不安全整数被拒绝。
7. **[P2] Apps helper 与官方行为不同。** URI 新旧 key 互补时将空字符串视为缺失，保留两个非空 URI 的冲突值；工具可仅声明 visibility。注册 helper 不再强制执行平台检查。资源 helper 只为列表声明提供默认 MIME，不限制 handler 返回值。
8. **[P2] Apps 工具元数据诊断漏报。** 工具上禁止的 CSP、permissions 从警告修正为错误。增加 Go 类型保留“未提供”“显式空数组”“false”和“空对象权限申请”的区别。
9. **[P2] Conformance 覆盖判定与分发失真。** 期望名称改为官方注册表独立快照，客户端由实际 Go runner 注册表分发；未知名称、错误版本不再落入默认 tools_call 场景。
10. **[P2] SSE 按行当成 JSON。** 改为共享 eventsource 解析，处理多行 data、BOM、CR/CRLF、控制字段、未完成事件、读取错误和大小限制；初始化按匹配的 RPC ID 读取，并使用实际协商版本发送后续请求。
11. **[P2] OAuth fixture 与官方 context/CIMD 差异。** 预注册 context 补齐官方 discriminator `name`；CIMD 不再被错误要求执行 DCR。
12. **[P2] 旧 Tasks 只更名字段不够。** 增加独立 V1 类型及 `tasks/result`、`tasks/list`、get/cancel 服务端适配；V1 cancel 返回任务快照，V2 cancel 返回 ACK。两个 registrar 使用重叠的方法名，应分别用于相应版本服务器。

### 平台接入与后续修复

- Gateway 的真实 HTTP 路径已接入 Tasks V1 协商、嵌套创建结果、get、result、cancel 和 list。分页游标绑定调用者、入口范围和副本，保留下游分页游标；V1 与 V2 的方法和结果形状分别验证。
- 新任务令牌携带签名副本、协议代际和存储键。存储键区分副本、调用者、代际和任务创建时间，避免不同副本的相同 task ID 互相覆盖；共享表无需变更。旧令牌继续用原始下游 ID 查找旧记录。
- V2 后续请求保留请求级 Tasks 声明和 RPC 错误数据；缺少当前请求声明时拒绝。取消 ACK 不再充当 get 快照；终态不会被旧轮询恢复为运行中，`input_required` 计入活跃任务和失联清理。
- 合入 Gitee 后，无协议版本头的历史调用继续保留任务形状的取消缓存；当前 V2 请求读取下游实际快照，不把平台保留时长推断成下游 TTL。Gitee 的同主机 307/308、下游超时和 Manager 重启恢复修复同时保留。
- 发布入口及单服务入口在委托 Tasks 策略端口之前验证令牌范围；发布源发生变更时不绕过发布校验。
- Manager 原始客户端优先以 `server/discover` 接入 2026-07-28，每次请求携带协议及客户端元数据，保留未知字段与原始 JSON 数值。旧端点回退到 2025-11-25 initialize 并尊重协商版本；V1 根级 Tasks 声明保持原样。stateful 使用 ping，stateless 使用 discover，两个服务的分界一致。
- 五类 OAuth fixture 共用官方 stateless 校验及 discovery 响应生成。固定上游源码独立导出 20 个样本，核对接受/拒绝、HTTP 状态、错误码、错误 data、可选 clientInfo、发现响应及方法路由；Go 测试直接读取这些已提交样本。

上述平台代理链路不等于官方 Tasks requester/receiver SDK 的完整运行时。

### 尚存的明确缺口

#### [P1] Tasks 全量 SDK 运行时未移植

上游 `packages/ext-tasks/src/client/index.ts` 导出 70 个符号，`receiver/index.ts` 导出 10 个。目前 Go 包主要覆盖 core/server，不包含对应的完整执行系统：

- `withTasks`、`createTaskSessionFromClient`、SDK client port 绑定；
- TaskHandle/TaskController 的执行事件、轮询、结果等待、取消及关闭；
- 输入请求路由、输入关联错误、update 与多轮恢复；
- retention/recovery 策略、序列化任务引用、恢复所有权和事件读取所有权；
- V1 receiver 的 sampling/elicitation 异步任务、过期、终态淘汰、分页、取消与阻塞结果等待，以及关闭后恢复 SDK handlers。

**新增的 V1 server registrar 不等于官方 V1 receiver。** 官方 receiver 绑定的是 MCP Client 接收服务器的 sampling/elicitation 请求。需要独立实现该绑定及状态机测试，不能用服务端的四个方法代替。

#### [P1] Conformance 检查分支及 raw fixture 尚不完全等价

官方场景有入口并不证明输出相同。先前发现的 OAuth fixture 接受当前协议旧 initialize 或直接返回 204 的差异已修复，统一使用官方 `src/mock-server/stateless.ts` 的校验边界，并有 20 个官方源码样本对照。其他 raw fixture 及完整场景评分仍需用相同的正确和故意错误客户端/服务器比较 check ID、status 和错误数据；不能把共享校验 helper 的一致性扩大为全部场景等价。

当前协议 43 个客户端场景的初次交叉运行：29 个没有失败或跳过，5 个全跳过，9 个有失败。修复后 CIMD、预注册单独复跑均通过，尚未以此推断整批通过。

各场景的原始 check ID、status 和错误摘要保存于 [mcp-sdk-crosscheck.json](mcp-sdk-crosscheck.json)，供后续同目标差分复核。

失败不能全部归因于 Go：固定版本的 everything-client 不支持 custom/invalid headers、Skills 等场景；其当前协议 tools_call 缺少必需的 Mcp-Method；OAuth 仍使用有状态 SDK client；metadata-var2 发送的 resource 与无路径 PRM identifier 不一致。Go 不应为了让这些参考客户端通过而放宽协议约束。需要以官方 runner 对相同目标的判定完成双向比较。

旧协议 18 个必需场景交叉运行：15 个没有失败；两个场景不被 everything-client 支持，需分别使用官方 `elicitation-defaults-test.ts` 和 `sse-retry-test.ts`；metadata-var2 的精确 resource 检查失败。单元测试通过不能隐藏这些交叉运行结果。

#### [P2] Schema 校验不是 TypeScript 解析器

`ValidateWire` 返回 Go error，并验证序列化后的 JSON。它不返回 Zod 默认值或剥离未知属性后的对象，不提供 JavaScript Standard Schema 接口。Go struct 解析会按 Go 的 JSON 字段规则处理未知字段；需要保留完整原始数据时使用 map/raw JSON。现有平台 `canceled` 别名仅在兼容边界归一化，官方 wire validator 仍要求 `cancelled`。

Apps 的 `InspectToolMeta` / `ValidateReadResult` 是平台诊断 API：URI scheme、非空内容、base64 等检查要与 SDK schema 接受度区分。浏览器执行、iframe、CSP 生效与宿主行为按已确认范围排除，不能用服务端校验宣称通过浏览器 SDK 测试。

### Go 写法与验证

采用 typed structs、枚举常量、`context.Context`、SDK 参数/结果 base、error 返回、`maps.Clone`、`sync.OnceValues` 和不可变 schema catalog。可选标量用指针，可选 map/slice 使用 `omitzero` 保留显式空集合；动态 JSON 的 map 保留在协议边界。

独立 API 清单见 [mcp-sdk-upstream-api.json](mcp-sdk-upstream-api.json)：Tasks core 16、core/v1 55、core/v2 93、client 70、receiver 10，Apps server 16 个导出符号。数量包括类型、schema 和函数，不能视为相同数量的可执行功能。

Go schema 对照使用官方 `safeParse` 的接受/拒绝结果：Apps 1,052 条、Tasks 2,009 条，共 3,061 条样本，覆盖全部 104 个 schema 的至少一个合法样本。另有 SDK 会话、能力门禁、元数据、嵌套错误输入、SSE 和 JSON-RPC 负向测试。这是固定样本的判定一致性，不能证明全部可能输入或运行时行为等价。

WSL Ubuntu、Go 1.26.8：四个包和 gateway-go、manager-go 的原审查 build、vet、test、race 回归通过；职责拆分后七个模块的 build、vet、test、race 和 SDK 依赖方向检查也通过。当前协议和旧协议的参考客户端交叉测试如上保留失败与跳过记录。

重新生成快照（先在固定官方 checkout 安装开发依赖）：

```sh
node --import "$TASKS_ROOT/node_modules/tsx/dist/loader.mjs" \
  scripts/snapshot-mcp-reference.mjs \
  "$TASKS_ROOT" "$APPS_ROOT" "$CONFORMANCE_ROOT" "$PWD"
node scripts/check-go.mjs --quiet
```

下一次对齐的验收门槛：完整 core/client/receiver API 映射、Tasks 状态机与恢复生命周期验证、Conformance 同目标正反样本差分、所有适用协议版本；不能仅用通过 schema 或场景数量作为全量完成条件。
