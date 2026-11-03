# MCP 官方 SDK 对照审查（2026-10-10）

以下是 2026-10-10 基于固定上游版本的审查记录，范围为 Go 服务、服务端契约与检查；浏览器 AppBridge 不在此次审查范围内。后续职责调整已将 Tasks schema 和能力检查移至 `go-mcp-tasks`，通用校验基础设施移至 `go-mcp-protocol`。

## 当前状态校准（2026-11-03）

本文下方保留当时“全量移植”的目标、测试环境和差分结果。当前平台按实际代理职责验收，**未移植完整 Tasks requester/receiver 不再列为 Gateway 的 P1 缺陷**；需要这些客户端角色时优先接入官方 TypeScript Tasks 包，Go 继续使用官方 SDK 的传输和 custom-method 接口。

Tasks V2 已改用固定 commit 的官方稳定 `2026-07-28` dated JSON Schema，34 个协议定义直接引用 `$defs`，V1 与 5 个 SDK 辅助 schema 保留。2,009 条样例是项目生成、由固定 SDK 计算期望值的兼容探针；其中 4 个 elicitation 变体暴露 SDK 比规范更宽松，当前主 wire 校验遵从 canonical schema。取消 ACK 只确认意图；任务 token 和记录 key 绑定运行目标，合法终态缓存在当前权限/所有者检查后可独立于副本读取；旧无目标证明的单 URL 活动 token 明确拒绝换源。现行约定见[接入指南 Tasks](../mcp-integration-guide.md#tasks)。

协议验收入口改为根目录 `npm run test:mcp`，调用固定官方 conformance runner 和专用 fixture，报告所选场景结果；Manager 的 Go 检查仅用于只读能力 inventory，不等同官方全套验收或认证。下文历史移植数量和失败/跳过计数不代表当前官方 runner 的选定场景结果。

## 历史结论

**目前还不能标记为“官方 SDK 全量移植完成”。** 本轮修复了已确认的契约差异，并建立独立上游样本及导出 API 清单。Schema 接受或拒绝的对照测试、场景名称完整性和实际运行时行为分别验证；任何一个数量都不能替代另外两个。

| 包 | 本轮结果 | 尚未证明或尚未实现的部分 |
| --- | --- | --- |
| go-contracts | Tasks 能力、任务识别、ACK 和数值边界统一到共享官方 schema；扩展标识符规则修正 | 这是平台共享契约，包含平台专属字段和兼容转换，不能整体称为官方 MCP SDK |
| go-mcp-apps | 官方服务端 helper 行为对齐；39 个公开 schema 有 Go 校验和独立样本 | `ValidateWire` 不执行 Zod 的解析转换；平台资源诊断包含比 SDK schema 更严格的 URI、MIME、内容检查 |
| go-mcp-tasks | V1/V2 共 65 个 schema、能力协商、请求级门禁、服务端方法及订阅 filter helper | 官方 `client` 和 `receiver` 的完整运行时仍未移植；通知发送、订阅生命周期也没有完整 SDK 绑定 |
| go-mcp-conformance | 固定注册表全部 116 个名称有 Go 入口；客户端分发、版本标签、原始 SSE 解析及 OAuth stateless 校验边界已核对 | 官方各检查分支的成功、失败、警告、跳过、错误细节与评分完整等价仍未证明 |

## 固定的上游版本

| 官方项目 | SDK 版本 | Git commit | 协议 |
| --- | --- | --- | --- |
| [ext-apps](https://github.com/modelcontextprotocol/ext-apps) | 2.0.3 | `82221c0c8ce7661efa6771c9d461511b1650495f` | Apps 2026-01-26；核心 MCP 由 Go SDK 协商 |
| [ext-tasks](https://github.com/modelcontextprotocol/ext-tasks) | 0.2.2 | `899c1bbc869567670093face3591b39c28ce3219` | V2 2026-07-28；V1 2025-11-25 |
| [conformance](https://github.com/modelcontextprotocol/conformance) | 0.2.0-alpha.12 | `c37eec888e1c6ff140af79987a40008548b7cc5f` | 注册表中的 dated / draft / extension 标签 |

开发期从官方源码生成 JSON；Go 服务和 Go 测试读取已提交的快照，不启动 Node，不联网获取 schema。官方许可证随衍生快照保存。快照生成器拒绝与上述 commit 不一致的 checkout。

## 本轮已修复

1. **[P1] Tasks 能力声明错误启用功能。** 原先只判断扩展 key 是否存在，`null`、`true` 或非空对象也能启用 Tasks。现在要求严格空对象；服务端 envelope 的其他扩展值也必须是 JSON。Manager 先判断“是否声明”再诊断，避免非法声明被当作未声明。
2. **[P1] 嵌套 Tasks 输入缺少约束。** `inputRequests` 和 `inputResponses` 现在校验 sampling、roots、elicitation 的实际 union 和必要字段，不再接受任意对象。
3. **[P1] 服务端 Tasks 丢失元数据和请求级能力门禁。** 参数及结果使用官方 Go SDK 的 base 类型保留 `_meta`；V2 的每次 get/update/cancel 都检查能力，缺失时返回 `-32021` 和 `requiredCapabilities`。不从之前的请求推断本次声明。
4. **[P1] ACK 识别过宽。** Gateway 共享契约原先只判断 `resultType`，现在使用完整 CancelTaskResult schema，非法 `_meta` 等不再作为完成确认。
5. **[P2] Tasks 校验额外限制字符串。** 官方 SDK 的 taskId、时间字段是 string，不要求非空或 RFC3339。Go wire 校验已去除这些额外限制；平台需要时间计算时仍单独解析，并显式记录是否成功。
6. **[P2] Go 数值处理不统一。** 官方安全整数范围、`json.Number` 的指数表示及 Go 的各整数/浮点类型现在共用 JSON 数值边界；字符串数字、分数、非有限数和不安全整数被拒绝。
7. **[P2] Apps helper 与官方行为不同。** URI 新旧 key 互补时将空字符串视为缺失，保留两个非空 URI 的冲突值；工具可仅声明 visibility。注册 helper 不再强制执行平台检查。资源 helper 只为列表声明提供默认 MIME，不限制 handler 返回值。
8. **[P2] Apps 工具元数据诊断漏报。** 工具上禁止的 CSP、permissions 从警告修正为错误。增加 Go 类型保留“未提供”“显式空数组”“false”和“空对象权限申请”的区别。
9. **[P2] Conformance 覆盖判定与分发失真。** 期望名称改为官方注册表独立快照，客户端由实际 Go runner 注册表分发；未知名称、错误版本不再落入默认 tools_call 场景。
10. **[P2] SSE 按行当成 JSON。** 改为共享 eventsource 解析，处理多行 data、BOM、CR/CRLF、控制字段、未完成事件、读取错误和大小限制；初始化按匹配的 RPC ID 读取，并使用实际协商版本发送后续请求。
11. **[P2] OAuth fixture 与官方 context/CIMD 差异。** 预注册 context 补齐官方 discriminator `name`；CIMD 不再被错误要求执行 DCR。
12. **[P2] 旧 Tasks 只更名字段不够。** 增加独立 V1 类型及 `tasks/result`、`tasks/list`、get/cancel 服务端适配；V1 cancel 返回任务快照，V2 cancel 返回 ACK。两个 registrar 使用重叠的方法名，应分别用于相应版本服务器。

## 平台接入与后续修复

- Gateway 的真实 HTTP 路径已接入 Tasks V1 协商、嵌套创建结果、get、result、cancel 和 list。分页游标绑定调用者、入口范围和副本，保留下游分页游标；V1 与 V2 的方法和结果形状分别验证。
- 新任务令牌携带签名副本、协议代际和存储键。存储键区分副本、调用者、代际和任务创建时间，避免不同副本的相同 task ID 互相覆盖；共享表无需变更。旧令牌继续用原始下游 ID 查找旧记录。
- V2 后续请求保留请求级 Tasks 声明和 RPC 错误数据；缺少当前请求声明时拒绝。取消 ACK 不再充当 get 快照；终态不会被旧轮询恢复为运行中，`input_required` 计入活跃任务和失联清理。
- 当时合入 Gitee 后，无协议版本头的历史调用保留任务形状的取消缓存；该合成缓存行为已于 2026-11-03 移除，取消 ACK 不再被推断为终态。Gitee 的同主机 307/308、下游超时和 Manager 重启恢复修复同时保留。
- 发布入口及单服务入口在委托 Tasks 策略端口之前验证令牌范围；发布源发生变更时不绕过发布校验。
- Manager 原始客户端优先以 `server/discover` 接入 2026-07-28，每次请求携带协议及客户端元数据，保留未知字段与原始 JSON 数值。旧端点回退到 2025-11-25 initialize 并尊重协商版本；V1 根级 Tasks 声明保持原样。stateful 使用 ping，stateless 使用 discover，两个服务的分界一致。
- 五类 OAuth fixture 共用官方 stateless 校验及 discovery 响应生成。固定上游源码独立导出 20 个样本，核对接受/拒绝、HTTP 状态、错误码、错误 data、可选 clientInfo、发现响应及方法路由；Go 测试直接读取这些已提交样本。

上述平台代理链路不等于官方 Tasks requester/receiver SDK 的完整运行时。

## 历史移植范围与差分目标

### 历史扩展目标：Tasks 完整 requester/receiver（非当前代理缺陷）

上游 `packages/ext-tasks/src/client/index.ts` 导出 70 个符号，`receiver/index.ts` 导出 10 个。目前 Go 包主要覆盖 core/server，不包含对应的完整执行系统：

- `withTasks`、`createTaskSessionFromClient`、SDK client port 绑定；
- TaskHandle/TaskController 的执行事件、轮询、结果等待、取消及关闭；
- 输入请求路由、输入关联错误、update 与多轮恢复；
- retention/recovery 策略、序列化任务引用、恢复所有权和事件读取所有权；
- V1 receiver 的 sampling/elicitation 异步任务、过期、终态淘汰、分页、取消与阻塞结果等待，以及关闭后恢复 SDK handlers。

**新增的 V1 server registrar 不等于官方 V1 receiver。** 官方 receiver 绑定的是 MCP Client 接收服务器的 sampling/elicitation 请求。只有承担该 receiver 角色时才需要接入对应绑定和状态机；当前 Gateway 代理不要求移植整个 receiver，也不能用服务端的四个方法宣称已实现它。

### 历史差分目标：Conformance 检查分支及 raw fixture 等价

官方场景有入口并不证明输出相同。先前发现的 OAuth fixture 接受当前协议旧 initialize 或直接返回 204 的差异已修复，统一使用官方 `src/mock-server/stateless.ts` 的校验边界，并有 20 个官方源码样本对照。其他 raw fixture 及完整场景评分仍需用相同的正确和故意错误客户端/服务器比较 check ID、status 和错误数据；不能把共享校验 helper 的一致性扩大为全部场景等价。

当前协议 43 个客户端场景的初次交叉运行：29 个没有失败或跳过，5 个全跳过，9 个有失败。修复后 CIMD、预注册单独复跑均通过，尚未以此推断整批通过。

各场景的原始 check ID、status 和错误摘要保存于 [crosscheck.json](mcp-sdk/crosscheck.json)，供后续同目标差分复核。

失败不能全部归因于 Go：固定版本的 everything-client 不支持 custom/invalid headers、Skills 等场景；其当前协议 tools_call 缺少必需的 Mcp-Method；OAuth 仍使用有状态 SDK client；metadata-var2 发送的 resource 与无路径 PRM identifier 不一致。Go 不应为了让这些参考客户端通过而放宽协议约束。需要以官方 runner 对相同目标的判定完成双向比较。

旧协议 18 个必需场景交叉运行：15 个没有失败；两个场景不被 everything-client 支持，需分别使用官方 `elicitation-defaults-test.ts` 和 `sse-retry-test.ts`；metadata-var2 的精确 resource 检查失败。单元测试通过不能隐藏这些交叉运行结果。

### [P2] Schema 校验不是 TypeScript 解析器

`ValidateWire` 返回 Go error，并验证序列化后的 JSON。它不返回 Zod 默认值或剥离未知属性后的对象，不提供 JavaScript Standard Schema 接口。Go struct 解析会按 Go 的 JSON 字段规则处理未知字段；需要保留完整原始数据时使用 map/raw JSON。现有平台 `canceled` 别名仅在兼容边界归一化，官方 wire validator 仍要求 `cancelled`。

Apps 的 `InspectToolMeta` / `ValidateReadResult` 是平台诊断 API：URI scheme、非空内容、base64 等检查要与 SDK schema 接受度区分。浏览器执行、iframe、CSP 生效与宿主行为按已确认范围排除，不能用服务端校验宣称通过浏览器 SDK 测试。

## Go 写法与验证

采用 typed structs、枚举常量、`context.Context`、SDK 参数/结果 base、error 返回、`maps.Clone`、`sync.OnceValues` 和不可变 schema catalog。可选标量用指针，可选 map/slice 使用 `omitzero` 保留显式空集合；动态 JSON 的 map 保留在协议边界。

独立 API 清单见 [upstream-api.json](mcp-sdk/upstream-api.json)：Tasks core 16、core/v1 55、core/v2 93、client 70、receiver 10，Apps server 16 个导出符号。数量包括类型、schema 和函数，不能视为相同数量的可执行功能。

Go schema 对照使用官方 `safeParse` 的接受/拒绝结果：Apps 1,052 条、Tasks 2,009 条，共 3,061 条样本，覆盖全部 104 个 schema 的至少一个合法样本。另有 SDK 会话、能力门禁、元数据、嵌套错误输入、SSE 和 JSON-RPC 负向测试。这是固定样本的判定一致性，不能证明全部可能输入或运行时行为等价。

WSL Ubuntu、Go 1.26.8：四个包和 gateway-go、manager-go 的原审查 build、vet、test、race 回归通过；职责拆分后七个模块的 build、vet、test、race 和 SDK 依赖方向检查也通过。当前协议和旧协议的参考客户端交叉测试如上保留失败与跳过记录。

重新生成快照（先在固定官方 checkout 安装开发依赖）：

```sh
node --import "$TASKS_ROOT/node_modules/tsx/dist/loader.mjs" \
  scripts/snapshot-mcp-reference.mjs \
  "$TASKS_ROOT" "$APPS_ROOT" "$CONFORMANCE_ROOT" "$PWD"
node scripts/check-go.mjs --quiet
```

当时全量移植目标的验收门槛包括完整 core/client/receiver API 映射、Tasks 状态机与恢复生命周期验证、Conformance 同目标正反样本差分和所有适用协议版本。该目标不再作为当前平台代理的默认实现清单；当前按实际角色、固定官方规范与 runner 场景验收，仍不能仅用 schema 或场景数量证明全量符合。
