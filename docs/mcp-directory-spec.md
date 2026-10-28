# MCP 目录规范（平台纳管要求）

本仓库作为**统一收纳 MCP 源码的 Git 仓库**。平台会拉取该仓库、扫描其中的 MCP 目录、
在前端一键构建镜像并部署，并把部署后的 MCP 经本平台对外提供 `/mcp` 统一入口。
下面的规范决定了平台能否识别并正确打包你的 MCP。

## 1. 仓库布局（monorepo）

把每个 MCP 放在仓库的独立子目录里，子目录内自带 `Dockerfile`（必选）与 `mcp.yaml`（可选）：

```text
my-mcps/                    ← Git 仓库根（在平台“仓库”页注册）
├─ README.md                ← 建议给维护者看的说明
├─ weather/
│  ├─ Dockerfile            ← 必选：产出可运行 MCP 的镜像
│  ├─ mcp.yaml              ← 可选：声明端口/探针/环境变量/构建参数/tag/副本与伸缩
│  └─ src/...               ← 你的实现
├─ report/
│  ├─ Dockerfile
│  └─ src/...
└─ ...
```

- 也支持"仓库根即单个 MCP"：根目录放 `mcp.yaml` + `Dockerfile` 即可（mcp.yaml 缺省 `id` 时用仓库 id）。根目录只有 `Dockerfile`、其下也没有任何 `mcp.yaml` 的仓库，同样视为单个 MCP，默认 id=仓库 id。
- 平台按目录判定规则见 §3；冲突/缺失会在前端显示为"扫描提示"，不会静默猜测。

## 2. mcp.yaml 字段参考（可选，未提供则用默认值）

```yaml
# 全局唯一 id：字母/数字开头，可含 - _（也是路由 id、容器/Deployment 名）
id: weather
displayName: Weather MCP

# 可选：仅供本地源码管理器使用，正式构建和部署会忽略
development:
  runtime: node       # auto / node / python / command
  startCommand: [node, server.mjs]
  autoRestart: true  # 默认；源码变化后由平台重启当前 MCP，自带热重载工具请设 false
  envFile: .env.local # 相对当前 MCP 目录，建议加入 .gitignore
  inheritEnv: [WEATHER_API_TOKEN]
  env:
    PORT: "${PORT}"

# 镜像（默认按 <IMAGE_NAMESPACE>/<id> 自动命名）
image:
  name: registry.example.com/mcp/weather   # 可选覆盖
  tags: [v1]                               # 额外 tag（主 tag = 构建时刻的时间戳）

# 构建（默认 context="." dockerfile="Dockerfile"；路径都在本 MCP 目录内，禁止 ..）
build:
  context: .        # 相对该 MCP 目录
  dockerfile: Dockerfile
  buildArgs:
    PYTHON_VERSION: "3.12"

# 运行（HTTP MCP 必须能给出端口；其余默认）
runtime:
  port: 8080          # 容器内监听端口（1-65535），必填
  healthPath: /health # 默认；必须返回 2xx
  mcpPath: /mcp       # 默认；Streamable HTTP 的 MCP 端点
  env:                # 运行期环境变量，值必须是字符串字面量（部署时注入容器）
    LOG_LEVEL: info
    EXTERNAL_API_URL: https://api.example.com
  docker:             # Docker 驱动参数；K8s 驱动会映射（volumes→PVC 等）
    volumes: { data: /var/lib/mcp }   # 命名卷 → 容器内绝对路径
    # 需要单独指定 PVC 容量时改用对象形式；不写 size 则用平台默认（MCP_PVC_STORAGE，默认 1Gi）
    # volumes: { data: { path: /var/lib/mcp, size: 10Gi }, cache: /var/cache/mcp }
    labels: { team: example }
    resources: { cpus: 0.5, memory: 512m }
  replicas: 3          # 可选：K8s 副本数 1-100，默认 1；Docker 下不生效
  autoscaling:         # 可选：K8s 自动伸缩；不写 = 固定 replicas、无 HPA；Docker 下不生效
    enabled: true
    minReplicas: 1
    maxReplicas: 10
    targetActiveTasksPerReplica: 5
    cpuUtilization: 70 # 可选：追加一条 CPU 利用率指标（占 CPU request 的百分比）
```

