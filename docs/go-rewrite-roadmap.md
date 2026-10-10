# Go 重写：目标、未完待办与未验证项

> 分支: `feat/gateway-go-rewrite`　日期: 2026-10-01　（第八轮修订：全文重新钉到 `4845c3c`，
> 修正 §5.3 的规模计数与 §3/§4 的失效引用，并删掉与 §5.1 矛盾的"三处是待办"注记）
> 说明: 本文件为工作待办与未验证清单（历史说明曾称"不纳入版本管理"，现已纳入
> 版本管理以便跟踪）。
>
> **功能面已完成并验证**：34 个提交在 `34ae6eb..4845c3c`，三个 module 的
> gofmt/build/vet/test/`-race` 全绿，关键修复做过变异验证，local 模式做过真机冒烟，
> 两个镜像实际构建并运行过（`/health` 200、探针语义正确）。**本文件只保留未完成与未验证
> 的事项**；已完成项不再列出，实现与证据在 git 历史里（少数已收口项保留一条结论与验证方式，
> 作为"不要再讨论一遍"的凭据，见 §2 与 §3#8）。
>
> **引用口径**：除特别注明外，本文所有 file:line 与计数均以 `4845c3c` 为准。规模数字用
> `find <module> -name '*.go' ! -name '*_test.go' | xargs wc -l` 统计（不含测试）。

## 0. 重写目标（判断"做完了没"的标尺）

这不是一次逐行移植，**重写的目的就是两件事**：

1. **性能更好**：Gateway 是每请求都在的转发热路径，用 Go 去掉 Node 的单线程事件循环与
   每请求的 JS 开销，让 P99 延迟与尾延迟更稳。已落地的具体手段：`-ldflags "-s -w"`
   减小镜像拉取时间（HPA 每次扩容都要付）、编译期确定的契约类型。镜像层面要分开看：
   **Gateway 仍是 distroless 静态镜像**，而 **Manager 已从 distroless 改为 debian-slim** ——
   它必须真的能拉容器，就得有 docker/buildx/git，distroless 装不了这些（见 §4#1）。
   Manager 不再带 kubectl：Kubernetes 驱动与网关节点发现都用 client-go（见 §7）。
2. **代码更干净**：用 Go 的显式与静态类型优势重新组织，而不是把 TS 的写法换一种语法
   抄一遍。

### 明确不做的事：不强行兼容原有的 TS 代码写法

**这是决策，不是折扣。** 具体含义：

- **接口与线上行为要兼容**（OpenAPI 契约、状态文档格式、`/health` 探针语义、compose/Helm
  的接线），因为 Console、Gateway、既有部署都要继续工作。
- **内部写法不兼容**：不为了"和 TS 一样"而保留动态字典传参、隐式可选链兜底、运行时
  schema 猜测、把配置散在环境变量里各处读、`any` 到处飞。Go 侧该用 struct、显式错误、
  组合根一次性解析配置。
- 因此**重构掉"照抄 TS 写法"的代码是被鼓励的**，不算回归；但任何此类改动必须：（a）落在
  本文 §7 的"有意差异"里或补一条，（b）有跨接缝测试证明线上行为没变。

> 反面例子（已发生的教训）：测试在接缝处自我引用（测试自己 new handler、自己塞记录），
> 于是"测试全绿"掩盖了"没接线"。干净不等于测试多，**干净 = 依赖显式、接缝有测试**。

## 1. 证据分级（读本文件的前提）

- **亲验** = 已逐行读代码或实跑命令确认。**报告级** = 仅有二手 file:line 证据，采用前需复核。
- 本文件中标为「未验证」的都是**明确没有亲验**的，不得当结论用。
- 历史教训：本项目的测试曾在**接缝处自我引用**，所以「测试全绿」不等于「功能可用」。补测试
  时优先做**跨接缝**测试与**变异验证**（把接线拿掉，确认新测试如期失败）。

## 2. 未接线（实现了但没有调用者）——**已清零（2026-10-01）**

原则不变：不留悬空 API。两处"有实现、无调用者"的收口结果：

| # | 原代码 | 处理 | 验证 |
|---|---|---|---|
| 1 | `store.CountActiveByPod`（`apps/gateway-go/internal/store/`） | **接线**。新增 `Registry.SetSharedPodLoads` 与 `Node.refreshPodLoads`（随快照刷新，与 Node 的 `refreshPodLoads` 同节奏），P2C 比较的载荷由"本进程预留计数"改为 `inFlight + sharedLoad`。此前兄弟 Gateway 派在同一副本上的活完全看不见，多副本网关下分摊是**局部**视图而非过期视图——后者 P2C 能自愈，前者不能 | `TestSelectPodWeighsSharedPodLoads`；**变异验证**：把 `sharedLoad` 项从 `SelectPod` 拿掉后，热点副本被选中 114/300 次，测试如期失败 |
| 2a | `bootstrap.Config.GatewayClusterURL`（`internal/bootstrap/`） | **删除**。该字段只写不读；同一个取值由 `control.GatewayClusterBaseURL` 在 API 层按环境变量实时算出并随 `/api/settings/mode` 返回，那份保留。顺带删掉只服务于该字段的 `gatewayClusterBaseURL`/`callableBaseURL`（同一规则的第二份实现） | `go build`/`go vet`；全仓库已无引用 |
| 2b | `Registry.Subscribe` + `notify()`（`internal/control/gateway_registry.go`） | **接线**。新增 `startCatalogSync`：订阅注册表变化并重建派生目录——目录的观测值本就来自 `Registry.List()`（`control_plane_catalog.go:175`），所以网关接入/重载/离开会让目录变陈旧。异步 + 合并突发，避免在 `Notify` 的调用栈（`Registry.Reload` 内）做 DB 工作与发布 | `TestStartCatalogSyncRebuildsOnRegistryChange` / `CoalescesBursts` / `Stops`；**变异验证**：改成"每次变化各自重建"后，6 次突发触发 6 次重建，测试如期失败 |

