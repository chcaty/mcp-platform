package sourcecatalog

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mcp-platform/contracts"
)

// writeFixture creates a fixture file below root.
func writeFixture(t *testing.T, root, relative, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create fixture directory for %s: %v", relative, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write fixture %s: %v", relative, err)
	}
}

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
