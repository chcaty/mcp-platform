package control

import (
	"context"
	"errors"

	"github.com/mcp-platform/manager/internal/mcpclient"
)

// SimulatedUserCredential is the credential used only for Playground calls.
// It is deliberately a distinct type so a Manager session cookie or account
// cannot accidentally be passed to the Gateway as an MCP caller identity.
type SimulatedUserCredential struct {
	Authorization string
}

// PlaygroundRequest carries everything the playground proxy needs.
//
// The proxy talks to the Gateway, never to a downstream MCP directly: the
// Manager-side client is pointed at the route the Gateway publishes for the
// requested server id.
type PlaygroundRequest struct {
	// ServerID is the gateway route to address. Ignored by the platform
	// current-user tool, which the aggregate route serves.
	ServerID string
	// ToolName is the downstream tool to invoke.
	ToolName string
	// URI is the resource to read.
	URI string
	// PromptName is the prompt to resolve.
	PromptName string
	// Arguments are the tool call arguments.
	Arguments map[string]any
	// PromptArguments are the prompt arguments.
	PromptArguments map[string]string
	// Meta is forwarded unchanged for Apps, Tasks and other MCP extensions.
	Meta map[string]any
	// SimulatedUser is propagated to the Gateway for this Playground call. It
	// has no effect on Manager authentication or management authorization.
	SimulatedUser SimulatedUserCredential
	// RequestID is propagated as X-Request-ID.
	RequestID string
}

// CallTool proxies a playground tools/call.
//
// The platform current-user tool is always served by the aggregate route: it is
// injected by the Gateway and is not part of any downstream server's
// capabilities. Every other tool requires the addressed route to be connected;
// a route that is not connected yields "MCP server <id> is not connected".
func (r *Registry) CallTool(ctx context.Context, request PlaygroundRequest) (any, error) {
	if request.ToolName == PlatformCurrentUserToolName {
		return r.WithAggregateSimulatedUserClient(ctx, request.SimulatedUser, request.RequestID,
			func(client *mcpclient.Client) (any, error) {
				return client.CallToolWithMeta(ctx, PlatformCurrentUserToolName, map[string]any{}, request.Meta)
			})
	}
	if request.ToolName == "" {
		return nil, errors.New("toolName is required")
	}
	return r.WithSimulatedUserClient(ctx, request.ServerID, request.SimulatedUser, request.RequestID,
		func(client *mcpclient.Client) (any, error) {
			return client.CallToolWithMeta(ctx, request.ToolName, request.Arguments, request.Meta)
		})
}

// ReadResource proxies a playground resources/read. The addressed route must be
// connected.
func (r *Registry) ReadResource(ctx context.Context, request PlaygroundRequest) (any, error) {
	if request.URI == "" {
		return nil, errors.New("uri is required")
	}
	return r.WithSimulatedUserClient(ctx, request.ServerID, request.SimulatedUser, request.RequestID,
		func(client *mcpclient.Client) (any, error) {
			return client.ReadResourceWithMeta(ctx, request.URI, request.Meta)
		})
}

// GetPrompt proxies a playground prompts/get. The addressed route must be
// connected.
func (r *Registry) GetPrompt(ctx context.Context, request PlaygroundRequest) (any, error) {
	if request.PromptName == "" {
		return nil, errors.New("promptName is required")
	}
	arguments := make(map[string]any, len(request.PromptArguments))
	for key, value := range request.PromptArguments {
		arguments[key] = value
	}
	return r.WithSimulatedUserClient(ctx, request.ServerID, request.SimulatedUser, request.RequestID,
		func(client *mcpclient.Client) (any, error) {
			return client.GetPromptWithMeta(ctx, request.PromptName, arguments, request.Meta)
		})
}
