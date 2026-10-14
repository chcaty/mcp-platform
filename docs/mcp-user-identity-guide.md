# MCP 下游用户身份接入指南

本文面向接入 MCP Platform 的 MCP Server 和 MCP App 开发者，说明如何获取当前登录用户、哪些字段可以信任，以及什么时候可以使用原始 Keycloak token。

## 1. 接入结论

平台对 MCP App 和普通 MCP 客户端统一提供 `platform_get_current_user` Tool。需要主动获取当前用户时，一律调用这个 Tool，不要自行解析 token，也不要为每个 MCP 重复实现 `get_user`。

平台当前没有对外发布的 npm 或 Python SDK，平台自身也不再提供可依赖的共享包（原先的 `packages/mcp-user-context` 已随 Node 实现一并删除）；本文提供的 Python/TypeScript helper 只是可复制的参考实现。

MCP Server 在执行某个业务 Tool 时是 MCP 请求的接收方，无法在同一调用中反向使用 `platform_get_current_user`。平台会把同一份已验证用户放入该次请求上下文，Server 通过本地 helper 读取。这是当前协议角色决定的服务端接入方式，不应描述成平台 SDK。

| 使用位置 | 接入方式 | 说明 |
|---|---|---|
| MCP App（浏览器 View） | 调用 `platform_get_current_user` | 统一的主动查询接口 |
| 普通 MCP 客户端 | 调用 `platform_get_current_user` | 统一的主动查询接口 |
| MCP Server 的业务 Tool handler | 从请求上下文读取平台身份 | 当前没有对外 SDK；建议封装本地 helper |

下游不需要、也不应再次解析 JWT。平台已经完成 token 验签和 claim 映射，统一 Tool 与业务请求上下文返回的是同一套标准用户结构。

> `platform_get_current_user` 是平台保留 Tool。下游不要声明同名 Tool，也不要使用 `platform_*` 作为业务 Tool 命名空间。

## 2. 身份处理链路

GoodCrew 传入的 token 就是 Keycloak access token。平台负责读取 token、通过 Keycloak JWKS 验证签名与标准声明，并按照 claim mapping 生成统一用户对象。下游开发者不参与这个过程，也不自行解析 JWT。

接入侧使用以下两条同源路径：

- MCP App 或 MCP 客户端：调用 `platform_get_current_user`；
- MCP Server 业务 Tool：通过本地 helper 读取平台传入的请求身份。

两者取得的是平台生成的同一份当前用户。平台内部如何在 Gateway、Manager 和下游请求之间传递身份，不属于下游接入契约。

```text
Keycloak access token
  -> 平台验签并生成当前用户
  -> platform_get_current_user（App / Client）
  -> getCurrentUser(ctx)（Server Tool handler）
```

Console 顶部填写的 JWT 是 MCP 调用身份模拟，不是平台管理员登录凭据。Console 只在工具、资源、Prompt、MCP App 和 `platform_get_current_user` 调试请求中通过专用请求头发送它；服务列表、仓库、设置和部署等管理 API 不携带该 JWT。Manager 只把该凭据透传到 Gateway，Gateway 按当前认证模式解析或验签，并向下游注入标准用户对象。JWT 留空时，Playground 按匿名 MCP 客户端执行。

## 3. 标准用户结构

`platform_get_current_user` 与服务端请求上下文使用同一套用户结构：

```json
{
  "subject": "7fd1f44e-5caf-4c93-9db1-470ce4ce6408",
  "username": "alice",
  "email": "alice@example.com",
  "tenantId": "tenant-a",
  "wecom_department_ids": [7],
  "departmentId": 7,
  "departmentName": "研发部",
  "groups": ["engineering"],
  "roles": ["reader"],
  "issuer": "https://keycloak.example.com/realms/goodcrew",
  "audience": ["mcp-platform"],
  "expiresAt": 1780000000
}
```

