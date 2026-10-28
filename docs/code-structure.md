# 项目代码结构与重构边界

Go 是服务端当前实现，Console 使用 TypeScript。以下说明当前代码组织，不代表所有模块已经完成标准化。

## 目录层级

| 路径 | 放置规则 |
|---|---|
| `apps/` | 可运行服务和 Console。Go 服务的 `internal/` 按业务能力分包，`cmd/` 只放进程入口。 |
| `packages/` | 可被服务引用的 Go 模块与 Console UI token；协议扩展和平台契约分别维护。 |
| `contracts/` | 对外 OpenAPI 与 JSON Schema；Go DTO 不放在这里。 |
| `deploy/` | Docker、Compose 与 Helm 部署配置，和应用源码分开。 |
| `scripts/` | 面向开发与 CI 的命令入口；共享实现归 `lib/`，开发监听配置归 `dev/`。 |
| `examples/` | 可复制或独立运行的接入示例，包括 `platform-user/` 的 Python/TypeScript helper。 |
| `docs/` | 需求、架构、接入和运维指南；快照、历史方案与基准记录分别归入 `changes/`、`archive/`、`benchmarks/`。 |

Console 的 `src/components/` 仅放跨功能复用的界面组件；工具、资源和 Prompt 调试归 `features/service-playground/`，MCP App 的 iframe、Host 桥接与审查归 `features/mcp-app/`，服务列表刷新归 `features/service-catalog/inventory.ts`，连接检查、删除和运行实例详情归 `features/service-detail/`，仓库部署密钥和平台运行状态归 `features/settings/`。

Console 测试集中在 `apps/console/tests/`，按源码归属分为 `app/`、`components/`、`features/<功能>/`、`lib/` 与 `contracts/`，共同的 Query Provider 和 EventSource 替身在 `helpers/`。文件名标明被测组件或行为，跨功能流程测试放在主要流程所属模块；Vitest 和 TypeScript 递归读取这些目录。

`scripts/run-dev-all.mjs`、`check-go.mjs` 等命令入口保持稳定，工具链查找和进程树管理实现位于 `scripts/lib/`。两个 Air 配置位于 `scripts/dev/`，启动器仍从仓库根目录运行，配置内的构建路径与监听范围以仓库根目录为基准。

SDK 对照的 API 清单与执行快照统一位于 `docs/changes/mcp-sdk/`，由旁边的审查记录链接；快照生成器也写入该目录。`docs/` 根目录保留当前指南，GitHub 与 Gitee 的校验分别保留在 `.github/workflows/`、`.workflow/`。

`manager-go/internal/control`、`gateway-go/internal/node` 和 `go-mcp-conformance` 目前各有较多同包文件。移动 Go 文件到新目录会创建新包并改变可见性；后续只有在能定义明确的输入、输出和生命周期边界时才抽出子包。`catalog/gitrepo` 已是独立包，物化实现按写入、清理和状态标记分文件，不增加跨包接口。

## 共享契约与 MCP SDK

| 模块 | 职责 |
|---|---|
| `go-contracts` | 平台 DTO、任务持久化与转发视图、资源归属和历史数据适配。旧 MCP 校验入口委托给 SDK，不维护第二份协议规则。 |
| `go-mcp-protocol` | 通用扩展声明检查、JSON Schema 校验基础设施和 JSON 安全整数规则。不能依赖平台契约或服务。 |
| `go-mcp-tasks` | Tasks V1/V2 的协议类型、schema、能力判断与 Tasks API。官方状态只接受 `cancelled`；平台旧拼写适配放在 `go-contracts`。 |
| `go-mcp-apps` | MCP Apps 的协议类型、schema、元数据检查和服务端辅助函数。 |
| `go-mcp-conformance` | 独立的一致性场景、测试断言和运行器。完整度与已知差异见[官方 SDK 审查快照](changes/mcp-sdk-review-2026-10-10.md)。 |

