package control

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gatewaypublish "github.com/mcp-platform/manager/internal/gateway/publish"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
	"github.com/mcp-platform/manager/internal/toolpublication"
)

func TestInitDoesNotPublishWhenPublicationsCannotLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "publications.json")
	if err := os.WriteFile(path, []byte("{invalid"), 0o600); err != nil {
		t.Fatal(err)
	}
	publications := toolpublication.New(docstore.NewFile(path,
		toolpublication.CreateDefault, toolpublication.NormalizeDocument))
	gateway := gatewaypublish.NewPublisher(nil)
	plane := New(Options{Publications: publications, Gateway: gateway})
	if err := plane.Init(context.Background()); err == nil || !strings.Contains(err.Error(), "publications") {
		t.Fatalf("Init() error = %v, want publications load failure", err)
	}
	if snapshot := gateway.Current(); snapshot != nil {
		t.Fatalf("Init published a route snapshot after a failed load: %+v", snapshot)
	}
}