- 字段均可省略并按默认值处理（id=目录名、port 8080、healthPath=/health、mcpPath=/mcp）；
  但一旦写了 `runtime:` 块，`runtime.port` 必须给出（1–65535），否则会报扫描提示。
- `development` 是可选的本地调试配置。存在时，`npm run dev:all` 可直接启动源码进程；
  Git 镜像构建和正式部署只使用 `build` 与 `runtime`，不会读取 `development.envFile`。
- 运行期环境变量怎么写、密钥为什么不写在这里，见下文两小节；**多副本与自动伸缩**见
  「多副本与自动伸缩」小节（仅 Kubernetes 生效，Docker/Compose 下被忽略）。

### 本地源码调试（development）

本地调试与正式托管共用清单和相同的目录边界；支持 `mcp.yaml` 或 `mcp.json`，只有声明 `development` 的服务会被本地进程托管。

- `startCommand` 必填，`${PORT}` 和 `${PLUGIN_ROOT}` 会在启动前替换；
- `runtime` 可为 `auto`、`node`、`python` 或 `command`；
- `envFile` 仅在本地读取，适合指向不提交到 Git 的 `.env.local`；
- `inheritEnv` 只允许指定要传入子进程的环境变量，不会整体复制 Platform 环境；
- `development.env` 覆盖同名的 `runtime.env`，用于本地非敏感差异；
- 子进程最终环境优先级（由低到高）为：宿主安全变量/`inheritEnv`、`envFile`、
  合并后的 `runtime.env` + `development.env`、Console 本地运行覆盖、平台托管变量；
- Console 覆盖保存在平台数据目录，不修改 `mcp.yaml`；支持直接值、Secret 引用和移除变量，
  保存后立即尝试应用，按最终环境只更新受影响的 MCP；提交事件同时进入后台协调队列。
  应用失败会返回错误，已保存的配置仍保留并退避重试；关闭编辑页不会取消后台应用。
  未知服务不会写入孤立覆盖。`PORT`、`MCP_PORT` 为监督器保留变量；
- Python 项目既支持 `pyproject.toml`，也支持只有 `requirements.txt` + `server.py` 的脚本型目录。
  `startCommand` 可写 `[python, server.py]` 或直接写 `[server.py]`；
- `autoRestart` 默认 `true`：平台按每个 MCP 目录中受监听文件的内容指纹判断是否需要重启，
  修改一个服务只重启该服务；相同内容重写不会重启。监听覆盖 Go/Python/JS 源码、常见依赖文件、
  HTML/CSS 等资源、`.env.*` 及声明的目录内 `envFile`（包括自定义扩展名）。忽略缓存、日志、
  `node_modules`、虚拟环境、`data`、`outputs`、`tests` 和 `docs` 等目录，不跟踪指向目录外的文件。
- 如果 `startCommand` 已使用 Air、`go run` 外层监听器或其他自带热重载的开发工具，显式设置
  `autoRestart: false`，由该工具处理源码变化，避免重复重启。命令、端口和最终环境变化仍会生效。
- 每个新进程健康后分别发布；即使 URL 不变，也会通过能力版本让 Gateway 和 Manager 重新发现工具、
  资源和提示词。启动或发布失败会重试；Secret 解析失败时保留该服务的旧进程，不以缺失凭据的环境替换。
- 已纳管目录的清单解析失败、ID 冲突或源码读取失败时，保留上次有效配置对应的进程和路由，
  在服务页显示配置错误；有效的其他服务仍可独立启动或更新。修复清单后自动重试并清除错误。
  新目录不能通过重复 ID 接管旧服务；新增但无法识别 ID 的坏清单通过 Manager 日志报告并重试。
- 删除清单、删除服务目录，或在有效清单中移除 `development`，会撤销本地托管并停止对应进程。
  不会因为此前保留过配置错误的旧进程而忽略这些明确删除操作。