| 字段 | 类型 | 必填 | 用途 |
|---|---|---:|---|
| `subject` | `string` | 是 | Keycloak `sub`，稳定的用户唯一标识；持久化关联用户时优先使用它 |
| `username` | `string` | 否 | 展示名或登录名，具体来源由平台 claim mapping 决定 |
| `email` | `string` | 否 | 用户邮箱 |
| `tenantId` | `string` | 否 | 租户标识，用于多租户数据隔离 |
| `wecom_department_ids` | `number[]` | 否 | 企业微信直属/所属部门 ID；来自同名 JWT claim |
| `departmentId` | `number` | 否 | Gateway 通过 FastDB `department` 表映射出的平台业务部门 `dept_id`；下游业务优先使用此字段 |
| `departmentName` | `string` | 否 | 与 `departmentId` 同一次映射得到的部门名称 `dept_name`；用于展示，业务关联仍使用 `departmentId` |
| `groups` | `string[]` | 是 | Keycloak 用户组 |
| `roles` | `string[]` | 是 | 平台映射后的角色 |
| `issuer` | `string` | 是 | token 签发方 |
| `audience` | `string[]` | 是 | token 受众 |
| `expiresAt` | `number` | 否 | token 过期时间，Unix 秒时间戳 |

不要用 `username` 或 `email` 作为稳定主键；它们可能发生变化。授权优先基于 `subject`、`tenantId`、`groups` 和 `roles`。

### 部门映射

`wecom_department_ids` 保留验签后 JWT 中的企微部门候选；`departmentId` 和 `departmentName` 是 Gateway 查询 FastDB 后提供给下游的单值平台业务部门。两个字段来自同一条记录，并同时返回或同时省略。映射条件为：

```sql
SELECT dept_id, dept_name, wecom_department_id
FROM public.department
WHERE wecom_department_id IN (...)
ORDER BY dept_id ASC
```

查询使用命名参数，不会把 JWT 值拼进 SQL。JWT 有多个部门时按数组顺序取第一个能映射的 `dept_id`，不使用静态优先级；同一个企微部门匹配多行时取 `dept_id` 最小的一行。claim 配置只负责声明来源：

```json
{
  "claimMapping": {
    "department": {
      "source": "wecom_department_ids",
      "onNoMatch": "omit"
    }
  }
}
```

`source` 支持点分隔的嵌套 claim 路径。`onNoMatch` 默认为 `omit`，即保留候选数组但不返回 `departmentId` 和 `departmentName`；只有业务明确要求“没有数据库映射就禁止调用”时才配置为 `reject`。

Gateway 使用独立的 Platform 配置，不读取 data-entry MCP 的环境变量：

```dotenv
GATEWAY_FASTDB_SERVICE_URL=https://fastdb.example.com
GATEWAY_FASTDB_ACCESS_TOKEN=replace-with-secret
GATEWAY_FASTDB_DATABASE=sfzdb
GATEWAY_FASTDB_REQUEST_TIMEOUT_MS=10000
GATEWAY_DEPARTMENT_CACHE_TTL_MS=300000
GATEWAY_FASTDB_ALLOW_INSECURE_HTTP=false
```

前三项必须同时配置；全部留空时关闭数据库映射。非回环地址默认必须使用 HTTPS。FastDB 不可用时请求失败关闭；查询结果（包括未匹配结果）按 TTL 缓存，但 FastDB Token 不会写入用户上下文、日志或下游请求。

## 4. 使用统一 Tool 获取当前用户

Gateway 会在对外聚合入口 `/mcp` 和单服务入口 `/mcp/:serverId` 的 `tools/list` 中声明
`platform_get_current_user`。它是 Gateway 本地工具，不属于任何下游 MCP，也不会被转发。

### 普通 MCP 客户端

客户端完成标准 MCP 初始化后，直接调用：

```ts
const result = await client.callTool({
  name: "platform_get_current_user",
  arguments: {},
});

const user = result.structuredContent as {
  subject: string;
  username?: string;
  departmentId?: number;
  departmentName?: string;
};

console.log(user.subject, user.departmentId, user.departmentName);
```

