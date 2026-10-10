package catalog

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/mcp-platform/manager/internal/database"
)

func TestRemoveRejectsUnsafeRepositoryIDs(t *testing.T) {
	for _, id := range []string{"", ".", "..", "../outside", "repo/child", `repo\child`, "/absolute"} {
		t.Run(id, func(t *testing.T) {
			// All destructive targets in this regression stay inside this fixture.
			fixture := t.TempDir()
			root := filepath.Join(fixture, "repositories")
			if err := os.MkdirAll(root, 0700); err != nil {
				t.Fatal(err)
			}
			sentinel := filepath.Join(root, "keep")
			if err := os.WriteFile(sentinel, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			service := New(Options{Root: root, Store: database.NewFileDocStore[CatalogDocument]("", NewCatalogDocument, NormalizeCatalogDocument)})
			// Never let the pre-fix implementation target a filesystem root.
			if id == "/absolute" {
				service.idPattern = regexp.MustCompile(`.*`)
			}
			err := service.Remove(context.Background(), id)
			var invalid *RepositorySpecError
			if !errors.As(err, &invalid) {
				t.Fatalf("Remove(%q) error = %v, want validation error", id, err)
			}
			if _, err := os.Stat(sentinel); err != nil {
				t.Fatalf("invalid removal changed checkout root: %v", err)
			}
		})
	}
}

func TestRemoveCannotBypassPathBoundaryWithCustomPattern(t *testing.T) {
	service := New(Options{Root: t.TempDir(), RepositoryIDPattern: regexp.MustCompile(`.*`)})
	var invalid *RepositorySpecError
	if err := service.Remove(context.Background(), ".."); !errors.As(err, &invalid) {
		t.Fatalf("custom pattern path traversal error = %v, want validation error", err)
	}
}
