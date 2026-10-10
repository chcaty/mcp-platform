# -*- coding: utf-8 -*-
"""Weather MCP 示例：平台纳管的最小 HTTP MCP。

以 FastMCP 的 Streamable HTTP 传输对外提供 MCP，并自带平台要求的健康端点。

mcp SDK 1.x 的三个要点（写错了容器会起来即崩，或探针永远不过）：

1. ``host`` / ``port`` 是 ``FastMCP(...)`` 的**构造函数**参数，不是 ``run()`` 的参数；
2. ``run()`` 的 ``transport`` 只接受 ``stdio`` / ``sse`` / ``streamable-http``，
   **没有** ``"http"``；
3. FastMCP **不提供** ``/health``，必须自己用 ``custom_route`` 注册 —— 平台的
   readiness 探针打的就是 mcp.yaml 里的 ``runtime.healthPath``。

默认 MCP 端点为 ``/mcp``（``streamable_http_path``）；如与 mcp.yaml 不一致，
以实际可 2xx 的路径为准调整 ``runtime.healthPath`` / ``runtime.mcpPath``。
"""
import os

from mcp.server.fastmcp import FastMCP
from starlette.responses import JSONResponse

PORT = int(os.environ.get("PORT", "8080"))

mcp = FastMCP("weather", host="0.0.0.0", port=PORT)


@mcp.tool()
def get_weather(city: str) -> str:
    """返回指定城市的当前天气摘要。"""
    return f"{city}：晴，26°C，东南风 2 级"


@mcp.custom_route("/health", methods=["GET"])
async def health(_request):
    """平台健康探针端点（FastMCP 不自带，需要自己注册）。"""
    return JSONResponse({"status": "ok", "service": "weather"})


if __name__ == "__main__":
    mcp.run(transport="streamable-http")