JWT 应放在连接 Gateway 时使用的 `Authorization: Bearer <token>` 请求头中；不要放进 Tool
参数。没有 JWT 且当前认证模式允许匿名时，工具返回平台生成的匿名/内网身份。

### MCP App

MCP App 使用官方 MCP Apps SDK 的 `app.callServerTool()` 调用平台统一 Tool：

```ts
import { App } from "@modelcontextprotocol/ext-apps";

const app = new App({ name: "Orders", version: "1.0.0" });
await app.connect();

const result = await app.callServerTool({
  name: "platform_get_current_user",
  arguments: {},
});

const currentUser = result.structuredContent;
```

返回结果同时包含：

- `structuredContent`：推荐给程序读取的标准用户对象；
- `content`：同一对象的 JSON 文本，供不支持结构化结果的客户端使用。

App 不需要把 token 传进 Tool 参数。平台会使用当前请求携带并已经验证过的身份。

如果 App 只是为了调用业务 API，需要 GoodCrew 原始 token，则仍应通过 GoodCrew Host 的 `App.getHostContext().goodcrew.token` 获取，并响应 `onhostcontextchanged`。这与“获取标准用户信息”是两条不同用途的链路。

## 5. MCP Server 读取当前业务请求用户

`platform_get_current_user` 面向 MCP 客户端和 MCP App。MCP Server 本身是请求接收方；当它已经在处理 `list_orders` 等业务 Tool 时，不应再反向连接 Gateway 调用该 Tool，否则会引入额外连接和递归依赖。

为保证 Server 得到的仍是同一份平台身份，Gateway 会把标准用户对象绑定到业务请求上下文。当前没有平台 SDK，建议把 metadata 读取封装在项目自己的一个 helper 中，业务代码不要散落硬编码，也不要自行验签或执行 claim mapping。

### Python helper

仓库提供了无 SDK 依赖的辅助代码 [`platform_user.py`](../examples/platform-user/platform_user.py)，可复制到下游 Python MCP 项目：

```python
from typing import Any

from mcp.server.lowlevel import Context

from .platform_user import get_current_user, read_request_id


@mcp.tool(description="List orders for the current user.")
async def list_orders(ctx: Context) -> dict[str, Any]:
    user = get_current_user(ctx)
    if user is None:
        raise PermissionError("Authenticated platform user is unavailable")

    request_id = read_request_id(ctx.request_context.meta)
    return {
        "ownerSubject": user.subject,
        "tenantId": user.tenant_id,
        "departmentId": user.department_id,
        "departmentName": user.department_name,
        "requestId": request_id,
    }
```

不同版本的 Python SDK 对 `Context` 的 import 路径可能不同。业务代码只把当前 `Context` 交给 `get_current_user()`，不要自行读取或解析身份字段。

### TypeScript helper

仓库提供了无 SDK 依赖的参考代码 [`platform_user.ts`](../examples/platform-user/platform_user.ts)，可复制到下游 TypeScript MCP 项目：

```ts
import { getCurrentUser, getPlatformRequestId } from "./platform_user.js";

server.setRequestHandler("tools/call", async (request, ctx) => {
  const user = getCurrentUser(ctx);
  if (!user) throw new Error("Authenticated platform user is unavailable");

  return {
    content: [{
      type: "text",
      text: JSON.stringify({
        subject: user.subject,
        tenantId: user.tenantId,
        departmentId: user.departmentId,
        departmentName: user.departmentName,
        requestId: getPlatformRequestId(ctx),
      }),
    }],
  };
});
```

在平台正式发布 SDK 前，该 helper 由下游项目自行复制和维护。

## 6. 标准用户与原始 token 的边界

