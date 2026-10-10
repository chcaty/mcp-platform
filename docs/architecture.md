# 架构：Console / Manager / Gateway 边界

默认 Docker 部署在 `manager-go` 镜像/容器内配套运行 Console 与 Manager，同时隔离公开入口和内部控制面
（buildkitd 是可选的构建基础设施，不是平台角色）：

| 角色 | 源码 | 镜像 | 副本 | 职责 |
|---|---|---|---|---|
| **Console + Manager** | `apps/console`（前端）+ `apps/manager-go`（服务） | `Dockerfile.manager-go` | 1（强制） | 同一镜像、同一容器；Console 构建产物内嵌进 Manager 二进制，由 Manager 在同一端口提供 |
| **Gateway** | `apps/gateway-go` | `Dockerfile.gateway-go` | N（无状态） | 唯一的 MCP 数据面入口 |

```text
                       管理流量                              MCP 流量
  浏览器 ──► Manager :8080（静态 UI + /api，同进程同端口）   MCP Host / Agent ──► Gateway :8090
                    ▲                                   准入凭据 │                  ├─ /mcp
                    │                                          │                  ├─ /mcp/:serverId
                    │                                          │                  ├─ /mcp/publish/:publicationId
                    │                                          │                  ├─ /health/live|ready
                    │                                          │                  └─ /mcp/:serverId/_download（签名链接）
                    │  GET /internal/snapshot（Gateway 轮询）
                    │  POST|GET /internal/learned-resources
                    │  PUT|DELETE /internal/registry/servers/:id（服务注册）
                    ▼
              执行面（进程内）
        Git clone → BuildKit → Registry → Docker / Kubernetes
                          │
                          ▼
                   被纳管的 MCP 实例（HTTP Streamable）
```

## Manager（控制面 + 执行面）

- **启动组装**：`src/bootstrap/*` 统一解析启动配置并初始化状态后端；`main.ts` 只保留角色组装、恢复与生命周期。
- **控制面**：`src/control/*`
  - `control-plane.ts` 组装 Catalog、构建、部署、流水线（build→deploy 一键）与 SSH 部署密钥；
  - `control-api.ts` 实现 OpenAPI（`contracts/openapi/manager/v1/openapi.yaml`）描述的管理 API；根文件是唯一入口，
    `paths/` 与 `schemas/` 按业务域拆分，Console 只从该契约生成管理面类型；
  - `gateway-control-server.ts` 持有路由快照（revision + checksum），供 Gateway 轮询；
  - `learned-resource-store.ts` 提供动态资源归属的镜像端点。
- **工具发布集**：Manager 保存草稿和不可变的生效修订版；发布时只依据经 Gateway 观测到的能力解析
  来源工具，随后把公开描述、来源映射及描述哈希写入 Gateway 控制快照。Manager 不代理工具调用。
- **执行面**：`apps/manager-go/internal/runtime/*`，全部在 Manager 进程内运行（镜像里没有任何 CLI）
  - `docker_driver.go`：经挂载的 Docker socket、用 moby client 部署 MCP 容器；
  - `k8s_driver.go`：用 client-go（RBAC + projected ServiceAccount token）创建
    Deployment/Service/PVC；
  - `local_process_*.go`：开发模式下直接托管本地源码进程；
  - `build_executor.go`：用 buildkit/client 直连 `BUILDKIT_ADDRESS` 的 BuildKit 网关协议构建并
    推送镜像——没有 buildx builder 对象，`IMAGE_BUILDER` 只是 Settings 页展示的标签。
- **管理 UI**：`src/static-assets.ts` 从 `CONSOLE_DIST_DIR`（镜像内 `/app/web`）提供 Console 构建产物，
  与 `/api`、`/internal`、`/health` 同源。
- **内部端点**（不在 OpenAPI 中，由服务间凭据保护）：
  - `GET /internal/snapshot?since=<revision>`：路由快照，`304` 表示无更新；
  - `POST|GET /internal/learned-resources`：动态资源归属镜像；
  - `PUT|DELETE /internal/registry/servers/:id`：服务注册（由 `INTERNAL_SERVICE_TOKEN` 保护）。