顺带修掉两处相关缺陷（都在同一次改动里）：

- **新增多副本路由告警**：路由里出现"副本数 > 1 且任务归属不共享"时，网关会明确告警（每个不同的违规集合只报一次）。这是**静默**走错副本的那条路——创建调用被钉在某个副本上、状态真在那里，但 pod_id 只有写它的那个副本读得到，别处的 `tasks/get` 会退化成"取第一个可达副本"。评估点必须在快照应用时而不能在启动时：副本数是随 Manager 发布的快照才知道的。验证：`TestReplicaRoutingRisk`（决策）与 `TestReplicaRoutingRiskReportsOncePerSet`（去重）。
- **`ControlPlane.Reconcile` 加锁串行化**：它原本只有一个后台调用者；接上注册表订阅后变成两个，而 `Reconcile` 会写 deployment store 与 service catalog 再发布，重叠执行会交错写入。`ServiceCatalog` 与 `DeploymentManager.Reconcile` 都没有自己的锁，所以串行化必须放在这里。

## 3. 未验证（不得当结论用）

| # | 未验证的事 | 怎么验 |
|---|---|---|
| 1 | `internal/manifest/`（自研 mcp.yaml 解析/校验，入口 `Parse`；`catalog/scan.go` 现仅 87 行，只做仓库扫描）与 `packages/mcp-yaml` 的**逐字段等价性** | ~~同一批 fixture manifest 两边各跑一次，比对解析结果与报错集合~~ **已不可执行**：`packages/mcp-yaml` 已随 Node 实现删除，没有对照物了。只能靠 `contracts/jsonschema/mcp-manifest/v1` 当规范、单侧核对 Go 的行为与报错集合 |
| 2 | k8s / docker 驱动的**逐操作**等价性（目前只核了环境变量读取、HPA 与健康超时） | 对每个 driver 方法（`k8s_driver.go`、`docker_driver.go`）做一次 Node↔Go 行为对照，含失败路径（资源不存在、权限不足、超时） |
| 3 | Helm **未真实部署**（`MANAGER_HOST` 的修复是靠读两边监听代码 + `helm template` 确认，不是集群复现） | 真实集群 `helm install` 一次，确认 Manager Pod Ready、Service 有 endpoints |
| 4 | `docker compose up`：**Node 默认栈仍未实跑**（只做了 `config` 校验与 `build`）；go profile 栈已于 2026-10-05 实跑并通过，但那是**本地集群测试记录**（不入库）的**报告级**证据，尚未亲验 | 起一次 Node 默认栈，确认互通与健康；注意两者**不可同时运行同名服务**（共用 state 卷）。go profile 若要转为亲验，重跑一次并留存日志 |
| 5 | Node 侧 `npm test` / vitest 全量**未跑**（**已收口**）：2026-10-01 亲验跑通完整 `npm run check` 链——`contracts:check`（redocly lint + 契约测试 + 生成物核对 + schema fixture）、根 `tsc --noEmit`、manager/gateway/console 三个 workspace 的 `check`、根 vitest（53 文件通过 / 2 跳过；314 用例通过 / 6 跳过，与 `4845c3c` 提交说明一致）、`go:check`（三 module 的 gofmt/build/vet/test/`-race`）全部通过 | 已跑通；回归时重跑同一命令即可 |
| 6 | `MCP_GATEWAY_STRICT_CONTRACT_CROSSCHECK=1` 的 TS↔Go 全量交叉校验（**已收口**） | 2026-10-01 亲验：`MCP_GATEWAY_STRICT_CONTRACT_CROSSCHECK=1 go test -run Strict ./internal/contracttest/` 通过（`TestStrictTypeScriptChecksumCrossCheck`）。默认不设该变量时只报"有差异"，设了才逐条列出——所以这一项必须带变量跑才算验过 |
| 7 | Node-Gateway + Go-Manager（或反向）**混合组合** | 混跑一次，逐项确认快照/任务/learned resource 语义 |
| 8 | **README「尚未完成」段已过期**（亲验，**已收口**）：README 曾称"`mcp.yaml` 源发现与本地进程托管尚未接线、capabilities 报 `false`"，但组合根 `internal/app/app.go` 的 `NewLocalProcessProvider` 与 `internal/control/local_sources.go` 的 `DiscoverSources` **现已接上**。README 已按实际代码改写（local 模式 + 源发现启用时 `localSupervisor`/`sourceDiscovery` 报 `true`；两个符号分别定义在 `internal/runtime/local_process_provider.go:112` 与 `internal/catalog/source_discovery.go:97`，由组合根 `internal/app/app.go`、`internal/control/local_sources.go` 调用） | 已按实际代码复核 capabilities 三种组合（local / git / auto）并**改 README**；这是文档与代码不一致，与 §7 的"有意差异"无关 |

