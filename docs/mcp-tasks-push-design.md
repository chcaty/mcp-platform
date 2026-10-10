# MCP Tasks V2 状态推送设计方案（`notifications/tasks`）

本文是**平台侧**设计：让 Gateway 在任务状态变化时主动推给客户端，而不是让客户端一直
`tasks/get` 轮询。

配套阅读：[MCP Tasks V2 编写者指南](mcp-tasks-v2-guide.md)（下游怎么实现任务）、
[MCP 横向扩展](mcp-horizontal-scaling.md)（任务表与副本亲和）。

> **落点已定：Node 版 Gateway 已被删除，本文只能在 Go 版 Gateway（`apps/gateway-go`）上实现。**
> 正文与附录是按 **Node 版**（`apps/gateway/src/*`）写的落点分析，那些路径**已不存在**
> （需要查证请从 `backup/pre-ts-removal` 分支取）。截至 `4845c3c`，两个版本都**尚未**实现
> `notifications/tasks` 与 `subscriptions/listen`（都是零命中），因此本文描述的是**新增能力**、
> 不是既有行为的迁移。实现时请把正文里的每个 Node 落点映射到 `apps/gateway-go` 的对应文件
> （`internal/node/`、`internal/registry/`、`internal/store/`、`internal/routing/` 等）。

---

## 0. 结论先说

| 能力 | 现状 | 本方案 |
|---|---|---|
| `tasks/get` 轮询 | ✅ 已支持，是当前唯一生命周期 | 不动，继续作为兜底与降级路径 |
| `notifications/tasks` 推送 | ❌ 完全不支持 | P1+P2 实现 |

三条核心结论，先记住，后面所有设计都从这里推导：

1. **推送必须由 Gateway 自己承接，不能靠 SDK。** SDK 的 `subscriptions/listen` 过滤器
   schema 里没有 `taskIds` 字段，`ServerEvent` 总线也没有 task 变体。把带 `taskIds` 的
   listen 请求直接交给 SDK，会被**静默丢弃** taskIds —— 客户端拿到一个不含 taskIds 的
   ack，然后永远等不到通知。所以 Gateway 必须像今天拦截 `tasks/get` 那样，把带任务订阅
   的 listen 流截下来自己服务。
2. **命名别搞错层。** `notifications/tasks/status` 是 **V1（2025-11-25）** 词汇，SDK core
   里还留着这个 schema，但注释写得很清楚：*"2025-11-25 wire vocabulary with no SDK runtime;
   kept importable for interoperability only"*。**V2 的状态推送方法名是 `notifications/tasks`**，
   字段是 `ttlMs` / `pollIntervalMs` / `resultType`，不是 V1 的 `ttl` / `pollInterval`。
3. **多副本 MCP 场景下推送的前提是任务表。** 签名 task token（`TaskRoute`）里**不含
   `podId`**，副本归属只存在 `task_record.pod_id` 里。没开任务表时 Gateway 不知道任务在哪个
   MCP 副本上，watcher 只能碰运气走默认连接 → 推送在多副本下不可靠。规则：**多副本 MCP 必须
   `GATEWAY_TASK_STORE_ENABLED=true`，否则推送降级为仅轮询并在启动日志警告。**

推荐路径：**P0（长轮询，可选过渡）→ P1（单副本推送）→ P2（跨副本扇出）→ P3（完整语义打磨）。**
如果只想解决"轮询太频繁/延迟高"，P0 的性价比远高于 P1+P2；如果确实需要 `input_required`
（人在环路）这类语义，就必须走到 P2。

---

## 1. 现状与协议事实（都带证据）

### 1.1 当前的 Tasks 实现

- `tasks/get` / `tasks/update` / `tasks/cancel` 在 `apps/gateway/src/node.ts` 的
  `handleTaskRequest()` 里被拦截，**先于 SDK 解码器**处理。注释写明了原因：当前 SDK 仍把
  `tasks/get`/`tasks/cancel` 绑在 2025 形状上，且没有 `tasks/update` 的 codec。
- 对外 task id 是 HMAC 签名的路由令牌（`apps/gateway/src/task-routing.ts`），绑定用户、
  来源服务、发布集授权范围。
- 任务状态托管在 `task_record` 表（`packages/contracts/src/task-record.ts`），
  `TaskStore` 接口见 `apps/gateway/src/task-store.ts`。
- README 已明确：*"当前支持轮询生命周期，不转发可选的 `notifications/tasks` 订阅通知。"*

### 1.2 协议事实：V2 推送怎么走

V2 的推送**不是**服务端凭空发通知，而是挂在现代协议的 `subscriptions/listen` 长连接上
（该修订用 `subscriptions/listen` 取代了旧的 HTTP GET 端点与 `resources/subscribe`）：

```text
Client                                    Gateway
  │                                          │
  │ subscriptions/listen                     │
  │   notifications.taskIds = [t1, t2]  ────►│  校验：token 解码 + ACL + owner
  │                                          │
  │ ◄──── notifications/subscriptions/acknowledged
  │          notifications.taskIds = [t1]    │  只 ack 被接受的子集（t2 被拒）
  │                                          │
  │ ◄──── notifications/tasks  { status: "working", ... }      （周期/变化时）
  │ ◄──── notifications/tasks  { status: "input_required", inputRequests: {...} }
  │ ◄──── notifications/tasks  { status: "completed", result: {...} }
```

