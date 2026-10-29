# MCP Platform 文档导航

当前文档按职责分为五份正文。内容应以代码、接口契约和可复现验证交叉核对；需求目标不等于已通过验收。

| 文档 | 回答的问题 |
|---|---|
| [需求与验收](requirements.md) | 产品范围、工程目标、尚缺哪些部署验收证据？ |
| [架构与代码结构](architecture.md) | 模块如何分工、状态归谁、如何恢复和关闭、源码和测试放哪里？ |
| [部署与运维](operations.md) | 如何用 Compose / Helm 部署，管理配置、凭据、备份、任务和扩缩容？ |
| [MCP 接入](mcp-integration-guide.md) | 如何编写清单、注册仓库、接入身份、Tasks 和 MCP Apps？ |
| [Console 界面约定](design.md) | 页面骨架、操作位置、状态反馈和公共组件如何保持一致？ |

根 [README](../README.md)提供开发启动和检查入口。以下资料保留各自职责，不重复维护完整部署步骤：

- [跨服务契约](../contracts/README.md)：OpenAPI、JSON Schema 与生成规则。
- [Helm 参数](../deploy/helm/mcp-platform/README.md)：Chart 参数入口与渲染限制。
- [接入示例](../examples/)与[用户身份 helper](../examples/platform-user/README.md)：可运行代码和清单。
- `packages/go-mcp-*/README.md`：各共享协议模块的 API 和使用边界。

[changes/](changes/)、[archive/](archive/)、[benchmarks/](benchmarks/)分别存放有日期的审查记录、旧设计和性能测量。仅作为历史证据；更新当前行为时改对应正文，不继续添加平行的操作手册。
