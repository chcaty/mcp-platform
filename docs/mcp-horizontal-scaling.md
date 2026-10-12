# MCP 横向扩展：多副本、Pod 级任务路由与自动伸缩

本文面向**平台运维**。MCP 作者只需要实现 Tasks V2 协议，见
[MCP Tasks V2 编写者指南](mcp-tasks-v2-guide.md)。

平台把「一个 MCP 跑几个副本、请求发给哪个副本、任务状态放在哪、什么时候扩容」全部托管：
未配置任何新字段的 MCP 与历史行为完全一致（1 副本、不经任务表、无 HPA）。

## 1. 它解决什么问题

单副本时，一个 MCP 进程的内存就是任务状态，`tasks/get` 随便落到哪台 Gateway 都能回到那唯一的
MCP。多副本后有两件事会坏掉：

1. 任务在副本 A 的内存里，而 `tasks/get` 被 Gateway 发给了副本 B → 查不到。
2. 扩缩容时副本被删掉，它手上的任务无人知晓 → 调用方永远轮询，自动伸缩看到的积压也永远降不下来。

平台的答案是：**Gateway 先记住任务创建在哪个 Pod，之后按 Pod 路由；Pod 消失时统一结清它的任务。**

```text
Client ──tools/call──► Gateway ──► Pod A ──► { taskId: "working" }
                          │
                          └─► task_record: taskId → pod_id = A

Client ──tasks/get ───► Gateway（任意副本）
                          │  查 task_record → pod_id = A
                          └─► 回源 Pod A ──► { status: "completed" }
```

## 2. 打开它

三个开关，全部默认关闭（另有一条**默认打开**的同步调用分摊，见下面「默认就打开的开关」——它不需要
配置，但升级时会改变行为）。

| 目的 | 需要设置的项 |
|---|---|
| MCP 多副本 | mcp.yaml 的 `runtime.replicas`，或平台级 `MCP_DEFAULT_REPLICAS` |
| 跨副本任务续查（**多副本的前提**） | `gateway.taskStore.enabled=true` + 共享数据库 |
| 按活跃任务自动扩缩 | `gateway.metrics.enabled=true` + `runtime.autoscaling.enabled=true` + Prometheus Adapter |
| 过载保护（可选） | `gateway.admission.mode=observe`（先观测）→ `enforce`；见 §6 |
| 孤儿任务收尾（任务表打开时生效） | `gateway.taskStore.taskOrphanGraceMs`，默认 60000 |

Helm（key 名见 `values.yaml`）：

```bash
helm upgrade mcp deploy/helm/mcp-platform \
  --set gateway.taskStore.enabled=true \
  --set gateway.metrics.enabled=true \
  --set runtime.autoscaling.enabled=true \
  --set runtime.autoscaling.maxReplicas=10
```

Docker Compose：`GATEWAY_TASK_STORE_ENABLED=true`（Compose 无 HPA，只支持多副本 + 任务表）。

⚠️ **打开多副本 / HPA 之前必须先打开任务表并配置共享数据库。** 只打开任务表开关而没有
数据库 URL 时，Gateway 使用进程内存并打印警告；已配置数据库但连接失败时会启动失败，
不会静默退回进程内存。前者无法跨 Gateway 副本续查任务。

### 默认就打开的开关：同步调用分摊

发布 Pod 的 MCP，它的**同步 `tools/call` 默认按「最空闲副本」分摊**（`GATEWAY_SPREAD_STATELESS_CALLS`，
默认 `true`）。旧行为是固定走 Pod 名排序的第一个连接，于是 HPA 新扩出来的副本完全拿不到流量。
这条不需要任何配置，但**升级时是一条行为变更**：

- 只有 `tools/call` 参与分摊；`resources/read`、`prompts/get` 与任务型调用不走这条路径（详见 §4）。
- 每个副本连接是独立的 MCP 会话，因此**无状态** MCP 不受影响。
- 如果 MCP 依赖「同一 HTTP 会话内跨调用保存状态」（例如先 `start_session` 再按会话 id 调用），
  必须显式关掉：Helm `gateway.spreadStatelessCalls=false` 或 `GATEWAY_SPREAD_STATELESS_CALLS=false`，
  否则这类调用会被发到另一个副本。更彻底的做法是把状态放到 MCP 外部，让它真正无状态。

### mcp.yaml

