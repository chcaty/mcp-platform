package localmcp

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/mcp-platform/contracts"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

func TestConfigStore(t *testing.T) {
	ctx := context.Background()
	store := docstore.NewFile[ConfigDocument](
		filepath.Join(t.TempDir(), "local-runtime.json"),
		DefaultConfig,
		NormalizeConfig,
	)
	config := NewConfigStore(store)
	if err := config.Load(ctx); err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got := config.Get("service-a"); got != nil {
		t.Fatalf("Get() on an unknown service = %#v", got)
	}
	overrides := contracts.DeploymentEnvOverrides{"FOO": {Kind: "literal", Value: "bar"}}
	if err := config.Set(ctx, "service-a", overrides); err != nil {
		t.Fatalf("Set() error = %v", err)
	}
	stored := config.Get("service-a")
	if stored == nil || (*stored)["FOO"].Value != "bar" {
		t.Fatalf("Get() = %#v", stored)
	}
	if err := config.Set(ctx, "service-a", nil); err != nil {
		t.Fatalf("Set(nil) error = %v", err)
	}
	if got := config.Get("service-a"); got != nil {
		t.Fatalf("Get() after clearing = %#v", got)
	}
}