关键 schema（`@modelcontextprotocol/ext-tasks` `core/v2`）：

| 元素 | 形状 |
|---|---|
| 订阅过滤器 | `notifications.taskIds: string[]`（`TaskSubscriptionNotificationsV2Schema`） |
| 过滤器构造助手 | `contributeTaskFilterV2(filter, taskIds)` → `filter.notifications.taskIds` |
| 过滤器读取助手 | `readAcceptedTaskIdsV2(value)` —— 注意语义是 **accepted**（已接受） |
| 推送帧 | `TaskStatusNotificationV2Schema`，method 字面量 **`notifications/tasks`** |
| 状态取值 | `working` / `input_required` / `completed` / `failed` / `cancelled` |
| 帧内字段 | `taskId` / `status` / `createdAt` / `lastUpdatedAt` / `ttlMs` / `pollIntervalMs` /（终态）`result` 或 `error` |
| 扩展能力声明 | `TasksExtensionCapabilityV2Schema = strictObject({})` —— **空对象**，没有"支持推送"的子标志 |

最后一行很重要：**客户端无法从 capabilities 得知服务端会不会推送**，唯一表达渠道就是那条
ack。所以 ack 里出现 `taskIds` 本身就是"我会推"的信号。

### 1.3 为什么 SDK 现成能力接不住

三处硬缺口，逐一验证过：

| 缺口 | 证据 | 后果 |
|---|---|---|
| listen 过滤器无 task 维度 | `SubscriptionFilterSchema = z.object({ toolsListChanged, promptsListChanged, resourcesListChanged, resourceSubscriptions })`（`@modelcontextprotocol/core` `auth-CGP0BDVq.mjs:523`）。普通 `z.object` 会**剥掉未知键** | 客户端发的 `notifications.taskIds` 被丢弃，SDK 回 `notifications: {}` 的 ack |
| 事件总线无 task 变体 | `ServerEvent` 只有 4 种：`tools_list_changed` / `prompts_list_changed` / `resources_list_changed` / `resource_updated`；`ServerNotifier` 也只有对应 4 个方法 | 不能靠 `handler.notify.xxx()` 发任务帧 |
| SDK core 的 task 通知是废弃词汇 | `TaskStatusNotificationSchema` method = `notifications/tasks/status`，标注 *deprecated 2025-11-25 … no SDK runtime*；字段是 `ttl`/`pollInterval` | 若误用会产出**非 V2** 帧（字段名都不对），客户端 schema 校验失败 |

**结论**：task 维度必须 Gateway 自己实现。好消息是底层条件都具备：

- HTTP 层本来就是流式的：`sendWebResponse`（`apps/gateway/src/http-utils.ts:40`）用
  `pipeline(Readable.fromWeb(...), target)`，自带背压与客户端断连取消。长连接 SSE 能被正确
  管道出去，**不需要改传输层**。
- SDK 的 listen 路由器（`createMcpHandler` 持有）默认就在，且 *"Listen-class subscription
  streams are always served over SSE"*；SDK 还暴露了 `handler.bus`（`ServerEventBus`），文档明确
  允许 *"Multi-process deployments implement this interface over their own pub/sub"*。
- `pg` 已是 Gateway 依赖，跨副本扇出可以先上 Postgres `LISTEN/NOTIFY`，不必引 Redis。

### 1.4 V1 / V2 对照（避免踩错层）

| 维度 | V1（2025-11-25，SDK core 遗留） | V2（2026-07-28，ext-tasks `core/v2`，本平台采用） |
|---|---|---|
| 状态推送方法 | `notifications/tasks/status` | **`notifications/tasks`** |
| TTL 字段 | `ttl` | `ttlMs` |
| 轮询提示 | `pollInterval` | `pollIntervalMs` |
| 创建结果 | `{ task: {...} }` 包装 | `resultType: "task"` 平铺 |
| 网关支持 | ❌ 不实现 | ✅ 已实现（轮询） |

---

## 2. 目标与非目标

### 目标

1. 客户端订阅后，任务状态变化在 **秒级**（默认 ≤1s，可配）内推到客户端。
2. 客户端可以**只用轮询**也能工作：推送是增强，不是依赖。
3. 多副本（Gateway N 副本 × MCP M 副本）下语义正确：**同一任务集群内只被轮询一份**，通知
   能投递到持有客户端连接的那个副本。
4. 权限与生命安全：token 过期、ACL 撤销、任务 owner 变更都在推送路径上生效。
5. 任何一条推送路径故障都不影响 `tasks/get` 轮询与普通工具调用。

### 非目标（明确不做）

- ❌ 不实现 V1（`notifications/tasks/status`、`ttl`/`pollInterval`）—— 会污染 V2 帧形状。
- ❌ 不要求下游 MCP 做任何改动（不引入"下游回调网关"的新协议）。
- ❌ 不为推送引入 Redis / Kafka 等新基础设施。
- ❌ 不做推送的持久化投递保证（断线即丢，客户端靠重连 + 轮询补齐；符合 V2 语义）。
- ❌ 不改 `mcp_active_tasks` 的语义（HPA 信号保持"任务数"，与"有多少人在看"无关）。