Manager 与 Gateway 的控制面使用独立版本契约
`contracts/jsonschema/gateway-snapshot/v1/gateway-snapshot.schema.json`。HTTP 快照必须携带
`apiVersion: mcp-platform.io/gateway-control/v1` 与 `kind: GatewaySnapshot`；网络客户端拒绝未知版本，
只有旧 LKG/数据库记录在迁移读取时允许缺少版本字段。

## Gateway（MCP 数据面）

- 每个请求按快照构造 MCP server（`createMcpHandler`），**不保留会话**，因此副本可任意扩缩容。
- `/mcp/publish/:publicationId` 按快照中的发布修订版公开工具；调用时把公开名称映射回来源服务和
  工具，并校验来源描述哈希。发布入口以 `publication:<id>` 独立授权，不继承来源服务的调用授权。
- 快照来自 `GET /internal/snapshot` 的轮询；没有有效快照时 `/health/ready` 返回 503，进程仍存活。
- 下游连接节点本地持有，断开后按 `GATEWAY_RECONNECT_INTERVAL_MS` 重连。
- `learned-resources.ts`：动态 `resource_link` 归属，按
  **副本内存缓存 → PostgreSQL（推荐，可共用平台库）→ Manager 镜像端点** 逐层解析；
  共享存储永远不是 readiness 依赖。
- `download-proxy.ts`：把容器内部 `resource_link` 转换为短期签名下载链接，同时接受当前与上一个
  签名密钥，避免轮换/滚动更新期间出现 403。
- `task-routing.ts`：为 2026-07-28 Tasks 生成 HMAC 签名的外部 task ID，绑定调用用户、来源 MCP 与
  授权范围；`tasks/get/update/cancel` 可落到任意 Gateway 副本，并在回源前重新执行 ACL。
- `registry.ts`：**每个已发布 MCP 副本一条独立会话**（Pod IP 直连），`podId → session` 的映射就是
  Pod 级任务路由的依据。快照里 `pods` 优先于 `url`；只发布 `url`（旧快照、单副本）时退回一条默认连接。
  `draining` 副本不再接新任务，但连接与已有任务保留到它真正退出。**同步 `tools/call` 按最空闲副本
  分摊**（`GATEWAY_SPREAD_STATELESS_CALLS`，默认开启）：任务型调用按亲和不分摊，`resources/read`、
  `prompts/get` 仍走默认连接。
- `task-store.ts` / `postgres-task-store.ts`：平台托管的 Tasks V2 任务状态（`GATEWAY_TASK_STORE_ENABLED`，
  默认关闭）。记录 `task_id → {pod_id, status, owner_hash, expires_at}`：任务创建时绑定具体副本，
  后续 `tasks/get` 据此回到同一个副本；任务终结后缓存结果，迟到的查询不再回源。关闭时完全没有这条路径。
- `metrics.ts`：Prometheus `/metrics`（`GATEWAY_METRICS_ENABLED`，默认关闭），输出
  `mcp_active_tasks{server_id}` 供 MCP 的 HPA 使用，以及副本数/连接状态。
- 限流、Host 路由都是**节点本地**语义（多副本时额度近似按副本数放大）。

## 被纳管 MCP 的横向扩展

MCP 作者只需要实现 Tasks V2 的 3 个方法，副本数、Pod 发现、任务路由、优雅排空与自动伸缩全部
由平台托管。细节、配置与故障排查见 [MCP 横向扩展](mcp-horizontal-scaling.md)。

- `mcp.yaml` 的 `runtime.replicas` 决定 MCP 副本数（默认 1，与历史行为一致）；
  未声明时的平台级默认值是 `MCP_DEFAULT_REPLICAS`。
- Manager 定期读取 MCP 的 Pod 列表（Kubernetes 驱动，`MCP_POD_REFRESH_INTERVAL_MS`），把每个
  Ready 副本的 **Pod IP** 写进路由快照的 `pods`；Service URL 仍然发布，用于健康检查、
  port-forward、Console 展示与签名下载，但数据面不再经过它。