```yaml
id: excel-export
runtime:
  port: 8080
  mcpPath: /mcp
  replicas: 3            # 不写 = 1（历史行为）
  docker:
    resources:
      cpus: 1            # 容器 CPU 上限；也是下面 cpuUtilization 的 request 来源
      memory: 1g
  autoscaling:           # 不写 = 无 HPA
    enabled: true
    minReplicas: 1
    maxReplicas: 10
    targetActiveTasksPerReplica: 5
    cpuUtilization: 70   # 可选：额外一条 CPU 利用率指标（占 CPU request 的百分比）
```

`runtime.autoscaling` 里没写的边界会由平台默认值补齐（`MCP_AUTOSCALING_MIN_REPLICAS` /
`MCP_AUTOSCALING_MAX_REPLICAS` / `MCP_AUTOSCALING_TARGET_ACTIVE_TASKS`，默认 `1 / 10 / 5`）；
`maxReplicas < minReplicas` 会在解析 mcp.yaml 时直接报错，而不是被悄悄纠正。

平台级 `MCP_AUTOSCALING_ENABLED=true` 会让**所有**没有声明该块的 MCP 都启用自动伸缩。

### 为什么有时需要 `cpuUtilization`

任务指标（`mcp_active_tasks`）只看**任务行**，所以它对一类负载是瞎的：**同步长调用**。
一次不返回 task 的 `tools/call` 会把一个副本占满（CPU/IO 都吃满），但表里一行都不会多，
HPA 因此**永远不会扩**。`cpuUtilization` 就是给这种情况补的第二条指标：

- 它是**追加**而不是替换：Kubernetes 对每条指标各算一个期望副本数并取**最大值**，
  所以 CPU 只会让 HPA 更早扩，不会削弱任务指标；
- 它是**按 CPU request** 算百分比的（Kubernetes 的规定，不是按 limit）。所以驱动在
  `cpuUtilization` 打开时，会把 `resources.cpus` 同时写成 `requests.cpu`（Guaranteed 语义），
  **代价是真的预留这些 CPU**：`maxReplicas × cpus` 必须放得下；
- 只写 `cpuUtilization` 却没写 `resources.cpus` 时，Manager 会在日志里给出明确警告并
  **跳过**这条指标（而不是生成一条永远 `<unknown>` 的目标）；
- 如果你**不想真的预留 CPU**，那就不要打开它：Kubernetes 也支持给 CPU 指标用 `AverageValue`
  目标（例如 `500m`，不需要 request），但平台当前只生成「`Utilization` + 自动 `requests.cpu`」
  这一种形态；打开开关就等于接受 `resources.cpus` 的预留量；
- 默认关闭（Helm `runtime.autoscaling.cpuUtilization: 0` / `MCP_AUTOSCALING_CPU_UTILIZATION=0`），
  所以升级本身不会改变任何一个既有 HPA。

**关于 `behavior.scaleUp`**：平台**故意不写**扩容策略。Kubernetes 的默认值是
「每 15s 翻倍或 +4 个 Pod、无 stabilization」，已经是激进档；自己写一个更小的策略
（例如 `Pods 2 / 15s`）只会让扩容**更慢**。扩容窗口的大头是指标新鲜度（Prometheus 抓取间隔 +
Adapter relist + HPA 15s 同步，实测约 20–40s）和 Pod 就绪时间，所以真正有效的三件事是：
调小抓取/relist 间隔、把 `readinessProbe.periodSeconds` 从 10s 调小、以及对延迟敏感的 MCP
直接设 `minReplicas: 2`（加温备，代价是一个常驻副本）。

## 3. Pod 发现与 Pod IP 直连

- Manager 通过 client-go 定期列出带 `mcp-platform/instance=<id>` 标签的 Pod
  （间隔 `MCP_POD_REFRESH_INTERVAL_MS`，默认 15s，`0` 关闭），把 Ready、Running 的 Pod 连同
  Pod IP 写进路由快照的 `pods`；正在 Terminating 且仍有 IP 的 Pod 标记为 `draining`。
- Gateway 对每个 Pod 建立**独立会话**（每个副本是独立 MCP 进程，会话不可互换）。
- `pods` 存在时数据面只走 Pod IP；`url`（Service URL）仍然发布，用于健康检查、`kubectl port-forward`、
  Console 展示和签名下载链接。