> **2026-10-08 起：上表中依赖 Node 实现的验证项已不可执行。** 本分支删除了
> Node/TypeScript 实现（`apps/manager`、`apps/gateway`、`packages/contracts`、
> `packages/mcp-yaml`、`packages/mcp-user-context`、`packages/keycloak-identity` 与 `tests/`），
> 因此 #1（Go `internal/manifest` ↔ `packages/mcp-yaml` 逐字段等价）、#2（k8s/docker 驱动
> Node↔Go 逐操作对照）、#4（Node 默认栈 compose 实跑）、#5（Node 侧 `npm test`/vitest）、
> #6（`MCP_GATEWAY_STRICT_CONTRACT_CROSSCHECK` 的 TS↔Go 交叉校验）、#7（Node↔Go 混合组合）
> **都失去对照物了**。它们要么已在删除前收口（#5、#6 留有 2026-10-01 的实测记录），要么就此
> 成为**永久未验证项**。保留此表是为了如实记录代价：删除 Node 实现 = 放弃这些交叉验证手段。
> #3（Helm 未真实部署）与 #8（README 已按代码复核）不受影响，其中 #3 因默认部署已切到 Go
> 而变得**更关键**。

## 4. 上线前阻塞项

| # | 项 | 说明 | 怎么收口 |
|---|---|---|---|
| 1 | ~~**Go 镜像不含 docker CLI/buildx 与 kubectl**~~（**已收口 2026-10-01**）。原描述：build/deploy/pipeline 代码虽有测试，在容器里**无法真正执行部署**——当时最硬的阻塞 | 按 (a) 做：`deploy/docker/Dockerfile.manager-go` 的运行阶段由 distroless/static 改为 `debian:12-slim`，装 docker-ce-cli + docker-buildx-plugin（走 Docker CE apt 源以保持两者版本匹配）、git、openssh-client、ca-certificates、tzdata、curl（**kubectl 于同日稍后移除**：驱动与节点发现都改用 client-go，见 §7，镜像因此少 60MB）。uid/gid 保持 65532（与 distroless 相同，compose 已有的卷不必重新授权）；home 必须建出来（`/home/nonroot`，distroless 本来就有）——否则 `docker buildx` 写不了 `$HOME/.docker`，会以 "mkdir ... permission denied" 静默失败。**在 `192.0.2.10` 的本地 k8s 集群上亲验**：同一 pod spec 下旧镜像报 `missing="git, kubectl"`，新镜像报 `[startup] dependency check passed`；容器内 `docker buildx inspect` 正常（Driver: docker）、`kubectl get nodes` 打得到集群；并真的用它构建了一个镜像（含 RUN 步骤）再跑起容器。代价：镜像 80MB → 591MB |
| 2 | ~~**Go 网关不解析 CLI 参数**~~（**已收口 2026-10-01**）。原因：Node 支持 `--port=<v>` / `--port <v>`（`argument("port") ?? GATEWAY_PORT`）等四个参数（`port`/`control`/`lkg`/`audit`），Go 只读环境变量，按 Node 写法传 `--port` 会被**静默忽略**，两个副本都绑 8090 | 已实现：`config.LoadWithArgs(os.Args[1:])` 在环境变量之后、`validate()` 之前套用四个参数（`internal/config/args.go`，`flagValue` 复刻 Node `argument()` 的语义：内联形式优先、末尾裸 `--name` 视为未提供）。两处有意收紧：端口非法直接报错（Node 会得到 NaN）、字符串参数的空值忽略而不覆盖。测试 `TestFlagValueForms`/`TestApplyArgs*`/`TestLoadWithArgs*`；**变异验证**：去掉内联 `--name=value` 形式后 4 个测试如期失败；另用真机跑二进制确认 `--port=19099` 真的绑到 19099 |
| 3 | ~~**默认部署仍是 Node**~~（**已于 2026-10-08 收口**） | 原描述：Helm 默认镜像（`values.yaml:28,33`）、compose 默认服务、`package.json` 的 build/start 都指向 Node；Go 服务在 compose 的 `go` profile 下需显式启用。**现状**：Node 实现已整体删除，compose 默认栈就是 `manager-go` + `gateway-go`（`go` profile 已取消），Helm `values.yaml` 默认镜像已改为 `mcp-platform/manager-go` / `mcp-platform/gateway-go`，`package.json` 不再有 Node 服务的 build/start 脚本 | 切换已随删除一并完成。**但必须注意**：切换前要求的 §3#3/4/7 与 §4#1 里，§3#4/7 已因 Node 实现删除而**永久无法验证**（见 §3 表后的说明），所以这是一次**在部分验证项被放弃的前提下做的切换**——Helm + Go 组合**尚未在真实集群上跑过**，首次上集群必须按 `deploy/helm/mcp-platform/README.md` 逐步验证 |
| 4 | **CI 未在 Gitee 实跑过** | `.workflow/go-check.yml` 的 schema 与字段按官方文档核对、命令均本机验证过，但 runner 插件环境（`build@nodejs` 镜像里的 curl/tar 与 PATH 行为）需要一次真实构建确认 | 推分支后看一次真实流水线；重点确认 `curl`/`tar` 存在、`/usr/local/go/bin` 的 PATH 导出在两个 step 之间是否真的生效（**每个 step 独立 shell，导出不会跨 step 继承**，目前靠每行重复 export 兜住，需实跑确认） |
| 5 | **推远端分支**（已推送） | 本地分支领先 `origin/master` 87 个提交、可 fast-forward；`origin/feat/gateway-go-rewrite` 已存在且与本地 HEAD 一致（经 HTTPS 推送；本机 SSH 到 `git@gitee.com` 的 `Bad owner or permissions on /etc/ssh/ssh_config.d/20-systemd-ssh-proxy.conf` 未修） | 后续推更新继续走 HTTPS，或先修 ssh_config 权限 |
| 6 | ~~**Kubernetes 部署下"由 Manager 构建镜像"尚未接线**~~（**已收口 2026-10-01**）。原描述：管理器在 k8s 里没有 docker socket、也没有 `BUILDKIT_ADDRESS`，buildx builder 根本不存在，`/api/settings/infra-status` 报 `buildkit: {status: "error", error: "ERROR: no builder \"mcp-builder\" found"}`，于是 k8s 里**不能构建镜像**（拉起已存在的镜像不受影响） | 按 k8s 形态（部署一个 buildkit 容器）做，分两处修：<br>**(1) Go 侧缺的是"创建远程 builder"这一步**：Node 的 `ensureBuilder` 会 `buildx create --driver remote --name <builder> <addr>` 并 `--bootstrap`，而 Go 移植时只做了 `inspect`，所以即使配了地址也永远没有 builder。现已补齐，并连同"地址变了要重建"（builder 定义持久化在 DOCKER_CONFIG 里，指向旧地址会永远 inactive）与"already exists 容错"一起移植；`Status`/`probe` 也走同一条路，与 Node 的 `probe → ensureBuilder` 一致。测试 `TestEnsureBuilder*`/`TestStatus*` 用可注入 runner 覆盖建/复用/重建/竞争/无地址/不可达六种路径。<br>**(2) 部署侧**：集群里要有 buildkitd，并把它的地址通过 `BUILDKIT_ADDRESS` 交给 Manager（Chart 本来就部署 buildkitd 并注入这个变量）。验证时用一个同形态的实例做了一遍，**该验证用清单不入库**。<br>**额外发现（必须记下）**：buildkitd 还必须配镜像加速，否则连基础镜像都拉不下来——直连 `registry-1.docker.io` 在本环境是 `i/o timeout`。清单里挂的 `buildkitd.toml` 与 chart 在本环境用的配置一致（`docker.m.daocloud.io` / `docker.1ms.run`）。<br>**亲验**：`infra-status` 变为 `buildkit: {builder:"mcp-builder", status:"ok", detail:"driver: remote · status: running"}`；并在 Manager 容器内用该 builder 真构建了一次（含 RUN 步骤，`-o type=local`），产物内容正确 |
| 7 | ~~**k8s 下缺少镜像仓库两端的接线（推送凭据 / 拉取 secret）**~~（**已收口 2026-10-01**） | 目标仓库 `registry.example.com/mcp` **需要认证**（匿名 manifest 请求 401）。**推送**要靠 `DOCKER_CONFIG` 里的 config.json，且该目录必须**可写**——buildx 会在其中创建 `buildx/` 状态目录，只读挂载会让 `inspect`/`create` 直接失败。**拉取**要靠 Pod 上的 imagePullSecret（`MCP_KUBE_IMAGE_PULL_SECRET`）。<br>值得记下的是拉取侧为何长期没暴露：节点 containerd 并没有该仓库凭据，但已有 MCP 的镜像**早已在节点上**、且 `imagePullPolicy: IfNotPresent`，所以从不真正拉取；**凡新构建出来的镜像都会 `ErrImagePull`**——即"能构建、能推送、却永远拉不起来"。只有把镜像放进真正需要拉取的场景才会现形 | 部署时需要三件事：`IMAGE_NAMESPACE` 指向该仓库；`DOCKER_CONFIG` 指向一个**可写**目录并把 config.json 放进去（chart 用 `manager.dockerConfigSecret` + registry-config init container 完成这步）；以及一个 `kubernetes.io/dockerconfigjson` 类型的 Secret 供 `MCP_KUBE_IMAGE_PULL_SECRET` 引用。验证时按此配置跑通，**验证用的清单改动不入库**。<br>**对照实验把因果钉死**：同一镜像带 pull secret 的 Pod 成功拉取并运行（输出 `built and pushed by the platform manager`），不带的则 `ErrImagePull` |
| 8 | ~~**托管型 MCP 的整条链路从未跑过**~~（**已收口 2026-10-01**）。原描述：集群里的 MCP 全是注册型（人工 `kubectl apply`），于是"平台构建部署 MCP 是否可用""**平台自建的 HPA** 是否可用"都没有依据 —— 组件级的验证（凭据、buildkit、推送、拉取）不能替代这条链路本身 | 用一个 mock 代码仓库验证（manifest 开自动扩缩，这样 HPA 由 **Manager 自己**创建；**该 mock 素材按约定不入库**），注册后走平台接口：`PUT /api/repositories/mock-repo` → `POST /repositories/mock-repo/sync` → `POST /api/builds` → `POST /api/deployments`。<br>**亲验（逐环节都有证据）**：<br>① 克隆扫描：`checkout` commit `1d42353b…`，识别出 `mockmcp`、`dockerfilePresent: true`；<br>② 构建：构建日志显示平台自己执行了 `docker buildx build --builder mcp-builder --push --tag …/mcp/mockmcp:20261007-062331 --tag …:v1`，`phase=done`，推送成功；<br>③ 部署：`state=healthy`，**Manager 创建了 Deployment/Service/HPA**（`mcp-mockmcp`，HPA = external `mcp_active_tasks{server_id=mockmcp}`、target `AverageValue: 1`、1–3 副本，与 manifest 一致），平台部署的 Pod **自动带上 `registry-pull`**（验证了 `MCP_KUBE_IMAGE_PULL_SECRET` 的接线）；<br>④ **HPA 实测 1 → 3 → 1**：写 3 条 working 任务后 `1/1 (avg)`、REPLICAS=3（= `ceil(3/1)`），删除后回到 1；<br>⑤ **托管 vs 注册的结构差别有了硬证据**：同一 `server_id` 的 `mcp_server_ready_replicas` 在托管型下等于副本数（扩到 3 时 `=3`），而注册型恒为 1；经网关 18 次 `whoami` 落到全部 3 个副本（8/3/7）。<br>**取舍**：验证时用 `file://`（仓库放在 Manager 状态卷里）而非真实 git 服务，差别只在 transport —— clone/checkout/扫描走同一份代码 |
| 9 | **MCP 一致性检查（Conformance）在 `manager-go` 镜像里跑不了**（2026-10-08 发现，删除 Node 实现时暴露） | `apps/manager-go/internal/control/conformance.go` 用 `exec` 拉起官方 **Node** CLI：`node node_modules/@modelcontextprotocol/conformance/dist/index server --url … --suite active --output-dir …`（`nodeExecutable()` = `exec.LookPath("node")` 回落 `"node"`，超时 `MCP_CONFORMANCE_TIMEOUT_MS` 默认 120s，CLI 路径**相对进程 CWD**）。而 `deploy/docker/Dockerfile.manager-go` 的 runtime 阶段**既没有 node 也没有这个 npm 包**（只装 git / ca-certificates / openssh-client / tzdata / curl / docker-ce-cli / buildx），运行阶段也没有 `WORKDIR`（CWD 是 `/`），所以这条路在 Go 镜像里必然 ENOENT。原先的 Node Platform 镜像是 `WORKDIR /app` + 根 `npm ci`，node 与该包都在——**删除 Node 镜像后，就没有任何镜像能跑这个检查了** | 二选一：**(a)** 在 `Dockerfile.manager-go` 里装 Node，并把 `@modelcontextprotocol/conformance` 放到 CWD 能解析的位置（镜像显著变大，且给 Go 服务重新引入 Node 运行时）；**(b)** 把一致性检查改成「由 Console/运维侧单独运行」，Go 侧只负责触发与收集结果。**注意**：`@modelcontextprotocol/conformance` 目前仍留在根 `package.json` 的 dependencies 里，正是为记录这个运行时需求；在 (a) 落地前，该功能在 Go 部署下不可用 |

