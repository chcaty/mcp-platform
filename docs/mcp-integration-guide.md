# MCP 接入指南（端到端）

把一个新 MCP 接进平台并真正跑起来，需要的东西散在 README 与几份专项文档里。本文把它们串成一条
可照做的路径：**选接入方式 → 写清单 → 注册/构建/部署 → 验证 → 按需打开多副本与自动伸缩 → 上线检查**。

本文只讲「怎么做 + 怎么确认做对了」；每个专题的完整语义在对应文档里，链接见 §9。

> 文中标注 **【实测】** 的结论来自一次集群验收（MicroK8s v1.35.6 单节点，2 个 Gateway 副本 +
> 共享 PostgreSQL，MCP 侧一个任务型样例与一个同步样例），不是纸面推导。这些结论在本文写成
> 「现象 → 处理」的形式；可复现的最小验证步骤见 §4 与 §7，完整语义见
> `docs/mcp-horizontal-scaling.md`。

---

## 0. 一分钟选型

| 你的 MCP 现在是什么 | 接入方式 | 走哪节 |
| --- | --- | --- |
| 代码在 Git 仓库，想让平台构建镜像并部署到 Compose 或 Kubernetes | **Git 仓库托管** | §3.1 |
| 已经有可访问的 Streamable HTTP 地址（含第三方/自建，不在集群里） | **外部 HTTP MCP** | §3.2 |
| 本机开发调试，想直接跑源码进程、不建镜像 | **本地源码托管** | §3.3 |

三种方式共用 Gateway 入口（`/mcp/:serverId`）和权限模型。Git 托管与本地源码调试可共用
`mcp.yaml`；外部 HTTP MCP 通过 Console 或平台配置注册，不要求提供该清单。
「先本地源码调试、再切 Git 托管上线」可以复用同一份清单。本地源码路径仅用于开发调试。

---

## 1. 接入前的三件硬性要求

MCP 进程必须满足这些，否则平台连不上（与接入方式无关）：

1. **监听 `0.0.0.0`**，端口写进 `runtime.port`。只监听 `127.0.0.1` 的进程，Pod/容器里没人能连。
2. **提供健康检查地址**（默认 `/health`），返回 2xx。平台用它判断实例是否可用；
   返回 5xx 会让部署停在 `starting`/`error`。
3. **在 `runtime.mcpPath`（默认 `/mcp`）提供 Streamable HTTP MCP**。stdio / SSE-only 的 MCP
   要先用 SDK 的 HTTP 传输包一层（原因见 `docs/architecture.md`：数据面只连 HTTP）。

另外两条**建议**（不是硬性，但会让多副本与扩缩容好过得多）：

- 让服务**无状态**，把状态放数据库或对象存储，而不是容器文件系统**或进程内会话**：多副本下
  同步 `tools/call` 会按最空闲副本分摊（默认开启），进程内的会话/缓存跨调用就找不回来了；
- 若一个调用可能跑很久（> 几十秒），**实现 Tasks V2 扩展**（见 §6），否则它无法参与按任务扩缩，
  也不会被准入控制计入在途量。

---

## 2. 清单：mcp.yaml

放在 MCP 目录根部（monorepo 里就是每个 MCP 各一份）。最小可用：

```yaml
id: weather                     # 全局唯一；也是路由 id 与 Deployment 名（默认 mcp-weather）
displayName: Weather MCP

runtime:
  port: 8080
  healthPath: /health
  mcpPath: /mcp
  env:
    LOG_LEVEL: info
```

常用的可选字段（完整字段与默认值见 `docs/mcp-directory-spec.md` §2）：

| 字段 | 作用 | 默认 |
| --- | --- | --- |
| `build.context` / `build.dockerfile` | 构建上下文与 Dockerfile（相对本 MCP 目录，禁止 `..`） | `.` / `Dockerfile` |
| `image.tags` | 构建产物的 tag | 平台按时间戳生成 |
| `runtime.replicas` | 固定副本数（`autoscaling.enabled: true` 时被忽略，由 HPA 接管） | `1` |
| `runtime.endpoints` | 一个镜像暴露多个 MCP 端点（serverId = `<mcpId>-<路径段>`） | 单端点 |
| `runtime.docker.resources.cpus` / `.memory` | 容器 CPU/内存上限 | 不限 |
| `runtime.docker.volumes` | 需要持久化的目录（每个声明建一张 PVC）。值可以是路径，或 `{ path, size }` 单独指定容量 | 无 |
| `runtime.autoscaling.*` | 按活跃任务数自动扩缩（§6） | 关闭 |
| `development.*` | 本地源码托管专用（§3.3） | 无 |