---

## 3. 总体架构

三个新组件，都在 Gateway 进程内：

```text
                         ┌──────────────────────── Gateway 副本 X ────────────────────────┐
                         │                                                                │
  ① subscriptions/listen│  ┌──────────────────┐                                          │
  ──────────────────────►│  │ ListenRegistry    │  taskId → 本副本上的订阅流集合            │
                         │  │ (每副本内存)       │                                          │
                         │  └────────┬─────────┘                                          │
                         │           │ 有新订阅                                         │
                         │           ▼                                                  │
                         │  ┌──────────────────┐   ② 选举成功才轮询                        │
                         │  │ TaskWatcher      │──────────────► registry.rawRequest(         │
                         │  │ 每任务一个集群唯一 │   tasks/get    source, "tasks/get",        │
                         │  └────────┬─────────┘                {taskId}, podId)          │
                         │           │ 状态变化                                          │
                         │           ▼                                                  │
                         │  ③ updateStatus 落库（终态缓存 result）                          │
                         │           │                                                  │
                         │           ▼                                                  │
                         │  ┌──────────────────┐                                        │
                         │  │ FanoutBus         │──► pg NOTIFY  mcp_task_events           │
                         │  └──────────────────┘                                        │
                         └────────────────────────────────────────────────────────────────┘
                                            │
                    ┌───────────────────────┴────────────────────────┐
                    ▼                                                ▼
        Gateway 副本 X（LISTEN）                          Gateway 副本 Y（LISTEN）
        命中本地订阅 → 写 SSE 帧                          命中本地订阅 → 写 SSE 帧
```

职责划分：

| 组件 | 位置 | 职责 | 不做 |
|---|---|---|---|
| **ListenRegistry** | Gateway 进程内存 | 维护本副本上 `taskId → streams`、连接数/订阅数上限、心跳、断连清理 | 不跨副本、不持久化 |
| **TaskWatcher** | 每任务集群唯一（选举） | 轮询 owning MCP 副本的 `tasks/get`，检测状态变化，落库 | 不直接发给客户端 |
| **FanoutBus** | Postgres `LISTEN/NOTIFY` | 把"某任务状态变了"广播给所有 Gateway 副本 | 不传大 payload |

设计上刻意让**状态来源（Watcher）与投递（Fanout）解耦**：Watcher 只负责"发现变化"，投递由每个
副本各自完成。这样副本增减不影响正确性。

---

## 4. 分阶段实施

### P0 —— 长轮询（可选，1–2 天，独立价值）

不改协议、不新增通道：让 `tasks/get` 支持"挂起等待"。

- 请求带 `_meta["io.mcp-platform/wait-ms"]`（或约定参数），若任务非终态则挂起，直到状态变化、
  超时（上限 `GATEWAY_TASK_WAIT_MAX_MS`，默认 30s）或客户端断连。
- 变化检测复用现有 `handleTaskRequest` 的 store 读取；单副本用内存事件，多副本先做成"短间隔
  轮询 own pod"。
- **收益**：延迟从"客户端轮询间隔"降到"服务端挂起上限"，下游压力反而下降。
- **代价**：占用 Gateway 的挂起连接；需要与 admission/限流联动（挂起连接应计入容量）。

> 建议先做 P0 上线，它能验证"客户端到底多需要低延迟"，并为 P1 的 watcher 逻辑提供代码复用
> （挂起等待与 watcher 是同一套"状态变化检测"）。

### P1 —— 单副本推送（3–5 天）

- 拦截带 `notifications.taskIds` 的 `subscriptions/listen`，自建 SSE 响应。
- 实现 ListenRegistry + TaskWatcher（先只支持"订阅所在副本自己轮询"，即 watcher 不跨副本）。
- ack 先行，然后推 `notifications/tasks`。
- **验收**：单 Gateway + 单 MCP 副本下，客户端订阅后能在 ≤1s 收到 working→completed 的推送；
  不订阅时行为与今天**逐字节一致**。

### P2 —— 跨副本扇出（5–8 天，主体工作）

- `pg_try_advisory_lock` 选举集群唯一 watcher（见 §6.3）。
- `LISTEN/NOTIFY` 扇出 + 专用监听连接（见 §7）。
- 副本消失 / 任务表关闭 / 数据库不可达的降级路径。
- **验收**：3 Gateway 副本 × 3 MCP 副本，客户端连接落任意副本都能收到推送；同一任务的下游
  轮询量恒为 1 份/间隔。

### P3 —— 完整语义与打磨（3–5 天）

- `input_required` 帧（含 `inputRequests`）转发，与 `tasks/update` 应答闭环。
- 过期/超大 result 策略、指标、审计、限流打磨。
- 文档：更新 `docs/mcp-tasks-v2-guide.md`（告诉下游作者"推送不影响你的实现"）与 README。

**总工作量**：P1+P2+P3 约 12–18 人天；P0 单独 1–2 人天。

---

## 5. 拦截点设计

### 5.1 一个方法，一个位置