依赖从服务指向平台契约和 SDK；`go-contracts` 的兼容入口可以依赖 SDK，SDK 不得反向依赖平台。
Tasks 的 schema 在 `go-mcp-tasks/internal/taskwire` 中，Apps 的 schema 在 Apps 包中；两者共用协议基础设施。
`scripts/check-go.mjs` 检查 SDK 的完整模块依赖图，阻止直接或间接引入 `contracts`、`gateway`、`manager`。

平台的 `AppResourceURIs` / `AppBaseURI` 处理旧元数据、资源路由和缓存 URI；它们与 Apps 契约检查承担不同职责，保留在 `go-contracts`。
Manager 使用的共享 wire 类型按配置、部署、构建/流水线、目录、仓库和清单分布在 `go-contracts/manager_*.go`；`CanonicalJSON` 与稳定序列化实现同在 `stable_json.go`。公开类型名和 JSON 字段保持不变。
`go-contracts/identity` 的部门映射按解析与缓存、FastDB 查询/响应解码、配置校验分为 `department.go`、`department_query.go`、`department_config.go`；Gateway 继续通过同一个公开构造函数接入。
共享 PostgreSQL DDL 的标识符校验与建表顺序在 `go-contracts/schema.go`，任务、资源与快照表 SQL 在 `schema_tables.go`，审计表与分区维护在 `schema_audit.go`。跨语言 SQL fixture 测试继续检查生成结果。

## Manager

