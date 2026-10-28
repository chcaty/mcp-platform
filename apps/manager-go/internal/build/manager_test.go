package build

import (
	"testing"
)

func TestNewManagerDefaults(t *testing.T) {
	t.Setenv("IMAGE_BUILDER", "")
	t.Setenv("MCP_BUILD_PUSH_RETRIES", "")
	t.Setenv("MCP_BUILD_PUSH_RETRY_DELAY_MS", "")
	manager := NewManager(ManagerOptions{})
	if manager.BuilderName() != "mcp-builder" {
		t.Fatalf("BuilderName() = %q, want mcp-builder", manager.BuilderName())
	}
	if manager.queue.Concurrency() != 1 {
		t.Fatalf("concurrency = %d, want 1", manager.queue.Concurrency())
	}
	if manager.pushRetries != 2 {
		t.Fatalf("pushRetries = %d, want 2", manager.pushRetries)
	}
	if manager.pushRetryDelayMs != 3000 {
		t.Fatalf("pushRetryDelayMs = %d, want 3000", manager.pushRetryDelayMs)
	}

	t.Setenv("IMAGE_BUILDER", "custom-builder")
	t.Setenv("MCP_BUILD_PUSH_RETRIES", "5")
	t.Setenv("MCP_BUILD_PUSH_RETRY_DELAY_MS", "25")
	fromEnv := NewManager(ManagerOptions{})
	if fromEnv.BuilderName() != "custom-builder" || fromEnv.pushRetries != 5 || fromEnv.pushRetryDelayMs != 25 {
		t.Fatalf("environment defaults not applied: builder=%q retries=%d delay=%d",
			fromEnv.BuilderName(), fromEnv.pushRetries, fromEnv.pushRetryDelayMs)
	}

	explicit := NewManager(ManagerOptions{Builder: "explicit", Concurrency: 3, PushRetries: 1, PushRetryDelayMs: 10})
	if explicit.BuilderName() != "explicit" || explicit.queue.Concurrency() != 3 || explicit.pushRetries != 1 || explicit.pushRetryDelayMs != 10 {
		t.Fatalf("explicit options not applied: builder=%q concurrency=%d retries=%d delay=%d",
			explicit.BuilderName(), explicit.queue.Concurrency(), explicit.pushRetries, explicit.pushRetryDelayMs)
	}
}