在 `apps/gateway/src/node.ts` 的 `serve()` 里，紧跟 `handleTaskRequest()` 之后加
`handleListenRequest()`，同样返回 `Response | undefined`：

```text
serve()
  ├─ /health, /metrics, /_download …（既有）
  ├─ handleTaskRequest()      ← tasks/get | update | cancel（既有）
  ├─ handleListenRequest()    ← 新增：subscriptions/listen（仅当含 taskIds）
  └─ this.handler.fetch()     ← 其余全部照旧交给 SDK
```

**只在 `notifications.taskIds` 非空时拦截。** 不带任务订阅的 listen 请求**原样交给 SDK**，
零回归风险 —— 现有资源/工具订阅行为完全不变。

代价：一个 listen 请求如果**同时**要任务和资源通知，网关接管整条流后，非任务维度也得自己服务。
做法是把这 4 类事件转成订阅 `handler.bus`（SDK 已把 `publish`/`subscribe` 暴露出来），
由网关统一过滤与投递。这是可控的（4 个变体，过滤逻辑简单），但**必须在 P1 明确写下这个取舍**；
如果实现成本超预期，退路是：混合请求里只 ack 任务维度、非任务维度回落到"不 ack"（客户端改用
`resources/subscribe` 旧路径或另开一条流）。

### 5.2 请求校验顺序

严格按下面顺序，任何一步失败都不得建立订阅：

1. `Accept` 必须包含 `text/event-stream`，否则 `406`（与 SDK 行为一致）。
2. 客户端必须声明 Tasks 扩展：`hasTaskClientCapabilityV2(params)`（复用 `node.ts` 现有写法，
   数据来自现代信封 `_meta["io.modelcontextprotocol/clientCapabilities"]`）。否则
   `InvalidRequest: MCP Tasks extension was not declared by the client`。
3. 网关侧 Tasks 必须启用（`taskTokens.enabled`），且至少一个下游声明了 Tasks 扩展
   （即今天的 `hasTasks` 判定）。否则不拦截，交回 SDK（SDK 会正常 ack 但不含 taskIds，
   客户端自然会退回轮询 —— **这个降级是安全的，要写成测试**）。
4. `readAcceptedTaskIdsV2(params)` 取 taskIds；逐个 `taskTokens.decode(id, user)`。
   抛 `InvalidTaskTokenError` 的（伪造/别人的/过期的）**丢弃该 id，不报错整条流**。
5. 对解码成功的：`isAllowed(grants, user, route.authorizationId, "call")`；开了任务表时再比对
   `record.ownerHash === taskOwnerHash(user)`（与 `handleTaskRequest` 同一套纵深防御）。
6. 数量上限：单流 taskIds ≤ `GATEWAY_TASK_LISTEN_MAX_TASKS`（默认 32）；超出的**截断**，
   ack 里如实反映。

### 5.3 ack 与帧写入

- 第一条帧必须是 `notifications/subscriptions/acknowledged`，`params.notifications.taskIds`
  = **被接受的子集**（`contributeTaskFilterV2` 构造）。若同一流也接非任务维度，一并如实 ack。
- 每条帧的 `_meta` 必须带 `"io.modelcontextprotocol/subscriptionId"` = listen 请求的 JSON-RPC id
  （`SUBSCRIPTION_ID_META_KEY` 的字面量就是它）。
- SSE 帧格式与 SDK 一致：`event: message\ndata: <json>\n\n`
  （`@modelcontextprotocol/server` 内部即此格式）。
- **心跳**：空闲超过 `GATEWAY_TASK_LISTEN_HEARTBEAT_MS`（默认 15s）写一帧 SSE 注释
  （`: keepalive`），防中间代理掐空闲连接。任务可能安静好几分钟，这一步不能省。

> ⚠️ 风险项：自己写 SSE 意味着复刻 SDK 的帧写入与 flush 行为。实现时应抽一个极小的
> `writeFrame` 工具并加**协议一致性测试**（用真 SDK 客户端连上来读帧），不要各写一份。

### 5.4 taskId 重写与结果处理

推送帧里的 `taskId` 必须是**外部签名 id**，绝不能泄露下游 id —— 与 `handleTaskRequest` 的
处理完全一致：

- 帧的 `taskId` = 该订阅的入参外部 id（watcher 是从它解码出下游 id 的）。
- `status === "completed"` 时：`rememberCompletedResources(...)` + `externalizeDownloadLinks(...)`
  （复用现有函数，保证推送与轮询拿到同样的签名下载链接）。
- 终态帧发出后，可以主动结束该 taskId 的订阅（省资源）；客户端重连再订阅也能立刻拿到缓存帧。

---

## 6. 状态来源：TaskWatcher 设计

### 6.1 为什么是"网关轮询 owning 副本"，而不是别的

| 方案 | 评价 |
|---|---|
| **网关侧轮询 owning 副本**（选定） | 复用既有 pod 亲和 + 任务表；下游**零改动**；集群内每任务只有 1 份轮询；天然适配副本缩容 |
| 保持下游 SSE 长连接 | ❌ 每任务一条长连接，跨副本无法迁移，副本重启即断，连接数不可控 |
| 下游主动回调网关 | ❌ 需要发明新协议面与鉴权，超出非目标 |
| 纯客户端触发（把 `tasks/get` 当作触发点） | ❌ 客户端不轮询时就没有变化检测 —— 恰好是推送要解决的场景。可作为**加速器**（轮询顺带发一帧），不作主路径 |