**不要把 Token/密码/私钥写进 mcp.yaml**：运行时敏感参数用部署注入，仓库认证与下游认证走 Secret 引用。

`runtime.docker.volumes` 的生命周期值得单独记住：

- 声明几个条目就建几个卷：K8s 上是 PVC（`mcp-<mcpId>-<卷名>`），Docker 上是命名卷（同样带
  `mcp-<mcpId>-` 前缀，避免两个 MCP 声明同名卷时共用存储）。容量取「卷自身 `size` →
  `runtime.pvcStorage`（`MCP_PVC_STORAGE`）→ `1Gi`」。
- 停止/删除服务**默认保留卷**，同一 id 重新部署仍能读到原数据。要连数据一起删，删除时显式勾选
  「同时删除持久化数据」（即 `DELETE /api/servers/<id>?purgeStorage=true`），**不可恢复**。
- 改动卷集合（改名或删条目）不会自动回收旧卷。K8s 上会在显式 purge 时按实例标签一并清掉；
  Docker 上需要手工 `docker volume rm`。
- 特别注意：本平台早期版本的 Docker 卷使用**裸卷名**（如 `data`）且**多个 MCP 会共享同一个卷**，
  所以 purge 刻意不去删这类裸名卷（删了可能毁掉别的实例的数据），请确认无用后手工清理。
- PVC **只能扩容不能缩容**，且扩容要求 StorageClass 打开 `allowVolumeExpansion`。

---

## 3. 三种接入方式

### 3.1 Git 仓库托管（生产主路径）

仓库布局、扫描判定规则和 Dockerfile 要求见 `docs/mcp-directory-spec.md`。要点：

- 一个仓库可以有多个 MCP；平台**只构建一个镜像**、部署一个工作负载（K8s 上一个 Deployment，默认 1 个副本，
  可用 `runtime.replicas` / `runtime.autoscaling` 扩多副本；多端点用 `runtime.endpoints`）。
- 私有仓库用平台生成的部署公钥，或 `secretRef` / `MCP_GIT_SSH_SECRET`（顺序见 README「接入 MCP」）。
- 平台构建需要 BuildKit 可用（`buildkitd.enabled=true`，或指向外部健康的构建器——给个占位地址
  通不过 Manager 的启动校验）。

在 Console 中登录有权限的平台账号，依次进入“仓库”注册来源、同步扫描、构建，再从服务目录部署目标 MCP。Manager 管理 API 使用账号 Session；配置 `MANAGER_CONSOLE_TOKEN` 时还要求 Console 入口注入准入凭据。直接对 Manager 发匿名 `curl` 请求不能完成此流程。

### 3.2 外部 HTTP MCP（已有服务，不动代码）

在 Console「外部 MCP 服务」注册，或写 `config/platform.json`：

```json
{ "mcpServers": { "reports": {
  "displayName": "Reports MCP", "transport": "http",
  "url": "http://reports.internal:8080/mcp", "enabled": true, "expose": true } } }
```

需要下游凭据时在「连接」页配置；Secret 引用支持 `env:NAME`、`file:/path`、Docker Secret 名。

限制：外部 MCP **没有平台托管的多副本**（没有 Deployment 可扩），因此 `runtime.autoscaling` 与准入
控制对它都不适用；`/metrics` 里 `mcp_server_ready_replicas` 恒为 1。

### 3.3 本地源码托管（开发调试）

清单里加 `development:`，仓库放进 `mcp-services/`，Manager 直接拉起进程（不建镜像）：

```yaml
development:
  runtime: node
  startCommand: [node, server.mjs]
  envFile: .env.local
  inheritEnv: [WEATHER_API_TOKEN]
```

`${PORT}` 会替换成平台分配端口；改源码/依赖/`.env.local` 只重启该服务。
`development` 不参与镜像构建与正式部署——同一份 `runtime` 仍用于上线。

---

## 4. 上线五步与逐步验证

