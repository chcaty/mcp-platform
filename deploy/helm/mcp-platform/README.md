# MCP Platform Helm Chart

Chart 部署单副本 Go Manager（含 Console）、可扩展 Go Gateway，以及可选 BuildKit。Manager 通过 Kubernetes API 创建托管 MCP 的工作负载；Chart 不部署 PostgreSQL、镜像仓库、Ingress Controller、Metrics Server 或 Prometheus Adapter。

安装、Secret 示例、数据库迁移、扩缩容和故障定位统一见[部署与运维](../../../docs/operations.md#kubernetes)。本文只索引 Chart 参数和模板限制；默认值及完整注释见 [values.yaml](values.yaml)，环境变量映射见 [templates/](templates/)。

## 安装入口

准备数据库和凭据后，将站点配置写入独立的 `values-site.yaml`：

```bash
helm lint deploy/helm/mcp-platform -f values-site.yaml
helm template mcp deploy/helm/mcp-platform \
  --namespace mcp-platform -f values-site.yaml > rendered.yaml
helm upgrade --install mcp deploy/helm/mcp-platform \
  --namespace mcp-platform --create-namespace -f values-site.yaml
```

默认 values 含占位域名，不能直接用于生产。先检查渲染结果、Secret 引用、运行命名空间、镜像推拉地址和公开访问地址。镜像应使用固定 tag 或摘要，并确认与所用 Chart 的版本兼容。

## 参数分组

| 参数 | 用途与边界 |
|---|---|
| `image.*` / `gatewayImage.*` | Manager 和 Gateway 的独立镜像；Manager 镜像已经嵌入 Console。默认 tag 为 `latest`，因此默认 `pullPolicy: Always`；固定版本 tag 后可改回 `IfNotPresent` |
| `imagePullSecrets` | 拉取平台自身镜像的凭据；与托管 MCP 的拉取凭据分开 |
| `auth.*` | 用户认证模式及内部服务、控制通道、下载签名凭据 |
| `git.*` | 声明式仓库 ConfigMap、SSH 密钥、HTTPS secret-ref 及仓库部署密钥持久化 |
| `manager.*` | 单写者、运行时、节点发现、超时、构建、数据库设置，以及 Console 准入令牌与探针/资源/终止宽限期 |
| `buildkitd.*` | 内置构建 daemon、权限与缓存，或外部 BuildKit 地址 |
| `gateway.*` | 副本、公开 URL、数据库、Tasks、指标、准入和网关自身 HPA |
| `runtime.*` | 托管 MCP 的命名空间、镜像拉取、资源、PVC、副本及 HPA 默认值 |
| `state.*` | Manager 状态卷，不挂载给 Gateway |
| `networkPolicy.*` / `ingress.*` | 网络隔离和两个角色的访问入口（`annotations` 透传控制器行为） |

## 模板约束

- `manager.replicas` 必须为 `1`，更新策略为 `Recreate`。PostgreSQL 后端同样不支持多个 Manager 同时执行工作流。
- `manager.provider` 必须为 `kubernetes`。需要 Docker Engine 驱动时使用 [Compose](../../../docs/operations.md#docker-compose)。Chart 不挂宿主 Docker socket。
- Manager / Gateway 默认使用 distroless 非 root 镜像（UID/GID `65532`）；镜像没有 shell。Gateway 默认不创建基于 `sh` 的 preStop hook。终止宽限期本身不构成任务排空保证。
- Gateway 在收到 SIGTERM 后先把 readiness 置为 503 并继续服务 `gateway.shutdownDrainMilliseconds`（默认 5000，整数毫秒），让 kube-proxy 先把该副本摘出 Endpoints，再关闭监听。该值必须小于 `terminationGracePeriodSeconds` 的毫秒值，否则模板拒绝渲染（kubelet 会在排空中途杀掉 Pod）；排空只覆盖新建连接，长请求仍由宽限期兜底。
- 使用 `auth.existingSecret` 时，Secret 需要 `internal-service-token`、`gateway-control-token`、`gateway-download-secret`；可选独立 `manager-gateway-token` 及轮换期 `gateway-download-secret-previous`。由 Chart 创建 Secret 时，下载签名密钥留空会回退到内部凭据，生产应独立设置。
- `manager.database.existingSecret`（默认 key `database-url`）或 `manager.database.url` 选择 PostgreSQL。Gateway 的状态/任务配置需按运维指南使用同一预期数据库，不能只修改 Manager 一端。
- `state.enabled=false` 仅适用于已经正确配置外部持久化的环境。即使平台状态进入数据库，Git 部署私钥、业务卷、镜像仓库和构建缓存也有各自的存储边界。
- `git.sshKeyDir` 指到状态卷之外时，需要 `git.sshKeyExistingClaim` 保证仓库部署私钥持久化。`git.repositoriesExistingConfigMap` 需要 `repositories.json`，启用后仓库定义由文件管理，Console / API 不能直接修改。
- 内置 BuildKit 默认 rootful / privileged；rootless 模式需匹配带 rootless 后缀的镜像和节点能力。使用外部构建器时禁用内置 daemon 并配置地址。
- Manager 的 `startupProbe` 默认给 180s 预算（5s × 36），readiness 超时 3s、liveness 超时 `manager.probeTimeoutSeconds`（默认 10s）。原因：Manager 建表/迁移完成前不监听，仓库同步的 GC 停顿会把响应推到数秒，1s 默认超时会在启动或同步中途把 Pod 判死。更慢的集群调 `manager.startupFailureThreshold`。
- `manager.resources`、`gateway.resources`、`buildkitd.resources` 都有默认值（非空）：默认 requests/limits 见 values.yaml，大仓库同步或高并发构建时按注释调整；不确定时至少保留内存 limit，否则节点压力下 OOMKill 的退出码是 137。
- `runtime.namespace` 与 release 命名空间不同时，Chart 在 release 命名空间额外创建只读 Pod 的 Role/RoleBinding，供 Manager 发现 Gateway 副本；缺少它时节点发现会静默退化为探测 Service。
- 平台镜像、BuildKit 推镜像、托管 MCP 拉镜像分别有凭据路径；只设置 `imagePullSecrets` 不能让构建器推送到私有仓库。
- `gateway.fastdb.*` 是平台自己的部门映射客户端；配置服务地址时同时提供数据库及凭据引用，不复用下游 MCP 的业务配置。

## 副本与网络

Gateway 副本和托管 MCP 副本是两个层级。`gateway.autoscaling` 渲染 Gateway HPA；`runtime.autoscaling` 是 Manager 创建 MCP HPA 时的默认值，不会让 Chart 提前生成 MCP Deployment。Tasks 共享状态、亲和、排空、指标聚合和准入规则见[多副本与任务](../../../docs/operations.md#多副本与任务)及[自动伸缩](../../../docs/operations.md#自动伸缩)。

`gateway.publicBaseUrl` 用于对外调用和签名下载链接，必须是客户端实际可达的地址。Ingress 将管理页面/API 与 MCP 数据面分开；`/metrics` 不应公开到互联网。网络策略是否生效取决于集群 CNI，不能替代入口认证和服务端授权。

升级前备份状态、密钥和 MCP 业务卷，保留数据库与 Chart / 镜像版本对应关系。恢复、单次 JSON 导入和发布验收见[备份恢复与迁移](../../../docs/operations.md#备份恢复与迁移)与[需求基线](../../../docs/requirements.md)。