- 需要替换进程时，当前先停止该服务的旧进程，再启动并等待新进程健康；这不是无缝切换。
  一个服务启动失败不会回滚或停止其他 MCP。此模式不构建或累积开发镜像。

### 一个服务容器暴露多个 MCP 端点（`runtime.endpoints`）

如果**同一个后端进程**同时挂了多个 MCP 端点（例如 `/mcp1`、`/mcp2` 分别面向不同方向/业务），
不需要拆仓库、也不需要重复部署：在 `mcp.yaml` 里声明多个端点，平台仍只构建一个镜像、部署一个工作负载
（K8s 上一个 Deployment，副本数默认 1，可声明多副本），但会把每个端点注册为**独立的网关服务**（`/mcp/:serverId`，聚合 `/mcp` 里也会各自出现）：

```yaml
id: weather
displayName: Weather

runtime:
  port: 8080
  healthPath: /health
  # 单个 MCP 端点沿用 mcpPath（默认 /mcp）；声明了 endpoints（>=2）后不能再写 mcpPath。
  endpoints:
    - path: /mcp1          # 必须 / 开头；serverId 默认 = weather-mcp1
    - path: /mcp2
      id: report           # 可选覆盖 serverId；默认 = <mcpId>-<路径段>（如 weather-mcp2）
      displayName: 报表 MCP  # 可选覆盖展示名；默认 = <displayName> (<path>)
```

规则与影响：

- `runtime.endpoints` 至少要声明**两个**端点；路径必须唯一、以 `/` 开头。单个端点请继续用 `runtime.mcpPath`。
- 端点 serverId 与 MCP id 共用同一命名空间：默认值 `${id}-${路径段}`（`weather`+`/mcp1` → `weather-mcp1`），
  可在端点里用 `id` 覆盖。与仓库内其它 MCP/端点 id 冲突、id 非法都会变成扫描提示，该 MCP 不会入库。
- 一次「构建 / 部署 / 一键部署 / 回滚」只操作这个 MCP（一个镜像、一个工作负载；Docker 下恒为一个容器）；部署成功后会按端点展开注册。
- 多端点 MCP 不能使用「自定义部署实例 id」（Console 的 MCP ID 覆盖会被禁用）——端点 serverId 由清单决定。
- 外部 Host 按 `serverId` 访问各端点：`/mcp/weather-mcp1`、`/mcp/report`（或直接走聚合 `/mcp`，遇同名冲突时改用前者）。
- 访问控制（`accessGrants`）按**端点 serverId** 授权，例如 `serverId: "weather-mcp1"`；删除该服务会级联移除它展开的全部端点。

### 多副本与自动伸缩（`runtime.replicas` / `runtime.autoscaling`，仅 Kubernetes）

这两个字段是**平台托管**的横向扩展开关：MCP 不需要接 Redis/PostgreSQL、不需要自己导出 Prometheus
指标、也不需要协调副本。**Docker/Compose 驱动下它们不生效**（见本小节末）。

```yaml
runtime:
  port: 8080
  replicas: 3          # 可选：副本数 1-100；不写 = 1（历史行为）
  docker:
    resources:
      cpus: 1          # 也是下面 cpuUtilization 的来源（K8s 上会同时写成 CPU request）
      memory: 1g
  autoscaling:         # 可选：不写 = 固定 replicas、无 HPA
    enabled: true
    minReplicas: 1     # 默认 1（平台默认 MCP_AUTOSCALING_MIN_REPLICAS）
    maxReplicas: 10    # 默认 10
    targetActiveTasksPerReplica: 5   # 默认 5
    cpuUtilization: 70 # 可选，默认关闭；占 CPU request 的百分比
```

- `replicas` 必须是 1–100 的整数；`autoscaling.maxReplicas < minReplicas` 会直接报扫描提示，不会被悄悄纠正。
- `autoscaling.enabled: true` 时**由 HPA 接管副本数**，`replicas` 不再有意义（Deployment 起步用 `minReplicas`，
  否则 HPA 第一次同步就会把它缩回去）。
