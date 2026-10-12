# MCP Platform 需求基线

更新日期：2026-10-11。本文记录已确认的产品范围和据此拟定的工程验收目标。功能范围来自本次需求确认；SLO、延迟和恢复数值是项目采用的初始目标，**不是行业标准规定的固定数值，也不表示当前实现已达标**。发布前须在对应生产拓扑中取得实测证据。

## 1. 目标与使用者

平台让管理员和项目维护人员接入、部署、授权并观察 MCP 服务，让 MCP Client 通过 Gateway 统一调用。Console 是管理入口，Manager 保存和协调期望状态，Gateway 承载调用流量。组件职责与运行关系见[系统架构](architecture.md)。

## 2. 已确认的功能范围

| 编号 | 需求 | 验收条件 | 当前状态 |
|---|---|---|---|
| DEP-01 | **Docker Compose 和 Kubernetes 均为生产部署方式** | 两种部署各自能从干净环境完成安装、升级、重启与备份恢复；在两种环境中运行相同的核心接入和调用用例 | 已纳入范围；完整验收证据待补 |
| ING-01 | 支持 **Git 仓库托管** | 注册、同步、构建、部署、调用、失败重试形成端到端闭环；分别在 Compose 和 Kubernetes 验证；生产支持[声明式仓库配置](mcp-directory-spec.md#仓库注册与同步) | 已有实现；跨拓扑验收待补 |
| ING-02 | 支持 **外部 Streamable HTTP MCP** | 注册、连接、授权、调用和断连恢复形成闭环；分别在 Compose 和 Kubernetes 验证 | 已有实现；跨拓扑验收待补 |
| ING-03 | 支持 **本地源码托管**，用于 MCP 开发调试 | 在本地模式中发现源码、启动进程、热重载和调试调用；该路径不作为生产托管方式 | 已有实现；开发环境验收待补 |
| TASK-01 | 支持 Tasks 扩展的任务创建、查询、更新、取消和跨 Gateway 副本路由 | 依据[Tasks 编写者指南](mcp-tasks-v2-guide.md)验证授权、状态及副本亲和 | 已有轮询路径；端到端验收待补 |
| TASK-02 | **Tasks 状态推送在交付范围内** | 声明 Tasks 扩展能力的客户端通过 `subscriptions/listen` 按 task ID 订阅，收到与 `tasks/get` 一致的 `notifications/tasks` 状态；越权订阅不得泄露任务；断线后可用 `tasks/get` 补齐状态；两种生产拓扑及多 Gateway 副本均通过验证 | Go Gateway 推送链路和跨 Gateway 测试已实现；两种生产拓扑实测待补 |

两种生产部署共享核心功能要求。Kubernetes 的 HPA、Pod 级副本发现等能力只适用于 Kubernetes；Compose 不需要模拟这些集群机制。本地源码托管属于开发工具，不纳入生产 SLO。接入操作见[MCP 接入指南](mcp-integration-guide.md)。

Tasks 推送按 2026-10-11 核对的 [MCP Tasks 扩展 2026-07-28 规范](https://tasks.extensions.modelcontextprotocol.io/specification/draft/tasks)实现；发布前仍须核对规范版本。归档中的[旧推送方案](archive/mcp-tasks-push-design.md)基于已删除的 Node Gateway，只能用作历史设计参考。

## 3. 可用性、延迟和恢复目标

Google SRE 建议用明确的 SLI、统计窗口和目标值定义 SLO，并用可观察的请求成功率和延迟衡量服务；它不规定所有产品共用的百分比或毫秒数。AWS Well-Architected 将 RTO 定义为可接受的最长恢复时间、RPO 定义为可接受的最长数据回退窗口，并要求按业务需要选定数值。以下数值是本项目的**初始工程目标**，需通过负载和恢复演练验证，再由产品与运维负责人确认是否作为正式服务承诺。[SLO 方法](https://sre.google/workbook/implementing-slos/) · [RTO/RPO 定义](https://docs.aws.amazon.com/wellarchitected/2024-06-27/framework/rel_planning_for_recovery_objective_defined_recovery.html)

| 编号 | 指标与统计口径 | Compose 目标 | Kubernetes 目标 |
|---|---|---:|---:|
| SLO-01 | Gateway 数据面可用性：从用户入口每 30 秒对健康参考 MCP 执行一次授权调用，返回预期结果的次数 / 计划探测次数；滚动 30 天，计划维护计入不可用 | ≥99.5% | ≥99.9% |
| SLO-02 | Manager 管理面可用性：从 Console 入口以测试账号读取服务目录成功的次数 / 计划探测次数；每 30 秒一次、滚动 30 天 | ≥99.5% | ≥99.5% |
| PERF-01 | Gateway 增加的调用延迟：固定健康模拟 MCP 的同一调用，“经 Gateway”与“直连下游”的 P95/P99 耗时差 | P95 ≤100 ms，P99 ≤300 ms | P95 ≤100 ms，P99 ≤300 ms |
| REC-01 | 单个 Manager/Gateway 进程或 Pod 失败、状态存储完好时，从故障发生到入口恢复服务 | ≤10 分钟 | ≤10 分钟 |
| REC-02 | 控制面状态丢失后，从启动恢复操作到管理入口和 Gateway 重新可用的 RTO | ≤4 小时 | ≤4 小时 |
| REC-03 | 控制面持久状态的 RPO：恢复后允许回退到的最旧时间点 | ≤24 小时 | ≤24 小时 |

### 测量与验收条件

- 可用性探测从用户侧入口发起，使用受平台管理且保持健康的参考 MCP；参考下游故障和第三方系统故障另行记录，不混同平台故障。监控缺数不能当作成功。管理面与数据面分别计算，不用进程 `/health/live` 代替用户可用性。
- 延迟目标仅衡量平台增量，不把业务 MCP 的执行时间归因给 Gateway。基准环境为每个 Gateway 副本至少 2 vCPU / 4 GiB、固定 20 ms 响应的模拟 MCP、每副本 50 次调用/秒、10 分钟预热后连续测量 30 分钟；记录 P95、P99、错误率、配置和原始数据。聚合入口及单服务入口分别测量。未完成基准测试前不能标记达标。
- REC-01 通过进程退出或 Pod 删除演练；REC-02/03 通过按部署方式恢复最近一次备份演练。控制面状态至少每 24 小时备份并验证可读；每季度在隔离环境做一次完整恢复。MCP 业务数据卷由其所属服务单独定义备份目标，不包含在本条控制面 RPO 内。
- Gateway 已有有效快照时，Manager 短时不可用不应中断现有路由；首次启动无有效快照时就绪探针应保持失败。下游恢复后路由应无需再次发布快照即可重建，作为恢复验收场景。
- 两种生产拓扑都必须留存安装、升级、调用、故障注入和恢复记录。目标与实测值分别报告；失败不得以“文档已写”视为通过。

## 4. 仍需补充的组织信息

功能范围已确认。正式发布前仍需指定需求负责人、SLO 负责人、参考生产环境、告警接收人和验收记录位置；这些组织信息不能从代码推断。若实测表明初始数值不合适，应记录原因与修改决策，不静默改动目标。

## 验收补充场景

以下场景来自 2026-10-11 的文档审查，发布前应在相应拓扑中取得证据：

1. **路由恢复**：当某条下游连接在新快照应用期间超时，服务恢复后 Gateway 应在不要求再次发布快照的情况下重新建立该路由；用断连、恢复及多副本场景验收。该场景也对应近期代码审查发现的风险。
2. **管理入口**：未登录与无权项目账号分别获得预期拒绝；若部署了可信反向代理与
   `MANAGER_CONSOLE_TOKEN`，还要验证缺少准入凭据时被拒。管理员可完成仓库同步、构建、
   部署及失败重试。应在实际部署拓扑下验证，不把内网视作自动授权。
3. **控制面中断**：已有有效快照时 Gateway 能按 last-known-good 继续服务；首次启动没有有效快照时就绪探针保持失败；Manager 恢复后同步新版本。
4. **状态与恢复**：按 JSON 和 PostgreSQL 两种后端分别验证备份、恢复、密钥轮换和重启后构建/流水线记录收口。
5. **用户调用**：聚合入口、单服务入口、发布集入口在授权、审计、下游身份注入及错误返回上保持一致；Tasks 跨副本亲和单独验收。

## 发布验收记录模板

每次 Compose 或 Kubernetes 发布分别填写一份，保留镜像、调用和恢复的现场证据。未测量的项目标记为“未验证”。

### 构建产物

| 检查 | 记录 |
|---|---|
| Git commit、Manager/Gateway 镜像 digest、构建时间 | 待填写 |
| Go 版本与 `go test` / `go vet` 结果 | 待填写 |
| Console 是否需要交付 | 待填写 |
| 若需要 Console：`npm run console:build` → `make -C apps/manager-go console` → 构建 Manager 镜像 | 待填写 |

干净检出的 Manager Go 镜像可直接构建，但默认只有占位页面。完整 Console 的 Node.js
依赖只属于前端构建阶段；Go 服务的构建、测试和运行不需要 Node.js。镜像部署后打开首页，
确认看到实际登录/初始化界面，而不是 `placeholder shell`。

### 安装与权限

| 场景 | 验收证据 |
|---|---|
| 新环境安装、重启、同版本重建、升级、回滚 | 命令、时间、Pod/容器状态及失败日志 |
| Manager 首次初始化管理员、登录和退出 | UI 截图或脱敏响应；未登录请求得到 401 |
| 项目账号范围 | 仅可访问被分配的 MCP；管理员可管理账号与授权 |
| Gateway 调用身份 | 用预期 JWT/匿名模式验证允许与拒绝；`AUTH_MODE` 不改变 Manager 登录 |
| 服务间凭据 | Manager/Gateway 凭据一致；错误凭据无法读取内部控制接口 |
| PostgreSQL | Manager 的 `db-check` 通过；Gateway 专用角色只有所需共享表权限 |

Manager 管理入口使用独立账号 Session。Chart 默认不注入 `MANAGER_CONSOLE_TOKEN`，
上线时仍需为管理 Ingress 配 HTTPS 和访问来源限制。Gateway 开启共享任务表并配置数据库
后，数据库不可达应导致启动失败；未配置数据库时的进程内存模式不能用于跨 Gateway 副本续查。

### 功能链路

| 场景 | 验收证据 |
|---|---|
| Git 仓库：同步、构建、推送、部署、调用、失败重试 | 仓库与构建 ID、镜像 digest、部署日志、调用结果 |
| 外部 HTTP MCP：注册、断连、恢复、授权调用 | 服务 ID、快照 revision、调用结果与审计 |
| 三种入口：`/mcp`、`/mcp/:serverId`、`/mcp/publish/:publicationId` | 允许/拒绝、参数、结果和错误语义 |
| Manager 中断与恢复 | 已有有效快照时 Gateway 继续服务；新副本无快照时 `/health/ready` 返回 503；恢复后应用新 revision |
| Tasks：创建、查询、取消、`subscriptions/listen`、跨 Gateway 副本续查 | task ID 脱敏记录、通知与 `tasks/get` 一致性、越权拒绝 |
| MCP Pod 多副本与缩容 | 任务回到创建它的 Pod；缩容排空与失联任务结果 |
| HPA（Kubernetes） | `mcp_active_tasks` 经 Adapter 取 `max` 聚合，HPA 能读取外部指标并扩缩 |

用 `GATEWAY_APPLY_TIMEOUT_MS` 覆盖的发布场景，应同时记录 Manager 发布的 revision 与
Gateway `/internal/control-status` 的 `appliedRevision`。Tasks 与 HPA 的测试必须在共享
PostgreSQL 任务表已启用、至少两个 Gateway 副本的拓扑下进行；单副本测试不能证明跨副本行为。

### 恢复与结论

记录状态备份的时间、恢复命令、恢复后的管理账号/授权/发布集/部署记录及 Gateway 路由。
`task_record` 丢失后不可假定业务任务尚未执行；重发前先向下游核实结果。按[可用性、延迟和恢复目标](#3-可用性延迟和恢复目标)
分别报告实际 SLI、延迟、RTO/RPO 与测量条件；未测量的项目写“未验证”，不写“通过”。

| 发布 ID / 环境 | 测试负责人 | 证据位置 | 结论与待办 |
|---|---|---|---|
| 待填写 | 待填写 | 待填写 | 待填写 |
