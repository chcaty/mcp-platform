# 部署与运维

本文覆盖 Go Manager、Go Gateway、内嵌 Console 和托管 MCP 的部署、扩容与恢复。Compose 使用宿主 Docker Engine，Helm 使用 Kubernetes API；PostgreSQL 保存平台状态，MCP 业务数据另行持久化。生产镜像运行阶段不需要 Node 或外部 CLI，构建阶段仍需编译 Console。

- [Docker Compose](#docker-compose)
- [Kubernetes](#kubernetes)
- [配置与密钥](#配置与密钥)
- [仓库配置](#仓库配置)
- [多副本与任务](#多副本与任务)
- [自动伸缩](#自动伸缩)
- [备份恢复与迁移](#备份恢复与迁移)
- [故障定位](#故障定位)

命令在仓库根目录执行，使用 Bash/WSL 语法。`<...>` 和示例域名须替换。完整 Chart 参数见 [Helm README](../deploy/helm/mcp-platform/README.md) 和 [values.yaml](../deploy/helm/mcp-platform/values.yaml)，数据库结构以 Go 迁移及 `manager db-check` 为准。

## Docker Compose

### 准备配置与启动

准备 Docker Engine、Compose 插件和镜像网络。WSL 中确认 Docker context 指向预期 Linux Engine，并能访问 `/var/run/docker.sock`。基础文件为 [compose.yaml](../deploy/docker/compose.yaml)。

```bash
cp deploy/docker/.env.example deploy/docker/.env
stat -c %g /var/run/docker.sock
openssl rand -hex 32
openssl rand -hex 32
```

将 socket 组 ID 写入 `DOCKER_GID`，两次随机结果分别写入两个独立 token；核对：

| 项目 | 用途与取值要求 |
| --- | --- |
| `DOCKER_GID` | 宿主 socket 的实际组 ID。 |
| `INTERNAL_SERVICE_TOKEN` | 独立的内部调用随机凭据。 |
| `GATEWAY_CONTROL_TOKEN` | 两端一致的控制通道随机凭据。 |
| `IMAGE_NAMESPACE` | 构建端和运行端都能访问的 MCP 镜像命名空间。 |
| `GATEWAY_PUBLIC_BASE_URL` | 客户端实际访问地址，例如 `http://localhost:8090`；对外使用真实 HTTPS 地址。 |
| `AUTH_MODE` | 按[身份边界](#配置与密钥)选择并验证。 |

```bash
docker compose --env-file deploy/docker/.env \
  -f deploy/docker/compose.yaml config --quiet
docker compose --env-file deploy/docker/.env \
  -f deploy/docker/compose.yaml up -d --build
docker compose --env-file deploy/docker/.env \
  -f deploy/docker/compose.yaml ps
```

默认 Console 是 `http://localhost:8081`，Gateway 是 `http://localhost:8090`。从受信入口直接进入 Console，无账号初始化或登录；上线前按[身份和认证入口](#身份和认证入口)配置管理来源或可信代理。Manager 挂载宿主 socket 并加入对应组，能创建/删除宿主容器，应使用专用主机。其他 socket 路径须同步改挂载和 Engine 配置，不能靠全员可写解决权限问题。

```bash
docker compose --env-file deploy/docker/.env \
  -f deploy/docker/compose.yaml exec manager-go /manager healthcheck
curl --fail http://localhost:8090/health/live
curl --fail http://localhost:8090/health/ready
```

`healthcheck` 不依赖 shell/curl。Gateway 首次获得有效快照前 readiness 可返回 503；Manager 恢复期间写操作也可返回 503。健康通过后再用测试 MCP 验证同步、构建、部署、发布和实际调用。

### BuildKit、镜像仓库与持久化

Compose 包含 BuildKit（`tcp://buildkitd:1234`）和本地 registry。BuildKit 构建与宿主 Engine 运行不共享网络命名空间；`IMAGE_NAMESPACE` 不能用 `localhost:5000` 指宿主 registry，应使用两端都可访问的域名/宿主地址，分别验证解析与连接。

本地 HTTP registry 还需要两侧分别允许不安全传输：

1. BuildKit 的配置中，为该 registry 设置 `http = true`，按需设置 `insecure = true`，将配置挂载到 BuildKit 使用的位置；可从 [buildkitd.toml.example](../deploy/docker/buildkitd.toml.example) 起步。
2. 宿主 Docker daemon 配置对应的 `insecure-registries`，重启 Engine 后确认配置生效。

daemon 配置不自动传给 BuildKit，Kubernetes 节点拉取也独立配置；生产使用可信 HTTPS registry。Manager 从 `DOCKER_CONFIG/config.json` 读取推送凭据，默认目录 `/app/state/.docker`。在管理机器 `docker login` 后通过 overlay 只读挂载专用配置目录，确保容器用户可读；不能依赖容器内不存在的 credential helper。

需要保存的内容分为三类：

| 内容 | 所在位置与恢复意义 |
| --- | --- |
| Manager 状态、平台配置、生成的仓库密钥 | Manager state 卷及 SSH 密钥卷；JSON 后端尤其依赖 state，使用 PostgreSQL 后仍要核对文件类内容。 |
| MCP 业务文件 | 由各 MCP 声明并挂载的运行卷；不包含在平台数据库备份中。 |
| registry 产物、BuildKit 缓存 | registry 数据卷决定本地镜像能否继续拉取；BuildKit 缓存可重建，但丢失会增加构建时间。 |

停机用同一组参数执行 `stop` 或 `down`，不加会删卷的 `-v`。

### Compose 使用 PostgreSQL

基础 Compose 不含 PostgreSQL。已有库设置 `DATA_BACKEND=postgres`、`DATABASE_URL`；Gateway 用 `GATEWAY_DATABASE_URL` 或复用 `DATABASE_URL`。连接地址须从容器网络可达。

没有现成数据库时，可在本地创建 `deploy/docker/compose.postgres.yaml`，下例仅用于测试单实例安装：

```yaml
services:
  postgres:
    image: postgres:17
    environment:
      POSTGRES_DB: mcp
      POSTGRES_USER: mcp
      POSTGRES_PASSWORD: ${MCP_DB_PASSWORD:?set MCP_DB_PASSWORD}
    volumes:
      - mcp-postgres:/var/lib/postgresql/data
    networks: [mcp-internal]
    healthcheck:
      test: [CMD-SHELL, "pg_isready -U mcp -d mcp"]
      interval: 5s
      timeout: 3s
      retries: 20
  manager-go:
    depends_on:
      postgres:
        condition: service_healthy
volumes:
  mcp-postgres:
```

设置 `MCP_DB_PASSWORD`，并配置 `DATA_BACKEND=postgres`、`DATABASE_URL=postgres://mcp:<URL-encoded-password>@postgres:5432/mcp?sslmode=disable`。密码中的保留字符须 URL 编码；远程按数据库要求配置 SSL。

```bash
docker compose --env-file deploy/docker/.env \
  -f deploy/docker/compose.yaml -f deploy/docker/compose.postgres.yaml \
  config --quiet
docker compose --env-file deploy/docker/.env \
  -f deploy/docker/compose.yaml -f deploy/docker/compose.postgres.yaml \
  up -d --build
docker compose --env-file deploy/docker/.env \
  -f deploy/docker/compose.yaml -f deploy/docker/compose.postgres.yaml \
  exec manager-go /manager db-check
```

Manager 启动执行迁移，`db-check` 只检查、不修复。旧 JSON 按[迁移步骤](#备份恢复与迁移)显式导入。

## Kubernetes

### 安装边界

使用 [Helm Chart](../deploy/helm/mcp-platform/README.md)，准备集群、存储类、registry 和 PostgreSQL。Chart 不安装数据库、Ingress Controller、Metrics Server、Prometheus 或 Adapter。

Manager 通过 ServiceAccount/client-go 工作，只支持 `manager.provider=kubernetes`。固定单副本、`Recreate` 策略；共享数据库不提供构建/流水线的多写者协调。默认 BuildKit 使用 privileged 容器，须满足集群准入策略；不能允许时应配置可用的外部 BuildKit 或验证 rootless 方案。

`runtime.namespace` 留空使用 release 命名空间，Chart 在其中配置 Deployment/Service/PVC/Pod/HPA 权限。不同平台应隔离运行命名空间：资源名 `mcp-<id>` 不含 Helm release，重复 ID 会冲突。

### 准备数据库、镜像与 Secret

最小数据库可由管理员预先创建，密码和连接串使用自己的安全分发渠道：

```sql
CREATE ROLE mcp LOGIN PASSWORD '<database-password>';
CREATE DATABASE mcp OWNER mcp;
```

Manager 初始化需创建 schema、表、索引和审计分区，使用专用库 owner 即可。拆分 Gateway 角色时按实际资源/任务/审计路径授权并验证建表开关，不需要数据库超级用户。

构建平台镜像需要使用仓库根目录作为 context，以包含本地 Go 模块和 Console：

```bash
REGISTRY=registry.example.com/team
TAG=release-tag
docker build -f deploy/docker/Dockerfile.manager-go -t "$REGISTRY/manager-go:$TAG" .
docker build -f deploy/docker/Dockerfile.gateway-go -t "$REGISTRY/gateway-go:$TAG" .
docker push "$REGISTRY/manager-go:$TAG"
docker push "$REGISTRY/gateway-go:$TAG"
```

用真实固定标签替换 `TAG`。Go 代理不可达时可用 Dockerfile 的 `GOPROXY` build arg。下面的 `database-url.txt` 保存完整连接串，例如 `postgres://mcp:<encoded-password>@<pg-host>:5432/mcp?sslmode=verify-full`；SSL 按数据库配置。凭据文件不提交到仓库。

```bash
kubectl create namespace mcp
kubectl -n mcp create secret generic mcp-db \
  --from-file=database-url=./database-url.txt
openssl rand -hex 32 > internal-service-token
openssl rand -hex 32 > gateway-control-token
openssl rand -hex 32 > gateway-download-secret
kubectl -n mcp create secret generic mcp-auth \
  --from-file=internal-service-token=./internal-service-token \
  --from-file=gateway-control-token=./gateway-control-token \
  --from-file=gateway-download-secret=./gateway-download-secret
```

若平台镜像、构建产物需要登录 registry，分别准备拉取与推送凭据：

```bash
kubectl -n mcp create secret generic mcp-build-registry \
  --from-file=config.json=./registry-config.json
kubectl -n mcp create secret generic mcp-image-pull \
  --type=kubernetes.io/dockerconfigjson \
  --from-file=.dockerconfigjson=./registry-config.json
```

`registry-config.json` 须含可直接使用的凭据。`imagePullSecrets` 供平台自身拉取，`runtime.imagePullSecret` 供 MCP Pod 拉取；运行命名空间不同还需创建同名 Secret。`manager.dockerConfigSecret` 只提供构建推送凭据。

### 最小 values 与安装

保存为 `mcp-values.yaml`，替换镜像标签、命名空间、registry 和外部地址：

```yaml
image:
  repository: registry.example.com/team/manager-go
  tag: "<release-tag>"
gatewayImage:
  repository: registry.example.com/team/gateway-go
  tag: "<release-tag>"
imagePullSecrets:
  - name: mcp-image-pull
auth:
  existingSecret: mcp-auth
  mode: keycloak
  keycloakIssuer: https://idp.example.com/realms/mcp
  keycloakAudience: mcp-platform
  keycloakJwksUri: https://idp.example.com/realms/mcp/protocol/openid-connect/certs
imageNamespace: registry.example.com/team/mcp
manager:
  replicas: 1
  provider: kubernetes
  dockerConfigSecret: mcp-build-registry
  database:
    existingSecret: mcp-db
gateway:
  replicas: 2
  publicBaseUrl: https://mcp-gateway.example.com
runtime:
  imagePullSecret: mcp-image-pull
state:
  enabled: true
  size: 1Gi
```

示例由 Gateway 验证 OIDC；可信入口模式见[配置与密钥](#配置与密钥)。Gateway 默认复用 Manager 数据库保存资源归属，任务存储另行启用。保留 state PVC 保存 SSH 密钥等文件；使用 PostgreSQL 也不能直接视为所有文件已持久化。关闭 state 前应另设存储，state 外的 SSH 目录需配置 `git.sshKeyExistingClaim`。

```bash
helm template mcp deploy/helm/mcp-platform -n mcp \
  -f mcp-values.yaml > rendered-mcp.yaml
helm upgrade --install mcp deploy/helm/mcp-platform -n mcp \
  -f mcp-values.yaml --wait --timeout 10m
kubectl -n mcp get deployments,pods,pvc
kubectl -n mcp get deployments -l app.kubernetes.io/instance=mcp
```

渲染和 `--wait` 通过后，查看日志、运行 `db-check`，再从 Console 验证 MCP 构建与调用。下面名称按渲染结果替换：

```bash
kubectl -n mcp logs deployment/<manager-deployment> --tail=100
kubectl -n mcp exec deployment/<manager-deployment> -- /manager db-check
kubectl -n mcp port-forward service/<manager-service> 8081:8080
```

入口配置 `ingress.manager`/`ingress.gateway`、域名与 TLS，代理须支持 SSE 和业务请求时长。Gateway Ingress 只转发 `/mcp`，不开放指标和健康端点。启用 NetworkPolicy 后 Manager 默认只接受 Gateway；经 Ingress 访问须配置 `allowExternalManager` 及集群来源限制，该开关本身不限定具体 Ingress Controller。

## 配置与密钥

### 身份和认证入口

以下凭据分属不同边界：

| 凭据 | 边界 |
| --- | --- |
| Console 受信准入 | 无平台账号登录；管理网络由部署环境限制，可选代理 token 配置后强制检查准入头。 |
| 模型授权码 | Manager `/mcp/management` 中按明确的 MCP ID、`deploy` / `publish` 和有效期授权。 |
| 业务 MCP Bearer token | Gateway 按原有 `AUTH_MODE` 识别调用者后再授权，三个业务 MCP 入口不变。 |
| Playground 模拟 Token | 通过专用调试头模拟业务调用者，不改变模型管理权限。 |
| `GATEWAY_CONTROL_TOKEN` | 快照与节点协同控制通道。 |
| `INTERNAL_SERVICE_TOKEN` | 独立的内部调用凭据。 |
| `MANAGER_GATEWAY_TOKEN` | 可选能力探测凭据；未设有专用只读探测回退。 |
| 下载/任务签名密钥 | 签名链接与任务句柄；所有 Gateway 必须一致。 |

`keycloak` 验证 issuer、audience 和 JWKS 签名；`trusted-gateway` 依赖外部验签入口并限制直连；`none` 使用配置的受信内网身份，不会根据填入的 token 切换用户。

`MANAGER_CONSOLE_TOKEN` 有值时，所有 Console/管理 API 请求必须携带正确的 `X-MCP-Console-Token`；由可信反向代理清除外部同名头后注入，不写入公共前端。token 为空时应用不额外检查来源网段，管理网络由部署环境的反代、防火墙或网络策略限制。模型管理 MCP 使用独立开关：

```dotenv
MANAGER_MCP_ENABLED=false
MANAGER_MCP_WRITE_ENABLED=false
```

模型管理入口与 Console 管理 API 由部署环境保持网络分离或独立路径限制，模型客户端只访问 `/mcp/management`，避免绕过授权码范围。

### 模型管理 MCP

模型连接 Manager 的 `/mcp/management`，该入口始终要求授权码，与 Console token 是否配置无关；业务调用仍连接 Gateway 的 `/mcp`、`/mcp/:serverId`、`/mcp/publish/:publicationId`。Manager MCP 总开关与写操作开关默认均关闭；管理员仍可在“设置 → 模型授权码”签发授权码，绑定 `mcpIds`、`deploy` / `publish` 和可选 `expiresAt`。授权码由设置页生成，不在环境变量中配置，也不能用 Console 代理 token 代替。

完整原码仅在创建响应中显示一次，持久化仅保存哈希和授权元数据；遗失后重新创建。模型使用 `Authorization: Bearer <模型授权码>`，调用地址不包含授权码，配置示例见[接入指南](mcp-integration-guide.md#模型管理-mcp)。停用、删除或到期阻止后续请求，已经提交的任务不会自动撤销；需要停止时按相应任务接口处理。Playground 模拟 Token 与 Gateway 用户身份环境变量保持原用途。

Helm `auth.existingSecret` 的三个必需 key 见安装示例，`manager-gateway-token` 和 `gateway-download-secret-previous` 可选；不用 existingSecret 时须在 auth values 配置有效随机值。

### 签名轮换与配置落点

下载签名接受当前/旧密钥，新签名使用当前密钥。任务优先用专用 key，未设按配置回退到下载等签名材料。滚动期间所有 Gateway 须能互验，待旧链接/任务有效窗口结束再移除旧值。Chart 支持的参数以模板为准。

`.env` 只传递 Compose `environment` 实际声明的变量；ConfigMap/Secret 更新也不代表进程自动重载。连接串、认证和签名变更后按加载方式重启并核对。`PIP_INDEX_URL` 是标准 pip 变量，仅影响对应构建下载，不替代 Go/npm/镜像代理。

Manager 非 root 用户须能读取 Secret/SSH/Docker 配置，生成目录须可写；核对 UID/GID、fsGroup、挂载和存储驱动。凭据引用用 `env:NAME`、`file:/path`，不嵌入仓库 URL。可选 FastDB 映射需地址、库名和 access-token；默认客户端限制同源重定向。

## 仓库配置

### 添加与持久化

仓库页管理 Git 同步、清单识别、版本和部署。先跑通一个仓库的完整链路；声明式导入参考 [repositories.example.json](../deploy/docker/repositories.example.json)：

```json
{
  "version": 1,
  "repositories": [
    {
      "id": "example",
      "url": "https://git.example.com/team/mcp-services.git",
      "ref": "main",
      "auth": "https-token",
      "secretRef": "env:MCP_GIT_TOKEN",
      "enabled": true,
      "mcpSelection": { "mcpIds": ["weather-mcp"] }
    }
  ]
}
```

Compose 将其保存为 `deploy/docker/repositories.json`，并启用已有 overlay：

```bash
docker compose --env-file deploy/docker/.env \
  -f deploy/docker/compose.yaml -f deploy/docker/compose.repositories.yaml \
  up -d
```

overlay 设置 `MCP_REPOSITORIES_FILE` 和 `MCP_GIT_TOKEN`，JSON 只含引用；其他已用 overlays 继续保留。

Helm 可用 ConfigMap 导入同一文件：

```bash
kubectl -n mcp create configmap mcp-repositories \
  --from-file=repositories.json=./repositories.json
kubectl -n mcp create secret generic mcp-git-https \
  --from-file=token=./git-token.txt
```

values 设置 `git.repositoriesExistingConfigMap: mcp-repositories`、`git.httpsTokenExistingSecret: mcp-git-https`，key 分别为 `repositories.json`、`token`；在仓库页核对实际认证、ref 和选择结果。

### SSH 与发布版本

SSH 仓库可使用平台生成的专用 deploy key，公钥登记到 Git、私钥持久化；也可注入 fallback：

```bash
kubectl -n mcp create secret generic mcp-git-ssh \
  --from-file=private-key=./deploy-key
```

设置 `git.existingSecret: mcp-git-ssh`。仓库专用密钥优先，更换 fallback 不替换已有专用密钥；路径须存在且容器可读。

同步、构建、部署、发布是不同阶段；审批后核对实际 commit、镜像和环境，以服务端 build/deployment 记录判断版本，不只看手输 tag。新 MCP 不出现时检查 enabled、ref、`mcpSelection.mcpIds` 和清单校验，再定位启动错误。

## 多副本与任务

### Gateway 扩容与 MCP 扩容

这两种副本数分别解决不同问题：

| 对象 | 配置 | 必要条件与边界 |
| --- | --- | --- |
| Manager | `manager.replicas: 1` | 单写者；Chart 阻止多副本，不能通过手动 scale 绕开。 |
| Gateway | `gateway.replicas` 或 Gateway HPA | 接收客户端连接；共享路由、身份配置、签名密钥和必要的资源/任务归属。 |
| 某个 MCP | 清单 `runtime.replicas` 或其 HPA | MCP 自身能并行运行，状态、任务和存储允许多副本。 |

Helm 和 MicroK8s 清单用 `<服务名>.<平台命名空间>.svc` 作为 Gateway 内部地址。注册或更新 MCP 时，Manager 从该 Service 的 EndpointSlice 找到已就绪且未终止的 Gateway Pod。所有这些 Pod 都应用目标路由版本，Manager 才重新探测 MCP。确认期间如果发生滚动更新，Manager 会按新的就绪副本集合重新检查。自定义部署应使用由选择器关联 Gateway Pod 的 Service，并允许 Manager 直接访问 Pod 的服务端口。

若注册返回路由确认超时，期望配置已保存。用 `kubectl -n <平台命名空间> get endpointslice -l kubernetes.io/service-name=<Gateway服务名> -o yaml` 核对每个地址的 `conditions.ready` 和 `conditions.terminating`，并检查 Manager 的 ServiceAccount 在该命名空间有读取指定 Service（`get`）和列出 EndpointSlice（`list`）的权限。修复后可用普通 PUT 重试同一服务。Helm 会在平台命名空间授予这两项权限，即使托管的 MCP 部署在另一个命名空间。

Manager 观察 Ready MCP Pod 并发布快照，Gateway 通过 Pod IP 直连，需放通相应网络。`gateway.spreadStatelessCalls` 默认开启，按 P2C 比较候选负载分摊调用；共享负载有延迟。设为 `false` 保留默认连接路径，但不提供任意会话迁移。

动态资源归属也需共享。Helm 默认复用 Manager 数据库；独立部署核对 `GATEWAY_DATABASE_URL`/`DATABASE_URL` 或控制面镜像路径。丢失归属后可能需重新调用生成资源的工具。

动态资源现在同时记录生成文件的副本与运行目标，原副本下线或换源后会明确拒绝读取。升级时先启动 Manager，创建与原归属表并存的 `<learned_table>_target` 表，再滚动更新 Gateway；使用专用数据库角色时也要授予新表读写权限。原表与旧记录保留，新旧两张表共用容量和过期清理限制。

### 平台任务存储

需要跨 Gateway、跨 MCP Pod 定位平台托管任务时，显式启用任务存储：

```yaml
gateway:
  taskStore:
    enabled: true
    ttlMs: 3600000
    ensureSchema: true
    taskOrphanGraceMs: 60000
```

Gateway 须共享任务库和签名材料；内存记录仅进程可见，自定义部署仍要核对。记录保存身份、授权范围、MCP 和副本，让 `tasks/get`、`tasks/result`、`tasks/cancel` 回到正确后端，不保存下游运行内存或迁移业务任务。

TTL 控制保留，孤儿宽限控制丢失后的清理，都不是执行超时。句柄绑定创建者及访问范围；下游仍需设计取消、幂等和恢复。

### 排空与有状态存储

终止中的 Pod 尽量不接新工作，已有任务保留归属；Pod 消失后未完成记录按规则失败。观察传播和终止窗口有限，不能保证长任务排空。`gateway.terminationGracePeriodSeconds` 仅影响 Gateway；动态 MCP Deployment 没有等价 Chart 参数，HPA 也不等待任务归零。长任务须由 MCP 配合终止协议并实测。

默认 distroless 无 `sh`，`gateway.preStopSleepSeconds` 保持默认 0；非零 shell hook 需配套镜像。PDB 不阻止所有更新、缩容和故障。

MCP 卷当前为 `ReadWriteOnce` PVC，同一实例副本复用卷；跨节点可能 Multi-Attach，允许挂载也不等于应用可并发写。多副本应设计数据库/对象存储或适合并发的共享存储，平台不会自动分片。

## 自动伸缩

### 两条伸缩链

Gateway HPA 扩入口、MCP HPA 扩下游，分别配置。Gateway CPU HPA 需 Metrics Server 和 CPU request：

```yaml
gateway:
  autoscaling:
    enabled: true
    minReplicas: 2
    maxReplicas: 6
    targetCPUUtilizationPercentage: 70
  resources:
    requests:
      cpu: 250m
      memory: 256Mi
```

Manager 部署 MCP 时生成其 HPA，需共享 PostgreSQL task store、Gateway metrics、Prometheus、Adapter 和可多副本运行的 MCP：

```yaml
gateway:
  taskStore:
    enabled: true
  metrics:
    enabled: true
runtime:
  autoscaling:
    enabled: true
    minReplicas: 1
    maxReplicas: 10
    targetActiveTasksPerReplica: 5
```

MCP 的 `runtime.autoscaling` 可覆盖/禁用平台默认策略。补充 CPU 指标须为 MCP 声明 CPU request。

### 指标接入与验证

`/metrics` 默认关闭返回 404，开启后须按内部无认证端点保护。Chart 注解不代表监控已配置。`mcp_active_tasks{server_id="..."}` 是共享库的 MCP 任务总量，多 Gateway 须去重；Adapter 规则示意：

```yaml
externalRules:
  - seriesQuery: 'mcp_active_tasks'
    resources:
      namespaced: false
    name:
      matches: '^mcp_active_tasks$'
      as: mcp_active_tasks
    metricsQuery: 'max(<<.Series>>{<<.LabelMatchers>>}) by (server_id)'
```

规则并入 Adapter，核对标签。`max` 仅针对共享总量，本地指标另定聚合。计数失败保留准入旧负载，指标不伪装为零；同时观察数据库错误与抓取时间。

```bash
kubectl get --raw /apis/external.metrics.k8s.io/v1beta1
kubectl get --raw \
  '/apis/external.metrics.k8s.io/v1beta1/namespaces/mcp/mcp_active_tasks?labelSelector=server_id%3Dweather-mcp'
kubectl -n <runtime-namespace> get hpa
kubectl -n <runtime-namespace> describe hpa mcp-weather-mcp
```

先用固定副本验证分发/归属，再检查 HPA 条件、指标、Pod Ready 与实际流量。抓取、缓存、调度和镜像就绪均有延迟，耗时须实测。缩容稳定窗口/限速不保证任务排空；同步调用为主的服务应另评估 CPU/业务指标。

### 准入控制

准入用于限制短时间突发，不替代 HPA。模式实际为 `off`、`observe`、`enforce`，建议先观察再执行：

```yaml
gateway:
  admission:
    mode: observe
    maxInFlightPerReplica: 0
    ceilingMultiplier: 2
    syncWaitMs: 3000
    maxQueue: 64
    retryAfterMs: 1000
```

显式上限大于 0 时优先使用，否则从 MCP autoscaling 目标推导；无有效容量则不作过载拦截。容量只算可接新工作的副本，在途工作仍包括排空副本。

`observe` 放行并计数；`enforce` 超限时任务创建直接拒绝，同步调用在预算内有限排队，取消会退出。客户端按重试提示退避，写操作保持幂等。共享计数最终一致、本地保留量未全局同步，因此这是背压而非严格分布式配额。

## 备份恢复与迁移

### 备份对象与停机边界

备份覆盖 PostgreSQL、Manager 文件/SSH 密钥、MCP 业务卷、所需镜像与部署配置；BuildKit 缓存可重建，其余不能假定可丢弃。记录平台/数据库版本与 values/overlays，敏感备份妥善保存。迁移前暂停发布并等待任务稳定，避免数据库和运行状态取自不同时刻。

备份旧版 Manager 时一并归档 `release-versions.json` 或 `mcp_platform.release_versions` 中的冻结清单、检查证据及撤回修订。registry 中被引用的镜像 digest 也须单独保留。新版本的启动及 JSON 转 PostgreSQL 流程只处理在用状态，历史发行归档随备份单独迁移。

```bash
pg_dump --dbname="$DATABASE_URL" --format=custom \
  --schema=mcp_platform --file=mcp-platform.dump
pg_restore --list mcp-platform.dump
```

连接串不写入可提交脚本。schema 备份含审计分区，不含角色/其他 schema；另存权限和业务库。JSON 应停写后备份完整 state，单文件原子写不等于多文档事务。PVC/named volume 按存储提供者做一致性快照。

### 退役独立市场发行接口

本版本移除了旧市场发行的检查、创建、撤回、历史查询和按 `releaseId` 新部署。以下步骤在升级 Manager **之前**执行。可从新版本取盘点脚本，在旧版仍服务期间先核实调用方与产物。仓库构建部署、模型部署授权和工具组合发布各自使用原入口。

1. **选对数据源。** 按实际 Manager 的 `DATA_BACKEND` 逐个环境盘点。JSON 使用停写后的 `MCP_DATA_DIR` 副本。Compose 通常挂载在 Manager 的 `/app/state`，Helm 以实际 values、挂载的 PVC 和命名空间为准。PostgreSQL 使用只有 SELECT 权限的账号或恢复库。不要用开发机的空目录代替生产数据。

   ```bash
   node scripts/inspect-release-usage.mjs --data-dir /backup/manager-state
   # PostgreSQL 在装好仓库依赖的运维机上运行，通过环境提供 DATABASE_URL
   node scripts/inspect-release-usage.mjs --postgres
   ```

   脚本读取发行、部署和构建三个集合，PostgreSQL 使用同一只读事务。报告中 `counts` 的 `null` 表示文件或表缺失，`0` 表示读到空集合。报告只列关联 ID、状态与比对结果。原始快照含私有运行清单和环境配置，按敏感备份保管。
2. **核对实例与回滚。** `references` 分列当前实例和上一修订，包括已停止实例。对引用缺失、来源/commit/digest 不符或缺少 runtime/image 的记录逐个查证。`legacyRollback` 单列只有上一镜像、缺少上一修订的实例，无法据此还原当时的环境。保留实例 ID、两份修订、端点、环境覆盖、存储卷和 registry 中的镜像 digest。在恢复环境按实际 Docker/Kubernetes 驱动演练重试与回滚。
3. **迁移新部署调用。** 对已发布记录，先确认 `buildEvidence=snapshot-matches` 且 `tagResolution=original-build`。二者分别表示冻结清单与成功构建一致、该 tag 在同一仓库及 MCP 下唯一指向原构建（含声明的别名）。再核对镜像可拉取及原调用的实例配置，改用 `POST /api/deployments` 的 `repoId + mcpId + tag`。缺失、不同或歧义的产物进入人工处理；需要重建时从明确的 commit 创建新构建，单独验证产物。撤回记录连同原因与证据归档，禁止将其批量转成 tag 部署。
4. **核对目录和调用方。** 在旧 Manager 上按 `source=release` 筛出含历史发行来源的条目。仓库与部署都已移除的条目，确认是归档还是重新登记来源。查管理入口访问日志中的 `release-check`、`releases`（含列表读取和撤回），以及审计中的 `release.publish`、`release.withdraw` 和 `deployment.deploy` 的 `release:<id>`。与 CI、脚本及 API 调用方确认迁移，一个空集合或一段时间无审计记录都不足以证明没有调用方。
5. **切换与恢复。** 暂停旧接口写入后复盘一次，保存完整发行记录、撤回修订和部署映射，在恢复库验证旧版 Manager 可以读取备份。调用方改用已核验的 tag 后升级 Manager，复查市场目录、部署详情、实例健康及回滚修订。已有部署及上一修订保留历史 ID 供追溯。物理删表、删文件和镜像清理单独按保留期处理。切换异常时恢复原调用方及匹配版本的 Manager，按备份核对运行实例后再开放写入。

### JSON 切换到 PostgreSQL

迁移开关是 `MIGRATE_JSON_TO_PG=true`，Helm 为 `manager.database.migrateJson: true`。各文档仅在对应实体表为空时导入，不是任意合并或全局永久完成标记。

1. 暂停管理写入、构建与发布，备份旧 state 和密钥。确认没有第二个 Manager 继续写旧数据。
2. 创建目标数据库，保持旧 state 挂载，配置数据库连接与迁移开关。由一个 Manager 启动并完成 schema 迁移和文档加载。
3. 检查迁移日志，运行 `db-check`，逐项核对仓库/MCP、构建和部署历史、流水线、平台设置、工具组合及模型授权码元数据、哈希与撤销状态。文件类密钥和本地业务数据另外核对。
4. 移除迁移开关后重启，确认数据来自 PostgreSQL，执行一次读取与可回收的写入验证，再恢复管理操作。
5. 保留旧备份。若要关闭 state PVC，先迁走仍需持久化的 SSH 私钥等文件，再单独变更存储；不要在首次导入的同一次变更中删除源卷。

一个文档对应多张表时，只要其中一张已有数据，Manager 就会跳过该文档的 JSON 导入。请按文档核对结果。

`npm run migrate:state` 另用于离线导入旧版仓库、构建、部署、流水线和平台配置。它要求 Manager 已建表，并在一个事务内按 ID 更新已有记录。仅在确定需要覆盖目标记录时使用；迁移当前平台的完整状态请按上面的 Manager 启动流程操作。

旧 JSON/PostgreSQL 账号与管理 Session 数据不自动删除，也不会转换为模型授权码。保留原备份；若后续清理历史数据，应独立核对保留要求与恢复方案，不把账号表存在理解成当前仍提供账号登录。

### 恢复与版本升级

先在隔离环境演练数据库、密钥与镜像配套恢复；正式恢复保持单 Manager，完成后逐步开放入口。

```bash
pg_restore --dbname="$RESTORE_DATABASE_URL" \
  --no-owner --no-privileges mcp-platform.dump
```

目标应是预建空库、权限匹配；不要直接覆盖服务中数据库或默认加 `--clean`。启动匹配版本后执行 `db-check` 和业务验证。

升级先备份、固定标签、渲染再发布。`helm rollback` 不撤销 SQL、动态 MCP 工作负载、PVC 或业务副作用，降级兼容需单独验证。恢复的任务/资源可能指向旧 Pod，不能复活下游内存；有副作用的任务先核对结果再重试。

首次升级到支持部署目标归属复核的 Manager，或降回旧版前，请先暂停提交模型流水线，等待已受理的流水线结束或取消。新版本会随任务保存受理时的实例归属，供构建完成或重启恢复时复核。旧版创建的任务没有这条记录，旧版 Manager 也无法用它校验部署。Compose 和 Kubernetes 部署都适用。

## 故障定位

### 调用观测

Console 的“调用观测”通过 Manager 读取各 Gateway 的内部统计，默认采集，不需要开启 Prometheus，也不需要安装额外监控服务。Gateway 必须配置与 Manager 一致的控制凭据；内部统计接口缺少服务端凭据时返回 503，请求凭据错误时返回 401。`GATEWAY_METRICS_ENABLED` / `gateway.metrics.enabled` 只控制公开的 `/metrics` 抓取端点，仍按部署需要显式开启。

页面提供 15/30/60 分钟窗口、服务/工具/节点筛选、成功率/平均耗时/每分钟调用、工具排行、错误与慢调用筛查和节点状态。窗口汇总由 Go 计算；失败或旧版节点造成的数据不完整会单独提示。近期记录每节点最多保留 500 条、最长 60 分钟，跨节点筛选后最多返回 200 条。累计计数、趋势和近期记录均属于进程内统计，Gateway 重启后清空，不能替代持久审计或长期监控。

统计只记录已识别工具请求的服务、工具、完成时间、状态和耗时，不保存调用参数、返回正文或用户凭据。Tasks 创建响应的成功和耗时不代表异步任务最终完成。使用近期记录中的错误和耗时定位目标后，再查看对应 MCP 运行日志；该页面不提供完整链路追踪、请求正文或 P95 分位数。

### 先确定失败链路

按“入口 → Manager 状态与权限 → 仓库 → BuildKit/registry → 运行环境 → Gateway → 下游 MCP”逐段确认。记录请求时间、服务 ID、build/deployment/task ID、commit 和错误原文。健康检查、入口可达或 Pod Running 都只覆盖各自一段。

| 现象 | 首先检查 |
| --- | --- |
| Compose 解析失败 | 使用同一 `--env-file` 和所有 overlay 执行 `config --quiet`；补必填 token，确认 named volume 与环境变量已声明。 |
| Manager 报 Docker socket permission denied | socket 挂载、实际 socket GID、`DOCKER_GID`、容器补充组和当前 Docker context；不要改成全员可写。 |
| Manager 正常但 MCP 无法启动 | provider 是否匹配部署方式、Engine/Kubernetes 权限、资源配额、运行镜像拉取与健康检查地址。 |
| Manager 写操作 503 | 是否仍在恢复初始化，结合日志判断；恢复完成前不要不断重试构建/删除等有副作用操作。 |
| Gateway readiness 503 | 控制地址、control token、Manager 可达性以及有效路由快照是否已应用。 |
| Console 中没有可调用地址 | `GATEWAY_PUBLIC_BASE_URL` 是否为真实可访问地址，是否重启并被 Manager 读取；示例占位域名不能用于生产。 |
| Console/管理 API 被拒 | 配置 `MANAGER_CONSOLE_TOKEN` 时核对代理是否注入正确准入头；另检查部署环境的反代、防火墙或网络策略。 |
| 模型无法部署或发布 | Manager MCP 与写操作两个开关、Manager 地址、Bearer 授权码的有效期/启停状态，以及目标 MCP ID 和 deploy/publish 范围；不要把模型请求送到 Gateway 或 Console 管理 API。 |
| 填 token 仍是匿名用户 | 检查 `AUTH_MODE=none`、前端实际请求、可信入口和身份映射；none 使用配置的内网身份。 |
| 仓库不出现新 MCP | 仓库 enabled/ref、选择列表、清单发现和校验错误，确认新 commit 已同步。 |
| HTTPS/SSH 同步失败 | 凭据类型、secretRef、私钥持久化与读取权限，以及仓库服务的访问授权。 |
| 构建基础镜像超时 | BuildKit 到 registry 的网络、证书与 mirror；推送重试参数不能解决 `FROM` 拉取失败。 |
| 构建推送 401/403 | `DOCKER_CONFIG/config.json` 或 `manager.dockerConfigSecret`、权限、过期凭据、缺失 credential helper。 |
| MCP Pod ImagePullBackOff | 运行命名空间内的 `runtime.imagePullSecret`、节点到 registry 的网络/证书；与 Manager 推送成功分开查。 |
| MCP exited before health check passed | 下游启动日志、命令、工作目录、环境变量、监听地址与端口；加长健康等待不能修复已退出进程。 |
| 工具调用 context deadline exceeded | 客户端、代理、Gateway 和下游的各层超时，关联工具日志确认是否仍在执行；有副作用时先查结果再重试。 |
| 偶发 Unknown resource URI | 动态资源是否有共享归属、记录是否过期/丢失、生成资源的工具是否成功，以及调用用户/范围是否一致。 |
| 任务在另一个 Gateway 查不到 | 是否共享 PostgreSQL task store、签名密钥是否一致、创建者与访问范围是否匹配、原 MCP Pod 是否仍存在。 |
| 新 MCP 副本没有流量 | Ready 状态、Pod 观察/控制快照、Gateway 到 Pod IP 网络、`spreadStatelessCalls` 与实际路由候选。 |
| 多副本 Pending/Multi-Attach | PVC 的 ReadWriteOnce 和应用并发写能力；增加副本数不能解决单写存储约束。 |
| HPA 指标 unknown | task store、metrics、Prometheus 抓取、Adapter、标签和 external metrics API，确认未把全局计数按 Gateway 求和。 |
| 429 或排队超时 | 准入模式/容量与真实负载、调用者重试、下游延迟；先看指标再决定调大上限。 |
| PostgreSQL 权限或结构差异 | 实际连接用户、schema/表权限、迁移日志和 `db-check` 输出；只检查命令不会自动修复。 |

### 常用只读检查

Compose 日志使用实际启用的文件组合；Kubernetes 检查 release 命名空间与运行命名空间，二者可能不同。以下命令不依赖 distroless 容器内存在 shell：

```bash
docker compose --env-file deploy/docker/.env \
  -f deploy/docker/compose.yaml logs --tail=150 manager-go gateway-go buildkitd
kubectl -n mcp get pods,events
kubectl -n mcp logs deployment/<manager-deployment> --tail=150
kubectl -n mcp logs deployment/<gateway-deployment> --tail=150
kubectl -n <runtime-namespace> describe pod <mcp-pod>
kubectl -n <runtime-namespace> logs <mcp-pod> --tail=150
kubectl -n <runtime-namespace> get deployment,service,pvc,hpa
```

Manager 健康可用 `/manager healthcheck`，数据库结构可用 `/manager db-check`。Gateway `/health/live` 与 `/health/ready` 用于不同探针；不要因某个 MCP 暂时离线就直接重启全部 Gateway。平台镜像默认没有 `sh`、curl、psql 等工具，需要网络/SQL 调试时在有相应工具的管理环境或专用调试 Pod 执行。

BuildKit 会重试向 registry 推送镜像时的临时错误。旧版部署文件中的 `MCP_BUILD_PUSH_RETRIES`、`MCP_BUILD_PUSH_RETRY_DELAY_MS` 和 Helm 的 `manager.buildPushRetries` 可以移除，这些值过去未传给 BuildKit。

### 隔离链路验收

在 Linux / WSL 的仓库根目录运行下列用例。需要 Go、Python 3；镜像用例另需 Docker Engine 和 Compose（支持 `!override` / `!reset`）。源码构建 Manager/Gateway，夹具复用 Gateway 的官方 MCP Go SDK，不另装 SDK 或业务 MCP。所有端口动态分配，状态、凭据及测试仓库独立创建，不读取开发 `.env`。执行前确认脚本已适配当前受信 Console 和模型授权码流程；旧账号验收不能作为当前入口验收。

```bash
REPO_ROOT="$PWD"
ACCEPTANCE_DIR=$(mktemp -d)
mkdir -p "$ACCEPTANCE_DIR/bin"
(cd apps/manager-go && CGO_ENABLED=0 go build -o "$ACCEPTANCE_DIR/bin/manager" ./cmd/manager)
(cd apps/gateway-go && CGO_ENABLED=0 go build -o "$ACCEPTANCE_DIR/bin/gateway" ./cmd/gateway)
(cd apps/gateway-go && CGO_ENABLED=0 GOOS=linux go build -o "$ACCEPTANCE_DIR/bin/fixture" "$REPO_ROOT/scripts/acceptance/fixture/main.go")
python3 -B scripts/acceptance/local.py --repo-root "$REPO_ROOT" \
  --run-root "$ACCEPTANCE_DIR/local" --bin-dir "$ACCEPTANCE_DIR/bin" \
  --report "$REPO_ROOT/tmp-verify/acceptance/native-local.json"

ACCEPTANCE_TAG="acceptance-$(date +%Y%m%d%H%M%S)"
docker build -f deploy/docker/Dockerfile.manager-go -t "mcp-acceptance/manager-go:$ACCEPTANCE_TAG" .
docker build -f deploy/docker/Dockerfile.gateway-go -t "mcp-acceptance/gateway-go:$ACCEPTANCE_TAG" .
python3 -B scripts/acceptance/docker.py --repo-root "$REPO_ROOT" \
  --run-root "$REPO_ROOT/tmp-verify/acceptance/$ACCEPTANCE_TAG/docker" \
  --bin-dir "$ACCEPTANCE_DIR/bin" --image-tag "$ACCEPTANCE_TAG" \
  --report "$REPO_ROOT/tmp-verify/acceptance/$ACCEPTANCE_TAG/docker-git.json"
```

`local.py` 验证逐个上线、源码重载、坏清单恢复、工具组合、观测、权限和进程重启；`docker.py` 使用真实生产 Dockerfile、Git 提交、BuildKit 和私有测试 registry，验证构建、部署、升级/回滚、重试/取消、发布及重启恢复。构建/部署操作日志按字节游标续读并与完整输出对比，容器日志另外检查 `since`。报告须同时满足 `passed: true`、`details.completed: true` 和清理步骤通过，不能用执行中的部分结果判定通过。

Docker 用例仅发布回环端口，让 BuildKit 与测试 registry 共享网络命名空间，避免修改宿主 daemon 的 registry 配置。它清理本次容器、网络、卷和业务夹具镜像；保留平台镜像、报告和运行目录供定位。临时凭据位于该目录的 `compose.env`，不提交；确认不再排查后清理本次目录和临时二进制。WSL 没有 Linux Docker socket 时，验收工具可通过 PATH 中的 Docker Desktop `docker.exe` 控制同一个 Engine；这不意味着原生 WSL Manager 已获得 socket。

2026-10-29 已完成当时版本的 WSL 原生本地进程链路与 Docker Compose Git/JSON 单 Gateway 链路；仓库日志页面另有浏览器检查。其中账号创建、登录和项目账号范围结果仅为历史证据，不代表当前免账号入口或模型授权码已在该拓扑验收。该记录不覆盖 PostgreSQL 备份恢复、Kubernetes、多 Gateway、Tasks 推送、MCP Apps 或长期负载目标。当前管理边界、完整开发启动器及真实业务 MCP 的依赖安装仍应在目标开发环境验收。

完成修复后验证原来失败的链路：既检查错误是否消失，也确认版本、访问范围、任务归属和持久化结果正确。本文说明当前实现和操作步骤，不替代目标环境的安装、恢复、伸缩与终止行为验收。