- 具体走哪条连接：**任务型调用**按任务亲和绑到创建它的 Pod；**同步 `tools/call`** 按「最空闲副本」
  分摊（见上节与 §4）；`resources/read`、`prompts/get` 用默认连接（Pod 名排序的第一个，没有 Pod 时
  就是 Service URL）；恢复已有任务的 `tasks/get` 直接按记录里的 `pod_id` 回源。

| 约束 | 说明 |
|---|---|
| 网络 | Gateway 与 MCP Pod 需在同一命名空间或已被 NetworkPolicy 放行（默认同命名空间放行） |
| Pod IP 变化 | 快照实时更新，Gateway 收到新快照后重连；DNS 不再参与数据面 |
| Service | 保留，仅作运维入口，不影响任务路由 |
| Docker 驱动 | 本来就用容器 IP，因此只有一个副本，行为不变 |

Manager 的 Pod 刷新间隔决定其发现缩容或故障的速度；缩短间隔会增加 Kubernetes API 调用。
Manager 发布新快照后 Gateway 优先经 SSE 接收，SSE 不可用时才轮询。Gateway 的连接重试间隔也会影响故障恢复时间。

## 4. 任务路由与优雅排空

### 同步调用的副本分摊

`tools/call` 只有在**会创建任务**时才需要亲和（任务状态在创建它的副本内存里）。一次就地完成的
同步调用没有任何副本绑定，因此默认按「最空闲副本」发：取该 MCP 当前可路由（`status: ready`）的
Pod，比较各自活跃任务数，并列时按 Pod 名——这样每个 Gateway 副本独立做出的选择也一致。

两个容易误解的点：

- **不是严格的轮询。** 依据是「活跃任务数 + 本 Gateway 刚选过、共享表还没刷新到的那些选择」。
  后一项是本地记忆，专治「两秒内来 10 个调用、10 个都看到同一份空负载表」的突发：没有它，
  并列规则会把整批都压到 Pod 名最小的那个副本上。
- **方向永远是「多摊」而不是「少摊」。** 负载视图过期时，本地记忆会让某个副本看起来更忙，
  结果是把调用推给别的副本——只会更分散，不会更集中。

需要关掉时（有状态 MCP）：Helm `gateway.spreadStatelessCalls=false` 或
`GATEWAY_SPREAD_STATELESS_CALLS=false`，恢复「一律走第一个连接」的旧行为。

### 任务创建

`tools/call` 返回 Tasks V2 的 create-task 结果时，Gateway：

1. 在**当前可路由**（`status: ready`）的副本里选活跃任务最少的一个（并列时按 Pod 名，保证各
   Gateway 副本做出同样的选择）；
2. 把请求发给该副本；
3. 把 `{task_id, pod_id, owner_hash, status: working, expires_at}` 写入 `task_record`。

任务 id 本身是 HMAC 签名的（绑定调用用户、来源 MCP、授权范围），因此 `tasks/get` 落到任意 Gateway
副本都无需额外查询就能确认调用者身份；`task_record` 只是用来找 Pod。

### 任务查询

1. 查 `task_record`；记录里的 `owner_hash` 与调用者不符时返回 `Task not found`（纵深防御：
   即使签名密钥在多个平面间共享，别人的 task id 也查不到）。
2. 任务已终结（`completed` / `failed` / `cancelled`）→ 直接返回缓存结果，**不再回源**。
3. 未终结 → 回到记录里的那个副本；该副本已不在连接中 → 把任务标记为 `failed` 并返回
   `MCP server <id> replica <pod> is no longer available`，绝不改投别的副本
   （别的副本从来没有这个任务的状态，改投只会得到 "Task not found"）。

### 缩容（Graceful Drain）

```text
1. K8s 决定缩容 → Pod 进入 Terminating
2. Manager 读到该状态 → 快照里把它的 status 标成 "draining"
3. Gateway 收到快照 → 该副本不再接新任务，连接与已有任务保留
4. 已有任务继续完成（受 terminationGracePeriodSeconds 限制）
5. Pod 退出 → 下一次快照移除该副本
6. Gateway 把该副本仍在 working 的任务标记为 failed，并释放自动伸缩的计数
```

第 3 步是关键：`draining` 不是「断开」，而是「不再接新活」。正在执行的任务不会因为缩容被打断。

## 5. 任务表

```sql
CREATE TABLE mcp_platform.task_record (
  task_id          text        NOT NULL,
  source_server_id text        NOT NULL,
  pod_id           text,
  owner_hash       bytea       NOT NULL,
  status           text        NOT NULL DEFAULT 'working',
  result           jsonb,
  error            text,
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now(),
  expires_at       timestamptz NOT NULL,
  PRIMARY KEY (task_id, source_server_id)
);
```