```bash
MANAGER=http://<manager>:30080
GW=http://<gateway>:30090

# ① 注册并同步（§3.1）
# ② 先构建，等待构建任务 phase=done，再使用该任务的唯一 tag 部署
BUILD_ID=$(curl -s -X POST "$MANAGER/api/builds" -H 'content-type: application/json' \
  -d '{"repoId":"weather","mcpId":"weather"}' | python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])')
while true; do
  BUILD=$(curl -s "$MANAGER/api/builds/$BUILD_ID")
  PHASE=$(printf '%s' "$BUILD" | python3 -c 'import json,sys; print(json.load(sys.stdin)["phase"])')
  case "$PHASE" in done) break;; failed|canceled) echo "构建未成功: $BUILD"; exit 1;; esac
  sleep 2
done
TAG=$(printf '%s' "$BUILD" | python3 -c 'import json,sys; print(json.load(sys.stdin)["tag"])')
curl -X POST "$MANAGER/api/deployments" -H 'content-type: application/json' \
  -d "{\"repoId\":\"weather\",\"mcpId\":\"weather\",\"tag\":\"$TAG\"}"

# ③ 看部署是否健康
curl -s "$MANAGER/api/deployments" | python3 -m json.tool | grep -E '"id"|"state"'

# ④ 看路由快照：pods 是否发布出来了（这一步能区分"Pod 没起来"与"网关没连上"）
TOK=$(grep -o '"gatewayControlToken": *"[^"]*"' values.yaml | cut -d'"' -f4)
curl -s -H "authorization: Bearer $TOK" "$MANAGER/internal/snapshot" | python3 -c "
import json,sys
d=json.load(sys.stdin); e=(d['document']['servers'] or {}).get('weather') or {}
print('revision', d.get('revision'), 'pods', [p['podId'] for p in (e.get('pods') or [])])
print('autoscaling', e.get('autoscaling'))"

# ⑤ 用 MCP 客户端调用（聚合入口 / 单服务入口）
curl -s "$GW/mcp/weather" -H 'content-type: application/json' \
  -H 'accept: application/json, text/event-stream' -H 'mcp-protocol-version: 2025-03-26' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}'
```

**【实测】** 一次成功接入的快照应当同时满足：`servers.<id>.pods` 非空、`/metrics` 里
`mcp_server_ready_replicas{server_id="<id>"} ≥ 1`、`/mcp/<id>` 的 `tools/list` 返回你的工具。
若 §6 用到了 `runtime.autoscaling`，快照里还应出现
`autoscaling: {"targetActiveTasksPerReplica": N}`（这是 Manager 下发给网关的**生效值**，
准入控制也读它）。

---

## 5. 对外入口与授权

| 入口 | 用途 |
| --- | --- |
| `/mcp` | 聚合当前用户有权发现的全部 MCP |
| `/mcp/:serverId` | 单个 MCP 的透明代理（推荐给 MCP 客户端固定使用） |
| `/mcp/publish/:publicationId` | 只暴露被挑选的工具集（发布集），权限独立 |
| `/mcp/:serverId/_download` | 签名下载代理（`resource_link` 的文件） |

- 聚合入口保留下游工具名/Schema/`_meta`；**同名工具**会冲突，此时用 `/mcp/:serverId` 或发布集解决。
- 授权是「主体 × serverId × 动作（`discover` / `call`）」的授权表，随路由快照下发；没有 `discover`
  的服务不会出现在聚合列表里。身份与部门映射见 `docs/mcp-user-identity-guide.md`。
- 所有入口都提供平台保留工具 `platform_get_current_user`，下游无需自己解析身份。

---

## 6. 多副本、Tasks 与自动伸缩：依赖阶梯

这是最容易配错的地方。**每一层都依赖下一层**，缺一层就是「装得上但不工作」：

