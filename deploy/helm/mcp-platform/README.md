# mcp-platform Helm chart

部署 MCP Platform 的 Kubernetes 形态。平台只有两个角色：

- **manager（控制面 + 执行面 + 管理 UI，单副本）**：Git Catalog、构建/部署工作流、期望状态、ACL、
  路由快照与管理 API，并在**同一进程内**持有执行面（Docker / Kubernetes 驱动、BuildKit 构建）。
  内嵌的管理 UI 静态产物由 Manager 在同一端口提供，因此只有一个管理入口。Manager 镜像里
  **没有任何 CLI**（`deploy/docker/Dockerfile.manager-go`）——基础镜像是 distroless/static，
  没有 shell、没有包管理器：Kubernetes 驱动与网关节点发现走 client-go，直接使用挂载进 Pod 的
  service account；Docker 驱动走 Engine API（moby client）；镜像构建走 BuildKit 网关协议
  （buildkit/client + `dockerfile.v0` 前端）；catalog 同步走 go-git（SSH 私钥在进程内解析）。
  所以 chart 不需要 init 容器、不需要第三方 kubectl 镜像，也不再有 `INSTALL_KUBECTL` 这类构建开关。
  因为状态与执行都在这里，chart 强制 `manager.replicas=1` 并采用 `Recreate` 策略。
- **gateway（MCP 数据面，可任意多副本）**：无状态。轮询 Manager 的路由快照，对外提供
  `/mcp`、`/mcp/:serverId` 与短期签名文件下载。每个副本只持有私有 LKG（`emptyDir`），
  不挂状态卷、不持有集群凭据。

MCP 实例由 Manager 的 Kubernetes 驱动创建为 `Deployment + ClusterIP Service + 可选 PVC`，不公开端口。

## 安装

```bash
helm install mcp deploy/helm/mcp-platform \
  --set image.repository=registry.example.com/mcp/manager-go \
  --set image.tag=latest \
  --set gatewayImage.repository=registry.example.com/mcp/gateway-go \
  --set gatewayImage.tag=latest \
  --set auth.existingSecret=mcp-platform-auth \
  --set auth.mode=trusted-gateway
```

## 关键 values

见 `values.yaml`。要点：

- `image.*` / `gatewayImage.*`：两个独立镜像（`Dockerfile.manager-go` / `Dockerfile.gateway-go`），
  默认 `mcp-platform/manager-go` 与 `mcp-platform/gateway-go`。
- `auth.existingSecret`：生产环境推荐引用外部 Secret。**必需** key：
  `internal-service-token`、`gateway-control-token`、`gateway-download-secret`。**可选** key：
  `manager-gateway-token`（独立 OIDC 服务账号；缺失时复用控制凭据做只读能力探测）、
  `gateway-download-secret-previous`（仅在轮换下载签名密钥期间需要，缺失时 Gateway 仍可启动）。
  不引用外部 Secret 时，Helm 要求显式设置这些值，并在安装时创建 release Secret。
- `auth.mode`：`trusted-gateway`（外部网关已验证 JWT）、`keycloak`（需三个 KEYCLOAK_*）
  或 `none`（纯内网、不做用户认证，用 `auth.anonymousSubject` / `auth.anonymousRoles` 指定身份）。
  `auth.mode` 只管用户认证；`auth.gatewayControlToken` 是独立的服务间凭据，任何模式下都必填。
- `gateway.fastdb.*`：可选的部门映射。Gateway 使用 Platform 自己的 FastDB 协议，把 JWT 中的
  `wecom_department_ids` 映射为 `public.department.dept_id`；设置 `serviceUrl` 时必须同时设置
  `database` 和 `existingSecret`（Token key 默认 `access-token`）。该配置与 data-entry MCP 无关。
- 旧配置里的部门 `strategy` / `priorityIds` 会在 Manager 启动时移除；多个企微部门按 JWT 顺序
  取第一个有效数据库映射。
- `git.existingSecret`：可选的 Git SSH 私钥 Secret，key 固定为 `private-key`。Manager 扫描仓库与
  构建镜像都读取它。它是**平台级兜底密钥**：只有自己没有部署密钥的仓库才会用到。
