# MCP Platform 文档导航

本文档目录按“先理解项目，再接入 MCP，最后部署运维”的顺序组织。

## 快速了解

- [Console、Manager、Gateway 功能与定位](platform-components.md)：三个核心组件的职责、调用关系和边界。
- [系统架构](architecture.md)：Console、Manager、Gateway、执行面和状态存储之间的运行时关系。
- [Go 代码结构与重构边界](go-code-structure.md)：当前入口、组装、请求处理与协调逻辑的组织方式及后续重构范围。

## MCP 开发与接入

- [MCP 接入指南](mcp-integration-guide.md)：从选择接入方式到部署验证的完整流程。
- [MCP Git 仓库目录规范](mcp-directory-spec.md)：`Dockerfile`、`mcp.yaml`、monorepo 和多端点约定。
- [MCP 下游用户身份接入指南](mcp-user-identity-guide.md)：下游如何读取平台注入的用户上下文。
- [MCP Tasks V2 编写者指南](mcp-tasks-v2-guide.md)：异步任务接口及实现要求。
- [四个 Go 包的官方 SDK 对照审查](mcp-sdk-review.md)：上游版本、已修复差异、验证证据和未完成移植清单。
- [MCP 横向扩展](mcp-horizontal-scaling.md)：副本、任务亲和、优雅排空和 HPA。

## 部署与运维

- [Kubernetes + PostgreSQL 部署指南](k8s-postgres-deployment.md)：生产部署、必填配置和故障定位。
- [状态与密钥边界](database-and-secrets-design.md)：JSON/PostgreSQL 状态、Secret 和备份范围。
- [Helm Chart 说明](../deploy/helm/mcp-platform/README.md)：Chart 参数与部署拓扑。

## 前端与契约

- [Console UI 设计规范](design.md)：组件、布局和交互约定。
- [跨服务契约说明](../contracts/README.md)：OpenAPI 与 JSON Schema 的职责和校验方式。