- **Manager 是唯一的建表方**（`ensurePlatformSchema`）。Gateway 先查 `to_regclass`，表已存在就完全
  不发 DDL，因此受限角色只需要这张表的 `SELECT, INSERT, UPDATE, DELETE`：

  ```sql
  GRANT USAGE ON SCHEMA mcp_platform TO mcp_gateway;
  GRANT SELECT, INSERT, UPDATE, DELETE ON mcp_platform.task_record TO mcp_gateway;
  ```

- **TTL**：`GATEWAY_TASK_TTL_MS`（默认 1 小时）是兜底；MCP 在 create-task 结果里声明的 `ttlMs` 优先。
  过期记录对读不可见，并在写入路径、启动时与定期清理中删除。
- **失败策略**：已配置共享任务表时，Gateway 启动必须连通 PostgreSQL 并确认任务表；失败则
  进程不启动。启动后的数据库短时故障不改变已应用路由的 readiness；写失败会记录错误，
  读失败时 `/metrics` 不输出 `mcp_active_tasks`，避免把未知负载误报为 0。
- **自定义表名**：`GATEWAY_TASK_TABLE`（Helm `gateway.taskStore.table`）。
- **建表开关**：`GATEWAY_TASK_ENSURE_SCHEMA`（默认 `true`）。为 `true` 时 Gateway 先查
  `to_regclass`，**表已存在就一行 DDL 都不发**，所以受限角色只要有 DML 权限即可；为 `false` 时完全
  跳过这一步（连检查都不做），把建表责任完全交给 Manager。只有在「Manager 还没建表，而你的角色又
  没有 `CREATE` 权限」时才需要设成 `false`。

## 6. 自动伸缩

HPA 由 **Manager** 生成（`autoscaling/v2`，外部指标），不是 Helm 渲染的资源：MCP Deployment 只在
运行时由 Manager 创建，chart 无法命名它们。Helm 的 `runtime.autoscaling.*` 只是变成 Manager 的环境
默认值。

前置条件：

1. `gateway.metrics.enabled=true`，并且 Prometheus 抓到了 Gateway 的 `/metrics`；
2. 集群里装有能把 `mcp_active_tasks` 暴露成**外部指标**的 Prometheus Adapter。

   Gateway 输出的序列**只带 `server_id` 一个标签**（`mcp_active_tasks{server_id="<mcp id>"} 3`），
   所以 Adapter 规则不要依赖 `namespace`/`pod` 这类它没有的标签。下面这份配置是实测可用的最小集：

   ```yaml
   externalRules:            # 必须是 externalRules，不能写成 rules：
     - seriesQuery: 'mcp_active_tasks'
       resources:
         namespaced: false   # 见下方说明，漏了这行 HPA 会取不到值
       name:
         matches: "^mcp_active_tasks$"
         as: "mcp_active_tasks"
       metricsQuery: 'max(<<.Series>>{<<.LabelMatchers>>}) by (server_id)'
   ```

   三个容易踩的点：

   - **`externalRules` 是顶层键。** 规则写进 `rules:`（自定义指标用的键）时，
     聚合出来的 `external.metrics.k8s.io` 会对整个 API 组返回 404，HPA 报
     `unable to get external metric ... no matches for kind`。
   - **`resources.namespaced: false` 不能省。** 外部指标规则会被自动注入一个来自 HPA
     所在命名空间的 `namespace` 标签匹配器，而 Gateway 的序列没有这个标签，查询生成会直接失败
     （`unable to convert resource namespaces into label`）。关掉它之后，HPA 自己的
     `server_id` selector 仍会作为 `<<.LabelMatchers>>` 传下去。
   - **聚合算子必须是 `max`，不是 `sum`。** `mcp_active_tasks` 是**从共享任务表聚合出来的全局值**
     （每个 Gateway 副本读同一张表、导出同一份数字），不是一个副本自己的那份在途任务。
     Prometheus 抓到 N 个 Gateway 副本时 `sum by (server_id)` 会得到 **N 倍**的真实值，
     HPA 的 `AverageValue` 目标随之被放大 N 倍：MCP 一有负载就冲到 `maxReplicas`，而且几乎缩不回来。
     这个坑在 `gateway.replicas: 1` 的验证环境里**完全看不到**，一开 `gateway.autoscaling`
     （默认 `minReplicas: 2`）就会命中。`max` 对同一份共享真相取最大值，语义正确、方向保守
     （宁可多扩也不误缩）。
     反过来，**每个副本各自统计的本地指标要用 `sum`**（例如"在途请求数"这类每副本计数）
     ——两种指标的聚合算子不能混。

   如果你的 Prometheus 抓取配置额外 relabel 出了 `namespace`/`pod` 标签（例如从
   `__meta_kubernetes_pod_label_*`），才可以在此基础上按这些标签再分组；否则不要把
   `server_id` 映射成 `service` 之类的 k8s 资源名——MCP 的 Service 叫 `mcp-<id>`，
   重写后会与 HPA 的 `server_id: <mcp id>` 对不上，同样取不到值。