**2026-10-09 更新 §4#9**：Manager 的 `/conformance` 兼容路径已替换为 Go 原生只读平台检查，
通过现有 Go MCP 客户端探测协议、列举能力，并读取 MCP App UI 资源。报告明确标注其不是官方
Conformance 套件；官方套件仍由各 MCP 项目的 CI 运行。上表第 9 行保留发现时的历史记录。

**2026-10-10 更新 §4#9**：项目维护的 Go Conformance 移植包按官方冻结要求集和固定提交
实现了必需服务端场景：2025-11-25 为 30/30，2026-07-28 为 37/37。完整运行须使用专用
fixture 服务；Manager 仅对生产服务运行三个只读列举场景。客户端角色固定必需场景为 18/18、32/32，
2026 未计分目录的 13 个服务端和 7 个客户端场景也已有 Go 实现。OAuth 元数据、客户端凭据、WIF、
DPoP、DPoP nonce 和企业托管授权夹具已用官方 TypeScript 参考客户端做选定场景对照；全目录
结果尚未与官方运行器逐项比对，因此不把 Go 检查报告标作完整官方认证。

同一固定提交的场景注册表还包含冻结要求集以外的两个旧版服务端会话/SSE 场景、Skills 扩展 3 个服务端、4 个客户端场景、
两个 2025-03-26 OAuth 兼容客户端场景，以及授权服务器角色 3 个场景，现已提供 Go 实现和独立授权服务器 CLI。两个兼容场景已用官方 TypeScript 参考客户端实跑通过。Skills 的 YAML frontmatter、
分页与空目录判定已按官方场景修正；授权码、PKCE、DPoP nonce 与令牌绑定使用 Go 本地夹具验证。
这部分是项目维护的移植实现，尚未对官方运行器的每条失败路径完成差分测试。

