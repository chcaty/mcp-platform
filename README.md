# MCP Platform

统一接入、托管和调试 MCP 服务的平台。Console 提供管理界面，Go Manager 保存期望状态并协调构建、部署与恢复，Go Gateway 提供 MCP 数据入口。

| 接入方式 | 用途 | 运行方 |
|---|---|---|
| Git 仓库 | 固定提交构建、镜像部署、版本升级和回滚 | Manager + Docker 或 Kubernetes |
| 外部 HTTP | 接入已有 Streamable HTTP 服务 | 外部系统 |
| 本地源码 | 本机开发、进程托管与热重载 | Manager 本地 Supervisor |

平台提供聚合入口 `/mcp`、单服务入口 `/mcp/:serverId`，以及工具发布集入口 `/mcp/publish/:publicationId`。管理账号 Session 和 MCP 调用身份分别管理；具体授权和协议边界见[架构](docs/architecture.md#状态与身份)与[接入指南](docs/mcp-integration-guide.md)。

## 本地开发

完整开发环境中的 **Go、Node 和 npm 都在 WSL 中运行**。Windows 与 WSL 不应共用同一份 `node_modules`。

- Go 版本以各 `go.mod` 为准，当前最低 `1.26.8`。
- Node 版本以根 `package.json` 的 `engines` 为准，当前支持 `^22.22.2 || ^24.15.0 || >=26.0.0`。
- Git；仅构建或部署镜像时需要 Docker / Kubernetes 和 BuildKit。
- 单独编译、测试 Go 服务不需要 Node；Console 与根目录脚本需要 Node。

从仓库根目录启动：

```bash
cp .env.example .env
bash scripts/run-dev.sh
```

Windows PowerShell 可使用同一个 WSL 开发入口：

```powershell
.\scripts\run-dev.ps1
```

启动器会准备缺失或不匹配当前系统的 Console 依赖，并依次启动 Manager、Gateway、Vite。WSL 包装脚本会准备固定版本的 Air，Go 源码变化后重编译并重启服务；Console 使用 Vite HMR。直接执行 `npm run dev:all` 时，只有配置了 `AIR_BIN` 才启用 Air，否则使用 `go run`。

默认端口为 Console `5173`、Manager `8080`、Gateway `8090`。端口已占用时启动器选择空闲端口并打印最终地址；Console 代理管理 API，内部凭据由启动器传给 Vite。用 Ctrl+C 退出会清理启动器拥有的进程组。

本地没有 Keycloak 时，可在 `.env` 中同时清空下面三项并显式启用开发身份：

```dotenv
AUTH_MODE=keycloak
DEV_AUTH=true
KEYCLOAK_ISSUER=
KEYCLOAK_AUDIENCE=
KEYCLOAK_JWKS_URI=
```

该配置让匿名 MCP 请求使用内置 `developer` / `mcp-admin` 身份，只适用于本机开发。管理账号、下游调用 Token 和 Console 模拟身份不是同一凭据，见[用户身份](docs/mcp-integration-guide.md#用户身份)。

### 托管模式

`PLATFORM_HOSTING_MODE=local` 启用本地源码托管；`git` 启用仓库、构建和镜像部署。后端也校验模式，不支持的操作返回 `409 PLATFORM_CAPABILITY_UNAVAILABLE`。外部 HTTP 服务可独立接入。

- 本地源码放置和清单格式见[清单与目录](docs/mcp-integration-guide.md#清单与目录)。每个 MCP 独立发现、启动和检查，准备好的服务逐个可用。
- 本地运行环境覆盖在服务详情的“连接与运行”中配置，不改写源码；`PORT` / `MCP_PORT` 由平台保留。
- Git 模式需要可用的运行时、BuildKit 和 `IMAGE_NAMESPACE`。仓库变更检测只更新目录，管理员确认后才构建、部署；发布任务固定已选择的提交和清单。

同一份状态只允许一个 Manager。遇到 `manager state is already in use` 时先停止原进程；不要删除 `.manager.lock` 规避锁。旧 `apps/manager-go/data` 的兼容导入仅在 JSON 后端、默认目录和目标文档不存在时执行，并保留原文件。

## 构建与检查

```bash
npm ci
npm run check
```

根检查覆盖脚本回归、OpenAPI 与生成客户端一致性、Console 构建和测试，以及七个 Go 模块的格式、构建、vet、测试和竞态检查。`npm run go:check:fast` 可跳过竞态检查，用于定向调试；不能替代发布验证。

单独运行 Go 检查可以直接进入模块：

```bash
cd apps/manager-go
go test -race ./...
go vet ./...
```

源码分组、测试归属和共享模块依赖见[代码结构](docs/architecture.md#代码结构)。示例见 [examples/](examples/)，接口定义见 [contracts/README.md](contracts/README.md)。

真实本地托管及 Git/BuildKit/Docker 链路可运行[隔离验收脚本](docs/operations.md#隔离链路验收)，报告另存于 `tmp-verify/acceptance`；单元测试通过不能代替部署验收。

生产镜像使用仓库根目录作为构建上下文，Manager 镜像的独立构建阶段会编译并嵌入 Console，运行镜像不需要 Node：

```bash
docker build -f deploy/docker/Dockerfile.manager-go -t mcp-platform/manager-go:local .
docker build -f deploy/docker/Dockerfile.gateway-go -t mcp-platform/gateway-go:local .
```

直接发布带 Console 的 Go 二进制时，先执行 `make -C apps/manager-go console`，再在对应 Go 模块执行 `make build`。也可使用 `CONSOLE_DIST_DIR` 指定外部静态产物目录。

## 部署

- [Docker Compose](docs/operations.md#docker-compose)：准备 `deploy/docker/.env`、镜像仓库、Docker socket 权限、持久卷与认证后启动。
- [Kubernetes + PostgreSQL](docs/operations.md#kubernetes)：Secret、数据库、Helm 安装及升级。
- [Chart 参数索引](deploy/helm/mcp-platform/README.md)：参数分组与模板约束。
- [运维指南](docs/operations.md)：配置与密钥、仓库配置、多副本与任务、自动伸缩、备份恢复和故障定位。

## 文档

[文档导航](docs/README.md)只保留五份当前正文：需求、架构、运维、MCP 接入和界面约定。文档描述须与代码和验证证据核对；历史审查记录不代表当前实现，也不能替代[需求验收](docs/requirements.md)。真实 Compose / Kubernetes 环境中的安装、升级、恢复与多副本验收仍需按需求基线留存证据。