- Gateway 为每个副本建立独立会话；创建任务时挑选活跃任务最少的 `ready` 副本并记录 `pod_id`，
  后续 `tasks/get/update/cancel` 回到同一个副本。不创建任务的同步 `tools/call` 没有副本归属，
  因此按同样的「最空闲」规则**分摊**（`GATEWAY_SPREAD_STATELESS_CALLS=false` 可关闭），
  所以 MCP 必须无状态，不能依赖同一会话内跨调用保存的状态。
- 缩容时 Manager 先把 Terminating 的 Pod 标为 `draining`（不再接新任务，继续完成已有任务）；
  Pod 真正从快照消失后，Gateway 把它剩下的任务标记为 `failed`；一个 server 持续从快照消失
  `GATEWAY_TASK_ORPHAN_GRACE_MS`（默认 60s）之后，它无副本可归属的残留任务也会被收尾。
- `runtime.autoscaling`（或平台级 `MCP_AUTOSCALING_*`）让 Manager 为 MCP 生成
  `autoscaling/v2` HPA，按 Gateway 的 `mcp_active_tasks` 外部指标扩缩容。
  Docker/Compose 驱动是单副本，不支持 HPA。

## 认证平面

| 平面 | 变量 | 作用 |
|---|---|---|
| 平台管理身份（Manager） | Manager 自有账号与 Session Cookie | 认证 Console/Manager 管理操作；`admin` 管理全部 MCP，`project` 只管理账号 `mcpIds` 中的 MCP |
| MCP 调用身份（Gateway） | `AUTH_MODE=keycloak\|trusted-gateway\|none` | 校验或解析 MCP 调用 JWT，并映射用户/组/角色；`none` 为纯内网模式 |
| 服务间认证 | `GATEWAY_CONTROL_TOKEN` | 保护 `/internal/snapshot`、`/internal/learned-resources`，并供 Manager 只读探测 Gateway MCP 能力；始终启用、失败关闭、常量时间比较 |
| 服务间认证 | `INTERNAL_SERVICE_TOKEN` | 保护服务注册端点 `/internal/registry/servers/:id`，与 `GATEWAY_CONTROL_TOKEN` 相互独立 |

Console 和 Manager 管理 API 使用 Manager 自有账号认证，不复用 Keycloak。管理员可管理全部平台资源；
项目账号只能看到和操作其 `mcpIds` 中分配的 MCP。Console 单独保存的 Playground 模拟 JWT 只随工具、
资源、Prompt、MCP App 和 `platform_get_current_user` 调试请求发送，不影响服务、仓库、设置或部署权限。
管理身份、MCP 调用身份和服务间认证彼此独立：`AUTH_MODE=none` 只关闭 MCP 调用身份认证，不会绕过
Manager 管理授权，也不会让 `/internal/*` 变成匿名可读。
JWT 解析、验签、调用授权、用户审计和下游用户上下文注入全部由 Gateway 完成。Manager 的 Playground
REST 路由只是 Console 到 Gateway MCP 协议的适配层，只通过专用模拟用户请求头透传凭据和请求 ID，
不读取 JWT claims，也不会把 Manager Session Cookie 当作 MCP 调用凭据。

Gateway 接受两种等价的用户凭据来源：HTTP `Authorization: Bearer <token>`，以及 GoodCrew
在 MCP 请求 `params._meta.token` 中携带的 token。GoodCrew token 就是 Keycloak access token，Gateway
使用相同的 Keycloak 验签与 claim mapping 解析用户、组、角色和租户。两处同时存在时必须完全一致；
验签后的标准用户对象通过 `params._meta["com.mcp-platform/user-context"]` 注入下游请求，下游无需再次
解析 JWT。原始 `_meta.token` 仍按 GoodCrew 协议透传给 MCP Tool，用于本次请求内调用业务 API，
但不会写入日志或持久化；平台 ACL 只信任验签后的用户对象。

当配置 Gateway FastDB 部门映射时，Gateway 使用 JWT 的 `wecom_department_ids` 查询
`public.department`，从同一条匹配记录得到 `dept_id` 和 `dept_name`，并分别作为 `departmentId`、
`departmentName` 写入标准用户对象。ID 用于业务关联和权限判断，名称仅用于展示；映射失败时两个字段
同时省略。

