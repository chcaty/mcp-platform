# MCP Tasks V2 编写者指南

本文面向**写 MCP 的人**。平台运维视角（多副本、HPA、任务表）见
[MCP 横向扩展](mcp-horizontal-scaling.md)。

当前 Gateway 支持 Tasks 轮询生命周期和 `notifications/tasks` 状态推送。推送是客户端可选的
订阅方式，`tasks/get` 继续用于断线后的状态补齐；两种生产拓扑的验收状态见[需求基线](requirements.md)。

结论先说：**你只需要实现 3 个方法，不需要知道平台跑几个副本。**
不需要 Redis/PostgreSQL 客户端、不需要 Prometheus 指标、不需要多副本协调、不需要自己实现
graceful shutdown。任务状态由 Gateway 托管。

## 1. 什么时候需要 Tasks V2

工具调用在几秒内就能返回时，用普通的同步 `tools/call` 就够了，**不要**引入任务：客户端要为此多做
一轮轮询。

只有下面这些情况才值得改成任务：

- 单次调用要几十秒到几十分钟（打包、导出、批量转换、长流程审批）；
- 客户端需要中途查询进度或取消；
- 结果太大，不适合放在一次响应里。

## 2. 最小实现

```typescript
import crypto from "node:crypto";

// 1) tools/call：同步启动后台任务，立刻返回 working
server.setRequestHandler(CallToolRequestSchema, async (request) => {
  const taskId = crypto.randomUUID();
  startBackgroundTask(taskId, request.params.arguments);
  return {
    resultType: "task",
    taskId,
    status: "working",
    createdAt: new Date().toISOString(),
    ttlMs: 600_000,          // 可选：这个任务最多活 10 分钟
  };
});

// 2) tasks/get：查询状态（平台会把它路由回创建任务的那个副本）
server.setRequestHandler(GetTaskRequestV2Schema, async (request) => {
  const task = tasks.get(request.params.taskId);
  if (!task) throw new Error("Task not found");
  return {
    taskId: request.params.taskId,
    status: task.status,                  // "working" | "input_required" | "completed" | "failed" | "cancelled"
    lastUpdatedAt: new Date().toISOString(),
    ...(task.status === "completed"
      ? { result: { content: [{ type: "text", text: task.output }] } }
      : {}),
    ...(task.status === "failed" ? { error: task.error } : {}),
  };
});

// 3) tasks/cancel：可选，但强烈建议实现
server.setRequestHandler(CancelTaskRequestV2Schema, async (request) => {
  cancelLocalTask(request.params.taskId);
  return { taskId: request.params.taskId, status: "cancelled" };
});
```

要点：

- **进程内存就够了。** 任务状态归创建它的那个副本所有，平台会把后续请求送回同一个副本。
  不要为了「多副本」自己接一个共享存储——那是平台的事。
- **状态词用扩展定义的那五个**：`working` / `input_required` / `completed` / `failed` / `cancelled`
  （英式双写 l）。平台只发这一个拼写，也按它判断任务是否终结。
- **`tasks/cancel` 的应答两种都可以**：返回带 `status: "cancelled"` 的任务对象，或返回 SEP-2322 的
  `{ resultType: "complete" }` 确认——平台两种都认，并据此把任务记为终结。若只回确认而不带状态，
  平台自己写入 `cancelled`；否则这条任务会一直算作「进行中」，直到 TTL 或孤儿清扫。
- 历史兼容：平台自己早期发过的美式拼写 `canceled` 仍被**接受**（读取时归一化为 `cancelled`），
  但新实现请直接用 `cancelled`。
- **`tasks/get` 必须返回当前状态**，不要阻塞等待任务结束：Gateway 的订阅流也用它观察状态。
- **声明 `ttlMs`**（可选）：告诉平台这个任务最多活多久。不声明时平台用
  `GATEWAY_TASK_TTL_MS`（默认 1 小时）。超时后平台会清理记录。
- **能力协商**：在 server capabilities 里声明 Tasks 扩展，平台才会走任务路径。
- 平台会注入标准用户上下文（`params._meta["com.mcp-platform/user-context"]`），与同步调用一致。

## 3. 平台为你做了什么

| 事情 | 谁做 |
|---|---|
| 把 `tools/call` 路由到某个副本并记住是哪个 | Gateway |
| 之后每次 `tasks/get/update/cancel` 回到同一个副本 | Gateway（按 `task_record.pod_id`） |
| 对外隐藏内部 task id（换成 HMAC 签名的、绑定用户与授权范围的外部 id） | Gateway |
| 校验调用者、重新执行 ACL | Gateway |
| 把容器内 `resource_link` 换成长效的签名下载链接 | Gateway |
| 副本被缩容时把它未完成的任务标记为失败 | Gateway |
| 按活跃任务数扩缩副本 | Manager + HPA |

对你不可见的后果：

