// Package playground forwards explicitly simulated user requests through Gateway routes.
package playground

import (
	"context"
	"errors"

	mcpclient "github.com/mcp-platform/manager/internal/mcp/client"
	mcpstate "github.com/mcp-platform/manager/internal/mcp/state"
)

// Credential is the credential used only for Playground calls.
// It is deliberately a distinct type so a Manager session cookie or account
// cannot accidentally be passed to the Gateway as an MCP caller identity.
type Credential struct {
	Authorization string
}

// Request carries everything the playground proxy needs.
//
// The proxy talks to the Gateway, never to a downstream MCP directly: the
// Manager-side client is pointed at the route the Gateway publishes for the
// requested server id.
type Request struct {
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
	PromptArguments map[string]any
	// Meta is forwarded unchanged for Apps, Tasks and other MCP extensions.
	Meta map[string]any
	// SimulatedUser is propagated to the Gateway for this Playground call. It
	// has no effect on Manager authentication or management authorization.
	SimulatedUser Credential
	// RequestID is propagated as X-Request-ID.
	RequestID string
}

// Gateway is the narrow client capability Playground needs from the registry.
type Gateway interface {
	WithUserClient(context.Context, string, string, string, func(*mcpclient.Client) (any, error)) (any, error)
	WithAggregateUserClient(context.Context, string, string, func(*mcpclient.Client) (any, error)) (any, error)
}

// Service handles Playground calls without owning Gateway connection state.
type Service struct{ gateway Gateway }

func New(gateway Gateway) Service { return Service{gateway: gateway} }

// CallTool proxies a playground tools/call.
//
// The platform current-user tool is always served by the aggregate route: it is
// injected by the Gateway and is not part of any downstream server's
// capabilities. Every other tool requires the addressed route to be connected;
// a route that is not connected yields "MCP server <id> is not connected".
func (s Service) CallTool(ctx context.Context, request Request) (any, error) {
	if request.ToolName == mcpstate.PlatformCurrentUserToolName {
		return s.gateway.WithAggregateUserClient(ctx, request.SimulatedUser.Authorization, request.RequestID,
			func(client *mcpclient.Client) (any, error) {
				return client.CallToolWithMeta(ctx, mcpstate.PlatformCurrentUserToolName, map[string]any{}, request.Meta)
			})
	}
	if request.ToolName == "" {
		return nil, errors.New("toolName is required")
	}
	return s.gateway.WithUserClient(ctx, request.ServerID, request.SimulatedUser.Authorization, request.RequestID,
		func(client *mcpclient.Client) (any, error) {
			return client.CallToolWithMeta(ctx, request.ToolName, request.Arguments, request.Meta)
		})
}

// ReadResource proxies a playground resources/read. The addressed route must be
// connected.
func (s Service) ReadResource(ctx context.Context, request Request) (any, error) {
	if request.URI == "" {
		return nil, errors.New("uri is required")
	}
	return s.gateway.WithUserClient(ctx, request.ServerID, request.SimulatedUser.Authorization, request.RequestID,
		func(client *mcpclient.Client) (any, error) {
			return client.ReadResourceWithMeta(ctx, request.URI, request.Meta)
		})
}

// GetPrompt proxies a playground prompts/get. The addressed route must be
// connected.
func (s Service) GetPrompt(ctx context.Context, request Request) (any, error) {
	if request.PromptName == "" {
		return nil, errors.New("promptName is required")
	}
	return s.gateway.WithUserClient(ctx, request.ServerID, request.SimulatedUser.Authorization, request.RequestID,
		func(client *mcpclient.Client) (any, error) {
			return client.GetPromptWithMeta(ctx, request.PromptName, request.PromptArguments, request.Meta)
		})
}
