package build

import (
	"testing"
)

func TestNewManagerDefaults(t *testing.T) {
	t.Setenv("IMAGE_BUILDER", "")
	manager := New(Options{})
	if manager.BuilderName() != "mcp-builder" {
		t.Fatalf("BuilderName() = %q, want mcp-builder", manager.BuilderName())
	}
	if manager.queue.Concurrency() != 1 {
		t.Fatalf("concurrency = %d, want 1", manager.queue.Concurrency())
	}

	t.Setenv("IMAGE_BUILDER", "custom-builder")
	fromEnv := New(Options{})
	if fromEnv.BuilderName() != "custom-builder" {
		t.Fatalf("builder from environment = %q", fromEnv.BuilderName())
	}

	explicit := New(Options{Builder: "explicit", Concurrency: 3})
	if explicit.BuilderName() != "explicit" || explicit.queue.Concurrency() != 3 {
		t.Fatalf("explicit options: builder=%q concurrency=%d", explicit.BuilderName(), explicit.queue.Concurrency())
	}
}
