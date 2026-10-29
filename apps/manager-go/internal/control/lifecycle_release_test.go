package control

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	releasesvc "github.com/mcp-platform/manager/internal/release"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

func TestPrepareRejectsUnreadableReleaseEvidence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "release-versions.json")
	if err := os.WriteFile(path, []byte("invalid-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	versions := releasesvc.New(docstore.NewFile(path, releasesvc.CreateDefault, releasesvc.NormalizeDocument))
	plane := New(Options{Releases: versions})
	if plane.Releases() != versions {
		t.Fatal("release store not exposed by control plane")
	}
	if err := plane.Prepare(t.Context()); err == nil || !strings.Contains(err.Error(), "load release versions") {
		t.Fatalf("unreadable release state did not block startup: %v", err)
	}
	if !plane.Restoring() {
		t.Fatal("failed release loading admitted management writes")
	}
}
