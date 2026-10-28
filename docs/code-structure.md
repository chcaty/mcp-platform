# 项目代码结构与包边界

Go 服务和共享模块按实际职责划包。`cmd/` 放进程入口，应用实现放在 `internal/`；共享 SDK 保留各自公开模块入口。这与 [Go 模块组织指南](https://go.dev/doc/modules/layout)一致，目录层级不承担 HTTP 路由或业务权限语义。

## 仓库与模块

| 路径 | 职责 |
|---|---|
| `apps/manager-go/` | 管理服务、控制平面、构建和部署编排。 |
| `apps/gateway-go/` | MCP 数据平面、认证授权、路由和副本连接。 |
| `packages/go-contracts/` | 平台配置与 DTO、稳定序列化、数据表 schema，以及共享身份和密钥引用。 |
| `packages/go-mcp-protocol/` | 协议扩展和 JSON Schema 基础设施，不依赖平台。 |
| `packages/go-mcp-apps/` | MCP Apps 类型、schema、元数据检查及服务端辅助 API。 |
| `packages/go-mcp-tasks/` | Tasks V1/V2 的类型、schema、能力检查与服务端 API。 |
| `packages/go-mcp-conformance/` | 一致性运行器、协议场景及三个命令入口。 |
| `apps/manager-go/tools/` | 独立的 sqlc 工具模块；代码生成依赖不进入服务运行时模块。 |
| `apps/console/`、`packages/ui-tokens/` | Console 与共用 UI token。 |
| `contracts/` | OpenAPI 和 JSON Schema，Go DTO 不放在这里。 |
| `deploy/` | Docker、Compose 与 Helm 配置。 |
| `scripts/` | 开发和 CI 命令入口；共用实现归 `lib/`，Air 配置归 `dev/`。 |
| `examples/` | 可独立使用的接入示例及用户身份 helper。 |
| `docs/` | 当前指南；审查快照、历史方案、性能记录分别归 `changes/`、`archive/`、`benchmarks/`。 |

七个运行时和共享 Go 模块继续独立构建，服务通过已有的本地 `replace` 使用共享模块。SDK 的依赖方向为 Apps/Tasks → protocol，conformance 独立；SDK 不得直接或间接引用平台服务或 `go-contracts`。`go-contracts` 的平台兼容入口可以委托 SDK，但不再维护第二份协议规则。

## Manager

```text
apps/manager-go/
├── cmd/manager/                 # 命令入口
├── internal/
│   ├── app/                     # 组装、启动、恢复与关闭
│   ├── bootstrap/               # 配置、状态初始化和迁移
│   ├── ownership/               # 文件/PG 锁及所有权失效
│   ├── server/                  # HTTP、内部接口与 Console embed
│   ├── adminapi/                # 管理 API、Session 和权限
│   ├── control/                 # 多来源协调、服务目录与 Gateway 发布
│   ├── source/                  # 公共扫描、指纹、本地发现和监听
│   │   ├── catalog/             # 仓库定义、版本与同步
│   │   ├── gitrepo/             # Git 检出和固定 commit 的构建快照
│   │   ├── manifest/            # 清单解析和校验
│   │   └── sshkeys/             # 平台/仓库 SSH 密钥与文件镜像
│   ├── hosting/local/           # 本地发现、渐进就绪与注册协调
│   │   └── process/             # 子进程、健康检查、日志和环境配置
│   ├── build/                   # 构建任务与状态机
│   │   └── buildkit/            # BuildKit 执行实现
│   ├── pipeline/                # 构建到部署的持久化流程
│   ├── deploy/                  # 部署状态机、回滚与重试
│   ├── runtime/                 # 执行接口、观察类型与卷命名
│   │   ├── docker/              # Docker Engine 驱动
│   │   ├── kubernetes/          # client-go 驱动、HPA 与 PVC
│   │   ├── agent/               # Runtime Agent 私有 HTTP 协议
│   │   └── dockerconfig/        # 构建与拉取共用的 Docker 凭据策略
│   ├── mcp/
│   │   ├── client/              # 官方 SDK 传输和原始调用
│   │   ├── registry/            # MCP 连接及能力生命周期
│   │   ├── state/               # 连接快照、复制与脱敏
│   │   ├── checks/              # 声明检查与一致性报告
│   │   └── playground/          # 独立模拟用户调用
│   ├── gateway/
│   │   ├── publish/             # Gateway 路由投影、版本与快照发布
│   │   └── nodes/               # Gateway 副本发现、健康与工具指标读取
│   ├── storage/
│   │   ├── state/               # 文档契约及可选优化操作
│   │   ├── document/            # JSON 原子替换与 PG 行级事务
│   │   ├── config/              # 平台配置存储
│   │   ├── audit/               # 审计及文件回退
│   │   ├── resources/           # 动态资源归属记录
│   │   └── postgres/            # 连接、schema、迁移与只读诊断
│   ├── accounts/                # 管理账号、Session 与登录限流
│   ├── platform/                # 托管能力和配置规则
│   │   └── envoverrides/        # 环境覆盖与密钥解析
│   ├── servicecatalog/          # 多来源运行服务目录
│   ├── serviceorigin/           # 服务归属与删除范围
│   ├── toolpublication/         # 工具发布集、版本与绑定
│   ├── lifecycle/               # 任务操作规则与取消边界
│   ├── work/                    # 队列、待办索引与重试分发
│   ├── changes/                 # 状态变更订阅
│   ├── foundation/              # 独立基础包的目录分组，无聚合 Go 包
│   │   ├── configvalue/         # 配置回退和环境时长
│   │   ├── ctxwait/             # 可取消等待
│   │   ├── history/             # 历史分页选择
│   │   ├── httpx/               # HTTP 请求体、响应与控制凭据边界
│   │   ├── imageref/            # OCI digest 与固定镜像引用
│   │   ├── jsonvalue/           # JSON 克隆、转换与记录检查
│   │   ├── keylock/             # 按资源键串行化
│   │   ├── logreader/           # 日志字节游标与容量限制
│   │   └── ports/               # 监听端口选择
│   ├── testfixture/             # 测试专用；files/、pgwire/ 不依赖业务夹具
│   └── architecture/            # 依赖、部署与契约检查
└── tools/                       # 独立 sqlc 工具模块
```

目录分组与 Go 包边界分别维护：`mcp/`、`gateway/`、`storage/` 和 `foundation/` 的分组目录不导出统一入口。调用方导入实际叶子包，按需使用 `mcpclient`、`mcpstate`、`configstore` 等上下文别名。基础包不能反向依赖业务、存储或运行驱动；BuildKit 实现只由 app 组装，MCP 注册表、检查与 Playground 不互相依赖私有连接状态。

编译依赖的主要方向为：

```mermaid
flowchart LR
  app --> server
  app --> adminapi
  app --> control
  app --> docker["runtime/docker"]
  app --> kubernetes["runtime/kubernetes"]
  adminapi --> control
  control --> deploy
  deploy --> runtime
  docker --> runtime
  kubernetes --> runtime
```

`adminapi` 负责路由、Session、服务范围与请求校验，不能反向成为 `control` 的依赖。管理审计存储由 app 注入 API，后台流水线仍通过 control 写系统审计。管理身份与 Playground 模拟用户保持独立。

`deploy` 只消费 `runtime.Driver`、可选的 `runtime.Observer` 及目录端口，不导入 Docker 或 Kubernetes 实现。app 选择并组装驱动；驱动也不依赖部署状态机。镜像 digest 规则在 `foundation/imageref`，持久卷名称在 `runtime.VolumeName`，两个驱动共用相同实现。

`work` 同时拥有内存队列、活跃执行计数、持久化待办索引和重试分发。build 与 pipeline 保留各自业务状态机，暂停、恢复、取消和退出语义由现有回归覆盖。`platform` 不再承担队列、网络、锁、JSON 或密钥读取等通用实现；密钥直接使用 `go-contracts/secretref`。

所有权、恢复与关闭顺序仍由 bootstrap 和 app 负责：先获得共享状态所有权，再迁移、加载、恢复和发布，最后放行后台工作；停止工作并等待资源退出后才关闭存储。`db-check` 使用只读连接，不初始化 schema。

业务状态机只依赖 `storage/state.Store` 及其读投影、单实体修改和变更订阅契约。`storage/document` 实现这些可选操作，保留复制隔离、持久化成功后发布与通知、JSON 原子替换及 PostgreSQL 行级事务。配置、审计和动态资源存储直接接收连接池，连接与 schema 生命周期由 bootstrap 持有。共享离线 PostgreSQL 协议夹具位于 `testfixture/pgwire`，存储测试不复制协议模拟器。

`source` 独立处理目录边界、清单扫描、构建输入指纹和本地服务发现/监听，不依赖 Git 或存储。仓库托管由 `source/catalog` 调用同一套扫描逻辑；本地托管直接调用 `source.DiscoverLocal` 和 `source.Watch`，无需经过仓库服务。`source/gitrepo`、`source/manifest` 与 `source/sshkeys` 各自保留实现边界，共用测试文件写入器位于 `testfixture/files`。

### Manager 实现复查与技术取舍（2026-10-28）

本轮沿启动与所有权、仓库同步、构建/部署恢复、本地托管、存储读写、MCP 连接、Gateway 观测及管理 API 的主要调用链检查。以下是源码和离线回归结论，不能替代真实 PostgreSQL、Docker、Kubernetes 的部署验收。

| 已处理问题 | 当前实现与证据 |
|---|---|
| 注册表变化后的目录同步失败会被丢弃，没有下一次变化就不再更新 | `app/catalog_sync.go` 使用已依赖的 [client-go workqueue](https://pkg.go.dev/k8s.io/client-go/util/workqueue)，单 key 合并事件，失败按 1–30 秒指数退避重试；独立文件及对应测试覆盖失败补偿、事件合并和关闭。 |
| SSH 密钥入口接收 context，但锁等待和 PG 操作不响应取消 | `source/sshkeys` 使用 [x/sync/semaphore](https://pkg.go.dev/golang.org/x/sync/semaphore) 维护串行访问，数据库沿用调用方 context；六类公开操作覆盖锁竞争和连接池耗尽。 |
| 指标读取、路由版本确认会跟随重定向，且节点探测没有并发上限 | `httpx.WithoutRedirects` 保留客户端配置并禁止重定向；指标读取归 `gateway/nodes`。健康与指标分别用 [errgroup.SetLimit](https://pkg.go.dev/golang.org/x/sync/errgroup#Group.SetLimit) 限制每批 8 个请求，保留顺序与逐节点错误；版本确认响应最多读取 64 KiB。 |
| 显式 tag/branch/commit 不存在时可能替换为同名的另一类引用 | `source/catalog` 对完整 SHA、`refs/heads/`、`refs/tags/`、其他完整 ref 严格解析。只有短名称保留平台既有的“分支优先、再找 tag”策略；不把这项平台兼容策略描述成 Git 自身的歧义解析顺序。 |
| 构建指纹整文件分配、监听遗漏 Go/依赖文件，忽略目录的元数据又造成无效更新 | `io.Copy` 流式哈希并保持旧指纹编码；监听补齐 Go、常见依赖锁文件、Dockerfile 和 `.env.*`，忽略缓存与日志造成的目录 mtime 变化，元数据签名直接写入哈希。 |
| 本地源码变化后仍复用旧进程，同地址重启后仍复用旧能力缓存 | `source` 共享监听文件筛选规则，按 MCP 计算可取消的流式内容指纹；`hosting/local/process` 比较源码版本，返回实际进程身份；本地路由通过已有 `capabilityRevision` 让 Gateway 重新发现，再刷新 Manager 注册。`development.autoRestart` 默认开启，自带重载命令可关闭；未变服务保持运行。 |
| 本地启动、重试和关闭存在取消及失败隔离缺口 | Host 用 `semaphore` 串行协调并传递生命周期取消，监听先建立基线再启动初次协调，通知直接触发单次发现。启动/发布失败会重试；Secret 解析失败阻止替换该服务。关闭等待超时后继续收尾，后续 Stop 可加入同一次关闭。 |
| MCP 注册表关闭等待无预算，在途探测与重连未统一取消 | 注册表统一操作准入和生命周期 context；CloseAll 先停止准入与重连、取消在途操作，后台等操作退出后关闭资源。调用方超时仅结束等待，再次 CloseAll 可继续等待收尾；Playground 与 Apps 检查保留独立客户端。 |
| 能力枚举临时失败后被当作完整连接，缺少下一次更新机会 | Manager 保留已发现能力，将失败状态和原因暴露出来，并按既有退避重新发现；不把不完整结果永久缓存为已连接。 |
| Gateway 局部重载超时仍确认新版本，SSE 心跳使失败版本一直无法重试 | 路由应用前核对实际配置与期望版本，超时保留旧配置时不发布或 ACK；维护循环识别缺失或过期配置。SSE 应用失败退出当前流，沿用轮询回退重试同一版本，不等待下一次发布。普通连接失败仍可应用包含错误状态的新配置。 |
| 坏清单被当作删除，旧连接又掩盖配置错误 | `DiscoverLocalResult` 独立报告服务和目录失败，保留公开扫描 JSON；Host 按目录边界保留上次有效服务并禁止重启，冲突重命名不会接管或误停旧服务。明确删除目录、清单或有效清单中的 development 仍会停止进程。目录、API 和侧栏同步显示配置错误，保留旧连接及能力供调试。真实临时 HTTP 子进程覆盖保留、兄弟更新、修复、撤销和冲突恢复。 |
| 本地环境覆盖保存后未应用，未知服务返回 404 却仍写入配置 | 独立的 `adminapi/server_local_runtime.go` 先验证服务再持久化，保存后等待一次应用并报告失败。配置提交、源码通知和启动共用已有 client-go workqueue，合并事件并按 1–30 秒退避重试；请求取消不丢失持久意图，停止会取消并加入工作线程。慢启动不持有全局凭据修改锁。 |
| 大历史查询与文档锁等待不能及时取消，长投影阻挡新状态发布 | `history.PageContext` 覆盖构建、部署分页与当前部署查询；投影在锁内获取不可变快照、锁外读取。文档 Load/Mutate/MutateEntity 用已依赖的 semaphore 等待写权限，调用取消后不执行候选写入，保留提交通知顺序与快照隔离。 |
| Kubernetes 每个实例反复 List Pods，变化只能等轮询 | 运行时用 [SharedIndexInformer](https://pkg.go.dev/k8s.io/client-go/tools/cache#SharedIndexInformer) 共享当前 namespace、平台实例标签范围的 List/Watch，按实例索引；事件合并后触发协调，原周期作恢复兜底。未同步返回错误，断线保留最后有效拓扑，关闭加入缓存线程。独立驱动可保留直接 List；Pod URL 用 net.JoinHostPort 支持 IPv6，无需扩 RBAC。 |
| 远端恢复阻挡 HTTP 监听，关闭超时可能提前释放状态所有权 | 持久状态加载与纯持久路由投影归 `Plane.Prepare`，HTTP 绑定后才执行 `Restore`。恢复期间保留健康、只读、认证和调试入口，依赖运行态的管理写返回 503，避免旧恢复覆盖新操作。关闭统一取消并加入恢复、HTTP 请求、本地进程、持久任务和注册表，最后释放数据库与所有权；超时只结束调用方等待。 |

流式哈希基准使用 WSL / Go 1.26.8、临时文件、`-benchtime=3x`：8 MiB 单文件的每次分配从 8,403,994 B 降到 38,181 B，1 MiB 文件从 1,070,674 B 降到 45,821 B。短基准只证明本场景的分配变化，不能视为生产吞吐或端到端延迟承诺；复测入口为 `source/revision_test.go` 的 `BenchmarkBuildContextRevision`。

当前已经采用 `net/http.ServeMux`、官方 MCP SDK、go-git、BuildKit/Docker/client-go、pgx、sqlc、tern 和文件/PG 所有权锁。本轮沿用这些适配边界，没有增加业务框架或数据库 schema；仅为已有 client-go 缓存依赖补齐 go.mod 中已在 go.sum 的间接依赖。清单新增可选的 `development.autoRestart`，源码指纹和进程内部标识不进入管理 API，路由复用已有能力版本字段。

| 保留决策与验收边界 | 代码事实与建议边界 |
|---|---|
| 本地开发环境验收 | 当前替换仍是先停旧进程，再启动及健康检查，不承诺无缝切换。真实临时子进程已覆盖更新和错误恢复，完整 WSL 开发环境仍需按 ING-03 实测验收。 |
| 大历史读模型 | 保留现有有界 heap 和按页复制，避免误改成全量复制/排序或引入 ORM。当前仍是 O(N) 扫描，10 万条选 50 条的短基准约 20–27 ms、93–100 KB，本轮不宣称吞吐提升。需要规模化 PG 查询时，应先提供显式授权 ID 集，再设计排序索引和装载模型；当前 allow 回调不能直接翻译成 SQL，不加入不完整的双读模型。 |
| Kubernetes 验收 | namespace/标签范围、一次 List 多实例共享、事件增删、首次同步取消、断线保留与重连、停止加入及 IPv6 已用 fake client/HTTP 回归验证；真实集群滚动更新与断网演练仍属部署验收。 |
| 保留：持久任务和跨文件系统兼容 | `work.Queue` 的暂停、单任务取消、关闭原因和持久化待办恢复属于业务契约；这次只替换派生目录的内存调度，不把 workqueue 当作持久任务库。源码监听继续保留轮询：[fsnotify](https://github.com/fsnotify/fsnotify/blob/main/README.md) 并不提供通用轮询后端，当前 WSL 挂载目录需要保留兼容路径。 |

前一阶段在 WSL / Go 1.26.8 对 Manager、Gateway 和共享 `go-contracts` 执行构建、vet、全量测试及 race；Manager 收尾阶段再次执行 `go build ./...`、`go vet ./...`、`go test ./... -count=1 -timeout=120s` 和 `go test -race ./... -count=1 -timeout=120s`，并核对 go mod tidy -diff、源码格式与文档相对链接。

Console 的构建、DOM 回归和布局验证结果见下方 Console 章节。上线前仍需按[需求验收](requirements.md)执行完整开发环境及两种部署拓扑的真实恢复演练，不将需求中的实测待办改为已验收。

## Gateway

| 包 | 边界 |
|---|---|
| `cmd/gateway`、`config` | 命令入口和配置加载。 |
| `node` | 组装、HTTP 入口、路由代际、快照应用、维护和关闭。 |
| `gateway` | 官方 SDK 入站适配、MCP 方法、授权、任务签发与审计。 |
| `registry` | 副本连接、发现、Session、请求和 SDK 传输；连接所有权由注册表统一持有。 |
| `control` | Manager 快照订阅、SSE/轮询和最后可用快照。 |
| `taskstore` | 任务记录、内存/PostgreSQL 后端、状态与清理。 |
| `resourcestore` | 动态资源归属、内存/PostgreSQL/远端后端及分层缓存。 |
| `tasktoken` | 不透明任务 ID 编解码、所有权绑定及副本亲和信息。 |
| `download` | 签名下载、标准反向代理及按需改写下载链接。 |
| `auth`、`authz`、`mcpmeta` | 下游凭据、授权与 MCP 元数据。 |
| `admission`、`ratelimit`、`metrics` | 并发准入、限流和指标。 |
| `audit`、`httpclient` | 审计写入和内部 HTTP 重定向边界。 |
| `contracttest` | 跨包的路由文档与存储配置契约测试。 |

`taskstore` 与 `resourcestore` 互不依赖，也不依赖 node、gateway 或 registry。各自的 SQL 测试夹具留在对应包内；跨存储的配置错误契约通过公开构造函数验证。

node 和 registry 的文件数量仍较多：路由代际、在途请求与 Session 退役共享生命周期，拆开它们需要明确所有权交接，不能只移动文件。具体的引用计数、宽限退出、超时、重定向和基准约束见 [Gateway 维护说明](../apps/gateway-go/MAINTENANCE.md)。

本轮 Gateway 按 Go 的职责与所有权继续收敛：`node/startup.go` 管启动，`lifecycle.go` 管关闭协调，`cleanup.go` 管共享依赖的一次性收尾；`registry/shutdown.go` 管本视图的准入、取消与回收，Session 恢复留在 `session_recovery.go`。测试按启动、取消、关闭、任务归属和结果隔离等行为组织，不强求每个源码文件对应一个测试文件。

路由并发改用已有 `x/sync/errgroup`，快照排队改用可取消的 `semaphore`；接口继续放在使用方，不增加通用工具包或按单个方法建子目录。保留官方 MCP SDK、`httputil.ReverseProxy`、pgx 批量 SQL 与现有限流语义。Tasks V1 列表只读取已有归属，隔离用户、发布集和副本；任务结果用标准库 JSON 建立读写边界，资源 TTL 在内存与 PostgreSQL 后端保持一致。

本轮在 WSL / Go 1.26.8 对 Gateway 执行 `go build ./...`、`go vet ./...`、`go test ./... -count=1 -timeout=120s` 和 `go test -race ./... -count=1 -timeout=120s`，全部通过；`go mod tidy -diff`、40 个变更 Go 文件格式及本文档相对链接检查通过。未配置 `GATEWAY_TEST_POSTGRES_DSN`，真实 PostgreSQL 集成测试跳过；内存与 SQL 夹具回归不能替代真实数据库验收。

## Console

Console 使用统一的 `PageShell` 管理页头、内容宽度与滚动边界，各功能负责自己的表单、请求和可恢复状态。

| 路径 | 边界 |
|---|---|
| `app/console-app.tsx`、`console-layout.tsx` | 组装功能工作区、管理身份与 Playground 身份入口、桌面侧栏和移动抽屉。 |
| `app/navigation/` | 侧栏、服务/仓库选择、URL 深链接和浏览器前进后退。URL 只包含页面、实体 ID 与服务标签。 |
| `features/service-detail/` | 服务工作区、能力标签、连接、来源、检查、凭据和移除流程；工具/资源 Workbench 绑定当前服务和身份。 |
| `features/service-playground/`、`features/mcp-app/` | 工具参数、资源和 Prompt 展示、模拟身份，以及 MCP App Host/Frame。 |
| `features/repositories/` | 仓库展示、发布草稿与任务操作分别维护；复用 Go 读模型、历史分页、事件刷新和日志字节游标。 |
| `features/tool-publications/` | 发布集列表、编辑器和操作状态；后台读取不覆盖未保存草稿，明确处理保存成功后同步失败。 |
| `features/external-servers/`、`features/settings/` | 外部服务表单与请求头模型、仓库接入配置；账号与权限仍位于设置中。 |
| `components/`、`lib/` | 页面与表单基础组件、加载/通知反馈，以及浏览器偏好、选择隔离等独立辅助函数。 |
| `packages/ui-tokens/` | 共享变量与基础样式；元素默认值放在 `base` 层，Console 组件样式放在 `components` 层，页面 utility 可覆盖组件默认值。 |

工具参数、资源预览在能力标签间保留；切换服务、工具或模拟身份时，取消旧请求并丢弃旧响应。凭据和移除流程由服务组件持有，管理请求仍使用独立的账号作用域缓存。URL 导航先等待 App 停止，再按当前角色和托管能力选择目标；返回服务先展示已有目录并在后台刷新。

共享 CSS 清除已迁至 JSX 的旧布局规则。部署资源输入和请求头提供即时校验，最终权限、版本比较、任务状态与部署校验仍由 Go 执行。检查入口为 WSL Node 下的 `npm run check --workspace @mcp-platform/console`；Vitest 使用两个独立进程，保留测试隔离，降低挂载目录上并行 worker 初始化的压力。浏览器布局检查使用只读受控数据，不替代真实构建、部署和发布验收。

2026-10-28 在 WSL Node 24.21.0 完成原工作区 TypeScript 与生产构建。挂载目录直接运行 Vitest 存在 worker 初始化超时，因此将相同源码及现有依赖复制到一次性 WSL 原生目录，核对 170 个源码、测试与配置文件哈希一致后运行标准 `check`：46 个测试文件、265 项全部通过。浏览器验证了 1440px 桌面与 390px 窄屏布局、页面宽度、抽屉导航和标签切换保留草稿；未对真实运行服务执行部署或发布操作。

## 共享模块的审查结论

七个模块保留独立版本和构建边界，不将两个服务合并为一个模块，也不添加全仓库通用 `utils` 包。Manager 的 sqlc 工具模块独立于这七个运行时模块。

`go-mcp-conformance` 的同包文件最多，场景共享协议运行器、结果格式与注册表；当前保留公开 API 和场景契约。未来只有在某组场景能建立独立输入、输出和生命周期时才抽出子包，不按文件数或协议方法机械建目录。

Manager 和 Gateway 的原始 MCP 调用继续保留未知扩展、JSON-RPC ID、客户端能力及 Tasks/Apps 元数据。目录整理不改变 SDK 协议版本或公开 JSON 字段；官方 SDK 对照结果和已知差异见 [MCP 审查快照](changes/mcp-sdk-review-2026-10-10.md)，原始证据在 `changes/mcp-sdk/`。

## 功能命名约定

包名表达业务领域，避免把 MCP 服务与 Gateway 节点、源码目录与运行服务目录混为一谈。

| 功能 | 包 | 主要类型或入口 |
|---|---|---|
| 公共 MCP 源码扫描、本地发现与监听 | `source` | `Scan`、`DiscoverLocal`、`Watch` |
| Git 仓库目录、版本及同步状态 | `source/catalog` | `Service`、`Document`、`Entry` |
| 多来源合并后的平台服务目录 | `servicecatalog` | `Catalog`、`Document` |
| Manager 访问 MCP 服务的连接与能力 | `mcp/registry` | `Registry`、`Options`、`New` |
| MCP 服务的连接快照与脱敏视图 | `mcp/state` | `ServerSnapshot`、`RedactSnapshot` |
| Gateway 节点发现与健康探测 | `gateway/nodes` | `Discover`、`Probe` |
| Gateway 路由及版本快照发布 | `gateway/publish` | `Publisher` |
| SSH 平台密钥与仓库部署密钥 | `source/sshkeys` | `Store`、`Options`、`New` |
| 镜像构建、流水线与部署管理 | `build`、`pipeline`、`deploy` | `Manager`、`Options`、`New` |
| 签名任务 ID 与路由亲和 | Gateway `tasktoken` | `Codec`、`Route`、`New` |
| 签名下载与代理 | Gateway `download` | `Proxy`、`New` |

build、pipeline、deploy 的持久化根文档统一为 `Document`、`DefaultDocument`、`NormalizeDocument`；`pipeline.DeploymentRequest` 表示流水线交给部署端口的请求。单一主要组件使用 `New(Options)`，多个构造入口按用途区分，例如 `document.NewFile` 和 `document.NewPostgres`。

`build.NewManager(build.ManagerOptions)`、`sshkeys.NewSSHKeyStore` 等内部重复名称已移除；不保留过渡别名。源码包和内部类型名称调整时，同步修改调用方、测试及说明；HTTP 路径、JSON 字段、持久化键、环境变量和共享 SDK 的公开接口继续遵循原兼容契约。

## 测试与结构约束

Go 测试以包为单位组织。`foo_test.go` 和 `foo_<场景>_test.go` 是查找约定，不要求与源码严格一一对应。夹具、契约与集成测试按用途命名；可复用离线后端位于 `testfixture`，生产代码不得引用它。

`_test.go` 后缀具有编译语义，不能在整理时丢失。`architecture/dependencies_test.go` 检查生产代码不引用 testing，并检查控制平面、部署状态机、驱动和存储的依赖方向。上一轮按源码文件名前缀拒绝测试文件的硬检查已经移除。

RBAC 检查递归扫描运行时子包，保证 Kubernetes 的 DeleteCollection 调用仍有对应 Helm 权限。SDK 独立模块的传递依赖检查保留在 `scripts/check-go.mjs`。每次结构调整运行构建、vet、全量测试与 race，不能只通过目录或文件名检查。

2026-10-28 审查前后，Manager 的 control 从 47 个生产文件收敛为 9 个，HTTP API 独立为 adminapi；runtime 根包从 28 个生产文件变为 3 个，部署管理和驱动各自归包；platform 从 11 个生产文件收敛为 2 个。这里统计生产源码，不包含测试，减少混合职责比减少文件总数更重要。

## Console、脚本与文档

Console 的 `src/app/` 负责壳层和查询上下文，`src/features/<功能>/` 负责功能模块，`src/components/` 放跨功能界面组件，`src/lib/` 放通用前端能力。测试在 `tests/app/`、`components/`、`features/<功能>/`、`lib/` 和 `contracts/` 分组，共用测试工具在 `tests/helpers/`。布局和交互约定见 [Console UI 设计](design.md)。

`scripts/run-dev-all.mjs`、`check-go.mjs` 等入口保持稳定。工具链查找和进程树管理位于 `scripts/lib/`；Air 配置位于 `scripts/dev/`，路径仍以仓库根目录为基准。GitHub 与 Gitee 的校验分别位于 `.github/workflows/`、`.workflow/`。

当前操作指南留在 docs 根目录，历史记录不作为当前实现声明。系统运行关系见 [架构](architecture.md)，需求与验收见 [需求文档](requirements.md)。
