# 系统架构与代码结构

本文说明当前职责、包边界、状态所有权和失败语义。部署参数、备份及命令见[运维与部署](operations.md)，协议与多副本接入见 [MCP 接入指南](mcp-integration-guide.md)。需求文档不能代替代码与运行验收。

```text
管理员 → Console → Manager → Git / BuildKit / Docker 或 Kubernetes
                       │
                       └─ 版本化路由快照 → Gateway → 下游 MCP
MCP Client ────────────────────────────→ Gateway
模型管理 Client ───────────────────────→ Manager /mcp/management
```

Manager 是单写者控制面，维护期望状态并编排任务；Gateway 是可多副本的数据面，执行身份认证、授权和 MCP 转发。Console 负责交互与展示，生产静态产物由 Manager 提供。Node 用于 Console 构建和开发，Go 服务运行时不依赖 Node。BuildKit 提供镜像构建。

<a id="代码结构"></a>

## 代码结构

| 路径 | 所有权与边界 |
|---|---|
| `apps/manager-go` | 受信管理入口、模型授权码、来源、构建、部署、发布和运行状态协调 |
| `apps/gateway-go` | MCP 入口、下游连接、路由、授权与任务亲和 |
| `packages/go-contracts` | 平台 DTO、配置、稳定序列化、共享身份和存储契约 |
| `packages/go-mcp-protocol` | 独立协议扩展与 JSON Schema 基础设施 |
| `packages/go-mcp-apps` | Apps 类型、元数据检查、schema 和服务端辅助 API |
| `packages/go-mcp-tasks` | Tasks 类型、schema、能力校验和服务端 API |
| `packages/go-mcp-conformance` | 独立一致性运行器、协议场景与命令 |
| `apps/console`、`packages/ui-tokens` | 管理界面与共享 UI 变量、基础样式 |
| `contracts`、`deploy`、`scripts` | 外部契约、部署模板和开发/检查入口 |

七个 Go 模块分别持有 `go.mod`，平台服务通过本地 `replace` 使用共享模块。

依赖方向为 Apps/Tasks → protocol；conformance 不依赖平台及 go-contracts；三个 SDK 模块不得直接或间接依赖 Manager、Gateway 或 go-contracts。go-contracts 的平台兼容入口可以调用 SDK，避免复制协议规则。服务通过契约和 HTTP 交互，不互相导入 `internal` 包。

Go 的 `cmd` 保留入口，业务实现归 `internal`。接口放在使用方，实现由组装层注入。分组目录不必成为聚合包，不建立全仓库 `utils`。拆包以输入、输出和生命周期为依据，不按文件长度或单个方法机械分组。

<a id="manager"></a>

## Manager

### 组装与业务边界

[app](../apps/manager-go/internal/app/app.go) 是组装根；bootstrap 加载配置、取得状态所有权并准备存储；server 提供 HTTP、内部接口、Console 静态资源和准入限制。adminapi 为受信 Console 提供管理路由、授权码管理与输入校验；managementmcp 通过独立 MCP 入口执行模型授权范围检查，control 协调来源、服务目录和 Gateway 发布。control 不反向依赖 adminapi。

| 业务组 | 职责与依赖约束 |
|---|---|
| `source`、`source/manifest` | 扫描边界、清单解析、内容指纹和本地发现；公共扫描不依赖 Git 或存储 |
| `source/catalog`、`gitrepo`、`sshkeys` | 仓库定义和同步、Git 对象与检出、部署密钥；catalog 复用公共扫描 |
| `market` | 汇总来源资料、部署关联与服务观察，提供市场搜索、筛选和分页；不持有独立持久状态或执行部署 |
| `release` | 保存来源限定的不可变发行产物与检查证据，原子校验版本唯一性和撤回修订；冻结清单仅供既有部署流程使用 |
| `hosting/local`、`hosting/local/process` | 本地来源协调、进程启动、健康检查、日志与停止 |
| `build`、`build/buildkit` | 构建状态机与执行实现；通过目录和执行端口连接 |
| `pipeline`、`deploy` | 持久化流程、部署状态、重试和回滚 |
| `authorization`、`managementmcp` | 模型授权码的哈希存储与校验、Manager MCP 工具和范围约束 |
| `runtime` 及其子包 | 执行接口与观察类型；Docker、Kubernetes、Agent 实现 |
| `mcp/client`、`registry`、`state`、`checks`、`playground` | 传输、连接、快照、检查与模拟调用 |
| `gateway/publish`、`nodes` | 路由投影和版本发布、Gateway 节点发现及探测 |

