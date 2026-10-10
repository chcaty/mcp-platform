package node

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/gateway/internal/config"
)

func TestEnabledTaskStoreCannotSilentlyDisableOnStartup(t *testing.T) {
	cfg := &config.Config{
		AuditPath:        filepath.Join(t.TempDir(), "audit.jsonl"),
		TaskStoreEnabled: true,
		DatabaseURL:      "://invalid",
	}
	_, err := New(cfg)
	if err == nil || !strings.Contains(err.Error(), "task store") {
		t.Fatalf("New() error = %v, want task store initialization failure", err)
	}
}