Gateway 还在聚合入口和每个 `/mcp/:serverId` 入口提供保留 Tool `platform_get_current_user`。普通 MCP
客户端和 MCP App 均可调用它取得同一份标准用户对象；返回值不包含原始 token 或 JWT 原始 claims。
`platform_*` 属于平台保留命名空间，同名下游 Tool 不会被 Gateway 暴露。

下游 MCP Server 与 MCP App 的具体读取方式、字段定义和安全边界见
[MCP 下游用户身份接入指南](mcp-user-identity-guide.md)。

## 状态

| 数据 | 位置 | 备份/迁移 |
|---|---|---|
| 平台配置、ACL、Catalog、工具发布集、构建/部署/流水线记录 | `DATA_BACKEND=json`（`MCP_DATA_DIR`）或 PostgreSQL | 见 [状态与密钥边界](database-and-secrets-design.md) |
| 控制快照（路由、授权、claim 映射） | Manager 私有：PostgreSQL 的 `mcp_platform.gateway_snapshot`，json 后端为 `GATEWAY_SNAPSHOT_PATH` 文件 | 切换后端时自动导入，保证 publish revision 不回退 |
| 审计日志 | PostgreSQL `mcp_platform.audit_event`（按天分区，保留 `AUDIT_RETENTION_DAYS` 天），json 后端为审计 JSONL | 随平台库备份 |
| 动态资源归属 | 平台库 `mcp_platform.learned_resource`（推荐）或经 Manager 镜像 | TTL 15 分钟，可丢失 |
| MCP Tasks V2 任务状态 | 平台库 `mcp_platform.task_record`（`GATEWAY_TASK_STORE_ENABLED=true` 时） | TTL 1 小时（`GATEWAY_TASK_TTL_MS`），可丢失 |
| Gateway LKG、下游连接、限流计数 | 各副本私有 | 不备份 |
| 管理 UI | 内嵌在 Manager 镜像中 | 随镜像 |

### Manager 重启后的构建/流水线状态

构建与「构建+部署」流水线只有**记录**是持久的；调度队列和执行进程都在 Manager 进程内（BuildKit
客户端会话也在这个进程里）。因此启动时 `PrepareRecovery()`（builds / pipelines / deployments）与
`RestoreDesiredState()` 会在 HTTP 开始服务前对账，保证任何非终态记录都有一个活着的执行者：

- `queued`：从未开始，重新入队继续执行；
- `cloning`/`building`/`pushing`（构建）、`building`/`deploying`（流水线）：随上次进程一起失去执行者，
  收口为 `failed` 并记录中断原因，**不会**永远停在“进行中”。构建可一键重试（持久 BuildKit 缓存使
  重跑只重新导出/推送）；流水线重试在已记录 tag 时直接从部署阶段继续，不重新构建。
- 终态（`done`/`failed`/`canceled`）不被触碰，`PrepareRecovery()` 可重复调用。

中断的那次构建结果**无法**被接管：BuildKit 的状态只能通过活着的客户端会话访问，exit code 与
digest 也随着那个客户端消亡。需要“连中断的构建都不用重跑”时，得把构建做成 Manager 之外的持久工作
负载（compose 一次性容器 / K8s Job），并让结果落共享存储。

## 部署形态

- **Docker Compose**：`deploy/docker/compose.yaml`（manager-go + gateway-go + buildkitd + 可选内置 registry）。
- **Kubernetes**：`deploy/helm/mcp-platform`，两个平台工作负载（外加可选的 buildkitd
  构建基础设施）；Manager 单副本 `Recreate`，Gateway 多副本滚动更新（`maxUnavailable: 0`、
  拓扑打散、PDB、可选 HPA）。
- Console 不再有独立工作负载；只为它保留独立源码工程与构建阶段。

## 代码边界（由测试强制）

