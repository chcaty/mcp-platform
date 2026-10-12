# 系统架构

本文描述当前 Go 实现的运行时关系。各组件的功能清单见[组件定位](platform-components.md)，源码入口与包边界见[Go 代码结构](go-code-structure.md)。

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

Manager 保存平台状态，并把路由、授权和工具发布集等转换成带 revision 与 checksum 的版本化快照。Gateway 优先订阅 `GET /internal/snapshot/stream` 的 SSE；连接失败时使用 `GET /internal/snapshot` 轮询，并定期重试 SSE。Gateway 校验快照契约后应用新版本，保留 last-known-good 快照以支持控制面短时不可用；没有可用快照时就绪探针返回 503。

快照契约位于 `contracts/jsonschema/gateway-snapshot/v1/`，Go 类型位于 `packages/go-contracts`。Manager 与 Gateway 仅通过该契约和受服务间凭据保护的内部接口交换控制数据。动态资源归属由 Gateway 本地缓存、可选共享存储和 Manager 镜像端点共同支持，具体持久化范围见[状态与密钥边界](database-and-secrets-design.md)。

Manager 发布新快照后，Gateway 为该版本组装路由和下游连接。进行中的请求继续使用其开始时的路由代，待请求结束后旧代才退出；新请求使用已发布的新代。Manager 可以等待 Gateway 应用结果，再向 Console 展示最新能力。

## 请求与认证边界

- 管理请求进入 Manager `/api`，使用 Manager 自有账号及 Session；Console 的按钮可见性不是授权依据。
- MCP 请求进入 Gateway 的聚合入口、单服务入口或工具发布集入口。Gateway 验证调用者身份，执行发现与调用权限，再路由到下游；Manager 不转发常规 MCP 调用。
- `/internal/*` 使用独立的服务间凭据。管理身份、MCP 调用身份和服务间身份彼此独立。
- Gateway 按已验证的身份注入下游用户上下文；下游如何读取见[用户身份接入指南](mcp-user-identity-guide.md)。

下游 MCP 多副本、任务亲和和排空规则见[横向扩展](mcp-horizontal-scaling.md)。Gateway 的任务状态、动态资源归属等可选共享数据及备份边界见[状态与密钥边界](database-and-secrets-design.md)。

## 运行约束

- Manager 保持单副本，避免两个控制面实例并发修改同一份期望状态；Gateway 可以横向扩展。
- Gateway 就绪以有效快照为前提；存活探针只表示进程仍运行。
- 部署与构建操作在 Manager 进程中编排。进程重启时由恢复逻辑对未完成记录进行对账，不能假定旧构建客户端会话仍存在。
- 镜像、RBAC 与模块边界由 `apps/manager-go/internal/architecture/architecture_test.go` 的部分测试约束；部署参数以[Helm 说明](../deploy/helm/mcp-platform/README.md)为准。
