package runtime

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcp-platform/contracts"
	"github.com/mcp-platform/manager/internal/database"
)

func TestNormalizeEnvOverrides(t *testing.T) {
	t.Run("literal secret and remove", func(t *testing.T) {
		overrides, message := NormalizeEnvOverrides(map[string]any{
			"LITERAL": map[string]any{"kind": "literal", "value": "value"},
			"SECRET":  map[string]any{"kind": "secret", "secretRef": "  env:TOKEN  "},
			"REMOVED": map[string]any{"kind": "remove"},
		})
		if message != "" {
			t.Fatalf("message = %q, want none", message)
		}
		if len(overrides) != 3 {
			t.Fatalf("overrides = %#v", overrides)
		}
		if overrides["LITERAL"].Kind != "literal" || overrides["LITERAL"].Value != "value" {
			t.Errorf("LITERAL = %#v", overrides["LITERAL"])
		}
		if overrides["SECRET"].Kind != "secret" || overrides["SECRET"].SecretRef != "env:TOKEN" {
			t.Errorf("SECRET = %#v", overrides["SECRET"])
		}
		if overrides["REMOVED"].Kind != "remove" {
			t.Errorf("REMOVED = %#v", overrides["REMOVED"])
		}
	})

	t.Run("typed overrides are accepted", func(t *testing.T) {
		overrides, message := NormalizeEnvOverrides(contracts.DeploymentEnvOverrides{
			"FOO": {Kind: "literal", Value: "bar"},
			"BAZ": {Kind: "secret", SecretRef: "env:BAZ"},
		})
		if message != "" || len(overrides) != 2 {
			t.Fatalf("overrides = %#v, message = %q", overrides, message)
		}
	})

	t.Run("an omitted field is no overrides", func(t *testing.T) {
		overrides, message := NormalizeEnvOverridesField(nil, true)
		if overrides != nil || message != "" {
			t.Fatalf("overrides = %#v, message = %q", overrides, message)
		}
	})

	t.Run("an explicit null is rejected", func(t *testing.T) {
		// Only `undefined` means "no overrides" in the TypeScript normaliser; a
		// null body is a client error, and a Go map reports both as a nil value.
		if _, message := NormalizeEnvOverridesField(nil, false); message != "envOverrides must be an object" {
			t.Fatalf("message = %q, want the null rejection", message)
		}
		if _, message := NormalizeEnvOverrides(nil); message != "envOverrides must be an object" {
			t.Fatalf("message = %q, want the null rejection", message)
		}
	})

	t.Run("non object is rejected", func(t *testing.T) {
		if _, message := NormalizeEnvOverrides([]any{"FOO"}); message != "envOverrides must be an object" {
			t.Fatalf("message = %q", message)
		}
	})

	t.Run("bad name is rejected", func(t *testing.T) {
		_, message := NormalizeEnvOverrides(map[string]any{"1BAD": map[string]any{"kind": "remove"}})
		if message != "Invalid environment variable name \"1BAD\"" {
			t.Fatalf("message = %q", message)
		}
	})

	t.Run("invalid override is rejected", func(t *testing.T) {
		_, message := NormalizeEnvOverrides(map[string]any{"FOO": "not-an-override"})
		if message != "Invalid override for environment variable \"FOO\"" {
			t.Fatalf("message = %q", message)
		}
	})

	t.Run("oversized literal is rejected", func(t *testing.T) {
		_, message := NormalizeEnvOverrides(map[string]any{
			"BIG": map[string]any{"kind": "literal", "value": strings.Repeat("x", maxEnvOverrideLiteralBytes+1)},
		})
		if message != "Environment variable \"BIG\" is too large" {
			t.Fatalf("message = %q", message)
		}
		// The boundary value is accepted.
		overrides, message := NormalizeEnvOverrides(map[string]any{
			"BIG": map[string]any{"kind": "literal", "value": strings.Repeat("x", maxEnvOverrideLiteralBytes)},
		})
		if message != "" || len(overrides) != 1 {
			t.Fatalf("boundary literal rejected: message = %q", message)
		}
	})

	t.Run("more than 128 variables is rejected", func(t *testing.T) {
		many := make(map[string]any, maxEnvOverrideVariables+1)
		for index := 0; index <= maxEnvOverrideVariables; index++ {
			many[fmt.Sprintf("VAR_%d", index)] = map[string]any{"kind": "remove"}
		}
		_, message := NormalizeEnvOverrides(many)
		if message != "envOverrides cannot contain more than 128 variables" {
			t.Fatalf("message = %q", message)
		}

		exact := make(map[string]any, maxEnvOverrideVariables)
		for index := 0; index < maxEnvOverrideVariables; index++ {
			exact[fmt.Sprintf("VAR_%d", index)] = map[string]any{"kind": "remove"}
		}
		overrides, message := NormalizeEnvOverrides(exact)
		if message != "" || len(overrides) != maxEnvOverrideVariables {
			t.Fatalf("128 variables rejected: message = %q, len = %d", message, len(overrides))
		}
	})
}

func TestApplyEnvironmentOverrides(t *testing.T) {
	t.Setenv("DM_TEST_SECRET", "s3cr3t")

	result, err := ApplyEnvironmentOverrides(
		map[string]string{"KEEP": "1", "DROP": "2", "CHANGE": "old"},
		contracts.DeploymentEnvOverrides{
			"KEEP":   {Kind: "literal", Value: "kept"},
			"DROP":   {Kind: "remove"},
			"CHANGE": {Kind: "secret", SecretRef: "env:DM_TEST_SECRET"},
			"ADD":    {Kind: "literal", Value: "added"},
		},
	)
	if err != nil {
		t.Fatalf("ApplyEnvironmentOverrides() error = %v", err)
	}
	if result["KEEP"] != "kept" {
		t.Errorf("KEEP = %q, want kept", result["KEEP"])
	}
	if _, ok := result["DROP"]; ok {
		t.Errorf("DROP = %q, want removed", result["DROP"])
	}
	if result["CHANGE"] != "s3cr3t" {
		t.Errorf("CHANGE = %q, want the resolved secret", result["CHANGE"])
	}
	if result["ADD"] != "added" {
		t.Errorf("ADD = %q, want added", result["ADD"])
	}

	if _, err := ApplyEnvironmentOverrides(nil, contracts.DeploymentEnvOverrides{
		"X": {Kind: "secret", SecretRef: "env:DM_TEST_MISSING_SECRET"},
	}); err == nil {
		t.Fatal("expected an error for an unavailable secret")
	}
}

func TestLocalRuntimeConfigStore(t *testing.T) {
	ctx := context.Background()
	store := database.NewFileDocStore[LocalRuntimeConfigDocument](
		filepath.Join(t.TempDir(), "local-runtime.json"),
		CreateDefaultLocalRuntimeConfig,
		NormalizeLocalRuntimeConfig,
	)
	config := NewLocalRuntimeConfigStore(store)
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
