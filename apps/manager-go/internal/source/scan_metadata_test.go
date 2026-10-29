package source

import (
	"testing"

	testfiles "github.com/mcp-platform/manager/internal/testfixture/files"
)

func TestScanPreservesMetadataAndFingerprintsItsBuildInput(t *testing.T) {
	root := t.TempDir()
	testfiles.Write(t, root, "Dockerfile", "FROM scratch\nCOPY mcp.yaml /manifest.yaml\n")
	testfiles.Write(t, root, "mcp.yaml", "id: weather\nmetadata:\n  description: Forecast\n  tags: [forecast, forecast]\n")
	before := onlyMcp(t, scanFixture(t, root))
	if before.Metadata == nil || before.Metadata.Description != "Forecast" || len(before.Metadata.Tags) != 1 {
		t.Fatalf("scanner lost normalized metadata: %#v", before.Metadata)
	}
	// A Dockerfile may consume the manifest. Build identity must continue to
	// include its exact bytes even though local process restart identity does not.
	testfiles.Write(t, root, "mcp.yaml", "id: weather\nmetadata:\n  description: Updated forecast\n")
	after := onlyMcp(t, scanFixture(t, root))
	if after.Metadata == nil || after.Metadata.Description != "Updated forecast" || before.SourceRevision == after.SourceRevision {
		t.Fatal("metadata changed but source build identity did not")
	}
}