3. HPA 的 `scaleTargetRef` 是 `<release>-mcp-<id>`（Manager 的资源命名规则），selector 用
   `server_id=<mcp id>`。

指标名默认是 `mcp_active_tasks`。只有当你同时改了 Adapter 规则、要用另一个名字时，才需要在平台侧
改 `runtime.autoscaling.metric`（Helm）或 `MCP_AUTOSCALING_METRIC`（环境变量）——Manager 生成的
HPA 会用它。两边名字必须一致，否则 HPA 找不到序列。

生成的 HPA 使用 `AverageValue` 目标（每个副本的平均活跃任务数）+ 保守的缩容行为
（`stabilizationWindowSeconds: 300`、每分钟最多缩 50%），避免任务完成的瞬间把副本删得太快。

取不到指标时 HPA **保持当前副本数不动**（`kubectl describe hpa` 显示 `FailedGetExternalMetric`
或 `TARGETS <unknown>`），不会回落到 `minReplicas`：安全但无效，需要把 Adapter 修好才会开始伸缩。
指标在活跃任务为 0 时输出的是显式 `0` 而不是消失，所以缩容能正常发生；只有在 Gateway
**读不到任务表**时整条序列才不输出，避免把一次故障误判成「没有任务」。

`/metrics` 是**无认证**的（Prometheus 无法出示平台凭据），会暴露 server id 与任务数：它只应能从
集群内网抓取。chart 自带的 Gateway Ingress 只路由 `/mcp`，因此不会把它带到公网；自建入口时请在
入口层拦掉 `/metrics`。

### 准入控制：填上 HPA 反应不过来的那 20–40 秒

自动伸缩是**分钟级**控制环：一次扩容要等指标被抓取（Prometheus 间隔）→ Adapter relist → HPA 15s
同步 → 新 Pod 就绪，实测约 20–40 秒。这段时间里，已经打满的副本没有任何保护——新请求只能在 MCP
进程里排队，直到客户端自己的超时（SDK 默认 60s）把它变成一个看起来像故障的错误。

准入控制就是这几十秒的**秒级**补位，它不是队列：

- **任务型调用（会创建 task）永不等待**：它只是创建任务就返回，而任务槽位是以分钟为单位释放的，
  等待毫无意义 → 直接返回**可重试**错误。
- **同步调用短暂等待**：它自己要跑的活随时可能结束并让出副本，所以等几秒确实有用；预算由
  `GATEWAY_ADMISSION_SYNC_WAIT_MS`（Helm `gateway.admission.syncWaitMs`，默认 3000ms）控制，
  远小于客户端超时，超时同样返回可重试错误——排到客户端超时只会把「重试我」变成「平台挂了」。
  等待期间只要有同步调用结束（唯一的「秒级」释放事件），等待者会被立刻重新判定，不必等下一次
  指标抓取或任务终态。
- 队列有界（`GATEWAY_ADMISSION_MAX_QUEUE`，默认每个 MCP 64 个等待者），排满即快速失败：
  无界排队会把过载变成 OOM。

三个模式（`GATEWAY_ADMISSION_MODE`，Helm `gateway.admission.mode`，默认 `off`，行为与之前完全一致）：

| 模式 | 行为 |
| --- | --- |
| `off` | 不统计也不拦（默认） |
| `observe` | **算出同样的结论但照常服务**，只计数 —— 先用它按真实流量标定上限，再决定是否开启 |
| `enforce` | 超限调用返回可重试错误，并写一条 `admission.reject` 审计 |

容量怎么来（关键，弄错会让自动伸缩失效）：