`deploy` 消费 `runtime.Driver`、可选 `runtime.Observer` 和目录端口，不导入驱动；Docker/Kubernetes 实现 runtime 接口，不依赖部署状态机。app 组装驱动与 BuildKit。foundation 叶子包不反向依赖业务，testfixture 只供测试。

注册表持有 Manager 连接资源；检查消费独立快照或显式探测，Playground 经专用端口取得用户客户端，不共享彼此的私有状态。普通调用经过 Gateway；Manager 主要用于观察和调试。检查通过不等于实际业务调用成功。

### 本地与仓库两条托管链路

本地服务独立启动、检查并逐个注册；一个失败不阻止其他服务。内容指纹识别来源变化，未改变的进程可以保留；目标、运行身份或能力版本改变触发重新发现。扫描成功、进程健康、MCP 已连接与 Gateway 已应用是不同状态。

仓库托管由 catalog 解析来源、build 构建、deploy 创建实例、control 注册发布。显式 ref 固定为完整 commit；记录保存来源修订、manifest、tag 和 digest。构建使用固定对象树，不能取排队后的当前工作区。Git 物化检查路径和文件类型转换，扫描另查解析后的目录边界。

流水线先保存子 BuildID，再用同一 ID 建立子任务，避免父记录与构建重复。部署阶段重试复用原构建的 tag、manifest 和 digest；部署成功后的发布失败应保留实际运行记录，允许重试发布。手动 tag 入口的来源解析属于 API 到构建记录的匹配边界，不能让调用方靠重新读取当前仓库配置补齐历史构建。

### 任务与读模型

build、pipeline 各自维护业务状态机；work 维护队列、活跃执行数、持久化待办索引和重试分发。部署按实例键串行操作，等待准入可以随调用 context 取消。远端操作、状态写入和路由发布并非跨系统事务：失败需记录发生阶段，不能用最后一次 HTTP 成功掩盖前一阶段失败。

deploy 先持久化 Starting，再调用驱动，最后记录健康或错误及运行身份。重试、回滚和清理使用已保存的运行参数；观察结果带操作代际，旧观察不能覆盖新操作。Remove 和 Forget 区分停止运行与清除记录，存储清理失败要保留可重试依据。流水线终态收尾使用独立且有界的 context，不让客户端断连直接抹掉已完成操作的记录。

Go 返回版本比较、运行汇总和可用操作，执行最终校验；Console 管理即时提示和草稿。历史支持过滤、分页，日志使用字节游标和容量限制。部分历史仍扫描内存文档，分页不等于 SQL 下推；状态 SSE 不是完整业务事件日志。

市场是来源目录的只读投影。条目身份包含来源，不能仅凭相同 MCP ID 合并不同仓库或本地来源；多个部署按仓库与 MCP 关联，多端点按来源归组。当前源码 commit 与实例固定的 commit/digest 分别展示。未部署、停止或异常的条目仍可浏览。市场 API 返回展示所需的资料与关系，不返回运行环境值、认证头、密钥引用或本地绝对路径；现有 `servicecatalog` 继续表示运行服务视图。

发行记录独立于来源目录和短期构建历史。上架从健康部署匹配固定 commit、digest 和成功构建，执行独立的原生只读检查，前后核对部署与连接归属；人工发布再次检查并校验预检查指纹，变更后须重新确认。发行记录保存产物、资料与检查快照，来源或构建记录移除后仍可读取和按冻结清单部署。版本唯一性与撤回修订在同次实体修改内检查；撤回只改变发行生命周期，不修改运行实例或 Gateway 路由。已有的单 Manager 写者约束继续适用。

术语区分为：市场中的 MCP 条目用于发现，发行版本固定容器产物与证据，部署实例承载实际运行，工具组合将已接入工具选择、重命名并聚合到独立调用入口。工具组合的配置修订不等于 MCP 软件版本；历史 `ToolPublication`、`/api/tool-publications` 和 `/mcp/publish/...` 标识保持兼容。