- 未写的边界由平台默认值补齐；平台级 `MCP_AUTOSCALING_ENABLED=true` 会让**所有**没声明该块的 MCP 都启用。
  运维不开这个开关时，只有显式声明的 MCP 才会有 HPA。
- `cpuUtilization` 要求同时声明 `runtime.docker.resources.cpus`：Kubernetes 按 **request** 计算利用率，
  驱动会把该 `cpus` 同时写成 `requests.cpu`（**真实预留 CPU**，`maxReplicas × cpus` 必须放得下）。
  缺 `cpus` 时平台打警告并**跳过**这条指标，而不是生成一条永远 `<unknown>` 的目标。

#### 扩缩容原理

平台的自动伸缩是三层，MCP 只负责其中一层的一部分：

```text
① 部署时（Manager，控制面）
   mcp.yaml 的 runtime.autoscaling
     → Manager 生成 Deployment + HorizontalPodAutoscaler（autoscaling/v2）
        scaleTargetRef = deployment/mcp-<id>
        metrics = External mcp_active_tasks{server_id=<id>}
                  target = AverageValue(targetActiveTasksPerReplica)
                  （+ 可选的 Resource cpu Utilization，追加而非替换）
   HPA 不是 Helm/集群预置资源：MCP 的 Deployment 只在运行时由 Manager 创建，chart 无法命名它。

② 运行时的信号（Gateway，平台职责，MCP 不参与）
   Gateway 把每个任务写进共享表 task_record（含 pod_id、status='working'）
   GET /metrics 输出 mcp_active_tasks{server_id="<id>"} = 该 server 的活跃任务数
     · 数量为 0 时输出显式 0——否则 series 消失会让 HPA「取不到指标」、卡在当前规模缩不回来
     · 只有读不到任务表时才整条不输出——避免把一次数据库故障误判成「没有任务」而缩容

③ 扩缩容决策（Kubernetes 自己，平台不参与）
   Prometheus 抓 Gateway /metrics
     → Prometheus Adapter（externalRules）暴露成 external.metrics.k8s.io
     → kube-controller-manager 的 HPA controller 每约 15s 同步一次
     → 直接改 Deployment 的 scale（replicas），拉起或回收 Pod
   Gateway **不会**「请求 Manager 扩容」，Manager 也**不执行**扩容；
   它只在部署/删除时通过 client-go 管理 HPA 的生命周期。
```

- **为什么用活跃任务数而不是 CPU**：MCP 多为 IO 型代理，CPU 是滞后信号——副本可能 CPU 很闲而积压已经涨起来；
  任务数**就是**积压。同步长调用不产生任务行（任务指标对它完全瞎），所以另有可选的 `cpuUtilization` 作为
  **追加**指标：Kubernetes 对每条指标各算一个期望副本数并取**最大值**，CPU 只会让 HPA 更早扩，不会削弱任务指标。
- **扩容延迟约 20–40s**（Prometheus 抓取间隔 → Adapter relist → HPA 15s 同步 → Pod 就绪）。
  对延迟敏感的 MCP 建议 `minReplicas: 2`（常驻加温副本）；**不要**去写 `behavior.scaleUp`——Kubernetes
  默认已是「每 15s 翻倍或 +4 个 Pod」，手写一条更小的策略只会让扩容更慢。
- **缩容是安全的**：Pod 进入 Terminating 后先被标记 `draining`（不再接新任务、继续跑已有任务），
  Pod 真正消失后平台才把它残留的 `working` 任务标记为 failed。因此不要长期持有任务而不返回终态——
  那会把积压顶在副本上，也会让 HPA 一直扩。

#### 需要你满足什么

| 前提 | 说明 |
|---|---|
| 声明 `runtime.autoscaling` | 或由运维打开平台级 `MCP_AUTOSCALING_ENABLED` |
| **`tools/call` 真的返回 Tasks V2 任务对象** | 不返回任务的 MCP 一行任务都没有 → 任务指标恒为 0、HPA 永不扩（只有 `cpuUtilization` 能覆盖这类负载） |
| **保持无状态** | 多副本下同步 `tools/call` 默认按「最空闲副本」分摊；依赖「同一 HTTP 会话内跨调用状态」的实现会拿到「会话不存在」。这类 MCP 必须让运维设 `GATEWAY_SPREAD_STATELESS_CALLS=false`，或把状态移出进程 |
| 运维侧前置 | `gateway.taskStore.enabled=true` + 共享数据库、`gateway.metrics.enabled=true`、集群内有 Prometheus Adapter。缺一，HPA 取不到指标会**保持当前副本数不动**（安全但无效） |