**本轮在本地 k8s 集群上已亲验的功能链路**（示例命名空间 `mcp`，与部署文档一致；验证用的 mock MCP 与 mock 代码仓库
都是**一次性的验证素材，按约定不入库**，保留在本地 `tests/go-k8s/`，该目录已在 `.gitignore` 中）：

- **注册型**：`PUT /api/servers/{id}` 注册 → Manager 发布路由 → 经 gateway-go 的 NodePort
  调用成功。`serverInfo` 为 `mcp-platform-gateway`，工具列表含 mock 自己的
  `echo`/`sum`/`whoami` **以及平台注入的 `platform_get_current_user`**，返回值均正确。
  另外 `mock-beta`（2 副本）连打 12 次 `whoami` 得到 4/8 分布——注册型服务器只发布一个
  Service 地址，副本分布由 kube-proxy 决定，网关的按副本选路不参与。
- **托管型**：见 §4#8（平台自行完成 克隆 → 构建 → 推送 → 创建 Deployment/Service/HPA，
  并实测 HPA 1 → 3 → 1）。

## 5. 照抄残留审计（已清理；结论保留）

§0 定了"重构掉照抄 TS 的代码是被鼓励的"，但一直只是原则。2026-09-30 对三个 module 的
业务代码（`packages/go-contracts` 3776 行、`apps/gateway-go` 8171 行、`apps/manager-go`
27187 行，均不含测试）做了一次逐文件排查，把原则落成下面这份清单。

