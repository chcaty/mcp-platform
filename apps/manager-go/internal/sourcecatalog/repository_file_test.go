package sourcecatalog

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/mcp-platform/contracts"
	docstore "github.com/mcp-platform/manager/internal/storage/document"
)

func TestReadRepositoryFileRejectsUnknownFieldsAndVersions(t *testing.T) {
	for _, input := range []string{
		`{"version":2,"repositories":[]}`,
		`{"version":1,"repositories":null}`,
		`{"version":1,"repositories":[],"surprise":true}`,
		`{"version":1,"repositories":[{"id":"x","surprise":true}]}`,
		`{"version":1,"repositories":[]} {}`,
	} {
		path := filepath.Join(t.TempDir(), "repositories.json")
		if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadRepositoryFile(path); err == nil {
			t.Fatalf("accepted invalid repository file %s", input)
		}
	}
}

func TestApplyDeclaredIsAtomicAndLocksRepositoryEdits(t *testing.T) {
	ctx := context.Background()
	store := docstore.NewFile[Document]("", DefaultDocument, NormalizeDocument)
	service := New(Options{Root: filepath.Join(t.TempDir(), "checkouts"), Store: store, Declared: true})
	if _, err := store.Load(ctx); err != nil {
		t.Fatal(err)
	}
	old := contracts.RepositorySpec{ID: "old", URL: "https://example.com/old.git", Ref: "main", Auth: contracts.RepositoryAuthHTTPSToken, Enabled: true}
	if _, err := store.Mutate(ctx, func(document *Document) error {
		document.Repositories[old.ID] = old
		document.Checkouts[old.ID] = Entry{Spec: old}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	next := contracts.RepositorySpec{ID: "new", URL: "https://example.com/new.git", Ref: "main", Auth: contracts.RepositoryAuthHTTPSToken, Enabled: true}
	if err := service.ApplyDeclared(ctx, []contracts.RepositorySpec{next, next}); err == nil {
		t.Fatal("accepted duplicate repository IDs")
	}
	if err := service.ApplyDeclared(ctx, []contracts.RepositorySpec{next}); err != nil {
		t.Fatal(err)
	}
	document, err := store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(document.Repositories) != 1 || document.Repositories["new"].ID != "new" || len(document.Checkouts) != 0 {
		t.Fatalf("declaration was not authoritative: %+v", document)
	}
	if _, err := service.Put(ctx, next); !errors.Is(err, ErrDeclaredRepositories) {
		t.Fatalf("Put error = %v", err)
	}
	if err := service.Remove(ctx, "new"); !errors.Is(err, ErrDeclaredRepositories) {
		t.Fatalf("Remove error = %v", err)
	}
}
