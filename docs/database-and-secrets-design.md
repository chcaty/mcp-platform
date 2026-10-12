# 状态与密钥边界

本文定义 Manager + Gateway 两角色架构下的持久化边界。Manager 在单进程内同时承担控制面与执行面，
并托管管理 UI；Gateway 是可多副本的 MCP 数据面。

## 原则

- Manager 是期望状态、构建记录和部署记录的唯一写入者。
- Gateway 不读取 Manager 的私有状态文档，也不与 Manager 共享卷。双方各自用独立连接访问的
  共享表包括动态资源归属 `mcp_platform.learned_resource`、可选的跨副本任务状态
  `mcp_platform.task_record`，以及按天分区的审计日志 `mcp_platform.audit_event`。
- Manager 的执行面只维护其管辖运行目标的实际状态，不写其他来源的表。
- Console 不持久化平台业务状态。
- 数据库存状态和密钥引用；凭据明文由独立 secrets 后端保存。
- 子进程必须使用文件时，只生成最小权限、短生命周期的私有临时文件。

## Manager 状态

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

## Gateway 共享状态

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

## 审计日志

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

## 服务间认证

用户认证（`AUTH_MODE`）与服务间认证是分开的：

- `GATEWAY_CONTROL_TOKEN` 保护 `/internal/snapshot` 与 `/internal/learned-resources`，并授权 Manager 对 Gateway 做只读 MCP 能力探测。
- 它始终启用：未配置时请求被拒绝（fail-closed），比较是常量时间的；生产环境缺少它时 Manager
  拒绝启动，Compose/Helm 也会直接报错。
- `AUTH_MODE=none`（纯内网）只关闭用户认证，不会关闭它。

## Gateway 状态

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

## 密钥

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

## Kubernetes 挂载

- Manager：挂载自身持久状态、Catalog 扫描 checkout、构建 checkout/cache、registry 凭据、
  Git 凭据，以及运行时驱动所需的权限（Docker socket 或短期 projected Kubernetes token）。
- Gateway：仅挂载节点私有状态及其需要解析的下游密钥；不挂载 Manager PVC。
- 管理 UI：静态产物内嵌在 Manager 镜像中，无需业务状态卷。

数据库迁移、密钥轮换和备份恢复均应在所属服务边界内完成，不能以共享数据库表、共享目录或
跨服务源码引用作为兼容通道。