```
每副本上限 ceiling = GATEWAY_ADMISSION_MAX_INFLIGHT_PER_REPLICA（显式设置时）
                   = max(目标 + 1, ceil(目标 × GATEWAY_ADMISSION_CEILING_MULTIPLIER))（否则，目标由 Manager 随路由下发）
容量 capacity = ceiling × 可接新任务的副本数
```

- **`ceiling` 必须严格大于 HPA 的 `targetActiveTasksPerReplica`。** 等于或小于目标时，每个副本的
  均值永远达不到「超过目标」，HPA 就再也看不到扩容理由——准入控制会**静默地把自动伸缩关掉**。
  默认倍率 2 就是为此。
- 没声明 `runtime.autoscaling`（固定副本数）的 MCP **不受准入限制**：给它编一个上限只会拒掉本来
  能成功的请求。要限制它必须显式设置 `GATEWAY_ADMISSION_MAX_INFLIGHT_PER_REPLICA`。
- **任务型调用的保护需要共享任务表**（`gateway.taskStore.enabled`）：容量口径里的「在途任务数」
  读的就是 `task_record`。没有它，只有本 Gateway 正在跑的同步调用可见，任务型调用实际上不受限制。
  反过来说，MCP 不发布 Pod 也没关系：任务行即使没有 `pod_id`（在 server 还不发布 Pod 时创建）
  也计入该 server 的在途量。
- 在途量的口径是「共享任务表里该 server 的活跃任务数」+「本 Gateway 刚受理、共享表还没刷新到的调用」
  +「本 Gateway 正在跑的同步调用」。后两项只有本副本看得见，所以**准入是每副本近似**：
  多 Gateway 副本时，一个突发会被 kube-proxy 摊到多个副本，单个副本可能都到不了上限
  （实测：2 个 Gateway 副本 + 上限 6/副本时，9 个并发任务全部被受理；固定成 1 个副本后，
  同样的 9 个是「前 6 受理、后 3 拒绝」）。它是**过载保护**，不是全局并发闸门。
- 并发突发的自我保护：受理时立刻记一份占用（在 `admit()` 返回前），等持久信号（任务选择 / 同步计数）
  建立后才归还——否则同一批并发请求各自都读到「空闲」，整批都会通过（这是集群验收发现的缺陷）。
- **口径偏保守，不是偏乐观**：刚受理、共享表还没刷新到的任务会同时出现在两个信号里（本地记忆 +
  刷新后的任务行）一小段时间，所以突发期间实际生效的门槛可能低于配置值。方向是安全的
  （宁可早拒也不放行），标定上限时按 `mcp_admission_held` 与 `inFlight/capacity` 的实际值看。

观测：`mcp_gateway_admission_mode{mode=...}`、`mcp_admission_rejected_total{server_id}`、
`mcp_admission_would_reject_total{server_id}`（observe 模式填这个）、`mcp_admission_waiting{server_id}`、
`mcp_admission_held{server_id}`（已受理但还没有持久记录、正占着额度的调用）。

推荐启用顺序：`observe` 跑一轮真实负载 → 看 `would_reject` 的量级是否符合预期 → 调 `ceilingMultiplier`
与 `syncWaitMs` → 再切 `enforce`。被拒绝的调用拿到的是 JSON-RPC `-32000`，`data` 里带
`{retryable: true, retryAfterMs, serverId, capacity, inFlight}`，调用方据此退避重试即可；
`retryAfterMs` 由 `GATEWAY_ADMISSION_RETRY_AFTER_MS`（默认 1000）决定。

## 7. 故障排查