| 需求 | 应使用的数据 |
|---|---|
| 判断当前用户、租户、组或角色 | 标准用户对象 |
| MCP 自身的数据权限控制 | 标准用户对象 |
| 记录操作者和审计关联 | `subject` + `com.mcp-platform/request-id` |
| 代表用户调用要求 Bearer token 的业务 API | 当前请求的原始 token |

GoodCrew 请求中的原始 token 会继续保留在下游 `params._meta.token`，仅用于当前 Tool 请求内调用用户态业务 API：

```python
token = (ctx.request_context.meta or {}).get("token")
if not isinstance(token, str) or not token.strip():
    raise PermissionError("User token is unavailable")
```

注意以下差异：

- Console 填写的模拟 JWT 由 Manager 原样转发给 Gateway；只有 Gateway 会验签或解析并生成 Playground 用户对象。它不会用于平台管理权限判断。
- 因此，身份判断必须使用标准用户对象，不能依赖 `_meta.token` 是否存在。
- 不要把 token 添加到 Tool `inputSchema` 或 `arguments`。
- 不要记录、持久化或返回 token，也不要把 token 写入 URL、Cookie、浏览器存储或错误消息。
- 不要根据原始 token 自行构造用户权限；平台 ACL 只信任验签后生成的标准用户对象。

## 7. 认证模式与可信程度

| 平台模式 | 用户来源 | 下游应该如何理解 |
|---|---|---|
| `keycloak` | 平台本地验证 Keycloak JWT 后生成 | 生产环境推荐；身份已经过签名和标准声明校验 |
| `trusted-gateway` | 由受信上游验签，平台读取上游传入 JWT | 仅在入口网络边界可信时使用 |
| `none` | 平台配置的开发/内网默认身份 | 不是 Keycloak 登录用户，不应用于公网生产授权 |

请求没有 Token 时，平台仍会注入 `subject: "anonymous"` 的无角色用户对象；服务展示和调用是否开放由平台 `accessGrants` 决定。请求携带 Token 时必须验证成功，平台不会在 Token 无效时回退成匿名身份。

请求上下文中的身份断言本身没有单独签名。只有当 MCP Server 仅允许 Gateway/Manager 访问、用户不能绕过平台直连时，才应信任 `getCurrentUser()` 的结果。生产部署应通过集群网络策略、Service 暴露范围和服务间认证保护下游入口。

## 8. 异常处理建议

- 用户对象缺失：视为平台调用链异常并拒绝；正常无 Token 请求会收到平台生成的 `anonymous` 用户对象。
- token 过期、签名错误或 issuer/audience 不匹配：由平台在请求进入下游前拒绝。
- HTTP Bearer 与 `_meta.token` 不一致：由平台拒绝，避免身份混淆。
- 用户已认证但没有业务权限：下游返回明确的权限错误；不要在错误中暴露 token 或完整 claims。
- 只需展示当前用户：调用 `platform_get_current_user`，不要额外创建业务 Tool。

## 9. 接入检查清单

- [ ] MCP App 和普通 MCP 客户端只通过 `platform_get_current_user` 主动获取用户。
- [ ] MCP Server 将请求上下文读取集中封装在一个本地 helper 中，不反向调用 Gateway，也不从 Tool arguments 读取身份。
- [ ] 数据所有者使用 `subject`，多租户隔离使用 `tenantId`。
- [ ] 业务需要单一部门时使用 `departmentId`，不要自行从 `wecom_department_ids` 取第一项。
- [ ] 业务关联和权限判断使用 `departmentId`；界面展示使用同一次映射返回的 `departmentName`。
- [ ] 区分平台提供的 `anonymous` 用户与“用户上下文缺失”；后者仍应拒绝。
- [ ] 原始 token 只在当前请求内使用，不记录、不持久化、不返回。
- [ ] 下游 MCP Service 不直接暴露给不受信客户端。
- [ ] 日志使用平台 request ID 关联，不记录整个 `_meta`。
- [ ] 业务 Tool 不使用 `platform_*` 保留命名空间。
