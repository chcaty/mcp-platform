# MCP Platform 文档导航

按使用场景选择入口。现行需求、实现和操作步骤在以下文档中；旧方案只作历史参考。

## 需求与架构

- [需求与发布验收](requirements.md)：功能范围、初始服务目标、待补充场景和发布记录模板。
- [系统架构](architecture.md)：Console、Manager、Gateway 的职责、数据流、状态与密钥边界。
- [项目代码结构](code-structure.md)：目录层级、源码与测试归属、脚本分类和技术方案选型。

## MCP 接入

- [接入指南](mcp-integration-guide.md)：选择接入方式并完成部署验证。
- [目录与仓库规范](mcp-directory-spec.md)：mcp.yaml、Dockerfile、声明式仓库配置与同步。
- [下游用户身份](mcp-user-identity-guide.md)：读取平台注入的用户上下文。
- [用户身份代码示例](../examples/platform-user/README.md)：Python 与 TypeScript 可复制的服务端 helper。
- [Tasks V2 编写者指南](mcp-tasks-v2-guide.md)：异步任务接口及实现要求。
- [横向扩展](mcp-horizontal-scaling.md)：副本、任务亲和、排空和 HPA。

## 部署与界面

- [Docker Compose 部署](../README.md#docker-compose)：生产镜像、环境变量和启动方式。
- [Kubernetes + PostgreSQL 部署](k8s-postgres-deployment.md)：生产配置、安装和故障定位。
- [Helm Chart 参数](../deploy/helm/mcp-platform/README.md)：Chart 的配置与部署拓扑。
- [Console UI 设计](design.md)：组件、布局和交互约定。
- [跨服务契约](../contracts/README.md)：OpenAPI 与 JSON Schema。

固定版本的 [MCP 官方 SDK 审查快照](changes/mcp-sdk-review-2026-10-10.md)记录对照结果及当时的未完成项。历史迁移方案见 [archive/](archive/)，性能测量见 [benchmarks/](benchmarks/)，其他审计变更记录见 [changes/](changes/)。这些记录不代表当前需求或发布验收结果。