| 现象 | 原因与处理 |
|---|---|
| `tasks/get` 偶发 `Task not found` | 任务表没开（或记录已过 TTL）时，Gateway 不知道任务在哪个副本，只能退回默认连接——落到正确副本就正常，落到别的副本就会由 MCP 自己回 `Task not found`，表现为随机失败。另外，task id 属于别的用户时也会这样返回（`owner_hash` 校验）|
| `MCP server X replica Y is no longer available` | 该副本在任务完成前退出。任务已被标记为 failed，调用方需重新发起 |
| 任务一直 `working`，且活跃任务数不下降 | 副本进程卡死但 Pod 仍 Ready。查 MCP Pod 日志；平台只在 Pod 消失时结清任务 |
| 任务一直 `working`，而整个 server 已经从路由快照里消失 | 任务表没开：没有 `pod_id` 的行只有「server 持续消失超过 `GATEWAY_TASK_ORPHAN_GRACE_MS`」这条路径能收尾。打开任务表，或调小该宽限期 |
| `/metrics` 404 | `GATEWAY_METRICS_ENABLED` 未开启（默认关闭） |
| `/metrics` 有 `mcp_server_ready_replicas` 但没有 `mcp_active_tasks` | 任务表未开，或数据库不可达（日志里有 `task count for /metrics failed`） |
| `/metrics` 有 `mcp_server_ready_replicas` 但 `mcp_active_tasks` 恒为 0（server 明明在跑任务） | 任务记录没有转终态、或写入失败；也确认 MCP 是**真的**返回了 task 对象（不实现 Tasks V2 的 MCP 一个任务行都不产生） |
| 所有请求都打到同一个 MCP Pod | 三种可能：路由快照里没有 `pods`（驱动不支持或 `MCP_POD_REFRESH_INTERVAL_MS=0`），退回了单条 Service 连接；`GATEWAY_SPREAD_STATELESS_CALLS=false`；或这个 MCP 只接任务型调用（任务按亲和不分摊） |
| 升级后同步调用开始落到不同副本，MCP 报「会话不存在」 | 该 MCP 依赖会话内状态。设 `GATEWAY_SPREAD_STATELESS_CALLS=false`（Helm `gateway.spreadStatelessCalls`）恢复旧行为，并考虑把状态移出进程 |
| 大量调用被 `-32000` 拒绝，但 `mcp_server_ready_replicas` 已经扩上去了 | 上限偏低或突发的保守口径生效：看 `mcp_admission_rejected_total` / `held`，调大 `ceilingMultiplier` 或显式 `GATEWAY_ADMISSION_MAX_INFLIGHT_PER_REPLICA` |
| HPA 始终 `minReplicas` | 没有 Prometheus Adapter，或 `mcp_active_tasks` 没有数据（先确认 `/metrics`） |
| 缩容后任务报 failed | 正常行为：`terminationGracePeriodSeconds` 内没跑完的任务无法迁移，只能失败。调大该值或调低 `targetActiveTasksPerReplica` |
| 启动日志 `task store is in-memory: ...` | 开了任务表但没配数据库 URL。配置 `GATEWAY_DATABASE_URL`/`DATABASE_URL`，或退回单副本 |
| Gateway 启动失败，日志 `init task store: connect to task store` | 配了共享任务表，但数据库不可达或表检查失败；检查连接串、网络、Manager 建表和 Gateway 的表权限。不会回退到内存 |

## 8. 兼容性与边界

- 未配置 `replicas` 的 MCP 仍是 1 副本；未开启任务表的 Gateway 行为与之前一致，例外是下面两条
  默认打开的行为（同步调用分摊、孤儿任务收尾只在任务表打开时才有对象）。
- **升级注意（两条默认行为）**：发布 Pod 的 MCP 的同步 `tools/call` 开始按副本分摊
  （`GATEWAY_SPREAD_STATELESS_CALLS`，默认 `true`，见 §2 与 §4）；server 从路由快照里持续消失
  60s 后，它残留的 `working` 任务会被标记 failed（`GATEWAY_TASK_ORPHAN_GRACE_MS`，默认 60000，
  设 `0` 关闭，只在任务表打开时生效）。两者对无状态 MCP 都是修复而非破坏，但有状态 MCP 需要显式
  关掉分摊。
- 准入控制默认 `off`，不统计也不拦；打开后请按 §6 的顺序先 `observe` 标定。
- 旧 Gateway 收到带 `pods` 的快照会忽略未知字段，继续用 `url`；新 Gateway 收到旧快照（无 `pods`）
  会用 `url`，两者可灰度共存。快照里新增的 `autoscaling`（下发给准入用的目标）是可选的，旧
  Gateway 与旧 Manager 都能继续工作。
- Docker/Compose 是单副本：不提供 HPA，`replicas` 也不会真的拉起多个容器；任务表、孤儿任务收尾与
  准入控制在 Compose 下同样可用，`deploy/docker/.env.example` 与 `compose.yaml` 里都有对应条目
  （单副本时同步调用分摊没有可分摊的对象，开关留着即可）。
- 任务状态是**平台托管**的：MCP 不需要 Redis/PostgreSQL 客户端、不需要 Prometheus 指标、不需要
  多副本协调，也不需要自己实现 graceful shutdown。