自检：`kubectl get hpa` 看 `TARGETS` 是否给出数值（`<unknown>` 说明指标链路没通），
`kubectl get pods -l mcp-platform/instance=<id>` 看副本是否真的扩起来。

#### Docker/Compose 下：字段被忽略，但有一个例外

- Docker 驱动不读 `replicas` / `autoscaling`，**不会**多起容器（`docker run` 参数与之前完全一致），
  Compose 本身也没有 HPA。字段写了不报错，只是没有效果，Compose 侧无需为此改任何配置。
- **唯一的耦合是准入控制**：只要声明了 `autoscaling`（或平台级打开了 `MCP_AUTOSCALING_ENABLED`），
  平台会把 `targetActiveTasksPerReplica` 随路由下发给 Gateway，用于推导**每副本上限**。准入默认 `off`
  （零影响）；若运维开了 `GATEWAY_ADMISSION_MODE=enforce`，Docker 下就会出现「有上限、却没有东西给它
  扩容」→ 负载高时调用方收到可重试的 `-32000` 拒绝。**单机 Compose 部署建议不要声明 `autoscaling`**，
  或确保准入保持默认关闭。

运维视角的完整说明（全部开关、指标聚合算子、故障排查）见
[MCP 横向扩展](mcp-horizontal-scaling.md)。

### 运行期环境变量（runtime.env）

`mcp.yaml` 声明仓库默认值，部署弹窗可在不修改源码的情况下覆盖。具体约定：

- MCP 需要的运行期配置/口令统一写在该 MCP 目录 `mcp.yaml → runtime.env`，值为**字符串字面量**（如 `LOG_LEVEL: info`）。
- 平台部署时把 `runtime.env` 逐项注入容器：Docker 驱动执行 `docker run --env <KEY>=<value>`，
  K8s 驱动映射为 Deployment 的 `env`。**不声明就没有**，进程不会凭空拿到。
- Console 的“部署 / 构建并部署”会展示这些默认值，并允许新增、覆盖或移除变量；覆盖配置随部署记录保存，重试和镜像回滚继续使用同一套运行配置。
- 普通覆盖值以字面量保存；敏感值应选择 Secret 引用（`env:NAME`、`file:/absolute/path` 或平台 secret 名），平台只持久化引用并在启动容器前解析真实值。
- 服务代码要真的去读取变量（示例 `server.py` 用 `os.environ.get("PORT", "8080")`）；
  进程实际监听端口必须等于 `runtime.port`——健康检查与网关登记都按它。
- `build.buildArgs` 只是镜像**构建期** `ARG`，不会进入运行容器；不要用它传运行期变量。

### 密钥与敏感信息

- mcp.yaml 会随仓库进入 Git，**不要把 API Key、口令、Token 等写进 mcp.yaml 或 Dockerfile**
  （`ENV` 写死同样会进 Git 与镜像层）。