设计参考 [Nacos MCP Registry](https://nacos.io/en/docs/next/manual/user/ai/mcp-registry/) 的服务定义、版本和运行端点分离，并核对其[单版本模型源码](https://github.com/alibaba/nacos/blob/e61ba821e025d713fc02d2020a338d4ce4251912/api/src/main/java/com/alibaba/nacos/api/ai/model/mcp/McpServerVersionSummary.java)对单版本与兼容聚合视图的区分。该页面为 Next 文档，其 3.3 草稿、审核和上下线流程作为后续治理参考，不作为稳定版已具备能力的断言。当前平台的发行记录固定 Git 构建产物，尚不提供 Nacos 式通用 MCP 定义版本、版本标签订阅或完整审核流水线。

<a id="gateway"></a>

## Gateway

node 组装 HTTP、快照应用、路由代际、维护和关闭；gateway 包负责 SDK 入站适配、MCP 方法、权限及调用审计；registry 持有下游 Session、发现和副本连接。control 订阅 Manager 快照并维护 LKG。taskstore、resourcestore 分别持有任务与资源归属，不依赖 node、gateway 或 registry，也不互相依赖。

入站和下游传输使用官方 MCP Go SDK，扩展适配保留未知元数据、JSON-RPC ID 和 Tasks/Apps 信息。下载用 `httputil.ReverseProxy`，数据库用 pgx，并发复用 errgroup、semaphore。协议范围见 [MCP 接入指南](mcp-integration-guide.md)。

Manager 只在路由内容变化时发布新 revision 和 checksum。Gateway 优先 SSE、失败后轮询，校验契约与单调版本后准备新路由代。进行中的请求持有旧代，新请求使用已发布代；路由、ACL、工具组合、任务与下载必须属于同一代。旧代在引用释放后退役，不能原地修改共享 Session 来实现切换。

候选代取消或致命错误时保留当前代；下游不可达则发布不可用路由，不能沿用旧目标或 ACL。就绪表示配置完整安装，不要求所有 MCP 在线；保留旧代不能确认新版本已应用。重连只处理失效连接。初始化失败可在后续请求重试，普通工具失败不自动重放，Tasks 不跨新 Session 随意恢复。

LKG 是节点私有的最后可用配置。默认可离线继续使用；配置授权最大陈旧时限后，必须由 Manager 对相同来源 revision/checksum 作在线确认，超时会阻断调用并影响就绪。读取本地 LKG 本身不构成授权新鲜度证明。

任务 ID 绑定调用者、来源、工具组合与目标副本，后续请求不能漂移到其他用户或修订。任务列表只展示已有且未过期的归属，不通过列表查询创建归属或延长过期时间。多 Gateway 副本依赖共享任务存储及一致签名配置；进程内存无法保证跨副本续查和全局配额。动态资源归属另行缓存和共享，不与任务持久性混为一谈。

<a id="console"></a>

## Console

`src/app` 组装身份、查询、布局和导航；`features/<功能>` 持有业务页面、表单和请求；`components` 提供通用界面组件，`lib` 放独立辅助能力。测试对应功能目录分组，共用工具在 `tests/helpers`。

PageShell 统一市场、服务、仓库、工具组合和设置的宽度、页头及滚动边界。UI 默认样式在 `base` 层、组件在 `components` 层，页面 utility 可覆盖。服务详情负责能力标签、连接、检查与移除；Workbench 和 App 各持有交互状态。模型授权码位于设置，模拟用户属于 Playground。Console 没有账号初始化、登录、角色导航或退出流程。

导航只把页面、实体 ID 和标签写入 URL；身份、Token 和模型授权码不写入导航地址及管理查询键。管理查询共享 Console 命名空间，不按账号或模型授权码分区。新授权码原文仅保留在当次创建结果中，关闭结果后清除，不写入浏览器存储。切换服务、工具或模拟身份时，旧响应不能覆盖新选择；标签间可以保留参数草稿。App 导航需要先完成停止，并处理快速连续选择和浏览器前进后退。

仓库工作区消费 Go 读模型、事件、历史分页和日志游标。工具组合刷新保留草稿，区分保存成功、同步失败与权限失效。初次加载失败不展示为空列表，401/403/404 不保留旧权限缓存。输入即时校验不能替代 Go 验证。

<a id="状态与身份"></a>

## 状态与身份

### 状态所有权

Manager 的 `storage/state` 定义分离副本的 Load/Get/Mutate，以及可选读投影、单实体修改和变更订阅；document 提供 JSON 原子文件替换或 PostgreSQL 实体事务。写入串行且等待可取消，I/O 不占用读锁；只有持久化成功才发布新内存值和变更通知。复制或持久化失败保留原值。单个 Store 的保证不扩展成构建、部署、发布之间的跨 Store 原子事务。

| 状态 | 权威所有者与持久性 |
|---|---|
| 配置、仓库和服务目录、工具组合、构建/部署/流水线 | Manager；由所选 JSON 或 PostgreSQL 后端保存 |
| 市场发行版本、冻结产物与检查证据、撤回修订 | Manager；JSON `release-versions.json` 或 PostgreSQL `mcp_platform.release_versions`；公开 DTO 不包含冻结运行清单 |
| 模型授权码范围、权限、有效期、启停状态和授权码哈希 | Manager；由所选 JSON 或 PostgreSQL 后端保存，原码仅在创建时返回 |
| Gateway 控制快照 revision、checksum 和内容 | Manager 私有持久状态；Gateway 只通过内部 API 消费 |
| LKG、连接、限流计数 | Gateway 节点私有；不挂载 Manager 状态卷 |
| 动态资源 URI 归属 | Gateway 本地缓存，可用 PostgreSQL 或 Manager 镜像补齐其他副本 |
| 任务归属和结果 | Gateway 的任务存储；配置数据库后共享，否则仅本进程 |
| 审计 | 各服务写入；数据库失败可回退本地文件，不能据此推定数据库审计完整 |
| 页面草稿、偏好、模拟 Token | 浏览器状态；不能作为平台期望状态或服务端授权依据 |

DATA_BACKEND 选择 Manager 状态后端，单独提供数据库连接串不会把 JSON 状态自动切换为 PostgreSQL。PG 的实体表按变化行增量写入，但运行时仍有 Manager 缓存，所以仍须单写者。迁移是受配置控制的旧数据导入，不是两个后端双写；快照 revision 必须随状态恢复，回退计数可能让 Gateway 保留旧配置。

旧 JSON/PostgreSQL 账号和管理 Session 数据保留在原存储中，本次升级不自动删除，也不转换成模型授权码。历史数据的存在不代表当前 Console 仍提供账号登录。

PG 不包含源码检出、构建缓存、文件日志、外部 secrets 和业务卷。JSON 使用文件锁；PG 使用固定会话 advisory lock，另保留本地目录锁。所有权失效取消 Manager 并禁止新的池连接获取，不能重连后继续写旧缓存。

动态资源共享不可用时可降级为本副本缓存，其他副本可能无法读取已学到的 URI；Manager 镜像在重启后不保留归属。启用 PG 任务存储时，首启连接或表检查失败会阻止启动，不能默默退回内存。运行后的存储故障不等于路由失效，但续查、归属写入与指标会失败。详细选择和故障处理见[运维与部署](operations.md)。

### 五类身份与凭据

1. **Console 准入**：受信入口直接开放管理能力。配置 `MANAGER_CONSOLE_TOKEN` 时强制检查 `X-MCP-Console-Token`；为空时应用不额外检查来源网段。管理网络限制由部署环境的反代、防火墙或网络策略负责。
2. **模型授权码**：Console 设置页签发，绑定完整 MCP ID、`deploy` / `publish` 和可选有效期，不在环境变量中配置。Manager `/mcp/management` 每次请求验证代码与权限；`MANAGER_MCP_ENABLED`、`MANAGER_MCP_WRITE_ENABLED` 默认均关闭。只持久化哈希，停用或删除阻止后续请求，不自动撤销已经提交的任务。
3. **业务 MCP 调用者**：Gateway 按原有配置验证 Token 并解析用户，三个业务入口不变。Console 的模拟 Token 仅通过专用调试头转交，模型授权码不参与业务用户解析。当前模拟 Token 可保存在浏览器偏好中，应按访问令牌管理。
4. **服务间身份**：独立控制凭据保护内部快照、资源镜像和受限能力探测；关闭用户认证不会关闭服务间认证，缺少内部凭据时拒绝请求。
5. **下游服务凭据**：平台连接 MCP、Git 或镜像仓库使用的凭据，不能替代最终用户身份。Gateway 注入的用户上下文和下游认证头应分别处理。

模型入口与 Gateway `/mcp` 业务入口位于不同服务。Console 管理 API 不向模型开放；须保持网络分离或独立入口限制，避免客户端直接访问受信管理 API 绕过模型授权码约束。

`secretRef` 在实际执行边界解析；Gateway 需要能解析快照引用，Manager 自己可读并不代表 Gateway 可读。通用 headers 与 stdio env 是逐字保存和注入的字段，不自动脱敏，不能把“采用 secretRef”理解成平台会替所有输入隐藏明文。操作与引用格式见[运维与部署](operations.md)。

平台生成的 SSH 私钥在 PG 部署密钥表保存，文件是受限镜像；JSON 后端依赖文件。数据库不是外部密钥服务，备份需按私钥保护。凭据不应进入日志或审计；密钥、数据库与业务卷分别恢复。

<a id="恢复与关闭"></a>

## 恢复与关闭

### Manager

启动顺序为取得所有权 → 配置与存储初始化 → Prepare 加载并校验持久状态、准备任务恢复及初始路由 → 开放 HTTP → Restore 连接远端、恢复部署、补齐注册与路由 → 启动任务队列。持久状态读取失败应终止启动，不能把空状态当作恢复成功。恢复期间认证、只读和健康接口可用，依赖运行态的管理写返回 503；HTTP 存活不代表恢复完成。

恢复没有接续旧进程栈：未启动构建重新入队，取消中的构建收敛为取消，正在执行的构建标记中断失败；流水线保留已产出镜像，部署阶段可从保存工件重试。取消/失败收尾由恢复流程继续。BuildKit 缓存可减少重跑成本，但旧 solve 会话和最终响应不能保证找回。

部署从保存的 runtime、镜像和修订恢复，显式 stopped 的记录不自动拉起。恢复有界并发，某个实例失败会记录并继续其他实例；取消要停止新操作并等待已开始工作退出。运行恢复失败与管理期望状态加载失败是不同边界，不能把前者变成删除记录或切换最新来源的理由。

关闭由 app 持有一次性收尾：取消并等待恢复，停止 HTTP 和本地进程，停止并等待持久任务与控制面退出，最后关闭数据库、释放所有权。调用者期限只限制等待，后台仍持有资源所有权；不能在任务尚未退出时先释放锁，让第二个 Manager 接管。源码入口为 [control/lifecycle.go](../apps/manager-go/internal/control/lifecycle.go) 和 [app/recovery.go](../apps/manager-go/internal/app/recovery.go)。

### Gateway

先开放健康监听，再同步应用 LKG 和连接控制面；没有完整有效快照时就绪失败。Close 先取消初始化/维护与快照工作、关闭新请求准入，再排空 HTTP、取消超时请求并等待路由代引用退出，最后关闭共享存储等依赖。下游 Session 与任务依赖必须存活到在途请求结束。

关闭调用超时可以用新期限再次等待；无 context 的依赖关闭由单一收尾任务拥有，不重复执行。registry 视图关闭只回收本视图资源，其他视图仍引用的连接不能提前关闭。具体引用计数与维护约束见 [Gateway 维护说明](../apps/gateway-go/MAINTENANCE.md)。

<a id="验证边界"></a>

## 验证边界

Go 测试按包和行为组织，`foo_test.go`、`foo_<场景>_test.go` 不要求与源码一一对应。契约、夹具和架构测试按用途命名，保留 `_test.go` 边界；生产代码不引用 testing/testfixture。依赖检查在 Manager `internal/architecture`、Gateway `internal/contracttest` 及 `scripts/check-go.mjs`。

来源固定、流水线交接和部署恢复已按调用链核对；Git 类型转换/路径逃逸与部署等待取消的行为回归见 [materialize_transitions_test.go](../apps/manager-go/internal/source/gitrepo/materialize_transitions_test.go) 和 [cancellation_test.go](../apps/manager-go/internal/deploy/cancellation_test.go)。相关 source、build、pipeline、deploy、runtime 包的测试、race 与 vet 已通过。全仓检查与部署验收仍需分别执行，不能把这些结果扩展成全部需求已满足。

Console 类型、构建和组件检查入口是 `npm run check --workspace @mcp-platform/console`；受控桌面/窄屏检查不代替真实托管验收，历史结果也不代表每次改动已重新验证。

以下仍需真实环境验收：PostgreSQL 迁移、所有权失联与重启恢复；Docker/Kubernetes 的构建、部署、PVC 和失败回滚；多 Gateway 副本的任务续查、排空及数据库故障。离线 SQL 夹具和假驱动不能证明这些环境行为。

大 Git 树导出/复制的取消响应尚未核验：HydrateBuildContext 接收 context，但 gitrepo 导出与物化接口不直接接收 context，不能宣称大树可及时取消。技术替代或拆包应先明确问题与可验证行为。
