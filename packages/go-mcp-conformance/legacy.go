package mcpconformance

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// RunLegacyFixtures ports scenarios required by 2025-11-25 and removed from
// the 2026-07-28 wire revision. Run it only on a dedicated legacy test server.
func RunLegacyFixtures(ctx context.Context, session *mcp.ClientSession) []Check {
	if session == nil {
		return []Check{failure("connection", "Connection", "MCP session is required", "nil client session")}
	}
	return []Check{
		legacyPing(ctx, session),
		legacyLogging(ctx, session),
		legacySubscribe(ctx, session),
		legacyUnsubscribe(ctx, session),
	}
}

func legacyPing(ctx context.Context, session *mcp.ClientSession) Check {
	const id, name, description = "ping", "Ping", "Server responds to ping requests"
	if err := session.Ping(ctx, nil); err != nil {
		return failure(id, name, description, "Failed: "+err.Error())
	}
	return newCheck(id, name, description, nil)
}

func legacyLogging(ctx context.Context, session *mcp.ClientSession) Check {
	const id, name, description = "logging-set-level", "LoggingSetLevel", "Server accepts logging level setting"
	if err := session.SetLoggingLevel(ctx, &mcp.SetLoggingLevelParams{Level: mcp.LoggingLevel("info")}); err != nil {
		return failure(id, name, description, "Failed: "+err.Error())
	}
	return newCheck(id, name, description, nil)
}

func legacySubscribe(ctx context.Context, session *mcp.ClientSession) Check {
	const id, name, description = "resources-subscribe", "ResourcesSubscribe", "Subscribe to resource successfully"
	if err := session.Subscribe(ctx, &mcp.SubscribeParams{URI: "test://watched-resource"}); err != nil {
		return failure(id, name, description, "Failed: "+err.Error())
	}
	return newCheck(id, name, description, nil)
}

func legacyUnsubscribe(ctx context.Context, session *mcp.ClientSession) Check {
	const id, name, description = "resources-unsubscribe", "ResourcesUnsubscribe", "Unsubscribe from resource successfully"
	if err := session.Subscribe(ctx, &mcp.SubscribeParams{URI: "test://watched-resource"}); err != nil {
		return failure(id, name, description, "Failed: "+err.Error())
	}
	if err := session.Unsubscribe(ctx, &mcp.UnsubscribeParams{URI: "test://watched-resource"}); err != nil {
		return failure(id, name, description, "Failed: "+err.Error())
	}
	return newCheck(id, name, description, nil)
}