### 6.2 轮询细节

```text
watcher(task, podId):
  loop until terminal or expiresAt or no-subscribers:
    r = registry.rawRequest(sourceServerId, reqId, "tasks/get",
                            { taskId: downstreamTaskId, _meta: {...} }, /*taskCapability*/ true, podId)
    if r.status or r.lastUpdatedAt changed:
      updateStatus(store, ...)        # 终态时缓存 result
      fanout.publish(compact event)
    sleep(clamp(downstreamPollIntervalMs ?? GATEWAY_TASK_WATCH_INTERVAL_MS,
                GATEWAY_TASK_WATCH_INTERVAL_MIN_MS, max))
  finally:
    release election lock; drop watcher
```

- **节奏**：默认 `GATEWAY_TASK_WATCH_INTERVAL_MS=1000`；下游在创建结果/状态帧里给了
  `pollIntervalMs` 时**采纳但不低于下限**（`GATEWAY_TASK_WATCH_INTERVAL_MIN_MS=250`，避免下游
  写 0 把网关变成压测器）。
- **退避**：下游报错时指数退避到 `GATEWAY_TASK_WATCH_MAX_BACKOFF_MS`（默认 30s），连续失败
  达阈值就放弃 watcher 并让客户端退回轮询（发一帧 `statusMessage` 说明，或静默停止——见 §9）。
- **终止**：终态 / `expiresAt` 到期 / 本副本最后一个订阅者离开（且无其他副本订阅——见选举）。
- **绝不延长 TTL**：watcher 不得因为"还在被订阅"而修改 `expiresAt`。任务寿命只由创建时的
  `ttlMs` / `GATEWAY_TASK_TTL_MS` 决定。

### 6.3 集群唯一选举：Postgres advisory lock（不新增 DDL）

**这是本方案最重要的一个取舍：不往 `task_record` 加列。**

`TaskStore` 是契约、`taskRecordStatements()` 的 DDL 由 **Manager 作为唯一迁移属主**执行，
给任务表加 `watch_lease_*` 列意味着动契约 + Manager 迁移 + 两个后端实现，成本与回归面都不小。
而会话级 advisory lock 天然满足需求：

```sql
SELECT pg_try_advisory_lock(hashtextextended($1, 0));   -- $1 = task_id || '\0' || source_server_id
```

- 64 位键（`hashtextextended`，PG 11+），碰撞概率可忽略；不用 32 位 `hashtext`。
- **会话级、断连自动释放** → watcher 进程崩溃/副本被杀，锁自动放掉，别的副本能接管。这正是
  我们想要的崩溃安全，不需要额外的租约超时逻辑。
- 一条**专用连接**可以同时持有多个 advisory lock（同一 session 多次 `pg_try_advisory_lock`），
  所以整个副本只需要一条"选举连接"。
- 拿不到锁 ≠ 不投递：拿不到只是**不当 watcher**，通知仍然通过 `LISTEN` 到达并投递给本地客户端。
  职责天然分离。

实现要求：选举连接必须是**独立 `Client`**（不能从 `Pool` 借，Pool 默认 `max: 2`，
`apps/gateway/src/postgres-task-store.ts` 里 `maxConnections ?? 2`），带断线重连与
`application_name` 以便运维识别。重连后必须重新获取所有仍需要的锁（否则任务会静默失去 watcher
—— 要写成测试）。

**触发时机**：某副本新增一个 taskId 订阅时，尝试为它拿锁；拿到就起 watcher。本地订阅清空时，
若仍未拿到锁则无需处理；若自己就是 watcher，先查集群是否还有该任务的订阅（通过 `LISTEN` 的
**订阅公告**或直接看 store）—— 简化实现：**watcher 一旦启动就跑到终态**，不做"没人听就停"的
优化（任务通常几秒到几分钟，优化收益小、竞态复杂度高）。这个取舍要写进代码注释。

### 6.4 没有任务表时怎么办

| 场景 | 行为 |
|---|---|
| 单 Gateway + 单 MCP 副本 + 任务表关 | ✅ 推送可用：watcher 走默认连接即可，选举退化为进程内 `Set` |
| 多 Gateway 副本 + 任务表关 | ⚠️ **启动警告 + 推送降级为纯轮询**：无 `pod_id` 无法可靠回源，且无 `LISTEN` 无法跨副本。与现有"任务状态退化为进程内存"的警告同一风格 |
| 多副本 MCP + 任务表关 | ⚠️ 同上；轮询本身今天就已经会随机失败（`docs/k8s-postgres-deployment.md` 有记载） |

---

## 7. 跨副本扇出

### 7.1 通道与载荷

```text
NOTIFY mcp_task_events, '<compact json>'
```

载荷是**指针，不是结果**。这是刻意的：

- Postgres `NOTIFY` 载荷上限约 **8000 字节**，大 result 塞不进去；塞了还会把广播放大 N 倍。
- 结果已经缓存在 `task_record.result` 里（终态才写），接收副本**读库取 result** 即可，
  顺便复用 `externalizeDownloadLinks`。

