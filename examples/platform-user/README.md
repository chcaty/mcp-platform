# 下游 MCP 用户上下文示例

[`platform_user.py`](platform_user.py) 和 [`platform_user.ts`](platform_user.ts) 是可复制到下游 MCP Server 的参考代码。它们从平台注入的请求元数据读取已验证的用户身份，不负责验证 JWT，也不是发布的 SDK。

接入方式、信任边界和字段定义见[下游用户身份指南](../../docs/mcp-integration-guide.md#4-用户身份与凭据边界)。
