# MCP Apps Go server helpers

This package implements the server-side contract of the [MCP Apps 2026-01-26 specification](https://github.com/modelcontextprotocol/ext-apps/blob/main/specification/2026-01-26/apps.mdx) in Go. It is a project implementation, not an official SDK release. MCP transport, JSON-RPC lifecycle, and protocol-version negotiation remain with the [official MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk). The pinned Go SDK v1.8.0 targets the current core MCP protocol `2026-07-28` and supports earlier dated revisions.

`AddTool` and `AddResource` wrap the official Go SDK's server registration methods. `AddTool` accepts current `_meta.ui.resourceUri` and deprecated `_meta["ui/resourceUri"]`, filling missing or empty counterparts for older hosts and preserving conflicting nonempty values. Visibility-only metadata is supported. The helper normalizes metadata without invoking platform diagnostics. `AddResource` defaults the listed MIME to `text/html;profile=mcp-app`. `SDKClientCapabilities` advertises HTML App support on the official Go SDK; `GetUICapability`, `ClientCapabilities` and `SupportsUI` work with raw capability maps.

`InspectToolMeta`, `ValidateListedResource`, and `ValidateReadResult` provide reusable wire checks for Gateway and Manager. They distinguish required conditions from recommendations: a UI-only resource may be absent from `resources/list`; if present, its listed MIME is a recommendation, while the `resources/read` content MIME, exact URI, and text or blob payload are required. OpenAI-specific metadata is treated as a separate extension.

The wire checks do not validate complete HTML5 syntax or execute the browser AppBridge, iframe lifecycle, CSP, or sandbox. Those behaviors require a host integration test. The package accepts unknown metadata fields to preserve extension compatibility.

`ValidateWire(schemaName, value)` validates JSON against all 39 exported SDK schemas pinned to ext-apps 2.0.3, commit `82221c0c8ce7661efa6771c9d461511b1650495f`. Tests compare 1,052 committed acceptance cases with the official Zod validator. This API returns an error; it does not perform Zod's object transformations. URI, payload and MIME checks in the platform diagnostic APIs are separate from SDK schema acceptance. See [the review and remaining gaps](../../docs/changes/mcp-sdk-review-2026-10-10.md).

Common schema execution comes from the neutral `go-mcp-protocol` module. This SDK does not import platform contracts.