**分级结论（这是"该改/不该改"的判据）**：照抄分两种，只有一种要清。

- **照抄行为契约 = 必须保留**。跨语言字节等价的东西抄得越像越安全，改名才是引入 bug。
- **照抄代码结构 = 应该清理**。TS 因为类型系统做不到而绕的路，Go 能直说就别绕。

### 5.1 三处已清（2026-09-30 完成，附复核结果）

三处都改完并通过 `npm run go:check`（三 module 的 gofmt/build/vet/test/`-race`）。下表
「实际做法」与最初的计划有出入的地方都标了出来 —— **两处计划本身就是错的**，见 5.1.1。

| # | 状态 | 实际做法 | 验证方式 |
|---|---|---|---|
| 1 | ✅ 已完成 | `gauge`/`counter` 合并为 `renderSeries(name, kind, help string, samples []sample)`，kind 用常量 `kindGauge`/`kindCounter` | 改前先 dump 一份 `Render` 的完整输出做黄金快照，改后 `diff` **逐字节一致** |
| 2 | ✅ 已完成 | 没有按原计划改成 `ServeMux` 方法模式，而是**按职责拆分**：四个独立端点（health/live、health/ready、internal/control-status、metrics）注册为 mux 路径，MCP 那部分保留为单个 `serveMCP` 处理器（理由见 5.1.1） | 12 条路径/方法边界做改前改后对照，**逐字节一致**；新增 `TestRoutingTable` 固化 |
| 3 | ✅ 已完成 | 没有把方法交给 `ServeMux` 模式（会丢 405 的 JSON body 与精确 `Allow`，见 5.1.1），改为**集中守卫** `api.methods(w, r, ...)`：44 处重复的 method 判断收敛为一行，`Allow` 由 `strings.Join` 生成 | 既有 `TestControlAPIRoutingTable` 已经对每条路由断言 405 + 精确 `Allow` + JSON body，直接复用 |

#### 5.1.1 原计划里两个被证伪的点（记下来免得再犯）

1. **"改用 `ServeMux` 方法模式就能得到 405"是错的。** 实测：`mux.HandleFunc("POST /api/me")`
   在收到 `GET /api/me` 时，若同时注册了 `/api/` 兜底，ServeMux 返回 **404 且不带 `Allow`**
   —— 正好是 TS 的旧行为，会把本项目登记的"405 有意差异"（§7）改回去；若不注册兜底，
   ServeMux 确实返回 405，但 body 是 stdlib 的纯文本 `"Method Not Allowed\n"`，且 `Allow`
   由 stdlib 自动推导（恒含 `HEAD`），而本 API 要求 JSON body 与**精确**的 `Allow`。
   结论：405 那部分**必须自己实现**，能用模式表达的只有路径。
2. **"MCP 路径也能拆成 `ServeMux` 模式"是错的。** `serve()` 不是一组独立路由，而是一条**流水线**：
   认证 → 限流 → 审计 → 任务处理 → 转发，且 `/_download` 要在 MCP 体读取之前短路、host 路由
   参与 serverID 解析。拆成模式要么丢共享步骤，要么把它们复制到每个分支。**该改的是"职责边界"，
   不是"匹配语法"**：独立端点声明为路径，流水线保持为单一处理器。

#### 5.1.2 顺带修掉的一个接缝缺陷

`node_test.go` 的 `doServe` 原来直接调 `n.serve(...)`，**绕过了 mux**：路由表本身没有任何测试
覆盖（这正是 §0 说的"接缝处自我引用"）。本轮把 mux 提取为 `n.handler()`，`doServe` 改为
`n.handler().ServeHTTP(...)`，于是所有既有用例开始走真实路由表，并新增：

- `TestRoutingTable`：12 条路径/方法边界，含"不该匹配"的反例（`/health/`、`/healthz`、
  `/metrics/extra` 均为 404）。**变异验证做过**：把 `/metrics` 注册成 `/metrics/` → 测试报
  `307` 而非 200；删掉 `/health/ready` 注册 → 测试报 404。
- `TestRoutingTableMetricsDisabled`：metrics 关闭时仍是 404（不泄露路径存在）。
- `TestRenderHELPAndTYPELinesAreWellFormed` / `TestRenderEveryFamilyHasBothHeaderLines`：
  见下。