载荷字段（约 200 字节）：

```json
{ "v": 1, "taskId": "<downstream id>", "source": "<serverId>",
  "owner": "<owner_hash 前 8 字节 hex>", "status": "completed",
  "updatedAt": "2026-…", "revision": 42 }
```

- `owner` 让接收副本在**读库前**就能过滤掉自己不可能有的订阅（减少无谓查询），真正校验仍以
  库里的 `owner_hash` 为准。
- `revision`（每次状态变更自增，或直接用 `updatedAt`）用于**去重与乱序保护**：接收副本记录
  每个 taskId 已投递的 revision，只投递更新的，避免 NOTIFY 重放导致重复帧。
- `source` + `taskId` 是 `task_record` 的主键，接收副本据此 `get()`。

### 7.2 接收侧流程

```text
LISTEN mcp_task_events
  → parse payload（解析失败只记日志，不影响连接）
  → 本地订阅表里有没有这个 taskId？（没有就丢弃，零成本）
  → owner_hash / ACL / token 过期重新校验（§8）
  → 若终态：store.get() 取 result → externalizeDownloadLinks
  → 组装 notifications/tasks 帧（taskId 换回外部签名 id）→ 写 SSE
```

### 7.3 超大 result 的处理

V2 的 completed 帧里 `result` 是**必填**（`TaskStatusNotificationParamsV2Schema` 的 completed
分支 `result` 非 optional）。所以"省略 result 只发状态"是**不合规**的。策略：

- 默认推完整结果；设 `GATEWAY_TASK_PUSH_MAX_RESULT_BYTES`（默认 1 MiB）作为**流侧保护**。
- 超过上限时**不推终态帧**（只推 `working`/`input_required` 等中间态），并在流上记录一次
  非致命日志 + 指标 `mcp_task_push_skipped_total`。客户端依赖 `pollIntervalMs` 轮询拿到结果。
  **绝不能**发一个 result 被截断或被省略的 completed 帧 —— 那会让客户端 schema 校验失败或拿到
  错误结果。
- 这个降级必须写进 `docs/mcp-tasks-v2-guide.md`：**结果特别大的 MCP 应假设客户端可能收不到
  终态推送**，`ttlMs` 要给足。

### 7.4 为什么不用 NOTIFY 传结果

补充一句免得后人"优化"：即使结果小于 8000 字节也不传，因为 (a) 会让广播体积随订阅者数放大，
(b) 绕过 `externalizeDownloadLinks` 会**泄露容器内 URL**，(c) 接收副本本来就要读库做
owner/ACL 校验。指针 + 读库是唯一安全形态。

---

## 8. 安全与生命周期

长连接会**活过**一次请求的鉴权上下文，这是推送与轮询最大的安全差异，必须显式处理：

| 风险 | 处理 |
|---|---|
| JWT 在流存活期间过期 | 每次投递前检查 `user.expiresAt`；已过期 → 关闭流（记审计）。客户端重连即重新鉴权 |
| ACL 被撤销（控制面下发了新快照） | 每次投递前对 `route.authorizationId` 重跑 `isAllowed(this.document.grants, …)`；失败 → 丢弃该帧，连续失败则关闭该 taskId 的订阅 |
| 别人的 taskId 探测 | 订阅时 `taskTokens.decode(id, user)` 失败即丢弃；开了任务表再比对 `ownerHash` 纵深防御 |
| 客户端伪造 taskIds 造成枚举 | 只 ack 被接受的子集；**未接受的 id 不出现在 ack**，也不产生任何可观测差异（不给 oracle） |
| 订阅越权拿到发布集任务 | `route.authorizationId` 的 `call` 权限检查覆盖发布集虚拟 id `publication:<id>`，与现有路径一致 |
| 大 payload DoS | 单流 taskIds 上限、结果大小上限（§7.3）、单副本流数上限（§9） |

**审计**：`task.listen`（流打开，记 user/订阅数量/accepted 子集）、`task.listen.closed`
（关闭原因：客户端断连/过期/ACL 撤销/错误）。**不为每一条正常投递写审计行**（会把审计表打爆），
但**投递被 ACL 拒绝时必须写**——与现有"authorization failure 是运维最需要的记录"的取舍一致。

---

## 9. 限流、背压与降级

### 9.1 上限与默认值

| 配置 | 默认 | 作用 |
|---|---|---|
| `GATEWAY_TASK_PUSH_ENABLED` | `false` | 总开关，默认关闭（与 `GATEWAY_TASK_STORE_ENABLED` 同一风格） |
| `GATEWAY_TASK_LISTEN_MAX_STREAMS` | `200` | 单副本同时打开的 listen 流上限，超出 `503` + `Retry-After` |
| `GATEWAY_TASK_LISTEN_MAX_STREAMS_PER_USER` | `8` | 防止单用户占满流 |
| `GATEWAY_TASK_LISTEN_MAX_TASKS` | `32` | 单流订阅的 taskId 数，超出截断 |
| `GATEWAY_TASK_LISTEN_HEARTBEAT_MS` | `15000` | SSE keepalive 间隔 |
| `GATEWAY_TASK_WATCH_INTERVAL_MS` | `1000` | 下游轮询间隔 |
| `GATEWAY_TASK_WATCH_INTERVAL_MIN_MS` | `250` | 采纳下游 `pollIntervalMs` 时的下限 |
| `GATEWAY_TASK_WATCH_MAX_BACKOFF_MS` | `30000` | 轮询失败退避上限 |
| `GATEWAY_TASK_WATCH_MAX_PER_REPLICA` | `500` | 单副本 watcher 上限，超出不再当选（客户端退回轮询） |
| `GATEWAY_TASK_PUSH_MAX_RESULT_BYTES` | `1048576` | 超过则不推终态帧（§7.3） |

