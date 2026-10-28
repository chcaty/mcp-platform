# Kubernetes + PostgreSQL 部署指南

在 Kubernetes 上以 **PostgreSQL 作为唯一状态后端**部署 MCP Platform：Helm chart 位于
`deploy/helm/mcp-platform`（chart 0.3.0），运行两个工作负载——**Manager 单副本**（控制面 + 执行面 + 内嵌管理 UI）
与 **Gateway 多副本**（MCP 数据面）。

Manager 在迁移和恢复前获取 PostgreSQL 会话锁；已有 Manager 持锁时，新进程直接启动失败。连接串须使用直连或 session pooling，不能使用 transaction pooling；连接预算包含一个独立持锁连接。保持单副本与 `Recreate`，升级时等待旧进程退出。会话失效会停止当前 Manager，这项保护不提供网络分区下的自动主备切换。

相关文档：

- 架构与状态边界：[系统架构](architecture.md#状态与密钥边界)
- 逐项 values 说明（每个字段的完整语义）：[Helm Chart 说明](../deploy/helm/mcp-platform/README.md)
- 本文聚焦一件事：**哪些配置必须填、为什么、漏填会以什么方式失败**。

## 0. 必填配置项（先看这一节）

"必填"分三类，失败方式完全不同：

1. **Helm 渲染期失败**——`helm upgrade/install` 直接报错，集群上什么都没变；
2. **进程启动失败**——Pod `CrashLoopBackOff`，日志里有明确的 `Error`；
3. **静默错误**——装得上、跑得起来，但功能错（例如签名链接指向假域名）。

还有两条不属于 values、但和必填同等重要的前提：

- **Manager 使用独立的平台账号认证。** 首次打开 Console 时创建管理员账号；之后 `/api` 请求
  必须携带管理 Session，项目账号还受其分配的 MCP 范围限制。`auth.mode` 只控制 Gateway 的
  MCP 调用身份，不影响 Manager 账号。Chart 默认不配置 `MANAGER_CONSOLE_TOKEN` 这层
  Console 准入凭据，因此仍应限制 Manager Ingress 的来源，并使用 HTTPS 保护登录与 Session。
- **`auth.mode=none` 关掉的是数据面用户认证**：匿名请求会拿到 `auth.anonymousRoles`
  （默认 `mcp-admin`）。只在不可被非信任客户端访问的网络里使用。

### 0.1 PG 形态无论如何都要填

| 配置项 | 填什么 | 不填的后果 |
|---|---|---|
| `image.repository` / `image.tag` | 你实际推送的 Manager 镜像 | 默认值是 `mcp-platform/manager-go:latest`（仅本机推送过才存在），否则 `ImagePullBackOff` |
| `gatewayImage.repository` / `gatewayImage.tag` | 你实际推送的 Gateway 镜像，**与 Manager 同 tag** | 同上；两者 tag 不一致会让回滚时版本对不上 |
| `manager.database.existingSecret`（或 `manager.database.url`） | 指向含连接串的 Secret，key 默认 `database-url` | 与下一行成对出现，见下一行 |
| `state.enabled: false` | 关掉 Manager 状态卷（状态全在 PG） | 只关卷不配库 → **渲染失败**：`state.enabled=false requires manager.database.existingSecret or manager.database.url (DATA_BACKEND=postgres); the default JSON backend stores state on that volume.` |
| `imageNamespace` | MCP 构建产物的镜像命名空间，如 `harbor.example.com/mcp` | **不做启动校验**：留空回落到 `127.0.0.1:5000/mcp`，占位值 `registry.example.com/mcp` 也照单全收；错值只在构建推送（401/403）或 kubelet 拉取（`ImagePullBackOff`）时暴露 |
| `auth.existingSecret`，或 `auth.internalServiceToken` + `auth.gatewayControlToken` | 前者引用你自建 Secret；后者让 chart 生成 `internal-service-token` / `gateway-control-token` | 都不给 → **渲染失败**：`auth.internalServiceToken is required when auth.existingSecret is empty` / `auth.gatewayControlToken is required when auth.existingSecret is empty` |
| `auth.mode` | `trusted-gateway`（默认，上游验签）、`keycloak`（平台自验签）、`none`（纯内网免用户认证） | 只注入 Gateway。取值非法或 `keycloak` 缺 JWKS → Gateway 应用路由快照时抛错，副本一直不 Ready（`AUTH_MODE must be keycloak, trusted-gateway or none` / `Production Gateway requires Keycloak configuration or DEV_AUTH=true`） |
| `gateway.publicBaseUrl` | 外部真实访问 Gateway 的 Origin，如 `https://mcp-gateway.example.com` | 默认是 `https://mcp-gateway.example.com`；不改就**不报错但签名下载链接指错域名**。只有写成非法 URL（含未替换的占位符）时 Gateway 才告警并退回请求 Host 头，服务页此时也不再显示外网调用地址，只显示集群内的 Gateway Service 入口和服务直连地址 |

两个**不要改**的固定值（改了 Chart 直接拒绝渲染）：

| 配置项 | 固定值 | 原因 |
|---|---|---|
| `manager.replicas` | `1` | 否则 `manager.replicas must be 1 because Manager is a single-container control+execution plane` |
| `manager.provider` | `kubernetes` | 设为 `docker` → `manager.provider=docker is not supported by this chart: ...`（Manager 以 Pod 运行，探不到节点 daemon 上的容器桥接 IP；docker 驱动请用 Compose 形态） |

### 0.2 按功能/环境追加的必填项

| 触发条件 | 追加必填 | 不填的后果 |
|---|---|---|
| 要**构建镜像**（git hosting） | `manager.dockerConfigSecret`：含 `config.json` 的推送凭据 | 推送 401/403；未配置时只能匿名推送 |
| 仓库是**私有 Git** | `git.existingSecret`：含未加密 OpenSSH 私钥，key 固定 `private-key` | 同步/构建拉取失败（认证被拒） |
| 要**覆盖平台级兜底密钥**（用外部 K8s Secret/环境变量，或给多个仓库共用一把） | `git.sshSecretRef`，如 `env:GIT_DEPLOY_KEY` 或 `file:/run/secrets/git/private-key` | 不填就用 `git.existingSecret`（`file:/run/secrets/git/private-key`）；两者都空则 Manager 自建并持久化一把兜底密钥。仓库在 Console 里生成过专属密钥时，专属密钥优先于这一级 |
| 想把**部署密钥放在状态卷之外**（例如单独一个 PVC，或 `state.enabled=false` 时也要落盘） | `git.sshKeyDir`（如 `/run/mcp-git-key`）+ `git.sshKeyExistingClaim`：你预先建好、由 chart 挂载的 PVC 名 | 只设 `git.sshKeyDir` 而不给 claim → **渲染失败**：`git.sshKeyDir is set outside the state volume but git.sshKeyExistingClaim is empty`。目录留在 `/app/state/` 下则可以不给 claim：`state.enabled=true` 时它在状态卷上；`state.enabled=false` 时强制 PG 后端，密钥行以数据库为准 |
| 镜像仓库**需要登录才能拉** | `imagePullSecrets`（平台自身镜像）+ `runtime.imagePullSecret`（MCP 实例镜像） | 两个是不同的拉取主体，缺哪个哪个 `ImagePullBackOff` |
| `auth.mode: keycloak` | `auth.keycloakIssuer` + `auth.keycloakAudience` + `auth.keycloakJwksUri`（三个必须同时给） | Gateway 报 `KEYCLOAK_ISSUER, KEYCLOAK_AUDIENCE and KEYCLOAK_JWKS_URI must be configured together`（一个都没给时报 `Production Gateway requires Keycloak configuration or DEV_AUTH=true`） |
| `buildkitd.enabled: false`（用外部构建设施） | `buildkitd.address`（`tcp://` 或 `unix://`） | **渲染失败**：`buildkitd.address is required when buildkitd.enabled=false` |
| `buildkitd.rootless: true`（节点禁止特权 Pod） | `buildkitd.image.tag` 留 `latest`（chart 自动改用 `rootless` 移动 tag），或显式写 `rootless` / `<version>-rootless` | 写成普通版本 tag（如 `v0.15.1`）→ **渲染失败**：`buildkitd.rootless=true needs a rootless image tag: ...`（不拦就会以非 root 拉起 rootful daemon 而崩溃） |
| 集群**没有默认 StorageClass** | `state.storageClassName`、`buildkitd.cache.storageClassName`、`runtime.storageClassName` | PVC 永远 `Pending` → Pod 卡在 `Pending`/`ContainerCreating`（不是 `CrashLoopBackOff`：Manager 进程还没起来）；buildkitd 的缓存卷同样绑不上 |
| `gateway.autoscaling.enabled: true` | `gateway.resources.requests.cpu` | **渲染失败**：`gateway.autoscaling.enabled requires gateway.resources.requests.cpu: without a CPU request the HPA cannot compute utilization and will not scale.` |
| 启用**部门映射**（填了 `gateway.fastdb.serviceUrl`） | 同时给 `gateway.fastdb.database` 和 `gateway.fastdb.existingSecret`（含 FastDB bearer Token，key 默认 `access-token`），并把 `gateway.fastdb.allowInsecureHttp` 保持 `false` | 少给其中任一项 → **渲染失败**：`gateway.fastdb.database is required when FastDB department mapping is enabled` / `gateway.fastdb.existingSecret is required when FastDB department mapping is enabled`。三项齐备后 Gateway 用平台自己的 FastDB 协议把 JWT 里已验证的 `wecom_department_ids` 映射成 `public.department.dept_id`，与 data-entry MCP 无关。映射规则（`claimMapping.department`，默认 `wecom_department_ids` + `onNoMatch: omit`）由 Manager 随路由快照下发；Gateway 首启还没有快照时使用同一套平台默认规则，所以空 `emptyDir` LKG 的新副本也能正常起来（先 `/health/live` 通、`/health/ready` 503，等快照到达再 Ready） |
| `ingress.manager.enabled` / `ingress.gateway.enabled` | 各自的 `host`（必填）、`className`（集群有多个 controller 时）、`tls`（要 HTTPS 时，secret 需先存在） | Ingress 无 host/class 不生效；TLS secret 缺失则证书不签发 |
| `networkPolicy.enabled: true` 且 Manager 走 Ingress | `networkPolicy.allowExternalManager: true` | 外部流量被 NetworkPolicy 丢弃（连得上 Service 但请求不通） |
| `runtime.namespace` 与 release 命名空间不同 | 目标命名空间**必须已存在** | Role/RoleBinding 创建在该命名空间，命名空间不存在则安装失败 |
| 想让 MCP 跑**多个副本**，或让任务能被任意 Gateway 副本续查 | `gateway.taskStore.enabled=true` + 一个共享数据库（`gateway.database.*` 或 `manager.database.*`） | 只开任务表而不配数据库时使用单进程内存并打印 `task store is in-memory` 警告，无法跨 Gateway 副本共享；配了数据库但连接失败时 Gateway 启动失败，不会静默退回内存 |
| 想让 MCP **按活跃任务自动扩缩** | 上面的任务表 + `gateway.metrics.enabled=true` + 集群内有 Prometheus 抓取并配好 Adapter | `/metrics` 关闭时返回 404；外部指标不可用时 HPA 报 `FailedGetExternalMetric`，通常保持当前副本数，无法按任务数扩缩 |
| 想并行构建 | `manager.buildConcurrency`（默认 `1`，严格串行） | 不是必填；默认串行是刻意的，见 §5 |

### 0.3 最小可用 values（PG 形态）

```yaml
# mcp-pg-values.yaml —— 最少改动即可装起来；<...> 处必须替换
fullnameOverride: mcp                      # 可选：资源名变成 mcp-manager / mcp-gateway

image:                                     # 必填
  repository: <registry>/mcp/platform
  tag: "<tag>"                             # 与下面 gateway 用同一个 tag
  pullPolicy: IfNotPresent
gatewayImage:                              # 必填
  repository: <registry>/mcp/gateway
  tag: "<tag>"

imageNamespace: <registry>/mcp             # 必填，且不能是 registry.example.com/mcp
manager:
  database:
    existingSecret: mcp-platform-database  # 必填（与 state.enabled=false 成对）
    secretKey: database-url
  dockerConfigSecret: mcp-registry-push    # 要构建镜像则必填
state:
  enabled: false                           # 必填（PG 形态）

auth:
  existingSecret: mcp-platform-auth        # 必填（或用 internalServiceToken/gatewayControlToken）
  mode: trusted-gateway                    # 按上游实际情况三选一

gateway:
  replicas: 2
  publicBaseUrl: https://mcp-gateway.example.com   # 必填，且必须与真实入口一致

# 私有仓库/私有镜像时再打开：
# imagePullSecrets: [{ name: mcp-image-pull }]
# runtime: { imagePullSecret: mcp-image-pull }
# git: { existingSecret: mcp-git-ssh }
```

安装前先干跑一次，让上面所有"渲染失败"在动集群之前暴露：

```bash
helm template mcp deploy/helm/mcp-platform -n mcp -f mcp-pg-values.yaml > /dev/null
```

## 1. 前置条件

- Kubernetes 1.27+，当前 kubeconfig 对目标命名空间有工作负载与 RBAC 管理权限。
- Helm 3.10+。
- PostgreSQL 13+（云 RDS / 自建 / 集群内 StatefulSet 均可），账号具备**建 schema 与建表权限**（库 owner 即可）。
- 一个可推可拉的容器仓库；节点能拉，BuildKit 能推。
- 集群允许特权 Pod（默认 rootful BuildKit 需要）；不允许时切 rootless，见 §7。
- 已构建并推送**同 tag** 的两个镜像：`<registry>/mcp/manager-go:<tag>` 与 `<registry>/mcp/gateway-go:<tag>`。

## 2. 准备 PostgreSQL

### 2.1 库与账号（必填）

Manager 启动时执行 `CREATE SCHEMA IF NOT EXISTS mcp_platform` 并建表，因此它使用的账号必须是目标库的
owner，或被授予数据库级 `CREATE`：

```sql
-- 由超级用户执行，或在云控制台建库时把 owner 指到 mcp
CREATE ROLE mcp LOGIN PASSWORD '替换为强密码';
CREATE DATABASE mcp OWNER mcp;
```

连接串（`database-url` 的值）：

```text
postgres://mcp:<password>@<pg-host>:5432/mcp?sslmode=require
```

集群内明文链路可用 `sslmode=disable`；云数据库一律 `sslmode=require` 以上。账号不是 owner 时会看到
`permission denied for schema mcp_platform`。

### 2.2 表由 Manager 自动创建（以当前迁移和 `manager db-check` 为准）

| 表 | 写入者 | 内容 |
|---|---|---|
| `mcp_platform.catalog_repositories` / `catalog_checkouts` / `service_catalog` | Manager | Git 目录、checkout、服务目录 |
| `mcp_platform.builds` / `deployments` / `pipelines` | Manager | 构建、部署、流水线记录 |
| `mcp_platform.platform_config` | Manager | 平台配置与 ACL（单行 `id=1`） |
| `mcp_platform.tool_publications` | Manager | 工具发布集草稿及当前/上一生效修订版 |
| `mcp_platform.gateway_snapshot` | Manager | Gateway 控制快照：路由/ACL/claim 映射 + `revision`/`checksum`（单行 `id=1`） |
| `mcp_platform.management_accounts` / `management_account_mcps` / `management_sessions` | Manager | 平台管理账号、MCP 分配与登录 Session |
| `mcp_platform.ssh_deploy_key` / `local_runtime_config` | Manager | Git 部署密钥与本地运行配置 |
| `mcp_platform.learned_resource` | Manager 建表；Manager + Gateway 读写 | 跨副本动态资源归属（TTL 15 分钟） |
| `mcp_platform.audit_event` | Manager 建表并清理；Manager + Gateway 追加 | 审计日志（按天 RANGE 分区，默认保留 90 天） |
| `mcp_platform.task_record` | Manager 建表；Gateway 读写并清理 | 平台托管的 MCP Tasks V2 任务状态（默认 1 小时 TTL，`GATEWAY_TASK_TTL_MS`） |

状态表的形态是 `id + payload jsonb + updated_at`：每个实体存一行，`payload` 是源数据。写入按**实体增量
upsert**——只有真正变化的行才会写，`updated_at` 也只在该行变化时刷新（早期实现的整表 delete+insert 会把
全表时间戳刷成同一时刻）。`builds.phase` / `deployments.state` 等热字段建了表达式索引，可以直接用 SQL
过滤，例如 `SELECT id FROM mcp_platform.builds WHERE payload->>'phase' = 'failed'`；字段不复制成独立列，
避免派生数据与 `payload` 漂移。
`audit_event` 例外：它是 `PARTITION BY RANGE ("timestamp")` 的按天分区表（`audit_event_p_YYYYMMDD`），
常用检索字段已摊平成列、完整事件另存 `payload jsonb`；Manager 负责建分区并按保留期 `DROP` 过期分区，
Gateway 只 `INSERT`。保留期由 `manager.auditRetentionDays` / `AUDIT_RETENTION_DAYS` 控制（默认 90，`0` = 永久）。
**例外**：把 `gateway.database.table` 改成非默认表名时，Manager 不会创建它（它只建默认表），
要么手工建同结构表，要么让 Gateway 角色具备 `CREATE` 权限。

### 2.3 （可选）Gateway 最小权限账号

Gateway 读写 `learned_resource`、只追加 `audit_event`；启用任务表时还读写 `task_record`。表由 Manager 创建，所以专用角色
**不需要任何 DDL 权限**。需要权限隔离时，**等 Manager 首次启动建表完成之后**再执行：

```sql
CREATE ROLE mcp_gateway LOGIN PASSWORD '另一个强密码';
GRANT USAGE ON SCHEMA mcp_platform TO mcp_gateway;
GRANT SELECT, INSERT, UPDATE, DELETE ON mcp_platform.learned_resource TO mcp_gateway;
-- 审计日志只追加：父表 INSERT 即可，新增的每日分区无需再授权。
GRANT INSERT ON mcp_platform.audit_event TO mcp_gateway;
-- 仅在开启 GATEWAY_TASK_STORE_ENABLED（默认关闭）时需要：
GRANT SELECT, INSERT, UPDATE, DELETE ON mcp_platform.task_record TO mcp_gateway;
```

Gateway 对 `task_record` 只在任务创建/查询时读写，并且**先查 `to_regclass` 再决定是否建表**：
表已由 Manager 建好时它一行 DDL 都不发，所以上面的授权已经足够。`task_record` 也不需要手工建，
除非你把 `gateway.taskStore.table` 改成了非默认表名（同 `learned_resource` 的例外）。

对应连接串 `postgres://mcp_gateway:<password>@<pg-host>:5432/mcp`，通过 `gateway.database.*` 注入（见 §5）。
留空则 Gateway 自动复用 `manager.database.*`；两者都没有时退化为经 Manager 镜像（多副本仍一致，
但 Manager 重启会清空）。

### 2.4 （可选）没有现成数据库？集群内起一个（仅测试）

生产请用云数据库或 DBA 管理的实例。下面这个单实例 StatefulSet 只用于快速验证，无 HA：

```yaml
# pg.yaml —— 单实例 PostgreSQL，节点故障即不可用
apiVersion: v1
kind: Secret
metadata:
  name: mcp-pg-credentials
type: Opaque
stringData:
  password: "替换为强密码"
---
apiVersion: v1
kind: Service
metadata:
  name: mcp-postgres
spec:
  selector:
    app: mcp-postgres
  ports:
    - port: 5432
---
apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: mcp-postgres
spec:
  serviceName: mcp-postgres
  replicas: 1
  selector:
    matchLabels:
      app: mcp-postgres
  template:
    metadata:
      labels:
        app: mcp-postgres
    spec:
      containers:
        - name: postgres
          image: postgres:16
          ports:
            - containerPort: 5432
          env:
            - name: POSTGRES_USER
              value: mcp
            - name: POSTGRES_PASSWORD
              valueFrom:
                secretKeyRef:
                  name: mcp-pg-credentials
                  key: password
            - name: POSTGRES_DB
              value: mcp
          volumeMounts:
            - name: data
              mountPath: /var/lib/postgresql/data
  volumeClaimTemplates:
    - metadata:
        name: data
      spec:
        accessModes: ["ReadWriteOnce"]
        resources:
          requests:
            storage: 10Gi
```

```bash
kubectl apply -f pg.yaml
# 同命名空间连接串：
# postgres://mcp:<password>@mcp-postgres:5432/mcp?sslmode=disable
```

## 3. 构建并推送镜像

镜像来自 `deploy/docker/Dockerfile.manager-go`（Manager；**不含 kubectl**，Kubernetes 驱动走 client-go）
与 `deploy/docker/Dockerfile.gateway-go`。
Manager Dockerfile 从干净检出自动在独立 Node 构建阶段生成 Console，再把产物内嵌进 Go 二进制。
宿主机无需预编译前端或修改 embed 目录；最终运行镜像不包含 Node.js。Gateway 镜像的构建也不需要 Node.js。
下面直接调用 Docker 构建两个 Go 服务镜像。
`npm run docker:build` 只是调用 Compose 的可选仓库脚本，产物同样可命名为
`<registry>/mcp/manager-go:<tag>` 与 `<registry>/mcp/gateway-go:<tag>`：

```bash
# 国内网络若无法访问默认 Go module 代理，给 docker build 添加
#   --build-arg GOPROXY=https://goproxy.cn,direct
# Manager 镜像不含任何 CLI：Kubernetes 驱动与网关节点发现走 client-go 直接读挂载的
# service account；Docker 驱动走 Engine API、构建走 BuildKit 网关协议、catalog 同步走
# go-git。因此这里既没有 INSTALL_KUBECTL / KUBECTL_*，也没有 DEBIAN_MIRROR /
# DOCKER_APT_BASE —— 运行阶段是 distroless，根本没有 apt 层。
export REGISTRY=<registry>/mcp
export TAG=20260919080000
docker build -f deploy/docker/Dockerfile.manager-go -t "$REGISTRY/manager-go:$TAG" .
docker build -f deploy/docker/Dockerfile.gateway-go -t "$REGISTRY/gateway-go:$TAG" .
docker push $REGISTRY/manager-go:$TAG
docker push $REGISTRY/gateway-go:$TAG
```

> 两个镜像请用**同一个 tag**，回滚时版本才对得上。Manager 运行镜像是 distroless，
> 没有 shell、docker 或 git CLI；推送前可用 `docker image inspect $REGISTRY/manager-go:$TAG`
> 确认镜像存在，部署后再用管理入口和实际构建/部署流程验收。

## 4. 创建命名空间与 Secret

各 Secret 的"什么时候必填、key 是什么、缺了会怎样"：

| Secret | 必需 key | 何时必填 | 缺失后果 |
|---|---|---|---|
| `<你在 auth.existingSecret 里指定的名字>` | `internal-service-token`、`gateway-control-token` | 总是（`auth.existingSecret` 非空时） | Pod `CreateContainerConfigError`；Manager 侧另有 `GATEWAY_CONTROL_TOKEN is required in production: ...` |
| 同上 | `gateway-download-secret` | 建议 | Gateway 回退用 `INTERNAL_SERVICE_TOKEN` 签名并告警；两者都无 → `/mcp/:id/_download` 返回 503 |
| 同上 | `manager-gateway-token` | 可选 | 缺失时 Manager 复用 `gateway-control-token` 做只读能力探测 |
| `mcp-platform-database` | `database-url` | PG 形态总是 | Pod `CreateContainerConfigError` |
| `mcp-registry-push`（名字由 `manager.dockerConfigSecret` 决定） | `config.json` | 要构建镜像时 | 推送 401/403 |
| `mcp-git-ssh`（名字由 `git.existingSecret` 决定） | `private-key` | 私有 Git 且没有仓库专属密钥时 | 同步/构建拉取失败 |
| `mcp-image-pull`（`imagePullSecrets` / `runtime.imagePullSecret`） | `docker-registry` 类型 | 仓库需登录时 | `ImagePullBackOff` |

`auth.existingSecret` 留空时 **chart 会自己创建** `<fullname>-auth`（用
`auth.internalServiceToken` / `auth.gatewayControlToken` / `auth.gatewayDownloadSecret` 渲染）。
除它以外，上表所有 Secret 都要你手工建：

```bash
kubectl create namespace mcp

# 1) 数据库连接（必填）
kubectl create secret generic mcp-platform-database -n mcp \
  --from-literal=database-url='postgres://mcp:<password>@<pg-host>:5432/mcp?sslmode=require'

# 2) 服务间认证（必填）——三个 token 各自独立随机生成
kubectl create secret generic mcp-platform-auth -n mcp \
  --from-literal=internal-service-token=$(openssl rand -hex 32) \
  --from-literal=gateway-control-token=$(openssl rand -hex 32) \
  --from-literal=gateway-download-secret=$(openssl rand -hex 32)

# 3) 镜像推送凭据（构建功能必填）：注意 key 必须是 config.json
docker login <registry> -u <robot-user>
kubectl create secret generic mcp-registry-push -n mcp --from-file=config.json=$HOME/.docker/config.json

# 4) Git SSH 私钥（私有仓库必填）：key 固定 private-key，内容为未加密 OpenSSH 私钥
kubectl create secret generic mcp-git-ssh -n mcp --from-file=private-key=./id_ed25519

# 5) 平台镜像拉取凭据（仓库需登录时）
kubectl create secret docker-registry mcp-image-pull -n mcp \
  --docker-server=<registry-host> --docker-username=<user> --docker-password=<pass>
```

需要 Gateway 专用数据库账号时（§2.3）再加一个 `mcp-gateway-database`，key 同为 `database-url`。

## 5. values 逐项说明

必填项见 §0.3；下面是其余常改项（**加粗=必填或与必填成对**）：

```yaml
# ---- 镜像 ----
image:
  repository: <registry>/mcp/platform      # 必填（到镜像名，不含 tag）
  tag: "<tag>"                             # 必填
  pullPolicy: IfNotPresent
gatewayImage:
  repository: <registry>/mcp/gateway       # 必填
  tag: "<tag>"                             # 必填，同 tag
imagePullSecrets:
  - name: mcp-image-pull                   # 仓库允许匿名拉取时删掉

# ---- MCP 调用身份（只作用于 Gateway 数据面；Manager 使用独立平台账号）----
auth:
  existingSecret: mcp-platform-auth        # 必填（或给下面两个 token 让 chart 建）
  mode: trusted-gateway                    # trusted-gateway | keycloak | none
  # mode: keycloak 时必须三项齐全：
  # keycloakIssuer: https://keycloak.example.com/realms/company
  # keycloakAudience: mcp-platform
  # keycloakJwksUri: https://keycloak.example.com/realms/company/protocol/openid-connect/certs
  # mode: none 时的匿名身份（默认已是可直接用的值；这意味着匿名请求拿到 mcp-admin）
  # anonymousSubject: intranet-user
  # anonymousRoles: mcp-admin

# ---- Manager ----
manager:
  replicas: 1                              # 固定值，勿改
  provider: kubernetes                     # 固定值，勿改
  database:                                # PG 形态必填
    existingSecret: mcp-platform-database
    secretKey: database-url
    url: ""                                # 非敏感环境可直接内联，生产用 Secret
    migrateJson: false                     # 仅从旧 JSON 卷一次性迁移时置 true，见 §8
  dockerConfigSecret: mcp-registry-push     # 构建功能必填
  auditRetentionDays: 90                    # 审计保留天数（仅 PG 形态）；0 = 永久保留
  environmentId: default                    # 同一执行域 = 同一 K8s 集群，勿跨集群混用
  buildConcurrency: 1                       # 并发构建数；唯一瓶颈是共享 buildkitd
  gatewayNodes: ""                          # 留空时 k8s 形态由 Manager 按 Pod 枚举 Gateway 副本
  resources:
    requests: { cpu: "500m", memory: "512Mi" }
    limits: { cpu: "2", memory: "2Gi" }

# ---- 状态卷：PG 形态关闭 ----
state:
  enabled: false                            # 必须与 manager.database 成对
  # storageClassName: <sc>                  # 集群无默认 StorageClass 时必填

# ---- Git 与构建产物 ----
git:
  existingSecret: mcp-git-ssh               # 只用公开仓库可留空
imageNamespace: <registry>/mcp              # 必填，且不能是 registry.example.com/mcp
buildkitd:
  enabled: true
  # address: tcp://<external-buildkit>:1234 # enabled=false 时必填
  rootless: false                           # 节点禁止特权 Pod 时置 true
  privileged: true                          # rootless=true 时置 false
  cache:
    enabled: true
    size: 20Gi
    # storageClassName: <sc>                # 无默认 SC 时必填
  # 拉基础镜像慢时配 mirror；改这里会滚动 buildkitd（checksum/config 注解）：
  # config: |
  #   [registry."docker.io"]
  #     mirrors = ["https://docker.m.daocloud.io", "https://docker.1ms.run"]
  # 推送目标仓库的域名只写在节点 /etc/hosts 时（如 kubespray/kubeasz 的 easzlab.io.local:5000），
  # Pod 解析不到，要补 hosts 记录；也可以直接改用 <ip>:<port>（见 §7）：
  # hostAliases: [{ip: 10.0.0.10, hostnames: [easzlab.io.local]}]

# ---- Gateway ----
gateway:
  replicas: 3
  publicBaseUrl: https://mcp-gateway.example.com   # 必填，必须与真实入口一致
  # database:                              # 默认留空 → 自动复用平台库
  #   existingSecret: mcp-gateway-database
  #   secretKey: database-url
  #   table: mcp_platform.learned_resource # 改成非默认表名需自行建表（见 §2.2）
  taskStore:
    enabled: true                          # 多副本 / MCP 自动伸缩的前提，默认 false
  metrics:
    enabled: true                          # 供 MCP 的 HPA 抓取 mcp_active_tasks，默认 false
  topologySpread:
    enabled: true
  podDisruptionBudget:
    enabled: true
    minAvailable: 1
  # autoscaling:
  #   enabled: true                        # 启用时必须给下面的 requests.cpu
  resources:
    requests: { cpu: "250m", memory: "256Mi" }
    limits: { cpu: "1", memory: "1Gi" }

# ---- 被纳管 MCP 的横向扩展（可选）----
runtime:
  # MCP manifest 没写 runtime.replicas 时的副本数；0/留空 = 1（历史行为）。
  defaultReplicas: 0
  # 平台级自动伸缩默认值。MCP 自己的 runtime.autoscaling 优先；这里只影响没有声明的 MCP，
  # 所以 enabled=true 会对所有 MCP 生效。
  #
  # HPA 由 Manager 生成（MCP Deployment 只在运行时存在，chart 渲染不了），指标来自 Gateway 的
  # /metrics，需要集群里有能提供 mcp_active_tasks 外部指标的 Prometheus Adapter；
  # 没有 Adapter 时 HPA 无法按任务数扩缩；完整说明见 docs/mcp-horizontal-scaling.md。
  autoscaling:
    enabled: false
    minReplicas: 1
    maxReplicas: 10
    targetActiveTasksPerReplica: 5
  # 仅 Kubernetes：Pod List/Watch 事件之外的兜底刷新间隔（毫秒，MCP_POD_REFRESH_INTERVAL_MS）。
  # Pod 变化由共享 informer 触发；此周期用于重试协调，不再按实例重复 List API Server。
  podRefreshIntervalMs: 15000
  namespace: ""                             # 空 = release 命名空间；跨命名空间需先建好目标 ns
  imagePullSecret: mcp-image-pull            # MCP 镜像来自私有仓库时必填
  # storageClassName: <sc>                   # MCP 动态 PVC 的 StorageClass
  # pvcStorage: 1Gi                          # 每个 mcp.yaml 卷的默认 PVC 容量

# ---- 入口 ----
ingress:
  manager:                                  # 管理 UI + /api，必须内网受限
    enabled: true
    className: nginx
    host: mcp.example.com                   # 启用时必填
    tls:
      - hosts: [mcp.example.com]
        secretName: mcp-manager-tls
  gateway:
    enabled: true
    className: nginx
    host: mcp-gateway.example.com           # 启用时必填
    tls:
      - hosts: [mcp-gateway.example.com]
        secretName: mcp-gateway-tls

# 启用入站隔离后，Manager 走 Ingress 必须额外放行外部流量：
networkPolicy:
  enabled: false
  # allowExternalManager: true
```

`buildConcurrency` 默认 `1`（严格串行）是刻意的：每个构建占用独立 git worktree，所以并发本身安全，
真正的瓶颈是共享的 buildkitd（未设 resources 时会把节点 CPU/网络吃满）。想并发就同时提高它和
`buildkitd.resources`。

## 6. 安装与验证

```bash
# 先干跑：所有"渲染失败"类必填问题在这一步就会报出来
helm template mcp deploy/helm/mcp-platform -n mcp -f mcp-pg-values.yaml > /dev/null

helm upgrade --install mcp deploy/helm/mcp-platform \
  --namespace mcp --create-namespace \
  --values mcp-pg-values.yaml
```

chart 会创建：Manager Deployment/Service、Gateway Deployment（多副本）/Service、BuildKit Deployment/Service/缓存 PVC、
`runtime.namespace` 内的 Role/RoleBinding、PDB、HPA（默认关）、NetworkPolicy（默认关）、
Manager 状态 PVC（`state.enabled=true` 时），以及**在 `auth.existingSecret` 留空时**生成认证 Secret。
它**不会**创建 PostgreSQL，也不会创建上表中其余需要你手工建的 Secret。

默认资源名 = `<release>-mcp-platform-*`；设了 `fullnameOverride: mcp` 后为 `mcp-manager` / `mcp-gateway` /
`mcp-buildkitd`（下文按后者书写）。

```bash
# 1) Manager 连上 PG 并完成迁移
kubectl -n mcp logs deploy/mcp-manager | grep "postgres state backend ready"

# 2) 用 Manager 自带的检查命令核对迁移计划中的表、索引和分区
kubectl -n mcp exec deploy/mcp-manager -- /manager db-check

# 也可从 PostgreSQL 列出表（另有 audit_event 每日分区）
kubectl -n mcp exec -it deploy/mcp-postgres -- psql -U mcp -d mcp -c '\dt mcp_platform.*'
# 外部数据库改成：psql -h <pg-host> -U mcp -d mcp -c '\dt mcp_platform.*'
# 预期包括：catalog_* / builds / deployments / pipelines / platform_config /
# tool_publications / gateway_snapshot / learned_resource / task_record / audit_event /
# management_accounts / management_account_mcps / management_sessions /
# ssh_deploy_key / local_runtime_config；分区会有 audit_event_p_YYYYMMDD。

# 3) Pod 状态：Manager 1/1，Gateway 全部 Ready
kubectl -n mcp get pods
# Gateway /health/ready 在拿到有效快照前返回 503，首启需等待 SSE 推送或轮询回退取得快照。

# 4) 端到端：打开管理 UI。首次创建管理员，再登录并注册 Git 仓库、构建、部署、
#    经 Gateway 调用。若只看到英文占位页面，检查是否部署了旧版 Manager 镜像。
```

数据面调用入口：

- 聚合入口：`https://mcp-gateway.example.com/mcp`
- 单服务直连：`https://mcp-gateway.example.com/mcp/<serverId>`
- 工具发布集：`https://mcp-gateway.example.com/mcp/publish/<publicationId>`
- 集群内单服务入口：`http://<release>-gateway.<namespace>.svc:8090/mcp/<serverId>`
- 集群内网关聚合入口：`http://<release>-gateway.<namespace>.svc:8090/mcp`（都走 Gateway Service，不经外部入口）
- 集群内服务直连：`http://mcp-<serverId>.<namespace>.svc:<port>/mcp`（不经 Gateway）
- 健康探针：`/health/live`（进程）、`/health/ready`（快照有效）

服务页的“调用地址”就按这几种形式列出：`当前服务`、`聚合入口` 来自 `gateway.publicBaseUrl`；
`集群内服务`、`集群内网关` 取自 `manager.gatewayNodes` 的第一项（留空时为 `GATEWAY_INTERNAL_URL`）；
`K8s 内部直连` 是该服务的 Service 地址。`gateway.publicBaseUrl` 留空时只显示后三项。

## 7. BuildKit 与运行环境注意事项

- Manager 启动时**不做"依赖不满足就退出"**：`bootstrap.ValidateDependencies` 会探一遍 docker engine
  （非 kubernetes 的 git 托管形态）、python3/node（local 托管）与数据库，但结果只写日志——有缺失时打印
  `[startup] required dependencies are unavailable; continuing in a reduced mode` 并**带着缺失项继续启动**
  （`internal/bootstrap/startup_validation.go`；`internal/app/app.go` 只把这个报告降级成 warning）。
  真正让进程退出、表现为 `CrashLoopBackOff` 的是配置与状态层：
  - `NODE_ENV=production`（或二进制路径含 `/dist/`）且 `GATEWAY_CONTROL_TOKEN`（或
    `CONTROL_PLANE_TOKEN` / `INTERNAL_SERVICE_TOKEN`）全空 →
    `GATEWAY_CONTROL_TOKEN is required in production: ...`；
  - `DATA_BACKEND=postgres` 但没给 `DATABASE_URL` → `bootstrap: DATABASE_URL is required but is not set`；
  - `DATA_BACKEND=postgres` 但库连不上或迁移失败 → `bootstrap: open database: ...`；
  - `PLATFORM_HOSTING_MODE` 取值非法 → `PLATFORM_HOSTING_MODE must be auto, local, or git`；
  - `.env` 解析失败（例如引号没闭合）、环境变量字段转换失败（`invalid environment field ...`）、
    平台账号文档加载失败（`load platform accounts: ...`）。
- 下面几项**只在真正用到时报错**，启动自检不拦：
  - `IMAGE_NAMESPACE` **没有任何校验**：留空回落到 `127.0.0.1:5000/mcp`
    （`internal/source/catalog/service.go` 的 `defaultImageNamespace`），仍是占位值
    `registry.example.com/mcp` 也照单全收，只在构建推送（401/403）或 kubelet 拉取（`ImagePullBackOff`）时暴露。
  - Kubernetes API 的连通性也不在启动路径上：`runtime/kubernetes.New` 不拨号，`restConfig` 到驱动真正部署 /
    探测时才解析 in-cluster 或 kubeconfig，报 `in-cluster Kubernetes configuration is unavailable: ...`。
  - 状态卷（PVC）没绑定则 Pod 停在 `Pending`/`ContainerCreating`，进程根本没起来，也就谈不上启动自检。
- BuildKit 状态是**按需**探测，不在启动路径上：`client.New` 本身不建连（不可达时也返回成功），显式 `Info`
  往返发生在 `runtime/build_executor_builder.go` 的 `Status`（`GET /api/settings/infra-status`，即 Settings 页
  的构建器状态条）与 `runtime/build_executor.go` 的 `Build` 里。buildkitd 起不来时是**状态条 error、第一次构建
  失败**，报错形如 `BuildKit at tcp://<release>-buildkitd:1234 is not serving builds: ...`，而不是启动失败。
- 默认 rootful BuildKit 以特权 Pod 运行（快照挂载需要）。节点禁止特权时改
  `buildkitd.rootless=true`、`privileged=false`，要求节点支持非特权用户命名空间，且镜像 tag 必须是
  `rootless` / `<version>-rootless`。
- 也可完全关掉集群内 BuildKit（`buildkitd.enabled=false` + `buildkitd.address=tcp://...`），复用外部构建设施。
- buildkitd 与 Manager 都是 **Pod**，名字解析走 CoreDNS/NodeLocalDNS，**读不到节点的 `/etc/hosts`**。只写在
  节点 `/etc/hosts` 的仓库/Git 域名（kubespray、kubeasz 本地仓库 `easzlab.io.local:5000` 是典型）在推送时
  直接失败：`dial tcp: lookup easzlab.io.local on 169.254.20.10:53: no such host`。给
  `buildkitd.hostAliases` 填 **Pod 能到达**的那个 IP（Manager 侧同理 `manager.hostAliases`；若节点解析结果是
  `127.0.0.1` 见下一条），或把
  `imageNamespace` 直接写成 `<ip>:<port>` 并把 `buildkitd.config` 里的 `[registry."<ip>:<port>"]` 同步改掉
  ——后者连 kubelet 拉 MCP 镜像都不再依赖域名。注意报错里的 `https://` 不是 `http = true` 失效：
  `insecure = true` 时 BuildKit 会先按 `https://` 建连，TLS 握手失败后再回落 `http://`。
- ⚠️ kubeasz 的本地仓库是**每台节点各跑一个** `local_registry`（`ezdown` 往本机 `/etc/hosts` 写
  `127.0.0.1 easzlab.io.local`，容器 `--network host` 监听本机 `0.0.0.0:5000`，数据落在本机
  `/opt/kube/registry`）。由此有三件事要处理：
  - **绝不能把 `127.0.0.1` 抄进 `hostAliases`**——Pod 里的 `127.0.0.1` 是 Pod 自己，要填仓库所在宿主机的
    LAN IP。
  - kubeasz 自带镜像没问题（`ezdown -D` 在每台节点都推过一遍），但**你构建出来的 MCP 镜像只在推出的那
    一台**：buildkitd 推到节点 A 的仓库后，节点 A 的 kubelet 走 127.0.0.1 能拉到，节点 B 的 kubelet 也走
    自己的 127.0.0.1，那是另一个空仓库 → 那些节点 `ImagePullBackOff`。
  - **推荐修法（无需认证、无需改 containerd）：选一台当共享仓库，把所有节点的 `easzlab.io.local` 指过去。**

    ```bash
    # 在“除共享仓库宿主以外”的每台节点上执行（仓库那台保持 127.0.0.1 即可）
    sed -i '/easzlab.io.local/d' /etc/hosts
    echo "192.0.2.50  easzlab.io.local" >> /etc/hosts     # ← 共享仓库那台的 LAN IP
    curl -s -o /dev/null -w '%{http_code}\n' http://easzlab.io.local:5000/v2/   # 期望 200
    ```

    名字不变，所以各节点 containerd/docker 的 insecure-registries（kubeasz 按**名字** `easzlab.io.local:5000`
    放行）和 `buildkitd.config` 的 `[registry."easzlab.io.local:5000"]` 都不用动；`imageNamespace` 保持
    `easzlab.io.local:5000/mcp`，`buildkitd.hostAliases` 填同一个 IP。代价是单点：共享仓库那台挂了，没缓存
    镜像的节点就拉不动。要冗余再上 Harbor（kubeasz 自带 `./ezdown -R` 离线安装，另配
    `manager.dockerConfigSecret` + `runtime.imagePullSecret`）。
- Manager 以 Pod 形态通过 **client-go + projected ServiceAccount token** 管理 MCP 实例（镜像里没有
  kubectl），RBAC 只授予 `runtime.namespace` 内的 workload 权限；Gateway 的 ServiceAccount 不挂载 token、
  没有任何 workload RBAC。
- `auth.mode` 只管 **Gateway 的数据面用户认证**，chart 只把 `AUTH_MODE` / `KEYCLOAK_*` /
  `ANONYMOUS_*` 注入 Gateway。Manager（管理 UI + `/api`）使用独立平台账号与 Session；
  首次部署应完成管理员初始化，并限制管理入口的网络来源。
- `auth.mode=trusted-gateway` 时 Gateway 不做验签：带 token 严格解码，**不带 token 按 `anonymous`
  （无角色）处理**；`none` 则一律按 `auth.anonymousSubject` / `auth.anonymousRoles` 处理。
- Gateway 控制通道（`/internal/snapshot` 与共享表）始终由 `gateway-control-token` 保护，
  `auth.mode=none` 也不会关闭。

## 8. 从旧 JSON 状态卷迁移到 PostgreSQL

适用于此前用默认 JSON 后端（Manager 挂状态 PVC）的部署：

1. 先备份旧 PVC 数据（`/app/state` 下的 `*.json`）。
2. 配置 `manager.database.*`，**迁移这一跳保持 `state.enabled: true`**（要读旧 JSON），并设
   `manager.database.migrateJson: true`。
3. `helm upgrade`：Manager 首启把 JSON 一次性导入空表（`MIGRATE_JSON_TO_PG=true`，仅首次启动生效）。
4. 核对库内数据与 UI 展示无误后，把 `migrateJson` 改回 `false`、`state.enabled` 改为 `false`，
   第二次 `helm upgrade` 摘除 PVC。
5. 稳定后再回收旧 PVC。迁移期间不要向旧实例写入。

## 9. 备份与恢复

- 逻辑备份（按 schema）：

  ```bash
  pg_dump -h <pg-host> -U mcp -d mcp -n mcp_platform -Fc -f mcp_platform.dump
  pg_restore -h <pg-host> -U mcp -d mcp --clean --if-exists mcp_platform.dump
  ```

- Manager 是控制面状态的单写者；Gateway 仍会写审计、任务与动态资源归属。恢复前停止
  Manager 和 Gateway 的写入，恢复完成后再启动，避免新旧状态交错。
- 备份频率按构建/部署记录可接受的丢失窗口定；`learned_resource` 是 15 分钟 TTL 的缓存表，
  丢失后可重新学习。`task_record` 默认 1 小时 TTL；丢失后 Gateway 无法续查已有任务。
  对可能产生不可重复副作用的任务，应先向下游核实结果，再决定是否重发。
- `audit_event` 按天分区：`pg_dump -n mcp_platform` 会包含它在保留期内的分区，正常备份即可。
  保留清理只 `DROP` 过期整分区，不会阻塞备份；需要长期归档时在过期前单独导出对应分区
  （`COPY mcp_platform.audit_event_p_YYYYMMDD TO ...`），而不是把 `auditRetentionDays` 调成无限。
- 云数据库优先用平台侧自动快照 + PITR。

### 9.1 MCP 实例的存储卷不在 PG 备份里

上面的备份只覆盖控制面（PG）。被纳管 MCP 的数据在**它自己的卷**里，是独立的一层：

- 每个 `mcp.yaml` 的 `runtime.docker.volumes` 条目对应一张 PVC（`mcp-<mcpId>-<卷名>`），容量取
  「卷自身 `size` → `runtime.pvcStorage`（`MCP_PVC_STORAGE`）→ `1Gi`」。
- **备份 PG 不覆盖它们**，需要单独做卷级快照（`VolumeSnapshot`）或应用层导出。
- 停止/删除实例**默认保留卷**：`DELETE /api/deployments/<id>` 只把记录留成 `stopped`，
  `DELETE /api/servers/<id>`（服务级删除）丢弃记录，但两者都不动 PVC。这样同一个 id 重新部署
  还能读到原有数据。
- 要连数据一起清掉，必须显式声明（管理 UI 的删除确认里也有对应勾选框，默认不勾）：

  ```bash
  curl -X DELETE -H "Authorization: Bearer <token>" \
    "https://mcp.example.com/api/servers/weather?purgeStorage=true"
  ```

  **不可恢复**：卷一旦删除，重新部署同一 id 会从空存储开始。
- purge 按实例标签 `mcp-platform/instance=<mcpId>` 选择 PVC，因此连**改过名或已从 mcp.yaml
  删掉**的卷（不再被任何清单引用、纯属遗留）也会一并回收——这也是清理这类孤儿卷的唯一自动化手段。
- PVC **只能扩容不能缩容**，且扩容要求 StorageClass 打开 `allowVolumeExpansion`；把容量调小会被
  控制面拒绝（表现为部署失败）。

## 10. 升级与回滚

```bash
# 升级：改完两个镜像 tag 后
helm upgrade mcp deploy/helm/mcp-platform -n mcp -f mcp-pg-values.yaml

# 回滚
helm rollback mcp -n mcp
```

- Manager 固定单副本 + `Recreate`，升级瞬间控制面短暂不可用；Gateway 默认
  `maxUnavailable: 0, maxSurge: 1`，数据面滚动更新不中断。
- schema 迁移幂等且随 Manager 启动执行；回滚镜像前确认旧版本兼容当前表结构
  （当前是整份 JSONB payload 布局，以代码里的 `ensurePlatformSchema` 为准）。

## 11. MCP 多副本、Pod 发现与自动伸缩（可选，仅 Kubernetes）

本节覆盖被纳管 MCP 的横向扩展：副本数、Pod 发现与 Pod IP 直连、缩容排空、按活跃任务自动伸缩。
未启用任何一项时，行为与历史版本完全一致（1 副本、无 HPA、数据面走 Service URL）。

### 11.1 Pod 发现与 Pod IP 直连

**为什么不是 Service URL。** 一个多副本 MCP 的每个 Pod 都是独立进程，任务状态在各自内存里。Service
会把请求轮询到任意 Pod，于是 `tasks/get` 有 (N-1)/N 的概率落到不认识该任务的副本。所以数据面必须
**按副本寻址**：Gateway 为每个 Pod 建一条独立会话，任务创建时绑定一个 Pod，后续请求回到同一个。

**Manager 如何发现 Pod。** Manager 使用 client-go SharedIndexInformer，在当前 namespace 内共享
`mcp-platform/instance` 标签范围的 Pod List/Watch，按实例索引读取。Pod 变化触发协调，
`runtime.podRefreshIntervalMs`（`MCP_POD_REFRESH_INTERVAL_MS`，默认 15000）作为失败恢复的兜底周期，
不再每个周期按实例重复 List；`0` 关闭后台拓扑观察。首次未同步返回错误，断线保留最近有效拓扑。
Manager 把每个 Pod 的 **name 与 Pod IP** 写进路由快照：

| Pod 状态 | 快照中的 `status` | Gateway 的行为 |
|---|---|---|
| Running 且 Ready | `ready` | 可以接收新任务 |
| 有 `deletionTimestamp` 且还有 IP | `draining` | 不再接新任务，继续完成已绑定的任务 |
| 其它（Pending、未 Ready、无 IP） | 不进快照 | — |
| 从列表消失（Pod 已退出） | 从快照移除 | 断开连接，把它仍为 `working` 的任务结清为 `failed` |

**Pod IP 变化怎么办。** 不需要处理：快照里存的就是当前 IP，Pod 重建后 IP 变化会体现为「旧 Pod 消失
+ 新 Pod 出现」，Gateway 收到新快照后自然重连；这也是不再依赖 CoreDNS 解析 Service 的副作用。

**网络要求。** Gateway Pod 必须能直连 MCP Pod 的端口：默认部署在同一 namespace，Kubernetes 默认
放行；`networkPolicy.enabled=true` 且 `runtime.namespace` 与 release 命名空间不同时，要显式放行
Gateway → MCP 的入向流量（否则连接失败，日志是 `MCP <name> replica <pod> failed: ...`）。

**Service 仍然保留。** 它不再是数据面路径，但仍用于：健康检查、`kubectl port-forward`、Console
展示、MCP App 的签名下载链接，以及让**旧版本 Gateway**（不认识 `pods`）继续工作。

**Docker/Compose 驱动**本来就用容器 IP，只是每个 deployment 只有一个容器，因此 `pods` 长度为 1。

### 11.2 前置条件

1. `gateway.metrics.enabled=true`：Gateway 暴露 `/metrics`，其中
   `mcp_active_tasks{server_id="<mcp id>"}` 是任务表聚合出来的活跃任务数。
2. 集群里有 Prometheus 抓取 Gateway 的 `/metrics`（`gateway.metrics.annotations=true` 只对认识
   `prometheus.io/scrape` 注解的 Prometheus 有效）。
3. 有 Prometheus Adapter 把 `mcp_active_tasks` 暴露为**外部指标**。Gateway 的这条
   序列只带 `server_id` 标签，多个 Gateway 副本导出的是同一个全局任务数，因此取 `max`：

   ```yaml
   externalRules:
     - seriesQuery: 'mcp_active_tasks'
       resources:
         namespaced: false
       name:
         matches: "^mcp_active_tasks$"
         as: "mcp_active_tasks"
       metricsQuery: 'max(<<.Series>>{<<.LabelMatchers>>}) by (server_id)'
   ```

4. `gateway.taskStore.enabled=true` + 共享数据库：没有任务表就没有 `mcp_active_tasks`；
   指标不可用时 HPA 无法按任务数调整副本。Adapter 细节见[横向扩展指南](mcp-horizontal-scaling.md#6-自动伸缩)。

### 11.3 配置

单个 MCP 在 mcp.yaml 里声明：

```yaml
runtime:
  replicas: 2
  autoscaling:
    enabled: true
    minReplicas: 1
    maxReplicas: 10
    targetActiveTasksPerReplica: 5
```

或者由运维给**所有** MCP 定默认值（`runtime.autoscaling.*`，见 §5 的 values 示例）；
MCP 自己的声明永远优先。

HPA 由 Manager 生成（MCP Deployment 只在运行时存在，chart 渲染不了这类对象），`scaleTargetRef`
指向 `<release>-mcp-<mcp id>`。生成的 HPA 使用 `AverageValue` 目标与保守缩容行为
（`stabilizationWindowSeconds: 300`、每分钟最多缩 50%），避免任务刚完成的瞬间把副本删光。

### 11.4 缩容为什么安全

- 缩容前 Manager 把 Terminating 的 Pod 标成 `draining`：不再接新任务，继续完成手上的任务。
- Pod 真正从快照消失后，Gateway 把它仍为 `working` 的任务标记为 `failed`，同时释放计数。
- 因此「缩容 → 积压看起来更大 → 再次扩容」这条自激回路不会发生。

### 11.5 故障排查

| 现象 | 原因与处理 |
|---|---|
| HPA 一直 `minReplicas`，`describe` 显示 `unable to get external metric mcp_active_tasks` | 没有 Prometheus Adapter，或它的 rules 没有匹配上这个指标名 |
| `/metrics` 里没有 `mcp_active_tasks` | `gateway.taskStore.enabled=false`，或数据库不可达（Gateway 日志有 `task count for /metrics failed`）。此时 HPA 保持当前规模，不会误缩容 |
| `/metrics` 返回 404 | `gateway.metrics.enabled=false`（默认关闭） |
| 扩容后新 Pod 收不到任务 | 确认 `runtime.podRefreshIntervalMs` 不是 0、Manager 有目标 namespace 的 Pod List/Watch 权限；检查缓存同步日志及 Gateway 是否能拉到新快照 |
| 缩容后调用方拿到 failed | 预期行为：`terminationGracePeriodSeconds` 内没跑完的任务无法迁移。调大该值，或调低 `targetActiveTasksPerReplica` 让扩容更早发生 |

完整的任务生命周期与配置说明见 [MCP 横向扩展](mcp-horizontal-scaling.md)。

## 12. 故障排查

| 现象 | 原因与处理 |
|---|---|
| 渲染失败 `manager.replicas must be 1 ...` | 改了 `manager.replicas`，改回 1 |
| 渲染失败 `state.enabled=false requires manager.database...` | 关了状态卷却没配库，见 §0.1 |
| 渲染失败 `manager.provider=docker is not supported ...` | 集群内只能用 `kubernetes` 驱动；要 docker 驱动请用 Compose |
| 渲染失败 `auth.internalServiceToken is required ...` / `auth.gatewayControlToken is required ...` | `auth.existingSecret` 留空时必须显式给这两个 token |
| 渲染失败 `buildkitd.address is required when buildkitd.enabled=false` | 关掉内置 BuildKit 就要给外部 endpoint |
| 渲染失败 `buildkitd.rootless=true needs a rootless image tag` | 把 `buildkitd.image.tag` 改成 `rootless` 或 `<version>-rootless`（留 `latest` 也会自动映射成 `rootless`） |
| 渲染失败 `gateway.autoscaling.enabled requires gateway.resources.requests.cpu` | HPA 必须有 CPU request |
| 渲染失败 `runtime.autoscaling.enabled requires gateway.metrics.enabled ...` | MCP 的 HPA 扩的是外部指标 `mcp_active_tasks`，而该指标只有在 `gateway.metrics.enabled=true` 时才从 Gateway 的 `/metrics` 暴露 |
| 渲染失败 `runtime.autoscaling.enabled requires gateway.taskStore.enabled ...` | 同一个指标是从任务表聚合出来的，没有任务表就永远取不到值；两者都开，MCP 的 HPA 才能真正工作 |
| Gateway 一直 503，日志 `AUTH_MODE must be keycloak, trusted-gateway or none` / `KEYCLOAK_ISSUER, KEYCLOAK_AUDIENCE and KEYCLOAK_JWKS_URI must be configured together` / `Production Gateway requires Keycloak configuration or DEV_AUTH=true` | `auth.mode` 写错，或选了 `keycloak` 却没给全三个 `keycloak*`。别用 `DEV_AUTH=true` 绕过（它是本地开发逃生舱） |
| Pod `CreateContainerConfigError` | Secret 里缺上面表格中的必需 key（`kubectl -n mcp describe pod <pod>` 会点名） |
| 构建推送 `401/403`，或 MCP Pod `ImagePullBackOff`（镜像名形如 `registry.example.com/mcp/...`） | `imageNamespace` 留空（已回落到 `127.0.0.1:5000/mcp`）或仍是占位值。它**没有启动校验**，只在构建推送 / kubelet 拉取时暴露：改成真实仓库地址；需要认证时配 `manager.dockerConfigSecret` + `runtime.imagePullSecret` |
| MCP 部署失败，日志 `in-cluster Kubernetes configuration is unavailable: ...` 或 API 认证/权限错误 | Manager **不会**因此 `CrashLoopBackOff`：启动路径不拨 API Server，错误发生在驱动真正部署 / 探测时。查 ServiceAccount token 投影、RBAC（§2）与 `manager.kubeconfig`——`$HOME/.kube/config` 会盖过 in-cluster 配置 |
| Settings 页构建器状态为 `error`，或第一次构建失败并报 `BuildKit at tcp://...:1234 is not serving builds: ...` | buildkitd 真的不可用：Pod `Pending`、Service 无 endpoints，或 `buildkitd.address` 不可达。Manager 用 BuildKit 网关协议做了一次显式 `Info`/`Wait` 往返（不再有 `buildx inspect` 那种"对死掉的 daemon 也返回 0"的问题），所以这条是真信号；`kubectl -n <ns> get pods,pvc` 看 buildkitd，补 `buildkitd.cache.storageClassName`，或先 `cache.enabled=false` 跑通 |
| Manager 日志 `permission denied for schema mcp_platform` | 账号不是库 owner 且无建 schema 权限：`ALTER DATABASE mcp OWNER TO mcp;` 或授 `CREATE` |
| Gateway 日志对 `learned_resource` 报权限错误 | 专用角色缺授权，执行 §2.3 的 `GRANT USAGE` + 表权限 |
| Gateway 日志对 `task_record` 报权限错误（`permission denied for table task_record`） | 开了 `gateway.taskStore.enabled` 但专用角色没授权，执行 §2.3 里的 `GRANT ... ON mcp_platform.task_record` |
| Gateway 启动日志 `task store is in-memory: ...` | 开了任务表却没配数据库 URL：补 `gateway.database.*`（或 `manager.database.*`），或退回单副本 |
| Gateway 启动失败，日志 `init task store: connect to task store` | 已配置共享任务表，但 PostgreSQL 不可达或角色无相应权限；检查连接串、网络、Manager 是否已建表及 §2.3 的授权。此时不会退回内存 |
| 多副本后 `tasks/get` 偶发 `Task not found` | 任务表没开或没共享（见上一行）；也可能是任务已过 TTL（`gateway.taskStore.ttlMs` / MCP 自己的 `ttlMs`）|
| `MCP server <id> replica <pod> is no longer available` | 该 MCP 副本在任务完成前退出了。任务已被结清为 failed，调用方需要重新发起；调大 `terminationGracePeriodSeconds` 可减少这种情况 |
| 同一 MCP 的所有请求都打到同一个 Pod | 快照里没有 `pods`：`runtime.podRefreshIntervalMs=0`，或该 MCP 是单副本（单副本本来就只有一条连接）|
| Gateway 一直 503（ready 失败） | 没拿到有效快照：确认两端 `gateway-control-token` 一致、能访问 Manager 的 `/internal/snapshot` |
| 聚合入口偶发 `Unknown resource URI` | 多副本没共享存储：确认 Gateway 已注入 `GATEWAY_DATABASE_URL`（未显式配置时应自动复用 Manager 库） |
| MCP App 重建后偶发 `Unknown resource URI: ui://.../app.html?build=...` | 宿主缓存了旧的 `?build=`，而 Gateway 已按新构建刷新：App 的 `ui://` 资源按去掉查询串的基础 URI 路由（网关已处理），宿主侧刷新一次工具列表即可。若该服务是容器化部署，`capabilityRevision` 会在换镜像时强制 Gateway 重连并重新发现能力 |
| `/mcp/<id>` 报 `Not authorized to access MCP server <id>: caller ... lacks the "discover" grant` | Console 的服务清单是控制面视图（内部控制凭据，绕过 ACL），所以能看见但数据面被拒。按报错里的 `caller`/`roles` 去「访问控制」补 `discover`+`call` 授权；`roles: none` 说明 JWT 的 `claimMapping.roles`（默认 `realm_access.roles`）没取到角色，属 IdP/claim 配置问题而非授权问题。该拒绝已写入审计（`allowed: false`） |
| 升级后 Console 调用仍报上面那条，且 `caller` 是自己的 sub、`roles` 只有 IdP 自带默认角色（如 `default-roles-*`） | `accessGrants` 还是 2026-09-17 之前的打包默认（只有 `serverId:"test"` + `role:mcp-admin`），旧部署不会随示例文件更新。当前版本启动时会**精确匹配**那份旧默认并自动升级为当前默认（打印 `[config] accessGrants ... Upgraded to the current default`）；你自定义过就不会动。核对生效值：`curl -s http://<console>:<port>/api/access-grants`（Console 的 nginx 会注入准入 header），需要收紧或改写用 `PUT` 同一路径 |
| 下载链接 503 或域名错误 | Gateway 无下载签名密钥（设 `gateway-download-secret`）；或 `gateway.publicBaseUrl` 与真实入口不一致 |
| 构建推送 401/403 | `manager.dockerConfigSecret` 缺失或 `config.json` 过期；重新 `docker login` 后重建 Secret |
| 构建推送 `dial tcp: lookup <registry> on 169.254.20.10:53: no such host` | 仓库域名只写在节点 `/etc/hosts`（kubespray/kubeasz 的 `easzlab.io.local:5000`），Pod 读不到：配 `buildkitd.hostAliases` 填节点解析到的 IP，或把 `imageNamespace` 改成 `<ip>:<port>`（`buildkitd.config` 的 `[registry."<ip>:<port>"]` 同步改）。报错里的 `https://` 不代表 `http = true` 失效——BuildKit 先试 https、握手失败后回落 http，卡住的是 DNS |
| 构建推送成功，但只有部分节点上的 MCP Pod `ImagePullBackOff` | 多节点 kubeasz 每台各有一个 `local_registry`，产物只进了 buildkitd 推到的那一台：按 §7 把各节点 `/etc/hosts` 的 `easzlab.io.local` 统一指向选定的共享仓库，`buildkitd.hostAliases` 填同一个 IP |
| 节点拉不到平台/MCP 镜像 | `imagePullSecrets`（平台）与 `runtime.imagePullSecret`（MCP）是两个主体，都要配 |
| Ingress 通但请求被丢 | `networkPolicy.enabled=true` 时忘了 `allowExternalManager=true` |

## 13. 上线安全清单

- [ ] PostgreSQL 强制 TLS（`sslmode=require` 以上），连接串只放 K8s Secret，不进 values 与命令行参数。
- [ ] `auth.existingSecret` 用外部托管 Secret；`internal-service-token`、`gateway-control-token`、
      `gateway-download-secret` 是三个独立随机值（`openssl rand -hex 32`）。
- [ ] Manager Ingress 使用 HTTPS 并限制访问来源；首次创建管理员账号，验证未登录请求被拒、
      项目账号只可访问获分配的 MCP。
- [ ] Gateway 入口置于完成 JWT 验签的可信网关之后（`auth.mode=trusted-gateway`），或切 `keycloak`
      让 Gateway 自己验签；只有在不可被非信任客户端访问的网络里才用 `none`。
- [ ] 已配 registry 推送凭据（`manager.dockerConfigSecret`）与 Git SSH 私钥 Secret。
- [ ] `gateway.publicBaseUrl` 与外部实际 HTTPS Origin 一致。
- [ ] `runtime.namespace` 与 release 命名空间隔离时，复核 Role/RoleBinding 的最小权限。
- [ ] 配好 PG 自动备份并演练一次恢复；确认 `learned_resource` 不备份也无影响。