| 你想要 | 必须同时具备 | 缺了会怎样 |
| --- | --- | --- |
| 1 个副本，能调用 | 无额外要求 | — |
| **≥2 副本** | `gateway.taskStore.enabled=true` + 一个共享数据库（`gateway.database.*` 或 `manager.database.*`） | 任务状态退化成 Gateway 进程内存（启动日志有警告），`tasks/get` 随机失败 |
| **按活跃任务自动扩缩** | 上面 + `gateway.metrics.enabled=true` + Prometheus 抓到 Gateway + Prometheus Adapter 暴露 `mcp_active_tasks` | HPA 一直 `TARGETS <unknown>`，**保持当前副本数不动**（不是回落到 minReplicas） |
| **CPU 型也扩缩** | `runtime.autoscaling.cpuUtilization: 70` + `runtime.docker.resources.cpus` | 只声明 `cpuUtilization` 而没给 `cpus` 时 Manager 打警告并跳过该指标 |
| **过载保护（准入控制）** | 上面的 autoscaling 目标，或显式 `GATEWAY_ADMISSION_MAX_INFLIGHT_PER_REPLICA`；要保护**任务型**调用还需共享任务表 | 没目标又没显式上限 = 对该 MCP 不启用准入（不会瞎拒）；没有共享任务表时只有同步调用被计入 |
| **副本真正吃到流量** | 默认就有：`GATEWAY_SPREAD_STATELESS_CALLS=true` 时同步 `tools/call` 按最空闲副本分摊 | 有状态 MCP 会被分摊打断会话——这类 MCP 必须设为 `false` |

自动伸缩与准入的完整语义（含 `sum`/`max` 的坑、ceiling 必须大于 target、准入为什么是每副本近似）见
`docs/mcp-horizontal-scaling.md`；Tasks V2 的协议实现（MCP 侧要做什么）见 `docs/mcp-tasks-v2-guide.md`。

**MCP 侧要做的**：声明 `runtime.autoscaling`（或让平台默认值兜底），若希望长调用参与扩缩，
实现 Tasks V2 扩展并在 `tools/call` 里返回任务对象；**保持无状态**——多副本会把同步调用分摊到
不同副本，靠进程内会话状态的 MCP 要么改成无状态，要么显式关掉分摊。

**【实测】一个任务型 MCP 的完整时序**（taskecho，target=3，max=6）：

```
tools/call（带 tasks 能力）→ 网关选副本 → 下游返回 task → 网关写共享任务表 →
/mcp/../metrics: mcp_active_tasks{server_id="taskecho"} N →
Prometheus(按 Pod 抓取) → Adapter(max by server_id) → HPA: 期望副本 = ⌈N / target⌉
```

- 9 个任务在 1 副本时：HPA 30s 内扩到 3（`9/3`），再 45s 内收敛到 `3/3`。
- 准入 `enforce` 时：第 7 个起被拒（`-32000` + `data.retryable`），**HPA 照常扩到 2**，
  容量随之从 6 涨到 12，下一次同样大小的突发就全部受理——准入不会把自动伸缩挡住。

**三个必须知道的语义**：

1. **任务记录只有被轮询时才转终态。** 客户端提交完就不再 `tasks/get`，记录会一直 `working`
   到 TTL（平台默认 1 小时，MCP 可用 `TASK_TTL_MS` 覆盖），指标也就不降、HPA 挂在高位。
   **这不是缺陷**：协议预期客户端会轮询。运维上看到「任务早就跑完但指标不降」先查客户端有没有轮询。
2. **准入的容量是每 Gateway 副本近似的。** 在途量 = 共享任务表的活跃数 + 本 Gateway 刚创建、
   共享表还没刷新到的任务 + 本副本正在跑的同步调用。多 Gateway 副本时，突发会被 kube-proxy
   摊到多个副本，单个副本可能都到不了上限。它是**过载保护**而不是全局并发闸门。
3. **分摊只覆盖同步 `tools/call`。** 任务型调用按亲和不分摊（状态在副本内存里），
   `resources/read` / `prompts/get` 仍走默认连接。所以「部分调用看起来没被分摊」是正常的。

---

## 7. 上线前检查表

- [ ] 进程监听 `0.0.0.0:<runtime.port>`，健康检查返回 2xx，`mcpPath` 提供 Streamable HTTP
- [ ] `id` 全局唯一；`mcp.yaml` 里没有明文凭据
- [ ] `tools/list` 里工具名与别家不冲突（否则用 `/mcp/:serverId` 或发布集）
- [ ] 部署 `state: healthy`，快照里 `pods` 非空，`/mcp/<id>` 能列工具
- [ ] 需要一个调用做端到端冒烟（真实参数、真实下游）
- [ ] 要 ≥2 副本 → 共享任务表已开且**两个 Gateway 副本都能读到同一张表**
- [ ] 要自动伸缩 → `/metrics` 有 `mcp_active_tasks`，Adapter 规则是 `max(...) by (server_id)`，
      且 Prometheus **按 Pod 抓取**（否则不是真的多副本指标）