命名沿用现有 `GATEWAY_TASK_*` 前缀（见 `.env.example`），文档与注释风格对齐。

### 9.2 降级矩阵

| 故障 | 行为 | 客户端感受 |
|---|---|---|
| 推送总开关关 | 不拦截 listen，SDK 正常 ack（不含 taskIds） | 自动退回轮询，无错误 |
| 任务表关 + 多 Gateway 副本 | 启动警告；不建立跨副本订阅 | 退回轮询 |
| 数据库不可达 | watcher 与扇出停摆；`tasks/get` **完全不受影响**（既有 best-effort 策略） | 推送暂停，轮询照常 |
| 选举连接断开 | 自动重连并重新抢锁；期间该任务可能短暂无 watcher | 推送延迟增大 |
| MCP 副本消失 | 现有 `sweepTaskOrphans` / `podId` 不可达路径把任务标 `failed`（既有逻辑）；watcher 需要**额外发一帧 failed** | 收到明确的终态 failed |
| 下游连续报错 | 退避到上限；超阈值放弃 watcher | 退回轮询 |
| 结果超大 | 不推终态帧 | 退回轮询 |
| SSE 客户端断连 | `pipeline` 触发取消（`http-utils.ts` 已有），清理订阅与（若无他人订阅）watcher | 重连重订阅 |
| DB 写入失败 | 沿用"best-effort，绝不成为 readiness 依赖"的既有策略 | 推送可能丢，轮询可能回源 |

**铁律**：推送链路上的任何故障都**不得**让 `tasks/get`、`tools/call`、`/health/ready` 受影响。
这与 `PostgresTaskStore` 头部注释声明的失败策略一致。

---

## 10. 与现有机制的关系

| 机制 | 影响 | 说明 |
|---|---|---|
| HPA `mcp_active_tasks`（`apps/gateway/src/metrics.ts`） | **无影响** | 该指标读 `countActiveByServer()`，只关心 `status='working'` 的行数。推送不新增行、不延长 TTL |
| 准入控制 `admitCall` | **不计入** | watcher 走 `registry.rawRequest`（与今天的任务轮询同一路径），不经过同步调用分摊与准入计数。需在文档中说明：**watcher 的下游负载不被 HPA/准入感知**，所以轮询间隔要有下限 |
| 副本缩容排空 | 复用既有 | `podId` 不可达 → 标 `failed`（既有）+ watcher 发终态帧（新增） |
| `sweepTaskOrphans` | **需扩展** | 它把行改成 `failed` 后，必须**同时发一帧通知**，否则订阅者要等下一次轮询才知道 |
| 任务 TTL / `cleanup()` | 无影响 | 过期即删；订阅侧在 `expiresAt` 到期时关闭该 taskId 的订阅 |
| 下载链接外部化 | **必须复用** | 推送帧与轮询响应必须产出同样的签名链接，否则出现"轮询能下、推送不能下"的诡异现象 |
| 学习资源（learned resources） | **必须复用** | 终态帧要调 `rememberCompletedResources`，否则推送路径产生的 `resource_link` 无法被后续 `resources/read` 解析 |
| `GATEWAY_SPREAD_STATELESS_CALLS` | 无影响 | watcher 属于任务亲和路径，不受无状态分摊影响 |

---

## 11. 测试计划

**单元**

- `ListenRegistry`：订阅/退订、上限、心跳、断连清理、同一 taskId 多流。
- 过滤器：`contributeTaskFilterV2` / `readAcceptedTaskIdsV2` 的接受子集语义；**未接受的 id
  绝不出现在 ack**。
- 帧构造：completed 帧必含 `result`；字段是 `ttlMs`/`pollIntervalMs`（**不是** `ttl`/`pollInterval`）；
  `_meta` 带 `subscriptionId`。
- 选举：拿不到锁时不当 watcher 但仍投递；连接重连后重新抢锁。
- 去重：同一 revision 的 NOTIFY 重放只投递一次。

**集成（Postgres）**

- 多副本扇出：副本 A 持有订阅、副本 B 当 watcher，A 收到帧。
- 大 result：超过阈值时不发终态帧，且**不发**残缺帧。
- 任务表关闭：警告 + 退回轮询；`tasks/get` 行为不变。

**端到端（多副本 + 真 MCP）**

- 3 Gateway × 3 MCP，任务在任意副本创建、客户端连任意副本，推送都到。
- 副本缩容：订阅者收到 `failed` 终态帧。
- 客户端断线重连：重新订阅后立刻拿到缓存终态帧。
- **下游轮询量恒为 1 份/间隔**（用假 MCP 计数断言）—— 这是 P2 的核心验收。

