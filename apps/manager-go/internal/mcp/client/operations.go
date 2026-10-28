package client

import (
	"context"
	"errors"
	"strings"
)

// Ping sends an MCP ping request.
func (c *Client) Ping(ctx context.Context) error {
	return c.call(ctx, "ping", nil, nil)
}

// Discover sends `server/discover`, the modern-era liveness probe.
//
// It mirrors `client.discover()` in the TypeScript SDK: a peer that negotiated
// the modern protocol advertises itself through `server/discover`, and `ping` is
// not the probe for it.
func (c *Client) Discover(ctx context.Context) error {
	_, err := c.callObject(ctx, "server/discover", map[string]any{})
	return err
}

// ListTools returns every tool the server exposes, following pagination cursors
// until the list is exhausted. When the server does not advertise the tools
// capability it returns an empty, non-nil list.
func (c *Client) ListTools(ctx context.Context) (ListResult[Tool], error) {
	if !c.SupportsTools() {
		return ListResult[Tool]{Items: []Tool{}}, nil
	}
	return listAll[Tool](ctx, c, "tools/list", "tools")
}

// ListResources returns every resource the server exposes, following pagination
// cursors until the list is exhausted. When the server does not advertise the
// resources capability it returns an empty, non-nil list.
func (c *Client) ListResources(ctx context.Context) (ListResult[Resource], error) {
	if !c.SupportsResources() {
		return ListResult[Resource]{Items: []Resource{}}, nil
	}
	return listAll[Resource](ctx, c, "resources/list", "resources")
}

// ListResourceTemplates follows every page of the standard template listing.
func (c *Client) ListResourceTemplates(ctx context.Context) (ListResult[ResourceTemplate], error) {
	if !c.SupportsResources() {
		return ListResult[ResourceTemplate]{Items: []ResourceTemplate{}}, nil
	}
	return listAll[ResourceTemplate](ctx, c, "resources/templates/list", "resourceTemplates")
}

// ListPrompts returns every prompt the server exposes, following pagination
// cursors until the list is exhausted. When the server does not advertise the
// prompts capability it returns an empty, non-nil list.
func (c *Client) ListPrompts(ctx context.Context) (ListResult[Prompt], error) {
	if !c.SupportsPrompts() {
		return ListResult[Prompt]{Items: []Prompt{}}, nil
	}
	return listAll[Prompt](ctx, c, "prompts/list", "prompts")
}

// CallTool invokes a tool and returns the raw result object (content,
// structuredContent, isError).
func (c *Client) CallTool(ctx context.Context, name string, arguments map[string]any) (map[string]any, error) {
	return c.CallToolWithMeta(ctx, name, arguments, nil)
}

// CallToolWithMeta preserves the caller's extension metadata.
func (c *Client) CallToolWithMeta(ctx context.Context, name string, arguments map[string]any, meta map[string]any) (map[string]any, error) {
	if strings.TrimSpace(name) == "" {
		return nil, errors.New("mcpclient: tools/call: tool name is required")
	}
	if arguments == nil {
		arguments = map[string]any{}
	}
	return c.callObject(ctx, "tools/call", paramsWithMeta(map[string]any{
		"name":      name,
		"arguments": arguments,
	}, meta))
}

// ReadResource reads one resource and returns the raw result object (contents).
func (c *Client) ReadResource(ctx context.Context, uri string) (map[string]any, error) {
	return c.ReadResourceWithMeta(ctx, uri, nil)
}

// ReadResourceWithMeta preserves the caller's extension metadata.
func (c *Client) ReadResourceWithMeta(ctx context.Context, uri string, meta map[string]any) (map[string]any, error) {
	if strings.TrimSpace(uri) == "" {
		return nil, errors.New("mcpclient: resources/read: uri is required")
	}
	return c.callObject(ctx, "resources/read", paramsWithMeta(map[string]any{"uri": uri}, meta))
}

// GetPrompt resolves a prompt and returns the raw result object (description,
// messages).
func (c *Client) GetPrompt(ctx context.Context, name string, arguments map[string]any) (map[string]any, error) {
	return c.GetPromptWithMeta(ctx, name, arguments, nil)
}

// GetPromptWithMeta preserves the caller's extension metadata.
func (c *Client) GetPromptWithMeta(ctx context.Context, name string, arguments map[string]any, meta map[string]any) (map[string]any, error) {
	if strings.TrimSpace(name) == "" {
		return nil, errors.New("mcpclient: prompts/get: prompt name is required")
	}
	if arguments == nil {
		arguments = map[string]any{}
	}
	return c.callObject(ctx, "prompts/get", paramsWithMeta(map[string]any{
		"name":      name,
		"arguments": arguments,
	}, meta))
}

func paramsWithMeta(params map[string]any, meta map[string]any) map[string]any {
	if meta != nil {
		params["_meta"] = meta
	}
	return params
}