#### 5.1.3 一次真实翻车（说明"测试全绿"有多不可靠）

合并 #1 时我的脚本把 `name`/`help`/`kind` 参数写错了位置，产出
`# HELP mcp_active_tasks gauge`（把类型词当 help 文本）。**当时 metrics 的全部 5 个既有用例照样
通过** —— 因为它们都用 `strings.Contains` 断言，不检查行的形状。是改前准备的黄金快照 `diff`
抓到了它。随后补的两个断言 HELP/TYPE 行形状的测试，**已用变异验证**：重放同一个错误，两个新
测试都如期失败。教训与 §0 一致：断言要能失败，`Contains` 断言不出"参数错位"。

### 5.2 已排查但判定为"必须保留"（不要动）

排查中这几个最像照抄，逐一看过认为**抄得对**，登记在此以免下一轮重复讨论：

| 位置 | 形态 | 为什么保留 |
|---|---|---|
| `packages/go-contracts/schema.go`（500 行） | 注释直言 "mirrors … statement for statement" | 有对照测试兜底（`schema_contract_test.go` 比对**已冻结的** DDL fixture；该 fixture 由已删除的 `scripts/export-schema-ddl.ts` 从 Node 实现导出）。跨语言 DDL 必须字节等价，"抄"是唯一正确解 |
| `metrics.go` 的指标名与标签 | 注释写明 "line-by-line port … rather than an idiomatic re-design" | 指标名是与 HPA/看板/告警的**运行时契约**：`mcp_active_tasks` 被 Helm 的外部扩缩容器读取。改名 = 弄坏自动扩缩容 |
| `internal/gateway/` 与 `internal/control/runtime_control_server.go` 的 `map[string]any` / `any` | 大量 `map[string]any`（`internal/gateway/` 包共 54 处，单文件最多 `tools.go` 14 处；`runtime_control_server.go` 8 处） | JSON-RPC 与 MCP 协议**本身就是动态 JSON**，`any` 是诚实建模。TS 侧对应的 `Record<string, unknown>` 同理。此处追求静态类型会变成自欺 |
| `gateway-go` 各 `Xxx` 方法与 `node.go`、`registry.go` 的 TS 命名 | 方法名与 TS 高度一致（`Reload`/`Remove`/`Get`/`List`/`RawRequest`…） | 命名一致**降低跨语言对照成本**，且 Registry 的 Go 版本有 24 个方法（17 个导出）vs TS 的 8 个（`SelectPod` 的 P2C、`InFlightForServer`、`ReleasePod`、`AutoscalingTarget` 均为 Go 新增），是扩充而非照搬 |

### 5.3 规模对比（照抄是局部问题，不是全局）

Gateway 业务代码 TS 4,686 行 → Go 8,171 行（**+74%**）。这 74% **不构成"照抄导致膨胀"的
证据**：增量主要来自 Go 侧的真实新设计（见 5.2 最后一行）。真正值得留意的是最大的两个
文件 —— `registry.go`(308)、`tools.go`(237) —— 但按功能看各自内聚（4845c3c 已把原先
1005 行的 `handler.go` 拆到 210 行），**不建议为拆而拆**。

> 口径说明：§5.1 的三处**已完成**，各自附了验证方式与复核结果；§5.2/§5.3 是对照抄残留的
> 分类结论（亲验：逐文件读代码 + 结构与命名比对），不是待办清单。若后续改动导致行为变化，
> 按 §7 补记。

## 6. 干净的收尾动作（与性能无关，但与"代码更干净"直接相关）

这些不是功能缺口，是重写的**目标本身**要求清掉的东西，容易在收口时被忘掉：

- `apps/gateway-go/dist/`、`apps/manager-go/dist/`：构建产物目录，确认已被 `.gitignore`
  覆盖，不要随分支推上去。
- `tmp-verify/`（16M，含一份**旧版 manager-go 拷贝**）、`tmp-review/`（3M）：已在
  `.gitignore`（`tmp-review/`:23、`tmp-verify/`:39），但本地仍在；收口前删除，避免误以旧拷贝为基准做对照。
- 两个 `Makefile`（`apps/manager-go`、`apps/gateway-go`；`packages/go-contracts` **没有**
  Makefile）的目标与 README 命令对齐一次：`build` / `build-debug` 两边都有，`console` 只在
  manager-go。确认文档里写的命令都真能跑。

## 7. 已决策的有意差异（不是待办；改前需同步代码注释与 README）

