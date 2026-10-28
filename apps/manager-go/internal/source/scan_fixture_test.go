package source

import (
	"testing"

	"github.com/mcp-platform/contracts"
)

// scanFixture scans a checkout root with the test namespace.
func scanFixture(t *testing.T, root string) ScanResult {
	t.Helper()
	result, err := Scan(ScanOptions{
		RepoID:                "demo",
		Commit:                "0123456789abcdef0123456789abcdef01234567",
		Root:                  root,
		DefaultImageNamespace: "registry.local/mcp",
	})
	if err != nil {
		t.Fatalf("Scan(%s): %v", root, err)
	}
	return result
}

// onlyMcp returns the single scanned MCP of a result.
func onlyMcp(t *testing.T, result ScanResult) contracts.CatalogMcp {
	t.Helper()
	if len(result.Mcps) != 1 {
		t.Fatalf("expected exactly one MCP, got %d (issues: %+v)", len(result.Mcps), result.Issues)
	}
	return result.Mcps[0]
}
