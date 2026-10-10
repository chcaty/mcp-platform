# mcp-monorepo（示例骨架）

一个"统一 Git 仓库收纳所有 MCP"的目录模板，可直接 push 到你的 Git 仓库，
并在 mcp-platform 的「仓库」页注册后一键构建、部署。

## 目录

```text
weather/   Python(FastMCP) HTTP MCP 最小可运行示例（含 Dockerfile + mcp.yaml）
```

## 本机自测（提交流程见 docs/mcp-directory-spec.md）

```bash
cd weather
docker build -t weather .
docker run --rm -p 8080:8080 weather
# 另一终端
curl -i http://127.0.0.1:8080/health      # 期望 2xx
curl -s -X POST http://127.0.0.1:8080/mcp \
  -H 'content-type: application/json' -H 'accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}'
```

## 如何新增一个 MCP

1. `mkdir <mcp-id>`，放入你的实现 + `Dockerfile`；
2. 需要自定义端口/探针/构建参数/tag，或声明副本与自动伸缩时写 `<mcp-id>/mcp.yaml`（字段见 docs/mcp-directory-spec.md）；
   不写 mcp.yaml 也能被识别：默认 id=目录名、端口 8080、healthPath=/health、mcpPath=/mcp；
3. commit & push 到仓库；在平台「仓库」页同步 → 若无扫描提示，在「MCP 列表」页签点“构建”，构建完成后在「构建」页签的成功记录上点“部署”。

## 注意事项

- `requirements.txt` 固定了 `mcp>=1.0,<2`：mcp 2.x 把 `FastMCP` 改名为 `MCPServer`
  并调整了传输 API，不 pin 会在构建时装上 2.x，容器启动即 `ModuleNotFoundError`。
- `host` / `port` 属于 `FastMCP(...)` 构造函数，`run()` 只接受
  `transport="stdio" | "sse" | "streamable-http"`；并且 FastMCP **不自带** `/health`，
  示例用 `@mcp.custom_route("/health")` 自己注册（否则平台探针永远不过）。详见 `weather/server.py` 注释。
- MCP 实例由平台部署在内部网络，不对外暴露端口；对外入口只有平台 `/mcp`（聚合）与 `/mcp/<mcp-id>`。