| 项 | Node | Go | 结论位置 |
|---|---|---|---|
| 方法不允许 | 404 `Not found` | 405 + `Allow` | `apiMethodNotAllowed` 注释、README「与 Node 版的两处有意差异」 |
| 静态资源缺失 | 未配 `CONSOLE_DIST_DIR` 时 404 | 内嵌占位 shell（200） | `webAppFS` 注释、README 同上 |
| CLI 参数容错 | `--port=abc` → `Number()` 得 NaN 后交给端口选择器；`--control=` → 空串生效 | 非法端口**直接报错退出**；字符串参数的空值忽略、回落到环境变量 | `internal/config/args.go` 注释、README「Go 网关接受…四个命令行参数」 |
| kubectl | Node Manager 用 `spawn("kubectl", …)` 做网关节点发现，平台镜像因此内置 kubectl，并在启动自检里把它列为必需 | **不用 kubectl**：驱动与节点发现都走 client-go 的 `InClusterConfig`/clientcmd。镜像去掉 kubectl（省 60MB），自检不再探测它；启动自检的 `docker`/`git` 判定不变 | `control/gateway_node_discovery.go` 注释、`internal/bootstrap/startup_validation.go` 注释、`deploy/docker/Dockerfile.manager-go` 运行阶段注释 |
| docker CLI / buildx | Node Manager `spawn("docker", ["buildx", "build", "--builder", <IMAGE_BUILDER>, …])`：镜像内置 docker CLI + buildx，首次构建前要 `buildx create --driver remote --name <builder> <addr>` 并 `--bootstrap`，builder 定义落在 `DOCKER_CONFIG` 里；推送凭据靠 `docker login` 写同一个目录 | **镜像里没有 docker CLI，也没有 buildx**：`runtime/build_executor.go` 用 `buildkit/client` 直接对 `BUILDKIT_ADDRESS` 说网关协议（`Info`/`Wait` 往返代替 `buildx inspect`），**不存在 builder 对象**，`IMAGE_BUILDER` 只是 Settings 页展示的标签，`scripts/run-build-infra.mjs` 也不再建/删 builder。推送凭据仍读 `DOCKER_CONFIG/config.json`，但只能由外部提供（预写状态卷，或像 Helm 的 `manager.dockerConfigSecret` 那样只读挂载）——`docker compose exec manager docker login` 这条老路随镜像一起没了 | `runtime/build_executor.go`、`runtime/build_executor_builder.go` 注释、`deploy/docker/compose.yaml` 头部、`deploy/docker/.env.example` §三 |
| 构建上下文里的 `.git` | `git clone --no-hardlinks --no-checkout` + `git checkout --detach` 克隆出完整工作树，构建上下文**含 `.git`**（Dockerfile 里 `git rev-parse`、`COPY .git` 之类可用） | `gitrepo.ExportTree` 按 commit 从对象库直接写普通文件，**不产生 `.git`**：构建上下文就是源码树，不把 VCS 元数据与 checkout 自己的状态带进镜像 | `internal/catalog/gitrepo/materialize.go` 的 `ExportTree` 注释 |
| checksum 的键序（非 ASCII 键） | `localeCompare` 读**运行时默认 locale**（LANG/LC_ALL）：`LANG=en_US.UTF-8`、`C.UTF-8`、`de_DE.UTF-8` 下与根排序一致；`LANG=zh_CN.UTF-8` 下 `["中","日"]` 排成 日→中 | 固定 ICU 根排序（`language.Und`），`中` 在 `日` 前，与进程 locale 无关 | `packages/go-contracts/checksum.go` 的 `stableKeyCollator` 注释、`TestCanonicalJSONKeyOrderIsLocaleIndependent` |
| checksum 的孤立代理项 | `JSON.stringify` 保留并转义（`"\ud800"`），可算出 checksum | Go 解码器把不成对代理项替换成 U+FFFD，**算不出同一个 checksum**（收到的字节路径也一样，它同样先解码）；该快照被拒 → 网关停在旧 revision，不路由错 | `packages/go-contracts/checksum.go` 的 `stableJSON` 注释 |
| .env 里没闭合的引号 | `loadEnvFile` 不报错：一直读到配对的引号或文件末尾，把整段文本（可能含后续若干行）当成值 | 报 `unterminated quoted environment value` 并拒绝启动 | `packages/go-contracts/envfile/envfile.go` 的 `unquoteEnvironmentValue` 注释 |

理由：405 是 HTTP 对该情形的定义，客户端/代理可据此发现支持的方法；目标形态是把 Console
内嵌进 Manager 二进制（Manager + Gateway + Runtime Agent 合并为 Go 二进制），此时二进制
总归有东西可服务，`GET /` 返回 200 才是对该构建的诚实描述。

> **这一节是"不强行兼容 TS 写法"的例外清单。** 想再加差异（例如改掉某个 TS 遗留的行为，
> 或像 §2#2a 那样删掉一条已被替代的实现路径）时，就在这里补一行并同步 README，而不是悄悄改。

## 8. 参考

- 验证命令：`npm run go:check`（六个 module 的 gofmt/build/vet/test/`-race`）、
  `npm run go:check:fast`（跳过 `-race`）、`npm run contracts:check`。
- 分支与提交：`feat/gateway-go-rewrite`，本文覆盖范围 `34ae6eb..4845c3c`（34 个提交）。
- Go 版本与工具链：`apps/manager-go/go.mod` 声明 `go 1.26.8`（buildkit v0.34 的下限），
  另两个 module 声明 `go 1.26`；GOTOOLCHAIN 与缓存由 `scripts/go-toolchain.mjs` 统一决定，
  `scripts/check-go.mjs` 与 `scripts/run-dev-all.mjs` 都按 `GO_BIN` → `.go-sdk/`（取版本号最大的
  一个）→ PATH 查找。**链上任何一条路径都强制 `GOTOOLCHAIN=local`**：版本不够时要报错，
  而不是静默下载另一个工具链。CI（`.workflow/go-check.yml`）的 `GO_VERSION` 必须 ≥ 上面那个
  下限，否则流水线会在 manager module 上失败。
- 配套文档（现纳入版本管理）：本文件、`docs/mcp-tasks-push-design.md`。
