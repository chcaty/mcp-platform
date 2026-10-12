# 发布验收记录模板

本文用于记录一次具体发布在 Docker Compose 或 Kubernetes + PostgreSQL 拓扑中的实际结果。
功能范围与目标值见[需求基线](requirements.md)；配置步骤见[README](../README.md#部署)和
[Kubernetes 部署指南](k8s-postgres-deployment.md)。代码检查通过不等于现场验收通过。

## 1. 构建产物

| 检查 | 记录 |
|---|---|
| Git commit、Manager/Gateway 镜像 digest、构建时间 | 待填写 |
| Go 版本与 `go test` / `go vet` 结果 | 待填写 |
| Console 是否需要交付 | 待填写 |
| 若需要 Console：`npm run console:build` → `make -C apps/manager-go console` → 构建 Manager 镜像 | 待填写 |

干净检出的 Manager Go 镜像可直接构建，但默认只有占位页面。完整 Console 的 Node.js
依赖只属于前端构建阶段；Go 服务的构建、测试和运行不需要 Node.js。镜像部署后打开首页，
确认看到实际登录/初始化界面，而不是 `placeholder shell`。

## 2. 安装与权限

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

## 3. 功能链路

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

## 4. 恢复与结论

记录状态备份的时间、恢复命令、恢复后的管理账号/授权/发布集/部署记录及 Gateway 路由。
`task_record` 丢失后不可假定业务任务尚未执行；重发前先向下游核实结果。按[需求基线](requirements.md#3-可用性延迟和恢复目标)
分别报告实际 SLI、延迟、RTO/RPO 与测量条件；未测量的项目写“未验证”，不写“通过”。

| 发布 ID / 环境 | 测试负责人 | 证据位置 | 结论与待办 |
|---|---|---|---|
| 待填写 | 待填写 | 待填写 | 待填写 |