`apps/manager-go/internal/architecture/architecture_test.go`（Go 测试，
`go test ./internal/architecture/...`，随 `npm run go:check` 一起跑）从包目录向上找到仓库根，读取
仓库文件并**只断言源码**——不渲染 Helm、不调用 Docker，因此本地与 CI 都不需要额外工具。它固定：

- **镜像构建上下文**：`.dockerignore` 必须排除 `examples`、`docs`、`contracts`、`scripts` 与 `tests`。
  `tests/` 目录当前不在工作区，但 `.gitignore:45` 与
  `deploy/helm/mcp-platform/.helmignore:6` 仍为它保留位置，所以这行不能被“顺手清理”。
  `deploy/docker/Dockerfile*` 与 `apps/*/Dockerfile` 不得出现整上下文 `COPY . `，否则上面这份
  忽略清单就是唯一防线；
- **部署形态**：`deploy/helm/mcp-platform/values.yaml` 的 `manager.replicas` 必须为 1，
  `templates/manager-deployment.yaml` 必须 `strategy: Recreate`——Manager 独占状态卷，
  滚动更新会让新旧两个 Manager 同时写它；`templates/rbac.yaml` 恰好 2 个 ServiceAccount
  （Manager、Gateway）与 1 个 Role；
- **RBAC 覆盖代码**：解析 `apps/manager-go/internal/runtime/*.go` 中每个
  `<Accessor>(namespace).DeleteCollection(...)` 调用点（今天只有
  `PersistentVolumeClaims(...).DeleteCollection(...)`），要求 Helm Role 在对应资源上授予
  `deletecollection`。Kubernetes RBAC 把 `delete` 与 `deletecollection` 当作两个独立动词：
  只授 `delete` 时 `?purgeStorage=true` 会在集群上 403，而这发生在实例其它对象已被删除之后，
  是最难排查的时刻——这个测试就是为此写的。

这些约束原先由 `tests/architecture/*.test.ts` 强制（当时经 `vitest run tests` 接入 `npm run check`）。
commit da895eb 删掉整套 TypeScript 后，**只有上面这些随新 Go 测试恢复**。以下旧约束目前**没有**测试
强制，只靠结构、契约层设计与评审：

- Manager 不包含 MCP 数据面处理逻辑（`createMcpHandler` / `McpServer` 只应出现在 Gateway）；
- Gateway 不引用 Manager/Console 源码、不做本地进程执行；Console 不引用任何服务实现源码
  （原 `service-boundaries.test.ts` 的对应用例）；
- 路由快照契约只经 Go 契约 module（`github.com/mcp-platform/contracts`，源码在
  `packages/go-contracts`）的公开导出共享；
- Manager 的控制面不引用 Kubernetes 驱动；
- 部署模板目录内不存在 Console / Runtime Agent 工作负载（新测试只锁定了身份数量，
  没有枚举 `templates/` 下的文件名）。

Gateway 可以为**每个 MCP 副本**持有独立连接（Pod 级任务路由的前提），这不违反边界：副本地址来自
快照契约的 `pods` 字段，Gateway 仍然不引用 Manager 源码、也不知道 Pod 是怎么被发现的。任务状态同理
——Gateway 通过契约里的 `task_record` 语句读写平台库里的 `mcp_platform.task_record`
（`apps/gateway-go/internal/store/postgres_task_store.go`），建表仍然只属于 Manager。

**自动伸缩策略**同理属于契约层：`contracts.MCPAutoscalingDefaults`
（`packages/go-contracts/manager.go`）把「这个 MCP 最终按什么目标
扩缩」解析成唯一答案，Kubernetes 驱动用它生成 HPA，控制面把**同一个**目标随路由下发给 Gateway
（准入控制据此推导容量上限）。`MCP_AUTOSCALING_*` 只在组合根读一次，再同时注入
驱动的执行面与控制面，因此两者不可能对同一个数字产生分歧。新增跨角色能力时，请按同样的方式处理：
**把共享的策略放进契约 module、在组合根注入，而不是让一侧去 import 另一侧的实现**。这条共享契约的
纪律现在**不再有测试兜底**（上面列出的“无测试强制”项），扩展边界时请把对应断言补进
`apps/manager-go/internal/architecture/`。
