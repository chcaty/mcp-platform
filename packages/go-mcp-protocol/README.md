# Common MCP protocol checks

This neutral module contains generic extension declaration checks and `protocolschema`, the immutable JSON Schema catalog and JSON safe-integer boundary shared by the Go extension SDKs.

It has no dependency on `go-contracts`, Gateway or Manager. Extension-specific schemas, capability guards, types and handlers belong to `go-mcp-apps` and `go-mcp-tasks`; conformance scenarios belong to `go-mcp-conformance`.

The build checker rejects platform module dependencies in every `go-mcp-*` module. Platform compatibility adapters may depend on these SDKs; SDKs cannot depend on platform contracts.
