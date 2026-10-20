# Platform Go contracts

This module contains platform control-plane and shared wire contracts. Platform-specific APIs are not part of the official MCP SDK. Core MCP sessions and transport are provided by the official Go SDK used by the service modules.

Official extension wire validation belongs to `go-mcp-tasks` and `go-mcp-apps`. The neutral `go-mcp-protocol` module owns shared schema validation and generic extension declaration checks. Those SDK modules do not depend on this platform module.

The existing platform Tasks capability functions delegate to `go-mcp-tasks`; status and extension constants reuse the SDK definitions. Generic extension checks delegate to `go-mcp-protocol`. These compatibility entry points retain existing caller APIs and do not contain a second protocol implementation. New protocol callers should import the corresponding SDK directly.

The platform compatibility parser accepts the historic `canceled` spelling and returns a cloned result normalized to `cancelled`; official wire validation retains the canonical vocabulary. Timestamp parsing for platform lifetime calculations is separate from the SDK's string field validation.

`CreateTaskResult` is a platform projection carrying lifetime calculation and raw forwarding data; the wire DTO is `mcptasks.CreateTaskResult`. App resource ownership, vendor metadata aliases and cache-version matching in `learned_resources.go` remain platform routing policy.

See [the four-package audit](../../docs/changes/mcp-sdk-review-2026-10-10.md) for exact upstream pins, acceptance evidence and remaining SDK runtime gaps.