- **不要在多个副本间共享任务状态**，也不需要 `sticky session`。
- **但也不要把「跨调用的会话状态」放在进程内存里。** 不创建任务的同步 `tools/call` 会被平台
  按最空闲副本**分摊**（`GATEWAY_SPREAD_STATELESS_CALLS`，默认开启）：先 `start_session` 再按
  会话 id 调用这种写法，第二次调用可能落到另一个副本。把这类状态放到 MCP 外部的存储里，
  或让运维设 `GATEWAY_SPREAD_STATELESS_CALLS=false`。
- **任务只在持有它的副本存活期间有效。** 副本被删除后，它的任务会被标记为 failed；客户端需要重新
  发起。想减少这种情况就调大 `terminationGracePeriodSeconds`，或让任务尽快完成。
- 单副本部署（默认）时这些机制全部退化为你今天熟悉的行为。

## 4. 多副本下的任务生命周期

```text
tools/call ──► 副本 A 创建任务，返回 { taskId: "working" }
                  │
                  └─► Gateway 记录 task_record(pod_id = A)

tasks/get ───► 任意 Gateway 副本 ──► 查表 → pod_id = A ──► 回源 A ──► { status }
tasks/cancel ─► 同上                                    ──► 回源 A ──► { status: "cancelled" }

A 缩容：先标 draining（不再接新任务，继续跑完手上的），
        A 真正退出后，它仍为 working 的任务被标记为 failed。
```

对你的实现的含义只有一条：**同一个 taskId 的 `tasks/get` 必须幂等且可重复调用**，因为在任务完成
之前平台会反复回源。

## 5. 部署多副本

你的 mcp.yaml 里加上：

```yaml
runtime:
  replicas: 3
```

平台会自动：发现 3 个 Pod、把它们的 IP 下发到 Gateway、在创建任务时挑最闲的一个、缩容时优雅排空。
你不需要改任何代码。

前提是平台运维已打开任务表（`GATEWAY_TASK_STORE_ENABLED=true`）；否则任务无法跨 Gateway 副本续查，
平台会在启动日志里警告。

## 6. 客户端订阅状态

客户端可在 `MCP-Protocol-Version: 2026-07-28` 的 Streamable HTTP 请求中发送
`subscriptions/listen`，并在该请求的 `_meta` 中声明 Tasks 扩展。例如：

```json
{
  "jsonrpc": "2.0",
  "id": "listen-1",
  "method": "subscriptions/listen",
  "params": {
    "notifications": { "taskIds": ["从 tools/call 得到的外部 task ID"] },
    "_meta": {
      "io.modelcontextprotocol/protocolVersion": "2026-07-28",
      "io.modelcontextprotocol/clientCapabilities": {
        "extensions": { "io.modelcontextprotocol/tasks": {} }
      }
    }
  }
}
```

请求还需包含 `Mcp-Method: subscriptions/listen` 与 `Accept: text/event-stream`。Gateway 会先校验
每个 task ID 的签名、用户、入口范围和调用权限；任一个无权访问时，整条订阅被拒绝，不会先确认
其他任务。成功后第一帧是 `notifications/subscriptions/acknowledged`，其中的
`params.notifications.taskIds` 是接受的 ID；随后发送当前完整状态，以及状态变化时的
`notifications/tasks`。通知使用外部 task ID，状态内容与 `tasks/get` 相同，省略仅属于查询应答的
`resultType`，并带有 `_meta["io.modelcontextprotocol/subscriptionId"]`。

一条流最多订阅 8 个任务；每个 Gateway 副本最多同时持有 64 条任务流。Gateway 遵循下游返回的
`pollIntervalMs`，最短每 2 秒检查一次。流最长保留 2 分钟；平台关闭或权限策略更新时也会结束，
客户端可按需重新订阅。混合订阅只确认 task ID 维度；其他通知请另开一条订阅流。断线、流结束
或未收到确认时，用 `tasks/get` 读取最新状态，避免依赖推送的可靠投递。

下游 MCP 无需实现订阅端点；继续正确实现 `tasks/get` 即可。

启用 Gateway `/metrics` 后，可观察本副本的 `mcp_task_listen_active`、
`mcp_task_listen_reads_total`、`mcp_task_listen_read_errors_total` 和
`mcp_task_listen_rejected_total`。先看读取速率、错误和流数是否接近上限，
再决定是否为高负载部署引入状态变更通知；跨副本状态仍需共享存储作为恢复依据。

## 7. 排查

| 现象 | 多半是 |
|---|---|
| `tasks/get` 报 `Invalid MCP task request` / `MCP Tasks extension was not declared by the client` | 请求不符合 V2 schema，或客户端没在 capabilities 里声明 Tasks 扩展（服务端同样要在 capabilities 里声明，`tools/call` 的 create-task 结果才会被平台识别）|
| 单副本正常，多副本后部分查询失败 | 平台没开任务表。让运维确认 `GATEWAY_TASK_STORE_ENABLED` 与数据库配置 |
| 任务在缩容后变成 failed | 预期行为：副本退出了。让任务更快完成，或调大 `terminationGracePeriodSeconds` |
| 结果里的下载链接失效 | 用 `resource_link` 返回文件，平台会替换成签名链接；不要把绝对路径或容器内 URL 写进文本 |