- 平台侧 secret 是独立机制：统一 secret-ref 引用（`env:<变量名>`、`file:<绝对路径>`、Docker Secret 名），
  目前用于 Git 拉取凭据、下游 MCP 认证等场景（见[状态与密钥边界](architecture.md#状态与密钥边界)）。
  `mcp.yaml` 的 `runtime.env` 只接受字面值；敏感配置应在部署弹窗中使用 Secret 引用，不要提交明文。

## 3. 平台扫描判定规则（务必理解）

| 目录内容 | 判定 |
|---|---|
| 含 `mcp.yaml` + 对应 Dockerfile | 该目录是一个 MCP，**不再深入子目录** |
| 只含 `Dockerfile`，且其下**没有**任何 `mcp.yaml` | 该目录是一个 MCP（默认 id=目录名、port 8080；**仓库根**时为 id=仓库 id） |
| 含 `Dockerfile`，但其下有 `mcp.yaml` | 视为“分组目录”，忽略它的 Dockerfile，只纳管子目录 MCP（前端会给提示） |
| 含 `mcp.yaml` 但缺 Dockerfile / 清单解析失败 | 报扫描提示，**不生成** MCP 条目 |
| 点开头的目录（`.git`、`.venv` 等） | 跳过 |
| id 重复 / 目录名不合法（空格等） | 报扫描提示，保留先发现的条目 |

## 4. 镜像与部署语义

- 镜像命名：`<IMAGE_NAMESPACE>/<mcp-id>`，例如 `registry.example.com/mcp/weather`。
- tag：构建默认用构建时刻的时间戳作为 tag（如 `20250907-193312`，每条构建可直接部署），再加上 mcp.yaml 声明的 tags；**不自动打 git 短 commit 与 `latest`**（控制镜像 tag 数量）。
- Console 发起“仅构建”或“构建并部署”时，会把当前显示的完整 Git commit 固定到任务中；即使随后跟踪分支前进，本次构建和失败重试仍使用该 commit。直接调用构建或流水线 API 时可传 `ref`（40 位 Git commit）；不传则沿用仓库跟踪分支。
- “部署已有镜像”按仓库、MCP 和 tag 查找平台内唯一的成功构建记录，使用该记录保存的镜像仓库、digest 与 `mcp.yaml` 清单快照；不会用当前分支的运行配置去部署旧镜像。找不到构建记录、清单不完整，或复用的声明 tag 对应多次构建时，接口会拒绝部署；优先使用构建任务生成的唯一主 tag。
- 实例**只加入平台内部网络（不对外暴露端口）**，健康检查通过后才登记进网关路由；
  外部 agent 只通过平台 `/mcp` 或 `/mcp/<mcp-id>` 访问。
- 运行期 env 由 mcp.yaml `runtime.env` 与部署覆盖合并后注入（见 §2「运行期环境变量」小节）；
  不要把敏感信息写死在镜像里，也不要提交进 mcp.yaml，应使用平台 Secret 引用。
- 副本数与自动伸缩（`runtime.replicas` / `runtime.autoscaling`）**只在 Kubernetes 驱动生效**：Docker/Compose
  下不会多起容器（字段被忽略、不报错）；在 Kubernetes 上它决定 Deployment 的副本数，并可能生成 HPA。
  原理与前置条件见 §2「多副本与自动伸缩」小节。

## 5. Dockerfile 要求

- 最终镜像必须能启动一个 **Streamable HTTP MCP**（HTTP JSON-RPC，不是 stdio），监听 `0.0.0.0:<runtime.port>`；
- 启动后 `GET <healthPath>` 返回 2xx（作为健康门槛；如果 SDK 不提供，请在服务里加一个）；
- 建议非 root 用户运行；业务日志输出到容器 stdout/stderr 即可。
- 建议统一容器时区为**上海（Asia/Shanghai）**：`ENV TZ=Asia/Shanghai`，Debian/Ubuntu slim 基础镜像需先安装 `tzdata`（下方示例已含）。日志与定时任务按 CST 运行，不受宿主机/UTC 时区影响。

### Python 最小可运行示例（FastMCP）

```dockerfile
FROM python:3.12-slim

# 平台约定：统一上海时区（日志/定时任务按 CST，不随宿主机漂移）
ENV TZ=Asia/Shanghai
RUN apt-get update && apt-get install -y --no-install-recommends tzdata \
    && ln -snf /usr/share/zoneinfo/Asia/Shanghai /etc/localtime \
    && echo Asia/Shanghai > /etc/timezone \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /srv/mcp
COPY requirements.txt ./
RUN pip install --no-cache-dir -r requirements.txt
COPY server.py ./
EXPOSE 8080
CMD ["python", "server.py"]
```

```python
# server.py —— mcp python SDK 1.x 的 Streamable HTTP 传输；依赖见 requirements.txt
import os

from mcp.server.fastmcp import FastMCP
from starlette.responses import JSONResponse

PORT = int(os.environ.get("PORT", "8080"))

# host / port 是 FastMCP 的“构造函数”参数，不是 run() 的参数
mcp = FastMCP("weather", host="0.0.0.0", port=PORT)

@mcp.tool()
def get_weather(city: str) -> str:
    """返回指定城市的天气（示例工具）。"""
    return f"{city}: 晴, 26°C"

# FastMCP 不自带 /health：平台的 readiness 探针打的就是 runtime.healthPath，
# 必须自己注册，否则探针永远不过、容器不会被登记进网关路由。
@mcp.custom_route("/health", methods=["GET"])
async def health(_request):
    return JSONResponse({"status": "ok", "service": "weather"})

if __name__ == "__main__":
    # transport 只接受 stdio / sse / streamable-http（没有 "http"）
    mcp.run(transport="streamable-http")
```

```text
# requirements.txt —— 必须 pin 1.x：mcp 2.x 把 FastMCP 改名为 MCPServer 并调整了传输 API
mcp>=1.0,<2
uvicorn>=0.30
```

> 说明：`examples/mcp-monorepo/weather` 提供了上述完整骨架（含 `/health` 注册与 1.x pin）。
> 各 SDK 版本的默认路径/参数可能有差异，以“容器内实际可 2xx 的 health 路径 + 实际 MCP 端点”为准，
> 在 `mcp.yaml` 里声明即可。

### Node/TypeScript 提示

使用 `@modelcontextprotocol/sdk` 的 Streamable HTTP 服务器，并自行提供一个返回 2xx 的
`/health` 处理器；同样把实际端口与路径写进 `mcp.yaml`。

## 6. 提交流程建议

> 产品内速查：平台“仓库”页右上角「接入规范」按钮内置了本文的速查模板
> （仓库布局 / mcp.yaml 模板 / 最小 Dockerfile，均带一键复制），可直接照着写；
> 字段与默认值以本文为准（产品内模板可能滞后于本文）。

1. 在本地按上面结构放好代码，**自测**：`docker build` 成功；本地起容器后
   `curl -i http://127.0.0.1:<port>/health` 为 2xx；
2. push 到统一 Git 仓库（保持目录名/`id` 稳定，方便回滚与版本对照）；
3. 在平台“仓库”页 **同步**，检查“扫描提示”为空；
4. 在该仓库“MCP 列表”页签点 **构建**，构建成功后到“构建”页签的完成记录上点 **部署** 发布；外部 agent 连平台 `/mcp` 即可发现并调用该 MCP。

## 7. 平台侧约定速查

- 目录扫描、构建、部署的完整架构见 [`README.md`](../README.md)；
- 多副本、Pod 级任务路由与自动伸缩的运维全貌见 [MCP 横向扩展](mcp-horizontal-scaling.md)；
- 平台保留的 `_meta` 键（`com.mcp-platform/user-context`、`com.mcp-platform/request-id`）会注入每次
  工具/资源/提示词请求，客户端无法伪造，业务侧可按需读取做用户维度处理。
- 用户上下文中的平台部门由 `departmentId` 与 `departmentName` 成对表示；前者用于业务关联，后者用于
  展示。Python 和 TypeScript 项目可分别复制 [`platform_user.py`](../examples/platform-user/platform_user.py) 与
  [`platform_user.ts`](../examples/platform-user/platform_user.ts) 作为读取参考，不要在业务 Tool 中自行解析 JWT。

## 仓库注册与同步

生产环境可用声明式 JSON 文件管理仓库。设置 `MCP_REPOSITORIES_FILE` 后，文件中的 `repositories` 数组是仓库定义的唯一来源；Manager 启动时读取、校验并同步启用的仓库。修改文件后需要重启 Manager。控制台仍显示仓库状态并允许手动同步，但不提供仓库新增、编辑和删除；相应 API 返回 409。

```json
{
  "version": 1,
  "repositories": [
    {
      "id": "team-mcps",
      "url": "https://git.example.com/team/mcps.git",
      "ref": "main",
      "auth": "https-token",
      "secretRef": "env:MCP_GIT_TOKEN",
      "enabled": true,
      "mcpSelection": { "mcpIds": ["weather-mcp"] }
    }
  ]
}
```

`mcpSelection.mcpIds` 填仓库**顶层目录名**。不填则检出并扫描全部目录。仓库凭据通过 `secretRef` 引用环境变量或文件，不要把令牌和私钥写入 JSON。仓库从文件中移除时，目录记录会移除，但已有工作区不会自动删除；需要时由运维人员清理。未设置 `MCP_REPOSITORIES_FILE` 时保持原有的控制台/API 管理方式。

仓库 `ref` 使用短名称时保留分支优先、tag 次之的兼容规则。需要消除同名歧义时，使用 `refs/heads/<分支>`、`refs/tags/<标签>` 或完整 40 位 commit。显式引用不存在会报告同步错误，不会部署同名的另一类引用。

### Docker Compose

将 `deploy/docker/repositories.example.json` 复制为 `deploy/docker/repositories.json` 并修改仓库信息，通过环境变量 `MCP_GIT_TOKEN` 提供示例中的 HTTPS 凭据，然后使用两个 Compose 文件启动：

```sh
docker compose -f deploy/docker/compose.yaml -f deploy/docker/compose.repositories.yaml up -d
```

附加 Compose 文件把仓库文件只读挂载到 Manager。相对挂载路径按第一个 Compose 文件所在目录解析。

### Kubernetes / Helm

在 Helm release 的 namespace 创建包含 `repositories.json` 键的 ConfigMap，再设置 `git.repositoriesExistingConfigMap` 为该 ConfigMap 名称。Chart 会只读挂载文件并设置 `MCP_REPOSITORIES_FILE`。示例中的 HTTPS Token 可放在 key 为 `token` 的 Secret，再设置 `git.httpsTokenExistingSecret`；SSH 仓库可使用 `git.existingSecret` 或仓库专属密钥。

```sh
kubectl -n mcp-platform create configmap mcp-repositories --from-file=repositories.json=deploy/docker/repositories.json
kubectl -n mcp-platform create secret generic mcp-git-token --from-file=token=/path/to/token-file
helm upgrade --install mcp-platform deploy/helm/mcp-platform -n mcp-platform \
  --set git.repositoriesExistingConfigMap=mcp-repositories \
  --set git.httpsTokenExistingSecret=mcp-git-token
```

修改 ConfigMap 后重新部署/重启 Manager 才会重新读取文件。

### 同步与传输量

普通分支或标签通过远端引用定位。配置 `mcpSelection` 且远端支持 Git `filter` 时，Manager 以 `blob:none` 部分克隆浅抓取所选引用最近一层提交，再补取根目录文件及所选顶层目录中的 blob。后续更新同样使用过滤抓取，并只补取新出现的所选文件。未选目录的树结构仍会传输，但其文件内容不会传输；这能减少大型仓库中未选目录的网络下载量和本地存储。构建时只导出目标 MCP 所在顶层目录和根文件，不要求补齐整个仓库。

按对象 ID 补取 blob 需要远端允许请求可达对象（例如自建 Git 服务配置 `uploadpack.allowReachableSHA1InWant=true`）。远端虽支持过滤却拒绝此请求时，Manager 回退为抓取该提交的完整浅层 pack，确保同步可用，此次同步不会获得按目录节省 blob 流量的收益。远端不支持 `filter` 时回退为仅选定引用的普通浅克隆。未配置 `mcpSelection` 时使用普通浅克隆。

远端不支持浅抓取时，首次克隆回退为仅选定引用的完整历史；这时仍能避免拉取其他分支。过滤抓取也会在远端不支持浅抓取时保留 `blob:none`，但会抓取该引用的完整历史元数据。

固定 40 位提交 SHA 没有可用的分支或标签引用，保留完整抓取以确保能够解析；本地路径和 `file://` 仓库也保留完整复制行为。已有完整检出的仓库不会自动转换为部分克隆或缩小历史磁盘占用；需要重建该仓库的 Manager 检出目录才能享受新的传输策略。
