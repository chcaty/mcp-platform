# MCP Platform 文档导航

本文档按当前实现组织。历史方案单独归档，不作为现行需求或操作步骤。

## 快速了解

- [需求基线](requirements.md)：已确认的部署、接入和 Tasks 推送范围，以及可测量的服务目标。
- [需求文档审查记录](requirements-review.md)：文档缺口、整理过程与尚待补充的组织信息。
- [Console、Manager、Gateway 功能与定位](platform-components.md)：三个核心组件的职责、调用关系和边界。
- [系统架构](architecture.md)：Console、Manager、Gateway、执行面和状态存储之间的运行时关系。
- [Go 代码结构与重构边界](go-code-structure.md)：当前入口、组装、请求处理与协调逻辑的组织方式及后续重构范围。

## MCP 开发与接入

- [MCP 接入指南](mcp-integration-guide.md)：从选择接入方式到部署验证的完整流程。
- [MCP Git 仓库目录规范](mcp-directory-spec.md)：`Dockerfile`、`mcp.yaml`、monorepo 和多端点约定。
- [Git 仓库声明式配置与同步](git-repositories.md)：配置文件、Compose/Helm 挂载方式和部分克隆行为。
- [MCP 下游用户身份接入指南](mcp-user-identity-guide.md)：下游如何读取平台注入的用户上下文。
- [MCP Tasks V2 编写者指南](mcp-tasks-v2-guide.md)：异步任务接口及实现要求。
- [四个 Go 包的官方 SDK 对照审查](mcp-sdk-review.md)：上游版本、已修复差异、验证证据和未完成移植清单。
- [MCP 横向扩展](mcp-horizontal-scaling.md)：副本、任务亲和、优雅排空和 HPA。

## 部署与运维

- [Docker Compose 部署](../README.md#docker-compose)：生产镜像、环境变量和启动方式。
- [Kubernetes + PostgreSQL 部署指南](k8s-postgres-deployment.md)：生产部署、必填配置和故障定位。
- [状态与密钥边界](database-and-secrets-design.md)：JSON/PostgreSQL 状态、Secret 和备份范围。
- [Helm Chart 说明](../deploy/helm/mcp-platform/README.md)：Chart 参数与部署拓扑。
- [发布验收记录模板](release-verification.md)：按实际部署记录镜像、认证、路由、Tasks、恢复与目标测量证据。

## 前端与契约

- [Console UI 设计规范](design.md)：组件、布局和交互约定。
- [跨服务契约说明](../contracts/README.md)：OpenAPI 与 JSON Schema 的职责和校验方式。

## 历史记录

- [Go 重写阶段记录](archive/go-rewrite-roadmap.md)：截至旧提交的迁移待办及差异决策；不代表当前进度。
- [Tasks 状态推送旧方案](archive/mcp-tasks-push-design.md)：基于已删除的 Node Gateway 编写，不适用于当前实现；现行协议与用法见 [Tasks V2 指南](mcp-tasks-v2-guide.md)。
- [Go 性能测量记录](go-performance.md)：历史基准及原始样本。