- `git.repositoriesExistingConfigMap`：可选的声明式仓库配置 ConfigMap，需包含 `repositories.json`。
  启用后仓库定义由文件管理，Console/API 不允许直接增删改；格式、挂载方式与同步边界见
  [Git 仓库配置与同步](../../../docs/mcp-directory-spec.md#仓库注册与同步)。
- `git.httpsTokenExistingSecret`：可选的 HTTPS Git Token Secret，key 为 `token`，注入为
  `MCP_GIT_TOKEN`，供仓库配置中的 `secretRef: env:MCP_GIT_TOKEN` 使用。
- `git.sshSecretRef`：平台级兜底密钥的 secret-ref（`MCP_GIT_SSH_SECRET`），如 `env:GIT_DEPLOY_KEY`
  或 `file:/run/secrets/git/private-key`。留空时回退到 `git.existingSecret`。
- `git.sshKeyDir` / `git.sshKeyExistingClaim`：部署密钥的存放目录（`MCP_SSH_KEY_DIR`）。留空沿用平台
  默认 `<MCP_DATA_DIR>/ssh`（`state.enabled=true` 时即状态卷），无需额外卷。目录要放在 `/app/state/`
  之外时必须同时给出 `sshKeyExistingClaim`——否则私钥只落在容器文件系统上，重启后重新生成，
  Git 服务上已配置的公钥会全部失效，chart 会直接拒绝渲染：
  `git.sshKeyDir is set outside the state volume but git.sshKeyExistingClaim is empty`。
  另外，在 Console「设置 → Git 仓库」把仓库认证方式选为 SSH Key 并点「生成密钥对」，会为该仓库生成
  一把专属密钥，并优先于上面两级兜底密钥（Gitea 等的部署公钥只能绑定单个仓库，一把共享密钥不够用）。
- `imageNamespace`：MCP 构建/部署使用的镜像命名空间。
- `manager.builderName`：Settings 页显示的构建器名称。它现在只是一个标签：Manager 直接对
  `buildkitd.address`（`tcp://<release>-buildkitd:1234`）说 BuildKit 网关协议，没有需要创建的
  builder 对象，也不再往 `$HOME/.docker` 写 builder 定义。
- `manager.database.*`：可选的 PostgreSQL 状态后端。`existingSecret`（key 默认 `database-url`）
  或 `url` 二者其一；设置后 Manager 注入 `DATA_BACKEND=postgres` + `DATABASE_URL`。
  `migrateJson=true` 会在首次启动时把旧 JSON 状态一次性导入。
- `manager.auditRetentionDays`：审计日志保留天数（仅 PG 形态，默认 90，`0` = 永久保留）。
  审计写入按天分区的 `mcp_platform.audit_event`，Manager 建分区并丢弃过期分区；Gateway 只追加。
- `manager.maxJsonBodyBytes`：请求体大小上限（`MAX_JSON_BODY_BYTES`，默认 16MiB）；大文件上传场景调大。
- `manager.gatewayApplyTimeoutMs`：Manager 等待 Gateway 应用新路由快照并重读工具/资源/提示词
  的时间上限（`GATEWAY_APPLY_TIMEOUT_MS`，默认 15000）。
- `manager.buildTimeoutMs` / `manager.deployHealthTimeoutMs`：单次镜像构建墙钟上限
  （`MCP_BUILD_TIMEOUT_MS`，默认 20 分钟）与 MCP 实例部署健康等待上限
  （`MCP_DEPLOY_HEALTH_TIMEOUT_MS`，默认 120s）。
- `manager.dockerConfigSecret`：含 docker registry 凭据（key `config.json`）的 Secret，
  用于向 Harbor/ACR 等推送；未配置则只能匿名推送。该 Secret **直接以只读方式挂到
  `DOCKER_CONFIG`**：Manager 只读不写（构建会话的 authprovider 与部署时的镜像拉取都从这里取凭据），
  所以既不需要 init 容器先 `mkdir && cp`，也不需要可写卷——镜像里没有 shell，那个 init 容器
  形态已经无法运行。云仓库 IRSA/assume-role（如 ECR）需要额外 credential helper。
- `manager.hostAliases`：同上（`[{ip, hostnames}]`），用于 Manager **自己**发起的连接——例如目录同步
  要克隆的私有 Git 域名只写在节点 `/etc/hosts` 里时。
- `manager.environmentId`：执行域标识。同一个执行域必须对应同一个 Kubernetes 集群或同一套共享
  运行时，不得把使用独立 Docker daemon 的不同主机放进同一个执行域。
- `manager.provider`：仅 `kubernetes`（默认）。chart 不挂载节点 Docker socket，而 Manager 以 Pod
  形式探测容器在 docker bridge 上的 IP，因此 `docker` 驱动在集群内不可达——模板会对该取值直接渲染失败；
  需要 docker 驱动请用 Compose 形态（`deploy/docker/compose.yaml`）。
- `manager.gatewayNodes`：设置页展示并探测的 Gateway 节点列表（逗号分隔，可带标签）。留空则只探测
  Gateway Service 一次，`gateway.replicas > 1` 时只会看到其中一个副本。列表第一项（留空时为
  `GATEWAY_INTERNAL_URL`）同时作为服务页“集群内服务 / 集群内网关”调用入口（`<该项>/mcp/<serverId>`
  和 `<该项>/mcp`），因此默认渲染成带命名空间的
  Service 名 `http://<fullname>-gateway.<namespace>.svc:<port>`，任何命名空间都能解析。
- `buildkitd.*`：集群内常驻构建 daemon（Deployment + 缓存 PVC + Service）。
  - 默认 `rootless=false, privileged=true`，对应 rootful BuildKit 的常见 Kubernetes 部署；
  - 禁止 privileged 时用 `rootless=true, privileged=false`（`moby/buildkit:rootless`，需节点支持非特权用户命名空间）；
    此时缓存 PVC 会挂到该镜像的 `$HOME/.local/share/buildkit`，而不是 `/var/lib/buildkit`；
  - `image.tag` 留 `latest` 时，rootless 模式使用 `rootless` 移动 tag；要固定版本必须写成
    `<version>-rootless`（普通版本 tag 是 rootful 镜像，chart 会拒绝渲染），否则会以非 root 拉起 rootful daemon 而崩溃；
  - 使用外部构建基础设施时设置 `enabled=false` 并通过 `address` 提供 BuildKit endpoint。
  - `config`：内联 `buildkitd.toml`，chart 生成 ConfigMap 并挂到 `/etc/buildkit/buildkitd.toml`，
    Pod 模板带 `checksum/config` 注解，所以 `helm upgrade` 改配置会自动重建 daemon（BuildKit 只在进程启动时读该文件）。
    MCP 的 `Dockerfile` 里 `FROM python:3.12-slim` 之类基础镜像由 buildkitd 自己拉取，走不到宿主
    `/etc/docker/daemon.json`；集群节点访问 Docker Hub 不通时必须在这里配 mirror：

    ```bash
    helm upgrade mcp deploy/helm/mcp-platform \
      --set 'buildkitd.config=[registry."docker.io"]\n  mirrors = ["https://docker.m.daocloud.io", "https://docker.1ms.run"]'
    # 或写进 values 文件（推荐，可读性更好）：
    #   buildkitd:
    #     config: |
    #       [registry."docker.io"]
    #         mirrors = ["https://docker.m.daocloud.io", "https://docker.1ms.run"]
    ```

    验证是否生效（未挂载时第一条输出为空）：

    ```bash
    kubectl exec deploy/<release>-mcp-platform-buildkitd -- cat /etc/buildkit/buildkitd.toml
    kubectl exec deploy/<release>-mcp-platform-buildkitd -- sh -c 'wget -q -O- https://docker.m.daocloud.io/v2/ | head -c 40'
    ```

    推送目标是自己搭的明文 HTTP registry（如 `<host>:5000`），再加一段
    `[registry."<host>:5000"]` + `http = true` / `insecure = true`。
  - `hostAliases`：给 buildkitd Pod 追加 `/etc/hosts` 记录（`[{ip, hostnames}]`）。只存在于**节点**
    `/etc/hosts` 里的仓库域名（kubespray/kubeasz 的本地仓库 `easzlab.io.local:5000` 是典型）Pod 解析不到：
    Pod 走 CoreDNS/NodeLocalDNS，报
    `dial tcp: lookup easzlab.io.local on 169.254.20.10:53: no such host`。
    这条报错里的 `https://` **不代表** `http = true` 没生效：`insecure = true` 时 BuildKit 先按
    `https://` 建连，TLS 握手失败后才回落 `http://`（`util/resolver.fillInsecureOpts` 的 httpFallback），
    所以明文仓库报 `https://` 属正常——真正卡住的是 DNS。

    ```bash
    # 节点上的解析结果，Pod 里要用同一个 IP
    getent hosts easzlab.io.local
    helm upgrade mcp deploy/helm/mcp-platform \
      --set 'buildkitd.hostAliases[0].ip=10.0.0.10' \
      --set 'buildkitd.hostAliases[0].hostnames[0]=easzlab.io.local'
    # values 写法：buildkitd.hostAliases: [{ip: 10.0.0.10, hostnames: [easzlab.io.local]}]
    ```

    节点上若解析到 `127.0.0.1`，**不能照抄**：kubeasz 的 `ezdown` 正是往每台节点的 `/etc/hosts` 写
    `127.0.0.1 easzlab.io.local`，而它的 `local_registry` 容器是 `--network host` 跑的、实际监听在节点的
    `0.0.0.0:5000`，所以要填**仓库所在宿主机的 LAN IP**（Pod 里的 `127.0.0.1` 是 Pod 自己）。
    也可以让 `imageNamespace` 直接用 `<ip>:<port>` 彻底绕开域名，但前提是各节点 containerd/docker 的
    insecure-registries 放行的是这个 `IP:端口`——kubeasz 默认只放行 `easzlab.io.local:5000` 这个名字，
    否则 kubelet 拉不动。
    另一个等价修法是在集群 DNS 里登记该名字（kubespray 的 `dns_etchosts`，或 CoreDNS Corefile 的
    `hosts` 段），一次生效于所有 Pod。
- `gateway.replicas`：数据面副本数；每个副本持有私有 LKG，可独立扩缩容。
- `gateway.publicBaseUrl`：外部实际访问 Gateway 的 HTTPS Origin，用于生成短期签名下载链接。
- `gateway.database.*`：跨副本共享存储（多副本强烈建议）。`existingSecret`（key 默认
  `database-url`）或 `url` 提供连接串，**可以直接复用平台库**；两者都留空时会自动复用
  `manager.database.*`。Gateway 读写 `mcp_platform.learned_resource`（`table` 可覆盖），
  并向 `mcp_platform.audit_event` 追加审计。表由 Manager 创建，Gateway 不需要 DDL 权限，
  因此需要隔离时只要一个专用角色：
  `GRANT USAGE ON SCHEMA mcp_platform TO mcp_gateway;`、
  `GRANT SELECT, INSERT, UPDATE, DELETE ON mcp_platform.learned_resource TO mcp_gateway;` 与
  `GRANT INSERT ON mcp_platform.audit_event TO mcp_gateway;`。
- `gateway.strategy.*` / `gateway.terminationGracePeriodSeconds` / `gateway.shutdownDrainMilliseconds`：
  滚动更新与优雅退出。默认 `maxUnavailable: 0`、`maxSurge: 1`，保持始终有副本在服务。
- `gateway.topologySpread.enabled`：按节点打散副本，单节点故障不会带走全部副本。
- `gateway.podDisruptionBudget.*`：默认 `minAvailable: 1`（仅在 `replicas > 1` 时渲染）。
- `gateway.autoscaling.*`：可选 HPA。**启用前必须设置 `gateway.resources.requests.cpu`**，
  否则 chart 直接渲染失败（没有 requests 的 HPA 不会扩缩）。CPU 对 IO 型代理是滞后信号，
  有 metrics adapter 后建议换成在途请求数等自定义指标。
- `gateway.rateLimit.*`：**节点本地**固定窗口限流。N 个副本等价于全局上限
  `max × replicas`；精确全局限流需要额外的共享计数器。
- `gateway.taskStore.*`：平台托管的 MCP Tasks V2 任务状态
  （`GATEWAY_TASK_STORE_ENABLED` / `GATEWAY_TASK_TABLE` / `GATEWAY_TASK_TTL_MS`）。
  默认 `enabled: false`，此时行为与之前完全一致（不打开任务表）。
  - 打开后（`GATEWAY_TASK_STORE_ENABLED=true`）任务记录写入 `table`
    （默认 `mcp_platform.task_record`），`ttlMs` 之后删除；MCP 自己声明的 `ttlMs` 优先。
    **必须有共享数据库**（`gateway.database.*` 或 `manager.database.*`）：没有数据库时
    Gateway 退化为进程内存，只对单副本正确，启动时会打印警告。
  - 表由 Manager 创建（平台唯一的迁移所有者）；Gateway 先查 `to_regclass`，表已存在就
    完全不发 DDL，因此受限角色只需要该表的 `SELECT, INSERT, UPDATE, DELETE`：
    `GRANT USAGE ON SCHEMA mcp_platform TO mcp_gateway;` 与
    `GRANT SELECT, INSERT, UPDATE, DELETE ON mcp_platform.task_record TO mcp_gateway;`。
  - 什么时候必须打开：任务可能经由一个 Gateway 副本创建、经由另一个副本查询；或使用下面的
    `runtime.autoscaling`（HPA 读的就是这张表的活跃任务数）；或使用
    `gateway.admission.*` 保护**任务型**调用（准入的容量口径读的也是这张表）。
  - `taskOrphanGraceMs`（`GATEWAY_TASK_ORPHAN_GRACE_MS`，默认 60000，`0` 关闭清扫）：
    一个 server 从路由快照里**持续**消失这么久之后，把它残留的 `working` 任务标记为
    failed。宽限期是必须的：Manager 只发布健康部署，一次健康检查失败就会让路由消失一个
    轮询周期，对那一次观察收尾会毁掉在飞的任务。**没有 `podId` 的行只有这条路径能收尾**
    （它们在 server 还不发布 Pod 时创建），所以设 0 意味着这些行会一直 `working` 到 TTL，
    把 HPA 的积压顶在一个已经不存在的 server 上。
- `gateway.spreadStatelessCalls`（`GATEWAY_SPREAD_STATELESS_CALLS`，默认 `true`）：
  把**同步** `tools/call` 按「最空闲副本」分摊到该 MCP 已发布的 Ready Pod，而不是固定走
  Pod 名排序的第一个连接（旧行为）。HPA 新扩出来的副本只有这样才会真正吃到流量。
  依赖「同一 HTTP 会话内跨调用状态」的**有状态 MCP 必须设为 `false`**（恢复旧行为）；
  `resources/read`、`prompts/get` 与任务型调用本来就不走分摊路径。
- `gateway.metrics.*`：Prometheus `/metrics` 端点（`GATEWAY_METRICS_ENABLED`）。
  默认 `enabled: false`；打开后暴露 MCP
  server id 与活跃任务数（`mcp_active_tasks{server_id="..."}`），只应让集群内的 Prometheus
  访问。`annotations: true` 会额外渲染 `prometheus.io/scrape` 注解（仅当集群的 Prometheus
  认识这些注解）。
- `gateway.hostRoutes`：可选的 `Host=serverId` 映射，把某域名的 `/mcp` 透明指向单服务入口。
- `gateway.connectTimeoutMs`：Gateway 连接下游 MCP 服务的超时（`MCP_CONNECT_TIMEOUT_MS`，默认 10s）。
- `gateway.requestTimeoutMs`：Gateway 转发单次下游 MCP 调用的超时（`MCP_REQUEST_TIMEOUT_MS`，
  默认 60000）。网关只有一条转发路径，所以这一个值同时约束 SDK 风格调用与 Tasks 的原始请求；
  非正值或非数字回退到 60000，而不是取消超时。它还管住下游的 `initialize` 握手，所以必须保持
  ≥ `gateway.connectTimeoutMs`（默认 10000），否则下游服务永远连不上；注意共享的下游 HTTP
  transport 不再单独设 30s 的响应头上限。`resources/read` 与 `prompts/get` 也使用这一请求超时，
  不再被额外的 30s 上限截断；`tools/call` 和 Tasks 仍有 5 分钟的外层操作上限。
- `runtime.imagePullSecret` / `runtime.storageClassName` / `runtime.namespace`：MCP 实例
  Deployment 的拉取密钥、存储类与目标命名空间（留空 = release 命名空间）。
- `runtime.pvcStorage`：MCP 实例每个 mcp.yaml 卷的默认 PVC 容量（`MCP_PVC_STORAGE`，默认
  `1Gi`）；卷自身声明的 `size` 优先。注意 PVC 只能扩容不能缩容，且扩容需要 StorageClass
  打开 `allowVolumeExpansion`。
- `runtime.defaultCpu` / `runtime.defaultMemory`：MCP 实例 manifest 未声明资源时的默认值
  （`MCP_DEFAULT_CPU` / `MCP_DEFAULT_MEMORY`，默认 `1` / `512m`；memory 接受 `<n>[kmg]`）。
- `runtime.podRefreshIntervalMs`：Manager 在 Kubernetes 上重新读取 MCP Pod 列表的间隔
  （`MCP_POD_REFRESH_INTERVAL_MS`，默认 15000，`0` 关闭）。缩短它能让缩容/故障更快被 Gateway
  看到，代价是更频繁的 Kubernetes API 调用（client-go 列 Pod，镜像里没有 kubectl）。
- `runtime.defaultReplicas`：MCP 实例 manifest 未声明 `runtime.replicas` 时的副本数
  （`MCP_DEFAULT_REPLICAS`）。`0`（默认）保持历史的 1 副本。调大它之前请先打开
  `gateway.taskStore.enabled`：没有共享任务状态时，Tasks V2 的任务无法在另一个副本上续查。
- `runtime.autoscaling.*`：平台级 MCP 自动伸缩默认值（`MCP_AUTOSCALING_*`）。MCP 自己的
  `runtime.autoscaling` 块永远优先；这里决定**没有声明该块**的 MCP 怎么办，所以
  `enabled: true` 会对所有 MCP 生效。
  - HPA **不是**本 chart 渲染的资源：MCP Deployment 只在运行时由 Manager 创建，chart 无法
    命名它们。这些值会变成 Manager 的环境默认值，由 Manager 的 Kubernetes 驱动为每个 MCP
    生成 `autoscaling/v2` HPA。
  - 指标是外部指标 `mcp_active_tasks`（`metric` 可改名），来源是 Gateway 的
    `gateway.metrics.enabled`，并且该值是从 `gateway.taskStore.enabled` 的任务表聚合出来的；
    两者缺一，chart 直接渲染失败。集群里还需要装有能把它暴露成外部指标的 Prometheus Adapter，
    没有 adapter 时 HPA 取不到指标、`TARGETS` 显示 `<unknown>`，并**保持当前副本数不变**
    （不是回落到 `minReplicas`）——安全但无效。
  - 指标在任务数为 0 时输出显式 `0` 而不是消失，这样缩容才能发生；只有在任务表**读取失败**时才
    整条不输出，避免把一次故障误判成“没有任务”而缩容。
  - `cpuUtilization`（默认 `0` = 关闭，环境变量 `MCP_AUTOSCALING_CPU_UTILIZATION`）：额外**追加**一条
    CPU 利用率指标，占容器 CPU **request** 的百分比。任务指标看不见**同步长调用**（它们不产生任务行），
    这条就是给那类负载用的；多条指标取期望副本数的最大值，所以 CPU 只会让 HPA 更早扩，不会削弱任务指标。
    要求 MCP 声明 `runtime.docker.resources.cpus` —— 驱动会把 limit 同时写成 `requests.cpu`，
    因此**会真的预留这些 CPU**，`maxReplicas × cpus` 必须放得下；没声明 `cpus` 时 Manager 打警告并跳过该指标。
    不想预留 CPU 就不要打开它（平台只生成 `Utilization` + 自动 request 这一种形态，不支持 `AverageValue` 目标）。
    默认关闭，升级不会改变任何既有 HPA。**不要**为此另写 `behavior.scaleUp`：Kubernetes 默认已是
    「每 15s 翻倍或 +4 个 Pod」，自己写一条更小的策略只会让扩容更慢。
  - 缩容由 Phase 3 的 Pod 级任务追踪保证安全：先标记 `draining`（不再接新任务、继续完成
    已有任务），Pod 真正消失后才把它剩下的任务标记为失败。
- `gateway.admission.*`：准入控制（`GATEWAY_ADMISSION_*`），默认 `mode: "off"`，即完全不改变行为。
  HPA 扩出副本需要 20–40s（指标链路 + Pod 就绪），这期间它是唯一保护已打满副本的手段：
  **任务型调用立即返回可重试错误**（任务槽位以分钟计，等待无意义），**同步调用等待
  `syncWaitMs`（默认 3000ms）后同样可重试地失败**，等待队列每个 MCP 最多 `maxQueue` 个。
  - `mode: "observe"` 会算出同样的结论但**照常服务**，只填 `mcp_admission_would_reject_total`
    与审计；先用它标定上限，再切 `"enforce"`。
  - 每副本上限：显式 `maxInFlightPerReplica`（0 = 不设置）优先，否则由该 MCP 随路由下发的
    autoscaling 目标推导 `max(目标+1, ceil(目标 × ceilingMultiplier))`。**它必须严格大于
    `runtime.autoscaling.targetActiveTasksPerReplica`**，否则副本均值永远达不到超目标，
    HPA 再也不会扩容 —— 准入控制会静默地关掉自动伸缩。
  - 没有 `runtime.autoscaling` 的 MCP 不受限制（除非显式设置上限）。
  - **任务侧的保护需要 `gateway.taskStore.enabled`**：容量口径是任务表里该 server 的活跃任务数。
    没有共享任务表时只有本副本正在跑的同步调用可见，任务型调用实际上不受准入限制。
  - `retryAfterMs`（默认 1000）随拒绝一起返回，`data` 里还有 `inFlight` / `capacity`
    可用来判断是"真的满了"还是上限配小了。
  - **它是每 Gateway 副本近似**，不是全局并发闸门：在途量由"共享任务表 + 本副本刚受理的调用 +
    本副本在跑的同步调用"构成，多副本时一个突发会被摊到多个副本。详见
    `docs/mcp-horizontal-scaling.md` §6。
- `state.*`：Manager 自有状态 PVC，不挂载到 Gateway。只有在 Manager 把状态放在 Pod 之外时
  （即配置了 `manager.database.*`）才应设置 `enabled=false`；使用默认 JSON 后端时关闭它会导致
  重启后状态全部丢失，因此 chart 会在“关闭状态卷但没有数据库”时直接渲染失败。
- `networkPolicy.enabled`：启用工作负载入站隔离。默认不限制 egress，因为 Git、Registry、
  JWKS 和 MCP 目标是动态的。若还需直接暴露 Manager Ingress，同时设置
  `networkPolicy.allowExternalManager=true`。
- `ingress.manager.*`：管理入口（UI + `/api`，同源，必须内网受限）；`ingress.gateway.*`：MCP 与下载入口。
  两者都是**入口层**，而 Gateway 的 `/metrics` 是**无认证**的（Prometheus 无法出示平台凭据），会暴露
  server id 与任务数：它只应能从集群内网抓取。
  - chart 的 Gateway Ingress 因此只路由 `/mcp`（含 `/mcp/<id>/_download`），`/metrics` 与健康检查不在其中；
    若你用自建 Ingress/反向代理指向 Gateway Service，**必须在入口层拦掉 `/metrics`**。
  - `networkPolicy.enabled=true`（默认关）会从网络层再收一道口子，这是纵深防御，不替代入口层规则。
    容器内网可达时，集群里任何 Pod 都能读 `/metrics`，这是刻意的取舍，不要把它当成访问控制。

## 镜像与安全上下文

chart 默认部署 Go 版镜像（`deploy/docker/Dockerfile.manager-go` / `Dockerfile.gateway-go`）。
Manager Dockerfile 从干净检出自动构建并内嵌完整 Console，无须在宿主机预编译前端。
Node.js 仅用于镜像构建阶段，运行镜像不包含 Node.js。构建步骤与验证方法见[部署指南](../../../docs/k8s-postgres-deployment.md#3-构建并推送镜像)。
`values.yaml` 里与镜像实现相关的默认值都已经按它们设定，通常不需要覆盖：

```yaml
image:
  repository: mcp-platform/manager-go
  tag: latest
manager:
  runAsUser: 65532      # Go 镜像的 nonroot（uid 65532）
  runAsGroup: 65532
  fsGroup: 65532
gateway:
  runAsUser: 65532
  runAsGroup: 65532
  fsGroup: 65532
  shutdownDrainMilliseconds: 5000   # 进程内 drain；distroless 没有 sh，preStop 跑不了
```

三点需要注意：

- `manager-go` 镜像**不含任何 CLI**（distroless/static）：镜像构建走 `buildkit/client` 直连
  `BUILDKIT_ADDRESS` 的网关协议，容器部署走 moby client（docker）或 client-go（kubernetes），
  catalog 同步走 go-git，所以没有 docker CLI/buildx、git、kubectl 需要装。Kubernetes 驱动需要在
  Pod 里挂到 service account token（`manager.serviceAccount`/`automountServiceAccountToken`），
  否则部署会失败——管理 API 照常应答，但一个工作负载都建不出来。
- `gateway-go` 镜像仍是 distroless 静态镜像（它只转发流量），没有 shell，所以优雅退出
  走**进程内 drain**：收到 SIGTERM 后 `/health/ready` 先返回 503，等
  `gateway.shutdownDrainMilliseconds`（默认 5000ms）再关闭监听。窗口必须小于
  `terminationGracePeriodSeconds`，否则 Pod 会在排空完成前被 SIGKILL。
- `MANAGER_HOST=0.0.0.0` 由 chart 统一设置（见「注意事项」），用于把监听地址从默认的
  127.0.0.1 改成所有接口。

> **未在真实集群验证**：这套 Helm + Go 组合**尚未在真实 Kubernetes 集群上跑过**
> （见 `docs/archive/go-rewrite-roadmap.md` §3/§4）。上面的默认值来自镜像与 chart 的静态核对，
> 第一次上集群请按「安装」逐步验证，不要当作已验证的生产配置。

## 注意事项

- Manager 的监听地址由 chart 显式设为 `MANAGER_HOST=0.0.0.0`：Go 入口点默认只绑
  127.0.0.1，而 readiness/liveness 探针连的是 **Pod IP**，缺这一项时 Pod
  永远不 Ready、Service 没有 endpoints。
- Manager 容器挂载短期 projected Kubernetes token，经 client-go 访问 API Server（镜像里没有
  kubectl；chart 不提供 Docker runtime socket，运行驱动固定为 kubernetes）；Role/RoleBinding
  只授予 `runtime.namespace` 内的 workload 权限。
- Gateway 使用无 API token 的 ServiceAccount（`automountServiceAccountToken: false`），
  也没有任何 workload RBAC。管理 UI 由 Manager 自己提供，不是独立工作负载。
- Manager 的管理 API 使用平台账号 Session；首次访问 Console 时创建管理员。`auth.mode` 只控制
  Gateway 的 MCP 调用身份，不关闭管理账号。Chart 未注入 `MANAGER_CONSOLE_TOKEN`，管理
  Ingress 仍应使用 HTTPS 并限制来源。
- Gateway 优先订阅 Manager 主 HTTP 端口的 `GET /internal/snapshot/stream` SSE；连接失败时
  回退到 `GET /internal/snapshot` 轮询。Manager 发布后通过 Gateway 的
  `GET /internal/control-status` 确认应用修订版；没有独立控制端口。未连上的下游 MCP 由
  `GATEWAY_RECONNECT_INTERVAL_MS`（默认 15s）驱动重连。
- Gateway `/health/live` 只检查进程，`/health/ready` 在没有有效快照时返回 503。
- RBAC（Role/RoleBinding）创建在 `runtime.namespace`；若与 release 命名空间不同，
  请确认目标命名空间存在。