**不回归（必须逐条断言）**

- 不带 `taskIds` 的 `subscriptions/listen` **原样走 SDK**，行为与改动前逐字节一致。
- `GATEWAY_TASK_PUSH_ENABLED=false` 时，listen 请求完全走老路径。
- `tasks/get`/`update`/`cancel` 与 `tools/call` 全部既有测试继续通过
  （今天 `apps/gateway/tests/registry-tasks.test.ts` + `gateway-node.test.ts` 共 39 项）。
- `/health/ready` 在数据库不可达时**仍然 ready**。

---

## 12. 风险与开放问题

| 风险 | 等级 | 缓解 |
|---|---|---|
| 自写 SSE 帧与 SDK 不一致 | 中 | 抽出单一 `writeFrame`；用真 SDK 客户端做一致性测试；对齐 `event: message\ndata: …\n\n` |
| 混合维度 listen（任务+资源）需自服务非任务维度 | 中 | P1 明确取舍；退路是混合请求只 ack 任务维度 |
| 每个新 taskId 都起 watcher，可能放大下游负载 | 中 | 集群唯一选举 + 单副本上限 + 间隔下限 |
| 上游 SDK 未来支持 task 过滤器，可能与自研实现冲突 | 低 | 拦截只在 `taskIds` 非空时生效；SDK 支持后可整段删除自研路径 |
| NOTIFY 载荷/投递不保证（无订阅者时丢弃） | 低 | 指针语义 + 客户端轮询兜底；断线本就不保证投递 |
| watcher 生命周期与 `sweepTaskOrphans` 竞争 | 低 | 两者都写 `updateStatus`，以库为准；发帧按 revision 去重 |

**待验证的假设（P1 第一天就做）**

1. 今天的 Gateway 是否已经能把一条 `subscriptions/listen` 正常交给 SDK 并 ack（即 SDK listen
   路径在网关现有 capabilities 下可达）。若不可达，顺手修掉——这对承载任务订阅是前置条件。
2. 网关现有 capabilities 是否需要为 listen 额外声明什么；现代修订下是否由 SDK 默认服务。
3. `handler.bus` 在多请求共用同一 handler 实例时的行为（`node.ts` 中 `this.handler` 只创建一次）。

---

## 13. 决策记录（ADR 摘要）

| # | 决策 | 理由 | 被否方案 |
|---|---|---|---|
| 1 | 任务推送由 Gateway 自行拦截 listen 实现 | SDK 过滤器无 `taskIds`、总线无 task 变体，交出去会静默失效 | 等 SDK / 只用 `handler.notify` |
| 2 | 状态来源 = 网关轮询 owning 副本 | 下游零改动、复用 pod 亲和、集群内 1 份轮询 | 保持下游 SSE 长连接；下游回调 |
| 3 | 扇出用 Postgres `LISTEN/NOTIFY` | `pg` 已是依赖，不引新基础设施 | Redis pub/sub |
| 4 | 选举用 advisory lock，不加列 | 免动契约与 Manager 迁移；会话级锁天然崩溃安全 | `task_record` 加 `watch_lease_*` 列 |
| 5 | NOTIFY 传指针、结果读库 | 8000 字节限制；避免绕过链接外部化；接收端本就要校验 | 载荷里带 result |
| 6 | 只在含 `taskIds` 时拦截 | 零回归：今天所有 listen 流量行为不变 | 全量接管 listen |
| 7 | 推送是增强，轮询永远保留 | 满足"任何故障都不影响 `tasks/get`" | 用推送取代轮询 |
| 8 | 实现 V2 方法 `notifications/tasks` | V2 是平台既定目标，字段为 `ttlMs`/`pollIntervalMs` | 复用 SDK 的 V1 `notifications/tasks/status` |

---

## 附：本文涉及的主要代码位置

| 位置 | 用途 |
|---|---|
| `apps/gateway/src/node.ts` | `serve()` / `handleTaskRequest()`（新增 `handleListenRequest` 的落点）；`handleTaskRequest` 内 `record.podId` 回源逻辑；`sweepTaskOrphans()` |
| `apps/gateway/src/gateway.ts` | `createGateway()`（capabilities、`tools/call` 建任务、taskId 重写）、`externalizeDownloadLinks` / `rememberCompletedResources` 调用点 |
| `apps/gateway/src/registry.ts` | `rawRequest()`（watcher 的下游调用入口）；现代协议信封与 `Mcp-Name` 头镜像 |
| `apps/gateway/src/task-routing.ts` | `TaskTokenCodec`、`taskOwnerHash`（订阅校验与 owner 比对） |
| `apps/gateway/src/task-store.ts` / `postgres-task-store.ts` | `TaskStore` 接口、`updateStatus`、专用选举/监听连接 |
| `apps/gateway/src/http-utils.ts` | `sendWebResponse()` 的流式管道与断连取消（SSE 可达性的基础） |
| `apps/gateway/src/metrics.ts` | `mcp_active_tasks`（受影响的边界）；新增推送指标 |
| `packages/contracts/src/task-record.ts` | `TaskRecord` 字段、`taskRecordStatements()` DDL（本方案**不改**） |