- `cmd/manager/main.go`：日志初始化、命令分发、系统信号和退出码。
- `internal/ownership`：Manager 共享状态的文件互斥、PostgreSQL 会话锁与失效监控；`bootstrap/ownership.go` 按实际后端选择资源，在加载状态前取得所有权。数据库连接池检查独立的所有权 context，app 在所有权丢失时停止整个 Manager。
- `internal/database` 的连接初始化区分正常写入与只读检查。`manager db-check` 使用只读连接并跳过 schema 初始化，避免诊断命令自动修复本应报告的差异；它可在 Manager 运行期间执行。
- `bootstrap/legacy.go` 在获得文件所有权后导入旧启动器留下的默认路径状态，完整写入临时文件后才以不覆盖的方式发布；Node 开发启动器仅编排进程，不再负责状态迁移。
- `internal/app`：应用组装根。`app.go` 连接各组件，`runtime.go` 管理运行时组装与后台任务，`adapters.go` 适配构建和部署端口，`dbcheck.go` 提供数据库检查。业务包不能反向依赖 app。
- `internal/accounts/login_limiter.go`：管理登录和首次设置的来源、账号、并发与容量限制；零值可用。control 包只把拒绝结果转换为 HTTP 429 和 `Retry-After`。
- `internal/server/server.go`：HTTP 服务依赖、监听及生命周期；`routing.go`、`middleware.go` 管理路由分发、鉴权与请求记录，`snapshots.go`、`registry.go`、`learned_resources.go` 分别处理快照、内部注册与资源归属接口。保留 SSE Flush、请求大小限制和内部服务凭据规则。
- server 包测试按公共夹具、Console/API 路由、快照、资源、内部注册及运行时控制接口分文件，仍通过公开 HTTP 行为验证路由和鉴权。
- `internal/catalog/catalog_service.go`：目录服务配置与初始化；`catalog_document.go` 管理持久化文档及旧数据兼容，`catalog_readers.go` 提供读模型，`catalog_operations.go` 负责注册、同步和删除。
- `internal/catalog/source_discovery.go` 复用仓库扫描器发现本地 MCP；`source_watch.go` 单独管理文件变更签名、节流和失败重试。`source_watch_test.go` 只测试监听行为，公开 API 的编译契约集中在 `api_contract_test.go`。
- catalog 包的 `scan.go`、`scan_walk.go`、`scan_entry.go`、`scan_endpoints.go`：扫描入口、目录遍历、清单投影与端点解析；保留清单优先级、构建上下文及 SourceRevision 规则。
- catalog 扫描测试按清单、来源发现、仓库同步、SSH 凭据和来源监听分文件；共用扫描夹具在 `scan_fixture_test.go`，与生产包保持同一测试包。
- catalog 包的 `git_catalog.go` 负责提交解析和检出同步，`git_credentials.go` 负责 HTTPS/SSH 认证，`git_known_hosts.go` 负责主机密钥验证与记录；凭据直接交给 go-git，不再保留空的临时文件清理钩子。
- `internal/mcpclient/client.go` 保存连接生命周期与能力状态；`operations.go` 提供工具、资源和提示词调用，`request_decode.go` 解码原始结果，`sdk_transport.go` 负责 SDK 传输。
- MCP 客户端测试按共用 JSON-RPC 夹具、列表与分页、错误响应和并发请求分别放在 `client_*_test.go`；扩展结果与 Session 传输分别归 `operations_extensions_test.go`、`sdk_transport_session_test.go`。
- `internal/mcpchecks`：`conformance.go` 使用官方 SDK 会话执行只读检查并协调报告，`declarations.go` 检查工具和 Tasks 声明，`apps.go` 检查 MCP App 资源，`report.go` 隔离缓存报告与调用方可变数据。
- `internal/bootstrap/config.go`：配置类型；`config_load.go` 负责 env 文件加载、默认值和组装，`config_environment.go` 适配环境变量解析库，`config_policy.go` 保留端口/路径、Token、别名和其他业务策略。
- `internal/build/manager.go`、`ports.go`：构建管理器配置、初始化及目录查询/构建执行端口。
- build 包的 `jobs.go`、`queue.go`：任务读写、重试/排队取消，以及"哪个排队任务值得执行"的判定与阶段持久化；后台构建仍独立于触发请求上下文。
- build 包的 `execution.go`、`recovery.go`、`logs.go`：仓库同步与构建参数组装、持久化文档与中断恢复、日志读取及写入错误记录。并发回归验证槽位上限、排队取消和请求结束后继续执行，未改变执行器或凭据规则。
- build 测试跟随源码职责：`jobs*_test.go` 覆盖任务触发、查询与重试，`execution*_test.go` 覆盖实际构建与镜像标签，`logs_test.go` 和 `recovery_test.go` 覆盖日志与恢复，共享夹具放在 `manager_fixture_test.go`。pipeline 同样按 jobs、execution、child_cleanup、recovery 和 work 归类。
- database 文档存储测试按文件、集合、PostgreSQL 与共用夹具放在 `state_store_*_test.go`；连接初始化由 `database_test.go` 和 `database_postgres_integration_test.go` 覆盖。
- `internal/platform/job_queue.go`：`JobQueue` 统一持有排队 id、活跃 drain 计数与并发上限（一把锁），并提供"取槽 → 逐条弹出 → 在空队列判定同一把锁下释放槽位"的 drain 循环；构建管理器与流水线管理器各自只提供"这条 id 该不该跑"的 handler，两者不再各有一份记账实现。
- `internal/control/control_api_repositories.go`：仓库与仓库 SSH 密钥 HTTP 接口。
- `control_api_auth_middleware.go` 负责管理会话鉴权、角色与服务范围；`control_api_auth.go` 负责登录、首次设置、登出和 Cookie；`control_api_accounts.go` 负责账号 CRUD。认证策略与 HTTP 响应的边界由账号域限流器和控制 API 适配函数连接。
- `control_api.go` 注册每条路由时同时声明公开、登录、管理员、仓库写入或服务范围访问级别；认证中间件读取同一 ServeMux 的匹配模式，不再另写一套管理员路径前缀表。
- `control_api_http.go` 负责 JSON 响应、方法校验和恢复处理；`control_api_request.go` 负责请求体限制、JSON 解码、查询参数和请求标识。Console 接口的 400/413 行为仍与内部控制接口分开。
- `internal/control/control_api_builds.go`：构建与构建日志 HTTP 接口。
- `internal/control/control_api_deployments.go`：部署操作与部署日志 HTTP 接口。
- `internal/control/control_api_pipeline.go`：流水线 HTTP 接口。
- `control_api_publications.go` 处理工具发布集的草稿、校验与发布；`control_api_playground.go` 处理工具调用、资源读取和 Prompt 获取，避免将调试代理接口混入发布集写入逻辑。
- `internal/pipeline/manager.go`：构建/部署流水线配置、初始化及依赖端口；`jobs.go`、`recovery.go`、`queue.go` 管理任务、恢复和排队判定，后台队列与构建管理器共用 `internal/platform` 的 `JobQueue`。
- `internal/pipeline/execution.go`：构建等待、部署执行及成功/失败收尾；保留已记录镜像标签的重试恢复点和收尾失败记录。
- `internal/control/control_plane.go`：控制平面配置、组件访问器和发布版本读模型。
- `control_plane_lifecycle.go`、`control_plane_servers.go`：启动恢复与关闭，以及服务读写、重载；恢复顺序和锁语义保持一致。
- `control_plane_publication.go`：路由发布、副本刷新和协调入口；保留来源优先级、凭据覆盖与发布确认语义。
- `control_plane_catalog.go`：多来源服务目录协调、期望/观察状态及能力摘要；本地来源在一次协调中只读取一次配置快照。
- `internal/servicecatalog`：`document.go` 处理持久化文档及旧 `entries` 字段，`catalog.go` 提供目录读写与协调入口，`projection.go` 计算候选来源合并、状态优先级和条目复制；来源管理器仍是权威数据源。
- `internal/localsources/host.go` 定义本地来源宿主、依赖和生命周期；`reconcile.go` 负责发现、环境覆盖及监督器协调，`watch.go` 启动来源监听与失败重试，`snapshot.go` 提供与内部状态隔离的读快照；`publication.go` 统一渐进就绪与最终同步的发布步骤，只对配置变化的本地服务重连。新发现的服务在准备进程前进入目录，显示为“启动中”。`control` 通过 `localsources.Host` 接入本地托管，托管包不依赖控制包。
- `internal/envoverrides` 统一校验部署及本地托管的环境覆盖，并在启动前解析密钥引用；控制 API 和本地来源包直接使用它，无需为环境覆盖依赖部署运行时。
- `internal/gatewaycontrol/routes.go` 将部署投影为 Gateway 路由并组装发布文档；`publisher.go` 管理快照、修订号和订阅通知，按路由内容而非协调次数生成修订号；`pg_store.go` 提供 PostgreSQL 持久化。`control` 汇总各来源并调用发布器，Gateway 控制包不反向依赖控制平面。路由投影测试与发布器测试同包维护。
- `internal/gatewaynodes`：`discovery.go` 从 Kubernetes 查找 Gateway 副本，`nodes.go` 解析节点配置并选择可供集群调用的地址，`probe.go` 并发检查健康状态；对应测试按发现、地址和探测行为分文件。
- `internal/serviceorigin/origin.go` 统一判断服务 ID 由部署、平台配置或本地来源持有，以及部署是否仍在运行；HTTP 来源和日志接口只消费判定结果。部署端点注册与过期端点清理仍在 `control/deployment_registry.go`，来源判定测试随实现独立维护。
- `internal/sshkeys/ssh_key_store.go`：SSH 密钥存储配置、路径及仓库 ID 校验；`ssh_key_platform.go`、`ssh_key_repositories.go` 管理平台密钥与仓库部署密钥。
- `internal/sshkeys/ssh_key_persistence.go`、`ssh_key_files.go`：数据库权威存储与文件镜像、OpenSSH 格式生成/旧格式迁移及文件权限处理。
- `internal/control/control_api_servers.go`：服务列表、注册/更新/删除及 Console 视图。
- `control_api_settings.go`、`control_api_access.go`：管理身份、平台设置、访问授权和审计查询。
- `control_api_inventory.go`：外部服务及服务目录查询、平台当前用户工具的独立模拟用户代理；该代理仍使用 Playground 凭据，不使用管理身份。
- `control_api_server_auth.go`、`control_api_server_checks.go`：下游服务凭据管理，以及重载、检查和协议一致性诊断。
- `control_api_server_runtime.go`：服务来源、容器日志和本地运行时配置。这批仅在原 control 包内搬移声明，路由、方法校验、能力限制和错误响应保持一致。
- `control_api_plane.go` 保留 HTTP 所需的配置投影与发布适配；`control_api_plane_resources.go`、`control_api_plane_capabilities.go`、`control_api_plane_audit.go`、`control_api_plane_gateway.go` 分别处理资源校验、能力门禁、管理身份审计和 Gateway 配置。
- `control_plane_deployment_sync.go`、`control_plane_pipeline.go` 负责部署服务注册、流水线完成后的路由发布和系统审计；后台流水线直接调用 `ControlPlane.HandlePipelineSettled`，不依赖 HTTP API。相关测试位于 `control_plane_pipeline_test.go`。
- control API 测试夹具按职责组织：`control_api_gateway_fixture_test.go` 提供离线 Gateway，`control_api_backend_fixture_test.go` 提供构建与目录替身，`control_api_data_fixture_test.go` 提供种子数据，`control_api_fixture_test.go` 组装完整 API，`control_api_assertions_test.go` 保存请求和断言辅助函数。API 行为测试按账号、路由、响应契约、部署和设置分文件组织。
- `internal/gatewayregistry/registry.go` 负责 Registry 状态和通知；`state.go`、`diagnostics.go`、`lifecycle.go` 分别管理快照类型、协议诊断与连接生命周期，`clients.go`、`revision.go`、`reconnect.go` 分别处理用户客户端、版本确认和重连。控制包的 `gateway_registry.go` 只保留类型别名和构造入口。
- `internal/runtimecontrol` 独立承载 Runtime Agent 的 HTTP 控制协议；`server.go` 负责鉴权和分发，`operations.go`、`protocol.go`、`stream.go` 分别处理操作、协议校验和流式结果。`server` 通过 `http.Handler` 挂载该协议，`app` 提供驱动和构建适配器，控制平面无需依赖该协议实现。
- `internal/toolpublication/store.go` 负责发布记录存储；`operations.go`、`resolution.go`、`validation.go`、`cloning.go` 分别处理修改、绑定和 MCP App 元数据解析、校验及复制。
- `internal/runtime/deployment_manager.go`：部署管理器配置、状态读模型、端点解析和操作锁。
- 部署测试使用对应的 `deployment_operations`、`deployment_reconcile`、`deployment_removal`、`deployment_replay`、`deployment_logs` 和 `deployment_spec` 前缀。Docker 与 Kubernetes 的卷、资源、观察及伸缩测试跟随各自驱动源码，公共替身放在 `deployment_fixture_test.go`、`docker_fixture_test.go` 和 `k8s_fixture_test.go`；测试仍在 runtime 包内，不额外暴露生产接口。
- `deployment_operations.go` 处理首次部署与驱动结果持久化，`deployment_replay.go` 处理回滚、重试和已记录镜像的再次部署，`deployment_removal.go` 处理停止与删除；驱动失败和持久化错误保持原有处理语义。
- `deployment_recovery.go`、`deployment_reconcile.go`：启动恢复、状态协调和副本刷新；恢复并发上限、刷新节流与拓扑比较规则保持一致。
- `deployment_spec.go`、`deployment_logs.go`：资源/环境覆盖、密钥解析、配置摘要及部署日志。
- `internal/runtime/k8s_driver.go`：Kubernetes driver 配置、client-go 客户端构造和部署/移除协调。
- `k8s_objects.go`、`k8s_apply.go`：Deployment/Service/PVC 对象构造和创建/更新；更新保留现有资源版本及 Service 地址分配。
- `k8s_observation.go`、`k8s_logs.go`：状态/副本观察、rollout 等待、拓扑读取失败记录和 Pod 日志读取。
- `k8s_autoscaling.go`、`k8s_resources.go`：HPA 策略与平台默认值，以及 CPU/内存/存储量转换。继续使用 typed client-go，在原包内拆分，未增加运行时依赖。
- `internal/localmcp`：本地 MCP 托管的进程监督器与逐服务环境配置；`supervisor.go` 定义监督器、启动选项和服务规格，`config.go` 持久化环境覆盖。
- `internal/localmcp/lifecycle.go`、`reconcile.go`：进程启动/停止、健康等待和期望服务集合协调；保留关闭与启动交错时的清理行为。
- `internal/localmcp/launch.go`、`environment.go`：启动命令、Python/Node 依赖准备，以及环境变量合并；运行时端口仍拥有最高优先级。
- `internal/localmcp/state.go`、`logs.go`、`process_tree.go`：进程状态、日志保留和进程组清理。日志回归覆盖 CRLF 跨写入、末尾未完成行、容量限制、返回数据隔离和超长未换行输出；环形缓冲区的性能基准见 [测量记录](benchmarks/audit-2026-10-10.md#local-process-log-ring-buffer)。
- `internal/runtime/docker_driver.go`、`docker_deploy.go`、`docker_observation.go`、`docker_support.go`：Docker 配置、部署、状态/日志观察及命令和健康检查；保留端口映射、资源覆盖及失败语义。
- `internal/buildkitexec/executor.go`、`builder.go`、`results.go`、`logs.go`：构建执行、BuildKit 状态、推送结果/失败分类及命令日志。

HTTP API 暂时仍在 control 包中，这一步只按功能整理文件，不宣称已完成 HTTP 与控制面协调的跨包隔离。

## Gateway

- `internal/control` 的客户端测试按假 Manager 夹具、SSE 流与重连、快照校验/回退、LKG 持久化和配置辅助函数分文件；测试仍使用原包私有接口。
- `internal/store/learned_resource.go` 保留本地资源归属缓存及公共端口；`learned_resource_layered.go`、`learned_resource_postgres.go`、`learned_resource_remote.go` 分别实现本地/远端组合、PostgreSQL 与 Manager HTTP 存储。保留本地写入优先、远端失败降级、TTL 和容量规则。
- `internal/node/node.go`：Node 状态和依赖组装；`lifecycle.go` 管理单次启动、HTTP 排空、超时取消和共享依赖关闭，`generation.go` 按请求引用保留路由代际。`cmd/gateway` 在初始化前注册信号，启动失败也会执行清理。
- `dependencies.go`、`identity.go`：基础设施依赖与身份认证器构造。
- `http.go`：路由注册和 MCP 请求编排；`http_download.go` 解析签名下载来源，`http_mcp_auth.go` 处理身份、限流与审计，`http_mcp_target.go` 解析服务、主机路由和发布集目标。准入成功后才解析目标并转发。
- `snapshot.go`：应用身份/权限快照，调用拓扑协调，记录孤立任务宽限期。
- `route_reconciler.go`：独立的拓扑协调组件，仅通过消费方接口更新路由和清理离线副本任务；不依赖 Node、HTTP 或进程生命周期。
- `admission.go`：并发准入、副本选择、任务负载缓存。
- `diagnostics.go`：健康检查、控制状态和指标端点。
- `internal/httpclient`：控制订阅、远端资源存储和下载共用的 HTTP 重定向边界；仅允许保持 scheme、host 和 port 的跳转，复用标准连接池。
- `internal/routing/download.go`：签名下载校验和标准库反向代理；`download_links.go` 管理链接签名与 JSON 按需复制，保留原始路径编码。普通工具结果不再为检查下载链接而复制整棵数据树。
- `task_handler.go` 处理任务请求；`task_status.go` 管理状态记录、旧版取消结果与孤立任务收尾，`task_rpc.go` 负责审计与 JSON-RPC 响应，`orphan_sweep.go` 运行后台清理。
- `internal/registry/registry.go`：注册表状态和拓扑更新；`types.go` 放公开描述类型，`connections.go` 处理副本连接选择与负载。
- Registry 的 `capabilities.go` 负责握手诊断和能力发现；`request.go` 负责原始请求入口，`request_framing.go`、`request_headers.go`、`request_ids.go` 分别处理协议帧与头、下游凭据及 JSON-RPC ID，`sdk_transport.go` 对接官方 SDK 传输。
- `internal/gateway/handler.go`：Handler 组装与业务方法分发；`sdk_server.go` 负责官方 SDK 入站传输适配。
- `tools.go`、`resources.go`、`prompts.go`：工具、资源和提示词业务；资源归属及动态资源学习仍在资源模块中。
- `authorization.go`：发现/调用授权与工具归属；`tasks.go`：任务能力判断、签发与记录；`downloads.go`：下载链接改写。
- `responses.go`、`audit.go`：业务 JSON-RPC 响应和审计记录。模块拆分在原包内完成，未改变公开接口或跨包依赖。
- `task_listen.go` 保留订阅生命周期与轮询循环；`task_listen_protocol.go` 处理参数校验、SSE 帧和状态指纹，`task_listen_snapshot.go` 负责任务状态查询及订阅审计。

测试按路径、诊断、身份、HTTP 路由、快照/任务、下载和准入拆分；共享测试夹具位于 `node_fixture_test.go`，`node_test.go` 覆盖构造与启动依赖检查。

## 演进规则

- 优先按职责与依赖边界拆分，不以行数作为唯一依据，不给每个函数建立文件。
- Go 单元测试与源码放在同一个包目录，使用 `foo_test.go` 或 `foo_<场景>_test.go` 对应 `foo.go`。不要求严格一一对应，也不为满足命名添加空源码文件；跨文件场景可以明确使用 `_integration_test.go` 或 `_contract_test.go`，共用替身与辅助函数使用 `_fixture_test.go`、`_helpers_test.go` 或 `test_helpers_test.go`。纯测试包不受源码前缀限制。
- `manager-go/internal/architecture/source_layout_test.go` 在既有 Go 校验流程中检查上述文件归属；拆分或重命名源码时同步调整测试，避免继续沿用旧模块名称。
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

Registry 的测试与当前源码职责对齐：注册操作在 `registry*_test.go`，连接选择在 `connections_test.go`，Session 生命周期在 `sessions_test.go`，传输、请求头与 ID 分别使用对应源码前缀；共享假服务集中在 `registry_fixture_test.go`。Node 的公共夹具同样放在 `node_fixture_test.go`，构造、生命周期、快照、维护和任务处理测试分别归属相应源码。

`auth`/`oauthex` 面向 MCP OAuth Bearer 验证与受保护资源元数据，不负责管理账号登录。
Gateway 现有身份模式还包含 trusted-gateway、内网身份、GoodCrew 元数据和部门映射，不能直接套用 RequireBearerToken 替换全部鉴权；
后续接入时应在 OAuth 端口适配现有身份验证器，明确资源地址、授权服务器与 scope 后再发布受保护资源元数据。

回归覆盖 JSON/SSE、并发请求、分页、HTTP/RPC 错误、Session 复用及 DELETE 释放、
原始扩展请求/结果、握手上下文分离和取消/超时/关闭。SDK 升级时需重跑这些兼容测试。

选择替代方案时记录：重复代码减少量、兼容性差异、维护状态与许可证、依赖规模、性能、错误/取消语义，以及可回退路径。MCP 范围控制、平台账号授权、任务副本亲和与部署期望状态属于平台业务，不能交由通用库自行决定。

固定版本的协议对照、修复记录和未完成项见 [MCP 官方 SDK 审查快照](changes/mcp-sdk-review-2026-10-10.md)。
