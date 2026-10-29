package source

import (
	"reflect"
	"testing"

	testfiles "github.com/mcp-platform/manager/internal/testfixture/files"
)

func TestLocalMetadataRefreshDoesNotChangeProcessRevision(t *testing.T) {
	root := t.TempDir()
	writeReloadableService(t, root, "weather", "")
	before, err := DiscoverLocal(root)
	if err != nil || len(before) != 1 {
		t.Fatalf("initial discovery = %#v, %v", before, err)
	}
	manifest := "id: weather\ndevelopment:\n  startCommand: [run]\nmetadata:\n  description: Weather forecast\n  categories: [Utilities, Utilities]\n  setupInstructions: Configure WEATHER_KEY in the runtime settings.\n"
	testfiles.Write(t, root, "weather/mcp.yaml", manifest)
	withMetadata, err := DiscoverLocal(root)
	if err != nil || len(withMetadata) != 1 || withMetadata[0].Metadata == nil {
		t.Fatalf("metadata discovery = %#v, %v", withMetadata, err)
	}
	if !reflect.DeepEqual(withMetadata[0].Metadata.Categories, []string{"Utilities"}) {
		t.Fatalf("categories = %v", withMetadata[0].Metadata.Categories)
	}
	first := withMetadata[0].SourceRevision
	if before[0].SourceRevision != first {
		t.Fatal("adding presentation metadata changed the process revision")
	}
	testfiles.Write(t, root, "weather/mcp.yaml", manifest+"  tags: [forecast]\n")
	after, err := DiscoverLocal(root)
	if err != nil || len(after) != 1 || first != after[0].SourceRevision || len(after[0].Metadata.Tags) != 1 {
		t.Fatalf("metadata-only edit changed process revision or lost metadata: %#v, %v", after, err)
	}
	// Runtime changes remain restart-sensitive.
	testfiles.Write(t, root, "weather/mcp.yaml", manifest+"runtime:\n  port: 9001\n")
	changed, err := DiscoverLocal(root)
	if err != nil || len(changed) != 1 || first == changed[0].SourceRevision {
		t.Fatalf("runtime edit did not change revision: %#v, %v", changed, err)
	}
}
