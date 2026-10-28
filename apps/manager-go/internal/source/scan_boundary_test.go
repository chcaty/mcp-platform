package source

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	testfiles "github.com/mcp-platform/manager/internal/testfixture/files"
)

func TestScanRejectsFilesOutsideCheckout(t *testing.T) {
	for _, scenario := range []struct {
		name, link, outside, manifest string
	}{
		{name: "manifest", link: "mcp.yaml", outside: "outside.yaml", manifest: ""},
		{name: "Dockerfile", link: "Dockerfile", outside: "outside.Dockerfile", manifest: ""},
		{name: "build context", link: "context", outside: "outside-context", manifest: "id: demo\nbuild:\n  context: context\n"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			parent := t.TempDir()
			root := filepath.Join(parent, "checkout")
			if err := os.Mkdir(root, 0o755); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(parent, scenario.outside)
			if scenario.name == "build context" {
				if err := os.Mkdir(target, 0o755); err != nil {
					t.Fatal(err)
				}
				testfiles.Write(t, target, "Dockerfile", "FROM scratch\n")
				testfiles.Write(t, root, "mcp.yaml", scenario.manifest)
			} else if err := os.WriteFile(target, []byte("FROM scratch\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(root, scenario.link)); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			result, err := Scan(ScanOptions{Root: root, RepoID: "demo", DefaultImageNamespace: "registry.test"})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.Mcps) != 0 || len(result.Issues) == 0 || !strings.Contains(result.Issues[0].Message, "outside") {
				t.Fatalf("outside checkout source was accepted: %+v", result)
			}
		})
	}
}

func TestScanAcceptsRelativeCheckoutRoot(t *testing.T) {
	root := t.TempDir()
	testfiles.Write(t, root, "Dockerfile", "FROM scratch\n")
	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Rel(workingDirectory, root)
	if err != nil {
		t.Fatal(err)
	}
	result, err := Scan(ScanOptions{Root: relative, RepoID: "demo", DefaultImageNamespace: "registry.test"})
	if err != nil || len(result.Mcps) != 1 {
		t.Fatalf("relative checkout scan = %+v, error = %v", result, err)
	}
}
