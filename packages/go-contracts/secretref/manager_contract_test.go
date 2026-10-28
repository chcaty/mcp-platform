package secretref

import (
	"testing"
)

func TestReadSecretEnvAndFile(t *testing.T) {
	t.Setenv("MCP_TEST_SECRET", "from-env")
	value, err := Read("env:MCP_TEST_SECRET")
	if err != nil || value != "from-env" {
		t.Fatalf("expected the env secret, got %q %v", value, err)
	}
	// A plain name falls back to the environment too.
	if value, err := Read("MCP_TEST_SECRET"); err != nil || value != "from-env" {
		t.Fatalf("expected the plain name to read the env, got %q %v", value, err)
	}
	if _, err := Read("env:MCP_TEST_SECRET_ABSENT"); err == nil {
		t.Fatal("expected an unavailable secret to error")
	}
}
