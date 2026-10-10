# Console、Manager、Gateway 功能与定位

## 总体结构

MCP Platform 的核心由展示层、控制面和数据面组成：

```text
                         管理链路
管理员 ──► Console ──► Manager ──► Git / Build / Runtime / State
                           │
                           │ 发布路由与权限快照
                           ▼
MCP Client ───────────► Gateway ──► 下游 MCP 服务
                         数据链路
```

| 组件 | 定位 | 主要使用者 |
|---|---|---|
| Console | 平台管理与调试界面 | 平台管理员、项目维护人员 |
| Manager | 控制面和执行编排中心 | Console、Gateway、部署基础设施 |
| Gateway | MCP 数据面统一入口 | MCP Host、Agent、MCP App |

## Console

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

职责边界：

- Console 不能成为权限判断的唯一位置；隐藏按钮不等于服务端授权。
- Console 不保存平台业务状态，刷新后以 Manager 返回的数据为准。
- 页面中的“平台账号”和“Playground 模拟用户”是两块独立状态：前者决定管理权限，后者只用于 MCP 调试。
- Console 不直接连接下游 MCP，调试请求经 Manager 适配后交给 Gateway。

## Manager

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

## Gateway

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

## 调用关系

管理操作：

```text
Console
  └─ Manager API
       ├─ 读写平台状态
       ├─ 同步 Git 仓库
       ├─ 触发构建或部署
       └─ 发布 Gateway 路由快照
```

MCP 调用：

```text
MCP Client
  └─ Gateway
       ├─ 解析身份
       ├─ 校验访问权限
       ├─ 选择服务或副本
       └─ 调用下游 MCP
```

Console 调试：

```text
平台账号 Session ──► Manager 管理鉴权

Playground 模拟用户 JWT
  └─ Console Playground
       └─ Manager 调试 API（专用模拟用户请求头）
       └─ Gateway MCP 入口
            └─ 下游 MCP
```

Manager 在调试链路中只做管理协议到 MCP 调用的适配，不替代 Gateway 的身份、权限和路由职责。

## 责任归属速查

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

## 设计原则

1. Console 负责体验，Manager 负责期望状态，Gateway 负责实时流量。
2. 管理流量与 MCP 数据流量分离，避免管理操作影响调用热路径。
3. 权限必须在服务端执行，不能依赖 Console 隐藏界面元素。
4. Manager 与 Gateway 通过版本化契约通信，不共享内部实现。
5. Gateway 可水平扩展，Manager 保持控制面单写语义。