- [ ] HPA `TARGETS` 不是 `<unknown>`；`kubectl describe hpa` 无 `FailedGetExternalMetric`
- [ ] 要在意长调用 → 跑一次真实长调用，确认指标随之上升、HPA 扩容、调用结束后指标回落
- [ ] 要准入 → 先 `observe` 看 `mcp_admission_would_reject_total`，再切 `enforce`；
      要保护**任务型**调用则必须先开共享任务表
- [ ] MCP 是否**真正无状态**：多副本下同步 `tools/call` 会按副本分摊
      （`GATEWAY_SPREAD_STATELESS_CALLS`，默认开启）；靠进程内会话状态的 MCP 必须设为 `false`
- [ ] 确认 `pods` 非空后再看分摊是否生效：`/metrics` 的 `mcp_server_ready_replicas > 1` 时，
      日志中下游连接应出现多个 Pod（而不是总连同一个）

---

## 8. 常见失败与定位

| 症状 | 多半是 | 怎么确认 |
| --- | --- | --- |
| 部署 `state: error` | 健康检查不通过 / 镜像拉不下来 | `kubectl describe pod`；Manager 的部署日志 |
| 快照里没有 `pods` | Pod 未 Ready（无 IP 就不发布） | `kubectl get pods -l mcp-platform/instance=<id>` |
| `/mcp/<id>` 503 | 服务未 healthy 或 Gateway 没连上 | 快照 `pods`、Gateway 日志 `[registry] connected …` |
| 聚合入口看不到工具 | 缺 `discover` 授权，或工具重名 | 用 `/mcp/<id>` 直连对比；看审计里的 `allowed: false` |
| `tasks/get` 随机失败 | 开了多副本但**没有共享任务表** | 检查 Gateway 日志中的 `task store is in-memory`，并配置共享 PostgreSQL 任务表 |
| 升级后同步调用报「会话/上下文不存在」 | MCP 依赖会话内状态，而调用被分摊到了别的副本 | 设 `GATEWAY_SPREAD_STATELESS_CALLS=false` 复现对比；长期方案是把状态移出进程 |
| HPA `TARGETS <unknown>` | `/metrics` 没开 / 没有 Adapter / 序列还没被发现 | `curl $GW/metrics \| grep mcp_active_tasks`；`kubectl get --raw /apis/external.metrics.k8s.io/v1beta1/...` |
| MCP 副本数比需要多一倍且缩不回来 | Adapter 规则用了 `sum` 而不是 `max`（多 Gateway 副本时指标被放大 N 倍） | `sum(metric)` 与 `max(metric)` 对比；`kubectl get events` 里的 `SuccessfulRescale` |
| 任务早跑完但指标不降 | 客户端没有轮询 `tasks/get` | 手动 `tasks/get` 一次，看指标是否立刻回落 |
| 某个 server 的任务永远是 `working`，而它已从快照里消失 | 任务表没开（没有 `podId` 的行只能靠孤儿清扫收尾），或宽限期还没到 | 打开 `gateway.taskStore.enabled`；看 Gateway 日志 `marked N task(s) failed after the route stayed gone` |
| 调用被 `-32000` 拒绝，`data.retryable=true` | 准入控制判定副本已满 | `data` 里有 `inFlight/capacity`；调 `ceilingMultiplier`/`syncWaitMs` 或先切回 `observe` |
| 严格下游报 `Mcp-Name` 缺失 | 下游要求 `Mcp-Name` 与 body 一致 | 平台已按 SEP-2663 发送；确认协议版本协商正确 |
| `secret is unavailable: env:NAME` | 下游凭据的 Secret 引用没配 | Console「连接」页 / `downstreamAuth` |

---

## 9. 相关文档

- 仓库目录规范与 mcp.yaml 全字段：[mcp-directory-spec.md](mcp-directory-spec.md)
- 多副本、任务路由、自动伸缩与准入：[mcp-horizontal-scaling.md](mcp-horizontal-scaling.md)
- Tasks V2 实现指南：[mcp-tasks-v2-guide.md](mcp-tasks-v2-guide.md)
- 用户身份与部门映射：[mcp-user-identity-guide.md](mcp-user-identity-guide.md)
- 架构与状态边界：[architecture.md](architecture.md)
- Kubernetes + PostgreSQL 部署（平台自身的必填项）：[k8s-postgres-deployment.md](k8s-postgres-deployment.md)
- 平台自部署与 Compose：[../README.md](../README.md)
